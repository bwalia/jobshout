package handler

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/usage"
)

// fakeUsageRepo records the filter it was asked for and answers canned data.
type fakeUsageRepo struct {
	repository.UsageEventRepository
	got   usage.Filter
	admin bool
}

func (f *fakeUsageRepo) Summary(_ context.Context, fl usage.Filter, admin bool) (*usage.Summary, error) {
	f.got, f.admin = fl, admin
	usd, gbp := 1.5, 1.2
	return &usage.Summary{TotalActions: 3, AICost: usage.Money{USD: &usd, GBP: &gbp},
		ByFeature: []usage.FeatureCount{{Feature: "Chat", Cost: usage.Money{USD: &usd, GBP: &gbp}}}}, nil
}

func (f *fakeUsageRepo) Costs(_ context.Context, fl usage.Filter) ([]usage.CostBucket, error) {
	f.got = fl
	usd := 2.0
	return []usage.CostBucket{{Total: usage.Money{USD: &usd}, ByModel: map[string]usage.Money{"gpt": {USD: &usd}}}}, nil
}

func (f *fakeUsageRepo) ExportRows(_ context.Context, fl usage.Filter, fn func(usage.EventRow, usage.CallTotals) error) error {
	f.got = fl
	usd, gbp := 0.0042, 0.0032
	return fn(usage.EventRow{CreatedAt: time.Date(2026, 12, 8, 14, 15, 0, 0, time.UTC), Feature: "Video Producer",
		Action: "video_generated", Description: "=HYPERLINK(\"x\")", ResourceName: "-1+1", Status: "success",
		Models: []string{"gpt-5.4-mini", "ltx-2"}, AICalls: 2, Cost: usage.Money{USD: &usd, GBP: &gbp}},
		usage.CallTotals{InputTokens: 1200, OutputTokens: 300, Units: 45, UnitType: "second"})
}

func (f *fakeUsageRepo) Features(context.Context, usage.Scope) ([]string, error) {
	return []string{"Chat"}, nil
}

type who struct {
	user, org uuid.UUID
	role      string
	email     string
}

func usageRequest(path string, w who) *http.Request {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	ctx := context.WithValue(r.Context(), middleware.ContextKeyUserID, w.user.String())
	ctx = context.WithValue(ctx, middleware.ContextKeyOrgID, w.org.String())
	ctx = context.WithValue(ctx, middleware.ContextKeyRole, w.role)
	ctx = context.WithValue(ctx, middleware.ContextKeyEmail, w.email)
	return r.WithContext(ctx)
}

func newUsageTestHandler(repo *fakeUsageRepo, showCost bool) http.Handler {
	h := NewUsageHandler(repo, usage.NewBook(usage.SeedPrices()), usage.NewFX(0.77),
		func(e string) bool { return e == "root@jobshout.test" }, showCost, nil)
	r := chi.NewRouter()
	r.Get("/usage/summary", h.Summary)
	r.Get("/usage/costs", h.Costs)
	r.Get("/usage/export", h.Export)
	r.Get("/usage/context", h.Context)
	r.Get("/usage/prices", h.Prices)
	return r
}

