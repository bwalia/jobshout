package llm

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"

	"go.uber.org/zap"

	"github.com/jobshout/server/internal/config"
)

// Router selects the appropriate LLM Client based on a provider name.
// The default provider is Ollama; per-agent overrides are applied at call time
// by passing the agent's ModelProvider value to For().
type Router struct {
	clients map[string]Client
	// defaultProvider is used when no per-agent override is present.
	defaultProvider string

	// ollamaFallback, when set, re-runs a Routed() call on self-hosted Ollama
	// if the chosen provider fails with a rate limit / quota error or is
	// unavailable. Ollama has no quota, so it keeps agents working when a cloud
	// provider is exhausted. ollamaFallbackModel is the model to use on the
	// retry (empty = Ollama's own default); the original model name almost
	// never exists on Ollama.
	ollamaFallback      bool
	ollamaFallbackModel string
	logger              *zap.Logger

	// embedders holds registered embedding providers, keyed by provider name.
	embedders map[string]Embedder
	// defaultEmbeddingProvider is used when no explicit provider is requested.
	defaultEmbeddingProvider string

	// modelCache memoises per-provider model discovery. It is a value, not a
	// pointer, so a Router built as a composite literal (NewTestRouter) is
	// usable without further initialisation.
	modelCache modelCache

	// configuredModels is each hosted provider's model list as the environment
	// set it (<PROVIDER>_MODELS plus its default model). Nil in test routers,
	// which then get the built-in lists.
	configuredModels map[string][]ModelInfo
	// keyless are providers listed for own keys only (no JobShout key).
	keyless map[string]bool
	// defaultModels is each hosted provider's default model, used to retry a
	// call whose saved model the provider no longer knows. Nil in test routers.
	defaultModels map[string]string
}

