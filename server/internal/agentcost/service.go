package agentcost

import (
	"context"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/usage"
)

// Resolver names the model a step of agent will run on next. ok is false
// when nothing is configured to do the step (no image provider, no
// workstation). It is wired in main, where the configuration lives.
type Resolver func(ctx context.Context, agent *model.Agent, builtin string, st agentmodule.CostStep) (m Model, ok bool)

// Catalog lists the text models the org may pick from.
type Catalog func(ctx context.Context) []Model

// Service answers an agent page's questions about models and cost.
type Service struct {
	Store   Store
	Book    *usage.Book
	FX      *usage.FX
	Resolve Resolver
	// Catalog and Tier back the model picker; either may be nil.
	Catalog Catalog
	Tier    func(model string) string
	// CreditGBP is what one credit is worth (USAGE_CREDIT_GBP); 0: no
	// credits. ConfirmGBP is the estimate above which a run asks first.
	CreditGBP  float64
	ConfirmGBP float64
	// Env reads server settings (OnlyIf); nil is os.Getenv.
	Env func(string) string
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) fx() float64 {
	if s.FX == nil {
		return 0
	}
	return s.FX.Rate()
}

// Builtin is the specialist an agent is, "" for an agent a user made.
func Builtin(a *model.Agent) string {
	if a == nil || a.Metadata == nil {
		return ""
	}
	b, _ := a.Metadata[model.MetadataKeyBuiltin].(string)
	return b
}

// Steps are an agent's steps: its specialist's, or a custom agent's one.
func Steps(a *model.Agent) []agentmodule.CostStep {
	b := Builtin(a)
	if b == "" {
		return CustomAgentSteps
	}
	if mod, ok := agentmodule.Lookup(b); ok {
		return mod.Steps
	}
	return CustomAgentSteps
}

// Plan resolves each step's model and price for the next run.
func (s *Service) Plan(ctx context.Context, a *model.Agent) []Priced {
	steps := Steps(a)
	out := make([]Priced, 0, len(steps))
	org := &a.OrgID
	for _, st := range steps {
		p := Priced{CostStep: st}
		if st.Model == agentmodule.ModelExternal {
			p.Use = Model{Service: st.Service}
		} else if s.Resolve != nil {
			m, ok := s.Resolve(ctx, a, Builtin(a), st)
			p.Use = m
			p.Off = !ok
		} else {
			p.Off = true
		}
		if !s.enabled(st.OnlyIf) {
			p.Off = true
		}
		p.Price = PriceOf(s.Book, org, p.Use, st.Kind, s.now())
		out = append(out, p)
	}
	return out
}

// enabled reads an OnlyIf setting: "X" needs X true, "!X" needs X not false.
func (s *Service) enabled(setting string) bool {
	if setting == "" {
		return true
	}
	get := s.Env
	if get == nil {
		get = os.Getenv
	}
	name, negate := strings.CutPrefix(setting, "!")
	v := strings.ToLower(strings.TrimSpace(get(name)))
	if negate {
		return v != "false" && v != "0" && v != "no" && v != "off"
	}
	return v == "true" || v == "1" || v == "yes" || v == "on"
}

// Values are the launch inputs with the schema's defaults filled in, so an
// estimate made before the user touches the form matches the run they get.
func Values(a *model.Agent, values map[string]string) map[string]string {
	out := map[string]string{}
	if mod, ok := agentmodule.Lookup(Builtin(a)); ok {
		for _, f := range mod.Schema.Fields {
			if f.Default != "" {
				out[f.Key] = f.Default
			}
		}
	}
	for k, v := range values {
		if strings.TrimSpace(v) != "" {
			out[k] = v
		}
	}
	return out
}

// pastRuns is how many past runs an estimate learns from.
const pastRuns = 20

// Estimate is what a run of a with values should cost, learned from the
// viewer's own runs (or, with none, the org's).
func (s *Service) Estimate(ctx context.Context, scope usage.Scope, a *model.Agent, values map[string]string) (Estimate, error) {
	plan := s.Plan(ctx, a)
	var past []PastRun
	if s.Store != nil {
		var err error
		past, err = s.Store.PastRuns(ctx, scope, a.ID, pastRuns)
		if err != nil {
			return Estimate{}, err
		}
		if len(past) == 0 && scope.UserID != nil {
			past, err = s.Store.PastRuns(ctx, usage.Scope{OrgID: scope.OrgID}, a.ID, pastRuns)
			if err != nil {
				return Estimate{}, err
			}
		}
	}
	est := Compute(Inputs{Steps: plan, Book: s.Book, OrgID: &a.OrgID, Values: Values(a, values),
		Past: past, FX: s.fx(), CreditGBP: s.CreditGBP, At: s.now()})
	if s.ConfirmGBP > 0 {
		est.ConfirmAboveGBP = usage.Float(s.ConfirmGBP)
	}
	return est, nil
}

