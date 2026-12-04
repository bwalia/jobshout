package chatagent

import (
	"context"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/modelerr"
	"github.com/jobshout/server/internal/platformtools"
)

// choosingLLM is the chat client: a turn with a chosen model runs on chosen.
type choosingLLM struct {
	scriptedLLM
	chosen llm.Client
}

func (c *choosingLLM) ForTurn(ctx context.Context) llm.Client {
	if _, ok := llm.ChatModelFrom(ctx); ok {
		return c.chosen
	}
	return c
}

type failingLLM struct{ err error }

func (f failingLLM) Generate(context.Context, llm.GenerateRequest) (*llm.GenerateResponse, error) {
	return nil, f.err
}
func (f failingLLM) ProviderName() string { return "claude" }
func (f failingLLM) ModelName() string    { return "claude-opus-5-5" }

func TestAgent_ChosenModelFailure_IsNormalized(t *testing.T) {
	raw := `{"type":"error","error":{"type":"rate_limit_error","message":"req_RAW123"}}`
	client := &choosingLLM{chosen: failingLLM{err: llm.NoFallback(&llm.ProviderError{
		Provider: "claude", Kind: llm.ErrProviderRateLimited, Status: 429, Message: raw})}}
	a := New(client, platformtools.NewRegistry(), platformtools.NewGuard(nil, nil), nil, zap.NewNop())

	var events []Event
	ctx := llm.WithChatModel(context.Background(), "claude", "claude-opus-5-5")
	tr, err := a.Run(ctx, TurnRequest{Ident: ident(), Message: "hello", Stream: func(e Event) { events = append(events, e) }})
	if err != nil {
		t.Fatal(err)
	}
	var modelEv, errEv *Event
	for i := range events {
		switch events[i].Type {
		case EventModel:
			modelEv = &events[i]
		case EventError:
			errEv = &events[i]
		}
	}
	if modelEv == nil || modelEv.Provider != "claude" || modelEv.Model != "claude-opus-5-5" {
		t.Fatalf("the chosen model was not announced: %+v", events)
	}
	if errEv == nil || errEv.ModelError == nil || errEv.ModelError.Code != modelerr.RateLimited ||
		errEv.ModelError.Model != "claude-opus-5-5" || !errEv.ModelError.SuggestAlternatives {
		t.Fatalf("error event: %+v", errEv)
	}
	for _, s := range []string{errEv.Error, errEv.ModelError.Message, tr.Response.Message} {
		if strings.Contains(s, "req_RAW123") || strings.Contains(s, "rate_limit_error") {
			t.Fatalf("raw provider text reached the customer: %q", s)
		}
	}
}

func TestAgent_NoChoice_UsesTheChatModel(t *testing.T) {
	client := &choosingLLM{scriptedLLM: scriptedLLM{}, chosen: failingLLM{}}
	a := New(client, platformtools.NewRegistry(), platformtools.NewGuard(nil, nil), nil, zap.NewNop())
	tr, err := a.Run(context.Background(), TurnRequest{Ident: ident(), Message: "hello"})
	if err != nil || tr.Response.Message != "Okay." {
		t.Fatalf("turn without a choice: %+v %v", tr.Response, err)
	}
}
