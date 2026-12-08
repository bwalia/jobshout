package service

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/blog"
	"github.com/jobshout/server/internal/model"
)

// The pause transitions of the real repository, each a compare-and-set on
// status and attempt.

func (s *runStore) RequestPause(_ context.Context, _ uuid.UUID, attempt int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run.Attempt != attempt ||
		(s.run.Status != model.BlogRunStatusRunning && s.run.Status != model.BlogRunStatusPending) {
		return false, nil
	}
	s.run.Status = model.BlogRunStatusPausing
	return true, nil
}

func (s *runStore) FinishPause(_ context.Context, _ uuid.UUID, attempt int, steps []model.BlogStep) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run.Attempt != attempt || s.run.Status != model.BlogRunStatusPausing {
		return false, nil
	}
	s.run.Status = model.BlogRunStatusPaused
	s.run.Steps = append([]model.BlogStep(nil), steps...)
	return true, nil
}

func (s *runStore) CancelPause(_ context.Context, _ uuid.UUID, attempt int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run.Attempt != attempt || s.run.Status != model.BlogRunStatusPausing {
		return false, nil
	}
	s.run.Status = model.BlogRunStatusRunning
	return true, nil
}

func (s *runStore) BeginResume(_ context.Context, _ uuid.UUID, attempt int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run.Attempt != attempt || s.run.Status != model.BlogRunStatusPaused {
		return false, nil
	}
	next := *s.run
	next.Attempt++
	next.Status = model.BlogRunStatusRunning
	s.run = &next
	return true, nil
}

func (s *runStore) snapshot() model.BlogRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	return *s.run
}

// blogPauseAgents resolves the writer and takes its status writes.
type blogPauseAgents struct{ retryAgents }

func (a *blogPauseAgents) UpdateStatus(context.Context, uuid.UUID, string) error { return nil }
func (a *blogPauseAgents) FindByID(context.Context, uuid.UUID) (*model.Agent, error) {
	return a.agent, nil
}

// blogFakeWriter stands in for the article pipeline with its seams: it asks
// Paused before each brief, as the runner does, and stores each article
// through OnArticle. An article whose index is in hold waits for its channel.
type blogFakeWriter struct {
	mu      sync.Mutex
	hold    map[int]chan struct{}
	started chan string
	written []string
	calls   int
}

func newBlogFakeWriter() *blogFakeWriter {
	return &blogFakeWriter{hold: map[int]chan struct{}{}, started: make(chan string, 16)}
}

func (w *blogFakeWriter) write(ctx context.Context, req blog.GenerateRequest, progress blog.ProgressFunc) ([]blog.GeneratedArticle, error) {
	w.mu.Lock()
	w.calls++
	w.mu.Unlock()
	var out []blog.GeneratedArticle
	for i, b := range req.Briefs {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if req.Paused != nil && req.Paused() {
			return out, blog.ErrPaused
		}
		progress(model.BlogStepGenerating, b.Topic, model.AgentNameArticleWriter)
		w.started <- b.Topic
		w.mu.Lock()
		gate := w.hold[i]
		w.mu.Unlock()
		if gate != nil {
			select {
			case <-gate:
			case <-ctx.Done():
				return out, ctx.Err()
			}
		}
		a := blog.GeneratedArticle{Topic: b.Topic, Title: "T " + b.Topic, Slug: b.Topic}
		if err := req.OnArticle(a); err != nil {
			continue
		}
		w.mu.Lock()
		w.written = append(w.written, b.Topic)
		w.mu.Unlock()
		out = append(out, a)
	}
	return out, nil
}

func (w *blogFakeWriter) topics() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.written...)
}

func (w *blogFakeWriter) callCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.calls
}

func blogPauseSvc(run *model.BlogRun) (*blogService, *runStore, *blogFakeWriter) {
	svc, store := newLifecycleSvc(run)
	w := newBlogFakeWriter()
	svc.write = w.write
	svc.runner = nonNilRunner()
	svc.agentRepo = &blogPauseAgents{retryAgents{agent: &model.Agent{ID: uuid.New(), OrgID: run.OrgID, Name: model.AgentNameArticleWriter}}}
	return svc, store, w
}

