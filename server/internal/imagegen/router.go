package imagegen

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/jobshout/server/internal/config"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/llmbench"
)

// Router selects an image provider and answers "what can this platform draw
// with". It mirrors llm.Router deliberately: an operator who understands how a
// language model gets chosen should not have to learn a second scheme to
// understand how an image model gets chosen.
type Router struct {
	clients         map[string]Client
	defaultProvider string
	logger          *zap.Logger
	// fallbackOrder is tried, in order, after the chosen provider fails or is
	// rate limited (IMAGE_FALLBACK_ORDER).
	fallbackOrder []string
	// statuses is what the "Built-in providers" cards show, built once from
	// configuration so a disabled or unconfigured provider is still listed.
	statuses []ProviderStatus

	// cache memoises model discovery. Listing models on the local path is an
	// HTTP call to a machine that may be asleep, and a picker that hangs for
	// ten seconds every time it opens is a picker nobody opens.
	cache modelCache

	// cfg is kept to build clients on an org's own key (KeyedClient).
	cfg *config.Config
}

// NewRouter builds a Router from configuration. Providers without enough
// configuration to work are skipped rather than registered and left to fail at
// call time.
func NewRouter(cfg *config.Config) *Router {
	r := &Router{
		clients:         make(map[string]Client),
		defaultProvider: cfg.ImageProvider,
		cfg:             cfg,
	}

	// The workstation image service is registered whenever it has an address.
	// It needs no API key, and an unreachable service is a runtime failure with
	// a clear message rather than a reason to pretend the provider does not
	// exist.
	if cfg.ImageBaseURL != "" {
		r.clients[ProviderMFlux] = NewMFluxClient(
			cfg.ImageBaseURL, cfg.ImageDefaultModel, cfg.ImageJWTSecret, cfg.ImageTimeout,
		)
	}

	// Gemini sits in front of the workstation when a key is set. Unqualified
	// requests (the Image Generator agent, generate_image) try it first;
	// Generate falls back to mflux if the hosted call fails.
	if cfg.GeminiAPIKey != "" {
		r.clients[ProviderGemini] = NewGeminiClient(cfg.GeminiBaseURL, cfg.GeminiAPIKey, cfg.ImageGeminiModel)
	}

	// OpenAI images ride on the same key as OpenAI chat — one credential, one
	// place to rotate it.
	if cfg.OpenAIAPIKey != "" {
		r.clients[ProviderOpenAI] = NewOpenAIClient(cfg.OpenAIBaseURL, cfg.OpenAIAPIKey, cfg.ImageOpenAIModel)
	}

	// FLUX registers when its host's key and a model are both set; the model
	// has no default in code.
	fluxKey := cfg.BFLAPIKey
	if strings.EqualFold(cfg.FluxHost, FluxHostFal) {
		fluxKey = cfg.FalKey
	}
	if fluxKey != "" && cfg.FluxModel != "" {
		r.clients[ProviderFlux] = NewFluxClient(cfg.FluxHost, cfg.FluxBaseURL, fluxKey, cfg.FluxModel)
	}

	// Claude draws diagrams and flat covers as vector shapes it describes in
	// JSON, rendered here. Same key as Claude chat; only used when chosen, as it
	// is not in the default fallback order.
	if cfg.ClaudeAPIKey != "" {
		base := strings.TrimSuffix(strings.TrimRight(cfg.ClaudeBaseURL, "/"), "/v1")
		r.clients[ProviderClaude] = NewClaudeDrawClient(
			llmbench.Lazy(llm.NewClaudeClient(base, cfg.ClaudeAPIKey, cfg.ClaudeDefaultModel)),
			cfg.ClaudeDefaultModel, cfg.ClaudeModels)
	}

	// Claude-directed art: Claude writes the prompt and a hosted image model
	// paints it, so the result is a generated picture, not a drawing. It needs
	// Claude and at least one renderer; like Claude drawings it is only used
	// when chosen.
	if cfg.ClaudeAPIKey != "" {
		var renderers []Client
		for _, name := range cfg.ImageClaudeArtRenderers {
			if rc, ok := r.clients[strings.TrimSpace(name)]; ok && name != ProviderClaude {
				renderers = append(renderers, rc)
			}
		}
		if len(renderers) > 0 {
			base := strings.TrimSuffix(strings.TrimRight(cfg.ClaudeBaseURL, "/"), "/v1")
			r.clients[ProviderClaudeArt] = NewClaudeArtClient(
				llmbench.Lazy(llm.NewClaudeClient(base, cfg.ClaudeAPIKey, cfg.ClaudeDefaultModel)),
				cfg.ClaudeDefaultModel, cfg.ClaudeModels, renderers)
		}
	}

	// Midjourney is opt-in and only against a bridge the operator named.
	if cfg.MidjourneyEnabled && cfg.MidjourneyAPIURL != "" {
		r.clients[ProviderMidjourney] = NewMidjourneyClient(
			cfg.MidjourneyAPIURL, cfg.MidjourneyAPIKey, cfg.MidjourneyModel, cfg.ImageTimeout)
	}
	r.fallbackOrder = cfg.ImageFallbackOrder
	r.statuses = buildStatuses(cfg, r.clients)

	// A default naming a provider that did not register would make every
	// unqualified request fail. Falling back to whichever provider does exist
	// keeps a partly-configured environment working.
	if _, ok := r.clients[r.defaultProvider]; !ok {
		r.defaultProvider = ""
		for _, name := range []string{ProviderGemini, ProviderMFlux, ProviderOpenAI} {
			if _, ok := r.clients[name]; ok {
				r.defaultProvider = name
				break
			}
		}
	} else if r.defaultProvider == ProviderMFlux {
		// IMAGE_PROVIDER still defaults to mflux in config and Helm. When
		// Gemini is configured, put it in front so the picker and the agent
		// agree on what "platform default" means.
		if _, ok := r.clients[ProviderGemini]; ok {
			r.defaultProvider = ProviderGemini
		}
	}

	return r
}

