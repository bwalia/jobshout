package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/entitlement"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/modelerr"
)

type altStore struct{ st entitlement.OrgState }

func (s altStore) Rules(context.Context) ([]entitlement.Rule, error) {
	return []entitlement.Rule{
		{Kind: entitlement.KindText, Provider: "claude", Model: "*", AccessType: entitlement.AccessSubscription, RequiredPlan: "pro"},
		{Kind: entitlement.KindText, Provider: "claude", Model: "*opus*", AccessType: entitlement.AccessSubscription, RequiredPlan: "pro_plus"},
		{Kind: entitlement.KindText, Provider: "openai", Model: "*", AccessType: entitlement.AccessSubscription, RequiredPlan: "pro"},
		{Kind: entitlement.KindText, Provider: "grok", Model: "*", AccessType: entitlement.AccessSubscription, RequiredPlan: "pro"},
		{Kind: entitlement.KindText, Provider: "gemini", Model: "*", AccessType: entitlement.AccessSubscription, RequiredPlan: "pro"},
		{Kind: entitlement.KindImage, Provider: "gemini", Model: "*", AccessType: entitlement.AccessSubscription, RequiredPlan: "pro"},
	}, nil
}
func (s altStore) Plans(context.Context) ([]entitlement.Plan, error) {
	return []entitlement.Plan{{Code: "pro", Rank: 10}, {Code: "pro_plus", Rank: 20}}, nil
}
func (s altStore) OrgState(context.Context, uuid.UUID, []string) (entitlement.OrgState, error) {
	return s.st, nil
}
func (s altStore) MarkKeyInvalid(context.Context, uuid.UUID, string, string) error { return nil }

func alternativesFor(t *testing.T, st entitlement.OrgState, mode entitlement.Mode, query string) []modelerr.Candidate {
	t.Helper()
	svc := entitlement.NewService(altStore{st: st}, mode, nil, nil)
	catalog := func(_ context.Context, kind entitlement.Kind) []CatalogModel {
		if kind == entitlement.KindImage {
			return []CatalogModel{{Provider: "gemini", Model: "imagen", PlatformKey: true}}
		}
		return []CatalogModel{
			{Provider: "claude", Model: "claude-opus-5-5", PlatformKey: true},
			{Provider: "claude", Model: "claude-sonnet-5-5", PlatformKey: true},
			{Provider: "gemini", Model: "gemini-flash-latest", PlatformKey: true},
			{Provider: "grok", Model: "grok-4", PlatformKey: false},
			{Provider: "ollama", Model: "qwen3-coder:30b", PlatformKey: true},
			{Provider: "openai", Model: "gpt-5.5", PlatformKey: true},
		}
	}
	h := NewModelAccessHandler(svc, nil, nil, nil, "", nil).
		WithAlternatives(catalog, modelerr.ParseTiers("frontier=*opus*|grok-4*;balanced=*sonnet*|gpt-5.5;fast=*flash*"))
	req := httptest.NewRequest("GET", "/models/available-alternatives?"+query, nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.ContextKeyOrgID, uuid.NewString()))
	w := httptest.NewRecorder()
	h.Alternatives(w, req)
	var body struct {
		Alternatives []modelerr.Candidate `json:"alternatives"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return body.Alternatives
}

func TestAlternatives_RespectAccessAndKind(t *testing.T) {
	later := time.Now().Add(720 * time.Hour)
	pro := &entitlement.Subscription{PlanCode: "pro", Status: entitlement.SubActive, CurrentPeriodEnd: &later}
	key := entitlement.ProviderKey{APIKey: fixtureKey, Status: entitlement.KeyValid}

	// Pro plan, OpenAI on the org's own key with no key saved, Grok on a
	// valid own key: Opus needs Pro Plus, OpenAI has no key, Grok runs on
	// theirs though JobShout has no Grok key.
	st := entitlement.OrgState{Sub: pro,
		Modes: map[string]string{"openai": entitlement.ModeOwnKey, "grok": entitlement.ModeOwnKey},
		Keys:  map[string]entitlement.ProviderKey{"grok": key}}
	got := alternativesFor(t, st, entitlement.ModeOn, "kind=text&provider=claude&model=claude-opus-5-5&code=PLAN_UPGRADE_REQUIRED&limit=10")
	seen := map[string]modelerr.Candidate{}
	for _, c := range got {
		seen[c.Provider+"/"+c.Model] = c
		if c.Kind != "text" {
			t.Fatalf("wrong kind: %+v", c)
		}
	}
	for _, banned := range []string{"claude/claude-opus-5-5", "openai/gpt-5.5"} {
		if _, ok := seen[banned]; ok {
			t.Fatalf("suggested %s: %+v", banned, got)
		}
	}
	if c, ok := seen["grok/grok-4"]; !ok || c.KeySource != "customer" {
		t.Fatalf("grok on the org's key missing: %+v", got)
	}
	if _, ok := seen["claude/claude-sonnet-5-5"]; !ok {
		t.Fatalf("sonnet missing: %+v", got)
	}
	if got[0].Provider+"/"+got[0].Model != "grok/grok-4" {
		t.Fatalf("same-tier model should come first: %+v", got)
	}

	// Grok in subscription mode: JobShout has no Grok key, so never offered.
	st.Modes = map[string]string{}
	for _, c := range alternativesFor(t, st, entitlement.ModeOn, "kind=text&provider=claude&model=claude-opus-5-5&limit=10") {
		if c.Provider == "grok" {
			t.Fatalf("offered grok on a platform key that does not exist: %+v", c)
		}
	}

	// No subscription, enforcement on: only free models.
	for _, c := range alternativesFor(t, entitlement.OrgState{}, entitlement.ModeOn, "kind=text&provider=claude&model=claude-opus-5-5&limit=10") {
		if c.Provider != "ollama" {
			t.Fatalf("offered a model without access: %+v", c)
		}
	}

	// Image kind: image models only. Default limit is 3.
	img := alternativesFor(t, entitlement.OrgState{Sub: pro}, entitlement.ModeOn, "kind=image&provider=openai&model=gpt-image")
	if len(img) != 1 || img[0].Kind != "image" || img[0].Provider != "gemini" {
		t.Fatalf("image alternatives: %+v", img)
	}
	if n := len(alternativesFor(t, entitlement.OrgState{Sub: pro}, entitlement.ModeOn, "kind=text&provider=claude&model=claude-opus-5-5")); n > 3 {
		t.Fatalf("default limit exceeded: %d", n)
	}
}
