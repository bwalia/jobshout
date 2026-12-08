package jobs

import (
	"context"
	"sync"

	"github.com/google/uuid"
)

// State is a driver's report on the work behind a job.
type State struct {
	// Status is one of the six job statuses.
	Status   string
	Progress *int
	Message  string
	Error    string
	// Result is stored on a completed job: a Result, or any JSON value.
	Result any
}

// Driver is what controls one kind of work. Every field is optional: a nil
// Pause means pause is a request the worker polls (Check); a nil Stop means
// stopping only marks the job stopped and the worker sees it at its next
// Check; a nil Resume or Retry means the job can't be resumed or retried.
type Driver struct {
	// CanPause reports whether this job's work honours a pause.
	CanPause func(ctx context.Context, j *Job) bool
	Pause    func(ctx context.Context, j *Job, by *uuid.UUID) error
	// Resume continues a job the service has already moved back to running;
	// j.Checkpoint is what the work saved when it paused.
	Resume func(ctx context.Context, j *Job, by *uuid.UUID) error
	// Stop ends the work. The job is already stopped when it is called.
	Stop func(ctx context.Context, j *Job, by *uuid.UUID) error
	// Retry starts the same work again with the same input, as a new job,
	// and returns that job's id.
	Retry func(ctx context.Context, j *Job, by uuid.UUID) (uuid.UUID, error)
	// Status reports the work's current state; the reconciler copies it to
	// the job. Nil means the work reports by itself.
	Status func(ctx context.Context, j *Job) (*State, error)
	// Abandon records on the work's own run that it was left behind by a
	// server that went away (its heartbeat stopped), so the feature's page
	// stops showing it running. reason is OrphanMessage. The job itself is
	// failed by the reconciler.
	Abandon func(ctx context.Context, j *Job, reason string) error
}

var (
	driverMu sync.RWMutex
	drivers  = map[string]Driver{}
)

// RegisterDriver sets the driver for run kind kind.
func RegisterDriver(kind string, d Driver) {
	if kind == "" {
		return
	}
	driverMu.Lock()
	drivers[kind] = d
	driverMu.Unlock()
}

// LookupDriver returns the driver for kind.
func LookupDriver(kind string) (Driver, bool) {
	if kind == "" {
		return Driver{}, false
	}
	driverMu.RLock()
	defer driverMu.RUnlock()
	d, ok := drivers[kind]
	return d, ok
}

// ResetDrivers removes every driver (tests).
func ResetDrivers() {
	driverMu.Lock()
	drivers = map[string]Driver{}
	driverMu.Unlock()
}
