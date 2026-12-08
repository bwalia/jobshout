package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentcost"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/usage"
)

// AgentCostHandler serves the models-and-cost panel of an agent's page
// (/api/v1/agents/{agentID}/cost/*): which models the agent runs on, what a
// run should cost, what the current run has cost so far, and the viewer's
// totals for the agent. Money follows the Usage tab's rule: hidden from
// everyone but admins when USAGE_SHOW_PROVIDER_COST is false; credits, when
// the app has them, are always shown.
type AgentCostHandler struct {
	svc      *agentcost.Service
	agent    func(ctx context.Context, id uuid.UUID) (*model.Agent, error)
	usage    *UsageHandler
	showCost bool
	logger   *zap.Logger
}

// NewAgentCostHandler creates an AgentCostHandler. usage supplies who may
// see what, exactly as on the Usage tab.
func NewAgentCostHandler(svc *agentcost.Service, agent func(context.Context, uuid.UUID) (*model.Agent, error),
	usageHandler *UsageHandler, logger *zap.Logger) *AgentCostHandler {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &AgentCostHandler{svc: svc, agent: agent, usage: usageHandler, showCost: usageHandler.showCost, logger: logger}
}

// load reads the agent of the URL, the viewer's own org's only.
func (h *AgentCostHandler) load(w http.ResponseWriter, r *http.Request) (*model.Agent, viewer, bool) {
	v := h.usage.viewer(r)
	id, err := uuid.Parse(chi.URLParam(r, "agentID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid agent ID")
		return nil, v, false
	}
	a, err := h.agent(r.Context(), id)
	orgID := middleware.GetOrgID(r.Context())
	if err != nil || a == nil || orgID == "" || a.OrgID.String() != orgID {
		RespondError(w, http.StatusNotFound, "agent not found")
		return nil, v, false
	}
	return a, v, true
}

// scope is the viewer's own usage, or the org's for an admin asking with
// ?scope=org.
func (h *AgentCostHandler) scope(w http.ResponseWriter, r *http.Request, v viewer) (usage.Scope, bool) {
	s, err := v.scope(r)
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, errScope) {
			code = http.StatusForbidden
		}
		RespondError(w, code, err.Error())
		return s, false
	}
	return s, true
}

func (h *AgentCostHandler) canSeeCost(v viewer) bool { return h.showCost || v.admin() }

// stepView is one step of the agent, for the "Powered by" badges.
type stepView struct {
	Key        string              `json:"key"`
	Label      string              `json:"label"`
	Does       string              `json:"does"`
	Kind       string              `json:"kind"`
	Provider   string              `json:"provider"`
	Model      string              `json:"model"`
	Service    string              `json:"service,omitempty"`
	Off        bool                `json:"off"`
	Price      agentcost.PriceView `json:"price"`
	UnitType   string              `json:"unit_type,omitempty"`
	ScaleBy    string              `json:"scale_by,omitempty"`
	Optional   string              `json:"optional,omitempty"`
	ChooseHere bool                `json:"choosable"`
}

// Models handles GET /agents/{agentID}/cost/models: the agent's steps and
// the model each will run on, with prices, and the models it may switch to.
func (h *AgentCostHandler) Models(w http.ResponseWriter, r *http.Request) {
	a, v, ok := h.load(w, r)
	if !ok {
		return
	}
	plan := h.svc.Plan(r.Context(), a)
	steps := make([]stepView, 0, len(plan))
	for _, p := range plan {
		steps = append(steps, stepView{Key: p.Key, Label: p.Label, Does: p.Does, Kind: p.Kind,
			Provider: p.Use.Provider, Model: p.Use.Model, Service: p.Use.Service, Off: p.Off, Price: p.Price,
			UnitType: p.UnitType, ScaleBy: p.ScaleBy, Optional: p.Optional,
			ChooseHere: p.AgentChoice || agentcost.Builtin(a) == ""})
	}
	choices := h.svc.Choices(r.Context(), a, plan)
	body := map[string]any{
		"agent_id":   a.ID,
		"agent_name": a.Name,
		"steps":      steps,
		"choices":    choices,
		"show_cost":  h.canSeeCost(v),
		"is_admin":   v.admin(),
		"fx_usd_gbp": h.svc.FX.Rate(),
		"credits":    h.svc.CreditGBP > 0,
		"credit_gbp": nilIfZero(h.svc.CreditGBP),
	}
	if !h.canSeeCost(v) {
		for i := range steps {
			steps[i].Price = hidePrice(steps[i].Price)
		}
		for i := range choices {
			choices[i].Price = hidePrice(choices[i].Price)
		}
		HideMoney(choices)
	}
	RespondJSON(w, http.StatusOK, body)
}

