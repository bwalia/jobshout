package agentcost

import (
	"math"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

var at = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// book prices a text model at $2/$10 per 1M, an image model at $0.03 each,
// and the workstation as self-hosted.
func book() *usage.Book {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return usage.NewBook([]usage.Price{
		{Provider: "claude", Model: "claude-sonnet-5-5", ModelType: usage.TypeText, InputPerM: 2, OutputPerM: 10, EffectiveFrom: from},
		{Provider: "claude", Model: "claude-haiku-5-5", ModelType: usage.TypeText, InputPerM: 0.1, OutputPerM: 0.5, EffectiveFrom: from},
		{Provider: "flux", Model: "flux-2-pro", ModelType: usage.TypeImage, UnitPrice: 0.03, UnitType: "image", EffectiveFrom: from},
		{Provider: "workstation", Model: "*", ModelType: usage.TypeVideo, SelfHosted: true, EffectiveFrom: from},
	})
}

func priced(st agentmodule.CostStep, provider, model string) Priced {
	m := Model{Provider: provider, Model: model}
	return Priced{CostStep: st, Use: m, Price: PriceOf(book(), nil, m, st.Kind, at)}
}

var (
	script = agentmodule.CostStep{Key: "video_script", Label: "Script", Kind: usage.TypeText,
		Calls: 1.0 / 60, InTokens: 3000, OutTokens: 3000, ScaleBy: "length", Default: 60, Max: 180}
	pictures = agentmodule.CostStep{Key: "keyframes", Stages: []string{"image_*"}, Label: "Pictures", Kind: usage.TypeImage,
		Units: 1.0 / 6, UnitType: "image", ScaleBy: "length", Default: 60, Max: 180}
	motion = agentmodule.CostStep{Key: "video_render", Label: "Video", Kind: usage.TypeVideo, Optional: "motion=animated",
		Units: 1, UnitType: "second", ScaleBy: "length", Default: 60, Max: 180}
)

func steps() []Priced {
	return []Priced{
		priced(script, "claude", "claude-sonnet-5-5"),
		priced(pictures, "flux", "flux-2-pro"),
		priced(motion, "workstation", "ltx-2"),
	}
}

func TestEstimateFromPricesScalesWithInputs(t *testing.T) {
	est := Compute(Inputs{Steps: steps(), Book: book(), FX: 0.8, At: at,
		Values: map[string]string{"length": "120", "motion": "animated"}})
	// Script: 2 calls × (3000 in × $2 + 3000 out × $10) / 1M = $0.072.
	// Pictures: 20 images × $0.03 = $0.60. Video: self-hosted, $0.
	if len(est.Models) != 3 {
		t.Fatalf("lines %+v", est.Models)
	}
	if !near(*est.Models[0].Cost.USD, 0.072) || !near(*est.Models[1].Cost.USD, 0.60) || *est.Models[2].Cost.USD != 0 {
		t.Fatalf("lines: %v %v %v", *est.Models[0].Cost.USD, *est.Models[1].Cost.USD, *est.Models[2].Cost.USD)
	}
	if !near(*est.Total.USD, 0.672) || !near(*est.TotalGBP, 0.672*0.8) {
		t.Fatalf("total %v / £%v", *est.Total.USD, *est.TotalGBP)
	}
	if est.Models[1].EstimatedUnits != 20 || est.Models[1].UnitType != "image" || est.Models[0].Basis != "price" {
		t.Fatalf("units %+v", est.Models[1])
	}
	if !est.Models[2].SelfHosted || est.Free || est.Partial || est.PastRuns != 0 {
		t.Fatalf("flags %+v", est)
	}
	// No history: a range around the estimate.
	if !(*est.Low.USD < *est.Total.USD && *est.High.USD > *est.Total.USD) {
		t.Fatalf("range %v–%v around %v", *est.Low.USD, *est.High.USD, *est.Total.USD)
	}
	// Half the length, half the cost.
	half := Compute(Inputs{Steps: steps(), Book: book(), FX: 0.8, At: at,
		Values: map[string]string{"length": "60", "motion": "animated"}})
	if !near(*half.Total.USD*2, *est.Total.USD) {
		t.Fatalf("60s %v vs 120s %v", *half.Total.USD, *est.Total.USD)
	}
}

func TestEstimateScaleDefaultsAndCaps(t *testing.T) {
	blank := Compute(Inputs{Steps: steps()[:2], Book: book(), FX: 1, At: at, Values: map[string]string{"length": ""}})
	sixty := Compute(Inputs{Steps: steps()[:2], Book: book(), FX: 1, At: at, Values: map[string]string{"length": "60"}})
	if !near(*blank.Total.USD, *sixty.Total.USD) {
		t.Fatalf("blank length should be the 60s default: %v vs %v", *blank.Total.USD, *sixty.Total.USD)
	}
	huge := Compute(Inputs{Steps: steps()[:2], Book: book(), FX: 1, At: at, Values: map[string]string{"length": "99999"}})
	capped := Compute(Inputs{Steps: steps()[:2], Book: book(), FX: 1, At: at, Values: map[string]string{"length": "180"}})
	if !near(*huge.Total.USD, *capped.Total.USD) {
		t.Fatalf("length over Max not capped: %v vs %v", *huge.Total.USD, *capped.Total.USD)
	}
	junk := Compute(Inputs{Steps: steps()[:2], Book: book(), FX: 1, At: at, Values: map[string]string{"length": "-5"}})
	if !near(*junk.Total.USD, *sixty.Total.USD) {
		t.Fatalf("a negative length should fall back to the default")
	}
}

func TestOptionalAndOffStepsAreLeftOut(t *testing.T) {
	est := Compute(Inputs{Steps: steps(), Book: book(), FX: 1, At: at, Values: map[string]string{"motion": "stills"}})
	if len(est.Models) != 2 {
		t.Fatalf("stills should skip motion: %+v", est.Models)
	}
	off := steps()
	off[1].Off = true
	est = Compute(Inputs{Steps: off, Book: book(), FX: 1, At: at, Values: map[string]string{"motion": "animated"}})
	for _, l := range est.Models {
		if l.Step == "keyframes" {
			t.Fatal("an Off step was estimated")
		}
	}
	cv := agentmodule.CostStep{Key: "cv", Kind: usage.TypeText, Optional: "tailor_cv", Calls: 1, InTokens: 10, OutTokens: 10}
	for v, want := range map[string]bool{"": false, "false": false, "true": true, "yes": true} {
		if got := Included(cv, map[string]string{"tailor_cv": v}); got != want {
			t.Fatalf("tailor_cv=%q included=%v", v, got)
		}
	}
}

func TestUnpricedStepMakesEstimatePartial(t *testing.T) {
	st := steps()
	st[0] = priced(script, "openai", "gpt-unknown")
	est := Compute(Inputs{Steps: st, Book: book(), FX: 1, At: at, Values: map[string]string{"motion": "animated"}})
	if !est.Partial || est.Models[0].Cost != nil || est.Models[0].Model != "gpt-unknown" {
		t.Fatalf("unpriced: %+v", est)
	}
	if !near(*est.Total.USD, 0.30) { // 10 images × $0.03
		t.Fatalf("total without the unpriced step: %v", *est.Total.USD)
	}
}

func TestExternalStepIsShownNotPriced(t *testing.T) {
	scan := agentmodule.CostStep{Key: "scan", Label: "Security scan", Kind: usage.TypeText, Model: agentmodule.ModelExternal, Service: "Strix"}
	est := Compute(Inputs{Steps: []Priced{{CostStep: scan, Use: Model{Service: "Strix"}}}, Book: book(), FX: 1, At: at})
	if est.Partial || len(est.Models) != 1 || est.Models[0].Service != "Strix" || est.Models[0].Cost != nil {
		t.Fatalf("external: %+v", est)
	}
}

func TestSelfHostedOnlyIsFree(t *testing.T) {
	est := Compute(Inputs{Steps: []Priced{priced(motion, "workstation", "ltx-2")}, Book: book(), FX: 1, At: at,
		Values: map[string]string{"motion": "animated"}})
	if !est.Free || *est.Total.USD != 0 {
		t.Fatalf("self-hosted: %+v", est)
	}
}

func TestHistoryPullsTheEstimateTowardsPastRuns(t *testing.T) {
	// Two past 60-second videos whose script cost $0.10 and $0.20, against
	// a price-list estimate of $0.036 for 60s.
	past := []PastRun{
		{EventID: uuid.New(), Values: map[string]string{"length": "60"}, Calls: []PastCall{
			{Stage: "video_script", ModelType: usage.TypeText, Calls: 1, USD: 0.10}}},
		{EventID: uuid.New(), Values: map[string]string{"length": "60"}, Calls: []PastCall{
			{Stage: "video_script", ModelType: usage.TypeText, Calls: 1, USD: 0.20}}},
	}
	in := Inputs{Steps: steps()[:1], Book: book(), FX: 1, At: at, Values: map[string]string{"length": "120"}, Past: past}
	est := Compute(in)
	// Per second: history 0.15/60, prior 0.036/60; at 120 s: history 0.30,
	// prior 0.072, weighted 2:2 → 0.186.
	if !near(*est.Total.USD, (0.30*2+0.072*2)/4) || est.Models[0].Basis != "both" || est.PastRuns != 2 {
		t.Fatalf("blend %v basis %s", *est.Total.USD, est.Models[0].Basis)
	}
	// The range spans what the past runs cost, at this length.
	if *est.High.USD < 0.40-1e-9 || *est.Low.USD > 0.072*0.7+1e-9 {
		t.Fatalf("range %v–%v", *est.Low.USD, *est.High.USD)
	}
	// A past run with an unpriced call says nothing about cost.
	in.Past = []PastRun{{Values: map[string]string{"length": "60"}, Calls: []PastCall{
		{Stage: "video_script", ModelType: usage.TypeText, Calls: 1, Unpriced: 1, USD: 0}}}}
	if est := Compute(in); est.Models[0].Basis != "price" {
		t.Fatalf("unpriced history used: %+v", est.Models[0])
	}
}

func TestHistoryAloneWhenThereIsNoPrice(t *testing.T) {
	st := steps()[:1]
	st[0] = priced(script, "openai", "gpt-unknown")
	past := []PastRun{{Values: map[string]string{"length": "60"}, Calls: []PastCall{
		{Stage: "video_script", ModelType: usage.TypeText, Calls: 1, USD: 0.05}}}}
	est := Compute(Inputs{Steps: st, Book: book(), FX: 1, At: at, Values: map[string]string{"length": "60"}, Past: past})
	if est.Partial || est.Models[0].Basis != "history" || !near(*est.Total.USD, 0.05) {
		t.Fatalf("history only: %+v", est)
	}
}

func TestPastCallsFindTheirStep(t *testing.T) {
	all := steps()
	cases := []struct {
		call PastCall
		want string
	}{
		{PastCall{Stage: "video_script", ModelType: usage.TypeText}, "video_script"},
		{PastCall{Stage: "image_facebook", ModelType: usage.TypeImage}, "keyframes"}, // prefix stage
		{PastCall{Stage: "", ModelType: usage.TypeVideo}, "video_render"},            // only video step
		{PastCall{Stage: "", ModelType: usage.TypeText}, "video_script"},             // only text step
		{PastCall{Stage: "", ModelType: usage.TypeAudio}, ""},                        // no audio step
	}
	for _, c := range cases {
		got := ""
		for _, st := range all {
			if belongs(st, c.call, all) {
				got = st.Key
				break
			}
		}
		if got != c.want {
			t.Fatalf("%+v went to %q, want %q", c.call, got, c.want)
		}
	}
	// Two text steps and an unknown stage: the first text step takes it.
	two := []Priced{priced(script, "claude", "claude-sonnet-5-5"),
		priced(agentmodule.CostStep{Key: "review", Kind: usage.TypeText}, "claude", "claude-sonnet-5-5")}
	if !belongs(two[0], PastCall{Stage: "mystery", ModelType: usage.TypeText}, two) ||
		belongs(two[1], PastCall{Stage: "mystery", ModelType: usage.TypeText}, two) {
		t.Fatal("an unclaimed text call should go to the first text step only")
	}
}

func TestCredits(t *testing.T) {
	est := Compute(Inputs{Steps: steps()[:2], Book: book(), FX: 1, At: at, CreditGBP: 0.10,
		Values: map[string]string{"length": "60"}})
	// $0.336 at fx 1 → £0.336 → 3.4 credits (rounded up to a tenth).
	if est.Credits == nil || *est.Credits != 3.4 {
		t.Fatalf("credits %v", est.Credits)
	}
	if est := Compute(Inputs{Steps: steps()[:2], Book: book(), FX: 1, At: at}); est.Credits != nil {
		t.Fatal("no credit value, no credits")
	}
}

func TestCustomAgentStepsWellFormed(t *testing.T) {
	if len(CustomAgentSteps) != 1 || CustomAgentSteps[0].Model != agentmodule.ModelAgent || CustomAgentSteps[0].Kind != usage.TypeText {
		t.Fatalf("%+v", CustomAgentSteps)
	}
}
