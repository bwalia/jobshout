package llm

import (
	"context"
	"net/http"
	"testing"

	"go.uber.org/zap"
)

// staleModelClient refuses one model as unknown and answers any other.
type staleModelClient struct {
	choiceClient
	unknown string
	status  int
	message string
}

func (c *staleModelClient) Generate(ctx context.Context, req GenerateRequest) (*GenerateResponse, error) {
	c.calls.Add(1)
	c.models = append(c.models, req.Model)
	if req.Model == c.unknown {
		return nil, &ProviderError{Provider: c.name, Kind: kindForStatus(c.status), Status: c.status, Message: c.message}
	}
	return &GenerateResponse{Content: "ok", Model: req.Model}, nil
}

const bedrockID = "eu.anthropic.claude-haiku-4-5-20251001-v1:0"

func staleRouter(c Client, defaults map[string]string) *Router {
	r := NewTestRouter("claude", map[string]Client{"claude": c})
	r.defaultModels = defaults
	r.logger = zap.NewNop()
	return r
}

func TestRoutedRetriesUnknownModelOnDefault(t *testing.T) {
	c := &staleModelClient{choiceClient: choiceClient{name: "claude"}, unknown: bedrockID,
		status: http.StatusNotFound, message: "not_found_error: model: " + bedrockID}
	r := staleRouter(c, map[string]string{"claude": "claude-sonnet-5-5"})

	resp, err := r.Routed("claude").Generate(context.Background(), GenerateRequest{Model: bedrockID})
	if err != nil || resp.Content != "ok" {
		t.Fatalf("want the retry on the default model to succeed, got %v, %v", resp, err)
	}
	if got := c.models; len(got) != 2 || got[0] != bedrockID || got[1] != "" {
		t.Fatalf("want the saved model then the client default, got %q", got)
	}
}

func TestForWithFallbackRetriesUnknownModelOnDefault(t *testing.T) {
	c := &staleModelClient{choiceClient: choiceClient{name: "claude"}, unknown: "gone",
		status: http.StatusNotFound, message: "The model `gone` does not exist"}
	r := staleRouter(c, nil)
	r.ollamaFallback = true // wrap in fallbackClient
	r.clients["ollama"] = namedClient{"ollama"}

	cl, err := r.ForWithFallback("claude")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Generate(context.Background(), GenerateRequest{Model: "gone"}); err != nil {
		t.Fatalf("want a retry on the default model, got %v", err)
	}
	if c.calls.Load() != 2 {
		t.Fatalf("want 2 calls, got %d", c.calls.Load())
	}
}

func TestNoRetryWhenDefaultIsTheUnknownModel(t *testing.T) {
	c := &staleModelClient{choiceClient: choiceClient{name: "claude"}, unknown: "claude-sonnet-5-5",
		status: http.StatusNotFound, message: "model: claude-sonnet-5-5"}
	r := staleRouter(c, map[string]string{"claude": "claude-sonnet-5-5"})
	if _, err := r.Routed("claude").Generate(context.Background(), GenerateRequest{Model: "claude-sonnet-5-5"}); err == nil {
		t.Fatal("want the error when the default model is the unknown one")
	}
	if c.calls.Load() != 1 {
		t.Fatalf("want no retry, got %d calls", c.calls.Load())
	}
}

func TestNoRetryForOtherBadRequests(t *testing.T) {
	c := &staleModelClient{choiceClient: choiceClient{name: "claude"}, unknown: "m",
		status: http.StatusBadRequest, message: "max_tokens: must be at most 64000"}
	r := staleRouter(c, map[string]string{"claude": "claude-sonnet-5-5"})
	if _, err := r.Routed("claude").Generate(context.Background(), GenerateRequest{Model: "m"}); err == nil {
		t.Fatal("want the bad request returned")
	}
	if c.calls.Load() != 1 {
		t.Fatalf("a bad request that is not about the model must not retry, got %d calls", c.calls.Load())
	}
}

func TestIsUnknownModel(t *testing.T) {
	cases := []struct {
		status int
		msg    string
		want   bool
	}{
		{404, "not_found_error: model: " + bedrockID, true},
		{404, "The model `gpt-x` does not exist or you do not have access to it.", true},
		{404, "models/gemini-old is not found for API version v1beta", true},
		{400, "model_not_found", true},
		{404, "page not found", false},
		{400, "messages: roles must alternate", false},
		{429, "model is overloaded", false},
	}
	for _, tc := range cases {
		err := &ProviderError{Provider: "p", Kind: kindForStatus(tc.status), Status: tc.status, Message: tc.msg}
		if got := IsUnknownModel(err); got != tc.want {
			t.Errorf("IsUnknownModel(%d %q) = %v, want %v", tc.status, tc.msg, got, tc.want)
		}
	}
}
