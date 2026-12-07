package llm

import (
	"context"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/jobshout/server/internal/config"
)

// chatFallbackReserve is the slice of the turn budget withheld from the primary
// model so the fallback still has time to answer. A hung primary otherwise eats
// the whole deadline and the fallback fails on an already-expired context,
// which is how a chat turn ends with no reply at all.
const chatFallbackReserve = 2 * time.Minute

// ChatFallbackClient pins GenerateRequest.Model to the chat primary and
// retries once on the Ollama fallback when the primary fails or returns empty.
type ChatFallbackClient struct {
	inner    Client
	primary  string
	fallback string
	logger   *zap.Logger
	// router serves a turn whose model was chosen (WithChatModel).
	router *Router
}

// ForTurn is the client a chat turn under ctx runs on: the model the user
// chose (WithChatModel), through the router's access-checked clients, with no
// fallback to another model; otherwise c itself.
func (c *ChatFallbackClient) ForTurn(ctx context.Context) Client {
	chosen, ok := ChatModelFrom(ctx)
	if !ok || c.router == nil {
		return c
	}
	client, err := c.router.For(chosen.Provider)
	if err != nil {
		return pinnedModel{Client: keylessClient{name: chosen.Provider, model: chosen.Model}, model: chosen.Model}
	}
	return pinnedModel{Client: client, model: chosen.Model}
}

// pinnedModel runs every call on one model; a failure is never retried on
// another.
type pinnedModel struct {
	Client
	model string
}

func (p pinnedModel) Generate(ctx context.Context, req GenerateRequest) (*GenerateResponse, error) {
	if p.model != "" {
		req.Model = p.model
	}
	resp, err := p.Client.Generate(ctx, req)
	return resp, NoFallback(err)
}

func (p pinnedModel) ModelName() string {
	if p.model != "" {
		return p.model
	}
	if n, ok := p.Client.(ModelNamed); ok {
		return n.ModelName()
	}
	return ""
}

func (p pinnedModel) SupportsTools() bool {
	tc, ok := p.Client.(ToolCapableClient)
	return ok && tc.SupportsTools()
}

// WithRouter lets a chat turn run on a model the user chose (WithChatModel),
// through router's clients and so through the access check.
func (c *ChatFallbackClient) WithRouter(r *Router) *ChatFallbackClient {
	c.router = r
	return c
}

// NewChatInner builds the unwrapped chat generate client. For Ollama this is a
// dedicated client whose DefaultModel is CHAT_MODEL (not the worker default).
// Hosted providers reuse the router default; ChatFallbackClient still sets Model.
func NewChatInner(cfg *config.Config, router *Router) Client {
	primary := SanitizeChatModel(cfg.ChatModel)
	numCtx := cfg.ChatNumCtx
	if numCtx <= 0 {
		numCtx = config.DefaultChatNumCtx
	}
	switch strings.ToLower(strings.TrimSpace(cfg.LLMProvider)) {
	case "openai", "claude":
		if router != nil {
			return router.Default()
		}
	}
	return NewOllamaClientWithAuth(cfg.OllamaBaseURL, primary, cfg.OllamaJWTSecret, cfg.OllamaTimeout).
		WithNumCtx(numCtx)
}

// NewChatClient wraps inner with primary/fallback model routing.
func NewChatClient(inner Client, primary, fallback string, logger *zap.Logger) *ChatFallbackClient {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &ChatFallbackClient{
		inner:    inner,
		primary:  SanitizeChatModel(primary),
		fallback: SanitizeChatFallback(fallback),
		logger:   logger,
	}
}

func (c *ChatFallbackClient) ProviderName() string {
	if c.inner == nil {
		return "chat"
	}
	return c.inner.ProviderName()
}

// ModelName is the model this client pins requests to before any fallback.
func (c *ChatFallbackClient) ModelName() string {
	return c.primary
}

func (c *ChatFallbackClient) SupportsTools() bool {
	tc, ok := c.inner.(ToolCapableClient)
	return ok && tc.SupportsTools()
}

func (c *ChatFallbackClient) Generate(ctx context.Context, req GenerateRequest) (*GenerateResponse, error) {
	req.Model = c.primary
	primaryCtx, releasePrimary := c.budgetPrimary(ctx)
	resp, err := c.inner.Generate(primaryCtx, req)
	releasePrimary()
	if !shouldFallback(resp, err) {
		return resp, err
	}
	if c.inner == nil || c.inner.ProviderName() != "ollama" {
		return resp, err
	}
	if c.fallback == "" || c.fallback == c.primary || forbiddenChatModel(c.fallback) {
		return resp, err
	}
	c.logger.Info("chatagent: falling back to " + c.fallback)
	req.Model = c.fallback
	return c.inner.Generate(ctx, req)
}

// budgetPrimary caps the primary call short of the caller's deadline so the
// reserve is left for the fallback. It only trims when there is enough budget
// to be worth splitting; otherwise the primary gets everything, as before.
func (c *ChatFallbackClient) budgetPrimary(ctx context.Context) (context.Context, context.CancelFunc) {
	if !c.canFallBack() {
		return ctx, func() {}
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return ctx, func() {}
	}
	remaining := time.Until(deadline)
	if remaining <= 2*chatFallbackReserve {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, remaining-chatFallbackReserve)
}

// canFallBack reports whether a fallback attempt is even possible, so the
// primary keeps the full budget when there is nothing to reserve it for.
func (c *ChatFallbackClient) canFallBack() bool {
	if c.inner == nil || c.inner.ProviderName() != "ollama" {
		return false
	}
	return c.fallback != "" && c.fallback != c.primary && !forbiddenChatModel(c.fallback)
}

func shouldFallback(resp *GenerateResponse, err error) bool {
	if err != nil {
		// A refused call (no access) is not retried on another model.
		return !IsNoFallback(err)
	}
	if resp == nil {
		return true
	}
	if len(resp.ToolCalls) > 0 {
		return false
	}
	return strings.TrimSpace(resp.Content) == ""
}

// SanitizeChatModel replaces empty or forbidden chat model names with the
// tool-capable default. llama3:latest is never a chat primary.
func SanitizeChatModel(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || forbiddenChatModel(name) {
		return config.DefaultChatModel
	}
	return name
}

// SanitizeChatFallback replaces empty or forbidden fallback names.
func SanitizeChatFallback(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || forbiddenChatModel(name) {
		return config.DefaultChatModelFallback
	}
	return name
}

func forbiddenChatModel(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	base, _, _ := strings.Cut(n, ":")
	switch base {
	case "llama3", "minicpm-v", "muse-glimmer":
		return true
	}
	return false
}
