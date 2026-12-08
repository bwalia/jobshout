package jobs_test

import (
	"context"
	"errors"
	"testing"
	"time"

	. "github.com/jobshout/server/internal/jobs" //nolint:revive // tests read like the package
)

func TestTrackCompletesAndFails(t *testing.T) {
	f := newFixture(t)
	ctx, id, finish := f.tracker.Track(context.Background(), Spec{OrgID: f.org, UserID: f.owner.UserID, Title: "Image", Type: TypeImage})
	if From(ctx) != id {
		t.Fatal("ctx should carry the job")
	}
	finish(nil, Result{URL: "/i.png", Label: "Open image"})
	finish(errors.New("ignored"), nil) // only the first counts
	if j := f.job(t, id); j.Status != StatusCompleted || j.RunKind != KindLocal {
		t.Fatalf("completed: %+v", j)
	}

	_, id2, finish2 := f.tracker.Track(context.Background(), Spec{OrgID: f.org, UserID: f.owner.UserID, Title: "Chat"})
	finish2(errors.New("model offline"), nil)
	if j := f.job(t, id2); j.Status != StatusFailed || j.ErrorMessage != "model offline" {
		t.Fatalf("failed: %+v", j)
	}
}

func TestTrackStopCancelsTheWork(t *testing.T) {
	f := newFixture(t)
	ctx, id, finish := f.tracker.Track(context.Background(), Spec{OrgID: f.org, UserID: f.owner.UserID, Title: "Schedule"})
	f.tracker.Flush()
	if _, err := f.svc.Do(context.Background(), f.owner, id, ActionStop); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("stop on this replica should cancel the work at once")
	}
	if !errors.Is(context.Cause(ctx), ErrStopped) {
		t.Fatalf("cause = %v", context.Cause(ctx))
	}
	// The work unwinds with ctx's error; the job stays stopped.
	finish(ctx.Err(), nil)
	if j := f.job(t, id); j.Status != StatusStopped {
		t.Fatalf("status = %s", j.Status)
	}
}

func TestTrackStopFromAnotherReplica(t *testing.T) {
	f := newFixture(t)
	tr := NewTracker(f.store, nil, Options{WatchInterval: 10 * time.Millisecond})
	t.Cleanup(tr.Close)
	ctx, id, finish := tr.Track(context.Background(), Spec{OrgID: f.org, UserID: f.owner.UserID, Title: "Turn"})
	defer finish(nil, nil)
	tr.Flush()
	// Another replica has no cancel for it: it only marks the job stopped.
	if _, err := f.store.SetStatus(context.Background(), id, Change{To: StatusStopped, From: ActiveStatuses}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("the watcher should cancel work stopped elsewhere")
	}
}

func TestTrackWithNoTracker(t *testing.T) {
	ctx, id, finish := (*Tracker)(nil).Track(context.Background(), Spec{Title: "x"})
	if From(ctx) != id || ctx.Err() != nil {
		t.Fatal("no tracker: plain ctx with the id")
	}
	finish(nil, nil)
}

func TestTrackStoppingAParentStopsTheChild(t *testing.T) {
	f := newFixture(t)
	parent, pid, finishParent := f.tracker.Track(context.Background(), Spec{OrgID: f.org, UserID: f.owner.UserID, Title: "Chat"})
	child, cid, finishChild := f.tracker.Track(parent, Spec{OrgID: f.org, UserID: f.owner.UserID, Title: "Image", Type: TypeImage})
	f.tracker.Flush()
	if _, err := f.svc.Do(context.Background(), f.owner, pid, ActionStop); err != nil {
		t.Fatal(err)
	}
	select {
	case <-child.Done():
	case <-time.After(time.Second):
		t.Fatal("stopping the parent should cancel the child's work")
	}
	finishChild(child.Err(), nil)
	finishParent(parent.Err(), nil)
	if j := f.job(t, cid); j.Status != StatusStopped {
		t.Fatalf("child status = %s; want stopped, not left running", j.Status)
	}
}