// NewRouter builds a Router pre-populated with the configured LLM providers.
// Only providers with sufficient configuration are registered; missing optional
// providers are silently skipped.
func NewRouter(cfg *config.Config) *Router {
	r := &Router{
		clients:                  make(map[string]Client),
		defaultProvider:          cfg.LLMProvider,
		embedders:                make(map[string]Embedder),
		defaultEmbeddingProvider: cfg.EmbeddingProvider,
		configuredModels:         make(map[string][]ModelInfo),
		defaultModels: map[string]string{
			"openai":  cfg.OpenAIDefaultModel,
			"gemini":  cfg.GeminiDefaultModel,
			"claude":  cfg.ClaudeDefaultModel,
			"bedrock": cfg.BedrockDefaultModel,
			"grok":    cfg.GrokDefaultModel,
		},
	}

	// Ollama is always registered — it requires no API key. When
	// OLLAMA_JWT_SECRET is set, the base URL is treated as an auth gateway and
	// every request carries a freshly minted JWT.
	r.clients["ollama"] = NewOllamaClientWithAuth(
		cfg.OllamaBaseURL, cfg.OllamaDefaultModel, cfg.OllamaJWTSecret, cfg.OllamaTimeout,
	).WithNumCtx(cfg.OllamaNumCtx)

	// OpenAI (and compatible endpoints) are registered when an API key is set.
	// The clients add /v1 themselves; a base copied from a provider's docs
	// usually ends in it already.
	openAIBase := apiRoot(cfg.OpenAIBaseURL)
	if openAIBase == "" {
		openAIBase = "https://api.openai.com"
	}
	if cfg.OpenAIAPIKey != "" {
		r.clients["openai"] = NewOpenAIClient(openAIBase, cfg.OpenAIAPIKey, cfg.OpenAIDefaultModel)
		r.configuredModels["openai"] = ConfiguredModels("openai", cfg.OpenAIDefaultModel, cfg.OpenAIModels)
	}

	// Gemini is registered when GEMINI_API_KEY is set — the same key image
	// generation uses. Registering it changes nothing on its own: a call goes
	// to Gemini only when an agent or run names the provider.
	if cfg.GeminiAPIKey != "" {
		r.clients["gemini"] = NewGeminiClient(cfg.GeminiBaseURL, cfg.GeminiAPIKey, cfg.GeminiDefaultModel, cfg.GeminiTimeout)
		r.configuredModels["gemini"] = ConfiguredModels("gemini", cfg.GeminiDefaultModel, cfg.GeminiModels)
	}

	// Claude / Anthropic is registered when an API key is set.
	if cfg.ClaudeAPIKey != "" {
		r.clients["claude"] = NewClaudeClient(apiRoot(cfg.ClaudeBaseURL), cfg.ClaudeAPIKey, cfg.ClaudeDefaultModel)
		r.configuredModels["claude"] = ConfiguredModels("claude", cfg.ClaudeDefaultModel, cfg.ClaudeModels)
	}

	// Claude on AWS Bedrock is its own provider ("bedrock"), beside Claude on
	// Anthropic's API: Bedrock's Anthropic Messages endpoint with a Bedrock API
	// key and eu.anthropic.* inference-profile ids. Registered when
	// BEDROCK_API_KEY is set; JobShout's key only (no own-key option).
	if cfg.BedrockAPIKey != "" {
		r.clients["bedrock"] = NewClaudeClient(apiRoot(cfg.BedrockBaseURL), cfg.BedrockAPIKey, cfg.BedrockDefaultModel).WithName("bedrock")
		r.configuredModels["bedrock"] = ConfiguredModels("bedrock", cfg.BedrockDefaultModel, cfg.BedrockModels)
	}

	// xAI Grok serves the OpenAI chat-completions API. On JobShout's key when
	// GROK_API_KEY is set; otherwise its models (GROK_MODELS) are still listed
	// for orgs on their own xAI key, and a call on JobShout's key says Grok is
	// not set up here rather than reaching xAI with no key.
	grokBase := apiRoot(cfg.GrokBaseURL)
	if grokBase == "" {
		grokBase = "https://api.x.ai"
	}
	if cfg.GrokAPIKey != "" {
		r.clients["grok"] = NewOpenAICompatibleClient("grok", grokBase, cfg.GrokAPIKey, cfg.GrokDefaultModel)
		r.configuredModels["grok"] = ConfiguredModels("grok", cfg.GrokDefaultModel, cfg.GrokModels)
	} else if len(cfg.GrokModels) > 0 || cfg.GrokDefaultModel != "" {
		r.clients["grok"] = keylessClient{name: "grok", model: cfg.GrokDefaultModel}
		r.keyless = map[string]bool{"grok": true}
		r.configuredModels["grok"] = ConfiguredModels("grok", cfg.GrokDefaultModel, cfg.GrokModels)
	}

	// ─── Embedders ───────────────────────────────────────────────────────────
	dims := cfg.EmbeddingDimensions
	if dims <= 0 {
		dims = 1536
	}
	// Resolve the per-provider embedding model, honouring EMBEDDING_MODEL only
	// for the configured default embedding provider.
	openAIEmbModel := "text-embedding-3-small"
	ollamaEmbModel := "nomic-embed-text"
	switch cfg.EmbeddingProvider {
	case "openai":
		if cfg.EmbeddingModel != "" {
			openAIEmbModel = cfg.EmbeddingModel
		}
	case "ollama":
		if cfg.EmbeddingModel != "" {
			ollamaEmbModel = cfg.EmbeddingModel
		}
	}

	// Ollama embedder requires no API key, so it is always available. It shares
	// the chat host, so it shares the gateway credential too.
	r.embedders["ollama"] = NewOllamaEmbedderWithAuth(cfg.OllamaBaseURL, ollamaEmbModel, dims, cfg.OllamaJWTSecret)
	// OpenAI embedder is registered only when an API key is set.
	if cfg.OpenAIAPIKey != "" {
		r.embedders["openai"] = NewOpenAIEmbedder(openAIBase, cfg.OpenAIAPIKey, openAIEmbModel, dims)
	}

	return r
}

// apiRoot strips a trailing slash and /v1 from a provider base URL.
func apiRoot(base string) string {
	return strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1")
}

// RegisteredProviders returns a list of all registered provider names and
// whether each is the default. Useful for the /llm-providers API endpoint.
func (r *Router) RegisteredProviders() []ProviderInfo {
	infos := make([]ProviderInfo, 0, len(r.clients))
	for name := range r.clients {
		infos = append(infos, ProviderInfo{
			Name:      name,
			IsDefault: name == r.defaultProvider,
		})
	}
	return infos
}

// ProviderInfo describes a registered LLM provider.
type ProviderInfo struct {
	Name      string `json:"name"`
	IsDefault bool   `json:"is_default"`
}

