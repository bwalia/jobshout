package jobs_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/jobs/jobstest"
	"github.com/jobshout/server/internal/usage"
)

func quickEnv(t *testing.T, record bool) (*jobstest.MemStore, *jobs.Tracker, http.Handler, uuid.UUID, uuid.UUID) {
	t.Helper()
	jobs.ResetDrivers()
	t.Cleanup(jobs.ResetDrivers)
	st := jobstest.NewMemStore()
	tr := jobs.NewTracker(st, nil, jobs.Options{RecordInstant: record})
	prev := jobs.Default()
	jobs.SetDefault(tr)
	t.Cleanup(func() { jobs.SetDefault(prev); tr.Close() })

	org, user := uuid.New(), uuid.New()
	actions := map[string]jobs.QuickAction{
		"POST /blogs/runs/{runID}/publish": {Title: "Publish an article", Source: "Article Writer"},
		"POST /research":                   {Title: "Research a topic", Source: "Research", Type: jobs.TypeScraping},
	}
	root := chi.NewRouter()
	match := func(method, path string) string {
		rctx := chi.NewRouteContext()
		if !root.Match(rctx, method, path) {
			return ""
		}
		return rctx.RoutePattern()
	}
	root.Route("/api/v1", func(r chi.Router) {
		r.Group(func(r chi.Router) {
			r.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					next.ServeHTTP(w, r.WithContext(usage.WithActor(r.Context(), org.String(), user.String(), "web")))
				})
			})
			r.Use(jobs.QuickActions(match, actions))
			r.Route("/blogs", func(r chi.Router) {
				r.Post("/runs/{runID}/publish", func(w http.ResponseWriter, r *http.Request) {
					if chi.URLParam(r, "runID") == "bad" {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusBadGateway)
						_, _ = w.Write([]byte(`{"error":"Insights rejected the article: missing title"}`))
						return
					}
					w.WriteHeader(http.StatusOK)
				})
				r.Post("/runs/{runID}/cancel", func(w http.ResponseWriter, r *http.Request) {})
			})
			r.Route("/research", func(r chi.Router) {
				r.Post("/", func(w http.ResponseWriter, r *http.Request) {
					if record && jobs.From(r.Context()) == uuid.Nil {
						t.Error("the handler should run under its task")
					}
				})
				r.Get("/trending", func(w http.ResponseWriter, r *http.Request) {})
			})
		})
	})
	return st, tr, root, org, user
}

func send(h http.Handler, method, path string) int {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader("{}")))
	return rec.Code
}

func allJobs(t *testing.T, st *jobstest.MemStore, tr *jobs.Tracker, org, user uuid.UUID) []jobs.Job {
	t.Helper()
	tr.Flush()
	svc := jobs.NewService(st, tr, nil)
	page, err := svc.List(context.Background(), jobs.Caller{OrgID: org, UserID: &user, Role: "member"}, jobs.Filter{}, false)
	if err != nil {
		t.Fatal(err)
	}
	return page.Data
}

func TestQuickActionsRecordListedRequests(t *testing.T) {
	st, tr, h, org, user := quickEnv(t, true)
	if code := send(h, http.MethodPost, "/api/v1/blogs/runs/"+uuid.NewString()+"/publish"); code != 200 {
		t.Fatalf("code = %d", code)
	}
	send(h, http.MethodPost, "/api/v1/research")
	send(h, http.MethodPost, "/api/v1/research/")           // trailing slash: same route
	send(h, http.MethodPost, "/api/v1/blogs/runs/x/cancel") // not listed
	send(h, http.MethodGet, "/api/v1/research/trending")    // reads are not tasks

	js := allJobs(t, st, tr, org, user)
	if len(js) != 3 {
		t.Fatalf("jobs = %d, want 3: %+v", len(js), js)
	}
	byTitle := map[string]int{}
	for _, j := range js {
		byTitle[j.Title]++
		if j.Status != jobs.StatusCompleted {
			t.Errorf("%s: status %s", j.Title, j.Status)
		}
		if j.UserID == nil || *j.UserID != user {
			t.Errorf("%s: owner %v, want the caller", j.Title, j.UserID)
		}
	}
	if byTitle["Publish an article"] != 1 || byTitle["Research a topic"] != 2 {
		t.Fatalf("titles = %v", byTitle)
	}
}

func TestQuickActionsFailWithTheErrorShown(t *testing.T) {
	st, tr, h, org, user := quickEnv(t, true)
	if code := send(h, http.MethodPost, "/api/v1/blogs/runs/bad/publish"); code != http.StatusBadGateway {
		t.Fatalf("code = %d", code)
	}
	js := allJobs(t, st, tr, org, user)
	if len(js) != 1 || js[0].Status != jobs.StatusFailed || js[0].ErrorMessage != "Insights rejected the article: missing title" {
		t.Fatalf("jobs = %+v", js)
	}
}

func TestQuickActionsOffRecordNothing(t *testing.T) {
	st, tr, h, org, user := quickEnv(t, false)
	send(h, http.MethodPost, "/api/v1/research")
	if js := allJobs(t, st, tr, org, user); len(js) != 0 {
		t.Fatalf("JOBS_RECORD_INSTANT=false should record nothing: %+v", js)
	}
}
