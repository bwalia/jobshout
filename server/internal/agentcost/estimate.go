// Package agentcost tells a user, on an agent's page, which models the agent
// runs on and what a run costs: before (an estimate), during (the cost so
// far) and after (a receipt). It reads the same price list (usage.Book) and
// the same per-call records (usage_records) as the Usage tab, so the numbers
// agree everywhere.
//
// Each specialist declares its steps (agentmodule.CostStep); a custom agent
// is one text step on its own model. Nothing here names an agent.
package agentcost

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// CustomAgentSteps are the steps of an agent a user made: it thinks and acts
// in a loop on its own model.
var CustomAgentSteps = []agentmodule.CostStep{{
	Key: "agent", Label: "Thinking", Does: "Plans the work, uses its tools and writes the answer",
	Kind: usage.TypeText, Model: agentmodule.ModelAgent,
	Calls: 6, InTokens: 3000, OutTokens: 600,
}}

// Model is a step's model as resolved for the next run.
type Model struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// Service names an external service step instead.
	Service string `json:"service,omitempty"`
}

// PriceView is what a model costs, in USD: per 1M tokens, or per unit.
type PriceView struct {
	Known       bool     `json:"known"`
	SelfHosted  bool     `json:"self_hosted"`
	InputPerM   *float64 `json:"input_per_m,omitempty"`
	OutputPerM  *float64 `json:"output_per_m,omitempty"`
	UnitPrice   *float64 `json:"unit_price,omitempty"`
	UnitType    string   `json:"unit_type,omitempty"`
	EffectiveAt string   `json:"effective_from,omitempty"`
}

// Priced is a step with its model and price.
type Priced struct {
	agentmodule.CostStep
	// Use is the model the next run will use for the step.
	Use   Model
	Price PriceView
	// Off: the server does not make this step now (a setting turns it off,
	// or nothing is configured to do it).
	Off bool
}

// PriceOf looks a model's price up for viewers in org.
func PriceOf(book *usage.Book, org *uuid.UUID, m Model, kind string, at time.Time) PriceView {
	if m.Service != "" || m.Provider == "" || book == nil {
		return PriceView{}
	}
	p, ok := book.Lookup(org, m.Provider, m.Model, at)
	if !ok {
		return PriceView{}
	}
	v := PriceView{Known: true, SelfHosted: p.SelfHosted, UnitType: p.UnitType, EffectiveAt: p.EffectiveFrom.Format("2006-01-02")}
	if p.SelfHosted {
		return v
	}
	if p.InputPerM > 0 || p.OutputPerM > 0 {
		v.InputPerM, v.OutputPerM = usage.Float(p.InputPerM), usage.Float(p.OutputPerM)
	}
	if p.UnitPrice > 0 {
		v.UnitPrice = usage.Float(p.UnitPrice)
	}
	_ = kind
	return v
}

// PastRun is one of the user's earlier runs of the agent: its launch
// values and what each of its AI calls cost.
type PastRun struct {
	EventID uuid.UUID
	At      time.Time
	Values  map[string]string
	Calls   []PastCall
}

// PastCall is the cost of the calls of one stage on one model in a run.
type PastCall struct {
	Stage     string
	ModelType string
	Provider  string
	Model     string
	Calls     int
	Unpriced  int
	USD       float64
}

// Line is one step of an estimate.
type Line struct {
	Step           string  `json:"step"`
	Label          string  `json:"label"`
	Does           string  `json:"does,omitempty"`
	Kind           string  `json:"kind"`
	Provider       string  `json:"provider"`
	Model          string  `json:"model"`
	Service        string  `json:"service,omitempty"`
	EstimatedUnits float64 `json:"estimated_units"`
	UnitType       string  `json:"unit_type"`
	// Cost is nil when the step can't be priced (no price, external).
	Cost       *usage.Money `json:"estimated_cost"`
	SelfHosted bool         `json:"self_hosted"`
	// Basis is how the cost was arrived at: price (the price list and a
	// typical run), history (the user's past runs) or both.
	Basis string `json:"basis"`
}

