package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/runcontrol"
)

// ctlRuns is an in-memory task_runs table with the same guards as the SQL:
// a stopped run is never written back; resume is claimed once.
type ctlRuns struct {
	repository.TaskRunRepository
	mu         sync.Mutex
	rows       map[uuid.UUID]*model.TaskRun
	checkpoint map[uuid.UUID][]byte
}

func newCtlRuns(runs ...*model.TaskRun) *ctlRuns {
	m := &ctlRuns{rows: map[uuid.UUID]*model.TaskRun{}, checkpoint: map[uuid.UUID][]byte{}}
	for _, r := range runs {
		cp := *r
		m.rows[r.ID] = &cp
	}
	return m
}

func (m *ctlRuns) get(id uuid.UUID) model.TaskRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	return *m.rows[id]
}

func (m *ctlRuns) GetByID(_ context.Context, id uuid.UUID) (*model.TaskRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return nil, errors.New("task run not found")
	}
	cp := *r
	return &cp, nil
}

func (m *ctlRuns) Update(_ context.Context, r *model.TaskRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.rows[r.ID]
	if cur != nil && cur.Status == model.TaskRunStatusStopped {
		r.Status = model.TaskRunStatusStopped
		return nil
	}
	cp := *r
	if r.Status != model.TaskRunStatusRunning && r.Status != model.TaskRunStatusQueued {
		cp.ControlRequested = nil
	} else if cur != nil {
		cp.ControlRequested = cur.ControlRequested
	}
	m.rows[r.ID] = &cp
	return nil
}

func (m *ctlRuns) CountActiveByTask(context.Context, uuid.UUID) (int, error) { return 0, nil }

func (m *ctlRuns) RequestControl(_ context.Context, id uuid.UUID, signal string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[id]
	if r == nil || r.Status != model.TaskRunStatusRunning {
		return false, nil
	}
	r.ControlRequested = &signal
	return true, nil
}

func (m *ctlRuns) PollControl(_ context.Context, id uuid.UUID) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[id]
	if r.ControlRequested == nil {
		return "", r.Status, nil
	}
	return *r.ControlRequested, r.Status, nil
}

func (m *ctlRuns) SaveCheckpoint(_ context.Context, id uuid.UUID, state []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkpoint[id] = state
	return nil
}

func (m *ctlRuns) MarkStopped(_ context.Context, id uuid.UUID, by *uuid.UUID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[id]
	if r == nil || !model.IsActiveRunStatus(r.Status) {
		return false, nil
	}
	r.Status = model.TaskRunStatusStopped
	r.StoppedBy = by
	r.ControlRequested = nil
	return true, nil
}

func (m *ctlRuns) ClaimResume(_ context.Context, id uuid.UUID) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rows[id]
	if r == nil || r.Status != model.TaskRunStatusPaused {
		return nil, false, nil
	}
	r.Status = model.TaskRunStatusQueued
	return m.checkpoint[id], true, nil
}

type engineAgents struct {
	repository.AgentRepository
	engine string
}

func (a engineAgents) FindByID(_ context.Context, id uuid.UUID) (*model.Agent, error) {
	return &model.Agent{ID: id, EngineType: a.engine}, nil
}

// loopExec stands in for the agent loop: it honours runcontrol the way the
// executor does, between "iterations".
type loopExec struct {
	ExecutionService
	mu         sync.Mutex
	resumeFrom [][]byte
	// block, when set, makes Execute wait for a stop (context cancelled).
	block   bool
	started chan struct{}
}

func (l *loopExec) Execute(ctx context.Context, _, _ uuid.UUID, _ model.ExecuteAgentRequest) (*model.AgentExecution, error) {
	l.mu.Lock()
	l.resumeFrom = append(l.resumeFrom, runcontrol.ResumeFrom(ctx))
	l.mu.Unlock()
	failed := func(msg string, tokens int) *model.AgentExecution {
		return &model.AgentExecution{ID: uuid.New(), Status: model.ExecutionStatusFailed, ErrorMessage: &msg, TotalTokens: tokens, CostUSD: 0}
	}
	if l.block {
		close(l.started)
		<-ctx.Done()
		return failed("executor: LLM generate (iteration 1): context canceled", 3), nil
	}
	switch runcontrol.Check(ctx) {
	case runcontrol.Pause:
		if err := runcontrol.SaveCheckpoint(ctx, []byte(`{"iteration":1}`)); err != nil {
			return nil, err
		}
		return failed(runcontrol.ErrPaused.Error(), 10), nil
	case runcontrol.Stop:
		return failed(runcontrol.ErrStopped.Error(), 10), nil
	}
	out := "done"
	return &model.AgentExecution{ID: uuid.New(), Status: model.ExecutionStatusCompleted, Output: &out, TotalTokens: 5}, nil
}