func TestUsageScopes(t *testing.T) {
	member := who{uuid.New(), uuid.New(), "member", "m@x.test"}
	admin := who{uuid.New(), member.org, "admin", "a@x.test"}
	root := who{uuid.New(), uuid.New(), "member", "root@jobshout.test"}
	cases := []struct {
		name  string
		path  string
		as    who
		code  int
		org   *uuid.UUID
		user  *uuid.UUID
		isAdm bool
	}{
		{"member sees own", "/usage/summary", member, 200, &member.org, &member.user, false},
		{"member cannot widen to org", "/usage/summary?scope=org", member, 403, nil, nil, false},
		{"member cannot read another user", "/usage/summary?user_id=" + admin.user.String(), member, 403, nil, nil, false},
		{"member cannot read all", "/usage/summary?scope=all", member, 403, nil, nil, false},
		{"admin sees org", "/usage/summary?scope=org", admin, 200, &admin.org, nil, true},
		{"admin filters a user", "/usage/summary?scope=org&user_id=" + member.user.String(), admin, 200, &admin.org, &member.user, true},
		{"admin cannot read another org", "/usage/summary?scope=org&org_id=" + root.org.String(), admin, 403, nil, nil, false},
		{"admin cannot read all", "/usage/summary?scope=all", admin, 403, nil, nil, false},
		{"platform admin reads all", "/usage/summary?scope=all", root, 200, nil, nil, true},
		{"platform admin reads one org", "/usage/summary?scope=all&org_id=" + member.org.String(), root, 200, &member.org, nil, true},
		{"bad scope", "/usage/summary?scope=everyone", member, 400, nil, nil, false},
		{"bad dates", "/usage/summary?from=2026-12-09&to=2026-12-01", member, 400, nil, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := &fakeUsageRepo{}
			w := httptest.NewRecorder()
			newUsageTestHandler(repo, true).ServeHTTP(w, usageRequest(c.path, c.as))
			if w.Code != c.code {
				t.Fatalf("status %d (%s)", w.Code, w.Body.String())
			}
			if c.code != 200 {
				return
			}
			if !eqID(repo.got.OrgID, c.org) || !eqID(repo.got.UserID, c.user) || repo.admin != c.isAdm {
				t.Fatalf("scope org=%v user=%v admin=%v", repo.got.OrgID, repo.got.UserID, repo.admin)
			}
		})
	}
}

func eqID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func TestUsageDatesAndTimezone(t *testing.T) {
	repo := &fakeUsageRepo{}
	m := who{uuid.New(), uuid.New(), "member", ""}
	w := httptest.NewRecorder()
	newUsageTestHandler(repo, true).ServeHTTP(w, usageRequest("/usage/costs?from=2026-12-01&to=2026-12-07&tz=Europe/London&groupBy=week", m))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if repo.got.From.Format(time.RFC3339) != "2026-12-01T00:00:00Z" || repo.got.To.Format(time.RFC3339) != "2026-12-08T00:00:00Z" {
		t.Fatalf("range %s – %s (a date as 'to' includes that whole day)", repo.got.From, repo.got.To)
	}
	if repo.got.TZ != "Europe/London" || repo.got.GroupBy != "week" {
		t.Fatalf("tz %q group %q", repo.got.TZ, repo.got.GroupBy)
	}
	w = httptest.NewRecorder()
	newUsageTestHandler(repo, true).ServeHTTP(w, usageRequest("/usage/costs?tz=Mars/Base", m))
	if w.Code != 200 || repo.got.TZ != "UTC" {
		t.Fatalf("unknown tz should fall back to UTC: %d %q", w.Code, repo.got.TZ)
	}
}

func TestUsageHidesProviderCost(t *testing.T) {
	member := who{uuid.New(), uuid.New(), "member", ""}
	admin := who{uuid.New(), member.org, "admin", ""}

	w := httptest.NewRecorder()
	newUsageTestHandler(&fakeUsageRepo{}, false).ServeHTTP(w, usageRequest("/usage/summary", member))
	var s usage.Summary
	_ = json.Unmarshal(w.Body.Bytes(), &s)
	if s.TotalActions != 3 || s.AICost.USD != nil || s.ByFeature[0].Cost.USD != nil {
		t.Fatalf("member saw cost: %s", w.Body.String())
	}
	w = httptest.NewRecorder()
	newUsageTestHandler(&fakeUsageRepo{}, false).ServeHTTP(w, usageRequest("/usage/costs", member))
	if strings.Contains(w.Body.String(), "2") && !strings.Contains(w.Body.String(), `"usd":null`) {
		t.Fatalf("member saw cost in buckets: %s", w.Body.String())
	}
	w = httptest.NewRecorder()
	newUsageTestHandler(&fakeUsageRepo{}, false).ServeHTTP(w, usageRequest("/usage/prices", member))
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("member saw prices: %s", w.Body.String())
	}
	// Admins always see it.
	w = httptest.NewRecorder()
	newUsageTestHandler(&fakeUsageRepo{}, false).ServeHTTP(w, usageRequest("/usage/summary?scope=org", admin))
	s = usage.Summary{}
	_ = json.Unmarshal(w.Body.Bytes(), &s)
	if s.AICost.USD == nil || *s.AICost.USD != 1.5 {
		t.Fatalf("admin lost cost: %s", w.Body.String())
	}
	var ctxBody map[string]any
	w = httptest.NewRecorder()
	newUsageTestHandler(&fakeUsageRepo{}, false).ServeHTTP(w, usageRequest("/usage/context", member))
	_ = json.Unmarshal(w.Body.Bytes(), &ctxBody)
	if ctxBody["show_cost"] != false || ctxBody["is_admin"] != false || ctxBody["fx_usd_gbp"] != 0.77 {
		t.Fatalf("context: %v", ctxBody)
	}
}

