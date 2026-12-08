package service

import (
	"context"
	"errors"
	"sync"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/engine"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/runcontrol"
	"github.com/jobshout/server/internal/tools"
)

// ErrInvalidRunTransition is a pause, resume or stop the run's current status
// does not allow. Its message says why, for a 409.
type ErrInvalidRunTransition struct{ Reason string }

func (e *ErrInvalidRunTransition) Error() string { return e.Reason }

// IsInvalidRunTransition reports whether err is an ErrInvalidRunTransition.
func IsInvalidRunTransition(err error) bool {
	var t *ErrInvalidRunTransition
	return errors.As(err, &t)
}

func invalidTransition(reason string) error { return &ErrInvalidRunTransition{Reason: reason} }

// TaskRunControl pauses, resumes and stops task runs. Callers have already
// checked the caller may act on the run's task.
type TaskRunControl interface {
	// LatestRun is the task's newest run, or (nil, nil).
	LatestRun(ctx context.Context, taskID uuid.UUID) (*model.TaskRun, error)
	// CanPause reports whether this run's engine honours a pause (only the
	// built-in agent loop checkpoints; sidecar engines can only be stopped).
	CanPause(ctx context.Context, run *model.TaskRun) bool
	// PauseRun asks a running run to pause at its next step. The loop saves a
	// checkpoint and the run becomes paused; until then it reports
	// control_requested = "pause".
	PauseRun(ctx context.Context, run *model.TaskRun) (*model.TaskRun, error)
	// ResumeRun continues a paused run from its checkpoint.
	ResumeRun(ctx context.Context, run *model.TaskRun) (*model.TaskRun, error)
	// StopRun ends a queued, running, paused or awaiting-approval run. The run
	// is stopped at once; a loop in this process is cancelled mid-call, one on
	// another replica stops at its next step.
	StopRun(ctx context.Context, run *model.TaskRun, by *uuid.UUID) (*model.TaskRun, error)
}

func (s *taskRunService) LatestRun(ctx context.Context, taskID uuid.UUID) (*model.TaskRun, error) {
	return s.runRepo.LatestByTask(ctx, taskID)
}

func (s *taskRunService) CanPause(ctx context.Context, run *model.TaskRun) bool {
	agent, err := s.agentRepo.FindByID(ctx, run.AgentID)
	if err != nil || agent == nil {
		return false
	}
	return engine.ResolveEngine(agent, run.Engine, "") == model.EngineGoNative
}

func (s *taskRunService) PauseRun(ctx context.Context, run *model.TaskRun) (*model.TaskRun, error) {
	if run.Status != model.TaskRunStatusRunning {
		return nil, invalidTransition("Only a running task can be paused; this one is " + run.Status + ".")
	}
	if !s.CanPause(ctx, run) {
		return nil, invalidTransition("This agent runs on an engine that can't pause. Stop it instead.")
	}
	ok, err := s.runRepo.RequestControl(ctx, run.ID, string(runcontrol.Pause))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, invalidTransition("The run is no longer running.")
	}
	return s.runRepo.GetByID(ctx, run.ID)
}

func (s *taskRunService) ResumeRun(ctx context.Context, run *model.TaskRun) (*model.TaskRun, error) {
	if run.Status != model.TaskRunStatusPaused {
		return nil, invalidTransition("Only a paused task can be resumed; this one is " + run.Status + ".")
	}
	state, ok, err := s.runRepo.ClaimResume(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, invalidTransition("The run is no longer paused.")
	}
	fresh, err := s.runRepo.GetByID(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	if len(state) == 0 {
		// Paused without a checkpoint should not happen; never restart from
		// scratch silently, so end the run with the reason.
		msg := "Could not resume: no saved progress for this run."
		fresh.ErrorMessage = &msg
		fresh.Status = model.TaskRunStatusFailed
		s.finalize(ctx, fresh)
		return nil, invalidTransition(msg)
	}
	s.syncBoardStatus(ctx, fresh.TaskID, fresh.Status, nil)
	go s.execute(tools.WithOrg(context.Background(), fresh.OrgID), fresh, fresh.AgentID, state)
	s.logger.Info("task run resumed", zap.String("run_id", run.ID.String()))
	return fresh, nil
}

func (s *taskRunService) StopRun(ctx context.Context, run *model.TaskRun, by *uuid.UUID) (*model.TaskRun, error) {
	if !model.IsActiveRunStatus(run.Status) {
		return nil, invalidTransition("This task has already " + finishedWord(run.Status) + ".")
	}
	ok, err := s.runRepo.MarkStopped(ctx, run.ID, by)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, invalidTransition("The run had already finished.")
	}
	s.live.cancel(run.ID)
	if run.Status == model.TaskRunStatusAwaitingApproval && run.ExecutionID != nil {
		// A later decision on the pending approval must not run its tool.
		if _, cerr := s.execSvc.Cancel(ctx, run.OrgID, *run.ExecutionID); cerr != nil {
			s.logger.Warn("stop: cancel awaiting execution", zap.String("run_id", run.ID.String()), zap.Error(cerr))
		}
	}
	stopped, err := s.runRepo.GetByID(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	s.syncBoardStatus(ctx, stopped.TaskID, stopped.Status, by)
	s.logger.Info("task run stopped", zap.String("run_id", run.ID.String()))
	return stopped, nil
}

func finishedWord(status string) string {
	switch status {
	case model.TaskRunStatusStopped:
		return "been stopped"
	case model.TaskRunStatusFailed:
		return "failed"
	default:
		return "finished"
	}
}

// liveRuns is the cancel func of every run executing in this process.
type liveRuns struct {
	mu sync.Mutex
	m  map[uuid.UUID]context.CancelFunc
}

func (l *liveRuns) add(id uuid.UUID, cancel context.CancelFunc) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[uuid.UUID]context.CancelFunc{}
	}
	l.m[id] = cancel
}

func (l *liveRuns) remove(id uuid.UUID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, id)
}

func (l *liveRuns) cancel(id uuid.UUID) {
	l.mu.Lock()
	cancel := l.m[id]
	l.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}
