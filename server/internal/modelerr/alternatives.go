package modelerr

import (
	"path"
	"sort"
	"strings"
)

// Tiers orders model families by capability, best first (MODEL_TIERS:
// "frontier=*opus*|gpt-6*;balanced=*sonnet*;fast=*haiku*|*mini*").
type Tiers []tier

type tier struct {
	name  string
	globs []string
}

// ParseTiers reads MODEL_TIERS. Malformed parts are skipped.
func ParseTiers(s string) Tiers {
	var out Tiers
	for _, part := range strings.Split(s, ";") {
		name, globs, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || strings.TrimSpace(name) == "" {
			continue
		}
		t := tier{name: strings.TrimSpace(name)}
		for _, g := range strings.Split(globs, "|") {
			if g = strings.ToLower(strings.TrimSpace(g)); g != "" {
				t.globs = append(t.globs, g)
			}
		}
		out = append(out, t)
	}
	return out
}

// Of is the tier index of a model (0 = best); len(t) when no tier names it.
func (t Tiers) Of(model string) int {
	model = strings.ToLower(strings.TrimSpace(model))
	for i, tr := range t {
		for _, g := range tr.globs {
			if ok, _ := path.Match(g, model); ok {
				return i
			}
		}
	}
	return len(t)
}

// Name is the tier name of a model, "" when none.
func (t Tiers) Name(model string) string {
	if i := t.Of(model); i < len(t) {
		return t[i].name
	}
	return ""
}

// Candidate is a model the org can use right now.
type Candidate struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Kind     string `json:"kind"`
	// KeySource is whose key it would run on: "platform" or "customer".
	KeySource string `json:"key_source"`
	Tier      string `json:"tier,omitempty"`
}

// providerWide are failures that make the provider's other models unlikely
// to work either, so those are not suggested.
var providerWide = map[string]bool{
	RateLimited: true, ProviderQuotaExceeded: true, ModelUnavailable: true,
	"OWN_KEY_INVALID": true, "OWN_KEY_MISSING": true,
}

// Rank orders usable candidates as alternatives to provider/model after a
// failure with code: never the failed model itself, not its provider when
// the failure is provider-wide, the closest tier first (a better model
// before a weaker one at the same distance), then the catalogue's order. At
// most limit are returned.
func Rank(cands []Candidate, provider, model, code string, tiers Tiers, limit int) []Candidate {
	want := tiers.Of(model)
	out := make([]Candidate, 0, len(cands))
	seen := map[string]bool{}
	for _, c := range cands {
		key := strings.ToLower(c.Provider + "/" + c.Model)
		if seen[key] || (strings.EqualFold(c.Provider, provider) && strings.EqualFold(c.Model, model)) {
			continue
		}
		if providerWide[code] && strings.EqualFold(c.Provider, provider) {
			continue
		}
		seen[key] = true
		c.Tier = tiers.Name(c.Model)
		out = append(out, c)
	}
	dist := func(c Candidate) int {
		d := tiers.Of(c.Model) - want
		if d < 0 {
			return -d * 2 // a better model is a fine substitute...
		}
		return d*2 + 1 // ...a weaker one slightly less so
	}
	sort.SliceStable(out, func(i, j int) bool {
		// Equal distance keeps the catalogue's order.
		return dist(out[i]) < dist(out[j])
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}
