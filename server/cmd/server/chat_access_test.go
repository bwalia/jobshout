package main

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/config"
	"github.com/jobshout/server/internal/entitlement"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/orgroute"
)

// chatOnChosenModel builds the chat client as main.go does (router clients
// wrapped by the org resolver with the access check) and returns the client a
// turn on provider/model runs on, plus the platform client that would answer.
func chatOnChosenModel(t *testing.T, st entitlement.OrgState, mode entitlement.Mode) (llm.Client, context.Context, *countingClient, *countingClient) {
	t.Helper()
	svc := entitlement.NewService(fakeAccessStore{st}, mode, nil, nil)
	res := orgroute.NewResolver(noChain{}, orgroute.Options{Access: textAccess(svc, func(c llm.Client) llm.Client { return c })})
	platform := &countingClient{name: "claude"}
	own := &countingClient{name: "ollama"}
	router := llm.NewRouter(&config.Config{ClaudeAPIKey: strings.Join([]string{"platform", "fixture"}, "-")})
	router.WrapClients(func(c llm.Client) llm.Client {
		if c.ProviderName() == "claude" {
			return res.Wrap(platform)
		}
		return c
	})
	chat := llm.NewChatClient(own, "qwen3-coder:30b", "", nil).WithRouter(router)
	ctx := llm.WithChatModel(orgroute.WithOrg(context.Background(), uuid.New()), "claude", "claude-sonnet-5-5")
	return chat.ForTurn(ctx), ctx, platform, own
}

// The chat page blocks sending without access, but the server must refuse on
// its own: a request that bypasses the UI never reaches the model.
func TestChatOnChosenModel_RefusedWithoutAccess(t *testing.T) {
	ownKeyNoKey := entitlement.OrgState{Internal: true, Modes: map[string]string{"claude": entitlement.ModeOwnKey},
		Sub: &entitlement.Subscription{PlanCode: "pro", Status: entitlement.SubActive}}
	cases := []struct {
		name   string
		st     entitlement.OrgState
		mode   entitlement.Mode
		reason string
	}{
		// Own-key mode with no key: refused in every mode, for internal orgs too.
		{"own key, no key, off", ownKeyNoKey, entitlement.ModeOff, entitlement.ReasonOwnKeyMissing},
		{"own key, no key, log", ownKeyNoKey, entitlement.ModeLog, entitlement.ReasonOwnKeyMissing},
		{"own key, no key, on", ownKeyNoKey, entitlement.ModeOn, entitlement.ReasonOwnKeyMissing},
		// Subscription mode without a subscription: refused once enforcement is on.
		{"no subscription, on", entitlement.OrgState{}, entitlement.ModeOn, entitlement.ReasonSubscriptionRequired},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, ctx, platform, own := chatOnChosenModel(t, tc.st, tc.mode)
			_, err := client.Generate(ctx, llm.GenerateRequest{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}})
			de, ok := entitlement.AsDenied(err)
			if !ok || de.Decision.Reason != tc.reason {
				t.Fatalf("want %s, got %v", tc.reason, err)
			}
			if platform.calls != 0 || own.calls != 0 {
				t.Fatalf("a refused turn reached a model: platform=%d chat=%d", platform.calls, own.calls)
			}
			if !llm.IsNoFallback(err) {
				t.Fatalf("a refused turn may fall back: %v", err)
			}
		})
	}
}

// With access the same path answers on the chosen model.
func TestChatOnChosenModel_AllowedWithSubscription(t *testing.T) {
	st := entitlement.OrgState{Sub: &entitlement.Subscription{PlanCode: "pro", Status: entitlement.SubActive}}
	client, ctx, platform, own := chatOnChosenModel(t, st, entitlement.ModeOn)
	if _, err := client.Generate(ctx, llm.GenerateRequest{}); err != nil || platform.calls != 1 || own.calls != 0 {
		t.Fatalf("err=%v platform=%d chat=%d", err, platform.calls, own.calls)
	}
}

// selfHostedStore: the chat's own (self-hosted) model needs Basic.
type selfHostedStore struct{ fakeAccessStore }

func (selfHostedStore) Rules(context.Context) ([]entitlement.Rule, error) {
	return []entitlement.Rule{{Kind: entitlement.KindText, Provider: "ollama", Model: "*",
		AccessType: entitlement.AccessSubscription, RequiredPlan: "basic"}}, nil
}
func (selfHostedStore) Plans(context.Context) ([]entitlement.Plan, error) {
	return []entitlement.Plan{{Code: "basic", Name: "JobShout Basic", Rank: 5}}, nil
}

