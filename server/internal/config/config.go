package config

import (
	"strings"
	"time"

	"github.com/spf13/viper"
)

// Config holds all application configuration values.
type Config struct {
	DatabaseURL          string `mapstructure:"DATABASE_URL"`
	ServerPort           string `mapstructure:"SERVER_PORT"`
	JWTSecret            string `mapstructure:"JWT_SECRET"`
	JWTExpiryMinutes     int    `mapstructure:"JWT_EXPIRY_MINUTES"`
	JWTRefreshExpiryDays int    `mapstructure:"JWT_REFRESH_EXPIRY_DAYS"`
	CORSOrigins          []string

	// How long to keep retrying the initial database connection at startup
	// before giving up and exiting. 0 fails fast on the first error.
	DatabaseConnectTimeout time.Duration `mapstructure:"DATABASE_CONNECT_TIMEOUT"`

	// AutoModelSelection enables per-task provider/model selection for agents
	// whose ModelProvider is "auto". Agents pinned to a provider are unaffected
	// either way; turning this off just makes "auto" fall back to the default.
	AutoModelSelection bool `mapstructure:"AUTO_MODEL_SELECTION"`

	// MinIO / S3-compatible object storage (optional).
	MinIOEndpoint        string `mapstructure:"MINIO_ENDPOINT"`
	MinIOAccessKey       string `mapstructure:"MINIO_ACCESS_KEY"`
	MinIOSecretKey       string `mapstructure:"MINIO_SECRET_KEY"`
	MinIOUseSSL          bool   `mapstructure:"MINIO_USE_SSL"`
	MinIOBucketAvatars   string `mapstructure:"MINIO_BUCKET_AVATARS"`
	MinIOBucketKnowledge string `mapstructure:"MINIO_BUCKET_KNOWLEDGE"`
	// MinIOBucketImages holds generated images. Its own bucket rather than a
	// prefix inside another, so a retention or access rule can be applied to
	// machine-generated pictures without touching user uploads.
	MinIOBucketImages string `mapstructure:"MINIO_BUCKET_IMAGES"`

	// LLM provider selection. Defaults to "ollama".
	LLMProvider string `mapstructure:"LLM_PROVIDER"`

	// Ollama configuration (used when LLM_PROVIDER=ollama or as fallback).
	OllamaBaseURL      string `mapstructure:"OLLAMA_BASE_URL"`
	OllamaDefaultModel string `mapstructure:"OLLAMA_DEFAULT_MODEL"`
	// OllamaJWTSecret is the shared secret for the auth gateway that fronts
	// Ollama. Empty means there is no gateway (a direct/local Ollama), and
	// requests go out unsigned. There is deliberately no default: a signing
	// secret does not belong in committed source. Set it via the environment
	// or .env, which is gitignored.
	OllamaJWTSecret string `mapstructure:"OLLAMA_JWT_SECRET"`
	// OllamaTimeout bounds a single Ollama request. Large models that are not
	// resident must be loaded before the first token, and long streamed drafts
	// (article generation) can take several minutes on a shared CPU host.
	OllamaTimeout time.Duration `mapstructure:"OLLAMA_TIMEOUT"`
	// OllamaNumCtx is the context window requested per call. Ollama applies its
	// own server-side default when num_ctx is absent, which silently truncates
	// long prompts rather than refusing them, so it is always sent explicitly.
	OllamaNumCtx int `mapstructure:"OLLAMA_NUM_CTX"`

	// OllamaFallback, when true (the default), re-runs a failed cloud-provider
	// call on self-hosted Ollama if the provider is rate-limited/over quota or
	// unavailable. Ollama has no quota, so agents keep working when Gemini (or
	// any hosted provider) is exhausted.
	OllamaFallback bool `mapstructure:"LLM_OLLAMA_FALLBACK"`
	// OllamaFallbackModel is the Ollama model used for that retry. Empty uses
	// OLLAMA_DEFAULT_MODEL (the Ollama client's own default).
	OllamaFallbackModel string `mapstructure:"OLLAMA_FALLBACK_MODEL"`

	// SecretsEncryptionKey seals tenant secrets at rest (org LLM provider API
	// keys, outbound webhook signing secrets) with AES-256-GCM. A 64-char hex
	// value is used as the raw key; anything else is SHA-256 hashed. Empty
	// keeps the legacy plaintext storage (logged as a warning at boot).
	SecretsEncryptionKey string `mapstructure:"SECRETS_ENCRYPTION_KEY"`

	// Chat model is pinned separately from worker OLLAMA_DEFAULT_MODEL so
	// the conversational control surface can use a tool-capable model
	// without changing article/research/pentest workers.
	ChatModel         string `mapstructure:"CHAT_MODEL"`
	ChatModelFallback string `mapstructure:"CHAT_MODEL_FALLBACK"`
	ChatNumCtx        int    `mapstructure:"CHAT_NUM_CTX"`

	// OpenAI (or OpenAI-compatible) configuration.
	// When LLM_PROVIDER=openai, OPENAI_API_KEY must be set.
	OpenAIAPIKey       string `mapstructure:"OPENAI_API_KEY"`
	OpenAIBaseURL      string `mapstructure:"OPENAI_BASE_URL"`
	OpenAIDefaultModel string `mapstructure:"OPENAI_DEFAULT_MODEL"`

	// Claude / Anthropic configuration.
	// When LLM_PROVIDER=claude, CLAUDE_API_KEY (or ANTHROPIC_API_KEY) must be set.
	ClaudeAPIKey       string `mapstructure:"CLAUDE_API_KEY"`
	ClaudeBaseURL      string `mapstructure:"CLAUDE_BASE_URL"`
	ClaudeDefaultModel string `mapstructure:"CLAUDE_DEFAULT_MODEL"`

	// OpenAIModels, ClaudeModels and GeminiModels are the models each hosted
	// provider offers in the model picker (OPENAI_MODELS, CLAUDE_MODELS,
	// GEMINI_MODELS, comma-separated). Empty keeps the built-in list. The
	// provider's default model is always offered too, so moving to a new model
	// is an environment change, never a code change.
	OpenAIModels []string
	ClaudeModels []string
	GeminiModels []string

	// Image generation configuration.
	//
	// The local provider ("mflux") is the workstation image service in
	// image-service/, which runs on Apple MLX and therefore cannot be scheduled
	// onto the cluster — every ring reaches one instance of it over the network,
	// exactly as every ring reaches one Ollama. Leaving IMAGE_BASE_URL empty
	// disables the local path. Gemini is tried first when GEMINI_API_KEY is
	// set, and falls back to mflux. Leaving Gemini, IMAGE_BASE_URL and
	// OPENAI_API_KEY all empty disables image generation altogether, which
	// callers handle by skipping the work rather than failing.
	ImageProvider     string `mapstructure:"IMAGE_PROVIDER"`
	ImageBaseURL      string `mapstructure:"IMAGE_BASE_URL"`
	ImageDefaultModel string `mapstructure:"IMAGE_DEFAULT_MODEL"`
	// ImageJWTSecret is the shared secret for the gateway fronting the image
	// service. Empty means no gateway, matching OLLAMA_JWT_SECRET's meaning.
	ImageJWTSecret string `mapstructure:"IMAGE_JWT_SECRET"`
	// ImageTimeout bounds one generation. Long by HTTP standards because a cold
	// model load plus a queue wait legitimately takes minutes; cover canvases
	// at 1536×864 / 28 steps often need well past 10m.
	ImageTimeout time.Duration `mapstructure:"IMAGE_TIMEOUT"`
	// ImageOpenAIModel is the hosted image model, kept separate from
	// OPENAI_DEFAULT_MODEL because a chat model name in an image request is an
	// error that is hard to read.
	ImageOpenAIModel string `mapstructure:"IMAGE_OPENAI_MODEL"`
	// GeminiAPIKey enables the Gemini image provider. Unset skips it so the
	// workstation remains the only path. The key is never defaulted.
	GeminiAPIKey string `mapstructure:"GEMINI_API_KEY"`
	// GeminiBaseURL is the Gemini API root. Empty means Google's public host.
	GeminiBaseURL string `mapstructure:"GEMINI_BASE_URL"`
	// ImageGeminiModel is the Gemini image model used when a request names none.
	ImageGeminiModel string `mapstructure:"IMAGE_GEMINI_MODEL"`
	// FLUX (Black Forest Labs, or fal.ai with FLUX_HOST=fal). FluxModel has no
	// default on purpose: model ids are configuration, not code. The provider
	// registers only when a key and a model are both set.
	BFLAPIKey   string `mapstructure:"BFL_API_KEY"`
	FalKey      string `mapstructure:"FAL_KEY"`
	FluxHost    string `mapstructure:"FLUX_HOST"`
	FluxModel   string `mapstructure:"FLUX_MODEL"`
	FluxBaseURL string `mapstructure:"FLUX_BASE_URL"`
	// Midjourney has no official API: off unless MIDJOURNEY_ENABLED, and then
	// only against the bridge named in MIDJOURNEY_API_URL.
	MidjourneyEnabled bool   `mapstructure:"MIDJOURNEY_ENABLED"`
	MidjourneyAPIURL  string `mapstructure:"MIDJOURNEY_API_URL"`
	MidjourneyAPIKey  string `mapstructure:"MIDJOURNEY_API_KEY"`
	MidjourneyModel   string `mapstructure:"MIDJOURNEY_MODEL"`
	// ImageFallbackOrder lists providers tried, in order, after the chosen one
	// fails or is rate limited (IMAGE_FALLBACK_ORDER, comma-separated).
	ImageFallbackOrder []string
	// ImageClaudeArtRenderers are the image providers, in order, that paint
	// the prompt Claude writes for the claude-art provider
	// (IMAGE_CLAUDE_ART_RENDERERS, comma-separated).
	ImageClaudeArtRenderers []string
	// ImageTaskDefaults is the provider and model each image task uses when
	// the org has not picked one (IMAGE_TASK_DEFAULTS:
	// "source=provider:model,…"; an empty model is the provider's default).
	// Tasks not listed use the platform default.
	ImageTaskDefaults map[string][2]string

	// ModelAccessEnforce is how built-in model access is applied
	// (MODEL_ACCESS_ENFORCE): off (no check), log (decide and log what would be
	// denied, block nothing) or on (deny).
	ModelAccessEnforce string
	// PlatformAdminEmails (PLATFORM_ADMIN_EMAILS, comma-separated) are the
	// platform staff: they edit model access rules and set plans by hand, and
	// their orgs use built-in models without a subscription.
	PlatformAdminEmails []string

	// Usage dashboard. UsageUSDGBPRate (USAGE_USD_GBP_RATE) converts AI cost
	// to pounds until UsageFXURL (USAGE_FX_URL, refreshed daily; empty turns
	// it off) answers. UsageShowProviderCost (USAGE_SHOW_PROVIDER_COST): false
	// hides real provider cost from everyone but admins.
	UsageUSDGBPRate       float64
	UsageFXURL            string
	UsageShowProviderCost bool
	// Agent pages. UsageCreditGBP (USAGE_CREDIT_GBP) is what one credit is
	// worth in pounds; 0 (the default) means the app has no credits and
	// costs are shown in money. AgentCostConfirmGBP (AGENT_COST_CONFIRM_GBP)
	// asks the user to confirm a run estimated above it; 0 never asks.
	UsageCreditGBP      float64
	AgentCostConfirmGBP float64
	// Tasks menu. JobsRecordInstant (JOBS_RECORD_INSTANT) records quick
	// actions as completed tasks so the menu shows the full history;
	// JobsStaleAfter (JOBS_STALE_AFTER) fails a running task that has
	// reported nothing for that long ("0" turns the sweep off);
	// JobsOrphanAfter (JOBS_ORPHAN_AFTER) fails a running task whose
	// server stopped sending its heartbeat for that long ("0": off).
	JobsRecordInstant bool
	JobsStaleAfter    time.Duration
	JobsOrphanAfter   time.Duration
	// TaskStaleAfter (TASK_STALE_AFTER) marks an agent-run board task
	// "stalled" when it has been in progress with no agent activity for that
	// long ("0" turns stall detection off; finished runs still move cards).
	TaskStaleAfter time.Duration

	// LLMInternalModels (LLM_INTERNAL_MODELS, comma-separated globs) are
	// models only the platform uses, such as an agent's tuned Ollama tag:
	// agents can run them; the chat model picker doesn't offer them.
	LLMInternalModels []string
	// Stripe for JobShout subscriptions. StripePrices maps plan codes to
	// Stripe price ids ("pro=price_...,pro_plus=price_..."). Keys come from
	// Vault, never values files.
	StripeSecretKey     string
	StripeWebhookSecret string
	StripePrices        string
	// xAI Grok (OpenAI-compatible API). GROK_API_KEY (or XAI_API_KEY)
	// registers Grok on JobShout's key; without it Grok is still listed, from
	// GROK_MODELS, for orgs that use their own xAI key.
	GrokDefaultModel string
	GrokAPIKey       string
	GrokBaseURL      string
	GrokModels       []string
	// Claude on AWS Bedrock, a provider of its own ("bedrock") beside Claude
	// on Anthropic's API. BEDROCK_API_KEY (a Bedrock API key, from Vault)
	// registers it; models are eu.anthropic.* inference-profile ids.
	BedrockDefaultModel string
	BedrockAPIKey       string
	BedrockBaseURL      string
	BedrockModels       []string
	// ModelTiers orders "switch to another model" suggestions
	// (MODEL_TIERS): "tier=glob|glob;tier=glob|...", best first.
	ModelTiers string
	// GeminiDefaultModel is the text model an agent gets when it names the
	// gemini provider but no model. GEMINI_API_KEY also registers Gemini as an
	// LLM provider; it is used only where an agent or run selects it.
	GeminiDefaultModel string `mapstructure:"GEMINI_DEFAULT_MODEL"`
	// GeminiTimeout bounds one Gemini HTTP attempt.
	GeminiTimeout time.Duration `mapstructure:"GEMINI_TIMEOUT"`
	// BlogCoverImages turns on cover-image generation inside article runs. Off
	// leaves the rest of image generation available on demand — the toggle is
	// about whether every article pays for a picture, not about whether the
	// platform can draw.
	BlogCoverImages bool `mapstructure:"BLOG_COVER_IMAGES"`
	// BlogCoverStyle is what a cover is: "diagram" (default — the article's
	// idea drawn as a vector diagram, no GPU), "card" (typeset headline card,
	// no GPU) or "picture" (drawn by a model that letters labels, else the
	// card; needs BLOG_COVER_IMAGES).
	BlogCoverStyle string `mapstructure:"BLOG_COVER_STYLE"`
	// CoverStylePreset replaces the built-in art style of picture covers.
	CoverStylePreset string `mapstructure:"COVER_STYLE_PRESET"`
	// ImageAltModel is the Ollama vision model that writes cover alt text
	// (e.g. minicpm-v). Empty derives alt text from the title instead.
	ImageAltModel string `mapstructure:"IMAGE_ALT_MODEL"`

	// ShellToolEnabled registers the shell_command tool, which runs commands in
	// the API server process. It is OFF by default: with it off, no agent — not
	// even one imported with the tool granted — can run shell commands, because
	// the tool is not in the registry. Turn it on only in an environment where
	// an operator accepts that risk. See internal/tools/shell_tool.go.
	ShellToolEnabled bool `mapstructure:"SHELL_TOOL_ENABLED"`

	// Embedding configuration (used for RAG / knowledge retrieval).
	// The default provider is OpenAI with text-embedding-3-small (1536 dims).
	// When EMBEDDING_PROVIDER=openai, OPENAI_API_KEY must be set for embeddings
	// to work; otherwise ingestion degrades gracefully (best-effort, logged).
	EmbeddingProvider   string `mapstructure:"EMBEDDING_PROVIDER"`
	EmbeddingModel      string `mapstructure:"EMBEDDING_MODEL"`
	EmbeddingDimensions int    `mapstructure:"EMBEDDING_DIMENSIONS"`

	// Python sidecar (LangChain/LangGraph execution).
	PythonSidecarURL    string `mapstructure:"PYTHON_SIDECAR_URL"`
	PythonSidecarSecret string `mapstructure:"PYTHON_SIDECAR_SECRET"`

	// Langfuse LLM observability. The sidecar reads the same three variables;
	// setting them here extends tracing to everything this process runs — each
	// LLM call becomes a generation (internal/llmtrace) and each finished
	// go-native execution a rollup span (internal/langfuse). Tracing is on
	// only when both keys are set; unset, every code path behaves exactly as
	// before. Like OLLAMA_JWT_SECRET, the keys deliberately have no defaults.
	LangfuseHost      string `mapstructure:"LANGFUSE_HOST"`
	LangfusePublicKey string `mapstructure:"LANGFUSE_PUBLIC_KEY"`
	LangfuseSecretKey string `mapstructure:"LANGFUSE_SECRET_KEY"`
	// Ring name stamped on every span, so int/test/acc/prod traces stay
	// separable in a shared Langfuse project. Langfuse's own variable name.
	LangfuseEnvironment string `mapstructure:"LANGFUSE_TRACING_ENVIRONMENT"`

	// Telegram Bot integration (optional).
	TelegramBotToken    string `mapstructure:"TELEGRAM_BOT_TOKEN"`
	TelegramWebhookURL  string `mapstructure:"TELEGRAM_WEBHOOK_URL"`
	TelegramSecretToken string `mapstructure:"TELEGRAM_WEBHOOK_SECRET"`
	TelegramRatePerMin  int    `mapstructure:"TELEGRAM_RATE_PER_MIN"`

	// Frontend base URL for generating links in Telegram messages.
	FrontendBaseURL string `mapstructure:"FRONTEND_BASE_URL"`

	// opsapi CMS — where generated articles are filed as drafts. All three of
	// URL, API key and namespace are needed before publishing is offered at
	// all; generation works without any of them.
	//
	// OpsAPIKey is a namespace-scoped opsapi API key ("opsk_..."), minted
	// once via opsapi's POST /api/v2/api-keys with scope {"cms":["create"]}.
	// It is a long-lived machine credential — nothing to refresh or reseed.
	OpsAPIBaseURL   string        `mapstructure:"OPSAPI_BASE_URL"`
	OpsAPIKey       string        `mapstructure:"OPSAPI_API_KEY"`
	OpsAPINamespace string        `mapstructure:"OPSAPI_NAMESPACE"`
	OpsAPITimeout   time.Duration `mapstructure:"OPSAPI_TIMEOUT"`
	// BlogAutoFileCMS files every completed article run in the CMS as drafts,
	// whichever way it was launched (Articles page, Task Manager, chat,
	// schedule), instead of waiting for the Publish button. Drafts only: going
	// live stays a person's call in the CMS. Needs the three OPSAPI_* above.
	BlogAutoFileCMS bool `mapstructure:"BLOG_AUTO_FILE_CMS"`

	// JobShout.com Insights — a second place the Article Writer can file
	// articles, for editor review on jobshout.com. Both are needed; either
	// empty leaves the destination off. The URL is the in-cluster
	// jobshout-com-api Service of the same ring; the token is JobShout.com's
	// JOBSHOUT_INTERNAL_TOKEN, mounted from its jobshout-com-internal Secret.
	JobshoutComAPIURL   string `mapstructure:"JOBSHOUT_COM_API_URL"`
	JobshoutComAPIToken string `mapstructure:"JOBSHOUT_INTERNAL_TOKEN"`
	// JobshoutComSiteURL is the public jobshout.com site for this ring, for
	// links to published Insights articles. Empty hides the links.
	JobshoutComSiteURL string `mapstructure:"JOBSHOUT_COM_SITE_URL"`

	// Blog generator — the directory generated markdown is filed under, which
	// is a label in the UI rather than a path on disk.
	BlogContentDir string `mapstructure:"BLOG_CONTENT_DIR"`
	BlogAuthorName string `mapstructure:"BLOG_AUTHOR_NAME"`
	// BlogModel overrides the LLM used for writing articles, leaving research
	// and every other agent on the default.
	//
	// They want different things. Research makes many short structured calls
	// where speed compounds; writing makes a few long ones where prose quality
	// and instruction-following decide whether the article is worth reading —
	// including whether it produces a valid diagram when asked.
	BlogModel string `mapstructure:"BLOG_MODEL"`

	// BlogProseModel and BlogStructuredModel split BLOG_MODEL for the two kinds
	// of call the writing pipeline makes: the ones that produce article text
	// (draft, revise, expand) and the ones that must return JSON (plan,
	// review). Both fall back to BLOG_MODEL when unset, so the pair is opt-in.
	//
	// The split is there because measurement found the two abilities come apart.
	// Benchmarking two local models three times each, the better writer returned
	// unparseable JSON on two of six structured calls while the other managed
	// six of six — and the better writer's prose was the better prose. Without
	// this, using it at all meant accepting the failures.
	BlogProseModel      string `mapstructure:"BLOG_PROSE_MODEL"`
	BlogStructuredModel string `mapstructure:"BLOG_STRUCTURED_MODEL"`

	// BlogProseNumCtx is the context window asked for on the calls that write
	// article text. Zero keeps OLLAMA_NUM_CTX.
	//
	// Revising or expanding an article sends the whole draft and gets the whole
	// article back, so the window has to hold it twice, plus the findings. A
	// 3400-word piece does not fit in 8192 tokens that way. It is set for the
	// prose calls only: the JSON stages usually run on the worker model, which
	// research is using at OLLAMA_NUM_CTX at the same time, and Ollama reloads
	// a model whenever two callers ask for different windows.
	BlogProseNumCtx int `mapstructure:"BLOG_PROSE_NUM_CTX"`

	// CareerModel pins the model behind Career Agent, separately from the
	// worker OLLAMA_DEFAULT_MODEL, for the same reason CHAT_MODEL and
	// BLOG_MODEL are pinned: the work is different.
	//
	// Career's hardest call is CV tailoring, which must return JSON whose
	// "from" values are exact substrings of the CV. A small model answers with
	// one trivial replacement and the tailored CV comes back identical to the
	// stored one. Empty falls back to the provider default.
	//
	// A stronger model here also rewrites more freely, including inventing
	// experience the CV does not contain — that is what the grounding check in
	// package career refuses, so raising this must not be done without it.
	CareerModel string `mapstructure:"CAREER_MODEL"`
	// CareerProvider is the provider CareerModel lives on. Empty means
	// LLM_PROVIDER. Set it when the server default moves off the provider that
	// serves CAREER_MODEL, or Career would ask the new default for a model it
	// does not have.
	CareerProvider string `mapstructure:"CAREER_PROVIDER"`
	// BlogOrphanTimeout is how stale a running run's heartbeat may be before
	// the reconciler marks it failed. Must outlast a legitimate long LLM call.
	BlogOrphanTimeout time.Duration `mapstructure:"BLOG_ORPHAN_TIMEOUT"`
	// BlogMaxRuntime is the wall-clock budget per article; a run gets this
	// times its article count. One article on int takes ~25m end to end on the
	// worker model, so the budget must sit well above that. It follows the
	// writing model: a larger BLOG_PROSE_MODEL on a shared host took 17–28m for
	// the draft alone, and a run makes up to three such calls. A single hung LLM call is bounded
	// by OLLAMA_TIMEOUT and a dead run by BLOG_ORPHAN_TIMEOUT.
	BlogMaxRuntime time.Duration `mapstructure:"BLOG_MAX_RUNTIME"`

	// GitHubToken is optional. The research agent reads GitHub through its
	// public API, which allows 60 requests an hour unauthenticated — enough to
	// try, not enough for a busy schedule. A token raises the ceiling to 5000
	// and needs no scopes for public repositories.
	GitHubToken string `mapstructure:"GITHUB_TOKEN"`

	// BraveSearchAPIKey is optional. With it, research searches the general
	// web as well as Hacker News and arXiv — which is what a brief outside
	// software (recruitment, regulation, a named industry) needs to find any
	// relevant source at all. Without it research works as before.
	BraveSearchAPIKey string `mapstructure:"BRAVE_SEARCH_API_KEY"`
}

