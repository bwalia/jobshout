package push

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/liveevents"
	"github.com/jobshout/server/internal/model"
	ws "github.com/jobshout/server/internal/websocket"
)

// ── Notifier ────────────────────────────────────────────────────────────────

type sent struct {
	token string
	msg   Message
}

type fakeSender struct {
	mu   sync.Mutex
	sent []sent
	err  error
}

func (f *fakeSender) Send(_ context.Context, token string, m Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sent{token, m})
	return f.err
}

type fakeStore struct {
	org, user map[uuid.UUID][]model.PushTarget
	forgot    []string
}

func (s *fakeStore) OrgTargets(_ context.Context, id uuid.UUID) ([]model.PushTarget, error) {
	return s.org[id], nil
}
func (s *fakeStore) UserTargets(_ context.Context, id uuid.UUID) ([]model.PushTarget, error) {
	return s.user[id], nil
}
func (s *fakeStore) Forget(_ context.Context, token string) error {
	s.forgot = append(s.forgot, token)
	return nil
}

func event(t *testing.T, typ string, payload any) ws.Event {
	t.Helper()
	ev, err := ws.NewEvent(typ, "org", payload)
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func TestApprovalNotifiesEveryFCMDeviceInTheOrg(t *testing.T) {
	org, agent := uuid.New(), uuid.New()
	store := &fakeStore{org: map[uuid.UUID][]model.PushTarget{org: {
		{Token: "android-1", Provider: model.PushProviderFCM},
		{Token: "iphone-1", Provider: model.PushProviderAPNs}, // no APNs sender yet: skipped
		{Token: "android-2", Provider: model.PushProviderFCM},
	}}}
	fcm := &fakeSender{}
	n := NewNotifier(map[string]Sender{model.PushProviderFCM: fcm}, store, Lookups{
		AgentName: func(_ context.Context, id uuid.UUID) string {
			if id == agent {
				return "Inbox Triage"
			}
			return ""
		},
	}, zap.NewNop())

	n.Handle(context.Background(), org.String(), event(t, liveevents.EventApprovalRequested, liveevents.ApprovalPayload{
		ApprovalID: "ap-1", AgentID: agent.String(), ToolName: "send_email", Status: "pending",
	}))

	if len(fcm.sent) != 2 || fcm.sent[0].token != "android-1" || fcm.sent[1].token != "android-2" {
		t.Fatalf("sent to %+v, want the two FCM devices", fcm.sent)
	}
	m := fcm.sent[0].msg
	if m.Title != "Approval needed" || m.Body != "Inbox Triage wants to run send_email" {
		t.Errorf("wording: %q / %q", m.Title, m.Body)
	}
	if m.Data["kind"] != "approval" || m.Data["approval_id"] != "ap-1" {
		t.Errorf("data: %v", m.Data)
	}
}

func TestTaskDoneNotifiesOnlyItsCreator(t *testing.T) {
	org, creator, task := uuid.New(), uuid.New(), uuid.New()
	store := &fakeStore{
		org:  map[uuid.UUID][]model.PushTarget{org: {{Token: "someone-else", Provider: model.PushProviderFCM}}},
		user: map[uuid.UUID][]model.PushTarget{creator: {{Token: "creator-phone", Provider: model.PushProviderFCM}}},
	}
	fcm := &fakeSender{}
	n := NewNotifier(map[string]Sender{model.PushProviderFCM: fcm}, store, Lookups{
		TaskCreator: func(_ context.Context, id uuid.UUID) *uuid.UUID {
			if id == task {
				return &creator
			}
			return nil
		},
	}, zap.NewNop())

	move := func(from, to string) {
		n.Handle(context.Background(), org.String(), event(t, ws.EventTaskTransitioned, ws.TaskTransitionedPayload{
			TaskID: task.String(), TaskTitle: "Weekly digest", OldStatus: from, NewStatus: to,
		}))
	}
	move("todo", "in_progress") // not done: nothing
	move("review", "done")
	move("done", "done") // already done: nothing

	if len(fcm.sent) != 1 || fcm.sent[0].token != "creator-phone" {
		t.Fatalf("sent %+v, want one notification to the creator", fcm.sent)
	}
	m := fcm.sent[0].msg
	if m.Title != "Task done" || m.Body != "Weekly digest" || m.Data["kind"] != "task" || m.Data["task_id"] != task.String() {
		t.Errorf("message: %+v", m)
	}
}

func TestTaskWithoutCreatorNotifiesNobody(t *testing.T) {
	fcm := &fakeSender{}
	n := NewNotifier(map[string]Sender{model.PushProviderFCM: fcm}, &fakeStore{}, Lookups{
		TaskCreator: func(context.Context, uuid.UUID) *uuid.UUID { return nil },
	}, zap.NewNop())
	n.Handle(context.Background(), uuid.NewString(), event(t, ws.EventTaskTransitioned, ws.TaskTransitionedPayload{
		TaskID: uuid.NewString(), OldStatus: "review", NewStatus: "done",
	}))
	if len(fcm.sent) != 0 {
		t.Fatalf("sent %+v to nobody's task", fcm.sent)
	}
}

func TestUnregisteredTokenIsForgotten(t *testing.T) {
	org := uuid.New()
	store := &fakeStore{org: map[uuid.UUID][]model.PushTarget{org: {{Token: "gone", Provider: model.PushProviderFCM}}}}
	n := NewNotifier(map[string]Sender{model.PushProviderFCM: &fakeSender{err: ErrUnregistered}}, store, Lookups{}, zap.NewNop())
	n.Handle(context.Background(), org.String(), event(t, liveevents.EventApprovalRequested, liveevents.ApprovalPayload{ApprovalID: "a", ToolName: "x"}))
	if len(store.forgot) != 1 || store.forgot[0] != "gone" {
		t.Fatalf("forgot %v, want [gone]", store.forgot)
	}
}

type recordingHub struct{ got []string }

func (h *recordingHub) BroadcastToOrg(_ string, ev ws.Event) { h.got = append(h.got, ev.Type) }

func TestWrapStillBroadcastsEverything(t *testing.T) {
	hub := &recordingHub{}
	n := NewNotifier(nil, &fakeStore{}, Lookups{}, zap.NewNop())
	b := n.Wrap(hub)
	b.BroadcastToOrg("org", event(t, "agent.updated", map[string]string{}))
	b.BroadcastToOrg("org", event(t, liveevents.EventApprovalRequested, liveevents.ApprovalPayload{}))
	if len(hub.got) != 2 {
		t.Fatalf("hub got %v", hub.got)
	}
}

// ── FCM ─────────────────────────────────────────────────────────────────────

// serviceAccountJSON builds a key file around a key made for the test, so no
// key material is committed.
func serviceAccountJSON(t *testing.T, tokenURL string) ([]byte, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]string{
		"type":         "service_account",
		"project_id":   "jobshout-test",
		"client_email": "push@jobshout-test.iam.gserviceaccount.com",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri":    tokenURL,
	})
	return b, key
}