func waitBlogStatus(t *testing.T, store *runStore, want string) model.BlogRun {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := store.snapshot()
		if got.Status == want {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("status = %q, want %q", got.Status, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func blogStoredTopics(store *runStore) []string {
	store.mu.Lock()
	defer store.mu.Unlock()
	out := make([]string, 0, len(store.storedArticles))
	for _, a := range store.storedArticles {
		out = append(out, a.Topic)
	}
	return out
}

func isBlogRefusal(err error) bool {
	var r *agentmodule.RefusedError
	return errors.As(err, &r)
}

// A pause asked for while article 1 is being written lets it finish and be
// stored, then stops before article 2 with the run paused.
func TestPause_BetweenArticlesKeepsFinishedOnes(t *testing.T) {
	org := uuid.New()
	run := aRun(org, model.BlogRunStatusRunning, "a", "b", "c")
	run.Attempt = 1
	run.Steps = initialSteps(false)
	svc, store, w := blogPauseSvc(run)
	release := make(chan struct{})
	w.hold[0] = release

	mine := *run
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.runGeneration(context.Background(), &mine, &model.Agent{ID: uuid.New()},
			model.GenerateBlogRequest{Briefs: mine.Briefs})
	}()
	<-w.started

	if err := svc.Pause(context.Background(), org, run.ID); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if got := store.snapshot().Status; got != model.BlogRunStatusPausing {
		t.Fatalf("status after Pause = %q, want pausing while the article finishes", got)
	}
	close(release)
	waitDone(t, done, "pause")

	got := store.snapshot()
	if got.Status != model.BlogRunStatusPaused {
		t.Fatalf("status = %q, want paused", got.Status)
	}
	if !slices.Equal(blogStoredTopics(store), []string{"a"}) || len(got.Articles) != 1 {
		t.Fatalf("stored %v (summaries %d), want the finished article a only", blogStoredTopics(store), len(got.Articles))
	}
	if !slices.Equal(w.topics(), []string{"a"}) {
		t.Errorf("writer wrote %v, want it to stop after a", w.topics())
	}
	for _, s := range got.Steps {
		if s.Status == model.StepStatusRunning {
			t.Errorf("step %q still running on a paused run", s.Key)
		}
	}
	st, err := blog.RunStatus(svc)(context.Background(), org, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if agentmodule.RunStatus(st.Status) != "paused" || st.Message != "Paused after article 1 of 3" {
		t.Errorf("status = %q %q, want paused, \"Paused after article 1 of 3\"", st.Status, st.Message)
	}
}

// A writer that stops after the run is paused — interrupted by a deploy, out
// of budget, or finishing on another replica — records nothing over it.
func TestPause_LateWriterCannotOverwritePaused(t *testing.T) {
	org := uuid.New()
	run := aRun(org, model.BlogRunStatusPaused, "a", "b")
	run.Attempt = 1
	run.Articles = []model.BlogRunArticle{{Topic: "a"}}
	svc, store := newLifecycleSvc(run)

	late := *run
	late.Status = model.BlogRunStatusRunning
	tracker := svc.newTracker(&late)
	svc.failRun(&late, tracker, errRunInterrupted, zap.NewNop(), nil)
	if got := store.snapshot().Status; got != model.BlogRunStatusPaused {
		t.Fatalf("after a late failure status = %q, want paused", got)
	}
	if svc.finishSuccessfulRun(&late, tracker, nil, zap.NewNop(), nil) {
		t.Fatal("a late writer completed a paused run")
	}
	if err := svc.persistArticle(&late, blog.GeneratedArticle{Topic: "b"}); !errors.Is(err, errRunSuperseded) {
		t.Fatalf("persistArticle = %v, want it refused on a paused run", err)
	}
	if got := store.snapshot(); got.Status != model.BlogRunStatusPaused || got.ErrorMessage != nil {
		t.Fatalf("run = %q %v, want paused with no error", got.Status, got.ErrorMessage)
	}
}

// Shutdown and the reaper turn a pending pause into a pause, not a failure,
// and leave a paused run alone, so it survives a restart.
func TestPause_ShutdownAndReaperKeepItPaused(t *testing.T) {
	org := uuid.New()

	pausing := aRun(org, model.BlogRunStatusPausing, "a", "b")
	svc, store := newLifecycleSvc(pausing)
	_, cancel := context.WithCancel(context.Background())
	svc.active = map[uuid.UUID]*trackedRun{pausing.ID: {cancel: cancel}}
	svc.InterruptAll(errRunInterrupted)
	if got := store.snapshot().Status; got != model.BlogRunStatusPaused {
		t.Errorf("shutdown while pausing: status = %q, want paused", got)
	}

	orphan := aRun(org, model.BlogRunStatusPausing, "a", "b")
	svc, store = newLifecycleSvc(orphan)
	store.stale = []*model.BlogRun{orphan}
	if _, err := svc.ReapOrphans(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := store.snapshot().Status; got != model.BlogRunStatusPaused {
		t.Errorf("reaped while pausing: status = %q, want paused", got)
	}

	paused := aRun(org, model.BlogRunStatusPaused, "a", "b")
	svc, store = newLifecycleSvc(paused)
	store.stale = []*model.BlogRun{paused}
	n, err := svc.ReapOrphans(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	svc.InterruptAll(errRunInterrupted)
	if got := store.snapshot().Status; n != 0 || got != model.BlogRunStatusPaused {
		t.Errorf("paused run: reaped %d, status %q; want untouched", n, got)
	}
}

// Resume writes only the topics with no article and completes the run.
func TestResume_WritesOnlyMissingTopicsAndCompletes(t *testing.T) {
	org := uuid.New()
	run := aRun(org, model.BlogRunStatusPaused, "a", "b", "c")
	run.Attempt = 1
	run.Briefs[1].Context = "keep this angle"
	svc, store, w := blogPauseSvc(run)
	store.storedArticles = []model.BlogArticle{{ID: uuid.New(), RunID: run.ID, OrgID: org, Topic: "a", Title: "A"}}

	var seen []model.BlogBrief
	inner := w.write
	svc.write = func(ctx context.Context, req blog.GenerateRequest, p blog.ProgressFunc) ([]blog.GeneratedArticle, error) {
		seen = append(seen, req.Briefs...)
		return inner(ctx, req, p)
	}

	if err := svc.Resume(context.Background(), org, run.ID); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	got := waitBlogStatus(t, store, model.BlogRunStatusCompleted)
	if !slices.Equal(w.topics(), []string{"b", "c"}) {
		t.Errorf("resume wrote %v, want b and c only", w.topics())
	}
	if len(seen) != 2 || seen[0].Context != "keep this angle" {
		t.Errorf("briefs replayed = %+v, want b and c with their context", seen)
	}
	if got.Attempt != 2 || len(got.Articles) != 3 {
		t.Errorf("attempt %d, %d articles; want attempt 2 with all three", got.Attempt, len(got.Articles))
	}
}

// Two resumes of the same paused run start one writer.
func TestResume_DoubleResumeStartsOneWriter(t *testing.T) {
	org := uuid.New()
	run := aRun(org, model.BlogRunStatusPaused, "a", "b")
	run.Attempt = 1
	svc, store, w := blogPauseSvc(run)
	store.storedArticles = []model.BlogArticle{{ID: uuid.New(), RunID: run.ID, OrgID: org, Topic: "a"}}
	release := make(chan struct{})
	w.hold[0] = release

	// The other replica read the same paused row and lost the claim to us.
	seenByOther := store.snapshot()

	if err := svc.Resume(context.Background(), org, run.ID); err != nil {
		t.Fatalf("first Resume: %v", err)
	}
	<-w.started
	if err := svc.Resume(context.Background(), org, run.ID); !isBlogRefusal(err) {
		t.Fatalf("second Resume = %v, want a refusal while it runs", err)
	}
	if err := svc.resumePaused(context.Background(), &seenByOther); !isBlogRefusal(err) {
		t.Fatalf("racing Resume = %v, want it to lose the claim", err)
	}
	close(release)
	waitBlogStatus(t, store, model.BlogRunStatusCompleted)
	if n := w.callCount(); n != 1 {
		t.Fatalf("writers started = %d, want 1", n)
	}
	if got := blogStoredTopics(store); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("stored %v, want a and b once each", got)
	}
}

// A pause that raced the last article leaves nothing to write: resume
// completes the run instead of erroring.
func TestResume_NothingMissingCompletes(t *testing.T) {
	org := uuid.New()
	run := aRun(org, model.BlogRunStatusPaused, "a", "b")
	run.Attempt = 1
	svc, store, w := blogPauseSvc(run)
	store.storedArticles = []model.BlogArticle{
		{ID: uuid.New(), RunID: run.ID, OrgID: org, Topic: "a", Title: "A"},
		{ID: uuid.New(), RunID: run.ID, OrgID: org, Topic: "b", Title: "B"},
	}

	if err := svc.Resume(context.Background(), org, run.ID); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	got := store.snapshot()
	if got.Status != model.BlogRunStatusCompleted || len(got.Articles) != 2 || got.Attempt != 1 {
		t.Fatalf("run = %q, %d articles, attempt %d; want completed with both, same attempt",
			got.Status, len(got.Articles), got.Attempt)
	}
	if w.callCount() != 0 {
		t.Error("a writer was started with nothing to write")
	}
}

// Resume before the writer has taken the pause takes it back: the same
// writer carries on, no second one starts.
func TestResume_WhilePausingTakesThePauseBack(t *testing.T) {
	org := uuid.New()
	run := aRun(org, model.BlogRunStatusPausing, "a", "b")
	run.Attempt = 1
	svc, store, w := blogPauseSvc(run)

	if err := svc.Resume(context.Background(), org, run.ID); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if got := store.snapshot(); got.Status != model.BlogRunStatusRunning || got.Attempt != 1 {
		t.Fatalf("run = %q attempt %d, want running on the same attempt", got.Status, got.Attempt)
	}
	if w.callCount() != 0 {
		t.Error("a second writer was started")
	}
}

// Cancel ends a paused run; its articles stay and Retry can finish it.
func TestCancel_PausedRun(t *testing.T) {
	org := uuid.New()
	run := aRun(org, model.BlogRunStatusPaused, "a", "b")
	run.Attempt = 1
	svc, store, _ := blogPauseSvc(run)
	store.storedArticles = []model.BlogArticle{{ID: uuid.New(), RunID: run.ID, OrgID: org, Topic: "a"}}

	got, err := svc.Cancel(context.Background(), org, run.ID)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if got.Status != model.BlogRunStatusCancelled {
		t.Fatalf("status = %q, want cancelled", got.Status)
	}
	if len(store.storedArticles) != 1 {
		t.Error("cancel dropped the finished article")
	}
	if err := svc.Resume(context.Background(), org, run.ID); !isBlogRefusal(err) {
		t.Errorf("Resume of a cancelled run = %v, want a refusal", err)
	}
}

// A one-article run has no point between articles: Pause is refused and
// CanPause says so up front.
func TestPause_RefusesSingleArticleRun(t *testing.T) {
	org := uuid.New()
	one := aRun(org, model.BlogRunStatusRunning, "only")
	svc, store := newLifecycleSvc(one)
	if svc.CanPause(context.Background(), org, one.ID) {
		t.Error("CanPause = true for a one-article run")
	}
	if err := svc.Pause(context.Background(), org, one.ID); !isBlogRefusal(err) {
		t.Fatalf("Pause = %v, want a refusal", err)
	}
	if got := store.snapshot().Status; got != model.BlogRunStatusRunning {
		t.Errorf("status = %q, want still running", got)
	}

	many := aRun(org, model.BlogRunStatusRunning, "a", "b")
	svc, _ = newLifecycleSvc(many)
	if !svc.CanPause(context.Background(), org, many.ID) {
		t.Error("CanPause = false for a two-article run")
	}

	trending := aRun(org, model.BlogRunStatusRunning)
	trending.Options = model.BlogRunOptions{Trending: true, TrendingCount: 3}
	svc, _ = newLifecycleSvc(trending)
	if !svc.CanPause(context.Background(), org, trending.ID) {
		t.Error("CanPause = false for a three-article trending run still discovering")
	}
	if svc.CanPause(context.Background(), uuid.New(), trending.ID) {
		t.Error("CanPause = true for another organization")
	}
}

// Pause is refused on anything but a running run, and repeats harmlessly.
func TestPause_OnlyRunningRuns(t *testing.T) {
	org := uuid.New()
	for _, status := range []string{model.BlogRunStatusCompleted, model.BlogRunStatusFailed, model.BlogRunStatusPaused} {
		run := aRun(org, status, "a", "b")
		svc, _ := newLifecycleSvc(run)
		if err := svc.Pause(context.Background(), org, run.ID); !isBlogRefusal(err) {
			t.Errorf("Pause of %s run = %v, want a refusal", status, err)
		}
	}
	run := aRun(org, model.BlogRunStatusPausing, "a", "b")
	svc, _ := newLifecycleSvc(run)
	if err := svc.Pause(context.Background(), org, run.ID); err != nil {
		t.Errorf("second Pause = %v, want nil", err)
	}
}
