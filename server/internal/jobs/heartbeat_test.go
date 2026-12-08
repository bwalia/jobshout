package jobs_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/jobs/jobstest"
)

func orphanEnv(t *testing.T) (*jobs.Tracker, *jobstest.MemStore, *jobs.Reconciler) {
	t.Helper()
	jobs.ResetDrivers()
	t.Cleanup(jobs.ResetDrivers)
	st := jobstest.NewMemStore()
	tr := jobs.NewTracker(st, nil, jobs.Options{HeartbeatEvery: 10 * time.Millisecond})
	t.Cleanup(tr.Close)
	rec := jobs.NewReconciler(st, nil, time.Hour, 0)
	rec.OrphanAfter = time.Minute
	return tr, st, rec
}

func status(t *testing.T, st *jobstest.MemStore, id uuid.UUID) *jobs.Job {
	t.Helper()
	j, err := st.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// A task whose heartbeat stopped (its server went away) is failed, and its
// run is marked through the driver so the feature's page agrees.
func TestSweepOrphansFailsAbandonedWork(t *testing.T) {
	tr, st, rec := orphanEnv(t)
	var abandoned uuid.UUID
	var reason string
	jobs.RegisterDriver("thing", jobs.Driver{
		Status: func(context.Context, *jobs.Job) (*jobs.State, error) { return nil, nil },
		Abandon: func(_ context.Context, j *jobs.Job, r string) error {
			abandoned, reason = *j.RunID, r
			return nil
		},
	})
	org := uuid.New()
	run := uuid.New()
	_, id := tr.Start(context.Background(), jobs.Spec{OrgID: org, Title: "Roll"})
	tr.Link(id, "thing", &run)
	end := tr.LiveRun("thing", run)
	tr.Flush()
	end() // the process "dies": no more heartbeats
	if !st.HasBeat(id) {
		t.Fatal("LiveRun should beat the job linked to the run")
	}
	st.SetBeat(id, time.Now().Add(-2*time.Minute))

	rec.SweepOrphans(context.Background())
	j := status(t, st, id)
	if j.Status != jobs.StatusFailed || j.ErrorMessage != jobs.OrphanMessage {
		t.Fatalf("job = %s %v", j.Status, j.ErrorMessage)
	}
	if abandoned != run || reason != jobs.OrphanMessage {
		t.Fatalf("run not abandoned: %v %q", abandoned, reason)
	}
}

// The job is failed even when the run row can't be written.
func TestSweepOrphansFailsEvenWhenAbandonErrors(t *testing.T) {
	tr, st, rec := orphanEnv(t)
	jobs.RegisterDriver("thing", jobs.Driver{
		Abandon: func(context.Context, *jobs.Job, string) error { return errors.New("db down") },
	})
	run := uuid.New()
	_, id := tr.Start(context.Background(), jobs.Spec{OrgID: uuid.New(), Title: "Roll"})
	tr.Link(id, "thing", &run)
	tr.Flush()
	st.SetBeat(id, time.Now().Add(-5*time.Minute))
	rec.SweepOrphans(context.Background())
	if j := status(t, st, id); j.Status != jobs.StatusFailed {
		t.Fatalf("status = %s", j.Status)
	}
}

// Live work with a fresh heartbeat, paused work and work with no heartbeat
// at all (it recovers by itself) are left alone.
func TestSweepOrphansLeavesLiveAndUnbeatenWork(t *testing.T) {
	tr, st, rec := orphanEnv(t)
	ctx := context.Background()
	org := uuid.New()

	_, live := tr.Start(ctx, jobs.Spec{OrgID: org, Title: "live"})
	end := tr.Live(live)
	defer end()

	_, quiet := tr.Start(ctx, jobs.Spec{OrgID: org, Title: "no heartbeat"})

	_, paused := tr.Start(ctx, jobs.Spec{OrgID: org, Title: "paused"})
	tr.Flush()
	st.SetBeat(paused, time.Now().Add(-time.Hour))
	tr.Paused(paused, nil)
	tr.Flush()

	time.Sleep(30 * time.Millisecond) // a few heartbeats
	tr.Flush()
	rec.SweepOrphans(ctx)
	for _, id := range []uuid.UUID{live, quiet} {
		if j := status(t, st, id); j.Status != jobs.StatusRunning {
			t.Errorf("%s: status = %s, want running", j.Title, j.Status)
		}
	}
	if j := status(t, st, paused); j.Status != jobs.StatusPaused {
		t.Errorf("paused: status = %s", j.Status)
	}
}

// Track beats while its work runs; finished work is not swept.
func TestTrackBeats(t *testing.T) {
	tr, st, rec := orphanEnv(t)
	_, id, finish := tr.Track(context.Background(), jobs.Spec{OrgID: uuid.New(), Title: "chat"})
	tr.Flush()
	if !st.HasBeat(id) {
		t.Fatal("Track should beat")
	}
	finish(nil, nil)
	tr.Flush()
	st.SetBeat(id, time.Now().Add(-time.Hour))
	rec.SweepOrphans(context.Background())
	if j := status(t, st, id); j.Status != jobs.StatusCompleted {
		t.Fatalf("status = %s", j.Status)
	}
}