func TestFCMSendsDataMessageWithServiceAccountToken(t *testing.T) {
	var key *rsa.PrivateKey
	var tokenCalls int
	var got map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			tokenCalls++
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
				t.Errorf("grant_type %q", r.Form.Get("grant_type"))
			}
			claims := jwt.MapClaims{}
			if _, err := jwt.ParseWithClaims(r.Form.Get("assertion"), claims, func(*jwt.Token) (any, error) { return &key.PublicKey, nil }); err != nil {
				t.Errorf("assertion: %v", err)
			}
			if claims["scope"] != fcmScope || claims["iss"] != "push@jobshout-test.iam.gserviceaccount.com" {
				t.Errorf("claims %v", claims)
			}
			_, _ = io.WriteString(w, `{"access_token":"at-1","expires_in":3600}`)
		case "/v1/projects/jobshout-test/messages:send":
			auth = r.Header.Get("Authorization")
			_ = json.NewDecoder(r.Body).Decode(&got)
			_, _ = io.WriteString(w, `{"name":"projects/jobshout-test/messages/1"}`)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()

	sa, k := serviceAccountJSON(t, srv.URL+"/token")
	key = k
	f, err := NewFCM(sa)
	if err != nil {
		t.Fatal(err)
	}
	f.sendBase = srv.URL

	msg := Message{Title: "Approval needed", Body: "Bot wants to run x", Data: map[string]string{"kind": "approval", "approval_id": "a1"}}
	for range 2 {
		if err := f.Send(context.Background(), "device-token", msg); err != nil {
			t.Fatal(err)
		}
	}
	if tokenCalls != 1 {
		t.Errorf("token fetched %d times, want once (cached)", tokenCalls)
	}
	if auth != "Bearer at-1" {
		t.Errorf("auth %q", auth)
	}
	m := got["message"].(map[string]any)
	data := m["data"].(map[string]any)
	if m["token"] != "device-token" || data["title"] != "Approval needed" || data["body"] != "Bot wants to run x" ||
		data["kind"] != "approval" || data["approval_id"] != "a1" {
		t.Errorf("message %v", m)
	}
	if _, hasNotification := m["notification"]; hasNotification {
		t.Error("message must be data-only so the app builds the notification")
	}
	if m["android"].(map[string]any)["priority"] != "HIGH" {
		t.Errorf("android %v", m["android"])
	}
}

func TestFCMMapsUnregisteredAndRetriesOnce401(t *testing.T) {
	var sends int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_, _ = io.WriteString(w, `{"access_token":"at","expires_in":3600}`)
			return
		}
		sends++
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(string(body), `"stale"`):
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"status":"NOT_FOUND","details":[{"errorCode":"UNREGISTERED"}]}}`)
		case sends == 2: // first try of "expired-auth"
			w.WriteHeader(http.StatusUnauthorized)
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	defer srv.Close()
	sa, _ := serviceAccountJSON(t, srv.URL+"/token")
	f, err := NewFCM(sa)
	if err != nil {
		t.Fatal(err)
	}
	f.sendBase = srv.URL

	if err := f.Send(context.Background(), "stale", Message{}); err != ErrUnregistered {
		t.Fatalf("stale token: got %v, want ErrUnregistered", err)
	}
	if err := f.Send(context.Background(), "expired-auth", Message{}); err != nil {
		t.Fatalf("401 then success: got %v", err)
	}
	if sends != 3 {
		t.Errorf("sends %d, want 3", sends)
	}
}

func TestNewFCMRejectsBadKeyFiles(t *testing.T) {
	for name, raw := range map[string]string{
		"not json":    "nope",
		"wrong type":  `{"type":"authorized_user","project_id":"p","client_email":"e","private_key":"k"}`,
		"missing key": `{"type":"service_account","project_id":"p","client_email":"e"}`,
		"garbage key": `{"type":"service_account","project_id":"p","client_email":"e","private_key":"k"}`,
	} {
		if _, err := NewFCM([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
