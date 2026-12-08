package llmbench

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/usage"
)

func ip(n int) *int { return &n }

// priced runs calls through a Recorder that prices with the shipped list at
// a fixed USD→GBP rate.
func priced(t *testing.T, calls func(r *Recorder)) []Record {
	t.Helper()
	sink := &memSink{}
	r := New(sink, nil, Options{FlushInterval: time.Hour, Prices: usage.NewBook(usage.SeedPrices()), FX: usage.NewFX(0.8)})
	calls(r)
	if err := r.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	return sink.all()
}

func TestCostIsPricedAndFrozenOnTheRecord(t *testing.T) {
	c := &fakeClient{provider: "claude", resp: &llm.GenerateResponse{
		Model: "claude-sonnet-5-5", ProviderModel: "claude-sonnet-5-5",
		Usage: llm.Usage{InputTokens: ip(1_000_000), OutputTokens: ip(100_000), CachedInputTokens: ip(400_000)},
	}}
	recs := priced(t, func(r *Recorder) {
		_, _ = r.Wrap(c).Generate(context.Background(), llm.GenerateRequest{})
	})
	if len(recs) != 1 {
		t.Fatalf("%d records", len(recs))
	}
	rec := recs[0]
	// 600k plain × $2 + 400k cached × $0.10 + 100k out × $10, per 1M.
	want := (600_000*2.0 + 400_000*0.10 + 100_000*10.0) / 1e6
	if rec.CostUSD == nil || math.Abs(*rec.CostUSD-want) > 1e-12 {
		t.Fatalf("cost %v, want %v", rec.CostUSD, want)
	}
	if rec.CostGBP == nil || math.Abs(*rec.CostGBP-want*0.8) > 1e-12 || *rec.FXUSDGBP != 0.8 {
		t.Fatalf("gbp %v at %v", rec.CostGBP, rec.FXUSDGBP)
	}
	if rec.CostSource != usage.CostCalculated || rec.TokensCached == nil || *rec.TokensCached != 400_000 || rec.ModelType != usage.TypeText {
		t.Fatalf("record %+v", rec)
	}
}

func TestUnpricedModelIsStillRecorded(t *testing.T) {
	c := &fakeClient{provider: "openai", resp: &llm.GenerateResponse{Model: "gpt-unknown", Usage: llm.Usage{InputTokens: ip(10)}}}
	recs := priced(t, func(r *Recorder) {
		w := r.Wrap(c)
		_, _ = w.Generate(context.Background(), llm.GenerateRequest{})
		_, _ = w.Generate(context.Background(), llm.GenerateRequest{})
	})
	if len(recs) != 2 {
		t.Fatalf("%d records", len(recs))
	}
	for _, rec := range recs {
		if rec.CostSource != usage.CostMissing || rec.CostUSD != nil || rec.CostGBP != nil {
			t.Fatalf("unpriced call: %+v", rec)
		}
	}
}

func TestAliasPricedUnderRequestedName(t *testing.T) {
	// Gemini reports the version an alias resolved to; if only the alias is
	// priced, the alias's price applies.
	c := &fakeClient{provider: "gemini", resp: &llm.GenerateResponse{
		Model: "gemini-flash-latest", ProviderModel: "gemini-9-flash-exp",
		Usage: llm.Usage{InputTokens: ip(1_000_000), OutputTokens: ip(0)},
	}}
	recs := priced(t, func(r *Recorder) { _, _ = r.Wrap(c).Generate(context.Background(), llm.GenerateRequest{}) })
	if recs[0].CostUSD == nil || math.Abs(*recs[0].CostUSD-0.50) > 1e-12 || recs[0].Model != "gemini-9-flash-exp" {
		t.Fatalf("alias: %+v", recs[0])
	}
}

func TestSelfHostedCostsNothing(t *testing.T) {
	c := &fakeClient{provider: "ollama", resp: &llm.GenerateResponse{Model: "qwen3-coder:30b", Usage: llm.Usage{InputTokens: ip(5000)}}}
	recs := priced(t, func(r *Recorder) { _, _ = r.Wrap(c).Generate(context.Background(), llm.GenerateRequest{}) })
	if recs[0].CostSource != usage.CostSelfHosted || recs[0].CostUSD == nil || *recs[0].CostUSD != 0 {
		t.Fatalf("self-hosted: %+v", recs[0])
	}
}

