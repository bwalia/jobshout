package jobs

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
)

// KindLocal is the run kind of work Track runs: work in this process that
// stops when its context is cancelled (a chat turn, an image, a schedule
// fired by hand). Stop cancels it at once on this replica; a replica that
// doesn't hold it marks the job stopped and the work's own watcher cancels
// it within WatchInterval.
const KindLocal = "local"

// ErrStopped is the cancel cause of work stopped from the Tasks menu.
var ErrStopped = errors.New("stopped from Tasks")

// Finish ends work started with Track: err nil completes the job with
// result; an error fails it, unless the job was stopped, which stays
// stopped. Safe to call more than once; only the first counts.
type Finish func(err error, result any)

var (
	localMu    sync.Mutex
	localWork  = map[uuid.UUID]context.CancelCauseFunc{}
	driverOnce sync.Mutex
)

// ensureLocalDriver registers the KindLocal driver (again after a test's
// ResetDrivers).
func ensureLocalDriver() {
	driverOnce.Lock()
	defer driverOnce.Unlock()
	if _, ok := LookupDriver(KindLocal); ok {
		return
	}
	RegisterDriver(KindLocal, Driver{
		Stop: func(_ context.Context, j *Job, _ *uuid.UUID) error {
			localMu.Lock()
			cancel := localWork[j.ID]
			localMu.Unlock()
			if cancel != nil {
				cancel(ErrStopped)
			}
			return nil
		},
	})
}

// Track records s as a running job and returns a context that is cancelled
// (with cause ErrStopped) when the job is stopped from the Tasks menu, on
// this replica or another. Run the work under the returned context and call
// finish when it ends. Tracking never fails the work: with no tracker set
// the context is only ctx with the job id.
func Track(ctx context.Context, s Spec) (context.Context, uuid.UUID, Finish) {
	return std.Load().Track(ctx, s)
}

// Track is the Tracker form of the package-level Track.
func (t *Tracker) Track(ctx context.Context, s Spec) (context.Context, uuid.UUID, Finish) {
	if t == nil {
		ctx, id := t.Start(ctx, s)
		return ctx, id, func(error, any) {}
	}
	ensureLocalDriver()
	if s.ID == uuid.Nil {
		s.ID = uuid.New()
	}
	s.RunKind = KindLocal
	id := s.ID
	s.RunID = &id
	ctx, _ = t.Start(ctx, s)
	wctx, cancel := context.WithCancelCause(ctx)

	localMu.Lock()
	localWork[id] = cancel
	localMu.Unlock()

	done := make(chan struct{})
	go t.watch(wctx, id, cancel, done)
	// Work that dies with this process is failed by the reconciler.
	endLive := t.Live(id)

	var once sync.Once
	finish := func(err error, result any) {
		once.Do(func() {
			endLive()
			close(done)
			localMu.Lock()
			delete(localWork, id)
			localMu.Unlock()
			stopped := errors.Is(context.Cause(wctx), ErrStopped)
			cancel(nil)
			switch {
			case stopped:
				// Stopped from the Tasks menu, this job or the one whose work
				// started it (a chat turn's picture): a late error or result is
				// not recorded over it. Stopping is a no-op on a job already
				// stopped (SetStatus only moves active jobs).
				t.stopWith(id, "Stopped with the task that started it")
			case err != nil:
				t.Fail(id, err.Error())
			default:
				t.Complete(id, result)
			}
		})
	}
	return wctx, id, finish
}

// stopWith moves an active job to stopped: work cancelled by a stop of the
// job it ran inside.
func (t *Tracker) stopWith(id uuid.UUID, msg string) {
	c := Change{To: StatusStopped, From: ActiveStatuses, Message: msg}
	t.enqueue(op{name: "stop", fn: func(ctx context.Context) error {
		_, err := t.store.SetStatus(ctx, id, c)
		return err
	}})
}

// watch cancels the work when its job is stopped from another replica.
func (t *Tracker) watch(ctx context.Context, id uuid.UUID, cancel context.CancelCauseFunc, done <-chan struct{}) {
	tick := time.NewTicker(t.opts.WatchInterval)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-tick.C:
			// Check with a context that isn't the work's, so a cancelled
			// request doesn't read as a stop.
			if t.Check(WithJob(context.Background(), id)) == Stop {
				cancel(ErrStopped)
				return
			}
		}
	}
}
