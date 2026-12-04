package modelerr

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jobshout/server/internal/entitlement"
	"github.com/jobshout/server/internal/imagegen"
	"github.com/jobshout/server/internal/llm"
)

// rawMarker is provider text that must never reach a customer.
const rawMarker = "req_01RAWPROVIDERTEXT"

func TestNormalize_EachCase(t *testing.T) {
	reset := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		err    error
		code   string
		ownKey bool
		retry  int
	}{
		{"plan limit", &entitlement.DeniedError{Provider: "claude", Model: "claude-opus-5-5",
			Decision: entitlement.Decision{Reason: entitlement.ReasonPlanLimitReached, Message: "This month's use is used up.",
				Limit: 300, Used: 300, ResetAt: &reset}}, PlanLimitReached, false, 0},
		{"no subscription", &entitlement.DeniedError{Decision: entitlement.Decision{Reason: entitlement.ReasonSubscriptionRequired,
			Message: "Needs a subscription."}}, entitlement.ReasonSubscriptionRequired, false, 0},
		{"anthropic rate limit", &llm.ProviderError{Provider: "claude", Kind: llm.ErrProviderRateLimited, Status: 429,
			Message: `{"type":"rate_limit_error","request_id":"` + rawMarker + `"}`, RetryAfter: 7 * time.Second}, RateLimited, false, 7},
		{"anthropic credit on own key", llm.OnCustomerKey(&llm.ProviderError{Provider: "claude", Kind: llm.ErrProviderBadRequest, Status: 400,
			Message: "Your credit balance is too low to access the Anthropic API. " + rawMarker}), ProviderQuotaExceeded, true, 0},
		{"openai insufficient_quota on own key", llm.NoFallback(llm.OnCustomerKey(&llm.ProviderError{Provider: "openai",
			Kind: llm.ErrProviderRateLimited, Status: 429, Message: `{"error":{"code":"insufficient_quota","id":"` + rawMarker + `"}}`})),
			ProviderQuotaExceeded, true, 0},
		{"openai quota on platform key", &llm.ProviderError{Provider: "openai", Kind: llm.ErrProviderRateLimited, Status: 429,
			Message: "You exceeded your current quota " + rawMarker}, ProviderQuotaExceeded, false, 0},
		{"gemini overloaded", &llm.ProviderError{Provider: "gemini", Kind: llm.ErrProviderUnavailable, Status: 503,
			Message: "UNAVAILABLE " + rawMarker}, ModelUnavailable, false, 0},
		{"xai rejected own key", llm.OnCustomerKey(&llm.ProviderError{Provider: "grok", Kind: llm.ErrProviderAuth, Status: 401,
			Message: "Incorrect API key " + rawMarker}), entitlement.ReasonOwnKeyInvalid, true, 0},
		{"image rate limit", &imagegen.ProviderError{Provider: "bfl", Kind: imagegen.FailureRateLimited, Msg: "rate limited " + rawMarker},
			RateLimited, false, 0},
		{"image moderated", &imagegen.ProviderError{Provider: "openai", Kind: imagegen.FailureModerated, Msg: rawMarker},
			ContentBlocked, false, 0},
		{"image 402 as text", fmt.Errorf("imagegen: bfl returned 402: %s", rawMarker), ProviderQuotaExceeded, false, 0},
		{"plain 429 text", errors.New("openai: unexpected status 429: " + rawMarker), RateLimited, false, 0},
		{"anything else", errors.New("pq: relation does not exist " + rawMarker), ModelError, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := Normalize(fmt.Errorf("wrapped: %w", tc.err), "", "")
			if n.Code != tc.code || n.OwnKey != tc.ownKey || n.RetryAfterSeconds != tc.retry {
				t.Fatalf("got %+v, want code %s own_key %v retry %d", n, tc.code, tc.ownKey, tc.retry)
			}
			if n.Message == "" || strings.Contains(n.Message, rawMarker) || strings.Contains(strings.ToLower(n.Message), "http") {
				t.Fatalf("message is empty or raw: %q", n.Message)
			}
			if tc.code == PlanLimitReached && (n.ResetAt == nil || n.Limit != 300) {
				t.Fatalf("plan limit lost its reset/limit: %+v", n)
			}
		})
	}
}

func TestNormalize_OwnKeyQuotaSpeaksOfTheirAccount(t *testing.T) {
	q := &llm.ProviderError{Provider: "openai", Kind: llm.ErrProviderRateLimited, Status: 429, Message: "insufficient_quota"}
	own, platform := Normalize(llm.OnCustomerKey(q), "openai", "gpt-5.5"), Normalize(q, "openai", "gpt-5.5")
	if own.Message == platform.Message || !strings.Contains(own.Message, "Your account") {
		t.Fatalf("own-key quota should name their account: %q vs %q", own.Message, platform.Message)
	}
}

func TestRank(t *testing.T) {
	tiers := ParseTiers("frontier=*opus*|grok-4*;balanced=*sonnet*|gpt-5.5|gemini-*pro*;fast=*haiku*|*flash*")
	cands := []Candidate{
		{Provider: "claude", Model: "claude-opus-5-5"},
		{Provider: "claude", Model: "claude-sonnet-5-5"},
		{Provider: "claude", Model: "claude-haiku-5-5"},
		{Provider: "gemini", Model: "gemini-flash-latest"},
		{Provider: "openai", Model: "gpt-5.5"},
		{Provider: "ollama", Model: "qwen3-coder:30b"},
		{Provider: "openai", Model: "gpt-5.5"}, // duplicate
	}
	got := Rank(cands, "claude", "claude-opus-5-5", PlanLimitReached, tiers, 3)
	want := []string{"claude/claude-sonnet-5-5", "openai/gpt-5.5", "claude/claude-haiku-5-5"}
	if names(got) != strings.Join(want, ",") {
		t.Fatalf("plan limit: %s, want %v", names(got), want)
	}
	// A provider-wide failure: none of that provider's models.
	got = Rank(cands, "claude", "claude-opus-5-5", RateLimited, tiers, 3)
	for _, c := range got {
		if c.Provider == "claude" {
			t.Fatalf("suggested the rate-limited provider: %s", names(got))
		}
	}
	if len(got) != 3 || got[0].Model != "gpt-5.5" || got[0].Tier != "balanced" {
		t.Fatalf("rate limited: %s", names(got))
	}
}

func names(cs []Candidate) string {
	var s []string
	for _, c := range cs {
		s = append(s, c.Provider+"/"+c.Model)
	}
	return strings.Join(s, ",")
}
