package imagegen

import (
	"context"
	"fmt"
	"testing"

	"github.com/jobshout/server/internal/config"
)

// A provider the org set to its own key is never a fallback on the server's
// key: the fallback order passes over it.
func TestRouter_FallbackSkipsOwnKeyProviders(t *testing.T) {
	flux := &stubClient{provider: ProviderFlux, err: fmt.Errorf("down")}
	openai := &stubClient{provider: ProviderOpenAI}
	mflux := &stubClient{provider: ProviderMFlux}
	r := NewTestRouter(ProviderFlux, map[string]Client{ProviderFlux: flux, ProviderOpenAI: openai, ProviderMFlux: mflux})
	r.fallbackOrder = []string{ProviderOpenAI, ProviderMFlux}

	ctx := WithFallbackSkip(context.Background(), func(p string) bool { return p == ProviderOpenAI })
	resp, err := r.Generate(ctx, ProviderFlux, GenerateRequest{Prompt: "a hill"})
	if err != nil {
		t.Fatal(err)
	}
	if openai.generateCalls != 0 || resp.Provider != ProviderMFlux {
		t.Fatalf("openai calls=%d, answered by %s", openai.generateCalls, resp.Provider)
	}
}

// Claude-directed art paints only with the renderers it is handed.
func TestRouter_ClaudeArtUsesTheRenderersGiven(t *testing.T) {
	r := NewTestRouter(ProviderOpenAI, map[string]Client{
		ProviderClaudeArt: NewClaudeArtClient(nil, "claude-sonnet-5-5", nil, []Client{&stubClient{provider: ProviderOpenAI}}),
	})
	if got := r.ClaudeArtRenderers(); len(got) != 1 || got[0] != ProviderOpenAI {
		t.Fatalf("renderers = %v", got)
	}
	if _, err := r.ClaudeArt(nil, "", nil); err == nil {
		t.Fatal("built Claude art with no renderer the org may use")
	}
	mine := &stubClient{provider: ProviderGemini}
	c, err := r.ClaudeArt(nil, "", []Client{mine})
	if err != nil {
		t.Fatal(err)
	}
	if art := c.(*ClaudeArtClient); len(art.renderers) != 1 || art.renderers[0] != mine {
		t.Fatal("did not paint with the renderer given")
	}
}

// The image models API lists each (provider, model) once. The two Claude
// providers (vector drawings, Claude-directed art) list the same Claude ids,
// but as different providers.
func TestRouter_ModelListHasNoDuplicates(t *testing.T) {
	r := NewRouter(&config.Config{
		ClaudeAPIKey:            "unused",
		ClaudeDefaultModel:      "claude-sonnet-5-5",
		ClaudeModels:            []string{"claude-sonnet-5-5", "claude-opus-5-5", "claude-sonnet-5-5"},
		ImageClaudeArtRenderers: []string{ProviderOpenAI},
		OpenAIAPIKey:            "unused",
		ImageOpenAIModel:        "gpt-image-2",
	})
	seen := map[string]bool{}
	for _, p := range []string{ProviderClaude, ProviderClaudeArt} {
		c, ok := r.Client(p)
		if !ok {
			t.Fatalf("%s not registered", p)
		}
		models, _ := c.ListModels(context.Background())
		for _, m := range models {
			k := m.Provider + "/" + m.Name
			if seen[k] {
				t.Fatalf("%s listed twice", k)
			}
			seen[k] = true
		}
	}
	if len(seen) != 4 {
		t.Fatalf("want 2 models x 2 providers, got %v", seen)
	}
}
