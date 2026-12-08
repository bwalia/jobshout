package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/seo"
)

// memSEORunRepo stands in for seo_runs. Rows are stored as JSON so a run read
// back is what Postgres would return, and Update keeps the SQL's guards: a
// cancelled row stays cancelled, and a pause request survives the page
// loop's progress writes while the run is queued/running.
type memSEORunRepo struct {
	mu   sync.Mutex
	rows map[uuid.UUID][]byte
}

func newMemSEORunRepo() *memSEORunRepo { return &memSEORunRepo{rows: map[uuid.UUID][]byte{}} }

func (r *memSEORunRepo) load(id uuid.UUID) (*model.SEORun, bool) {
	b, ok := r.rows[id]
	if !ok {
		return nil, false
	}
	var run model.SEORun
	if err := json.Unmarshal(b, &run); err != nil {
		panic(err)
	}
	return &run, true
}

func (r *memSEORunRepo) store(run *model.SEORun) {
	b, err := json.Marshal(run)
	if err != nil {
		panic(err)
	}
	r.rows[run.ID] = b
}

func (r *memSEORunRepo) Create(_ context.Context, run *model.SEORun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.store(run)
	return nil
}

func (r *memSEORunRepo) GetByID(_ context.Context, id uuid.UUID) (*model.SEORun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.load(id)
	if !ok {
		return nil, fmt.Errorf("seo run not found")
	}
	return run, nil
}

func (r *memSEORunRepo) Update(_ context.Context, run *model.SEORun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.load(run.ID)
	if !ok {
		return fmt.Errorf("seo run not found")
	}
	next := *run
	if cur.Status == "cancelled" {
		next.Status = "cancelled"
		next.ErrorMessage = cur.ErrorMessage
		next.CompletedAt = cur.CompletedAt
	}
	live := func(s string) bool { return s == "queued" || s == "running" }
	if live(cur.Status) && live(run.Status) && cur.Progress != nil && cur.Progress.PauseRequested {
		p := model.SEOProgress{}
		if run.Progress != nil {
			p = *run.Progress
		}
		p.PauseRequested = true
		next.Progress = &p
	}
	r.store(&next)
	return nil
}

func (r *memSEORunRepo) ListByOrg(context.Context, uuid.UUID, model.PaginationParams) (*model.PaginatedResponse[model.SEORun], error) {
	return &model.PaginatedResponse[model.SEORun]{}, nil
}

func (r *memSEORunRepo) SetStatusIf(_ context.Context, id uuid.UUID, from []string, to string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.load(id)
	if !ok {
		return false, nil
	}
	for _, f := range from {
		if cur.Status == f {
			cur.Status = to
			if cur.Progress != nil {
				cur.Progress.PauseRequested = false
			}
			r.store(cur)
			return true, nil
		}
	}
	return false, nil
}

func (r *memSEORunRepo) RequestPause(_ context.Context, id uuid.UUID) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.load(id)
	if !ok || cur.Status != "running" {
		return false, nil
	}
	if cur.Progress == nil {
		cur.Progress = &model.SEOProgress{}
	}
	cur.Progress.PauseRequested = true
	r.store(cur)
	return true, nil
}

func (r *memSEORunRepo) ClearPauseRequest(_ context.Context, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.load(id)
	if ok && cur.Progress != nil {
		cur.Progress.PauseRequested = false
		r.store(cur)
	}
	return nil
}

var _ repository.SEORunRepository = (*memSEORunRepo)(nil)

type seoAgentRepo struct {
	repository.AgentRepository
	agent *model.Agent
}

func (a *seoAgentRepo) FindByID(context.Context, uuid.UUID) (*model.Agent, error) {
	return a.agent, nil
}

// seoSite serves pages /p1../pN. A page can be held open until released so
// a test can act while the loop is mid-page.
type seoSite struct {
	srv *httptest.Server

	mu   sync.Mutex
	hits map[string]int
	hold map[string]chan struct{} // closed to release
	in   chan string              // path, when a held page is entered
}

