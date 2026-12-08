package usage

import (
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Model types.
const (
	TypeText      = "text"
	TypeImage     = "image"
	TypeVideo     = "video"
	TypeAudio     = "audio"
	TypeSTT       = "speech-to-text"
	TypeEmbedding = "embedding"
)

// Cost sources: how a call's cost was arrived at.
const (
	CostCalculated = "calculated"  // tokens/units × the price in force at the time
	CostProvider   = "provider"    // the provider's reply stated the cost
	CostSelfHosted = "self_hosted" // ran on our own hardware: no provider bill
	CostMissing    = "missing"     // no price for this model: logged, cost unknown
	CostEstimated  = "estimated"   // older call priced later at the then-current price
)

// Price is one model's price from EffectiveFrom on. Token prices are USD per
// 1M tokens; UnitPrice is USD per UnitType (image, second, character, ...).
type Price struct {
	ID       uuid.UUID
	OrgID    *uuid.UUID // nil: the platform price; set: that org's override
	Provider string
	// Model is an exact model id, or a pattern ending in "*" (a prefix) or "*"
	// alone (every model of the provider).
	Model           string
	ModelType       string
	InputPerM       float64
	CachedInputPerM *float64 // nil: cached input is billed at InputPerM
	CacheWritePerM  *float64 // nil: cache writes are billed at InputPerM
	OutputPerM      float64
	UnitPrice       float64
	UnitType        string
	SelfHosted      bool
	EffectiveFrom   time.Time
	SourceURL       string
}

// Measure is what a call used, as the provider reported it. Token counts are
// nil when not reported.
type Measure struct {
	InputTokens       *int // the whole prompt, cached tokens included
	OutputTokens      *int
	CachedInputTokens *int
	CacheWriteTokens  *int
	Units             float64
	UnitType          string
	// ProviderCostUSD is the cost the provider's reply stated, when it did.
	ProviderCostUSD *float64
}

// Quote is a call's cost.
type Quote struct {
	USD     float64
	Known   bool
	Source  string
	PriceID *uuid.UUID
}

// Book is the price list in memory. It is safe for concurrent use.
type Book struct {
	mu     sync.RWMutex
	prices map[string][]Price // provider → prices, newest EffectiveFrom first
}

// NewBook returns a Book holding prices.
func NewBook(prices []Price) *Book {
	b := &Book{}
	b.Replace(prices)
	return b
}

// Replace swaps the whole price list.
func (b *Book) Replace(prices []Price) {
	m := make(map[string][]Price)
	for _, p := range prices {
		p.Provider = normProvider(p.Provider)
		p.Model = strings.ToLower(strings.TrimSpace(p.Model))
		m[p.Provider] = append(m[p.Provider], p)
	}
	for k := range m {
		sort.SliceStable(m[k], func(i, j int) bool { return m[k][i].EffectiveFrom.After(m[k][j].EffectiveFrom) })
	}
	b.mu.Lock()
	b.prices = m
	b.mu.Unlock()
}

// All returns every price, for listing.
func (b *Book) All() []Price {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var out []Price
	for _, ps := range b.prices {
		out = append(out, ps...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		return out[i].Model < out[j].Model
	})
	return out
}

// Lookup finds the price in force at `at` for provider/model: the org's
// override before the platform price, an exact model before a pattern, the
// longest pattern first.
func (b *Book) Lookup(orgID *uuid.UUID, provider, model string, at time.Time) (Price, bool) {
	if b == nil {
		return Price{}, false
	}
	provider = normProvider(provider)
	b.mu.RLock()
	list := b.prices[provider]
	b.mu.RUnlock()
	if len(list) == 0 {
		return Price{}, false
	}
	candidates := modelCandidates(model)
	owners := []*uuid.UUID{nil}
	if orgID != nil {
		owners = []*uuid.UUID{orgID, nil}
	}
	for _, org := range owners {
		for _, cand := range candidates {
			if p, ok := pick(list, org, at, func(pm string) bool { return pm == cand }); ok {
				return p, true
			}
		}
		// Patterns: the longest prefix that matches wins.
		best, found := Price{}, false
		for _, p := range list {
			if !sameOrg(p.OrgID, org) || p.EffectiveFrom.After(at) || !strings.HasSuffix(p.Model, "*") {
				continue
			}
			prefix := strings.TrimSuffix(p.Model, "*")
			for _, cand := range candidates {
				if strings.HasPrefix(cand, prefix) && (!found || len(prefix) > len(strings.TrimSuffix(best.Model, "*"))) {
					best, found = p, true
				}
			}
		}
		if found {
			return best, true
		}
	}
	return Price{}, false
}

// pick returns the newest price in force at `at` that belongs to org and
// whose model satisfies match. list is newest first.
func pick(list []Price, org *uuid.UUID, at time.Time, match func(string) bool) (Price, bool) {
	for _, p := range list {
		if sameOrg(p.OrgID, org) && !p.EffectiveFrom.After(at) && match(p.Model) {
			return p, true
		}
	}
	return Price{}, false
}

func sameOrg(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// Quote prices one call made at `at`.
func (b *Book) Quote(orgID *uuid.UUID, provider, model string, at time.Time, m Measure) Quote {
	if m.ProviderCostUSD != nil {
		return Quote{USD: *m.ProviderCostUSD, Known: true, Source: CostProvider}
	}
	p, ok := b.Lookup(orgID, provider, model, at)
	if !ok {
		return Quote{Source: CostMissing}
	}
	id := p.ID
	q := Quote{Known: true, Source: CostCalculated}
	if id != uuid.Nil {
		q.PriceID = &id
	}
	if p.SelfHosted {
		q.Source = CostSelfHosted
		return q
	}
	usd, ok := Cost(p, m)
	if !ok {
		return Quote{Source: CostMissing, PriceID: q.PriceID}
	}
	q.USD = usd
	return q
}

// Cost applies a price to a measure. ok is false when the price has no rate
// for what the call measured (e.g. a per-image price and a call with no
// image count).
func Cost(p Price, m Measure) (float64, bool) {
	hasTokenRate := p.InputPerM > 0 || p.OutputPerM > 0
	hasTokens := m.InputTokens != nil || m.OutputTokens != nil
	if hasTokenRate && hasTokens {
		in := deref(m.InputTokens)
		cached := deref(m.CachedInputTokens)
		write := deref(m.CacheWriteTokens)
		plain := in - cached - write
		if plain < 0 {
			plain = 0
		}
		cachedRate, writeRate := p.InputPerM, p.InputPerM
		if p.CachedInputPerM != nil {
			cachedRate = *p.CachedInputPerM
		}
		if p.CacheWritePerM != nil {
			writeRate = *p.CacheWritePerM
		}
		usd := (float64(plain)*p.InputPerM +
			float64(cached)*cachedRate +
			float64(write)*writeRate +
			float64(deref(m.OutputTokens))*p.OutputPerM) / 1_000_000
		return usd, true
	}
	if p.UnitPrice > 0 && m.Units > 0 && (p.UnitType == "" || m.UnitType == "" || p.UnitType == m.UnitType) {
		return p.UnitPrice * m.Units, true
	}
	return 0, false
}

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// normProvider maps the names clients report to the names prices are kept
// under.
func normProvider(p string) string {
	p = strings.ToLower(strings.TrimSpace(p))
	switch p {
	case "anthropic":
		return "claude"
	case "google":
		return "gemini"
	case "xai", "x.ai":
		return "grok"
	}
	return p
}

var (
	dateSuffix   = regexp.MustCompile(`-(\d{8}|\d{4}-\d{2}-\d{2})$`)
	bedrockVer   = regexp.MustCompile(`-v\d+(:\d+)?$`)
	regionPrefix = regexp.MustCompile(`^(eu|us|apac|global|us-gov|jp|au|ca)\.`)
)

// modelCandidates lists the names a reported model id may be priced under,
// most specific first: "eu.anthropic.claude-haiku-4-5-20251001-v1:0" →
// itself, "claude-haiku-4-5-20251001", "claude-haiku-4-5".
func modelCandidates(model string) []string {
	m := strings.ToLower(strings.TrimSpace(model))
	m = strings.TrimPrefix(m, "models/")
	out := []string{m}
	add := func(s string) {
		for _, o := range out {
			if o == s {
				return
			}
		}
		if s != "" {
			out = append(out, s)
		}
	}
	base := regionPrefix.ReplaceAllString(m, "")
	base = strings.TrimPrefix(base, "anthropic.")
	base = bedrockVer.ReplaceAllString(base, "")
	add(base)
	add(dateSuffix.ReplaceAllString(base, ""))
	// Ollama tags: "llama3.1:8b" is priced as "llama3.1".
	if i := strings.Index(base, ":"); i > 0 {
		add(base[:i])
	}
	return out
}
