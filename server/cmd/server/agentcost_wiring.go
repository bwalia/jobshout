package main

import (
	"context"
	"os"
	"strings"

	"github.com/jobshout/server/internal/agentcost"
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/config"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/modelselect"
	"github.com/jobshout/server/internal/service"
	"github.com/jobshout/server/internal/video"
)

// agentCostResolver names the model each step of an agent will run on next,
// from the same configuration the agents read when they run. Nothing here
// names an agent: a step says where its model comes from.
func agentCostResolver(cfg *config.Config, images *service.ImageService, videos *video.Service) agentcost.Resolver {
	return func(ctx context.Context, a *model.Agent, builtin string, st agentmodule.CostStep) (agentcost.Model, bool) {
		switch st.Model {
		case agentmodule.ModelAgent:
			return agentTextModel(cfg, a, builtin, st), true
		case agentmodule.ModelChat:
			return agentcost.Model{Provider: "ollama", Model: firstNonEmptyStr(cfg.ChatModel, config.DefaultChatModel)}, true
		case agentmodule.ModelImage:
			if images == nil {
				return agentcost.Model{}, false
			}
			p, m := images.ModelFor(ctx, a.OrgID, st.ImageSource)
			return agentcost.Model{Provider: p, Model: m}, p != ""
		case agentmodule.ModelVideoHosted:
			p, m := videos.HostedMotion()
			return agentcost.Model{Provider: p, Model: m}, p != ""
		case agentmodule.ModelVideo, agentmodule.ModelSpeech, agentmodule.ModelKeyframes:
			caps, ok := videos.Models(ctx)
			if !ok {
				return agentcost.Model{Provider: "workstation", Service: "Workstation"}, true
			}
			var m string
			switch st.Model {
			case agentmodule.ModelVideo:
				if !caps.Motion {
					// Stills only: the video is put together with no model.
					return agentcost.Model{}, false
				}
				m = caps.MotionModel
			case agentmodule.ModelSpeech:
				if !caps.Narration {
					return agentcost.Model{}, false
				}
				m = caps.TTSModel
			case agentmodule.ModelKeyframes:
				m = caps.KeyframeModel
			}
			if m == "" {
				// An older workstation that doesn't name its model.
				return agentcost.Model{Provider: "workstation", Service: "Workstation"}, true
			}
			return agentcost.Model{Provider: "workstation", Model: m}, true
		}
		return agentcost.Model{}, false
	}
}

// agentTextModel is the text model of a step, in the order the agents
// themselves resolve it: the agent's own model (when the step honours it),
// then AGENT_PROVIDER__/AGENT_MODEL__<BUILTIN> and the step's own settings,
// then LLM_PROVIDER and that provider's default model.
func agentTextModel(cfg *config.Config, a *model.Agent, builtin string, st agentmodule.CostStep) agentcost.Model {
	provider, name := "", ""
	if (builtin == "" || st.AgentChoice) && a.ModelProvider != nil && strings.TrimSpace(*a.ModelProvider) != "" {
		provider = strings.TrimSpace(*a.ModelProvider)
		if modelselect.IsAuto(provider) {
			return agentcost.Model{Service: "Auto — the best model for each step"}
		}
		if a.ModelName != nil {
			name = strings.TrimSpace(*a.ModelName)
		}
	}
	server := ""
	if builtin != "" {
		al := config.AgentModel(builtin)
		server = firstNonEmptyStr(al.Provider, cfg.LLMProvider)
		if provider == "" {
			provider = server
		}
		if name == "" && !st.ProviderDefault && provider == server {
			name = al.Model
			for _, env := range st.ModelEnv {
				if name != "" {
					break
				}
				name = strings.TrimSpace(os.Getenv(env))
			}
		}
	}
	if provider == "" {
		provider = cfg.LLMProvider
	}
	provider = llm.NormalizeProvider(provider)
	if name == "" {
		name = defaultTextModel(cfg, provider)
	}
	return agentcost.Model{Provider: provider, Model: name}
}

// defaultTextModel is the model a provider's client uses when a call names
// none.
func defaultTextModel(cfg *config.Config, provider string) string {
	switch provider {
	case "gemini":
		return firstNonEmptyStr(cfg.GeminiDefaultModel, llm.GeminiDefaultModel)
	case "openai":
		return cfg.OpenAIDefaultModel
	case "claude":
		return cfg.ClaudeDefaultModel
	case "bedrock":
		return cfg.BedrockDefaultModel
	case "grok":
		return cfg.GrokDefaultModel
	case "ollama":
		return cfg.OllamaDefaultModel
	}
	return ""
}

// agentCostCatalog is the text models the org may pick from: the router's
// configured and discovered models.
func agentCostCatalog(router *llm.Router) agentcost.Catalog {
	return func(ctx context.Context) []agentcost.Model {
		var out []agentcost.Model
		for _, pm := range router.CachedModels() {
			if pm.Error != "" {
				continue
			}
			for _, m := range pm.Models {
				if m.IsEmbeddingOnly() {
					continue
				}
				out = append(out, agentcost.Model{Provider: pm.Provider, Model: m.Name})
			}
		}
		return out
	}
}