// WithLogger attaches a logger so a Gemini failure that falls back to the
// workstation is visible. Without this, a bad key looks like "mflux worked".
func (r *Router) WithLogger(logger *zap.Logger) *Router {
	if r != nil {
		r.logger = logger
	}
	return r
}

// NewTestRouter builds a Router over explicit clients, for tests.
func NewTestRouter(defaultProvider string, clients map[string]Client) *Router {
	return &Router{clients: clients, defaultProvider: defaultProvider}
}

// Enabled reports whether any provider is configured. Callers use it to leave
// image generation out of a run entirely rather than failing a step over it.
func (r *Router) Enabled() bool { return r != nil && len(r.clients) > 0 }

// DefaultProvider names the provider used when a request does not choose one.
func (r *Router) DefaultProvider() string {
	if r == nil {
		return ""
	}
	return r.defaultProvider
}

// For returns the client for provider, falling back to the default when the
// name is empty or unknown.
//
// Unknown falls back rather than failing because the name usually comes from a
// stored agent setting: a provider that was configured when the agent was
// created and has since been removed should not permanently break that agent.
func (r *Router) For(provider string) (Client, error) {
	if r == nil || len(r.clients) == 0 {
		return nil, fmt.Errorf("imagegen: no image provider is configured (set GEMINI_API_KEY, IMAGE_BASE_URL or OPENAI_API_KEY)")
	}
	if c, ok := r.clients[provider]; ok {
		return c, nil
	}
	if c, ok := r.clients[r.defaultProvider]; ok {
		return c, nil
	}
	return nil, fmt.Errorf("imagegen: no image provider named %q and no usable default", provider)
}