// Run is one run's cost so far (or final), each model named with the step it
// served.
func (s *Service) Run(ctx context.Context, scope usage.Scope, a *model.Agent, taskID *uuid.UUID) (*Run, error) {
	run, err := s.Store.Run(ctx, scope, a.ID, taskID)
	if err != nil || run == nil {
		return run, err
	}
	plan := s.Plan(ctx, a)
	for i := range run.Models {
		m := &run.Models[i]
		for _, st := range plan {
			if belongs(st, PastCall{Stage: m.Stage, ModelType: m.ModelType}, plan) {
				m.Step, m.StepLabel, m.Does = st.Key, st.Label, st.Does
				break
			}
		}
	}
	if run.Status == usage.StatusRunning && len(run.Models) > 0 {
		cur := run.Models[0]
		for _, m := range run.Models[1:] {
			if m.LastAt.After(cur.LastAt) {
				cur = m
			}
		}
		run.Current = &cur
	}
	run.Credits = s.credits(run.Cost)
	sort.SliceStable(run.Models, func(i, j int) bool { return val(run.Models[i].Cost.USD) > val(run.Models[j].Cost.USD) })
	return run, nil
}

// Stats are the viewer's totals for the agent, with "today" and "this
// month" cut in loc and a daily series over the last 30 days.
func (s *Service) Stats(ctx context.Context, scope usage.Scope, a *model.Agent, from, to time.Time, loc *time.Location) (*Stats, error) {
	now := s.now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	st, err := s.Store.Stats(ctx, StatsQuery{Scope: scope, AgentID: a.ID, From: from, To: to,
		Today: today, Month: month, Days: today.AddDate(0, 0, -29), TZ: loc.String()})
	if err != nil {
		return nil, err
	}
	st.CreditsThisMonth = s.credits(st.Month)
	return st, nil
}

func (s *Service) credits(m usage.Money) *float64 {
	if s.CreditGBP <= 0 || m.GBP == nil {
		return nil
	}
	c := math.Round(*m.GBP/s.CreditGBP*10) / 10
	return &c
}

// Choice is a model the user may run the agent on, and what a typical run
// on it costs.
type Choice struct {
	Provider string       `json:"provider"`
	Model    string       `json:"model"`
	Tier     string       `json:"tier"`
	Label    string       `json:"label"`
	Price    PriceView    `json:"price"`
	RunCost  *usage.Money `json:"typical_run_cost"`
	Current  bool         `json:"current"`
}

// tierLabels are the picker's words for MODEL_TIERS' tiers.
var tierLabels = map[string]string{"fast": "Fast & cheap", "balanced": "Balanced", "frontier": "Best quality"}

// Choices are the text models the agent may run on, when its own model runs
// its text steps (a custom agent, or steps marked AgentChoice), cheapest
// first, each with the cost of a typical run on it.
func (s *Service) Choices(ctx context.Context, a *model.Agent, plan []Priced) []Choice {
	if s.Catalog == nil {
		return nil
	}
	choosable := Builtin(a) == ""
	for _, st := range plan {
		if st.AgentChoice {
			choosable = true
		}
	}
	if !choosable {
		return nil
	}
	var current Model
	for _, st := range plan {
		if st.Kind == usage.TypeText && (st.AgentChoice || Builtin(a) == "") && !st.Off {
			current = st.Use
			break
		}
	}
	values := Values(a, nil)
	var out []Choice
	for _, m := range s.Catalog(ctx) {
		price := PriceOf(s.Book, &a.OrgID, m, usage.TypeText, s.now())
		if !price.Known {
			continue
		}
		alt := make([]Priced, len(plan))
		for i, st := range plan {
			alt[i] = st
			if st.Kind == usage.TypeText && (st.AgentChoice || Builtin(a) == "") {
				alt[i].Use, alt[i].Price, alt[i].Off = m, price, false
			}
		}
		est := Compute(Inputs{Steps: alt, Book: s.Book, OrgID: &a.OrgID, Values: values, FX: s.fx(), At: s.now()})
		c := Choice{Provider: m.Provider, Model: m.Model, Price: price,
			Current: m.Provider == current.Provider && m.Model == current.Model}
		if s.Tier != nil {
			c.Tier = s.Tier(m.Model)
		}
		if price.SelfHosted {
			c.Tier = "self_hosted"
		}
		c.Label = tierLabels[c.Tier]
		if c.Tier == "self_hosted" {
			c.Label = "Self-hosted"
		}
		total := est.Total
		c.RunCost = &total
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool { return val(out[i].RunCost.USD) < val(out[j].RunCost.USD) })
	return out
}

func val(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}