// WrapClients replaces every registered chat client with wrap(client). Main
// uses it to install cross-cutting decorators (LLM tracing) before any
// consumer resolves a client, so one call covers them all. Embedders are
// deliberately untouched — they are a different interface with different
// telemetry semantics. Call before the router is shared across goroutines;
// the map is not guarded.
func (r *Router) WrapClients(wrap func(Client) Client) {
	for name, c := range r.clients {
		r.clients[name] = wrap(c)
	}
}

// Clients returns a copy of the registered clients by provider name, as they
// are wrapped at the time of the call.
func (r *Router) Clients() map[string]Client { return maps.Clone(r.clients) }

// For returns the Client for the given provider name, falling back to the
// default provider when providerName is empty.
func (r *Router) For(providerName string) (Client, error) {
	name := providerName
	if name == "" {
		name = r.defaultProvider
	}

	c, ok := r.clients[name]
	if !ok {
		if env, known := providerKeyEnv[name]; known {
			return nil, fmt.Errorf("llm: provider %q: %w — set %s (registered: %v)",
				name, ErrProviderNotConfigured, env, r.registeredNames())
		}
		return nil, fmt.Errorf("llm: unknown provider %q (registered: %v)", name, r.registeredNames())
	}
	return c, nil
}

// providerKeyEnv names the variable that registers each hosted provider, so a
// run that asks for one this server has no key for says what to set.
var providerKeyEnv = map[string]string{
	"openai":  "OPENAI_API_KEY",
	"claude":  "CLAUDE_API_KEY",
	"bedrock": "BEDROCK_API_KEY",
	"gemini":  "GEMINI_API_KEY",
}

// ErrOrgChainExhausted marks a failure of an org's own provider chain
// (package orgroute) once every hop failed. The env Ollama fallback never
// applies to it: the org's chain is the whole fallback policy for that org.
var ErrOrgChainExhausted = errors.New("llm: every provider in the org's routing chain failed")

// ─── Per-run provider selection ─────────────────────────────────────────────

type providerCtxKey struct{}

// WithProvider records which provider every LLM call made under ctx should use
// when it goes through a Routed client. A run sets it once at the top, and the
// stages it calls — research included — follow without each one threading a
// provider argument. Blank or "auto" clears any earlier choice.
func WithProvider(ctx context.Context, provider string) context.Context {
	return context.WithValue(ctx, providerCtxKey{}, NormalizeProvider(provider))
}

// ProviderFrom returns the provider set by WithProvider, or "".
func ProviderFrom(ctx context.Context) string {
	p, _ := ctx.Value(providerCtxKey{}).(string)
	return p
}

// NormalizeProvider lower-cases and trims a provider name. "auto" is the model
// selector's choice and means "no explicit provider" here, so it maps to "".
func NormalizeProvider(p string) string {
	p = strings.ToLower(strings.TrimSpace(p))
	if p == "auto" {
		return ""
	}
	return p
}

// EnableOllamaFallback makes every Routed() client fall back to self-hosted
// Ollama when its chosen provider is rate-limited/over quota or unavailable.
// model is the Ollama model for the retry (empty = Ollama's default). Call once
// at startup; it is a no-op when the router has no Ollama client.
func (r *Router) EnableOllamaFallback(model string, logger *zap.Logger) {
	if _, ok := r.clients["ollama"]; !ok {
		return
	}
	r.ollamaFallback = true
	r.ollamaFallbackModel = strings.TrimSpace(model)
	r.logger = logger
}

// ollamaFallbackFor returns the Ollama client to retry on, and true, when a
// failed call to provider should fall back: fallback is enabled, the provider
// was not already Ollama, the caller's context is still live (it did not give
// up), and the error is a rate limit, a quota exhaustion, or the provider being
// unavailable. Auth and bad-request errors never fall back — another provider
// would fail them too.
func (r *Router) ollamaFallbackFor(ctx context.Context, provider string, err error) (Client, bool) {
	if !r.ollamaFallback || err == nil || IsNoFallback(err) {
		return nil, false
	}
	if NormalizeProvider(provider) == "ollama" {
		return nil, false
	}
	// An org that routes through its own provider chain chose its providers;
	// the platform's Ollama is not silently added as an extra hop.
	if errors.Is(err, ErrOrgChainExhausted) {
		return nil, false
	}
	if ctx.Err() != nil {
		return nil, false
	}
	var pe *ProviderError
	if !errors.As(err, &pe) {
		return nil, false
	}
	if !(pe.Retryable() || pe.Kind == ErrProviderTimeout) {
		return nil, false
	}
	ol, ferr := r.For("ollama")
	if ferr != nil {
		return nil, false
	}
	if r.logger != nil {
		r.logger.Warn("llm: provider failed, falling back to ollama",
			zap.String("provider", provider),
			zap.String("fallback_model", r.ollamaFallbackModel),
			zap.Error(err))
	}
	return ol, true
}

