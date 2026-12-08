package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/runcontrol"
)

// Run kinds of the work that has its own run row and shows in the Tasks menu
// with a driver (internal/jobdrivers). The job's id is the run's id.
const (
	RunKindWorkflow   = "workflow"
	RunKindGoal       = "goal"
	RunKindMultiAgent = "multi_agent"
)

// runWatchInterval is how often a run executing here reads its row to see
// whether it was stopped from another replica.
const runWatchInterval = 3 * time.Second

// watchedRuns holds the cancel of every run executing in this process, so Stop
// cancels it mid-call on this replica, and watches each run's row so a Stop
// served by another replica cancels it within runWatchInterval.
type watchedRuns struct {
	mu sync.Mutex
	m  map[uuid.UUID]context.CancelCauseFunc
	// every overrides runWatchInterval (tests).
	every time.Duration
}

// begin runs id under a context cancelled (cause runcontrol.ErrStopped) when
// stop(id) is called here or stopped reports true. Call end when the run
// returns.
func (l *watchedRuns) begin(parent context.Context, id uuid.UUID, stopped func(ctx context.Context) bool) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	l.mu.Lock()
	if l.m == nil {
		l.m = map[uuid.UUID]context.CancelCauseFunc{}
	}
	l.m[id] = cancel
	l.mu.Unlock()

	every := l.every
	if every <= 0 {
		every = runWatchInterval
	}
	done := make(chan struct{})
	// The run's job has the run's id. Its heartbeat tells the reconciler
	// the run is still executing somewhere; if this process dies, the run is
	// failed instead of showing "running" for ever.
	endLive := jobs.Live(id)
	if stopped != nil {
		go func() {
			t := time.NewTicker(every)
			defer t.Stop()
			for {
				select {
				case <-done:
					return
				case <-ctx.Done():
					return
				case <-t.C:
					pctx, pcancel := context.WithTimeout(context.Background(), 3*time.Second)
					s := stopped(pctx)
					pcancel()
					if s {
						cancel(runcontrol.ErrStopped)
						return
					}
				}
			}
		}()
	}
	var once sync.Once
	return ctx, func() {
		once.Do(func() {
			endLive()
			close(done)
			l.mu.Lock()
			delete(l.m, id)
			l.mu.Unlock()
			cancel(nil)
		})
	}
}

// stop cancels run id if it executes in this process.
func (l *watchedRuns) stop(id uuid.UUID) {
	l.mu.Lock()
	cancel := l.m[id]
	l.mu.Unlock()
	if cancel != nil {
		cancel(runcontrol.ErrStopped)
	}
}

// stoppedByUser reports whether ctx ended because a person stopped the run
// (from the Tasks menu, here or on another replica).
func stoppedByUser(ctx context.Context) bool {
	if ctx.Err() == nil {
		return false
	}
	cause := context.Cause(ctx)
	return errors.Is(cause, runcontrol.ErrStopped) || errors.Is(cause, jobs.ErrStopped)
}

// pauseRequested is the between-steps check of a run tracked as a job: true
// when a person pressed Pause in the Tasks menu. Only a pause is read here;
// a stop reaches the run through its row (watchedRuns), never through a
// missing or late job row, so tracking can't stop real work.
func pauseRequested(ctx context.Context) bool {
	return ctx.Err() == nil && jobs.Check(ctx) == jobs.Pause
}

// userRef is id as a pointer, nil for uuid.Nil (runs the scheduler starts
// for a schedule with no creator).
func userRef(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// clipTitle shortens s for a job title.
func clipTitle(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func stepPct(done, total int) *int {
	if total <= 0 {
		return nil
	}
	p := done * 100 / total
	if p > 99 {
		p = 99 // 100 is for a finished run
	}
	return &p
}