// AccessTokenExpiry returns the access token expiry duration.
func (c *Config) AccessTokenExpiry() time.Duration {
	return time.Duration(c.JWTExpiryMinutes) * time.Minute
}

// RefreshTokenExpiry returns the refresh token expiry duration.
func (c *Config) RefreshTokenExpiry() time.Duration {
	return time.Duration(c.JWTRefreshExpiryDays) * 24 * time.Hour
}

// csv splits a comma-separated value, dropping blanks.
func csv(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// Load reads configuration from environment variables.
func Load() (*Config, error) {
	viper.AutomaticEnv()

	viper.SetDefault("SERVER_PORT", ":8080")
	viper.SetDefault("DATABASE_CONNECT_TIMEOUT", "5m")
	viper.SetDefault("AUTO_MODEL_SELECTION", true)
	viper.SetDefault("JWT_EXPIRY_MINUTES", 15)
	viper.SetDefault("JWT_REFRESH_EXPIRY_DAYS", 7)
	viper.SetDefault("MINIO_USE_SSL", false)
	viper.SetDefault("MINIO_BUCKET_AVATARS", "avatars")
	viper.SetDefault("MINIO_BUCKET_KNOWLEDGE", "knowledge")
	viper.SetDefault("MINIO_BUCKET_IMAGES", "images")
	viper.SetDefault("CORS_ORIGINS", "http://localhost:3001")

	// LLM defaults — Ollama running locally is the out-of-the-box provider.
	viper.SetDefault("LLM_PROVIDER", "ollama")
	viper.SetDefault("OLLAMA_BASE_URL", "http://localhost:11434")
	viper.SetDefault("OLLAMA_DEFAULT_MODEL", "llama3")
	// No OLLAMA_JWT_SECRET default on purpose — see the field comment.
	viper.SetDefault("OLLAMA_TIMEOUT", "30m")
	viper.SetDefault("OLLAMA_NUM_CTX", 8192)
	viper.SetDefault("LLM_OLLAMA_FALLBACK", true)
	viper.SetDefault("CHAT_MODEL", DefaultChatModel)
	viper.SetDefault("CHAT_MODEL_FALLBACK", DefaultChatModelFallback)
	viper.SetDefault("CHAT_NUM_CTX", DefaultChatNumCtx)
	viper.SetDefault("OPENAI_BASE_URL", "https://api.openai.com")
	viper.SetDefault("OPENAI_DEFAULT_MODEL", "gpt-4o-mini")
	viper.SetDefault("CLAUDE_BASE_URL", "https://api.anthropic.com")
	viper.SetDefault("CLAUDE_DEFAULT_MODEL", "claude-sonnet-5-5")
	// ANTHROPIC_API_KEY is Anthropic's own name for the key; either works.
	_ = viper.BindEnv("CLAUDE_API_KEY", "CLAUDE_API_KEY", "ANTHROPIC_API_KEY")

	// Image generation defaults. The local image service is the out-of-the-box
	// provider, on 11435 — one above Ollama's 11434, because the two workstation
	// model services are a pair.
	//
	// IMAGE_BASE_URL has no default on purpose: defaulting it to localhost would
	// mean every deployed ring quietly tries to reach an image service inside its
	// own pod, and spends the timeout finding out there isn't one. An unset value
	// says "no local image generation here", which is the truth everywhere the
	// operator has not said otherwise.
	viper.SetDefault("IMAGE_PROVIDER", "mflux")
	viper.SetDefault("IMAGE_DEFAULT_MODEL", "z-image-turbo")
	// Covers at 1536×864 / 28 steps routinely exceed 10m on a cold qwen load.
	viper.SetDefault("IMAGE_TIMEOUT", "30m")
	viper.SetDefault("IMAGE_OPENAI_MODEL", "gpt-image-1")
	viper.SetDefault("GEMINI_BASE_URL", "https://generativelanguage.googleapis.com")
	viper.SetDefault("IMAGE_GEMINI_MODEL", "gemini-3.1-flash-lite-image")
	viper.SetDefault("GEMINI_DEFAULT_MODEL", "gemini-flash-latest")
	viper.SetDefault("GEMINI_TIMEOUT", "180s")
	viper.SetDefault("FLUX_HOST", "bfl")
	viper.SetDefault("MIDJOURNEY_ENABLED", false)
	viper.SetDefault("IMAGE_FALLBACK_ORDER", "gemini,flux")
	viper.SetDefault("IMAGE_CLAUDE_ART_RENDERERS", "gemini,openai,flux")
	viper.SetDefault("IMAGE_TASK_DEFAULTS", "")
	viper.SetDefault("MODEL_ACCESS_ENFORCE", "off")
	viper.SetDefault("USAGE_USD_GBP_RATE", 0.77)
	viper.SetDefault("USAGE_FX_URL", "https://api.frankfurter.dev/v1/latest?base=USD&symbols=GBP")
	viper.SetDefault("AGENT_COST_CONFIRM_GBP", 1.0)
	viper.SetDefault("USAGE_SHOW_PROVIDER_COST", true)
	viper.SetDefault("JOBS_RECORD_INSTANT", true)
	viper.SetDefault("JOBS_STALE_AFTER", "60m")
	viper.SetDefault("TASK_STALE_AFTER", "2h")
	viper.SetDefault("JOBS_ORPHAN_AFTER", "2m")
	// Off by default: a cover image costs 25 seconds of a shared GPU per
	// article, and an operator should opt into spending that on every run.
	viper.SetDefault("BLOG_COVER_IMAGES", false)
	viper.SetDefault("BLOG_COVER_STYLE", "diagram")

	// Embedding defaults — OpenAI text-embedding-3-small (1536 dims).
	viper.SetDefault("EMBEDDING_PROVIDER", "openai")
	viper.SetDefault("EMBEDDING_MODEL", "text-embedding-3-small")
	viper.SetDefault("EMBEDDING_DIMENSIONS", 1536)
	viper.SetDefault("PYTHON_SIDECAR_URL", "http://localhost:8001")
	viper.SetDefault("PYTHON_SIDECAR_SECRET", "change-me-sidecar-secret")

	// Langfuse default host is the compose profile's host-mapped port, which is
	// where a natively-run server finds it; compose and the Helm chart override
	// it with the in-network address. No key defaults on purpose — unset keys
	// are the tracing off-switch, matching the python-sidecar.
	viper.SetDefault("LANGFUSE_HOST", "http://localhost:3002")

	// Telegram defaults.
	viper.SetDefault("TELEGRAM_RATE_PER_MIN", 20)
	viper.SetDefault("FRONTEND_BASE_URL", "http://localhost:3001")

	// Blog + CMS defaults. The opsapi credentials are intentionally empty:
	// publishing stays disabled until an operator supplies all three, and a
	// default URL would only produce confusing failures against the wrong host.
	viper.SetDefault("OPSAPI_TIMEOUT", "30s")
	viper.SetDefault("BLOG_AUTO_FILE_CMS", false)
	viper.SetDefault("BLOG_CONTENT_DIR", "content/blogs")
	viper.SetDefault("BLOG_AUTHOR_NAME", "JobShout Article Writer")
	viper.SetDefault("BLOG_ORPHAN_TIMEOUT", "45m")
	viper.SetDefault("BLOG_MAX_RUNTIME", "45m")

	cfg := &Config{
		DatabaseURL:          viper.GetString("DATABASE_URL"),
		ServerPort:           viper.GetString("SERVER_PORT"),
		JWTSecret:            viper.GetString("JWT_SECRET"),
		JWTExpiryMinutes:     viper.GetInt("JWT_EXPIRY_MINUTES"),
		JWTRefreshExpiryDays: viper.GetInt("JWT_REFRESH_EXPIRY_DAYS"),
		MinIOEndpoint:        viper.GetString("MINIO_ENDPOINT"),
		MinIOAccessKey:       viper.GetString("MINIO_ACCESS_KEY"),
		MinIOSecretKey:       viper.GetString("MINIO_SECRET_KEY"),
		MinIOUseSSL:          viper.GetBool("MINIO_USE_SSL"),
		MinIOBucketAvatars:   viper.GetString("MINIO_BUCKET_AVATARS"),
		MinIOBucketKnowledge: viper.GetString("MINIO_BUCKET_KNOWLEDGE"),
		MinIOBucketImages:    viper.GetString("MINIO_BUCKET_IMAGES"),
		LLMProvider:          viper.GetString("LLM_PROVIDER"),
		OllamaBaseURL:        viper.GetString("OLLAMA_BASE_URL"),
		OllamaDefaultModel:   viper.GetString("OLLAMA_DEFAULT_MODEL"),
		OllamaJWTSecret:      viper.GetString("OLLAMA_JWT_SECRET"),
		OllamaTimeout:        viper.GetDuration("OLLAMA_TIMEOUT"),
		OllamaNumCtx:         viper.GetInt("OLLAMA_NUM_CTX"),
		OllamaFallback:       viper.GetBool("LLM_OLLAMA_FALLBACK"),
		OllamaFallbackModel:  viper.GetString("OLLAMA_FALLBACK_MODEL"),
		SecretsEncryptionKey: viper.GetString("SECRETS_ENCRYPTION_KEY"),
		ChatModel:            viper.GetString("CHAT_MODEL"),
		ChatModelFallback:    viper.GetString("CHAT_MODEL_FALLBACK"),
		ChatNumCtx:           viper.GetInt("CHAT_NUM_CTX"),
		OpenAIAPIKey:         viper.GetString("OPENAI_API_KEY"),
		OpenAIBaseURL:        viper.GetString("OPENAI_BASE_URL"),
		OpenAIDefaultModel:   viper.GetString("OPENAI_DEFAULT_MODEL"),
		ClaudeAPIKey:         viper.GetString("CLAUDE_API_KEY"),
		ClaudeBaseURL:        viper.GetString("CLAUDE_BASE_URL"),
		ClaudeDefaultModel:   viper.GetString("CLAUDE_DEFAULT_MODEL"),
		OpenAIModels:         csv(viper.GetString("OPENAI_MODELS")),
		ClaudeModels:         csv(viper.GetString("CLAUDE_MODELS")),
		GeminiModels:         csv(viper.GetString("GEMINI_MODELS")),
		ImageProvider:        viper.GetString("IMAGE_PROVIDER"),
		BFLAPIKey:            viper.GetString("BFL_API_KEY"),
		FalKey:               viper.GetString("FAL_KEY"),
		FluxHost:             viper.GetString("FLUX_HOST"),
		FluxModel:            viper.GetString("FLUX_MODEL"),
		FluxBaseURL:          viper.GetString("FLUX_BASE_URL"),
		MidjourneyEnabled:    viper.GetBool("MIDJOURNEY_ENABLED"),
		MidjourneyAPIURL:     viper.GetString("MIDJOURNEY_API_URL"),
		MidjourneyAPIKey:     viper.GetString("MIDJOURNEY_API_KEY"),
		MidjourneyModel:      viper.GetString("MIDJOURNEY_MODEL"),
		ImageFallbackOrder:   csv(viper.GetString("IMAGE_FALLBACK_ORDER")),
		ImageBaseURL:         viper.GetString("IMAGE_BASE_URL"),
		ImageDefaultModel:    viper.GetString("IMAGE_DEFAULT_MODEL"),
		ImageJWTSecret:       viper.GetString("IMAGE_JWT_SECRET"),
		ImageTimeout:         viper.GetDuration("IMAGE_TIMEOUT"),
		ImageOpenAIModel:     viper.GetString("IMAGE_OPENAI_MODEL"),
		GeminiAPIKey:         viper.GetString("GEMINI_API_KEY"),
		GeminiBaseURL:        viper.GetString("GEMINI_BASE_URL"),
		ImageGeminiModel:     viper.GetString("IMAGE_GEMINI_MODEL"),
		GeminiDefaultModel:   viper.GetString("GEMINI_DEFAULT_MODEL"),
		GeminiTimeout:        viper.GetDuration("GEMINI_TIMEOUT"),
		BlogCoverImages:      viper.GetBool("BLOG_COVER_IMAGES"),
		BlogCoverStyle:       viper.GetString("BLOG_COVER_STYLE"),
		CoverStylePreset:     viper.GetString("COVER_STYLE_PRESET"),
		ImageAltModel:        viper.GetString("IMAGE_ALT_MODEL"),
		ShellToolEnabled:     viper.GetBool("SHELL_TOOL_ENABLED"),
		EmbeddingProvider:    viper.GetString("EMBEDDING_PROVIDER"),
		EmbeddingModel:       viper.GetString("EMBEDDING_MODEL"),
		EmbeddingDimensions:  viper.GetInt("EMBEDDING_DIMENSIONS"),
		PythonSidecarURL:     viper.GetString("PYTHON_SIDECAR_URL"),
		PythonSidecarSecret:  viper.GetString("PYTHON_SIDECAR_SECRET"),
		LangfuseHost:         viper.GetString("LANGFUSE_HOST"),
		LangfusePublicKey:    viper.GetString("LANGFUSE_PUBLIC_KEY"),
		LangfuseSecretKey:    viper.GetString("LANGFUSE_SECRET_KEY"),
		LangfuseEnvironment:  viper.GetString("LANGFUSE_TRACING_ENVIRONMENT"),
		TelegramBotToken:     viper.GetString("TELEGRAM_BOT_TOKEN"),
		TelegramWebhookURL:   viper.GetString("TELEGRAM_WEBHOOK_URL"),
		TelegramSecretToken:  viper.GetString("TELEGRAM_WEBHOOK_SECRET"),
		TelegramRatePerMin:   viper.GetInt("TELEGRAM_RATE_PER_MIN"),
		FrontendBaseURL:      viper.GetString("FRONTEND_BASE_URL"),
		OpsAPIBaseURL:        viper.GetString("OPSAPI_BASE_URL"),
		OpsAPIKey:            viper.GetString("OPSAPI_API_KEY"),
		OpsAPINamespace:      viper.GetString("OPSAPI_NAMESPACE"),
		OpsAPITimeout:        viper.GetDuration("OPSAPI_TIMEOUT"),
		BlogAutoFileCMS:      viper.GetBool("BLOG_AUTO_FILE_CMS"),
		JobshoutComAPIURL:    viper.GetString("JOBSHOUT_COM_API_URL"),
		JobshoutComAPIToken:  viper.GetString("JOBSHOUT_INTERNAL_TOKEN"),
		JobshoutComSiteURL:   viper.GetString("JOBSHOUT_COM_SITE_URL"),
		BlogContentDir:       viper.GetString("BLOG_CONTENT_DIR"),
		BlogAuthorName:       viper.GetString("BLOG_AUTHOR_NAME"),
		BlogModel:            viper.GetString("BLOG_MODEL"),
		BlogProseModel:       viper.GetString("BLOG_PROSE_MODEL"),
		CareerModel:          viper.GetString("CAREER_MODEL"),
		CareerProvider:       viper.GetString("CAREER_PROVIDER"),
		BlogStructuredModel:  viper.GetString("BLOG_STRUCTURED_MODEL"),
		BlogProseNumCtx:      viper.GetInt("BLOG_PROSE_NUM_CTX"),
		BlogOrphanTimeout:    viper.GetDuration("BLOG_ORPHAN_TIMEOUT"),
		BlogMaxRuntime:       viper.GetDuration("BLOG_MAX_RUNTIME"),
		GitHubToken:          viper.GetString("GITHUB_TOKEN"),
		BraveSearchAPIKey:    viper.GetString("BRAVE_SEARCH_API_KEY"),

		DatabaseConnectTimeout: viper.GetDuration("DATABASE_CONNECT_TIMEOUT"),
		AutoModelSelection:     viper.GetBool("AUTO_MODEL_SELECTION"),
	}

	cfg.ImageClaudeArtRenderers = csv(viper.GetString("IMAGE_CLAUDE_ART_RENDERERS"))
	cfg.ImageTaskDefaults = parseImageTaskDefaults(viper.GetString("IMAGE_TASK_DEFAULTS"))
	cfg.ModelAccessEnforce = viper.GetString("MODEL_ACCESS_ENFORCE")
	cfg.PlatformAdminEmails = csv(viper.GetString("PLATFORM_ADMIN_EMAILS"))
	cfg.UsageUSDGBPRate = viper.GetFloat64("USAGE_USD_GBP_RATE")
	cfg.UsageFXURL = viper.GetString("USAGE_FX_URL")
	cfg.UsageShowProviderCost = viper.GetBool("USAGE_SHOW_PROVIDER_COST")
	cfg.UsageCreditGBP = viper.GetFloat64("USAGE_CREDIT_GBP")
	cfg.AgentCostConfirmGBP = viper.GetFloat64("AGENT_COST_CONFIRM_GBP")
	cfg.JobsRecordInstant = viper.GetBool("JOBS_RECORD_INSTANT")
	cfg.JobsStaleAfter = viper.GetDuration("JOBS_STALE_AFTER")
	cfg.JobsOrphanAfter = viper.GetDuration("JOBS_ORPHAN_AFTER")
	cfg.TaskStaleAfter = viper.GetDuration("TASK_STALE_AFTER")
	for _, p := range strings.Split(viper.GetString("LLM_INTERNAL_MODELS"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			cfg.LLMInternalModels = append(cfg.LLMInternalModels, p)
		}
	}
	cfg.StripeSecretKey = viper.GetString("STRIPE_SECRET_KEY")
	cfg.StripeWebhookSecret = viper.GetString("STRIPE_WEBHOOK_SECRET")
	cfg.StripePrices = viper.GetString("STRIPE_PRICES")
	cfg.GrokDefaultModel = viper.GetString("GROK_DEFAULT_MODEL")
	_ = viper.BindEnv("GROK_API_KEY", "GROK_API_KEY", "XAI_API_KEY")
	cfg.GrokAPIKey = viper.GetString("GROK_API_KEY")
	cfg.GrokBaseURL = viper.GetString("GROK_BASE_URL")
	cfg.GrokModels = csv(viper.GetString("GROK_MODELS"))
	cfg.BedrockAPIKey = viper.GetString("BEDROCK_API_KEY")
	cfg.BedrockBaseURL = viper.GetString("BEDROCK_BASE_URL")
	if cfg.BedrockBaseURL == "" {
		cfg.BedrockBaseURL = DefaultBedrockBaseURL
	}
	cfg.BedrockDefaultModel = viper.GetString("BEDROCK_DEFAULT_MODEL")
	if cfg.BedrockDefaultModel == "" {
		cfg.BedrockDefaultModel = DefaultBedrockModel
	}
	cfg.BedrockModels = csv(viper.GetString("BEDROCK_MODELS"))
	cfg.ModelTiers = viper.GetString("MODEL_TIERS")
	if cfg.ModelTiers == "" {
		cfg.ModelTiers = DefaultModelTiers
	}

	origins := viper.GetString("CORS_ORIGINS")
	cfg.CORSOrigins = strings.Split(origins, ",")
	for i, o := range cfg.CORSOrigins {
		cfg.CORSOrigins[i] = strings.TrimSpace(o)
	}

	if cfg.DatabaseURL == "" {
		return nil, ErrMissingDatabaseURL
	}
	if cfg.JWTSecret == "" {
		return nil, ErrMissingJWTSecret
	}

	return cfg, nil
}

// Sentinel errors for missing required configuration.
var (
	ErrMissingDatabaseURL = configError("DATABASE_URL is required")
	ErrMissingJWTSecret   = configError("JWT_SECRET is required")
)

type configError string

func (e configError) Error() string {
	return string(e)
}

const (
	DefaultChatModel         = "qwen3-coder:30b"
	DefaultChatModelFallback = "llama3.1:8b"
	DefaultChatNumCtx        = 16384
)

// DefaultModelTiers is MODEL_TIERS when unset: model families by capability,
// best first. Alternatives in the same tier are suggested first.
// Claude on Bedrock in London, and the model the JobShout AWS account has
// enabled there (Bedrock refuses models the account has not accepted).
const (
	DefaultBedrockBaseURL = "https://bedrock-runtime.eu-west-2.amazonaws.com/anthropic"
	DefaultBedrockModel   = "eu.anthropic.claude-haiku-4-5-20251001-v1:0"
)

const DefaultModelTiers = "frontier=*opus*|*fable*|gpt-6*|*-pro*|grok-4*;" +
	"balanced=*sonnet*|gpt-5.5|gpt-5.4|gemini-*pro*|gemini-flash-latest;" +
	"fast=*haiku*|*mini*|*nano*|*flash*|*lite*"

// parseImageTaskDefaults reads IMAGE_TASK_DEFAULTS, "source=provider:model,…",
// into source → {provider, model}. Malformed entries are skipped.
func parseImageTaskDefaults(v string) map[string][2]string {
	out := map[string][2]string{}
	for _, item := range csv(v) {
		source, route, ok := strings.Cut(item, "=")
		source, route = strings.TrimSpace(source), strings.TrimSpace(route)
		if !ok || source == "" || route == "" {
			continue
		}
		provider, model, _ := strings.Cut(route, ":")
		provider = strings.TrimSpace(provider)
		if provider == "" {
			continue
		}
		out[source] = [2]string{provider, strings.TrimSpace(model)}
	}
	return out
}
