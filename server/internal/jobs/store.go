package jobs

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Store persists jobs. internal/repository implements it on Postgres.
type Store interface {
	Insert(ctx context.Context, j *Job) error
	// Get returns a job that is not deleted, or ErrNotFound.
	Get(ctx context.Context, id uuid.UUID) (*Job, error)
	List(ctx context.Context, f Filter) (*Page, error)
	// Counts is the number of jobs per status in f, ignoring f.Statuses.
	Counts(ctx context.Context, f Filter) (map[string]int, error)
	Sources(ctx context.Context, s Scope) ([]string, error)
	// FinishedPerDay counts jobs that completed or failed at or after from,
	// per calendar day in loc. Days with none are absent; the service fills
	// them in.
	FinishedPerDay(ctx context.Context, s Scope, from time.Time, loc *time.Location) (map[string]DayCount, error)
	Events(ctx context.Context, id uuid.UUID, limit int) ([]Event, error)
	// UsageByAgent is, per agent with jobs in s, when it last ran and how
	// many runs (and failures) it has. Deleted jobs still count as use.
	UsageByAgent(ctx context.Context, s Scope) ([]AgentUse, error)

	// Link records what runs the job once the feature knows it.
	Link(ctx context.Context, id uuid.UUID, runKind string, runID *uuid.UUID, canPause bool) error
	// Progress updates an active job's progress; nil pct keeps the number.
	Progress(ctx context.Context, id uuid.UUID, pct *int, msg string) error
	// SetStatus applies c if the job is in c.From; ok is false when it was
	// not (already stopped, finished or deleted).
	SetStatus(ctx context.Context, id uuid.UUID, c Change) (bool, error)
	// RequestControl asks a running job to pause or stop at its next check.
	RequestControl(ctx context.Context, id uuid.UUID, sig Signal, by *uuid.UUID) (bool, error)
	// PollControl is what a worker sees: the pending request and the status.
	// A missing or deleted job reads as stopped.
	PollControl(ctx context.Context, id uuid.UUID) (Signal, string, error)
	SaveCheckpoint(ctx context.Context, id uuid.UUID, checkpoint json.RawMessage) error
	// ClaimResume moves a paused job to running once and returns its
	// checkpoint; ok is false if another resume got there first.
	ClaimResume(ctx context.Context, id uuid.UUID, by *uuid.UUID) (json.RawMessage, bool, error)
	SoftDelete(ctx context.Context, id uuid.UUID, by *uuid.UUID) error
	AddEvent(ctx context.Context, id uuid.UUID, ev Event) error

	// Active lists active jobs that a driver reports on (run_kind set),
	// oldest update first.
	ActiveLinked(ctx context.Context, limit int) ([]Job, error)
	// ActiveByBoardTask lists the active jobs of a board task.
	ActiveByBoardTask(ctx context.Context, taskID uuid.UUID) ([]Job, error)
	// Finished lists jobs in s that finished after since (for toasts).
	Finished(ctx context.Context, s Scope, since time.Time, limit int) ([]Job, error)
	// Stale lists running or pending jobs not updated since before, leaving
	// out jobs with a heartbeat (Orphaned judges those).
	Stale(ctx context.Context, before time.Time, limit int) ([]Job, error)

	// Beat records that an active job is still being worked on.
	Beat(ctx context.Context, id uuid.UUID) error
	// BeatRun is Beat for the active job linked to run runID of kind kind.
	BeatRun(ctx context.Context, kind string, runID uuid.UUID) error
	// Orphaned lists running or pending jobs whose last heartbeat is older
	// than before: the process working on them is gone.
	Orphaned(ctx context.Context, before time.Time, limit int) ([]Job, error)
}
