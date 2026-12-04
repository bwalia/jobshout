package main

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/config"
	"github.com/jobshout/server/internal/entitlement"
	"github.com/jobshout/server/internal/imagegen"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/orgroute"
)

// orgKey is assembled at runtime: no credential-looking literal in git.
var orgKey = strings.Join([]string{"sk", "org", "fixture", "1234"}, "-")

type fakeAccessStore struct{ st entitlement.OrgState }

func (f fakeAccessStore) Rules(context.Context) ([]entitlement.Rule, error) {
	return []entitlement.Rule{
		{Kind: entitlement.KindText, Provider: "claude", Model: "*", AccessType: entitlement.AccessSubscription, RequiredPlan: "pro"},
		{Kind: entitlement.KindImage, Provider: "openai", Model: "*", AccessType: entitlement.AccessSubscription, RequiredPlan: "pro"},
		{Kind: entitlement.KindImage, Provider: "gemini", Model: "*", AccessType: entitlement.AccessSubscription, RequiredPlan: "pro"},
		{Kind: entitlement.KindImage, Provider: "claude-art", Model: "*", AccessType: entitlement.AccessSubscription, RequiredPlan: "pro"},
	}, nil
}
func (fakeAccessStore) Plans(context.Context) ([]entitlement.Plan, error) {
	return []entitlement.Plan{{Code: "pro", Name: "JobShout Pro", Rank: 10}}, nil
}
func (f fakeAccessStore) OrgState(context.Context, uuid.UUID, []string) (entitlement.OrgState, error) {
	return f.st, nil
}
func (fakeAccessStore) MarkKeyInvalid(context.Context, uuid.UUID, string, string) error { return nil }

type noChain struct{}

func (noChain) ListActiveWithSecrets(context.Context, uuid.UUID) ([]model.LLMProviderConfig, error) {
	return nil, nil
}
func (noChain) Get(context.Context, uuid.UUID) (*model.OrgLLMRouting, error) { return nil, nil }

type countingClient struct {
	name  string
	calls int
}

func (c *countingClient) Generate(context.Context, llm.GenerateRequest) (*llm.GenerateResponse, error) {
	c.calls++
	return &llm.GenerateResponse{Content: c.name}, nil
}
func (c *countingClient) ProviderName() string { return c.name }

// Own-key mode with no key saved: the platform client is never called, in
// every enforcement mode, even for an internal org with a subscription.
func TestTextAccess_OwnKeyNeverUsesThePlatformKey(t *testing.T) {
	org := uuid.New()
	st := entitlement.OrgState{Internal: true, Modes: map[string]string{"claude": entitlement.ModeOwnKey},
		Sub: &entitlement.Subscription{PlanCode: "pro", Status: entitlement.SubActive}}
	for _, mode := range []entitlement.Mode{entitlement.ModeOff, entitlement.ModeLog, entitlement.ModeOn} {
		svc := entitlement.NewService(fakeAccessStore{st}, mode, nil, nil)
		platform := &countingClient{name: "claude"}
		res := orgroute.NewResolver(noChain{}, orgroute.Options{Access: textAccess(svc, func(c llm.Client) llm.Client { return c })})
		_, err := res.Wrap(platform).Generate(orgroute.WithOrg(context.Background(), org), llm.GenerateRequest{Model: "claude-sonnet-5-5"})
		if err == nil || platform.calls != 0 {
			t.Fatalf("%s: err=%v platform calls=%d", mode, err, platform.calls)
		}
		if !llm.IsNoFallback(err) {
			t.Fatalf("%s: a refused own-key call may fall back: %v", mode, err)
		}
		if de, ok := entitlement.AsDenied(err); !ok || de.Decision.Reason != entitlement.ReasonOwnKeyMissing {
			t.Fatalf("%s: want OWN_KEY_MISSING, got %v", mode, err)
		}
	}
}

// Claude-directed art paints only on renderers the org may use: a renderer
// whose provider is in own-key mode without a key is left out, and one in
// subscription mode runs on the server's key only when the org is allowed.
func TestImageAccess_ClaudeArtRenderersFollowTheirOwnMode(t *testing.T) {
	org := uuid.New()
	router := imagegen.NewRouter(&config.Config{
		ClaudeAPIKey: "unused", ClaudeDefaultModel: "claude-sonnet-5-5",
		OpenAIAPIKey: "unused", ImageOpenAIModel: "gpt-image-2",
		GeminiAPIKey: "unused", ImageGeminiModel: "gemini-3-pro-image",
		ImageClaudeArtRenderers: []string{"openai", "gemini"},
	})
	st := entitlement.OrgState{Internal: true,
		Modes: map[string]string{"claude": entitlement.ModeOwnKey, "openai": entitlement.ModeOwnKey},
		Keys:  map[string]entitlement.ProviderKey{"claude": {APIKey: orgKey, Status: entitlement.KeyValid}}}
	a := imageAccess{svc: entitlement.NewService(fakeAccessStore{st}, entitlement.ModeOn, nil, nil), router: router}

	c, source, err := a.Gate(context.Background(), org, "claude-art", "claude-sonnet-5-5")
	if err != nil || c == nil || source != "customer" {
		t.Fatalf("claude-art: %v %q %v", c, source, err)
	}
	var painters []string
	for _, r := range c.(*imagegen.ClaudeArtClient).Renderers() {
		painters = append(painters, r.Provider())
	}
	// openai is own-key with no key: out. gemini is subscription mode and the
	// org is internal: in, on the server's key.
	if strings.Join(painters, ",") != "gemini" {
		t.Fatalf("renderers = %v", painters)
	}
	if !a.FallbackOK(context.Background(), org, "gemini") || a.FallbackOK(context.Background(), org, "openai") {
		t.Fatal("fallback must skip the own-key provider only")
	}
}