// lockedBoard records board moves from several goroutines.
type lockedBoard struct {
	repository.TaskRepository
	mu    sync.Mutex
	moves []string
}

func (b *lockedBoard) TransitionStatus(_ context.Context, _ uuid.UUID, status string, _ *uuid.UUID) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.moves = append(b.moves, status)
	return nil
}

func (b *lockedBoard) last() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.moves) == 0 {
		return ""
	}
	return b.moves[len(b.moves)-1]
}

func newControlSvc(runs *ctlRuns, exec ExecutionService, engine string) (*taskRunService, *lockedBoard) {
	board := &lockedBoard{}
	return &taskRunService{
		runRepo: runs, taskRepo: board, agentRepo: engineAgents{engine: engine},
		execSvc: exec, logger: zap.NewNop(),
	}, board
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Running → Pause → the loop checkpoints → paused; Resume → continues from
// that checkpoint → completed, with both segments' tokens on the run.
func TestTaskRunControl_PauseThenResume(t *testing.T) {
	run := &model.TaskRun{ID: uuid.New(), TaskID: uuid.New(), AgentID: uuid.New(), OrgID: uuid.New(), Status: model.TaskRunStatusRunning}
	runs := newCtlRuns(run)
	exec := &loopExec{}
	s, board := newControlSvc(runs, exec, model.EngineGoNative)

	if _, err := s.PauseRun(context.Background(), run); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if got := runs.get(run.ID); got.ControlRequested == nil || *got.ControlRequested != "pause" {
		t.Fatalf("pause not requested: %+v", got.ControlRequested)
	}

	// The loop reaches its next step and honours the pause.
	cur := runs.get(run.ID)
	s.execute(context.Background(), &cur, run.AgentID, nil)
	paused := runs.get(run.ID)
	if paused.Status != model.TaskRunStatusPaused {
		t.Fatalf("status %q, want paused", paused.Status)
	}
	if paused.ControlRequested != nil || paused.ErrorMessage != nil || paused.CompletedAt != nil {
		t.Fatal("a paused run has no pending request, error or completed_at")
	}
	if string(runs.checkpoint[run.ID]) != `{"iteration":1}` {
		t.Fatalf("checkpoint %q", runs.checkpoint[run.ID])
	}
	if board.last() != "in_progress" {
		t.Fatalf("paused card moved to %q", board.last())
	}

	if _, err := s.ResumeRun(context.Background(), &paused); err != nil {
		t.Fatalf("resume: %v", err)
	}
	waitFor(t, "resumed run to complete", func() bool { return runs.get(run.ID).Status == model.TaskRunStatusCompleted })

	exec.mu.Lock()
	defer exec.mu.Unlock()
	if got := string(exec.resumeFrom[len(exec.resumeFrom)-1]); got != `{"iteration":1}` {
		t.Fatalf("resumed from %q, want the saved checkpoint", got)
	}
	if done := runs.get(run.ID); done.TotalTokens != 15 {
		t.Fatalf("tokens %d, want 10 before pause + 5 after", done.TotalTokens)
	}
}

// Stop on a running run is immediate: the row is stopped at once, the
// in-flight call is cancelled, and the goroutine's own result never
// overwrites "stopped". The card goes back to To Do.
func TestTaskRunControl_StopWinsOverRunningLoop(t *testing.T) {
	run := &model.TaskRun{ID: uuid.New(), TaskID: uuid.New(), AgentID: uuid.New(), OrgID: uuid.New(), Status: model.TaskRunStatusQueued}
	runs := newCtlRuns(run)
	exec := &loopExec{block: true, started: make(chan struct{})}
	s, board := newControlSvc(runs, exec, model.EngineGoNative)

	done := make(chan struct{})
	go func() {
		cur := runs.get(run.ID)
		s.execute(context.Background(), &cur, run.AgentID, nil)
		close(done)
	}()
	<-exec.started

	stopped, err := s.StopRun(context.Background(), &model.TaskRun{ID: run.ID, Status: model.TaskRunStatusRunning}, nil)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if stopped.Status != model.TaskRunStatusStopped {
		t.Fatalf("stop answered %q", stopped.Status)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not cancel the in-flight run")
	}
	if got := runs.get(run.ID).Status; got != model.TaskRunStatusStopped {
		t.Fatalf("the loop overwrote stopped with %q", got)
	}
	if board.last() != "todo" {
		t.Fatalf("stopped card moved to %q, want todo", board.last())
	}
}

func TestTaskRunControl_InvalidTransitions(t *testing.T) {
	cases := []struct {
		name   string
		status string
		engine string
		act    func(s *taskRunService, r *model.TaskRun) error
	}{
		{"pause queued", model.TaskRunStatusQueued, model.EngineGoNative, func(s *taskRunService, r *model.TaskRun) error {
			_, err := s.PauseRun(context.Background(), r)
			return err
		}},
		{"pause paused", model.TaskRunStatusPaused, model.EngineGoNative, func(s *taskRunService, r *model.TaskRun) error {
			_, err := s.PauseRun(context.Background(), r)
			return err
		}},
		{"pause on sidecar engine", model.TaskRunStatusRunning, model.EngineLangGraph, func(s *taskRunService, r *model.TaskRun) error {
			_, err := s.PauseRun(context.Background(), r)
			return err
		}},
		{"resume running", model.TaskRunStatusRunning, model.EngineGoNative, func(s *taskRunService, r *model.TaskRun) error {
			_, err := s.ResumeRun(context.Background(), r)
			return err
		}},
		{"resume completed", model.TaskRunStatusCompleted, model.EngineGoNative, func(s *taskRunService, r *model.TaskRun) error {
			_, err := s.ResumeRun(context.Background(), r)
			return err
		}},
		{"stop completed", model.TaskRunStatusCompleted, model.EngineGoNative, func(s *taskRunService, r *model.TaskRun) error {
			_, err := s.StopRun(context.Background(), r, nil)
			return err
		}},
		{"stop failed", model.TaskRunStatusFailed, model.EngineGoNative, func(s *taskRunService, r *model.TaskRun) error {
			_, err := s.StopRun(context.Background(), r, nil)
			return err
		}},
		{"stop stopped", model.TaskRunStatusStopped, model.EngineGoNative, func(s *taskRunService, r *model.TaskRun) error {
			_, err := s.StopRun(context.Background(), r, nil)
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := &model.TaskRun{ID: uuid.New(), TaskID: uuid.New(), AgentID: uuid.New(), Status: tc.status}
			s, _ := newControlSvc(newCtlRuns(run), &loopExec{}, tc.engine)
			err := tc.act(s, run)
			if !IsInvalidRunTransition(err) {
				t.Fatalf("want an invalid-transition error, got %v", err)
			}
		})
	}
}

func TestTaskRunControl_StopFromEachActiveStatus(t *testing.T) {
	for _, status := range []string{model.TaskRunStatusQueued, model.TaskRunStatusPaused, model.TaskRunStatusAwaitingApproval} {
		t.Run(status, func(t *testing.T) {
			run := &model.TaskRun{ID: uuid.New(), TaskID: uuid.New(), Status: status}
			runs := newCtlRuns(run)
			s, _ := newControlSvc(runs, &loopExec{}, model.EngineGoNative)
			s.execSvc = cancelExec{}
			by := uuid.New()
			got, err := s.StopRun(context.Background(), run, &by)
			if err != nil || got.Status != model.TaskRunStatusStopped || got.StoppedBy == nil || *got.StoppedBy != by {
				t.Fatalf("stop from %s: %+v, %v", status, got, err)
			}
		})
	}
}

type cancelExec struct{ ExecutionService }

func (cancelExec) Cancel(context.Context, uuid.UUID, uuid.UUID) (*model.AgentExecution, error) {
	return nil, nil
}

// Two Resume clicks start one loop.
func TestTaskRunControl_ResumeIsClaimedOnce(t *testing.T) {
	run := &model.TaskRun{ID: uuid.New(), TaskID: uuid.New(), Status: model.TaskRunStatusPaused}
	runs := newCtlRuns(run)
	runs.checkpoint[run.ID] = []byte(`{}`)
	s, _ := newControlSvc(runs, &loopExec{}, model.EngineGoNative)

	if _, err := s.ResumeRun(context.Background(), run); err != nil {
		t.Fatalf("first resume: %v", err)
	}
	if _, err := s.ResumeRun(context.Background(), run); !IsInvalidRunTransition(err) {
		t.Fatalf("second resume: want invalid transition, got %v", err)
	}
}

func TestBoardStatusForControlledRuns(t *testing.T) {
	if got, ok := boardStatusForRun(model.TaskRunStatusPaused); !ok || got != "in_progress" {
		t.Fatalf("paused → %q, %v", got, ok)
	}
	if got, ok := boardStatusForRun(model.TaskRunStatusStopped); !ok || got != "todo" {
		t.Fatalf("stopped → %q, %v", got, ok)
	}
}
