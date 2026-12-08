package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	. "github.com/jobshout/server/internal/jobs" //nolint:revive // tests read like the package
	"github.com/jobshout/server/internal/jobs/jobstest"
)

type fixture struct {
	store   *jobstest.MemStore
	tracker *Tracker
	svc     *Service
	org     uuid.UUID
	owner   Caller
	other   Caller
	admin   Caller
	viewer  Caller
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ResetDrivers()
	t.Cleanup(ResetDrivers)
	st := jobstest.NewMemStore()
	tr := NewTracker(st, nil, Options{RecordInstant: true})
	t.Cleanup(tr.Close)
	org := uuid.New()
	u := func(role string) Caller { id := uuid.New(); return Caller{OrgID: org, UserID: &id, Role: role} }
	return &fixture{store: st, tracker: tr, svc: NewService(st, tr, nil), org: org,
		owner: u("member"), other: u("member"), admin: u("admin"), viewer: u("viewer")}
}

func (f *fixture) start(t *testing.T, s Spec) uuid.UUID {
	t.Helper()
	s.OrgID = f.org
	if s.UserID == nil {
		s.UserID = f.owner.UserID
	}
	_, id := f.tracker.Start(context.Background(), s)
	f.tracker.Flush()
	return id
}

func (f *fixture) job(t *testing.T, id uuid.UUID) *Job {
	t.Helper()
	f.tracker.Flush()
	j, err := f.store.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("get %s: %v", id, err)
	}
	return j
}

