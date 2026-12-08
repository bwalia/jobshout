package linuxpatch

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jobshout/server/internal/model"
)

// fakeRoll records the order of server steps and pause checks.
type fakeRoll struct {
	events  []string
	patched []string
}

func (f *fakeRoll) patch(_ context.Context, h HostTarget, idx, total int) model.LinuxPatchHostResult {
	f.events = append(f.events, "patch "+h.Raw)
	f.patched = append(f.patched, h.Raw)
	return model.LinuxPatchHostResult{Host: h.Raw, Status: "ok", Messages: []string{"dry-run: would upgrade"}}
}

func patchOpts(f *fakeRoll, hosts string) RunOptions {
	return RunOptions{Mode: "patch", HostsRaw: hosts, DryRun: true, PatchHost: f.patch}
}

func hostsOf(rs []model.LinuxPatchHostResult) string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Host)
	}
	return strings.Join(out, ",")
}

func phase(out *RunOutcome, key string) model.LinuxPatchPhase {
	for _, p := range out.Phases {
		if p.Key == key {
			return p
		}
	}
	return model.LinuxPatchPhase{}
}

func TestExecute_PausesBetweenServersOnly(t *testing.T) {
	f := &fakeRoll{}
	opt := patchOpts(f, "a,b,c,d,e")
	opt.BeforeHost = func(done, total int) error {
		f.events = append(f.events, "check")
		if done == 2 {
			return ErrPaused
		}
		return nil
	}
	out, err := Execute(context.Background(), Config{}, nil, opt, nil)
	if !errors.Is(err, ErrPaused) {
		t.Fatalf("err = %v, want ErrPaused", err)
	}
	want := "check,patch a,check,patch b,check"
	if got := strings.Join(f.events, ","); got != want {
		t.Fatalf("events = %s, want %s", got, want)
	}
	if got := hostsOf(out.HostResults); got != "a,b" {
		t.Fatalf("results = %s, want only finished servers", got)
	}
	ex := phase(out, "execute")
	if ex.Status != "paused" || ex.Message != "Paused after server 2 of 5" {
		t.Fatalf("execute phase = %+v", ex)
	}
	if v := phase(out, "verify"); v.Status != "pending" {
		t.Fatalf("verify should wait for the resume: %+v", v)
	}
}

func TestExecute_ResumeSkipsDoneServersAndFinishes(t *testing.T) {
	f := &fakeRoll{}
	opt := patchOpts(f, "a,b,c,d,e")
	opt.BeforeHost = func(done, total int) error {
		if done == 2 {
			return ErrPaused
		}
		return nil
	}
	paused, err := Execute(context.Background(), Config{}, nil, opt, nil)
	if !errors.Is(err, ErrPaused) {
		t.Fatal(err)
	}
	invStarted := phase(paused, "inventory").StartedAt

	f2 := &fakeRoll{}
	opt2 := patchOpts(f2, "a,b,c,d,e")
	opt2.BeforeHost = func(int, int) error { return nil }
	plan := paused.Plan
	opt2.Resume = &ResumeState{Phases: paused.Phases, Plan: &plan, Done: paused.HostResults}
	out, err := Execute(context.Background(), Config{}, nil, opt2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f2.patched, ","); got != "c,d,e" {
		t.Fatalf("resume patched %s, want c,d,e", got)
	}
	if got := hostsOf(out.HostResults); got != "a,b,c,d,e" {
		t.Fatalf("results = %s", got)
	}
	if ex := phase(out, "execute"); ex.Status != "completed" || ex.Message != "5 host(s) processed" {
		t.Fatalf("execute phase = %+v", ex)
	}
	if v := phase(out, "verify"); v.Status != "completed" {
		t.Fatalf("verify phase = %+v", v)
	}
	if inv := phase(out, "inventory"); inv.Status != "completed" || inv.StartedAt != invStarted {
		t.Fatalf("inventory should be kept, not redone: %+v", inv)
	}
	if strings.Join(out.Plan.Order, ",") != strings.Join(plan.Order, ",") {
		t.Fatalf("plan changed: %v", out.Plan.Order)
	}
}

func TestExecute_ResumeKeepsPlanOrder(t *testing.T) {
	f := &fakeRoll{}
	opt := patchOpts(f, "a,b,c,d")
	plan := BuildHeuristicPlan("generic", ParseHosts("a,b,c,d", "root"), "if_needed")
	plan.Order = []string{"d", "c", "b", "a"}
	opt.Resume = &ResumeState{
		Plan: &plan,
		Done: []model.LinuxPatchHostResult{{Host: "d", Status: "ok"}},
	}
	out, err := Execute(context.Background(), Config{}, nil, opt, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.patched, ","); got != "c,b,a" {
		t.Fatalf("patched %s, want plan order c,b,a", got)
	}
	if got := hostsOf(out.HostResults); got != "d,c,b,a" {
		t.Fatalf("results = %s", got)
	}
}

func TestExecute_StopAtCheckpoint(t *testing.T) {
	f := &fakeRoll{}
	opt := patchOpts(f, "a,b,c")
	opt.BeforeHost = func(done, total int) error {
		if done == 1 {
			return context.Canceled
		}
		return nil
	}
	out, err := Execute(context.Background(), Config{}, nil, opt, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if got := strings.Join(f.patched, ","); got != "a" {
		t.Fatalf("patched %s", got)
	}
	if ex := phase(out, "execute"); ex.Status != "failed" {
		t.Fatalf("execute phase = %+v", ex)
	}
}

func TestPauseRefusal(t *testing.T) {
	if PauseRefusal("patch", "a,b") != "" {
		t.Fatal("two servers should pause")
	}
	if PauseRefusal("patch", "root@a") == "" {
		t.Fatal("one server has no safe point")
	}
	if PauseRefusal("plan", "a,b") == "" {
		t.Fatal("plan runs aren't paused")
	}
	if got := PausedMessage(0, 3); got != "Paused before server 1 of 3" {
		t.Fatal(got)
	}
}