// Estimate is what a run with the given inputs should cost.
type Estimate struct {
	Models   []Line      `json:"models"`
	Total    usage.Money `json:"estimated_total"`
	Low      usage.Money `json:"range_low"`
	High     usage.Money `json:"range_high"`
	TotalGBP *float64    `json:"estimated_total_gbp"`
	LowGBP   *float64    `json:"range_low_gbp"`
	HighGBP  *float64    `json:"range_high_gbp"`
	Credits  *float64    `json:"estimated_credits"`
	// PastRuns is how many of the user's runs the estimate learned from.
	PastRuns int `json:"past_runs"`
	// Partial: a step could not be priced, so the total leaves it out.
	Partial bool `json:"partial"`
	// Free: every step runs on self-hosted models or no model at all.
	Free bool `json:"free"`
	// ConfirmAboveGBP: the page asks before a run estimated above this.
	ConfirmAboveGBP *float64 `json:"confirm_above_gbp,omitempty"`
}

// Inputs for Compute.
type Inputs struct {
	Steps  []Priced
	Book   *usage.Book
	OrgID  *uuid.UUID
	Values map[string]string
	Past   []PastRun
	FX     float64 // USD → GBP
	// CreditGBP is what one credit is worth; 0 means the app has no credits.
	CreditGBP float64
	At        time.Time
}

// priorWeight is how many past runs the price-list estimate counts as: one
// past run moves the estimate a third of the way to what it cost.
const priorWeight = 2.0

// Compute estimates a run. It is a pure function of its inputs.
func Compute(in Inputs) Estimate {
	est := Estimate{PastRuns: len(in.Past), Free: true}
	var total, low, high float64
	for _, st := range in.Steps {
		if st.Off || !Included(st.CostStep, in.Values) {
			continue
		}
		scale := scaleOf(st.CostStep, in.Values)
		line := Line{Step: st.Key, Label: st.Label, Does: st.Does, Kind: st.Kind,
			Provider: st.Use.Provider, Model: st.Use.Model, Service: st.Use.Service, SelfHosted: st.Price.SelfHosted}
		if st.Kind == usage.TypeText {
			line.EstimatedUnits = math.Round(st.Calls * scale * float64(st.InTokens+st.OutTokens))
			line.UnitType = "token"
		} else {
			line.EstimatedUnits = st.Units * scale
			line.UnitType = st.UnitType
		}

		base, baseOK := priceStep(in, st, scale)
		hist, n, hlo, hhi := history(in, st, scale)
		var usd, lo, hi float64
		switch {
		case n > 0 && baseOK:
			usd = (hist*float64(n) + base*priorWeight) / (float64(n) + priorWeight)
			lo, hi = math.Min(hlo, base*0.7), math.Max(hhi, base*1.5)
			line.Basis = "both"
		case n > 0:
			usd, lo, hi = hist, hlo, hhi
			line.Basis = "history"
		case baseOK:
			usd, lo, hi = base, base*0.6, base*1.6
			line.Basis = "price"
		default:
			est.Models = append(est.Models, line)
			if st.Use.Service == "" {
				est.Partial = true
				est.Free = false
			}
			continue
		}
		lo, hi = math.Min(lo, usd), math.Max(hi, usd)
		if usd > 0 {
			est.Free = false
		}
		m := money(usd, in.FX)
		line.Cost = &m
		total += usd
		low += lo
		high += hi
		est.Models = append(est.Models, line)
	}
	est.Total, est.Low, est.High = money(total, in.FX), money(low, in.FX), money(high, in.FX)
	est.TotalGBP, est.LowGBP, est.HighGBP = est.Total.GBP, est.Low.GBP, est.High.GBP
	if in.CreditGBP > 0 {
		c := math.Ceil(*est.Total.GBP/in.CreditGBP*10) / 10
		est.Credits = &c
	}
	return est
}

