package llm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jobshout/server/internal/config"
)

// choiceClient answers with a fixed result and records the model asked.
type choiceClient struct {
	name   string
	err    error
	calls  atomic.Int32
	models []string
}

func (c *choiceClient) Generate(_ context.Context, req GenerateRequest) (*GenerateResponse, error) {
	c.calls.Add(1)
	c.models = append(c.models, req.Model)
	if c.err != nil {
		return nil, c.err
	}
	return &GenerateResponse{Content: "ok", Model: req.Model}, nil
}
func (c *choiceClient) ProviderName() string { return c.name }

func TestOpenAIErrorsAreClassified(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":"insufficient_quota","message":"You exceeded your current quota"}}`))
	}))
	defer srv.Close()
	_, err := NewOpenAICompatibleClient("grok", srv.URL, "k", "grok-x").Generate(context.Background(),
		GenerateRequest{Messages: []Message{{Role: RoleUser, Content: "hi"}}})
	var pe *ProviderError
	if !errors.As(err, &pe) || pe.Provider != "grok" || pe.Status != 429 || !errors.Is(err, ErrProviderRateLimited) {
		t.Fatalf("want a classified 429 from grok, got %v", err)
	}
	if !pe.QuotaExhausted() || pe.RetryAfter.Seconds() != 3 {
		t.Fatalf("quota/retry-after not read: %+v", pe)
	}
}

func TestRetryRateLimitedOnce(t *testing.T) {
	limited := &ProviderError{Provider: "claude", Kind: ErrProviderRateLimited, Status: 429, RetryAfter: 1}
	n := 0
	_, err := RetryRateLimitedOnce(context.Background(), func() (*GenerateResponse, error) {
		n++
		if n == 1 {
			return nil, limited
		}
		return &GenerateResponse{Content: "ok"}, nil
	})
	if err != nil || n != 2 {
		t.Fatalf("a passing rate limit should be retried once: n=%d err=%v", n, err)
	}

	n = 0
	_, err = RetryRateLimitedOnce(context.Background(), func() (*GenerateResponse, error) { n++; return nil, limited })
	if err == nil || n != 2 {
		t.Fatalf("retried more than once: n=%d", n)
	}

	for name, e := range map[string]error{
		"quota":       &ProviderError{Kind: ErrProviderRateLimited, Status: 429, Message: "insufficient_quota"},
		"auth":        &ProviderError{Kind: ErrProviderAuth, Status: 401},
		"retried":     &ProviderError{Kind: ErrProviderRateLimited, Status: 429, retried: true},
		"plain error": errors.New("boom"),
	} {
		n = 0
		_, _ = RetryRateLimitedOnce(context.Background(), func() (*GenerateResponse, error) { n++; return nil, e })
		if n != 1 {
			t.Errorf("%s was retried", name)
		}
	}
}

func TestChatTurnOnChosenModel(t *testing.T) {
	ollama := &choiceClient{name: "ollama"}
	claude := &choiceClient{name: "claude"}
	r := &Router{clients: map[string]Client{"ollama": ollama, "claude": claude}, keyless: map[string]bool{}}
	chat := NewChatClient(ollama, "qwen3-coder:30b", "qwen3:8b", nil).WithRouter(r)

	// No choice: the chat's own client.
	if got := chat.ForTurn(context.Background()); got != Client(chat) {
		t.Fatal("a turn without a choice left the chat client")
	}

	ctx := WithChatModel(context.Background(), "Claude", "claude-sonnet-5-5")
	c := chat.ForTurn(ctx)
	if c.ProviderName() != "claude" || c.(ModelNamed).ModelName() != "claude-sonnet-5-5" {
		t.Fatalf("chosen client: %s %v", c.ProviderName(), c)
	}
	if _, err := c.Generate(ctx, GenerateRequest{}); err != nil || claude.models[0] != "claude-sonnet-5-5" || ollama.calls.Load() != 0 {
		t.Fatalf("chosen model not used: %v %v", claude.models, err)
	}

	// A failure is the user's to see: no fallback, and marked so.
	claude.err = &ProviderError{Provider: "claude", Kind: ErrProviderRateLimited, Status: 429}
	_, err := c.Generate(ctx, GenerateRequest{})
	if !IsNoFallback(err) || ollama.calls.Load() != 0 {
		t.Fatalf("chosen model fell back: %v", err)
	}

	// A provider this server does not have fails as not configured.
	_, err = chat.ForTurn(WithChatModel(context.Background(), "mistral", "m")).Generate(ctx, GenerateRequest{})
	if !errors.Is(err, ErrProviderNotConfigured) {
		t.Fatalf("unknown provider: %v", err)
	}
}

func TestGrokListedWithoutAPlatformKey(t *testing.T) {
	r := NewRouter(&config.Config{GrokModels: []string{"grok-a", "grok-b"}, GrokDefaultModel: "grok-a"})
	if _, err := r.For("grok"); err != nil {
		t.Fatalf("grok not registered: %v", err)
	}
	if r.HasPlatformKey("grok") {
		t.Fatal("grok reported a platform key it does not have")
	}
	_, err := r.clients["grok"].Generate(context.Background(), GenerateRequest{})
	if !errors.Is(err, ErrProviderNotConfigured) {
		t.Fatalf("a keyless grok call should be not configured: %v", err)
	}
	var names []string
	for _, m := range r.staticModels("grok") {
		names = append(names, m.Name)
	}
	if !strings.Contains(strings.Join(names, ","), "grok-b") {
		t.Fatalf("grok models: %v", names)
	}

	r = NewRouter(&config.Config{GrokAPIKey: "k", GrokDefaultModel: "grok-a"})
	if !r.HasPlatformKey("grok") {
		t.Fatal("grok with a key has no platform key")
	}
	if !r.HasPlatformKey("ollama") {
		t.Fatal("ollama should always run here")
	}
}