// generateOrDefaultModel calls c and, when the provider says the model the
// request named does not exist, retries once on the provider's default model.
// A model saved on an agent outlives the provider setup it was picked for
// (prod's Bedrock ids after it moved to Anthropic's API); the run should
// still be written, with a warning, instead of failing at the draft.
func (r *Router) generateOrDefaultModel(ctx context.Context, provider string, c Client, req GenerateRequest) (*GenerateResponse, error) {
	resp, err := c.Generate(ctx, req)
	if err == nil || !IsUnknownModel(err) || ctx.Err() != nil {
		return resp, err
	}
	asked := strings.TrimSpace(req.Model)
	if asked == "" {
		return resp, err
	}
	name := NormalizeProvider(provider)
	if name == "" {
		name = r.defaultProvider
	}
	def := strings.TrimSpace(r.defaultModels[name])
	if strings.EqualFold(asked, def) {
		return resp, err // the default itself is unknown: retrying cannot help
	}
	if r.logger != nil {
		r.logger.Warn("llm: provider does not know the requested model, retrying on its default model",
			zap.String("provider", name),
			zap.String("requested_model", asked),
			zap.String("default_model", def),
			zap.Error(err))
	}
	retry := req
	retry.Model = "" // the client's own default
	return c.Generate(ctx, retry)
}

// IsUnknownModel reports a provider refusing a request because it does not
// know the model named: Anthropic's not_found_error, OpenAI's
// model_not_found, Gemini's "models/x is not found".
func IsUnknownModel(err error) bool {
	var pe *ProviderError
	if !errors.As(err, &pe) || pe.Kind != ErrProviderBadRequest {
		return false
	}
	m := strings.ToLower(pe.Message)
	if !strings.Contains(m, "model") {
		return false
	}
	if pe.Status == http.StatusNotFound {
		return true
	}
	for _, s := range []string{"model_not_found", "not_found_error", "does not exist", "is not found", "unknown model", "invalid model"} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}

// ForWithFallback is For, but the returned client falls back to Ollama on a
// rate-limit/quota or unavailable error (when fallback is enabled). Use it for
// execution clients; discovery and introspection should use For so optional
// interfaces like ModelLister are preserved.
func (r *Router) ForWithFallback(providerName string) (Client, error) {
	c, err := r.For(providerName)
	if err != nil {
		return nil, err
	}
	if !r.ollamaFallback {
		return c, nil
	}
	name := providerName
	if name == "" {
		name = r.defaultProvider
	}
	if NormalizeProvider(name) == "ollama" {
		return c, nil
	}
	return &fallbackClient{router: r, primary: c, provider: name}, nil
}

// fallbackClient wraps one provider's client and retries on Ollama when that
// provider is over quota or unavailable. Unlike routedClient it is bound to a
// fixed provider, for callers (the executor) that resolve a provider once.
type fallbackClient struct {
	router   *Router
	primary  Client
	provider string
}

func (c *fallbackClient) Generate(ctx context.Context, req GenerateRequest) (*GenerateResponse, error) {
	resp, err := c.router.generateOrDefaultModel(ctx, c.provider, c.primary, req)
	if err == nil {
		return resp, nil
	}
	if fb, ok := c.router.ollamaFallbackFor(ctx, c.provider, err); ok {
		fbReq := req
		fbReq.Model = c.router.ollamaFallbackModel
		return fb.Generate(ctx, fbReq)
	}
	return resp, err
}

func (c *fallbackClient) ProviderName() string { return c.primary.ProviderName() }

// SupportsTools forwards the primary's native tool-calling capability so the
// executor still builds a native-tools request. On a fallback the Ollama client
// handles the tool definitions as its model allows.
func (c *fallbackClient) SupportsTools() bool {
	tc, ok := c.primary.(ToolCapableClient)
	return ok && tc.SupportsTools()
}

