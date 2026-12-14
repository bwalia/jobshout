package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/jobs/jobstest"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
)

type jobAudit struct {
	mu      sync.Mutex
	entries []*model.AuditLog
}

func (a *jobAudit) RecordAction(_ context.Context, l *model.AuditLog) error {
	a.mu.Lock()
	a.entries = append(a.entries, l)
	a.mu.Unlock()
	return nil
}

type jobEnv struct {
	t       *testing.T
	tracker *jobs.Tracker
	router  chi.Router
	audit   *jobAudit
	org     uuid.UUID
	owner   uuid.UUID
	other   uuid.UUID
}

func newJobEnv(t *testing.T) *jobEnv {
	t.Helper()
	jobs.ResetDrivers()
	t.Cleanup(jobs.ResetDrivers)
	st := jobstest.NewMemStore()
	tr := jobs.NewTracker(st, nil, jobs.Options{})
	t.Cleanup(tr.Close)
	audit := &jobAudit{}
	h := NewJobHandler(jobs.NewService(st, tr, nil), audit, nil)
	r := chi.NewRouter()
	r.Route("/jobs", func(r chi.Router) {
		r.Get("/", h.List)
		r.Get("/summary", h.Summary)
		r.Get("/throughput", h.Throughput)
		r.Post("/bulk", h.Bulk)
		r.Post("/clear-completed", h.ClearCompleted)
		r.Route("/{jobID}", func(r chi.Router) {
			r.Get("/", h.Get)
			r.Delete("/", h.Delete)
			r.Get("/events", h.Events)
			r.Post("/pause", h.Pause)
			r.Post("/resume", h.Resume)
			r.Post("/stop", h.Stop)
			r.Post("/retry", h.Retry)
		})
	})
	return &jobEnv{t: t, tracker: tr, router: r, audit: audit, org: uuid.New(), owner: uuid.New(), other: uuid.New()}
}

func (e *jobEnv) start(s jobs.Spec) uuid.UUID {
	s.OrgID = e.org
	if s.UserID == nil {
		u := e.owner
		s.UserID = &u
	}
	_, id := e.tracker.Start(context.Background(), s)
	e.tracker.Flush()
	return id
}

func (e *jobEnv) do(method, path string, user uuid.UUID, role string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	ctx := context.WithValue(req.Context(), middleware.ContextKeyOrgID, e.org.String())
	ctx = context.WithValue(ctx, middleware.ContextKeyUserID, user.String())
	ctx = context.WithValue(ctx, middleware.ContextKeyRole, role)
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req.WithContext(ctx))
	e.tracker.Flush()
	return rec
}

