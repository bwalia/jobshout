package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentcost"
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/usage"
)

// fakeAgentCostStore answers canned runs and records what it was asked.
type fakeAgentCostStore struct {
	scope   usage.Scope
	stats   agentcost.StatsQuery
	taskID  *uuid.UUID
	past    []agentcost.PastRun
	noRun   bool
	running bool
}

func (f *fakeAgentCostStore) PastRuns(_ context.Context, s usage.Scope, _ uuid.UUID, _ int) ([]agentcost.PastRun, error) {
	f.scope = s
	return f.past, nil
}

func (f *fakeAgentCostStore) Run(_ context.Context, s usage.Scope, _ uuid.UUID, taskID *uuid.UUID) (*agentcost.Run, error) {
	f.scope, f.taskID = s, taskID
	if f.noRun {
		return nil, nil
	}
	m := func(u, g float64) usage.Money { return usage.Money{USD: &u, GBP: &g} }
	status := usage.StatusSuccess
	if f.running {
		status = usage.StatusRunning
	}
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	return &agentcost.Run{EventID: uuid.New(), Status: status, StartedAt: t0, Cost: m(0.5, 0.4),
		Models: []agentcost.RunModel{
			{Provider: "claude", Model: "claude-sonnet-5-5", ModelType: usage.TypeText, Stage: "agent", Calls: 3,
				Cost: m(0.1, 0.08), LastAt: t0.Add(time.Minute)},
			{Provider: "flux", Model: "flux-2-pro", ModelType: usage.TypeImage, Calls: 1, Units: 1,
				Cost: m(0.4, 0.32), LastAt: t0.Add(2 * time.Minute)},
		}}, nil
}

func (f *fakeAgentCostStore) Stats(_ context.Context, q agentcost.StatsQuery) (*agentcost.Stats, error) {
	f.scope, f.stats = q.Scope, q
	usd, gbp := 2.0, 1.6
	m := usage.Money{USD: &usd, GBP: &gbp}
	return &agentcost.Stats{Runs: 4, Total: m, Average: m, Month: m, Today: m, LastRun: &m,
		ByModel: []agentcost.ModelCost{{Provider: "claude", Model: "claude-sonnet-5-5", Cost: m}},
		Daily:   []agentcost.DayCost{{Day: "2026-12-09", Runs: 1, Cost: m}}}, nil
}

type agentCostFixture struct {
	store  *fakeAgentCostStore
	router http.Handler
	agent  *model.Agent
	org    uuid.UUID
}

func newAgentCostFixture(t *testing.T, showCost bool, creditGBP float64) agentCostFixture {
	t.Helper()
	org := uuid.New()
	sonnet := "claude"
	name := "claude-sonnet-5-5"
	a := &model.Agent{ID: uuid.New(), OrgID: org, Name: "Helper", ModelProvider: &sonnet, ModelName: &name}
	store := &fakeAgentCostStore{}
	svc := &agentcost.Service{
		Store: store, Book: usage.NewBook(usage.SeedPrices()), FX: usage.NewFX(0.8),
		Resolve: func(_ context.Context, a *model.Agent, _ string, st agentmodule.CostStep) (agentcost.Model, bool) {
			return agentcost.Model{Provider: *a.ModelProvider, Model: *a.ModelName}, true
		},
		Catalog: func(context.Context) []agentcost.Model {
			return []agentcost.Model{{Provider: "claude", Model: "claude-sonnet-5-5"}, {Provider: "claude", Model: "claude-haiku-5-5"},
				{Provider: "openai", Model: "gpt-unpriced"}}
		},
		CreditGBP: creditGBP, ConfirmGBP: 1,
		Now: func() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) },
	}
	agents := func(_ context.Context, id uuid.UUID) (*model.Agent, error) {
		if id == a.ID {
			return a, nil
		}
		return nil, errors.New("agent not found")
	}
	uh := NewUsageHandler(nil, svc.Book, svc.FX, func(string) bool { return false }, showCost, nil)
	h := NewAgentCostHandler(svc, agents, uh, nil)
	r := chi.NewRouter()
	r.Route("/agents/{agentID}", func(r chi.Router) {
		r.Get("/cost/models", h.Models)
		r.Post("/estimate", h.Estimate)
		r.Get("/usage", h.Usage)
		r.Get("/cost/runs/{taskID}", h.Run)
	})
	return agentCostFixture{store: store, router: r, agent: a, org: org}
}

func (f agentCostFixture) do(t *testing.T, method, path, body string, w who) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(usageRequest(path, w).Context())
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, r)
	return rec
}

