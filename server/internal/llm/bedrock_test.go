package llm

import (
	"strings"
	"testing"

	"github.com/jobshout/server/internal/config"
)

// Claude on Bedrock is its own provider beside Claude on Anthropic's API:
// both registered, each under its own name, model list and endpoint.
func TestRouter_BedrockBesideClaude(t *testing.T) {
	cfg := &config.Config{
		ClaudeAPIKey:        strings.Join([]string{"anthropic", "fixture"}, "-"),
		ClaudeDefaultModel:  "claude-sonnet-5-5",
		BedrockAPIKey:       strings.Join([]string{"bedrock", "fixture"}, "-"),
		BedrockBaseURL:      config.DefaultBedrockBaseURL,
		BedrockDefaultModel: config.DefaultBedrockModel,
	}
	r := NewRouter(cfg)
	claude, err := r.For("claude")
	if err != nil || claude.ProviderName() != "claude" {
		t.Fatalf("claude: %v %v", claude, err)
	}
	bedrock, err := r.For("bedrock")
	if err != nil || bedrock.ProviderName() != "bedrock" {
		t.Fatalf("bedrock: %v %v", bedrock, err)
	}
	bc, ok := bedrock.(*ClaudeClient)
	if !ok || !strings.HasPrefix(bc.BaseURL, "https://bedrock-runtime.eu-west-2.amazonaws.com") || bc.DefaultModel != config.DefaultBedrockModel {
		t.Fatalf("bedrock client: %#v", bedrock)
	}
	if got := r.configuredModels["bedrock"]; len(got) != 1 || got[0].Name != config.DefaultBedrockModel {
		t.Fatalf("bedrock models: %+v", got)
	}
}

// Without a Bedrock key there is no Bedrock provider (and Claude is unchanged).
func TestRouter_NoBedrockWithoutKey(t *testing.T) {
	r := NewRouter(&config.Config{ClaudeAPIKey: strings.Join([]string{"anthropic", "fixture"}, "-")})
	if _, err := r.For("bedrock"); err == nil {
		t.Fatal("bedrock registered without a key")
	}
	if _, err := r.For("claude"); err != nil {
		t.Fatalf("claude: %v", err)
	}
}