func TestJobEndpointsControlLoop(t *testing.T) {
	e := newJobEnv(t)
	stopped := false
	jobs.RegisterDriver("coop", jobs.Driver{
		Resume: func(context.Context, *jobs.Job, *uuid.UUID) error { return nil },
		Stop:   func(context.Context, *jobs.Job, *uuid.UUID) error { stopped = true; return nil },
	})
	id := e.start(jobs.Spec{Title: "Import contacts", Source: "Import", Type: jobs.TypeImport, RunKind: "coop", CanPause: true})
	base := "/jobs/" + id.String()

	rec := e.do("POST", base+"/pause", e.owner, "member", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body)
	}
	var j jobs.Job
	_ = json.Unmarshal(rec.Body.Bytes(), &j)
	if j.ControlRequested == nil || *j.ControlRequested != "pause" {
		t.Fatalf("pause should be requested: %+v", j)
	}
	// The worker acknowledges at its next check.
	e.tracker.Paused(id, map[string]int{"row": 40})
	e.tracker.Flush()

	if rec = e.do("POST", base+"/pause", e.owner, "member", nil); rec.Code != http.StatusConflict {
		t.Fatalf("pause a paused task: %d", rec.Code)
	}
	if rec = e.do("POST", base+"/resume", e.owner, "member", nil); rec.Code != http.StatusOK {
		t.Fatalf("resume: %d %s", rec.Code, rec.Body)
	}
	if rec = e.do("POST", base+"/stop", e.owner, "member", nil); rec.Code != http.StatusOK || !stopped {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &j)
	if j.Status != jobs.StatusStopped {
		t.Fatalf("stopped status: %s", j.Status)
	}
	if rec = e.do("POST", base+"/stop", e.owner, "member", nil); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "stopped") {
		t.Fatalf("stop twice: %d %s", rec.Code, rec.Body)
	}
	if rec = e.do("POST", base+"/retry", e.owner, "member", nil); rec.Code != http.StatusConflict {
		t.Fatalf("retry with no retry driver: %d", rec.Code)
	}

	rec = e.do("GET", base+"/events", e.owner, "member", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Pause requested") {
		t.Fatalf("events: %d %s", rec.Code, rec.Body)
	}
	if rec = e.do("DELETE", base, e.owner, "member", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec = e.do("GET", base, e.owner, "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("get deleted: %d", rec.Code)
	}

	e.audit.mu.Lock()
	defer e.audit.mu.Unlock()
	var actions []string
	for _, a := range e.audit.entries {
		actions = append(actions, a.Action)
		if a.UserID == nil || *a.UserID != e.owner || a.ResourceID == nil || *a.ResourceID != id {
			t.Fatalf("audit entry missing who/what: %+v", a)
		}
	}
	if strings.Join(actions, ",") != "job.pause,job.resume,job.stop,job.delete" {
		t.Fatalf("audit trail: %v", actions)
	}
}

func TestJobEndpointsAccessAndErrors(t *testing.T) {
	e := newJobEnv(t)
	id := e.start(jobs.Spec{Title: "Mine"})
	base := "/jobs/" + id.String()

	if rec := e.do("POST", base+"/stop", e.other, "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("another member: %d", rec.Code)
	}
	if rec := e.do("POST", base+"/stop", e.owner, "viewer", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d", rec.Code)
	}
	if rec := e.do("GET", "/jobs/"+uuid.NewString(), e.owner, "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d", rec.Code)
	}
	if rec := e.do("GET", "/jobs/nope", e.owner, "member", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", rec.Code)
	}
	if rec := e.do("POST", base+"/pause", e.owner, "member", nil); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "can't be paused") {
		t.Fatalf("pause unpausable: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("POST", base+"/stop", e.other, "admin", nil); rec.Code != http.StatusOK {
		t.Fatalf("admin stop: %d %s", rec.Code, rec.Body)
	}
}