// Generate produces an image with the named provider.
//
// When Gemini is configured, an unqualified request or an explicit Gemini
// request tries Gemini first and falls back to the workstation (mflux) if
// that call fails. A cancelled context does not fall back — the caller has
// already given up. An explicit mflux or openai choice is honoured as-is,
// as is a request that names a workstation model such as z-image-turbo.
func (r *Router) generateOnce(ctx context.Context, provider string, req GenerateRequest) (*GenerateResponse, error) {
	if r.preferGemini(provider, req.Model) {
		resp, err := r.clients[ProviderGemini].Generate(ctx, req)
		if err == nil {
			return resp, nil
		}
		if ctx.Err() != nil {
			return nil, err
		}
		if fb := r.workstationFallback(); fb != nil && clientLetters(fb, req.Text) {
			if r.logger != nil {
				r.logger.Warn("gemini image generation failed; falling back to workstation",
					zap.Error(err), zap.String("fallback", fb.Provider()))
			}
			fbReq := req
			if isGeminiImageModel(fbReq.Model) {
				// mflux does not know Gemini model names; empty means its default.
				fbReq.Model = ""
			}
			resp, fbErr := fb.Generate(ctx, fbReq)
			if fbErr == nil {
				return resp, nil
			}
			return nil, fmt.Errorf("imagegen: gemini failed (%v); %s fallback failed: %w", err, fb.Provider(), fbErr)
		}
		return nil, err
	}

	if provider == "" && req.Model != "" && !isGeminiImageModel(req.Model) {
		if c, ok := r.clients[ProviderMFlux]; ok {
			return c.Generate(ctx, req)
		}
	}

	c, err := r.For(provider)
	if err != nil {
		return nil, err
	}
	// A request that named no provider goes to the default. When the default
	// cannot letter what the request needs, it is not asked: with Claude
	// registered (it letters) and mflux the default, a cover's labels went to
	// ERNIE, which misspells them and takes minutes. Generate then walks the
	// fallback order for a provider that letters.
	if _, named := r.clients[provider]; !named && req.Model == "" && !clientLetters(c, req.Text) {
		return nil, fmt.Errorf("imagegen: the default image provider (%s) cannot letter this picture's labels", c.Provider())
	}
	return c.Generate(ctx, req)
}

// Generate produces an image with the named provider, then walks the fallback
// order when that fails or is rate limited. A safety-filter rejection is
// retried once on the same provider with a simplified prompt before moving on.
// A cancelled context stops everything: the caller has given up.
func (r *Router) Generate(ctx context.Context, provider string, req GenerateRequest) (*GenerateResponse, error) {
	if r == nil || len(r.clients) == 0 {
		return nil, fmt.Errorf("imagegen: no image provider is configured (set GEMINI_API_KEY, IMAGE_BASE_URL, OPENAI_API_KEY or BFL_API_KEY)")
	}
	resp, err := r.withSimplifiedRetry(ctx, req, func(q GenerateRequest) (*GenerateResponse, error) {
		return r.generateOnce(ctx, provider, q)
	})
	if err == nil || ctx.Err() != nil {
		return resp, err
	}

	tried := map[string]bool{}
	if c, e := r.For(provider); e == nil {
		tried[c.Provider()] = true
	}
	if r.preferGemini(provider, req.Model) {
		tried[ProviderGemini], tried[ProviderMFlux] = true, true
	}
	skip := skipFrom(ctx)
	for _, name := range r.fallbackOrder {
		c, ok := r.clients[name]
		if !ok || tried[name] || !clientLetters(c, req.Text) || skip(name) {
			continue
		}
		tried[name] = true
		fb := req
		fb.Model = "" // a model id belongs to the provider it was chosen for
		if r.logger != nil {
			r.logger.Warn("image provider failed; trying the next in the fallback order",
				zap.Error(err), zap.String("next", name))
		}
		resp, ferr := r.withSimplifiedRetry(ctx, fb, func(q GenerateRequest) (*GenerateResponse, error) {
			return c.Generate(ctx, q)
		})
		if ferr == nil {
			return resp, nil
		}
		if ctx.Err() != nil {
			return nil, ferr
		}
		err = fmt.Errorf("%w; %s also failed: %v", err, name, ferr)
	}
	if IsModerated(err) {
		return nil, fmt.Errorf("the image provider declined this prompt, even simplified; try rewording the title or summary (%w)", err)
	}
	return nil, err
}

