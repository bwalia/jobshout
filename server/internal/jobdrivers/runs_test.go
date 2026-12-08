package jobdrivers

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/service"
)

// fakeRuns records what the driver asked of the service.
type fakeRuns struct {
	stopped, resumed uuid.UUID
	checkpoint       []byte
	refuse           error
	abandoned        uuid.UUID
	abandonReason    string
	state            *jobs.State
	retried          uuid.UUID
}

func (f *fakeRuns) RunState(context.Context, uuid.UUID, uuid.UUID) (*jobs.State, error) {
	return f.state, nil
}
func (f *fakeRuns) StopRun(_ context.Context, _, id uuid.UUID, _ *uuid.UUID) error {
	f.stopped = id
	return f.refuse
}
func (f *fakeRuns) ResumeRun(_ context.Context, _, id uuid.UUID, _ *uuid.UUID, cp []byte) error {
	if f.refuse != nil {
		return f.refuse
	}
	f.resumed, f.checkpoint = id, cp
	return nil
}
func (f *fakeRuns) AbandonRun(_ context.Context, _, id uuid.UUID, reason string) error {
	f.abandoned, f.abandonReason = id, reason
	return nil
}
func (f *fakeRuns) RetryRun(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (uuid.UUID, error) {
	return f.retried, f.refuse
}

func TestRunDriverDelegatesToTheService(t *testing.T) {
	p := 40
	f := &fakeRuns{state: &jobs.State{Status: jobs.StatusRunning, Progress: &p, Message: "Step 3 of 5: write"}, retried: uuid.New()}
	d := runDriver(f)
	run := uuid.New()
	j := &jobs.Job{ID: run, OrgID: uuid.New(), RunID: &run, Checkpoint: []byte(`{"phase":"review"}`)}
	ctx := context.Background()

	st, err := d.Status(ctx, j)
	if err != nil || st.Message != "Step 3 of 5: write" || *st.Progress != 40 {
		t.Fatalf("status: %+v %v", st, err)
	}
	if err := d.Stop(ctx, j, nil); err != nil || f.stopped != run {
		t.Fatalf("stop: %v", err)
	}
	if err := d.Resume(ctx, j, nil); err != nil || f.resumed != run || string(f.checkpoint) != `{"phase":"review"}` {
		t.Fatalf("resume: %v cp=%s", err, f.checkpoint)
	}
	if id, err := d.Retry(ctx, j, uuid.New()); err != nil || id != f.retried {
		t.Fatalf("retry: %v %v", id, err)
	}
	// Pause has no hook: it is a request the run reads between steps.
	if d.Pause != nil || d.CanPause != nil {
		t.Fatal("pause is cooperative for run kinds")
	}
	// No run yet: nothing to report or stop.
	if st, err := d.Status(ctx, &jobs.Job{}); st != nil || err != nil {
		t.Fatal("no run, no status")
	}
}

func TestRunDriverRefusalsAre409s(t *testing.T) {
	f := &fakeRuns{}
	d := runDriver(f)
	run := uuid.New()
	j := &jobs.Job{OrgID: uuid.New(), RunID: &run}

	// The services refuse with service.ErrInvalidRunTransition.
	f.refuse = &service.ErrInvalidRunTransition{Reason: "Only a paused job can be resumed; this one is completed."}
	err := d.Resume(context.Background(), j, nil)
	var inv *jobs.InvalidError
	if !errors.As(err, &inv) || inv.Reason != "Only a paused job can be resumed; this one is completed." {
		t.Fatalf("resume refusal: %v", err)
	}
	if err := d.Resume(context.Background(), &jobs.Job{}, nil); !jobs.IsInvalid(err) {
		t.Fatalf("resume with no run: %v", err)
	}
	if _, err := d.Retry(context.Background(), &jobs.Job{}, uuid.New()); !jobs.IsInvalid(err) {
		t.Fatalf("retry with no run: %v", err)
	}
	// Any other failure is not a refusal.
	f.refuse = errors.New("database down")
	if err := d.Stop(context.Background(), j, nil); err == nil || jobs.IsInvalid(err) {
		t.Fatalf("stop error: %v", err)
	}
}

func TestRegisterRunsRegistersEachKind(t *testing.T) {
	jobs.ResetDrivers()
	t.Cleanup(jobs.ResetDrivers)
	RegisterRuns(RunDeps{Workflows: &fakeRuns{}, Goals: &fakeRuns{}})
	for kind, want := range map[string]bool{
		service.RunKindWorkflow: true, service.RunKindGoal: true, service.RunKindMultiAgent: false,
	} {
		if _, ok := jobs.LookupDriver(kind); ok != want {
			t.Errorf("%s registered = %v, want %v", kind, ok, want)
		}
	}
}
