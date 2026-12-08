package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/integration/adapters/telegram"
	"github.com/jobshout/server/internal/model"
)

type ctxKeyTest struct{}

// slowTelegram holds HandleUpdate until released and reports its context as
// it was at the end, which is when the reply would be sent.
type slowTelegram struct {
	release chan struct{}
	ended   chan updateEnd
}

type updateEnd struct {
	err         error
	value       any
	hasDeadline bool
}

func (s *slowTelegram) HandleUpdate(ctx context.Context, _ *telegram.Update) error {
	<-s.release
	_, ok := ctx.Deadline()
	s.ended <- updateEnd{err: ctx.Err(), value: ctx.Value(ctxKeyTest{}), hasDeadline: ok}
	return nil
}
func (s *slowTelegram) GenerateLinkToken(context.Context, uuid.UUID, uuid.UUID) (*model.TelegramLinkToken, error) {
	return nil, nil
}
func (s *slowTelegram) UnlinkUser(context.Context, uuid.UUID) error { return nil }
func (s *slowTelegram) GetLinkStatus(context.Context, uuid.UUID) (*model.TelegramLinkStatusResponse, error) {
	return nil, nil
}
func (s *slowTelegram) NotifyUser(context.Context, int64, string) error { return nil }

func TestTelegramWebhook_WorkOutlivesTheRequest(t *testing.T) {
	svc := &slowTelegram{release: make(chan struct{}), ended: make(chan updateEnd, 1)}
	h := NewTelegramHandler(svc, "", zap.NewNop())

	reqCtx, cancel := context.WithCancel(context.WithValue(context.Background(), ctxKeyTest{}, "kept"))
	r := httptest.NewRequest(http.MethodPost, "/webhooks/telegram", strings.NewReader(`{"update_id":1,"message":{"text":"hi","chat":{"id":1},"from":{"id":2}}}`)).WithContext(reqCtx)
	w := httptest.NewRecorder()
	h.Webhook(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	cancel() // net/http cancels the request's context once the handler returns
	close(svc.release)

	select {
	case end := <-svc.ended:
		if end.err != nil {
			t.Fatalf("the update's work was cancelled with the request: %v", end.err)
		}
		if end.value != "kept" {
			t.Fatal("the request's values must stay on the work's context")
		}
		if !end.hasDeadline {
			t.Fatal("detached work needs its own deadline")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("HandleUpdate never finished")
	}
}
