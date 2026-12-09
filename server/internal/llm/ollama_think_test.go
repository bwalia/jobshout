package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOllamaGenerate_SendsThinkWhenModelSupportsIt(t *testing.T) {
	srv, captured := ollamaToolServer(t, []string{"completion", "thinking"}, []string{
		`{"message":{"role":"assistant","content":"ok"},"done":true}`,
	})
	defer srv.Close()

	_, err := NewOllamaClient(srv.URL, "qwen3-coder:30b").Generate(context.Background(), GenerateRequest{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
		Think:    true,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if think, _ := (*captured)["think"].(bool); !think {
		t.Errorf("think = %#v, want true for a thinking-capable model", (*captured)["think"])
	}
}

func TestOllamaGenerate_OmitsThinkForNonThinkingModel(t *testing.T) {
	srv, captured := ollamaToolServer(t, []string{"completion"}, []string{
		`{"message":{"role":"assistant","content":"ok"},"done":true}`,
	})
	defer srv.Close()

	_, err := NewOllamaClient(srv.URL, "qwen3-coder:30b").Generate(context.Background(), GenerateRequest{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
		Think:    true,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if think, _ := (*captured)["think"].(bool); think {
		t.Error("think sent to a model without the thinking capability")
	}
}

func TestOllamaGenerate_NeverThinksUnrequested(t *testing.T) {
	srv, captured := ollamaToolServer(t, []string{"completion", "thinking"}, []string{
		`{"message":{"role":"assistant","content":"ok"},"done":true}`,
	})
	defer srv.Close()

	_, err := NewOllamaClient(srv.URL, "qwen3-coder:30b").Generate(context.Background(), GenerateRequest{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if think, _ := (*captured)["think"].(bool); think {
		t.Error("think sent although the request did not ask for it")
	}
}

func TestOllamaGenerate_OnlyThinkingIsNamedError(t *testing.T) {
	srv, _ := ollamaToolServer(t, []string{"completion", "thinking"}, []string{
		`{"message":{"role":"assistant","content":"","thinking":"hmm, let me consider"},"done":true}`,
	})
	defer srv.Close()

	_, err := NewOllamaClient(srv.URL, "qwen3-coder:30b").Generate(context.Background(), GenerateRequest{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
		Think:    true,
	})
	if !errors.Is(err, ErrOnlyThinking) {
		t.Fatalf("want ErrOnlyThinking, got %v", err)
	}
}

func TestOllamaGenerate_JSONSendsFormatAndDisablesThinking(t *testing.T) {
	srv, captured := ollamaToolServer(t, []string{"completion", "thinking"}, []string{
		`{"message":{"role":"assistant","content":"{}"},"done":true}`,
	})
	defer srv.Close()

	_, err := NewOllamaClient(srv.URL, "qwen3:30b-a3b").Generate(context.Background(), GenerateRequest{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
		Think:    true,
		JSON:     true,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if got := (*captured)["format"]; got != "json" {
		t.Errorf("format = %#v, want \"json\"", got)
	}
	if think, _ := (*captured)["think"].(bool); think {
		t.Error("think sent on a JSON request; reasoning would precede the JSON")
	}
}

func TestOllamaGenerate_OmitsFormatForFreeText(t *testing.T) {
	srv, captured := ollamaToolServer(t, []string{"completion"}, []string{
		`{"message":{"role":"assistant","content":"ok"},"done":true}`,
	})
	defer srv.Close()

	_, err := NewOllamaClient(srv.URL, "qwen3:30b-a3b").Generate(context.Background(), GenerateRequest{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if _, ok := (*captured)["format"]; ok {
		t.Errorf("format sent on a free-text request: %#v", (*captured)["format"])
	}
}

// thinkingThenAnswerServer answers its first chat with reasoning only and the
// rest with content, recording each request's num_predict.
func thinkingThenAnswerServer(t *testing.T) (*httptest.Server, *[]float64) {
	t.Helper()
	var budgets []float64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{{
				"name": "muse-glimmer:latest", "capabilities": []string{"completion", "vision"},
			}}})
		case "/api/chat":
			var body struct {
				Options struct {
					NumPredict float64 `json:"num_predict"`
				} `json:"options"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			budgets = append(budgets, body.Options.NumPredict)
			if len(budgets) == 1 {
				_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"","thinking":"let me plan this out at length"},"done":true,"done_reason":"length"}` + "\n"))
				return
			}
			_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"The article."},"done":true,"done_reason":"stop"}` + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	return srv, &budgets
}

// muse-glimmer reasons although it is sent think:false, and on int spent the
// whole 4000-token draft budget doing it. One retry with twice the budget
// leaves room for the answer.
func TestOllamaGenerate_OnlyThinkingRetriesWithDoubleBudget(t *testing.T) {
	srv, budgets := thinkingThenAnswerServer(t)
	defer srv.Close()

	resp, err := NewOllamaClient(srv.URL, "muse-glimmer:latest").Generate(context.Background(), GenerateRequest{
		Messages:  []Message{{Role: RoleUser, Content: "write"}},
		MaxTokens: 4000,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Content != "The article." {
		t.Errorf("Content = %q, want the retried answer", resp.Content)
	}
	if got := *budgets; len(got) != 2 || got[0] != 4000 || got[1] != 8000 {
		t.Errorf("num_predict per call = %v, want [4000 8000]", got)
	}
}

// With no budget set there is nothing to raise, so the error stands.
func TestOllamaGenerate_OnlyThinkingWithoutBudgetIsNotRetried(t *testing.T) {
	srv, budgets := thinkingThenAnswerServer(t)
	defer srv.Close()

	_, err := NewOllamaClient(srv.URL, "muse-glimmer:latest").Generate(context.Background(), GenerateRequest{
		Messages: []Message{{Role: RoleUser, Content: "write"}},
	})
	if !errors.Is(err, ErrOnlyThinking) {
		t.Fatalf("err = %v, want ErrOnlyThinking", err)
	}
	if len(*budgets) != 1 {
		t.Errorf("calls = %d, want 1", len(*budgets))
	}
}