// withSimplifiedRetry calls do, and if the provider's safety filter rejects
// the prompt, calls it once more with a simplified, family-friendly prompt.
func (r *Router) withSimplifiedRetry(ctx context.Context, req GenerateRequest, do func(GenerateRequest) (*GenerateResponse, error)) (*GenerateResponse, error) {
	resp, err := do(req)
	if err == nil || !IsModerated(err) || ctx.Err() != nil {
		return resp, err
	}
	if r.logger != nil {
		r.logger.Warn("image prompt rejected by a safety filter; retrying simplified", zap.Error(err))
	}
	simple := req
	simple.Prompt = SimplifyPrompt(req.Prompt)
	simple.NegativePrompt = ""
	return do(simple)
}

// SimplifyPrompt reduces a prompt that a safety filter rejected to its first
// sentences, framed as a neutral illustration. Filters most often trip on a
// detail deep in a long, specific prompt rather than on the subject.
func SimplifyPrompt(p string) string {
	p = strings.Join(strings.Fields(p), " ")
	const max = 240
	if len(p) > max {
		p = p[:max]
		if i := strings.LastIndexAny(p, ".!?"); i > 40 {
			p = p[:i+1]
		} else if i := strings.LastIndex(p, " "); i > 0 {
			p = p[:i]
		}
	}
	return "A calm, abstract, family-friendly illustration with no people and no text, inspired by: " + p
}

// preferGemini reports whether this request should try the hosted Gemini
// model before the workstation.
func (r *Router) preferGemini(provider, model string) bool {
	if r == nil {
		return false
	}
	if _, ok := r.clients[ProviderGemini]; !ok {
		return false
	}
	switch provider {
	case ProviderGemini, "":
		return model == "" || isGeminiImageModel(model)
	default:
		return false
	}
}

// workstationFallback is the current local path — images.workstation / mflux.
func (r *Router) workstationFallback() Client {
	if r == nil {
		return nil
	}
	if c, ok := r.clients[ProviderMFlux]; ok {
		return c
	}
	return nil
}

// CanLetter reports whether some configured provider letters need's text
// with the model it uses by default.
func (r *Router) CanLetter(need TextNeed) bool {
	if r == nil {
		return false
	}
	for _, c := range r.clients {
		if clientLetters(c, need) {
			return true
		}
	}
	return false
}

// clientLetters reports whether c's default model letters need's text.
func clientLetters(c Client, need TextNeed) bool {
	if l, ok := c.(interface{ Letters(TextNeed) bool }); ok {
		return l.Letters(need)
	}
	model := ""
	if d, ok := c.(interface{ DefaultModel() string }); ok {
		model = d.DefaultModel()
	}
	return Letters(c.Provider(), model, need)
}

