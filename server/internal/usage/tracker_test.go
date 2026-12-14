package usage

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// memStore records what the tracker wrote, in order.
type memStore struct {
	mu    sync.Mutex
	log   []string
	evs   map[uuid.UUID]Event
	fins  []Finish
	fail  bool
	block chan struct{}
}

func newMem() *memStore { return &memStore{evs: map[uuid.UUID]Event{}} }

func (m *memStore) InsertEvents(_ context.Context, evs []Event) error {
	if m.block != nil {
		<-m.block
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return errors.New("db down")
	}
	for _, e := range evs {
		m.evs[e.ID] = e
		m.log = append(m.log, "insert:"+e.Action)
	}
	return nil
}

func (m *memStore) FinishEvent(_ context.Context, f Finish) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.evs[f.ID]; !ok && f.TaskID == nil {
		return errors.New("finish before insert")
	}
	m.fins = append(m.fins, f)
	m.log = append(m.log, "finish:"+f.Status)
	return nil
}

func TestTrackFillsFromContext(t *testing.T) {
	m := newMem()
	tr := NewTracker(m, nil)
	org, user := uuid.New(), uuid.New()
	ctx := WithActor(context.Background(), org.String(), user.String(), SourceChat)
	id := tr.Track(ctx, Event{Feature: FeatureChat, Action: "chat_message", ResourceName: "  hello  "})
	if err := tr.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	e := m.evs[id]
	if e.OrgID == nil || *e.OrgID != org || e.UserID == nil || *e.UserID != user || e.Source != SourceChat {
		t.Fatalf("actor not applied: %+v", e)
	}
	if e.Status != StatusSuccess || e.CreatedAt.IsZero() || e.ResourceName != "hello" {
		t.Fatalf("defaults: %+v", e)
	}
}

func TestBeginEndOrdered(t *testing.T) {
	m := newMem()
	tr := NewTracker(m, nil)
	ctx, id := tr.Begin(context.Background(), Event{Feature: FeatureAgents, Action: "agent_run"})
	if got, ok := EventFrom(ctx); !ok || got != id {
		t.Fatal("Begin did not put the event on ctx")
	}
	// Ended at once: the finish must still find its row.
	tr.End(Finish{ID: id, Status: StatusFailed, Error: "boom"})
	_ = tr.Close(context.Background())
	if len(m.fins) != 1 || m.fins[0].Status != StatusFailed {
		t.Fatalf("log %v", m.log)
	}
	if m.log[0] != "insert:agent_run" || m.evs[id].Status != StatusRunning {
		t.Fatalf("log %v, status %s", m.log, m.evs[id].Status)
	}
}

func TestTrackNeverBlocks(t *testing.T) {
	m := newMem()
	m.block = make(chan struct{})
	tr := NewTracker(m, nil)
	start := time.Now()
	// Far more than the queue holds, with the store stuck.
	for i := 0; i < 10_000; i++ {
		tr.Track(context.Background(), Event{Feature: FeatureChat, Action: "chat_message"})
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Track blocked for %s", d)
	}
	close(m.block)
	_ = tr.Close(context.Background())
}