func TestAgentUsageEndpointScopesToTheViewer(t *testing.T) {
	f := newAgentCostFixture(t, true, 0)
	me := who{user: uuid.New(), org: f.org, role: "member"}
	rec := f.do(t, "GET", "/agents/"+f.agent.ID.String()+"/usage?from=2026-12-01&to=2026-12-09&tz=Europe/London", "", me)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if f.store.scope.UserID == nil || *f.store.scope.UserID != me.user || *f.store.scope.OrgID != f.org {
		t.Fatalf("scope %+v", f.store.scope)
	}
	q := f.store.stats
	london, _ := time.LoadLocation("Europe/London")
	if !q.From.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, london)) || !q.To.Equal(time.Date(2026, 12, 10, 0, 0, 0, 0, london)) {
		t.Fatalf("period %v – %v", q.From, q.To)
	}
	if !q.Today.Equal(time.Date(2026, 12, 9, 0, 0, 0, 0, london)) || !q.Month.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, london)) ||
		!q.Days.Equal(time.Date(2026, 11, 10, 0, 0, 0, 0, london)) || q.TZ != "Europe/London" {
		t.Fatalf("today %v month %v days %v tz %s", q.Today, q.Month, q.Days, q.TZ)
	}
	var st agentcost.Stats
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.Runs != 4 || st.Total.GBP == nil || *st.Total.GBP != 1.6 || st.LastRun == nil || len(st.Daily) != 1 {
		t.Fatalf("body %s", rec.Body)
	}

	// A member can't see the whole org; an admin can.
	if rec := f.do(t, "GET", "/agents/"+f.agent.ID.String()+"/usage?scope=org", "", me); rec.Code != http.StatusForbidden {
		t.Fatalf("member asking for org: %d", rec.Code)
	}
	admin := who{user: uuid.New(), org: f.org, role: "admin"}
	if rec := f.do(t, "GET", "/agents/"+f.agent.ID.String()+"/usage?scope=org", "", admin); rec.Code != http.StatusOK ||
		f.store.scope.UserID != nil || *f.store.scope.OrgID != f.org {
		t.Fatalf("admin org scope: %d %+v", rec.Code, f.store.scope)
	}
	// Bad dates.
	if rec := f.do(t, "GET", "/agents/"+f.agent.ID.String()+"/usage?from=2026-12-09&to=2026-12-01", "", me); rec.Code != http.StatusBadRequest {
		t.Fatalf("reversed period: %d", rec.Code)
	}
}

func TestAgentCostOtherOrgsAgentIsNotFound(t *testing.T) {
	f := newAgentCostFixture(t, true, 0)
	stranger := who{user: uuid.New(), org: uuid.New(), role: "admin"}
	for _, path := range []string{"/usage", "/cost/models", "/cost/runs/latest"} {
		if rec := f.do(t, "GET", "/agents/"+f.agent.ID.String()+path, "", stranger); rec.Code != http.StatusNotFound {
			t.Fatalf("%s from another org: %d", path, rec.Code)
		}
	}
	if rec := f.do(t, "GET", "/agents/not-a-uuid/usage", "", stranger); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", rec.Code)
	}
}

