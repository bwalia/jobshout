package usage

import (
	"testing"
	"time"
)

func TestGeminiOmniVideoIsPricedPerSecond(t *testing.T) {
	b := NewBook(SeedPrices())
	at := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	q := b.Quote(nil, "gemini", "gemini-omni-1.2-flash", at, Measure{Units: 66, UnitType: "second"})
	if !q.Known || q.Source != CostCalculated || !near(q.USD, 66*0.07) {
		t.Fatalf("66 s of Omni: %+v", q)
	}
	// The workstation's own renders stay free.
	if q := b.Quote(nil, "workstation", "dgrauet/ltx-2.3-mlx-q8", at, Measure{Units: 66, UnitType: "second"}); q.USD != 0 || q.Source != CostSelfHosted {
		t.Fatalf("LTX: %+v", q)
	}
}