func TestJobListFiltersAndCounts(t *testing.T) {
	e := newJobEnv(t)
	e.start(jobs.Spec{Title: "Summer hiring video", Source: "Video Producer"})
	done := e.start(jobs.Spec{Title: "Weekly report", Source: "Reports"})
	e.tracker.Complete(done, nil)
	e.tracker.Flush()
	other := e.other
	e.start(jobs.Spec{Title: "Someone else's", UserID: &other})

	rec := e.do("GET", "/jobs?status=completed", e.owner, "member", nil)
	var p jobs.Page
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != http.StatusOK || p.Total != 1 || p.Data[0].Title != "Weekly report" {
		t.Fatalf("status filter: %d %s", rec.Code, rec.Body)
	}
	if p.Counts["running"] != 1 || p.Counts["completed"] != 1 || p.Counts["all"] != 2 {
		t.Fatalf("counts ignore the status filter and other users: %v", p.Counts)
	}
	rec = e.do("GET", "/jobs?search=summer", e.owner, "member", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if p.Total != 1 {
		t.Fatalf("search: %s", rec.Body)
	}
	if rec = e.do("GET", "/jobs?status=bogus", e.owner, "member", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad status: %d", rec.Code)
	}
	if rec = e.do("GET", "/jobs?from=yesterday", e.owner, "member", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad date: %d", rec.Code)
	}
	rec = e.do("GET", "/jobs?scope=all", e.owner, "admin", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if p.Total != 3 {
		t.Fatalf("admin scope=all: %d", p.Total)
	}

	rec = e.do("GET", "/jobs/summary?since=2000-01-01T00:00:00Z", e.owner, "member", nil)
	var sum jobs.Summary
	_ = json.Unmarshal(rec.Body.Bytes(), &sum)
	if sum.Running != 1 || len(sum.Finished) != 1 {
		t.Fatalf("summary: %s", rec.Body)
	}
}

func TestJobBulkAndClear(t *testing.T) {
	e := newJobEnv(t)
	a := e.start(jobs.Spec{Title: "a"})
	b := e.start(jobs.Spec{Title: "b"})
	c := e.start(jobs.Spec{Title: "c"})
	e.tracker.Complete(c, nil)
	e.tracker.Flush()

	rec := e.do("POST", "/jobs/bulk", e.owner, "member", map[string]any{"action": "stop", "ids": []string{a.String(), b.String(), c.String()}})
	var out struct {
		Succeeded, Failed int
		Results           []jobs.BulkResult
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusOK || out.Succeeded != 2 || out.Failed != 1 || out.Results[2].Error == "" {
		t.Fatalf("bulk: %d %s", rec.Code, rec.Body)
	}
	if rec = e.do("POST", "/jobs/bulk", e.owner, "member", map[string]any{"action": "retry", "ids": []string{a.String()}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("bulk retry is not offered: %d", rec.Code)
	}
	if rec = e.do("POST", "/jobs/bulk", e.owner, "member", map[string]any{"action": "stop", "ids": []string{"x"}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", rec.Code)
	}

	rec = e.do("POST", "/jobs/clear-completed", e.owner, "member", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted":1`) {
		t.Fatalf("clear: %d %s", rec.Code, rec.Body)
	}
	if rec = e.do("GET", "/jobs/"+c.String(), e.owner, "member", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("cleared job still there: %d", rec.Code)
	}
}

// The Runs chart: one entry per day, quiet days as zeros (not missing, which
// drew a flat line through the busy days), and the same scope as the list.
func TestJobThroughputFillsQuietDays(t *testing.T) {
	e := newJobEnv(t)
	done := e.start(jobs.Spec{Title: "Report"})
	e.tracker.Complete(done, nil)
	failed := e.start(jobs.Spec{Title: "Article"})
	e.tracker.Fail(failed, "quota")
	e.start(jobs.Spec{Title: "Still running"})
	other := e.other
	theirs := e.start(jobs.Spec{Title: "Someone else's", UserID: &other})
	e.tracker.Complete(theirs, nil)
	e.tracker.Flush()

	get := func(path, role string) []jobs.DayCount {
		t.Helper()
		rec := e.do("GET", path, e.owner, role, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		var body struct{ Data []jobs.DayCount }
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return body.Data
	}
	days := get("/jobs/throughput?days=7&tz=UTC", "member")
	if len(days) != 7 {
		t.Fatalf("want 7 days, got %d: %+v", len(days), days)
	}
	today := days[6]
	if today.Day != time.Now().UTC().Format("2006-01-02") || today.Completed != 1 || today.Failed != 1 {
		t.Fatalf("today should count my 1 completed and 1 failed job only: %+v", today)
	}
	for _, d := range days[:6] {
		if d.Completed != 0 || d.Failed != 0 || d.Day == "" {
			t.Fatalf("quiet days are zeros with a date: %+v", d)
		}
	}
	if all := get("/jobs/throughput?days=7&tz=UTC&scope=all", "admin"); all[6].Completed != 2 {
		t.Fatalf("an admin asking for everyone sees the org's jobs: %+v", all[6])
	}
	for _, bad := range []string{"/jobs/throughput?days=0", "/jobs/throughput?days=91", "/jobs/throughput?tz=Mars/Base"} {
		if rec := e.do("GET", bad, e.owner, "member", nil); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: want 400, got %d", bad, rec.Code)
		}
	}
}
