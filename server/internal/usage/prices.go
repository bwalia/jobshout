package usage

import "time"

// Seed prices: each provider's official list price (USD, standard tier),
// read from the provider's own pricing page on 2026-12-08. They are written
// to pricing_configs at boot when that exact (provider, model, date) row is
// missing, so an admin's newer row (POST /pricing) supersedes one without a
// deploy, and history keeps the price that applied when a call was made.
//
// To change a price: add a new entry with a later EffectiveFrom (never edit a
// past one — calls already recorded keep the cost they were given anyway).

const (
	srcAnthropic = "https://platform.claude.com/docs/en/about-claude/pricing"
	srcBedrock   = "https://aws.amazon.com/bedrock/pricing/"
	srcOpenAI    = "https://developers.openai.com/api/docs/pricing"
	srcOpenAIImg = "https://developers.openai.com/api/docs/guides/image-generation"
	srcGemini    = "https://aistudio.google.com/docs/pricing"
	srcGrok      = "https://docs.grok.com/developers/models"
	srcBFL       = "https://docs.bfl.ai/quick_start/pricing"
	srcMistral   = "https://docs.mistral.ai/models/"
)

var (
	priced20261208 = time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	priced20261209 = time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	priced20270101 = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	// Self-hosted and historical rows apply to every call ever made.
	epoch = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
)

func f(v float64) *float64 { return &v }

// text builds a token-priced text model.
func text(provider, model string, in, cached, out float64, write *float64, src string) Price {
	var c *float64
	if cached > 0 {
		c = f(cached)
	}
	return Price{Provider: provider, Model: model, ModelType: TypeText, InputPerM: in, CachedInputPerM: c,
		CacheWritePerM: write, OutputPerM: out, EffectiveFrom: priced20261208, SourceURL: src}
}