// Providers lists the registered provider names, in a stable order.
func (r *Router) Providers() []string {
	if r == nil {
		return nil
	}
	out := make([]string, 0, len(r.clients))
	for name := range r.clients {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// modelCacheTTL is how long a discovered model list is trusted. Long enough
// that opening a picker is instant, short enough that a model downloaded on the
// workstation shows up without a restart.
const modelCacheTTL = 5 * time.Minute

type cachedModels struct {
	models  []ModelInfo
	fetched time.Time
}

type modelCache struct {
	mu sync.Mutex
	by map[string]cachedModels
}

// listModelsTimeout bounds one provider's model discovery. The clients' own
// timeouts are sized for drawing (up to 30 minutes on the workstation), far
// longer than anyone waits for a dropdown.
var listModelsTimeout = 15 * time.Second

func (m *modelCache) get(provider string) ([]ModelInfo, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.by[provider]
	if !ok || time.Since(entry.fetched) > modelCacheTTL {
		return nil, false
	}
	return entry.models, true
}

// last returns the last list a provider answered with, however old.
func (m *modelCache) last(provider string) ([]ModelInfo, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.by[provider]
	return entry.models, ok
}

func (m *modelCache) put(provider string, models []ModelInfo) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.by == nil {
		m.by = make(map[string]cachedModels)
	}
	m.by[provider] = cachedModels{models: models, fetched: time.Now()}
}

// ListModels reports every model every registered provider can run. See
// Discover, which also says why a provider's list is missing.
func (r *Router) ListModels(ctx context.Context) []ModelInfo {
	models, _ := r.Discover(ctx)
	return models
}

// Discover reports every model every registered provider can run, and for a
// provider whose list could not be read, why (keyed by provider).
//
// Providers are asked in parallel, each bounded by listModelsTimeout. One that
// fails or is slow answers with the last list it gave, so a busy workstation
// does not drop its models from every picker; one that has never answered
// offers its configured default model (marked Unlisted), so every registered
// provider can still be chosen. The call itself never fails: with the
// workstation asleep, the honest answer is "here is what the hosted provider
// can do", not an error page where the picker should be.
func (r *Router) Discover(ctx context.Context) ([]ModelInfo, map[string]string) {
	if r == nil {
		return nil, nil
	}

	names := r.Providers()
	lists := make([][]ModelInfo, len(names))
	errs := make([]error, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		if cached, ok := r.cache.get(name); ok {
			lists[i] = cached
			continue
		}
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			lctx, cancel := context.WithTimeout(ctx, listModelsTimeout)
			defer cancel()
			models, err := r.clients[name].ListModels(lctx)
			if err != nil {
				// Not refreshed, so the next open retries; meanwhile the last
				// list stands in.
				errs[i] = err
				lists[i], _ = r.cache.last(name)
				return
			}
			r.cache.put(name, models)
			lists[i] = models
		}(i, name)
	}
	wg.Wait()

	var out []ModelInfo
	var problems map[string]string
	for i, l := range lists {
		if errs[i] != nil {
			if problems == nil {
				problems = make(map[string]string)
			}
			problems[names[i]] = truncateErr(errs[i].Error())
			if len(l) == 0 {
				l = defaultModelOf(names[i], r.clients[names[i]])
			}
		}
		out = append(out, l...)
	}
	return out, problems
}

// defaultModelOf is a provider's configured default model as a list entry,
// or nothing when it has none.
func defaultModelOf(provider string, c Client) []ModelInfo {
	d, ok := c.(interface{ DefaultModel() string })
	if !ok || strings.TrimSpace(d.DefaultModel()) == "" {
		return nil
	}
	return []ModelInfo{{Name: d.DefaultModel(), Provider: provider, Available: true, Unlisted: true}}
}

// truncateErr keeps a discovery error short enough to show in a dropdown.
func truncateErr(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 240 {
		return string(r[:240]) + "…"
	}
	return s
}

// Warm fetches every provider's model list into the cache.
//
// Called at startup so the first person to open the picker does not pay for
// discovery. Failures are ignored by design — this is an optimisation, and a
// workstation that is asleep at boot must not hold up the server.
func (r *Router) Warm(ctx context.Context) {
	if r == nil {
		return
	}
	r.ListModels(ctx)
}

// ProviderStatus is one card on the "Built-in providers" page.
type ProviderStatus struct {
	Provider string `json:"provider"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`   // always "image"
	Status   string `json:"status"` // available | not_configured | disabled
	Model    string `json:"model,omitempty"`
	Host     string `json:"host,omitempty"`
	Warning  string `json:"warning,omitempty"`
	Default  bool   `json:"default"`
	Hint     string `json:"hint,omitempty"`
}

const (
	StatusAvailable     = "available"
	StatusNotConfigured = "not_configured"
	StatusDisabled      = "disabled"
)