func has(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func TestTrackerLifecycle(t *testing.T) {
	f := newFixture(t)
	id := f.start(t, Spec{Title: "Generating video", Source: "Video Producer", Type: TypeVideoGeneration, Input: map[string]string{"topic": "x"}})
	j := f.job(t, id)
	if j.Status != StatusRunning || j.StartedAt == nil || string(j.Input) != `{"topic":"x"}` || !j.CanStop {
		t.Fatalf("started job: %+v", j)
	}
	f.tracker.Progress(id, intp(150), "Rendering scene 3 of 5")
	if j = f.job(t, id); *j.Progress != 100 || j.ProgressMessage != "Rendering scene 3 of 5" {
		t.Fatalf("progress not clamped/recorded: %v %q", *j.Progress, j.ProgressMessage)
	}
	f.tracker.Complete(id, Result{URL: "https://x/v.mp4", Label: "Open video"})
	if j = f.job(t, id); j.Status != StatusCompleted || j.CompletedAt == nil || len(j.Result) == 0 {
		t.Fatalf("completed job: %+v", j)
	}
	// A finished job stays finished.
	f.tracker.Fail(id, "late error")
	if j = f.job(t, id); j.Status != StatusCompleted {
		t.Fatalf("late fail overwrote completed: %s", j.Status)
	}
}

func TestTrackerWithNoDefaultNeverPanics(t *testing.T) {
	SetDefault(nil)
	ctx, id := Start(context.Background(), Spec{Title: "x"})
	if id == uuid.Nil || From(ctx) != id {
		t.Fatal("Start without a tracker should still hand back an id on ctx")
	}
	Progress(id, 10, "x")
	Complete(id, nil)
	Fail(id, "x")
	if Check(ctx) != Continue {
		t.Fatal("no tracker means carry on")
	}
}

func TestTrackerQueueFullDropsInsteadOfBlocking(t *testing.T) {
	block := make(chan struct{})
	st := &slowStore{MemStore: jobstest.NewMemStore(), block: block}
	tr := NewTracker(st, nil, Options{QueueSize: 1})
	done := make(chan struct{})
	go func() {
		for i := 0; i < 50; i++ {
			tr.Start(context.Background(), Spec{OrgID: uuid.New(), Title: "x"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Start blocked on a full queue")
	}
	close(block)
}

type slowStore struct {
	*jobstest.MemStore
	block chan struct{}
}

func (s *slowStore) Insert(ctx context.Context, j *Job) error {
	<-s.block
	return s.MemStore.Insert(ctx, j)
}

func TestInstantRespectsConfig(t *testing.T) {
	f := newFixture(t)
	f.tracker.Instant(context.Background(), Spec{OrgID: f.org, UserID: f.owner.UserID, Title: "Uploaded cv.pdf"})
	f.tracker.Flush()
	p, _ := f.store.List(context.Background(), Filter{Scope: Scope{OrgID: f.org}})
	if len(p.Data) != 1 || p.Data[0].Status != StatusCompleted || p.Data[0].CanStop {
		t.Fatalf("instant job: %+v", p.Data)
	}
	off := NewTracker(f.store, nil, Options{RecordInstant: false})
	defer off.Close()
	off.Instant(context.Background(), Spec{OrgID: f.org, Title: "ignored"})
	off.Flush()
	if p, _ = f.store.List(context.Background(), Filter{Scope: Scope{OrgID: f.org}}); len(p.Data) != 1 {
		t.Fatalf("instant recorded with RecordInstant off: %d jobs", len(p.Data))
	}
}

// A cooperative worker: checks between units, saves a checkpoint on pause,
// resumes from it, exits on stop.
func TestCooperativePauseResumeStop(t *testing.T) {
	f := newFixture(t)
	var mu sync.Mutex
	var processed []int
	var runWorker func(ctx context.Context, from int)
	runWorker = func(ctx context.Context, from int) {
		id := From(ctx)
		for i := from; i < 10; i++ {
			switch f.tracker.Check(ctx) {
			case Pause:
				f.tracker.Paused(id, map[string]int{"next": i})
				return
			case Stop:
				return
			}
			mu.Lock()
			processed = append(processed, i)
			mu.Unlock()
			f.tracker.Progress(id, intp((i+1)*10), "item")
		}
		f.tracker.Complete(id, nil)
	}
	resumed := make(chan struct{}, 1)
	RegisterDriver("batch", Driver{Resume: func(ctx context.Context, j *Job, _ *uuid.UUID) error {
		var cp struct{ Next int }
		if err := json.Unmarshal(j.Checkpoint, &cp); err != nil {
			return err
		}
		runWorker(WithJob(context.Background(), j.ID), cp.Next)
		resumed <- struct{}{}
		return nil
	}})

	id := f.start(t, Spec{Title: "Import 10 rows", RunKind: "batch", CanPause: true})
	ctx := WithJob(context.Background(), id)

	// Run 3 items, then pause.
	for i := 0; i < 3; i++ {
		mu.Lock()
		processed = append(processed, i)
		mu.Unlock()
	}
	if _, err := f.svc.Do(ctx, f.owner, id, ActionPause); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if j := f.job(t, id); j.ControlRequested == nil || has(j.Actions, ActionPause) {
		t.Fatalf("pause should be pending: %+v", j)
	}
	runWorker(ctx, 3) // sees the pause at once
	j := f.job(t, id)
	if j.Status != StatusPaused || string(j.Checkpoint) != `{"next":3}` {
		t.Fatalf("paused job: %s %s", j.Status, j.Checkpoint)
	}
	if _, err := f.svc.Do(ctx, f.owner, id, ActionPause); !IsInvalid(err) {
		t.Fatalf("pausing a paused task: %v", err)
	}

	if _, err := f.svc.Do(ctx, f.owner, id, ActionResume); err != nil {
		t.Fatalf("resume: %v", err)
	}
	<-resumed
	j = f.job(t, id)
	if j.Status != StatusCompleted {
		t.Fatalf("resumed job should finish: %s", j.Status)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(processed) != 10 {
		t.Fatalf("resume should continue from the checkpoint, not restart: %v", processed)
	}
	for i, v := range processed {
		if v != i {
			t.Fatalf("items out of order or repeated: %v", processed)
		}
	}
}

func TestStopWinsOverLateCompletion(t *testing.T) {
	f := newFixture(t)
	stopped := false
	RegisterDriver("remote", Driver{Stop: func(context.Context, *Job, *uuid.UUID) error { stopped = true; return nil }})
	id := f.start(t, Spec{Title: "Render", RunKind: "remote"})
	out, err := f.svc.Do(context.Background(), f.owner, id, ActionStop)
	if err != nil || out.Job.Status != StatusStopped || !stopped {
		t.Fatalf("stop: %+v %v driver=%v", out, err, stopped)
	}
	if out.Job.StoppedBy == nil || *out.Job.StoppedBy != *f.owner.UserID {
		t.Fatalf("stopped_by: %v", out.Job.StoppedBy)
	}
	f.tracker.Complete(id, Result{URL: "late"})
	if j := f.job(t, id); j.Status != StatusStopped || len(j.Result) != 0 {
		t.Fatalf("a late result must be ignored: %+v", j)
	}
	if f.tracker.Check(WithJob(context.Background(), id)) != Stop {
		t.Fatal("a stopped job's worker should be told to stop")
	}
}

func TestStopEvenWhenWorkerUnreachable(t *testing.T) {
	f := newFixture(t)
	RegisterDriver("remote", Driver{Stop: func(context.Context, *Job, *uuid.UUID) error { return errors.New("connection refused") }})
	id := f.start(t, Spec{Title: "Render", RunKind: "remote"})
	if _, err := f.svc.Do(context.Background(), f.owner, id, ActionStop); err != nil {
		t.Fatalf("stop should succeed and mark stopped: %v", err)
	}
	if j := f.job(t, id); j.Status != StatusStopped {
		t.Fatalf("status %s", j.Status)
	}
}

func TestTransitions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	RegisterDriver("retryable", Driver{Retry: func(ctx context.Context, j *Job, by uuid.UUID) (uuid.UUID, error) {
		_, id := f.tracker.Start(ctx, Spec{OrgID: j.OrgID, UserID: &by, Title: j.Title, RunKind: "retryable"})
		return id, nil
	}})

	cases := []struct {
		name   string
		spec   Spec
		setup  func(id uuid.UUID)
		action string
		ok     bool
	}{
		{"pause needs can_pause", Spec{}, nil, ActionPause, false},
		{"pause running", Spec{CanPause: true}, nil, ActionPause, true},
		{"pause pending", Spec{CanPause: true, Status: StatusPending}, nil, ActionPause, false},
		{"resume running", Spec{CanPause: true}, nil, ActionResume, false},
		{"resume without a resumer", Spec{CanPause: true}, func(id uuid.UUID) { f.tracker.Paused(id, nil) }, ActionResume, false},
		{"stop pending", Spec{Status: StatusPending}, nil, ActionStop, true},
		{"stop completed", Spec{}, func(id uuid.UUID) { f.tracker.Complete(id, nil) }, ActionStop, false},
		{"stop unstoppable", Spec{NoStop: true}, nil, ActionStop, false},
		{"retry running", Spec{RunKind: "retryable"}, nil, ActionRetry, false},
		{"retry failed", Spec{RunKind: "retryable"}, func(id uuid.UUID) { f.tracker.Fail(id, "boom") }, ActionRetry, true},
		{"retry without a driver", Spec{}, func(id uuid.UUID) { f.tracker.Fail(id, "boom") }, ActionRetry, false},
		{"delete running", Spec{}, nil, ActionDelete, true},
		{"delete completed", Spec{}, func(id uuid.UUID) { f.tracker.Complete(id, nil) }, ActionDelete, true},
		{"unknown action", Spec{}, nil, "explode", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.spec.Title = tc.name
			id := f.start(t, tc.spec)
			if tc.setup != nil {
				tc.setup(id)
				f.tracker.Flush()
			}
			_, err := f.svc.Do(ctx, f.owner, id, tc.action)
			if tc.ok && err != nil {
				t.Fatalf("want ok, got %v", err)
			}
			if !tc.ok && !IsInvalid(err) {
				t.Fatalf("want a 409-style refusal, got %v", err)
			}
		})
	}
}

func TestRetryLinksTheNewJob(t *testing.T) {
	f := newFixture(t)
	RegisterDriver("agent", Driver{Retry: func(ctx context.Context, j *Job, by uuid.UUID) (uuid.UUID, error) {
		_, id := Default().Start(ctx, Spec{OrgID: j.OrgID, UserID: &by, Title: j.Title, RunKind: "agent"})
		return id, nil
	}})
	SetDefault(f.tracker)
	t.Cleanup(func() { SetDefault(nil) })
	id := f.start(t, Spec{Title: "Write article", RunKind: "agent"})
	f.tracker.Fail(id, "quota")
	f.tracker.Flush()
	out, err := f.svc.Do(context.Background(), f.owner, id, ActionRetry)
	if err != nil || out.NewJob == nil {
		t.Fatalf("retry: %+v %v", out, err)
	}
	if out.NewJob.RetryOf == nil || *out.NewJob.RetryOf != id || out.NewJob.Status != StatusRunning {
		t.Fatalf("new job: %+v", out.NewJob)
	}
}

func TestDeleteStopsActiveWorkFirst(t *testing.T) {
	f := newFixture(t)
	stopped := false
	RegisterDriver("remote", Driver{Stop: func(context.Context, *Job, *uuid.UUID) error { stopped = true; return nil }})
	id := f.start(t, Spec{Title: "Render", RunKind: "remote"})
	if _, err := f.svc.Do(context.Background(), f.owner, id, ActionDelete); err != nil {
		t.Fatal(err)
	}
	if !stopped {
		t.Fatal("delete of a running task must stop it first")
	}
	if _, err := f.svc.Get(context.Background(), f.owner, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted job still visible: %v", err)
	}
	if f.tracker.Check(WithJob(context.Background(), id)) != Stop {
		t.Fatal("a deleted job's worker should stop")
	}
}

func TestAccess(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id := f.start(t, Spec{Title: "mine"})
	stranger := Caller{OrgID: uuid.New(), UserID: f.owner.UserID, Role: "admin"}

	if _, err := f.svc.Get(ctx, f.other, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another member sees my task: %v", err)
	}
	if _, err := f.svc.Get(ctx, stranger, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another org sees my task: %v", err)
	}
	if _, err := f.svc.Do(ctx, f.other, id, ActionStop); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another member stops my task: %v", err)
	}
	j, err := f.svc.Get(ctx, f.admin, id)
	if err != nil || !has(j.Actions, ActionStop) {
		t.Fatalf("admin: %+v %v", j, err)
	}
	if j, _ = f.svc.Get(ctx, f.owner, id); !has(j.Actions, ActionStop) || !has(j.Actions, ActionDelete) {
		t.Fatalf("owner actions: %v", j.Actions)
	}

	// Lists: mine by default; everyone only for admins.
	f.start(t, Spec{Title: "theirs", UserID: f.other.UserID})
	p, _ := f.svc.List(ctx, f.owner, Filter{}, true)
	if p.Total != 1 {
		t.Fatalf("member asking for everyone should still get their own: %d", p.Total)
	}
	p, _ = f.svc.List(ctx, f.admin, Filter{}, true)
	if p.Total != 2 {
		t.Fatalf("admin everyone: %d", p.Total)
	}
	p, _ = f.svc.List(ctx, f.admin, Filter{}, false)
	if p.Total != 0 {
		t.Fatalf("admin's own list: %d", p.Total)
	}

	// A viewer can't press buttons, even on their own job.
	vid := f.start(t, Spec{Title: "viewer's", UserID: f.viewer.UserID})
	if _, err := f.svc.Do(ctx, f.viewer, vid, ActionStop); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer stop: %v", err)
	}
	if j, _ := f.svc.Get(ctx, f.viewer, vid); len(j.Actions) != 0 {
		t.Fatalf("viewer actions: %v", j.Actions)
	}
}

func TestActionsByStatus(t *testing.T) {
	ResetDrivers()
	defer ResetDrivers()
	RegisterDriver("full", Driver{Resume: func(context.Context, *Job, *uuid.UUID) error { return nil },
		Retry: func(context.Context, *Job, uuid.UUID) (uuid.UUID, error) { return uuid.Nil, nil }})
	pending := "pause"
	cases := []struct {
		job  Job
		want []string
	}{
		{Job{Status: StatusRunning, CanPause: true, CanStop: true, RunKind: "full"}, []string{"pause", "stop", "delete"}},
		{Job{Status: StatusRunning, CanStop: true}, []string{"stop", "delete"}},
		{Job{Status: StatusRunning, CanPause: true, CanStop: true, ControlRequested: &pending}, []string{"stop", "delete"}},
		{Job{Status: StatusPaused, RunKind: "full"}, []string{"resume", "stop", "delete"}},
		{Job{Status: StatusPending, CanStop: true}, []string{"stop", "delete"}},
		{Job{Status: StatusCompleted, RunKind: "full"}, []string{"delete"}},
		{Job{Status: StatusFailed, RunKind: "full"}, []string{"retry", "delete"}},
		{Job{Status: StatusStopped, RunKind: "full"}, []string{"retry", "delete"}},
		{Job{Status: StatusFailed}, []string{"delete"}},
	}
	for _, tc := range cases {
		got := ActionsFor(&tc.job, true)
		if len(got) != len(tc.want) {
			t.Fatalf("%s: got %v want %v", tc.job.Status, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s: got %v want %v", tc.job.Status, got, tc.want)
			}
		}
	}
	if got := ActionsFor(&Job{Status: StatusRunning, CanStop: true}, false); len(got) != 0 {
		t.Fatalf("no permission, no actions: %v", got)
	}
}

func TestBulkCarriesOnPastFailures(t *testing.T) {
	f := newFixture(t)
	a := f.start(t, Spec{Title: "a"})
	b := f.start(t, Spec{Title: "b"})
	f.tracker.Complete(b, nil)
	f.tracker.Flush()
	theirs := f.start(t, Spec{Title: "c", UserID: f.other.UserID})
	res := f.svc.Bulk(context.Background(), f.owner, ActionStop, []uuid.UUID{a, b, theirs})
	if !res[0].OK || res[1].OK || res[2].OK {
		t.Fatalf("bulk: %+v", res)
	}
}

func TestReconcilerFollowsDriver(t *testing.T) {
	f := newFixture(t)
	var mu sync.Mutex
	state := &State{Status: StatusRunning, Progress: intp(40), Message: "Rendering scene 2 of 5"}
	RegisterDriver("video", Driver{Status: func(context.Context, *Job) (*State, error) {
		mu.Lock()
		defer mu.Unlock()
		s := *state
		return &s, nil
	}})
	id := f.start(t, Spec{Title: "Video", RunKind: "video", Status: StatusPending})
	rec := NewReconciler(f.store, nil, time.Second, 0)
	rec.Tick(context.Background())
	j := f.job(t, id)
	if j.Status != StatusRunning || *j.Progress != 40 || j.ProgressMessage != "Rendering scene 2 of 5" {
		t.Fatalf("after tick: %s %v %q", j.Status, j.Progress, j.ProgressMessage)
	}
	mu.Lock()
	state = &State{Status: StatusCompleted, Result: Result{URL: "https://v", Label: "Open video"}}
	mu.Unlock()
	rec.Tick(context.Background())
	if j = f.job(t, id); j.Status != StatusCompleted || *j.Progress != 100 || string(j.Result) != `{"url":"https://v","label":"Open video"}` {
		t.Fatalf("completed: %+v %s", j, j.Result)
	}
	mu.Lock()
	state = &State{Status: StatusFailed, Error: "late"}
	mu.Unlock()
	rec.Tick(context.Background())
	if j = f.job(t, id); j.Status != StatusCompleted {
		t.Fatal("a finished job is not reconciled again")
	}
}

func TestStaleSweep(t *testing.T) {
	f := newFixture(t)
	RegisterDriver("reported", Driver{Status: func(context.Context, *Job) (*State, error) { return nil, nil }})
	quiet := f.start(t, Spec{Title: "quiet"})
	reported := f.start(t, Spec{Title: "driver-reported", RunKind: "reported"})
	fresh := f.start(t, Spec{Title: "fresh"})
	old := time.Now().Add(-2 * time.Hour)
	f.store.SetUpdated(quiet, old)
	f.store.SetUpdated(reported, old)
	NewReconciler(f.store, nil, time.Second, time.Hour).Tick(context.Background())
	if j := f.job(t, quiet); j.Status != StatusFailed || j.ErrorMessage == "" {
		t.Fatalf("quiet job should time out: %+v", j)
	}
	if j := f.job(t, reported); j.Status != StatusRunning {
		t.Fatal("a driver-reported job is not timed out by the clock")
	}
	if j := f.job(t, fresh); j.Status != StatusRunning {
		t.Fatal("a fresh job was timed out")
	}
}

func TestBoardTaskDoneCompletesJob(t *testing.T) {
	f := newFixture(t)
	board := uuid.New()
	id := f.start(t, Spec{Title: "LinkedIn drafts", BoardTaskID: &board})
	f.tracker.BoardTaskDone(board)
	if j := f.job(t, id); j.Status != StatusCompleted {
		t.Fatalf("status %s", j.Status)
	}
}

func intp(v int) *int { return &v }