func TestUsageExportCSV(t *testing.T) {
	w := httptest.NewRecorder()
	m := who{uuid.New(), uuid.New(), "member", ""}
	newUsageTestHandler(&fakeUsageRepo{}, true).ServeHTTP(w, usageRequest("/usage/export?format=csv&from=2026-12-01&to=2026-12-08", m))
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") ||
		!strings.Contains(w.Header().Get("Content-Disposition"), "jobshout-usage-2026-12-01-to-2026-12-09.csv") {
		t.Fatalf("headers: %d %v", w.Code, w.Header())
	}
	rows, err := csv.NewReader(strings.NewReader(w.Body.String())).ReadAll()
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows %v %v", rows, err)
	}
	head, row := rows[0], rows[1]
	col := func(name string) string {
		for i, h := range head {
			if h == name {
				return row[i]
			}
		}
		t.Fatalf("no column %s in %v", name, head)
		return ""
	}
	if col("models") != "gpt-5.4-mini; ltx-2" || col("input_tokens") != "1200" || col("units") != "45" || col("cost_gbp") != "0.003200" {
		t.Fatalf("row %v", row)
	}
	// Spreadsheet formulas in user text are neutralised.
	if col("what_happened") != `'=HYPERLINK("x")` || col("item") != "'-1+1" {
		t.Fatalf("formula not escaped: %q %q", col("what_happened"), col("item"))
	}

	w = httptest.NewRecorder()
	newUsageTestHandler(&fakeUsageRepo{}, true).ServeHTTP(w, usageRequest("/usage/export?format=xlsx", m))
	if w.Code != 400 {
		t.Fatalf("xlsx: %d", w.Code)
	}
	// Without cost access the cost columns are absent.
	w = httptest.NewRecorder()
	newUsageTestHandler(&fakeUsageRepo{}, false).ServeHTTP(w, usageRequest("/usage/export", m))
	if strings.Contains(strings.SplitN(w.Body.String(), "\n", 2)[0], "cost_usd") {
		t.Fatal("cost columns exported to a viewer who may not see cost")
	}
}

func TestCurrentPrices(t *testing.T) {
	ps := CurrentPrices(usage.NewBook(usage.SeedPrices()), time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC))
	found := false
	for _, p := range ps {
		if p.Provider == "gemini" && p.Model == "gemini-3.8-flash*" {
			if found {
				t.Fatal("listed twice")
			}
			found = true
			if p.InputPerM != 1.50 {
				t.Fatalf("listed the superseded price: %+v", p)
			}
		}
	}
	if !found {
		t.Fatal("gemini-3.8-flash missing")
	}
}

func TestHideMoneyReachesNestedValues(t *testing.T) {
	usd := 1.0
	d := &usage.EventDetail{EventRow: usage.EventRow{Cost: usage.Money{USD: &usd}},
		Calls: []usage.CallRow{{Cost: usage.Money{USD: &usd}}}}
	HideMoney(d)
	if d.Cost.USD != nil || d.Calls[0].Cost.USD != nil {
		t.Fatalf("not hidden: %+v", d)
	}
	page := &usage.EventPage{Data: []usage.EventRow{{Cost: usage.Money{USD: &usd}}}}
	HideMoney(page)
	if page.Data[0].Cost.USD != nil {
		t.Fatal("page not hidden")
	}
}