func buildStatuses(cfg *config.Config, clients map[string]Client) []ProviderStatus {
	st := func(name, label, model, hint string) ProviderStatus {
		s := ProviderStatus{Provider: name, Label: label, Kind: "image", Status: StatusNotConfigured, Model: model, Hint: hint}
		if _, ok := clients[name]; ok {
			s.Status = StatusAvailable
		}
		return s
	}
	gem := st(ProviderGemini, "Nano Banana (Google Gemini)", cfg.ImageGeminiModel, "Set GEMINI_API_KEY")
	flux := st(ProviderFlux, "FLUX", cfg.FluxModel, "Set BFL_API_KEY (or FAL_KEY with FLUX_HOST=fal) and FLUX_MODEL")
	flux.Host = strings.ToLower(cfg.FluxHost)
	mj := st(ProviderMidjourney, "Midjourney (unofficial)", cfg.MidjourneyModel, "Set MIDJOURNEY_ENABLED=true and MIDJOURNEY_API_URL")
	mj.Warning = MidjourneyWarning
	if !cfg.MidjourneyEnabled {
		mj.Status = StatusDisabled
	}
	return []ProviderStatus{
		gem, flux, mj,
		st(ProviderOpenAI, "OpenAI Images", cfg.ImageOpenAIModel, "Set OPENAI_API_KEY"),
		st(ProviderMFlux, "Workstation (mflux)", cfg.ImageDefaultModel, "Set IMAGE_BASE_URL"),
		st(ProviderClaude, "Claude (vector drawings)", cfg.ClaudeDefaultModel, "Set CLAUDE_API_KEY"),
		st(ProviderClaudeArt, "Claude (AI images)", cfg.ClaudeDefaultModel,
			"Set CLAUDE_API_KEY and one of IMAGE_CLAUDE_ART_RENDERERS (Gemini, OpenAI or FLUX)"),
	}
}

// Statuses reports every image provider, configured or not, for the UI.
func (r *Router) Statuses() []ProviderStatus {
	if r == nil {
		return nil
	}
	out := make([]ProviderStatus, len(r.statuses))
	copy(out, r.statuses)
	for i := range out {
		out[i].Default = out[i].Provider == r.defaultProvider
	}
	return out
}

// FallbackOrder returns the configured fallback chain.
func (r *Router) FallbackOrder() []string {
	if r == nil {
		return nil
	}
	return append([]string(nil), r.fallbackOrder...)
}

// KeyedClient builds a client for provider that runs on apiKey (an org's own
// key) with the server's model settings. Its calls never fall back to the
// server's key or to another provider. Claude AI images paint with the
// server's renderers: only the Claude half runs on the org's key.
func (r *Router) KeyedClient(provider, apiKey string) (Client, error) {
	if r == nil || r.cfg == nil {
		return nil, fmt.Errorf("imagegen: no image configuration")
	}
	cfg := r.cfg
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("imagegen: no API key")
	}
	// An org's Claude key is an Anthropic key: it always talks to Anthropic,
	// whatever the server's own Claude endpoint is (Bedrock on prod), with the
	// server's default model unless that is a Bedrock id.
	claudeModel := cfg.ClaudeDefaultModel
	if strings.Contains(claudeModel, "anthropic.") {
		claudeModel = ""
	}
	switch provider {
	case ProviderGemini:
		return NewGeminiClient(cfg.GeminiBaseURL, apiKey, cfg.ImageGeminiModel), nil
	case ProviderOpenAI:
		return NewOpenAIClient(cfg.OpenAIBaseURL, apiKey, cfg.ImageOpenAIModel), nil
	case ProviderFlux:
		if cfg.FluxModel == "" {
			return nil, fmt.Errorf("imagegen: FLUX has no model configured on this server")
		}
		return NewFluxClient(FluxHostBFL, "", apiKey, cfg.FluxModel), nil
	case ProviderClaude:
		return NewClaudeDrawClient(customerKey(llmbench.Lazy(llm.NewClaudeClient("", apiKey, claudeModel))), claudeModel, nil), nil
	case ProviderClaudeArt:
		// Its renderers need keys of their own: build it with ClaudeArt.
		return nil, fmt.Errorf("imagegen: Claude AI images are built per call (ClaudeArt)")
	}
	return nil, fmt.Errorf("imagegen: %s does not take an organization key", provider)
}

