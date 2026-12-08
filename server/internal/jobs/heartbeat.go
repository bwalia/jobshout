package jobs

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

// OrphanMessage is what a task left behind by a server that went away says.
const OrphanMessage = "Interrupted: the server running this task restarted or went away. Use Retry to run it again."

// Live marks job id as being worked on by this process until end is called:
// its heartbeat is written now and every HeartbeatEvery. A task whose
// heartbeat stops (the process died: a deploy, a crash, an OOM kill) is
// failed by the reconciler after OrphanAfter instead of showing "running"
// for ever. Work that resumes itself after a restart (courses, articles,
// videos) does not call Live and is left to its own recovery.
func Live(id uuid.UUID) (end func()) { return std.Load().Live(id) }

// LiveRun is Live for the job linked to run runID of kind kind, for work
// that knows its run but not its job.
func LiveRun(kind string, runID uuid.UUID) (end func()) { return std.Load().LiveRun(kind, runID) }

// Live: see the package-level Live.
func (t *Tracker) Live(id uuid.UUID) func() {
	if t == nil || id == uuid.Nil {
		return func() {}
	}
	return t.live("beat", func(ctx context.Context) error { return t.store.Beat(ctx, id) })
}

// LiveRun: see the package-level LiveRun.
func (t *Tracker) LiveRun(kind string, runID uuid.UUID) func() {
	if t == nil || kind == "" || runID == uuid.Nil {
		return func() {}
	}
	return t.live("beat-run", func(ctx context.Context) error { return t.store.BeatRun(ctx, kind, runID) })
}

func (t *Tracker) live(name string, beat func(ctx context.Context) error) func() {
	t.enqueue(op{name: name, fn: beat})
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(t.opts.HeartbeatEvery)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.done:
				return
			case <-tick.C:
				t.enqueue(op{name: name, fn: beat})
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(done) }) }
}