// Routed returns a Client that resolves its provider on every call: the one in
// the call's context (WithProvider), else fallback, else the router default.
//
// Agents that are handed a single Client — the Article Writer, Course
// Generator and Research Agent — use it so that a provider chosen on the
// agent or the run is honoured, with no provider-specific code in the agent.
func (r *Router) Routed(fallback string) Client {
	return &routedClient{router: r, fallback: NormalizeProvider(fallback)}
}

type routedClient struct {
	router   *Router
	fallback string
}

func (c *routedClient) provider(ctx context.Context) string {
	if p := ProviderFrom(ctx); p != "" {
		return p
	}
	if c.fallback != "" {
		return c.fallback
	}
	return c.router.defaultProvider
}

func (c *routedClient) Generate(ctx context.Context, req GenerateRequest) (*GenerateResponse, error) {
	provider := c.provider(ctx)
	inner, err := c.router.For(provider)
	if err != nil {
		return nil, err
	}
	resp, err := c.router.generateOrDefaultModel(ctx, provider, inner, req)
	if err == nil {
		return resp, nil
	}
	if fb, ok := c.router.ollamaFallbackFor(ctx, provider, err); ok {
		fbReq := req
		fbReq.Model = c.router.ollamaFallbackModel
		return fb.Generate(ctx, fbReq)
	}
	return resp, err
}

// ProviderName names the fallback provider. Per-call attribution comes from
// the resolved client (and its tracing wrapper), not from here.
func (c *routedClient) ProviderName() string {
	if c.fallback != "" {
		return c.fallback
	}
	return c.router.defaultProvider
}

// Default returns the default client.
func (r *Router) Default() Client {
	c, _ := r.For("")
	return c
}

// EmbedderFor returns the Embedder for the given provider name, falling back to
// the default embedding provider when providerName is empty. An error is
// returned when the requested provider is not registered (e.g. OpenAI without
// an API key) so callers can degrade gracefully.
func (r *Router) EmbedderFor(providerName string) (Embedder, error) {
	name := providerName
	if name == "" {
		name = r.defaultEmbeddingProvider
	}

	e, ok := r.embedders[name]
	if !ok {
		return nil, fmt.Errorf("llm: unknown or unconfigured embedding provider %q (registered: %v)", name, r.embedderNames())
	}
	return e, nil
}

// Embedder returns the default embedder, or an error when the configured
// default embedding provider is not registered.
func (r *Router) Embedder() (Embedder, error) {
	return r.EmbedderFor("")
}

func (r *Router) embedderNames() []string {
	names := make([]string, 0, len(r.embedders))
	for n := range r.embedders {
		names = append(names, n)
	}
	return names
}

func (r *Router) registeredNames() []string {
	names := make([]string, 0, len(r.clients))
	for n := range r.clients {
		names = append(names, n)
	}
	return names
}

// keylessClient stands in for a hosted provider JobShout has no key for: its
// models are listed (an org may run them on its own key), and a call on
// JobShout's key fails as not configured.
type keylessClient struct{ name, model string }

func (c keylessClient) Generate(context.Context, GenerateRequest) (*GenerateResponse, error) {
	return nil, &ProviderError{Provider: c.name, Kind: ErrProviderNotConfigured,
		Message: c.name + " is not set up on JobShout's account"}
}
func (c keylessClient) ProviderName() string { return c.name }
func (c keylessClient) ModelName() string    { return c.model }

// HasPlatformKey reports whether provider runs on JobShout's own key here.
// Self-hosted Ollama always does.
func (r *Router) HasPlatformKey(provider string) bool {
	_, ok := r.clients[provider]
	return ok && !r.keyless[provider]
}

type chatModelKey struct{}

// ChatModel is a provider and model chosen for one chat turn.
type ChatModel struct{ Provider, Model string }

// WithChatModel runs the chat turn under ctx on provider/model instead of the
// chat's own model.
func WithChatModel(ctx context.Context, provider, model string) context.Context {
	return context.WithValue(ctx, chatModelKey{}, ChatModel{Provider: NormalizeProvider(provider), Model: strings.TrimSpace(model)})
}

// ChatModelFrom is the model chosen with WithChatModel, if any.
func ChatModelFrom(ctx context.Context) (ChatModel, bool) {
	m, ok := ctx.Value(chatModelKey{}).(ChatModel)
	return m, ok && m.Provider != ""
}