type skipKey struct{}

// WithFallbackSkip makes Generate's fallback pass over the providers skip
// names: an org's own-key providers, which must never run on the server's key.
func WithFallbackSkip(ctx context.Context, skip func(provider string) bool) context.Context {
	return context.WithValue(ctx, skipKey{}, skip)
}

func skipFrom(ctx context.Context) func(string) bool {
	if f, ok := ctx.Value(skipKey{}).(func(string) bool); ok && f != nil {
		return f
	}
	return func(string) bool { return false }
}

// ClaudeArtRenderers names the providers that paint Claude-directed art, in
// order. Empty when Claude-directed art is not configured.
func (r *Router) ClaudeArtRenderers() []string {
	art, ok := r.clients[ProviderClaudeArt].(*ClaudeArtClient)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(art.renderers))
	for _, c := range art.renderers {
		out = append(out, c.Provider())
	}
	return out
}

// ClaudeArt builds Claude-directed art for one call: director writes the
// prompt (nil: the server's Claude) and renderers paint it. The caller picks
// each renderer's key, so a call never paints on a key it may not use.
func (r *Router) ClaudeArt(director llm.Client, directorModel string, renderers []Client) (Client, error) {
	art, ok := r.clients[ProviderClaudeArt].(*ClaudeArtClient)
	if !ok {
		return nil, fmt.Errorf("imagegen: Claude AI images are not configured on this server")
	}
	if len(renderers) == 0 {
		return nil, fmt.Errorf("imagegen: no image model this organization may use can paint Claude's prompt")
	}
	if director == nil {
		return NewClaudeArtClient(art.gen, art.defaultModel, art.models, renderers), nil
	}
	return NewClaudeArtClient(director, directorModel, nil, renderers), nil
}

// OrgClaudeModel is the Claude model an org's own Anthropic key directs with:
// the server's default, unless that is a Bedrock id ("" = the client's own).
func (r *Router) OrgClaudeModel() string {
	if r == nil || r.cfg == nil || strings.Contains(r.cfg.ClaudeDefaultModel, "anthropic.") {
		return ""
	}
	return r.cfg.ClaudeDefaultModel
}

// Client is the server's client for provider, if it has one.
func (r *Router) Client(provider string) (Client, bool) {
	if r == nil {
		return nil, false
	}
	c, ok := r.clients[provider]
	return c, ok
}

// customerKey marks a client's calls as paid with the org's own key, so the
// usage dashboard does not count them as platform spend.
func customerKey(c llm.Client) llm.Client { return &keySourced{Client: c, source: "customer"} }

type keySourced struct {
	llm.Client
	source string
}

func (c *keySourced) Generate(ctx context.Context, req llm.GenerateRequest) (*llm.GenerateResponse, error) {
	return c.Client.Generate(llm.WithKeySource(ctx, c.source), req)
}

// Planned names the provider and model a request naming provider and model
// would be drawn with now, before any fallback: what an agent's page shows
// as its image model.
func (r *Router) Planned(provider, model string) (string, string) {
	if r == nil || len(r.clients) == 0 {
		return "", ""
	}
	if r.preferGemini(provider, model) {
		provider = ProviderGemini
	}
	c, err := r.For(provider)
	if err != nil {
		return "", ""
	}
	if model == "" {
		if d, ok := c.(interface{ DefaultModel() string }); ok {
			model = d.DefaultModel()
		}
	}
	return c.Provider(), model
}
