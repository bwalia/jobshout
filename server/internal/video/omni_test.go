package video

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

func TestBriefPicksOmniOnlyWhenAskedFor(t *testing.T) {
	cases := map[string]struct {
		motion bool
		engine string
	}{
		"omni":     {true, MotionOmni},
		"animated": {true, ""},
		"stills":   {false, ""},
		"":         {true, ""},
		"veo":      {true, ""}, // unknown: animate the usual way
	}
	for v, want := range cases {
		b := BriefFromValues(map[string]string{"topic": "t", "motion": v})
		if b.Motion != want.motion || b.MotionEngine != want.engine {
			t.Errorf("motion=%q: got motion=%v engine=%q", v, b.Motion, b.MotionEngine)
		}
		if b.model().MotionEngine != want.engine {
			t.Errorf("motion=%q: the stored brief lost the engine", v)
		}
	}
}

func TestPlanMotionDegradesButNeverFails(t *testing.T) {
	ready := Config{OmniModel: "gemini-omni-test", OmniAPIKey: strings.Join([]string{"k", "1"}, "")}
	omni := Brief{Motion: true, MotionEngine: MotionOmni}
	cases := []struct {
		name     string
		cfg      Config
		brief    Brief
		caps     Capabilities
		animated bool
		isOmni   bool
		fallback string
	}{
		{"omni ready", ready, omni, Capabilities{Omni: true}, true, true, ""},
		{"no key, LTX there", Config{OmniModel: "m"}, omni, Capabilities{Omni: true, Motion: true}, true, false, "not set up on this server"},
		{"old workstation, no LTX", ready, omni, Capabilities{}, false, false, "predates Gemini Omni Flash"},
		{"LTX asked for", ready, Brief{Motion: true}, Capabilities{Omni: true, Motion: true}, true, false, ""},
		{"LTX missing", ready, Brief{Motion: true}, Capabilities{Omni: true}, false, false, "stills are used"},
		{"stills asked for", ready, Brief{}, Capabilities{Omni: true, Motion: true}, false, false, ""},
	}
	for _, c := range cases {
		s := &Service{cfg: c.cfg}
		p := s.planMotion(c.brief, &c.caps)
		if p.animated != c.animated || p.omni != c.isOmni || !strings.Contains(p.fallback, c.fallback) || (c.fallback == "" && p.fallback != "") {
			t.Errorf("%s: got %+v", c.name, p)
		}
	}
	// Omni is minutes, not hours.
	if got := (motionPlan{animated: true, omni: true}).minutes(10); got != 20 {
		t.Errorf("omni estimate for 10 shots: %d minutes", got)
	}
}

func TestAnOmniLaunchSendsTheModelAndKeyAndSaysSo(t *testing.T) {
	taskID := uuid.New()
	tasks := newFakeTasks(taskID)
	media := &fakeMedia{caps: Capabilities{FFmpeg: true, Narration: true, Motion: true, Omni: true}}
	cfg := testConfig()
	cfg.OmniModel = "gemini-omni-test"
	cfg.OmniAPIKey = strings.Join([]string{"test", "key"}, "-")
	svc := NewService(fakeWriter{}, media, &fakeStore{}, cfg, zap.NewNop())
	svc.BindTasks(tasks)

	if _, err := svc.Start(context.Background(), StartRequest{OrgID: uuid.New(), TaskID: &taskID,
		Brief: Brief{Topic: "tides", Seconds: 30, Format: "portrait", Voice: "af_heart", Motion: true, MotionEngine: MotionOmni}}); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, tasks)
	media.mu.Lock()
	sub := media.submitted[0]
	media.mu.Unlock()
	if !sub.Motion || sub.MotionEngine != MotionOmni || sub.OmniModel != cfg.OmniModel || sub.OmniAPIKey != cfg.OmniAPIKey {
		t.Fatalf("submitted motion=%v engine=%q model=%q key set=%v", sub.Motion, sub.MotionEngine, sub.OmniModel, sub.OmniAPIKey != "")
	}
	if desc := tasks.description(); !strings.Contains(desc, "animated with Gemini Omni Flash") {
		t.Errorf("the task does not say Omni animates it:\n%s", desc)
	}
	if p, m := svc.HostedMotion(); p != "gemini" || m != cfg.OmniModel {
		t.Errorf("HostedMotion = %q %q", p, m)
	}
}

func TestAnLTXLaunchSendsNoKey(t *testing.T) {
	taskID := uuid.New()
	tasks := newFakeTasks(taskID)
	media := &fakeMedia{caps: Capabilities{FFmpeg: true, Narration: true, Motion: true, Omni: true}}
	cfg := testConfig()
	cfg.OmniModel, cfg.OmniAPIKey = "gemini-omni-test", strings.Join([]string{"test", "key"}, "-")
	svc := NewService(fakeWriter{}, media, &fakeStore{}, cfg, zap.NewNop())
	svc.BindTasks(tasks)
	if _, err := svc.Start(context.Background(), StartRequest{OrgID: uuid.New(), TaskID: &taskID,
		Brief: Brief{Topic: "tides", Seconds: 30, Format: "landscape", Voice: "af_heart", Motion: true}}); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, tasks)
	media.mu.Lock()
	sub := media.submitted[0]
	media.mu.Unlock()
	if sub.MotionEngine != "" || sub.OmniAPIKey != "" || sub.OmniModel != "" {
		t.Fatalf("an LTX render carried Omni settings: engine=%q model=%q key set=%v", sub.MotionEngine, sub.OmniModel, sub.OmniAPIKey != "")
	}
}
