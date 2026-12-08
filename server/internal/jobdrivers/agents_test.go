package jobdrivers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/tasklaunch"
)

type fakeLauncher struct {
	got tasklaunch.Request
	job uuid.UUID
}

func (f *fakeLauncher) Launch(_ context.Context, req tasklaunch.Request) (*tasklaunch.Result, error) {
	f.got = req
	return &tasklaunch.Result{JobID: &f.job}, nil
}

type fakeBoard struct{ moved map[uuid.UUID]string }

func (b *fakeBoard) Transition(_ context.Context, id uuid.UUID, status string, _ *uuid.UUID) error {
	b.moved[id] = status
	return nil
}

func TestSpecialistDriverUsesModuleHooks(t *testing.T) {
	var cancelled uuid.UUID
	p := 60
	mod := agentmodule.Module{
		Builtin: "test_builtin",
		Cancel:  func(_ context.Context, _, runID uuid.UUID) error { cancelled = runID; return nil },
		Status: func(context.Context, uuid.UUID, uuid.UUID) (*agentmodule.RunState, error) {
			return &agentmodule.RunState{Status: "rendering", Progress: &p, Message: "Rendering scene 3 of 5"}, nil
		},
	}
	board := &fakeBoard{moved: map[uuid.UUID]string{}}
	d := specialistDriver(mod, Deps{Board: board})
	run, task := uuid.New(), uuid.New()
	j := &jobs.Job{ID: uuid.New(), OrgID: uuid.New(), RunID: &run, BoardTaskID: &task}

	st, err := d.Status(context.Background(), j)
	if err != nil || st.Status != jobs.StatusRunning || *st.Progress != 60 || st.Message != "Rendering scene 3 of 5" {
		t.Fatalf("status: %+v %v", st, err)
	}
	if err := d.Stop(context.Background(), j, nil); err != nil || cancelled != run || board.moved[task] != "todo" {
		t.Fatalf("stop: %v cancelled=%v board=%v", err, cancelled, board.moved)
	}
	if d.Pause != nil || d.Resume != nil {
		t.Fatal("specialists without pause hooks can't pause")
	}

	// A specialist with no hooks: no Stop, no Status; the job follows its card.
	bare := specialistDriver(agentmodule.Module{Builtin: "bare"}, Deps{})
	if bare.Stop != nil || bare.Status != nil {
		t.Fatal("bare specialist should have no stop/status")
	}
}

func TestRunStatusWords(t *testing.T) {
	for raw, want := range map[string]string{
		"queued": "pending", "scripting": "pending", "running": "running", "rendering": "running",
		"cancelled": "stopped", "done": "completed", "published": "completed", "budget_exceeded": "failed",
		"failed": "failed", "resuming": "running",
	} {
		if got := agentmodule.RunStatus(raw); got != want {
			t.Errorf("%s: got %s want %s", raw, got, want)
		}
	}
}

func TestTaskRunState(t *testing.T) {
	msg := "quota"
	for status, want := range map[string]string{
		model.TaskRunStatusQueued: jobs.StatusPending, model.TaskRunStatusRunning: jobs.StatusRunning,
		model.TaskRunStatusAwaitingApproval: jobs.StatusRunning, model.TaskRunStatusPaused: jobs.StatusPaused,
		model.TaskRunStatusStopped: jobs.StatusStopped, model.TaskRunStatusCompleted: jobs.StatusCompleted,
		model.TaskRunStatusFailed: jobs.StatusFailed,
	} {
		st := taskRunState(&model.TaskRun{Status: status, ErrorMessage: &msg})
		if st.Status != want {
			t.Errorf("%s: %s", status, st.Status)
		}
	}
	if st := taskRunState(&model.TaskRun{Status: model.TaskRunStatusFailed, ErrorMessage: &msg}); st.Error != "quota" {
		t.Fatalf("failed run error: %q", st.Error)
	}
}

func TestRetryRelaunchesWithSameInput(t *testing.T) {
	l := &fakeLauncher{job: uuid.New()}
	retry := retry(Deps{Launcher: l})
	agent, project, task, by := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	in, _ := json.Marshal(LaunchInput{AgentID: agent, ProjectID: project, Values: map[string]string{"topic": "hiring"}, Source: "chat"})
	j := &jobs.Job{OrgID: uuid.New(), Input: in, BoardTaskID: &task}
	id, err := retry(context.Background(), j, by)
	if err != nil || id != l.job {
		t.Fatalf("retry: %v %v", id, err)
	}
	if l.got.AgentID != agent || l.got.ProjectID != project || l.got.UserID != by || *l.got.TaskID != task ||
		l.got.Values["topic"] != "hiring" || l.got.Source != "chat" {
		t.Fatalf("launch request: %+v", l.got)
	}
	_, err = retry(context.Background(), &jobs.Job{}, by)
	if !jobs.IsInvalid(err) {
		t.Fatalf("no input: %v", err)
	}
	var inv *jobs.InvalidError
	if !errors.As(err, &inv) {
		t.Fatal("want InvalidError")
	}
}

func TestSpecialistDriverPauseHooks(t *testing.T) {
	var paused, resumed uuid.UUID
	allowed := true
	mod := agentmodule.Module{
		Builtin: "pausable",
		Pause: func(_ context.Context, _, runID uuid.UUID) error {
			if !allowed {
				return agentmodule.Refuse("This run is restarting a server; pause after it.")
			}
			paused = runID
			return nil
		},
		Resume:   func(_ context.Context, _, runID uuid.UUID) error { resumed = runID; return nil },
		CanPause: func(context.Context, uuid.UUID, uuid.UUID) bool { return allowed },
	}
	d := specialistDriver(mod, Deps{})
	run := uuid.New()
	j := &jobs.Job{ID: uuid.New(), OrgID: uuid.New(), RunID: &run}
	ctx := context.Background()

	if !d.CanPause(ctx, j) {
		t.Fatal("CanPause should follow the module")
	}
	if err := d.Pause(ctx, j, nil); err != nil || paused != run {
		t.Fatalf("pause: %v", err)
	}
	if err := d.Resume(ctx, j, nil); err != nil || resumed != run {
		t.Fatalf("resume: %v", err)
	}

	allowed = false
	if d.CanPause(ctx, j) {
		t.Fatal("CanPause false from the module")
	}
	err := d.Pause(ctx, j, nil)
	if !jobs.IsInvalid(err) || err.Error() != "This run is restarting a server; pause after it." {
		t.Fatalf("refusal should be a 409 with its reason: %v", err)
	}

	// Before the run exists there is nothing to pause.
	if d.CanPause(ctx, &jobs.Job{}) {
		t.Fatal("no run, no pause")
	}

	// Only one of the two hooks: not offered.
	half := specialistDriver(agentmodule.Module{Builtin: "half", Pause: mod.Pause}, Deps{})
	if half.Pause != nil || half.CanPause != nil {
		t.Fatal("pause without resume must not be offered")
	}
}
