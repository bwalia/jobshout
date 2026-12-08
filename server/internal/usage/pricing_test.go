package usage

import (
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
)

func ip(n int) *int { return &n }

func near(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

func TestModelCandidates(t *testing.T) {
	cases := map[string][]string{
		"eu.anthropic.claude-haiku-4-5-20251001-v1:0": {"eu.anthropic.claude-haiku-4-5-20251001-v1:0", "claude-haiku-4-5-20251001", "claude-haiku-4-5"},
		"models/gemini-3-flash-preview":               {"gemini-3-flash-preview"},
		"claude-opus-4-20250514":                      {"claude-opus-4-20250514", "claude-opus-4"},
		"llama3.1:8b":                                 {"llama3.1:8b", "llama3.1"},
	}
	for in, want := range cases {
		got := modelCandidates(in)
		if len(got) != len(want) {
			t.Fatalf("%s: %v, want %v", in, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: %v, want %v", in, got, want)
			}
		}
	}
}

func TestLookupSeedPrices(t *testing.T) {
	b := NewBook(SeedPrices())
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		provider, model string
		in, out         float64
		selfHosted      bool
	}{
		{"claude", "claude-sonnet-5-5", 2, 10, false},
		{"anthropic", "claude-opus-5-5", 4, 20, false},
		{"claude", "claude-opus-4-20250514", 15, 75, false},
		{"claude", "claude-opus-4-1-20250805", 15, 75, false},
		{"claude", "claude-opus-4-5-20251101", 5, 25, false}, // pattern claude-opus-4-*
		{"claude", "claude-sonnet-4-5-20250929", 3, 15, false},
		{"bedrock", "eu.anthropic.claude-haiku-4-5-20251001-v1:0", 1.10, 5.50, false},
		{"openai", "gpt-5.4-mini", 0.75, 4.50, false},
		{"openai", "gpt-5.4-mini-2026-03-17", 0.75, 4.50, false},
		{"gemini", "gemini-3-flash-preview", 0.50, 3.00, false},
		{"gemini", "gemini-3.8-flash-001", 0.75, 3.75, false},
		{"grok", "grok-4.7", 2, 6, false},
		{"ollama", "qwen3-coder:30b", 0, 0, true},
	}
	for _, c := range cases {
		p, ok := b.Lookup(nil, c.provider, c.model, now)
		if !ok {
			t.Fatalf("%s/%s: no price", c.provider, c.model)
		}
		if p.InputPerM != c.in || p.OutputPerM != c.out || p.SelfHosted != c.selfHosted {
			t.Fatalf("%s/%s: got %+v", c.provider, c.model, p)
		}
	}
	if _, ok := b.Lookup(nil, "midjourney", "v7", now); ok {
		t.Fatal("midjourney has no published API price and must stay unpriced")
	}
	if _, ok := b.Lookup(nil, "openai", "gpt-9", now); ok {
		t.Fatal("unknown model priced")
	}
}

func TestLookupEffectiveDates(t *testing.T) {
	b := NewBook(SeedPrices())
	dec := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	jan := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	if p, _ := b.Lookup(nil, "gemini", "gemini-3.8-flash", dec); p.InputPerM != 0.75 {
		t.Fatalf("December price %v", p.InputPerM)
	}
	if p, _ := b.Lookup(nil, "gemini", "gemini-3.8-flash", jan); p.InputPerM != 1.50 {
		t.Fatalf("January price %v", p.InputPerM)
	}
	// Before any price was in force there is none.
	if _, ok := b.Lookup(nil, "claude", "claude-sonnet-5-5", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); ok {
		t.Fatal("priced a call made before its price existed")
	}
}

func TestLookupOrgOverride(t *testing.T) {
	org := uuid.New()
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	b := NewBook([]Price{
		{Provider: "openai", Model: "gpt-5.4", InputPerM: 2.5, OutputPerM: 15, EffectiveFrom: from},
		{OrgID: &org, Provider: "openai", Model: "gpt-5.4", InputPerM: 1, OutputPerM: 2, EffectiveFrom: from},
	})
	now := time.Now()
	if p, _ := b.Lookup(&org, "openai", "gpt-5.4", now); p.InputPerM != 1 {
		t.Fatalf("org override not used: %+v", p)
	}
	other := uuid.New()
	if p, _ := b.Lookup(&other, "openai", "gpt-5.4", now); p.InputPerM != 2.5 {
		t.Fatalf("another org got the override: %+v", p)
	}
	if p, _ := b.Lookup(nil, "openai", "gpt-5.4", now); p.InputPerM != 2.5 {
		t.Fatalf("platform price: %+v", p)
	}
}