func newSEOSite(t *testing.T) *seoSite {
	s := &seoSite{hits: map[string]int{}, hold: map[string]chan struct{}{}, in: make(chan string, 16)}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/p") {
			http.NotFound(w, r)
			return
		}
		s.mu.Lock()
		s.hits[r.URL.Path]++
		hold := s.hold[r.URL.Path]
		s.mu.Unlock()
		if hold != nil {
			s.in <- r.URL.Path
			<-hold
		}
		n := strings.TrimPrefix(r.URL.Path, "/p")
		fmt.Fprintf(w, `<html><head><title>Page %s about devops jobs</title>
<meta name="description" content="short"></head>
<body><h1>Devops page %s</h1><h1>Second</h1><p>devops jobs hire engineers %s</p></body></html>`, n, n, strings.Repeat("x ", len(n)))
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *seoSite) holdPage(path string) chan struct{} {
	ch := make(chan struct{})
	s.mu.Lock()
	s.hold[path] = ch
	s.mu.Unlock()
	return ch
}

func (s *seoSite) hitCount(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

func (s *seoSite) urls(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "%s/p%d\n", s.srv.URL, i)
	}
	return b.String()
}

func newTestSEOService(repo repository.SEORunRepository, orgID uuid.UUID) *seoService {
	agents := &seoAgentRepo{agent: &model.Agent{ID: uuid.New(), OrgID: orgID}}
	return NewSEOServiceFull(repo, agents, nil, seo.Config{}, nil).(*seoService)
}

func launchSEO(t *testing.T, svc *seoService, orgID uuid.UUID, urls string) uuid.UUID {
	t.Helper()
	run, err := svc.CreateRun(context.Background(), model.CreateSEORunRequest{
		AgentID: uuid.New(), Source: "urls", URLs: urls, Mode: "improve", Keywords: "devops jobs, hire engineers",
	}, orgID, nil)
	if err != nil {
		t.Fatalf("create run: %v", err)
	}
	return run.ID
}