// The chat's own model is built outside the router, so it is gated on its
// own: without a subscription the turn is refused (and not retried on the
// fallback model); with one it runs on JobShout's key.
func TestDefaultChatModel_NeedsAccess(t *testing.T) {
	ctx := orgroute.WithOrg(context.Background(), uuid.New())
	req := llm.GenerateRequest{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}

	svc := entitlement.NewService(selfHostedStore{}, entitlement.ModeOn, nil, nil)
	inner := &countingClient{name: "ollama"}
	chat := llm.NewChatClient(gateChat(inner, svc), "qwen3-coder:30b", "qwen3:8b", nil)
	_, err := chat.Generate(ctx, req)
	if de, ok := entitlement.AsDenied(err); !ok || de.Decision.Reason != entitlement.ReasonSubscriptionRequired {
		t.Fatalf("want SUBSCRIPTION_REQUIRED, got %v", err)
	}
	if inner.calls != 0 {
		t.Fatalf("a refused turn reached the model %d times", inner.calls)
	}

	sub := entitlement.OrgState{Sub: &entitlement.Subscription{PlanCode: "basic", Status: entitlement.SubActive}}
	svc = entitlement.NewService(selfHostedStore{fakeAccessStore{sub}}, entitlement.ModeOn, nil, nil)
	inner = &countingClient{name: "ollama"}
	chat = llm.NewChatClient(gateChat(inner, svc), "qwen3-coder:30b", "", nil)
	if _, err := chat.Generate(ctx, req); err != nil || inner.calls != 1 {
		t.Fatalf("subscribed: err=%v calls=%d", err, inner.calls)
	}
}

// bedrockStore: Claude on Bedrock needs Pro; the org runs Claude (Anthropic)
// on its own key, which must not touch Bedrock.
type bedrockStore struct{ fakeAccessStore }

func (bedrockStore) Rules(context.Context) ([]entitlement.Rule, error) {
	return []entitlement.Rule{
		{Kind: entitlement.KindText, Provider: "claude", Model: "*", AccessType: entitlement.AccessSubscription, RequiredPlan: "pro"},
		{Kind: entitlement.KindText, Provider: "bedrock", Model: "*", AccessType: entitlement.AccessSubscription, RequiredPlan: "pro"},
	}, nil
}

// Bedrock has no own-key option: Claude's own-key mode does not apply to it,
// it runs on JobShout's key with a subscription, and is refused without one.
func TestBedrock_SubscriptionOnlyAndSeparateFromClaude(t *testing.T) {
	ctx := orgroute.WithOrg(context.Background(), uuid.New())
	ownKeyClaude := map[string]string{"claude": entitlement.ModeOwnKey}
	sub := &entitlement.Subscription{PlanCode: "pro", Status: entitlement.SubActive}

	svc := entitlement.NewService(bedrockStore{fakeAccessStore{entitlement.OrgState{Modes: ownKeyClaude, Sub: sub}}}, entitlement.ModeOn, nil, nil)
	d, err := svc.Gate(ctx, uuid.New(), entitlement.KindText, "bedrock", "eu.anthropic.claude-haiku-4-5-20251001-v1:0")
	if err != nil || !d.Allowed || d.KeySource != entitlement.KeyPlatform || d.AccessMode == entitlement.ModeOwnKey {
		t.Fatalf("subscribed, claude on own key: bedrock should run on JobShout's key: %+v %v", d, err)
	}
	if entitlement.AccountFor(entitlement.KindText, "bedrock") != "" {
		t.Fatal("bedrock must not be a key account (no own-key option)")
	}

	svc = entitlement.NewService(bedrockStore{fakeAccessStore{entitlement.OrgState{Modes: ownKeyClaude}}}, entitlement.ModeOn, nil, nil)
	_, err = svc.Gate(ctx, uuid.New(), entitlement.KindText, "bedrock", "eu.anthropic.claude-haiku-4-5-20251001-v1:0")
	if de, ok := entitlement.AsDenied(err); !ok || de.Decision.Reason != entitlement.ReasonSubscriptionRequired {
		t.Fatalf("no subscription: want SUBSCRIPTION_REQUIRED, got %v", err)
	}
}
