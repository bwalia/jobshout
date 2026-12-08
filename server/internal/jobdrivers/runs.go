package jobdrivers

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/service"
)

// RunDeps are the services whose runs have a row of their own (workflow
// runs, autonomous goals, sprint jobs). Each records its job when a run
// starts, with the job's id = the run's id. Nil services are skipped.
type RunDeps struct {
	Workflows  service.RunJobControl
	Goals      service.RunJobControl
	MultiAgent service.RunJobControl
}

// RegisterRuns registers the driver of each run kind in d.
func RegisterRuns(d RunDeps) {
	for kind, rc := range map[string]service.RunJobControl{
		service.RunKindWorkflow:   d.Workflows,
		service.RunKindGoal:       d.Goals,
		service.RunKindMultiAgent: d.MultiAgent,
	} {
		if rc != nil {
			jobs.RegisterDriver(kind, runDriver(rc))
		}
	}
}

// runDriver drives a run through its service. Pause has no hook: the Tasks
// menu records the request on the job, and the run reads it between steps
// (jobs.Check), saves what it has and ends paused; Status then reports it.
func runDriver(rc service.RunJobControl) jobs.Driver {
	return jobs.Driver{
		Status: func(ctx context.Context, j *jobs.Job) (*jobs.State, error) {
			if j.RunID == nil {
				return nil, nil
			}
			return rc.RunState(ctx, j.OrgID, *j.RunID)
		},
		Stop: func(ctx context.Context, j *jobs.Job, by *uuid.UUID) error {
			if j.RunID == nil {
				return nil
			}
			return asInvalid(rc.StopRun(ctx, j.OrgID, *j.RunID, by))
		},
		Abandon: func(ctx context.Context, j *jobs.Job, reason string) error {
			if j.RunID == nil {
				return nil
			}
			return rc.AbandonRun(ctx, j.OrgID, *j.RunID, reason)
		},
		Resume: func(ctx context.Context, j *jobs.Job, by *uuid.UUID) error {
			if j.RunID == nil {
				return &jobs.InvalidError{Reason: "This task has no run to resume."}
			}
			return asInvalid(rc.ResumeRun(ctx, j.OrgID, *j.RunID, by, j.Checkpoint))
		},
		Retry: func(ctx context.Context, j *jobs.Job, by uuid.UUID) (uuid.UUID, error) {
			if j.RunID == nil {
				return uuid.Nil, &jobs.InvalidError{Reason: "This task has no run to retry."}
			}
			id, err := rc.RetryRun(ctx, j.OrgID, *j.RunID, by)
			if err != nil {
				return uuid.Nil, asInvalid(err)
			}
			if id == uuid.Nil {
				return uuid.Nil, errors.New("retry started, but its task was not recorded")
			}
			return id, nil
		},
	}
}