func hidePrice(p agentcost.PriceView) agentcost.PriceView {
	return agentcost.PriceView{Known: p.Known, SelfHosted: p.SelfHosted, UnitType: p.UnitType}
}

func nilIfZero(f float64) *float64 {
	if f == 0 {
		return nil
	}
	return &f
}

// Estimate handles POST /agents/{agentID}/estimate: what a run with the
// body's launch values should cost. The body is {"values": {...}} or the
// values themselves.
func (h *AgentCostHandler) Estimate(w http.ResponseWriter, r *http.Request) {
	// Asking for a price is not something the user did: keep it out of
	// their activity.
	usage.SkipRequest(r.Context())
	a, v, ok := h.load(w, r)
	if !ok {
		return
	}
	s, ok := h.scope(w, r, v)
	if !ok {
		return
	}
	values, err := readValues(r)
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	est, err := h.svc.Estimate(r.Context(), s, a, values)
	if err != nil {
		h.logger.Error("agent cost: estimate", zap.Error(err))
		RespondError(w, http.StatusInternalServerError, "could not estimate the cost")
		return
	}
	if !h.canSeeCost(v) {
		HideMoney(&est)
		est.TotalGBP, est.LowGBP, est.HighGBP, est.ConfirmAboveGBP = nil, nil, nil, nil
	}
	RespondJSON(w, http.StatusOK, est)
}

// readValues reads {"values": {...}} or a flat object of launch values.
// Numbers and booleans are read as their text.
func readValues(r *http.Request) (map[string]string, error) {
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	if inner, ok := raw["values"]; ok {
		raw = nil
		if err := json.Unmarshal(inner, &raw); err != nil {
			return nil, err
		}
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		var s string
		if json.Unmarshal(v, &s) == nil {
			out[k] = s
			continue
		}
		if string(v) != "null" {
			out[k] = string(v)
		}
	}
	return out, nil
}

// Run handles GET /agents/{agentID}/cost/runs/{taskID}: one run's cost so
// far, or its receipt once it has finished. taskID "latest" is the newest
// run. 204 when the agent has no run.
func (h *AgentCostHandler) Run(w http.ResponseWriter, r *http.Request) {
	a, v, ok := h.load(w, r)
	if !ok {
		return
	}
	s, ok := h.scope(w, r, v)
	if !ok {
		return
	}
	var taskID *uuid.UUID
	if raw := chi.URLParam(r, "taskID"); raw != "latest" {
		id, err := uuid.Parse(raw)
		if err != nil {
			RespondError(w, http.StatusBadRequest, "invalid task ID")
			return
		}
		taskID = &id
	}
	run, err := h.svc.Run(r.Context(), s, a, taskID)
	if err != nil {
		h.logger.Error("agent cost: run", zap.Error(err))
		RespondError(w, http.StatusInternalServerError, "could not load the run's cost")
		return
	}
	if run == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !h.canSeeCost(v) {
		HideMoney(run)
	}
	RespondJSON(w, http.StatusOK, run)
}

// Usage handles GET /agents/{agentID}/usage?from=&to=&tz=: the viewer's
// totals for the agent (runs, cost, average, last run, today, this month,
// by model, per day).
func (h *AgentCostHandler) Usage(w http.ResponseWriter, r *http.Request) {
	a, v, ok := h.load(w, r)
	if !ok {
		return
	}
	s, ok := h.scope(w, r, v)
	if !ok {
		return
	}
	q := r.URL.Query()
	loc, err := time.LoadLocation(q.Get("tz"))
	if err != nil || q.Get("tz") == "" {
		loc = time.UTC
	}
	to := time.Now()
	from := to.AddDate(0, 0, -30)
	if raw := q.Get("from"); raw != "" {
		t, ok := parseWhen(raw, loc, false)
		if !ok {
			RespondError(w, http.StatusBadRequest, "invalid from")
			return
		}
		from = t
	}
	if raw := q.Get("to"); raw != "" {
		t, ok := parseWhen(raw, loc, true)
		if !ok {
			RespondError(w, http.StatusBadRequest, "invalid to")
			return
		}
		to = t
	}
	if !to.After(from) {
		RespondError(w, http.StatusBadRequest, "to must be after from")
		return
	}
	st, err := h.svc.Stats(r.Context(), s, a, from, to, loc)
	if err != nil {
		h.logger.Error("agent cost: usage", zap.Error(err))
		RespondError(w, http.StatusInternalServerError, "could not load this agent's usage")
		return
	}
	if !h.canSeeCost(v) {
		HideMoney(st)
	}
	RespondJSON(w, http.StatusOK, st)
}