func TestAttributionFromUsageContext(t *testing.T) {
	org, user := uuid.New(), uuid.New()
	ctx := usage.WithActor(context.Background(), org.String(), user.String(), usage.SourceWeb)
	ctx, ev := usage.Begin(ctx, usage.Event{Action: "agent_run"}) // no tracker: still tags ctx
	c := &fakeClient{provider: "openai", resp: &llm.GenerateResponse{Model: "gpt-5.4-mini"}}
	recs := priced(t, func(r *Recorder) { _, _ = r.Wrap(c).Generate(ctx, llm.GenerateRequest{}) })
	rec := recs[0]
	if rec.OrgID == nil || *rec.OrgID != org || rec.UserID == nil || *rec.UserID != user || rec.UsageEventID == nil || *rec.UsageEventID != ev {
		t.Fatalf("attribution: org=%v user=%v event=%v", rec.OrgID, rec.UserID, rec.UsageEventID)
	}
}

func TestRecordCallNonText(t *testing.T) {
	recs := priced(t, func(r *Recorder) {
		r.RecordCall(context.Background(), Call{Provider: "flux", Model: "flux-2-pro", ModelType: usage.TypeImage, Units: 2, UnitType: "image"})
		r.RecordCall(context.Background(), Call{Provider: "workstation", Model: "ltx-2", ModelType: usage.TypeVideo, Units: 30, UnitType: "second"})
		r.RecordCall(context.Background(), Call{Provider: "openai", Model: "gpt-image-2", ModelType: usage.TypeImage, Units: 1, UnitType: "image",
			Err: errors.New("moderated")})
	})
	if len(recs) != 3 {
		t.Fatalf("%d records", len(recs))
	}
	if recs[0].ModelType != usage.TypeImage || *recs[0].Units != 2 || math.Abs(*recs[0].CostUSD-0.06) > 1e-12 {
		t.Fatalf("flux: %+v", recs[0])
	}
	if recs[1].CostSource != usage.CostSelfHosted || recs[1].UnitType != "second" {
		t.Fatalf("video: %+v", recs[1])
	}
	if recs[2].Status != StatusFailed || recs[2].Error == "" {
		t.Fatalf("failed image: %+v", recs[2])
	}
}

func TestLazyUsesDefaultRecorderAtCallTime(t *testing.T) {
	c := Lazy(&fakeClient{provider: "claude", resp: &llm.GenerateResponse{Model: "claude-haiku-5-5"}})
	// No default yet: the call still works, unrecorded.
	if _, err := c.Generate(context.Background(), llm.GenerateRequest{}); err != nil {
		t.Fatal(err)
	}
	sink := &memSink{}
	r := New(sink, nil, Options{FlushInterval: time.Hour})
	SetDefault(r)
	defer SetDefault(nil)
	_, _ = c.Generate(context.Background(), llm.GenerateRequest{})
	_ = r.Close(context.Background())
	if got := sink.all(); len(got) != 1 || got[0].Provider != "claude" {
		t.Fatalf("lazy: %+v", got)
	}
}

type fakeEmbedder struct{ tokens int }

func (e *fakeEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return make([][]float32, len(texts)), nil
}
func (e *fakeEmbedder) Dimensions() int      { return 3 }
func (e *fakeEmbedder) EmbedderName() string { return "openai" }

func TestWrapEmbedder(t *testing.T) {
	sink := &memSink{}
	r := New(sink, nil, Options{FlushInterval: time.Hour, Prices: usage.NewBook(usage.SeedPrices()), FX: usage.NewFX(0.8)})
	SetDefault(r)
	defer SetDefault(nil)
	e := WrapEmbedder(&fakeEmbedder{}, "text-embedding-3-small")
	if _, err := e.Embed(context.Background(), []string{"a", "b", "c"}); err != nil {
		t.Fatal(err)
	}
	_, _ = e.Embed(context.Background(), nil) // nothing embedded, nothing recorded
	_ = r.Close(context.Background())
	got := sink.all()
	if len(got) != 1 || got[0].ModelType != usage.TypeEmbedding || *got[0].Units != 3 || got[0].Model != "text-embedding-3-small" {
		t.Fatalf("embedding: %+v", got)
	}
	// No token count reported: an embedding price is per token, so unknown.
	if got[0].CostSource != usage.CostMissing {
		t.Fatalf("embedding without usage priced: %+v", got[0])
	}
}