func waitSEOStatus(t *testing.T, repo *memSEORunRepo, id uuid.UUID, want string) *model.SEORun {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		run, err := repo.GetByID(context.Background(), id)
		if err == nil && run.Status == want {
			return run
		}
		if time.Now().After(deadline) {
			got := "?"
			if run != nil {
				got = run.Status
			}
			t.Fatalf("run status: want %q, got %q", want, got)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func waitEntered(t *testing.T, site *seoSite, path string) {
	t.Helper()
	select {
	case p := <-site.in:
		if p != path {
			t.Fatalf("entered %s, want %s", p, path)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("loop never reached %s", path)
	}
}

// comparableReport is the report as JSON with its unordered keyword list
// sorted, for comparing two runs' reports.
func comparableReport(t *testing.T, run *model.SEORun) string {
	t.Helper()
	if run.Report == nil {
		t.Fatal("no report")
	}
	r := *run.Report
	kw := append([]string(nil), r.KeywordsFound...)
	sort.Strings(kw)
	r.KeywordsFound = kw
	b, _ := json.Marshal(struct {
		Report model.SEOReport
		Score  *model.SEOScore
		Pub    *model.SEOPublishResult
	}{r, run.Score, run.Publish})
	return string(b)
}

func TestSEOPause_StopsBetweenPagesAndKeepsFinishedPages(t *testing.T) {
	site := newSEOSite(t)
	repo := newMemSEORunRepo()
	org := uuid.New()
	svc := newTestSEOService(repo, org)
	other := newTestSEOService(repo, org) // another replica: no loop of its own

	release := site.holdPage("/p2")
	id := launchSEO(t, svc, org, site.urls(4))
	waitEntered(t, site, "/p2")

	// The pause lands on the replica that is not running the loop.
	if err := other.PauseRun(context.Background(), id, org); err != nil {
		t.Fatalf("pause: %v", err)
	}
	mod := seo.Module(svc)
	st, err := mod.Status(context.Background(), org, id)
	if err != nil || st.Status != "running" || st.Message != "Pausing after the current page" {
		t.Fatalf("while pausing: %+v %v", st, err)
	}
	close(release) // p2 finishes; the loop pauses before p3

	run := waitSEOStatus(t, repo, id, "paused")
	want := []string{"completed", "completed", "queued", "queued"}
	for i, p := range run.Pages {
		if p.Status != want[i] {
			t.Fatalf("page %d status %q, want %q", i+1, p.Status, want[i])
		}
	}
	if run.Pages[1].Score == nil || len(run.Pages[1].Issues) == 0 {
		t.Fatal("page 2's results were not kept")
	}
	if run.Progress.Completed != 2 || run.Progress.PauseRequested || run.CompletedAt != nil {
		t.Fatalf("progress after pause: %+v completed_at=%v", run.Progress, run.CompletedAt)
	}
	if site.hitCount("/p3") != 0 {
		t.Fatal("page 3 was started after the pause")
	}
	st, err = mod.Status(context.Background(), org, id)
	if err != nil || agentmodule.RunStatus(st.Status) != "paused" || st.Message != "Paused after page 2 of 4" {
		t.Fatalf("status hook: %+v %v", st, err)
	}
	// Paused is not failed or stale: it stays paused.
	time.Sleep(50 * time.Millisecond)
	if run := waitSEOStatus(t, repo, id, "paused"); run.ErrorMessage != nil {
		t.Fatalf("paused run has an error: %q", *run.ErrorMessage)
	}
}

func TestSEOResume_SkipsFinishedPagesAndMatchesUninterruptedReport(t *testing.T) {
	site := newSEOSite(t)
	repo := newMemSEORunRepo()
	org := uuid.New()
	svc := newTestSEOService(repo, org)

	// Reference: the same pages, uninterrupted.
	ref := launchSEO(t, svc, org, site.urls(4))
	refRun := waitSEOStatus(t, repo, ref, "completed")

	release := site.holdPage("/p2")
	id := launchSEO(t, svc, org, site.urls(4))
	waitEntered(t, site, "/p2")
	if err := svc.PauseRun(context.Background(), id, org); err != nil {
		t.Fatalf("pause: %v", err)
	}
	close(release)
	waitSEOStatus(t, repo, id, "paused")
	before := map[string]int{}
	for _, p := range []string{"/p1", "/p2", "/p3", "/p4"} {
		before[p] = site.hitCount(p)
	}

	// A restarted server (a new service on the same rows) resumes it.
	restarted := newTestSEOService(repo, org)
	if err := restarted.ResumeRun(context.Background(), id, org); err != nil {
		t.Fatalf("resume: %v", err)
	}
	run := waitSEOStatus(t, repo, id, "completed")

	if site.hitCount("/p1") != before["/p1"] || site.hitCount("/p2") != before["/p2"] {
		t.Fatal("resume re-analysed pages finished before the pause")
	}
	if site.hitCount("/p3") != before["/p3"]+1 || site.hitCount("/p4") != before["/p4"]+1 {
		t.Fatal("resume did not analyse the remaining pages once each")
	}
	for i, p := range run.Pages {
		if p.Status != "completed" {
			t.Fatalf("page %d: %q", i+1, p.Status)
		}
	}
	if run.Progress.Completed != 4 || run.Progress.Phase != "done" {
		t.Fatalf("progress: %+v", run.Progress)
	}
	if got, want := comparableReport(t, run), comparableReport(t, refRun); got != want {
		t.Fatalf("resumed report differs from uninterrupted run:\n got %s\nwant %s", got, want)
	}
	if err := svc.ResumeRun(context.Background(), id, org); !isRefused(err) {
		t.Fatalf("resume of a completed run: %v", err)
	}
}

func TestSEOCancel_PausedRun(t *testing.T) {
	site := newSEOSite(t)
	repo := newMemSEORunRepo()
	org := uuid.New()
	svc := newTestSEOService(repo, org)

	release := site.holdPage("/p1")
	id := launchSEO(t, svc, org, site.urls(3))
	waitEntered(t, site, "/p1")
	if err := svc.PauseRun(context.Background(), id, org); err != nil {
		t.Fatalf("pause: %v", err)
	}
	close(release)
	waitSEOStatus(t, repo, id, "paused")

	run, err := svc.CancelRun(context.Background(), id, org)
	if err != nil || run.Status != "cancelled" {
		t.Fatalf("cancel paused: %v %+v", err, run)
	}
	waitSEOStatus(t, repo, id, "cancelled")
	if err := svc.ResumeRun(context.Background(), id, org); !isRefused(err) {
		t.Fatalf("resume of a cancelled run: %v", err)
	}
}

func TestSEOCancel_RacingAPauseEndsCancelled(t *testing.T) {
	site := newSEOSite(t)
	repo := newMemSEORunRepo()
	org := uuid.New()
	svc := newTestSEOService(repo, org)
	other := newTestSEOService(repo, org)

	release := site.holdPage("/p1")
	id := launchSEO(t, svc, org, site.urls(3))
	waitEntered(t, site, "/p1")
	if err := svc.PauseRun(context.Background(), id, org); err != nil {
		t.Fatalf("pause: %v", err)
	}
	// Stop from a replica with no handle on the loop: only the row says so.
	if _, err := other.CancelRun(context.Background(), id, org); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	close(release)
	time.Sleep(100 * time.Millisecond) // let the loop reach its check and write
	run := waitSEOStatus(t, repo, id, "cancelled")
	if run.ErrorMessage == nil || *run.ErrorMessage != "cancelled by operator" {
		t.Fatalf("error message: %v", run.ErrorMessage)
	}
	if site.hitCount("/p2") != 0 {
		t.Fatal("the loop went on after Stop")
	}
}

func TestSEOPause_QueuedRunPausesAtOnceAndResumes(t *testing.T) {
	site := newSEOSite(t)
	repo := newMemSEORunRepo()
	org := uuid.New()
	svc := newTestSEOService(repo, org)

	run := &model.SEORun{
		ID: uuid.New(), OrgID: org, Status: "queued", Mode: "analyze", Source: "urls",
		Keywords: "devops", Progress: &model.SEOProgress{Phase: "queued", Total: 2},
		Pages: []model.SEOPageReport{
			{Path: site.srv.URL + "/p1", SourceURL: site.srv.URL + "/p1", Status: "queued"},
			{Path: site.srv.URL + "/p2", SourceURL: site.srv.URL + "/p2", Status: "queued"},
		},
	}
	_ = repo.Create(context.Background(), run)
	if err := svc.PauseRun(context.Background(), run.ID, org); err != nil {
		t.Fatalf("pause queued: %v", err)
	}
	waitSEOStatus(t, repo, run.ID, "paused")
	st, _ := seo.Module(svc).Status(context.Background(), org, run.ID)
	if st.Message != "Paused before the first page" {
		t.Fatalf("message: %q", st.Message)
	}
	if err := svc.ResumeRun(context.Background(), run.ID, org); err != nil {
		t.Fatalf("resume: %v", err)
	}
	waitSEOStatus(t, repo, run.ID, "completed")
}

func TestSEOPause_RefusedWhenFinishedOrSinglePage(t *testing.T) {
	site := newSEOSite(t)
	repo := newMemSEORunRepo()
	org := uuid.New()
	svc := newTestSEOService(repo, org)
	mod := seo.Module(svc)

	id := launchSEO(t, svc, org, site.urls(2))
	waitSEOStatus(t, repo, id, "completed")
	err := mod.Pause(context.Background(), org, id)
	var refused *agentmodule.RefusedError
	if !errors.As(err, &refused) || !strings.Contains(refused.Reason, "already finished") {
		t.Fatalf("pause of a completed run: %v", err)
	}
	if !mod.CanPause(context.Background(), org, id) {
		t.Fatal("a two-page run should offer Pause")
	}

	release := site.holdPage("/p1")
	single := launchSEO(t, svc, org, site.srv.URL+"/p1")
	waitEntered(t, site, "/p1")
	if mod.CanPause(context.Background(), org, single) {
		t.Fatal("a single-page run should not offer Pause")
	}
	if err := mod.Pause(context.Background(), org, single); !isRefused(err) {
		t.Fatalf("pause of a single-page run: %v", err)
	}
	close(release)
	waitSEOStatus(t, repo, single, "completed")
}

func isRefused(err error) bool {
	var r *agentmodule.RefusedError
	return errors.As(err, &r)
}