func TestAgentEstimateEndpoint(t *testing.T) {
	f := newAgentCostFixture(t, true, 0.10)
	me := who{user: uuid.New(), org: f.org, role: "member"}
	// One past run whose call was unpriced: it says nothing about cost, so
	// the estimate is the price list's.
	f.store.past = []agentcost.PastRun{{Calls: []agentcost.PastCall{{Stage: "agent", ModelType: usage.TypeText, Calls: 1, Unpriced: 1}}}}
	rec := f.do(t, "POST", "/agents/"+f.agent.ID.String()+"/estimate", `{"values":{"topic":"x","count":3}}`, me)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var est agentcost.Estimate
	if err := json.Unmarshal(rec.Body.Bytes(), &est); err != nil {
		t.Fatal(err)
	}
	// A custom agent: one text step, 6 calls × (3000 in × $2 + 600 out × $10) / 1M.
	want := 6 * (3000*2.0 + 600*10.0) / 1e6
	if len(est.Models) != 1 || est.Models[0].Model != "claude-sonnet-5-5" || est.Total.USD == nil || *est.Total.USD != want {
		t.Fatalf("estimate %s", rec.Body)
	}
	if est.TotalGBP == nil || *est.TotalGBP != want*0.8 || est.Credits == nil || est.ConfirmAboveGBP == nil {
		t.Fatalf("gbp/credits/confirm: %s", rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"estimated_total_gbp"`) || !strings.Contains(rec.Body.String(), `"range_low"`) {
		t.Fatalf("wire names: %s", rec.Body)
	}
	// The viewer's own history first.
	if f.store.scope.UserID == nil || *f.store.scope.UserID != me.user {
		t.Fatalf("history scope %+v", f.store.scope)
	}
	// An empty body is a default run.
	if rec := f.do(t, "POST", "/agents/"+f.agent.ID.String()+"/estimate", "", me); rec.Code != http.StatusOK {
		t.Fatalf("empty body: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(t, "POST", "/agents/"+f.agent.ID.String()+"/estimate", `{nope`, me); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad body: %d", rec.Code)
	}
}

func TestAgentCostHiddenFromMembersButCreditsShown(t *testing.T) {
	f := newAgentCostFixture(t, false, 0.10)
	me := who{user: uuid.New(), org: f.org, role: "member"}
	rec := f.do(t, "POST", "/agents/"+f.agent.ID.String()+"/estimate", `{}`, me)
	var est agentcost.Estimate
	_ = json.Unmarshal(rec.Body.Bytes(), &est)
	if est.Total.USD != nil || est.TotalGBP != nil || est.Models[0].Cost.USD != nil || est.ConfirmAboveGBP != nil {
		t.Fatalf("money leaked: %s", rec.Body)
	}
	if est.Credits == nil {
		t.Fatalf("credits should stay: %s", rec.Body)
	}
	rec = f.do(t, "GET", "/agents/"+f.agent.ID.String()+"/cost/models", "", me)
	if strings.Contains(rec.Body.String(), "input_per_m") || strings.Contains(rec.Body.String(), `"show_cost":true`) {
		t.Fatalf("prices leaked: %s", rec.Body)
	}
	rec = f.do(t, "GET", "/agents/"+f.agent.ID.String()+"/usage", "", me)
	if strings.Contains(rec.Body.String(), `"gbp":1.6`) {
		t.Fatalf("usage money leaked: %s", rec.Body)
	}
	// An admin sees it all.
	admin := who{user: uuid.New(), org: f.org, role: "admin"}
	rec = f.do(t, "GET", "/agents/"+f.agent.ID.String()+"/usage", "", admin)
	if !strings.Contains(rec.Body.String(), `"gbp":1.6`) {
		t.Fatalf("admin: %s", rec.Body)
	}
}

func TestAgentModelsEndpointOffersPricedChoices(t *testing.T) {
	f := newAgentCostFixture(t, true, 0)
	me := who{user: uuid.New(), org: f.org, role: "member"}
	rec := f.do(t, "GET", "/agents/"+f.agent.ID.String()+"/cost/models", "", me)
	var body struct {
		Steps []struct {
			Label, Provider, Model string
			Price                  agentcost.PriceView
			Choosable              bool `json:"choosable"`
		}
		Choices []agentcost.Choice
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Steps) != 1 || body.Steps[0].Model != "claude-sonnet-5-5" || !body.Steps[0].Price.Known ||
		*body.Steps[0].Price.InputPerM != 2 || !body.Steps[0].Choosable {
		t.Fatalf("steps %s", rec.Body)
	}
	// The unpriced model is left out; cheapest first; the current one marked.
	if len(body.Choices) != 2 || body.Choices[0].Model != "claude-haiku-5-5" || !body.Choices[1].Current ||
		*body.Choices[0].RunCost.USD >= *body.Choices[1].RunCost.USD {
		t.Fatalf("choices %s", rec.Body)
	}
}

func TestAgentRunCostLiveAndReceipt(t *testing.T) {
	f := newAgentCostFixture(t, true, 0.10)
	me := who{user: uuid.New(), org: f.org, role: "member"}
	f.store.running = true
	rec := f.do(t, "GET", "/agents/"+f.agent.ID.String()+"/cost/runs/latest", "", me)
	var run agentcost.Run
	_ = json.Unmarshal(rec.Body.Bytes(), &run)
	if rec.Code != http.StatusOK || f.store.taskID != nil || run.Current == nil || run.Current.Model != "flux-2-pro" {
		t.Fatalf("live run: %d %s", rec.Code, rec.Body)
	}
	// Most expensive first, each named with its step.
	if run.Models[0].Model != "flux-2-pro" || run.Models[1].StepLabel != "Thinking" || run.Credits == nil || *run.Credits != 4 {
		t.Fatalf("receipt lines: %s", rec.Body)
	}
	task := uuid.New()
	f.store.running = false
	rec = f.do(t, "GET", "/agents/"+f.agent.ID.String()+"/cost/runs/"+task.String(), "", me)
	_ = json.Unmarshal(rec.Body.Bytes(), &run)
	if f.store.taskID == nil || *f.store.taskID != task || strings.Contains(rec.Body.String(), `"current"`) {
		t.Fatalf("finished run: %s", rec.Body)
	}
	f.store.noRun = true
	if rec := f.do(t, "GET", "/agents/"+f.agent.ID.String()+"/cost/runs/latest", "", me); rec.Code != http.StatusNoContent {
		t.Fatalf("no runs: %d", rec.Code)
	}
}