// priceStep prices a typical run of a step from the price list.
func priceStep(in Inputs, st Priced, scale float64) (float64, bool) {
	if st.Use.Service != "" || st.Use.Provider == "" || in.Book == nil {
		return 0, false
	}
	var m usage.Measure
	if st.Kind == usage.TypeText || st.Kind == usage.TypeEmbedding {
		calls := st.Calls * scale
		m.InputTokens = usage.Int(int(math.Round(calls * float64(st.InTokens))))
		m.OutputTokens = usage.Int(int(math.Round(calls * float64(st.OutTokens))))
	} else {
		m.Units, m.UnitType = st.Units*scale, st.UnitType
	}
	q := in.Book.Quote(in.OrgID, st.Use.Provider, st.Use.Model, in.At, m)
	return q.USD, q.Known
}

// history is what this step cost in the user's past runs, per unit of its
// scale, times this run's scale: the mean, the lowest and the highest.
func history(in Inputs, st Priced, scale float64) (mean float64, n int, lo, hi float64) {
	lo = math.Inf(1)
	for _, run := range in.Past {
		usd, priced, seen := 0.0, true, false
		for _, c := range run.Calls {
			if !belongs(st, c, in.Steps) {
				continue
			}
			seen = true
			if c.Unpriced > 0 {
				priced = false
			}
			usd += c.USD
		}
		if !seen || !priced {
			continue
		}
		then := scaleOf(st.CostStep, run.Values)
		v := usd / then * scale
		mean += v
		lo, hi = math.Min(lo, v), math.Max(hi, v)
		n++
	}
	if n == 0 {
		return 0, 0, 0, 0
	}
	return mean / float64(n), n, lo, hi
}

// belongs says whether a past call was made by step st: its stage is the
// step's, or, when no step claims the stage, it is the only step of the
// call's model type.
func belongs(st Priced, c PastCall, all []Priced) bool {
	if stageOf(st.CostStep, c.Stage) {
		return true
	}
	for _, o := range all {
		if stageOf(o.CostStep, c.Stage) {
			return false
		}
	}
	if st.Kind != c.ModelType {
		return false
	}
	for _, o := range all {
		if o.Key != st.Key && o.Kind == c.ModelType {
			// Several steps of this kind and none claims the stage: the
			// first one takes it.
			return firstOfKind(all, c.ModelType) == st.Key
		}
	}
	return true
}

func stageOf(st agentmodule.CostStep, stage string) bool {
	if stage == "" {
		return false
	}
	if len(st.Stages) == 0 {
		return strings.EqualFold(st.Key, stage)
	}
	for _, s := range st.Stages {
		if p, ok := strings.CutSuffix(s, "*"); ok && strings.HasPrefix(stage, p) || strings.EqualFold(s, stage) {
			return true
		}
	}
	return false
}

func firstOfKind(all []Priced, kind string) string {
	for _, o := range all {
		if o.Kind == kind {
			return o.Key
		}
	}
	return ""
}

// scaleOf is how many of its ScaleBy units a run asks for (1 when the step
// does not scale).
func scaleOf(st agentmodule.CostStep, values map[string]string) float64 {
	if st.ScaleBy == "" {
		return 1
	}
	v := st.Default
	if raw := strings.TrimSpace(values[st.ScaleBy]); raw != "" {
		if f, err := strconv.ParseFloat(raw, 64); err == nil && f > 0 {
			v = f
		}
	}
	if st.Max > 0 && v > st.Max {
		v = st.Max
	}
	if v <= 0 {
		v = 1
	}
	return v
}

// Included says whether a run with values makes this step: an optional
// step ("captions" or "motion=animated") only when its field says so.
func Included(st agentmodule.CostStep, values map[string]string) bool {
	if st.Optional == "" {
		return true
	}
	key, want, eq := strings.Cut(st.Optional, "=")
	got := strings.TrimSpace(values[key])
	if eq {
		return strings.EqualFold(got, want)
	}
	return truthy(got)
}

func truthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "false", "0", "no", "off":
		return false
	}
	return true
}

func money(usd, fx float64) usage.Money {
	u := round(usd)
	g := round(usd * fx)
	return usage.Money{USD: &u, GBP: &g}
}

func round(v float64) float64 { return math.Round(v*1e8) / 1e8 }