func TestCostTokens(t *testing.T) {
	p := Price{InputPerM: 2, CachedInputPerM: f(0.1), CacheWritePerM: f(2.5), OutputPerM: 10}
	// 10k prompt of which 4k cached and 1k written to cache; 2k out.
	usd, ok := Cost(p, Measure{InputTokens: ip(10_000), CachedInputTokens: ip(4_000), CacheWriteTokens: ip(1_000), OutputTokens: ip(2_000)})
	want := (5_000*2 + 4_000*0.1 + 1_000*2.5 + 2_000*10) / 1e6
	if !ok || !near(usd, want) {
		t.Fatalf("cost %v, want %v", usd, want)
	}
	// No cached rate: cached tokens bill at the input rate.
	usd, _ = Cost(Price{InputPerM: 1, OutputPerM: 1}, Measure{InputTokens: ip(1_000_000), CachedInputTokens: ip(500_000)})
	if !near(usd, 1) {
		t.Fatalf("cached without a cached rate: %v", usd)
	}
	// Cached count larger than the prompt (a provider quirk) never goes negative.
	usd, _ = Cost(Price{InputPerM: 1, CachedInputPerM: f(0.5)}, Measure{InputTokens: ip(10), CachedInputTokens: ip(20)})
	if usd < 0 {
		t.Fatalf("negative cost %v", usd)
	}
}

func TestCostUnits(t *testing.T) {
	img := Price{Provider: "flux", Model: "flux-2-pro", UnitPrice: 0.03, UnitType: "image"}
	if usd, ok := Cost(img, Measure{Units: 4, UnitType: "image"}); !ok || !near(usd, 0.12) {
		t.Fatalf("4 images: %v %v", usd, ok)
	}
	if _, ok := Cost(img, Measure{Units: 30, UnitType: "second"}); ok {
		t.Fatal("per-image price applied to seconds")
	}
	// A token-billed image model with a per-image fallback prefers tokens.
	gpt := Price{InputPerM: 5, OutputPerM: 30, UnitPrice: 0.053, UnitType: "image"}
	if usd, _ := Cost(gpt, Measure{InputTokens: ip(100), OutputTokens: ip(1_000), Units: 1, UnitType: "image"}); !near(usd, (100*5+1000*30)/1e6) {
		t.Fatalf("token-priced image: %v", usd)
	}
	if usd, _ := Cost(gpt, Measure{Units: 1, UnitType: "image"}); !near(usd, 0.053) {
		t.Fatalf("image without usage: %v", usd)
	}
}

func TestQuote(t *testing.T) {
	b := NewBook(SeedPrices())
	now := time.Now()
	q := b.Quote(nil, "ollama", "llama3.1:8b", now, Measure{InputTokens: ip(5000)})
	if !q.Known || q.Source != CostSelfHosted || q.USD != 0 || q.PriceID != nil {
		t.Fatalf("self-hosted: %+v", q)
	}
	q = b.Quote(nil, "midjourney", "v7", now, Measure{Units: 1, UnitType: "image"})
	if q.Known || q.Source != CostMissing {
		t.Fatalf("missing: %+v", q)
	}
	stated := 0.0123
	q = b.Quote(nil, "midjourney", "v7", now, Measure{ProviderCostUSD: &stated})
	if !q.Known || q.Source != CostProvider || q.USD != stated {
		t.Fatalf("provider-stated cost must win: %+v", q)
	}
	q = b.Quote(nil, "openai", "gpt-5.4-nano", now, Measure{InputTokens: ip(1_000_000), OutputTokens: ip(1_000_000)})
	if !q.Known || q.Source != CostCalculated || !near(q.USD, 0.20+1.25) {
		t.Fatalf("calculated: %+v", q)
	}
	// A price with no rate for what was measured is missing, not free.
	q = b.Quote(nil, "flux", "flux-2-pro", now, Measure{})
	if q.Known {
		t.Fatalf("unmeasured call priced: %+v", q)
	}
}

func TestSeedPricesWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range SeedPrices() {
		key := p.Provider + ":" + p.Model + ":" + p.EffectiveFrom.String()
		if seen[key] {
			t.Fatalf("duplicate seed price %s", key)
		}
		seen[key] = true
		if p.EffectiveFrom.IsZero() || p.ModelType == "" {
			t.Fatalf("incomplete seed price %+v", p)
		}
		if !p.SelfHosted && p.SourceURL == "" {
			t.Fatalf("%s/%s has no source", p.Provider, p.Model)
		}
		if !p.SelfHosted && p.InputPerM == 0 && p.OutputPerM == 0 && p.UnitPrice == 0 {
			t.Fatalf("%s/%s has no price", p.Provider, p.Model)
		}
		if len(p.Model) > 100 {
			t.Fatalf("%s is longer than pricing_configs.model", p.Model)
		}
	}
}
