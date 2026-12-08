package chatsvc

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/chatagent"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/jobs/jobstest"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/platformtools"
)

type jobsFixture struct {
	store   *jobstest.MemStore
	tracker *jobs.Tracker
	svc     *jobs.Service
}

// withJobs installs a tracker over an in-memory store as the default, and
// restores the previous one after the test.
func withJobs(t *testing.T) *jobsFixture {
	t.Helper()
	st := jobstest.NewMemStore()
	tr := jobs.NewTracker(st, nil, jobs.Options{})
	prev := jobs.Default()
	jobs.SetDefault(tr)
	t.Cleanup(func() {
		jobs.SetDefault(prev)
		tr.Close()
	})
	return &jobsFixture{store: st, tracker: tr, svc: jobs.NewService(st, tr, nil)}
}

// only is the one job recorded for org.
func (f *jobsFixture) only(t *testing.T, org uuid.UUID) jobs.Job {
	t.Helper()
	f.tracker.Flush()
	page, err := f.store.List(context.Background(), jobs.Filter{Scope: jobs.Scope{OrgID: org}})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Data) != 1 {
		t.Fatalf("jobs = %d; want 1: %+v", len(page.Data), page.Data)
	}
	return page.Data[0]
}

func newSession(t *testing.T, repo *memChatRepo) (org, user, sid uuid.UUID) {
	t.Helper()
	org, user, sid = uuid.New(), uuid.New(), uuid.New()
	if err := repo.CreateSession(context.Background(), &model.ChatSession{
		ID: sid, OrgID: org, UserID: user, Source: model.ChatSourceWeb, Metadata: map[string]any{},
	}); err != nil {
		t.Fatal(err)
	}
	return org, user, sid
}

func TestSendTurn_RecordsAJob(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{model.ChatSourceWeb, "Chat"},
		{model.ChatSourceTelegram, "Telegram"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			f := withJobs(t)
			repo := newMemChatRepo()
			org, user, sid := newSession(t, repo)
			agent := chatagent.New(&scriptedOK{}, platformtools.NewRegistry(), platformtools.NewGuard(nil, nil), nil, zap.NewNop())
			svc := NewChatService(repo, agent, zap.NewNop())

			if _, err := svc.SendTurn(context.Background(), org, user, sid, "What changed in the release notes this week?", "", tc.source, "", nil); err != nil {
				t.Fatal(err)
			}
			j := f.only(t, org)
			if j.Status != jobs.StatusCompleted || j.Type != jobs.TypeChat || j.Source != tc.want {
				t.Fatalf("job = %s %s %q", j.Status, j.Type, j.Source)
			}
			if j.Title != "Chat: What changed in the release notes this week?" {
				t.Fatalf("title = %q", j.Title)
			}
			if !strings.Contains(string(j.Result), "/chat?session="+sid.String()) {
				t.Fatalf("result = %s", j.Result)
			}
		})
	}
}

// tokenGatedLLM streams some text, then waits to be released or cancelled.
type tokenGatedLLM struct {
	started chan struct{}
	release chan struct{}
}

func (g *tokenGatedLLM) Generate(ctx context.Context, req llm.GenerateRequest) (*llm.GenerateResponse, error) {
	if req.OnToken != nil {
		req.OnToken("The first half of the answer")
	}
	close(g.started)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-g.release:
		return &llm.GenerateResponse{Content: "The whole answer.", FinishReason: "stop"}, nil
	}
}
func (g *tokenGatedLLM) ProviderName() string { return "gated" }
func (g *tokenGatedLLM) SupportsTools() bool  { return true }