func TestTrackSurvivesStoreErrors(t *testing.T) {
	m := newMem()
	m.fail = true
	tr := NewTracker(m, nil)
	tr.Track(context.Background(), Event{Feature: FeatureChat, Action: "x"})
	if err := tr.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestNoDefaultTrackerIsSafe(t *testing.T) {
	SetDefault(nil)
	id := Track(context.Background(), Event{Action: "x"})
	if id == uuid.Nil {
		t.Fatal("Track must still hand back an ID")
	}
	End(Finish{ID: id})
	EndTask(uuid.New(), StatusSuccess, "")
	ctx, _ := Begin(context.Background(), Event{Action: "x"})
	if ctx == nil {
		t.Fatal("nil ctx")
	}
}

func TestClipKeepsUTF8(t *testing.T) {
	s := clip("ééééé", 3) // é is 2 bytes
	if s != "é" {
		t.Fatalf("clip = %q", s)
	}
}

func TestDescribe(t *testing.T) {
	cases := map[[2]string]string{
		{"video_generated", "Summer Hiring Promo"}: "Generated a video: “Summer Hiring Promo”",
		{"video_generated", ""}:                    "Generated a video",
		{"task_paused", "Q3 report"}:               "Paused task “Q3 report”",
		{"login", "ignored"}:                       "Signed in",
		{"integration_deleted", ""}:                "Integration deleted",
		{"waf_lab_cancel", "run"}:                  "Waf lab cancel: “run”",
	}
	for in, want := range cases {
		if got := Describe(in[0], in[1]); got != want {
			t.Fatalf("Describe(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}

func TestLink(t *testing.T) {
	task := uuid.NewString()
	if got := Link("video", "v1", task); got != "/panel/tasks?task="+task {
		t.Fatal(got)
	}
	if got := Link("task", "t1", ""); got != "/panel/tasks?task=t1" {
		t.Fatal(got)
	}
	if got := Link("agent", "a1", ""); got != "/panel/agents/a1" {
		t.Fatal(got)
	}
	if got := Link("", "", ""); got != "" {
		t.Fatal(got)
	}
}

func TestResolve(t *testing.T) {
	cases := []struct {
		method, pattern string
		track           bool
		feature, action string
	}{
		{"POST", "/api/v1/tasks/{taskID}/pause", true, FeatureTasks, "task_paused"},
		{"DELETE", "/api/v1/tasks/{taskID}", true, FeatureTasks, "task_deleted"},
		{"GET", "/api/v1/videos/runs/{runID}/download", true, FeatureVideo, "video_downloaded"},
		{"POST", "/api/v1/tasks/launch", false, "", ""},  // recorded by the service
		{"GET", "/api/v1/tasks", false, "", ""},          // reads are not actions
		{"POST", "/api/v1/agents/select", false, "", ""}, // quiet
		// Reads done with POST: asking which models are allowed isn't a
		// Settings action (it ran on every page with a model picker).
		{"POST", "/api/v1/model-access/check", false, "", ""},
		{"POST", "/api/v1/agents/{agentID}/estimate", false, "", ""},
		{"PUT", "/api/v1/model-access/providers/{provider}/mode", true, FeatureSettings, "mode_updated"},
		{"DELETE", "/api/v1/integrations/{integrationID}", true, FeatureIntegration, "integration_deleted"},
		{"POST", "/api/v1/waf-lab/runs/{runID}/cancel", true, FeatureSecurity, "run_cancel"},
		{"PUT", "/api/v1/brand-new-thing", true, FeatureOther, "brand_new_thing_updated"},
	}
	for _, c := range cases {
		rt, ok := Resolve(c.method, c.pattern)
		if ok != c.track {
			t.Fatalf("%s %s: track=%v", c.method, c.pattern, ok)
		}
		if ok && (rt.Feature != c.feature || rt.Action != c.action) {
			t.Fatalf("%s %s: %+v", c.method, c.pattern, rt)
		}
	}
}

func TestHTTPMiddleware(t *testing.T) {
	m := newMem()
	tr := NewTracker(m, nil)
	SetDefault(tr)
	defer SetDefault(nil)
	org, user := uuid.New(), uuid.New()
	task := uuid.New()

	var seenEvent uuid.UUID
	r := chi.NewRouter()
	r.Route("/api/v1", func(r chi.Router) {
		r.Use(HTTPMiddleware(
			func(context.Context) string { return user.String() },
			func(context.Context) string { return org.String() },
			func(context.Context) bool { return false }))
		r.Post("/tasks/{taskID}/pause", func(w http.ResponseWriter, r *http.Request) {
			seenEvent, _ = EventFrom(r.Context())
			if a, ok := ActorFrom(r.Context()); !ok || *a.UserID != user {
				t.Error("no actor while serving")
			}
			DescribeTask(r.Context(), task.String(), "Quarterly report")
			w.WriteHeader(http.StatusOK)
		})
		r.Post("/tasks/{taskID}/stop", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "nope", http.StatusConflict)
		})
		r.Get("/tasks", func(w http.ResponseWriter, r *http.Request) {})
		r.Post("/chat/sessions/{sessionID}/messages", func(w http.ResponseWriter, r *http.Request) {
			SkipRequest(r.Context())
		})
	})
	for _, req := range []*http.Request{
		httptest.NewRequest("POST", "/api/v1/tasks/"+task.String()+"/pause", nil),
		httptest.NewRequest("POST", "/api/v1/tasks/"+task.String()+"/stop", nil),
		httptest.NewRequest("GET", "/api/v1/tasks", nil),
		httptest.NewRequest("POST", "/api/v1/chat/sessions/s1/messages", nil),
	} {
		r.ServeHTTP(httptest.NewRecorder(), req)
	}
	_ = tr.Close(context.Background())

	if len(m.evs) != 2 {
		t.Fatalf("recorded %d events: %v", len(m.evs), m.log)
	}
	paused, ok := m.evs[seenEvent]
	if !ok {
		t.Fatal("the event ID on ctx while serving is not the recorded one")
	}
	if paused.Action != "task_paused" || paused.Status != StatusSuccess || paused.ResourceName != "Quarterly report" ||
		paused.TaskID == nil || *paused.TaskID != task || paused.ResourceID != task.String() || *paused.UserID != user {
		t.Fatalf("pause event: %+v", paused)
	}
	for _, e := range m.evs {
		if e.Action == "task_stopped" && (e.Status != StatusFailed || e.Error != "Conflict") {
			t.Fatalf("refused stop: %+v", e)
		}
	}
}
