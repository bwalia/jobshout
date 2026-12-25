package service

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/model"
)

// An OOM kill at 09:03 lost the day's scheduled article: the run was marked
// failed and nothing started it again.
func TestReapOrphans_RetriesAScheduledRunOnce(t *testing.T) {
	run := aRun(uuid.New(), model.BlogRunStatusRunning, "one")
	run.Source, run.Attempt = blogSourceSchedule, 1
	svc, store, w := blogPauseSvc(run)
	store.stale = []*model.BlogRun{run}

	if n, err := svc.ReapOrphans(context.Background()); err != nil || n != 1 {
		t.Fatalf("ReapOrphans = %d, %v; want 1, nil", n, err)
	}
	got := waitBlogStatus(t, store, model.BlogRunStatusCompleted)
	if got.Attempt != 2 {
		t.Errorf("attempt = %d, want 2", got.Attempt)
	}
	if w.callCount() != 1 {
		t.Errorf("writer ran %d times, want 1", w.callCount())
	}
}

func TestReapOrphans_LeavesOtherRunsFailed(t *testing.T) {
	for name, c := range map[string]struct {
		source  string
		attempt int
	}{
		"already retried":      {blogSourceSchedule, 2},
		"launched by a person": {"api", 1},
	} {
		t.Run(name, func(t *testing.T) {
			run := aRun(uuid.New(), model.BlogRunStatusRunning, "one")
			run.Source, run.Attempt = c.source, c.attempt
			svc, store, w := blogPauseSvc(run)
			store.stale = []*model.BlogRun{run}

			if _, err := svc.ReapOrphans(context.Background()); err != nil {
				t.Fatal(err)
			}
			got := store.snapshot()
			if got.Status != model.BlogRunStatusFailed || got.Attempt != c.attempt || w.callCount() != 0 {
				t.Errorf("status %q attempt %d writer calls %d; want failed, %d, 0", got.Status, got.Attempt, w.callCount(), c.attempt)
			}
		})
	}
}
