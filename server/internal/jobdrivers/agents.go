// Package jobdrivers registers the jobs.Driver of each kind of work: one per
// specialist in the agent registry, and one for the generic agent run.
//
// Specialists are iterated, not switched on: a specialist's Stop, status and
// result come from the hooks it registered (agentmodule.Module Cancel and
// Status). See .claude/rules/agent-modules.md.
package jobdrivers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
	"github.com/jobshout/server/internal/tasklaunch"
)

// KindTaskRun is the run kind of an agent with no specialist module.
const KindTaskRun = "task_run"

// Launcher starts an agent (tasklaunch.Service).
type Launcher interface {
	Launch(ctx context.Context, req tasklaunch.Request) (*tasklaunch.Result, error)
}

// Board moves a board task (the Kanban card an agent launch made).
type Board interface {
	Transition(ctx context.Context, id uuid.UUID, status string, changedBy *uuid.UUID) error
}

// Deps are what the agent drivers need.
type Deps struct {
	Runs     service.TaskRunControl
	Launcher Launcher
	Board    Board
}

// RegisterAgents registers a driver for every specialist and for task_run.
func RegisterAgents(d Deps) {
	for _, m := range agentmodule.All() {
		jobs.RegisterDriver(m.Builtin, specialistDriver(m, d))
	}
	jobs.RegisterDriver(KindTaskRun, taskRunDriver(d))
}

func specialistDriver(m agentmodule.Module, d Deps) jobs.Driver {
	drv := jobs.Driver{Retry: retry(d)}
	if m.Cancel != nil {
		cancel := m.Cancel
		drv.Stop = func(ctx context.Context, j *jobs.Job, by *uuid.UUID) error {
			if j.RunID == nil {
				return nil
			}
			if err := cancel(ctx, j.OrgID, *j.RunID); err != nil {
				return err
			}
			if d.Board != nil && j.BoardTaskID != nil {
				_ = d.Board.Transition(ctx, *j.BoardTaskID, "todo", by)
			}
			return nil
		}
	}
	if m.Abandon != nil {
		abandon := m.Abandon
		drv.Abandon = func(ctx context.Context, j *jobs.Job, reason string) error {
			if j.RunID == nil {
				return nil
			}
			return abandon(ctx, j.OrgID, *j.RunID, reason)
		}
	}
	if m.Pause != nil && m.Resume != nil {
		pause, resume, can := m.Pause, m.Resume, m.CanPause
		drv.CanPause = func(ctx context.Context, j *jobs.Job) bool {
			if j.RunID == nil {
				return false
			}
			return can == nil || can(ctx, j.OrgID, *j.RunID)
		}
		drv.Pause = func(ctx context.Context, j *jobs.Job, _ *uuid.UUID) error {
			if j.RunID == nil {
				return &jobs.InvalidError{Reason: "This task hasn't started its run yet."}
			}
			return refused(pause(ctx, j.OrgID, *j.RunID))
		}
		drv.Resume = func(ctx context.Context, j *jobs.Job, _ *uuid.UUID) error {
			if j.RunID == nil {
				return &jobs.InvalidError{Reason: "This task has no run to resume."}
			}
			return refused(resume(ctx, j.OrgID, *j.RunID))
		}
	}
	if m.Status != nil {
		status := m.Status
		drv.Status = func(ctx context.Context, j *jobs.Job) (*jobs.State, error) {
			if j.RunID == nil {
				return nil, nil
			}
			rs, err := status(ctx, j.OrgID, *j.RunID)
			if err != nil || rs == nil {
				return nil, err
			}
			st := &jobs.State{
				Status:   agentmodule.RunStatus(rs.Status),
				Progress: rs.Progress,
				Message:  rs.Message,
				Error:    rs.Error,
			}
			if rs.ResultURL != "" {
				st.Result = jobs.Result{URL: rs.ResultURL, Label: rs.ResultLabel}
			}
			return st, nil
		}
	}
	return drv
}