// SeedPrices is the price list shipped with the server.
func SeedPrices() []Price {
	p := []Price{
		// ── Anthropic (Claude API) ──────────────────────────────────────────
		text("claude", "claude-fable-5-2", 8.00, 0.20, 40.00, f(10.00), srcAnthropic),
		text("claude", "claude-opus-5-5", 4.00, 0.20, 20.00, f(5.00), srcAnthropic),
		text("claude", "claude-sonnet-5-5", 2.00, 0.10, 10.00, f(2.50), srcAnthropic),
		// Prompts over 100k tokens are billed at 0.50 / 0.05 / 2.50; the
		// standard rate is recorded here.
		text("claude", "claude-haiku-5-5", 0.10, 0.01, 0.50, f(0.125), srcAnthropic),
		text("claude", "claude-sonnet-4*", 3.00, 0.30, 15.00, f(3.75), srcAnthropic),
		text("claude", "claude-haiku-4-5", 1.00, 0.10, 5.00, f(1.25), srcAnthropic),
		text("claude", "claude-opus-4-*", 5.00, 0.50, 25.00, f(6.25), srcAnthropic), // 4.5 – 4.8
		text("claude", "claude-opus-4", 15.00, 1.50, 75.00, f(18.75), srcAnthropic),
		text("claude", "claude-opus-4-1", 15.00, 1.50, 75.00, f(18.75), srcAnthropic),

		// ── AWS Bedrock (EU cross-region inference: 10% over the global rate)
		text("bedrock", "claude-haiku-4-5", 1.10, 0.11, 5.50, f(1.375), srcBedrock),

		// ── OpenAI ──────────────────────────────────────────────────────────
		// Standard context. Prompts over 272K tokens cost more (gpt-5.4:
		// 5.00/0.50/22.50; gpt-5.5: 10/1/45; gpt-6.x: double the input rate).
		text("openai", "gpt-6.2-astra", 8.00, 0.40, 40.00, f(10.00), srcOpenAI),
		text("openai", "gpt-6.2-sol", 2.00, 0.10, 10.00, f(2.50), srcOpenAI),
		text("openai", "gpt-6.1-sol", 2.00, 0.10, 10.00, f(2.50), srcOpenAI),
		text("openai", "gpt-6.1-terra", 1.00, 0.05, 5.00, f(1.25), srcOpenAI),
		text("openai", "gpt-5.5", 5.00, 0.50, 30.00, nil, srcOpenAI),
		text("openai", "gpt-5.4", 2.50, 0.25, 15.00, nil, srcOpenAI),
		text("openai", "gpt-5.4-mini", 0.75, 0.075, 4.50, nil, srcOpenAI),
		text("openai", "gpt-5.4-nano", 0.20, 0.02, 1.25, nil, srcOpenAI),
		text("openai", "gpt-4o", 2.50, 1.25, 10.00, nil, srcOpenAI),
		text("openai", "gpt-4o-mini", 0.15, 0.075, 0.60, nil, srcOpenAI),
		{Provider: "openai", Model: "text-embedding-3-small", ModelType: TypeEmbedding, InputPerM: 0.02,
			EffectiveFrom: priced20261208, SourceURL: srcOpenAI},
		{Provider: "openai", Model: "text-embedding-3-large", ModelType: TypeEmbedding, InputPerM: 0.13,
			EffectiveFrom: priced20261208, SourceURL: srcOpenAI},
		// gpt-image-2 bills tokens (text input 5.00, cached 1.25, image output
		// 30.00; image input is 8.00 and is priced here at the text rate). A
		// reply without usage falls back to the medium 1024×1024 image price.
		{Provider: "openai", Model: "gpt-image-2", ModelType: TypeImage, InputPerM: 5.00, CachedInputPerM: f(1.25),
			OutputPerM: 30.00, UnitPrice: 0.053, UnitType: "image", EffectiveFrom: priced20261208, SourceURL: srcOpenAIImg},
		// Shut down by OpenAI on 2026-10-23; kept so its history is priced
		// (medium 1024×1024).
		{Provider: "openai", Model: "gpt-image-1", ModelType: TypeImage, UnitPrice: 0.042, UnitType: "image",
			EffectiveFrom: epoch, SourceURL: srcOpenAIImg},

		// ── Google Gemini ───────────────────────────────────────────────────
		// gemini-flash-latest is an alias; Gemini reports the version that
		// served the call (modelVersion) and that is what is priced.
		text("gemini", "gemini-3-flash-preview", 0.50, 0.05, 3.00, nil, srcGemini),
		text("gemini", "gemini-flash-latest", 0.50, 0.05, 3.00, nil, srcGemini),
		// Introductory prices until 2026-12-31, then doubled.
		text("gemini", "gemini-3.8-flash*", 0.75, 0.075, 3.75, nil, srcGemini),
		text("gemini", "gemini-3.6-flash*", 0.75, 0.075, 3.75, nil, srcGemini),
		withFrom(text("gemini", "gemini-3.8-flash*", 1.50, 0.15, 7.50, nil, srcGemini), priced20270101),
		withFrom(text("gemini", "gemini-3.6-flash*", 1.50, 0.15, 7.50, nil, srcGemini), priced20270101),
		// Image output tokens 120.00/1M; $0.134 per 1K/2K image without usage.
		{Provider: "gemini", Model: "gemini-3-pro-image*", ModelType: TypeImage, InputPerM: 2.00, OutputPerM: 120.00,
			UnitPrice: 0.134, UnitType: "image", EffectiveFrom: priced20261208, SourceURL: srcGemini},
		// Gemini Omni Flash video: $12.00/1M output tokens at 5,792 tokens a
		// second of 720p ≈ $0.07/s (the Video Producer asks for 720p).
		{Provider: "gemini", Model: "gemini-omni-*", ModelType: TypeVideo, OutputPerM: 12.00,
			UnitPrice: 0.07, UnitType: "second", EffectiveFrom: priced20261209, SourceURL: srcGemini},

		// ── xAI ─────────────────────────────────────────────────────────────
		text("grok", "grok-4.7", 2.00, 0, 6.00, nil, srcGrok),

		// ── Mistral ─────────────────────────────────────────────────────────
		text("mistral", "mistral-small-latest", 0.15, 0, 0.60, nil, srcMistral),

		// ── FLUX (Black Forest Labs / fal.ai): $0.03 for a ~1 MP image ──────
		{Provider: "flux", Model: "flux-2-pro", ModelType: TypeImage, UnitPrice: 0.03, UnitType: "image",
			EffectiveFrom: priced20261208, SourceURL: srcBFL},

		// ── Self-hosted: our own hardware, no provider bill ─────────────────
		{Provider: "ollama", Model: "*", ModelType: TypeText, SelfHosted: true, EffectiveFrom: epoch},
		{Provider: "mflux", Model: "*", ModelType: TypeImage, SelfHosted: true, EffectiveFrom: epoch},
		{Provider: "workstation", Model: "*", ModelType: TypeVideo, SelfHosted: true, EffectiveFrom: epoch},
	}
	return p
}

func withFrom(p Price, from time.Time) Price {
	p.EffectiveFrom = from
	return p
}