func TestSendTurn_StopFromTasksCancelsTheTurn(t *testing.T) {
	f := withJobs(t)
	repo := newMemChatRepo()
	org, user, sid := newSession(t, repo)
	gated := &tokenGatedLLM{started: make(chan struct{}), release: make(chan struct{})}
	defer close(gated.release)
	agent := chatagent.New(gated, platformtools.NewRegistry(), platformtools.NewGuard(nil, nil), nil, zap.NewNop())
	svc := NewChatService(repo, agent, zap.NewNop())

	var (
		mu     sync.Mutex
		events []chatagent.Event
	)
	stream := func(ev chatagent.Event) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}
	type out struct {
		turn *model.ChatTurnResult
		err  error
	}
	done := make(chan out, 1)
	go func() {
		turn, err := svc.SendTurn(context.Background(), org, user, sid, "Write me a long essay", "", "web", "", stream)
		done <- out{turn, err}
	}()
	select {
	case <-gated.started:
	case <-time.After(2 * time.Second):
		t.Fatal("the model was never called")
	}

	j := f.only(t, org)
	if j.Status != jobs.StatusRunning {
		t.Fatalf("running turn: status = %s", j.Status)
	}
	if _, err := f.svc.Do(context.Background(), jobs.Caller{OrgID: org, UserID: &user, Role: "member"}, j.ID, jobs.ActionStop); err != nil {
		t.Fatal(err)
	}

	var res out
	select {
	case res = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop should end the turn at once")
	}
	if res.err != nil {
		t.Fatal(res.err)
	}
	want := "The first half of the answer\n\n_" + stoppedNote + "_"
	if res.turn.AgentMessage.Content != want || res.turn.AgentMessage.Metadata["stopped"] != true {
		t.Fatalf("agent message = %q %v", res.turn.AgentMessage.Content, res.turn.AgentMessage.Metadata)
	}
	msgs, _ := repo.ListMessages(context.Background(), sid, 50)
	if last := msgs[len(msgs)-1]; last.Content != want {
		t.Fatalf("stored reply = %q", last.Content)
	}
	got, _ := repo.GetSession(context.Background(), sid)
	if _, ok := got.Metadata[model.ChatMetaTurnStartedAt]; ok {
		t.Fatal("a stopped turn must not stay in flight")
	}

	// The stream ends with done, carrying the stop note; no raw error.
	mu.Lock()
	defer mu.Unlock()
	for _, ev := range events {
		if ev.Type == chatagent.EventError {
			t.Fatalf("error event after stop: %+v", ev)
		}
	}
	last := events[len(events)-1]
	if last.Type != chatagent.EventDone || last.Response == nil || last.Response.Message != want {
		t.Fatalf("last event = %+v", last)
	}
	if j := f.only(t, org); j.Status != jobs.StatusStopped {
		t.Fatalf("job status = %s; want stopped", j.Status)
	}
}

type failingLLM struct{}

func (failingLLM) Generate(context.Context, llm.GenerateRequest) (*llm.GenerateResponse, error) {
	return nil, errors.New("model offline")
}
func (failingLLM) ProviderName() string { return "failing" }
func (failingLLM) SupportsTools() bool  { return true }

func TestSendTurn_FailedModelFailsTheJob(t *testing.T) {
	f := withJobs(t)
	repo := newMemChatRepo()
	org, user, sid := newSession(t, repo)
	agent := chatagent.New(failingLLM{}, platformtools.NewRegistry(), platformtools.NewGuard(nil, nil), nil, zap.NewNop())
	svc := NewChatService(repo, agent, zap.NewNop())

	if _, err := svc.SendTurn(context.Background(), org, user, sid, "hello", "", "web", "", nil); err != nil {
		t.Fatal(err)
	}
	j := f.only(t, org)
	if j.Status != jobs.StatusFailed || j.ErrorMessage == "" {
		t.Fatalf("job = %s %q; want failed with a message", j.Status, j.ErrorMessage)
	}
}

func TestRoute_RecordsAJob(t *testing.T) {
	f := withJobs(t)
	agent := chatagent.New(&scriptedOK{}, platformtools.NewRegistry(), platformtools.NewGuard(nil, nil), nil, zap.NewNop())
	org := uuid.New()
	if _, err := NewChatRouterService(agent, zap.NewNop()).Route(context.Background(), org, uuid.New(), uuid.New(), "hi", nil); err != nil {
		t.Fatal(err)
	}
	if j := f.only(t, org); j.Status != jobs.StatusCompleted || j.Source != "Chat" {
		t.Fatalf("job = %s %q", j.Status, j.Source)
	}
}