func taskRunDriver(d Deps) jobs.Driver {
	latest := func(ctx context.Context, j *jobs.Job) (*model.TaskRun, error) {
		if d.Runs == nil || j.BoardTaskID == nil {
			return nil, errors.New("this task has no agent run")
		}
		run, err := d.Runs.LatestRun(ctx, *j.BoardTaskID)
		if err != nil {
			return nil, err
		}
		if run == nil {
			return nil, errors.New("this task has no agent run")
		}
		return run, nil
	}
	return jobs.Driver{
		CanPause: func(ctx context.Context, j *jobs.Job) bool {
			run, err := latest(ctx, j)
			return err == nil && d.Runs.CanPause(ctx, run)
		},
		Pause: func(ctx context.Context, j *jobs.Job, _ *uuid.UUID) error {
			run, err := latest(ctx, j)
			if err != nil {
				return err
			}
			_, err = d.Runs.PauseRun(ctx, run)
			return asInvalid(err)
		},
		Resume: func(ctx context.Context, j *jobs.Job, _ *uuid.UUID) error {
			run, err := latest(ctx, j)
			if err != nil {
				return err
			}
			_, err = d.Runs.ResumeRun(ctx, run)
			return asInvalid(err)
		},
		Stop: func(ctx context.Context, j *jobs.Job, by *uuid.UUID) error {
			run, err := latest(ctx, j)
			if err != nil {
				return err
			}
			if !model.IsActiveRunStatus(run.Status) {
				return nil
			}
			_, err = d.Runs.StopRun(ctx, run, by)
			return err
		},
		Status: func(ctx context.Context, j *jobs.Job) (*jobs.State, error) {
			run, err := latest(ctx, j)
			if err != nil {
				return nil, nil
			}
			return taskRunState(run), nil
		},
		Retry: retry(d),
	}
}

// taskRunState maps a task run onto a job state.
func taskRunState(run *model.TaskRun) *jobs.State {
	st := &jobs.State{}
	switch run.Status {
	case model.TaskRunStatusQueued:
		st.Status = jobs.StatusPending
	case model.TaskRunStatusRunning:
		st.Status = jobs.StatusRunning
	case model.TaskRunStatusAwaitingApproval:
		st.Status, st.Message = jobs.StatusRunning, "Waiting for your approval"
	case model.TaskRunStatusPaused:
		st.Status = jobs.StatusPaused
	case model.TaskRunStatusStopped:
		st.Status = jobs.StatusStopped
	case model.TaskRunStatusCompleted:
		st.Status = jobs.StatusCompleted
	case model.TaskRunStatusFailed:
		st.Status = jobs.StatusFailed
		if run.ErrorMessage != nil {
			st.Error = *run.ErrorMessage
		}
	default:
		st.Status = jobs.StatusRunning
	}
	return st
}

// refused turns a specialist's Refuse into a 409 with its reason.
func refused(err error) error {
	var r *agentmodule.RefusedError
	if errors.As(err, &r) {
		return &jobs.InvalidError{Reason: r.Reason}
	}
	return err
}

func asInvalid(err error) error {
	if err != nil && service.IsInvalidRunTransition(err) {
		return &jobs.InvalidError{Reason: err.Error()}
	}
	return err
}

// LaunchInput is what an agent job stores as its input, enough to launch it
// again.
type LaunchInput struct {
	AgentID   uuid.UUID         `json:"agent_id"`
	AgentName string            `json:"agent_name,omitempty"`
	ProjectID uuid.UUID         `json:"project_id"`
	Values    map[string]string `json:"values,omitempty"`
	Source    string            `json:"source,omitempty"`
}

// retry launches the same agent with the same values. It reuses the board
// task when it still exists, so the run lands on the same card.
func retry(d Deps) func(ctx context.Context, j *jobs.Job, by uuid.UUID) (uuid.UUID, error) {
	return func(ctx context.Context, j *jobs.Job, by uuid.UUID) (uuid.UUID, error) {
		if d.Launcher == nil {
			return uuid.Nil, errors.New("retry is not available")
		}
		var in LaunchInput
		if len(j.Input) == 0 || json.Unmarshal(j.Input, &in) != nil || in.AgentID == uuid.Nil {
			return uuid.Nil, &jobs.InvalidError{Reason: "This task didn't record what it was asked to do, so it can't be retried."}
		}
		req := tasklaunch.Request{
			OrgID: j.OrgID, UserID: by, AgentID: in.AgentID, ProjectID: in.ProjectID,
			TaskID: j.BoardTaskID, Values: in.Values, Source: in.Source,
		}
		res, err := d.Launcher.Launch(ctx, req)
		if err != nil {
			return uuid.Nil, fmt.Errorf("retry: %w", err)
		}
		if res == nil || res.JobID == nil {
			return uuid.Nil, errors.New("retry started, but its task was not recorded")
		}
		return *res.JobID, nil
	}
}
