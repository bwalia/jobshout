package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/linuxpatch"
	"github.com/jobshout/server/internal/model"
)

// lpMemRepo is an in-memory LinuxPatchRunRepository shared across
// "replicas" (service instances).
type lpMemRepo struct {
	mu     sync.Mutex
	runs   map[uuid.UUID]model.LinuxPatchRun
	pauses map[uuid.UUID]bool
}

func newLPMemRepo() *lpMemRepo {
	return &lpMemRepo{runs: map[uuid.UUID]model.LinuxPatchRun{}, pauses: map[uuid.UUID]bool{}}
}

func lpCopy(r model.LinuxPatchRun) model.LinuxPatchRun {
	r.Phases = append([]model.LinuxPatchPhase(nil), r.Phases...)
	r.HostResults = append([]model.LinuxPatchHostResult(nil), r.HostResults...)
	if r.Plan != nil {
		p := *r.Plan
		r.Plan = &p
	}
	return r
}

func (m *lpMemRepo) Create(_ context.Context, run *model.LinuxPatchRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs[run.ID] = lpCopy(*run)
	return nil
}

func (m *lpMemRepo) GetByID(_ context.Context, id uuid.UUID) (*model.LinuxPatchRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok {
		return nil, errors.New("linux patch run not found")
	}
	c := lpCopy(r)
	return &c, nil
}

func (m *lpMemRepo) Update(_ context.Context, run *model.LinuxPatchRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs[run.ID] = lpCopy(*run)
	return nil
}

func (m *lpMemRepo) UpdateIfStatus(_ context.Context, run *model.LinuxPatchRun, from ...string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.runs[run.ID]
	if !ok {
		return false, nil
	}
	for _, f := range from {
		if cur.Status == f {
			m.runs[run.ID] = lpCopy(*run)
			return true, nil
		}
	}
	return false, nil
}

func (m *lpMemRepo) ListByOrg(context.Context, uuid.UUID, model.PaginationParams) (*model.PaginatedResponse[model.LinuxPatchRun], error) {
	return nil, errors.New("not used")
}

func (m *lpMemRepo) SetPauseRequested(_ context.Context, id uuid.UUID, requested bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pauses[id] = requested
	return nil
}

func (m *lpMemRepo) PauseRequested(_ context.Context, id uuid.UUID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pauses[id], nil
}

func (m *lpMemRepo) paused(id uuid.UUID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pauses[id]
}

func (m *lpMemRepo) get(id uuid.UUID) model.LinuxPatchRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	return lpCopy(m.runs[id])
}

// lpHosts is a fake server step: each server blocks until released, so a
// test can act while one is "being patched".
type lpHosts struct {
	mu      sync.Mutex
	patched []string
	started chan string
	release chan struct{}
}

func newLPHosts() *lpHosts {
	return &lpHosts{started: make(chan string, 16), release: make(chan struct{}, 16)}
}

func (h *lpHosts) step(_ context.Context, t linuxpatch.HostTarget, _, _ int) model.LinuxPatchHostResult {
	h.started <- t.Raw
	<-h.release
	h.mu.Lock()
	h.patched = append(h.patched, t.Raw)
	h.mu.Unlock()
	return model.LinuxPatchHostResult{Host: t.Raw, Status: "ok"}
}

func (h *lpHosts) done() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.patched, ",")
}

func newLPSvc(repo *lpMemRepo, hosts *lpHosts) *linuxPatchService {
	return &linuxPatchService{
		repo: repo, logger: zap.NewNop(),
		cancels: map[uuid.UUID]context.CancelFunc{}, pauses: map[uuid.UUID]bool{},
		patchHost: hosts.step,
	}
}

func startLPRun(t *testing.T, s *linuxPatchService, repo *lpMemRepo, hosts string) *model.LinuxPatchRun {
	t.Helper()
	run := &model.LinuxPatchRun{
		ID: uuid.New(), OrgID: uuid.New(), Status: "queued", Mode: "patch", Workload: "generic",
		Hosts: hosts, RebootPolicy: "if_needed", DryRun: true,
	}
	if err := repo.Create(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	s.start(run, false)
	return run
}

func waitLPStatus(t *testing.T, repo *lpMemRepo, id uuid.UUID, want string) model.LinuxPatchRun {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if r := repo.get(id); r.Status == want {
			return r
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("status = %q, want %q", repo.get(id).Status, want)
	return model.LinuxPatchRun{}
}

func lpHostList(rs []model.LinuxPatchHostResult) string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Host)
	}
	return strings.Join(out, ",")
}

func lpPhase(r model.LinuxPatchRun, key string) model.LinuxPatchPhase {
	for _, p := range r.Phases {
		if p.Key == key {
			return p
		}
	}
	return model.LinuxPatchPhase{}
}

func TestLinuxPatch_PauseFinishesCurrentServerThenResumeFinishes(t *testing.T) {
	repo, hosts := newLPMemRepo(), newLPHosts()
	s := newLPSvc(repo, hosts)
	ctx := context.Background()
	run := startLPRun(t, s, repo, "a,b,c")

	if got := <-hosts.started; got != "a" {
		t.Fatalf("first server = %s", got)
	}
	// Pause while server a is being patched: a must finish, b must not start.
	if _, err := s.PauseRun(ctx, run.ID, run.OrgID); err != nil {
		t.Fatal(err)
	}
	if r := repo.get(run.ID); r.Status != "running" {
		t.Fatalf("status before the server finished = %q, want running", r.Status)
	}
	hosts.release <- struct{}{}
	paused := waitLPStatus(t, repo, run.ID, "paused")
	if hosts.done() != "a" {
		t.Fatalf("patched %s, want a only", hosts.done())
	}
	if lpHostList(paused.HostResults) != "a" {
		t.Fatalf("kept results %s", lpHostList(paused.HostResults))
	}
	if ex := lpPhase(paused, "execute"); ex.Status != "paused" || ex.Message != "Paused after server 1 of 3" {
		t.Fatalf("execute phase %+v", ex)
	}
	if paused.CompletedAt != nil || paused.ErrorMessage != nil {
		t.Fatalf("a paused run isn't finished: %+v", paused)
	}
	if repo.paused(run.ID) {
		t.Fatal("pause request should be cleared once paused")
	}

	// A server restart: a new instance over the same store resumes it.
	s2 := newLPSvc(repo, hosts)
	if _, err := s2.ResumeRun(ctx, run.ID, run.OrgID); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"b", "c"} {
		if got := <-hosts.started; got != want {
			t.Fatalf("resumed server = %s, want %s", got, want)
		}
		hosts.release <- struct{}{}
	}
	done := waitLPStatus(t, repo, run.ID, "completed")
	if hosts.done() != "a,b,c" {
		t.Fatalf("patched %s, a must not be patched twice", hosts.done())
	}
	if lpHostList(done.HostResults) != "a,b,c" {
		t.Fatalf("results %s", lpHostList(done.HostResults))
	}
	if ex := lpPhase(done, "execute"); ex.Status != "completed" || ex.Message != "3 host(s) processed" {
		t.Fatalf("execute phase %+v", ex)
	}
	if v := lpPhase(done, "verify"); v.Status != "completed" {
		t.Fatalf("verify phase %+v", v)
	}
	if done.Plan == nil || strings.Join(done.Plan.Order, ",") != "a,b,c" {
		t.Fatalf("plan %+v", done.Plan)
	}
}

func TestLinuxPatch_PauseRequestedOnAnotherReplica(t *testing.T) {
	repo, hosts := newLPMemRepo(), newLPHosts()
	s := newLPSvc(repo, hosts)
	other := newLPSvc(repo, hosts) // not executing this run
	run := startLPRun(t, s, repo, "a,b")

	<-hosts.started
	if _, err := other.PauseRun(context.Background(), run.ID, run.OrgID); err != nil {
		t.Fatal(err)
	}
	hosts.release <- struct{}{}
	paused := waitLPStatus(t, repo, run.ID, "paused")
	if lpHostList(paused.HostResults) != "a" || hosts.done() != "a" {
		t.Fatalf("results %s patched %s", lpHostList(paused.HostResults), hosts.done())
	}
}

func TestLinuxPatch_CancelPausedRun(t *testing.T) {
	repo, hosts := newLPMemRepo(), newLPHosts()
	s := newLPSvc(repo, hosts)
	ctx := context.Background()
	run := startLPRun(t, s, repo, "a,b")
	<-hosts.started
	_, _ = s.PauseRun(ctx, run.ID, run.OrgID)
	hosts.release <- struct{}{}
	waitLPStatus(t, repo, run.ID, "paused")

	if _, err := s.CancelRun(ctx, run.ID, run.OrgID); err != nil {
		t.Fatal(err)
	}
	r := repo.get(run.ID)
	if r.Status != "cancelled" || r.CompletedAt == nil {
		t.Fatalf("after stop: %+v", r)
	}
	var refused *agentmodule.RefusedError
	if _, err := s.ResumeRun(ctx, run.ID, run.OrgID); !errors.As(err, &refused) {
		t.Fatalf("resume of a stopped run: %v", err)
	}
}

func TestLinuxPatch_CancelRacingPauseEndsCancelled(t *testing.T) {
	repo, hosts := newLPMemRepo(), newLPHosts()
	s := newLPSvc(repo, hosts)
	other := newLPSvc(repo, hosts) // the stop arrives at another replica
	ctx := context.Background()
	run := startLPRun(t, s, repo, "a,b,c")
	<-hosts.started
	if _, err := s.PauseRun(ctx, run.ID, run.OrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := other.CancelRun(ctx, run.ID, run.OrgID); err != nil {
		t.Fatal(err)
	}
	hosts.release <- struct{}{}
	// The loop stops at the next server and keeps the stop, with its work.
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.mu.Lock()
		_, running := s.cancels[run.ID]
		s.mu.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("loop did not stop")
		}
		time.Sleep(5 * time.Millisecond)
	}
	r := repo.get(run.ID)
	if r.Status != "cancelled" {
		t.Fatalf("status %q, want cancelled", r.Status)
	}
	if lpHostList(r.HostResults) != "a" || hosts.done() != "a" {
		t.Fatalf("results %s patched %s", lpHostList(r.HostResults), hosts.done())
	}
}

func TestLinuxPatch_PauseRefusedWithoutSafePoint(t *testing.T) {
	repo := newLPMemRepo()
	s := newLPSvc(repo, newLPHosts())
	ctx := context.Background()
	for _, tc := range []struct{ mode, hosts string }{
		{"patch", "root@only.example"},
		{"plan", "a,b"},
	} {
		run := &model.LinuxPatchRun{ID: uuid.New(), OrgID: uuid.New(), Status: "running", Mode: tc.mode, Hosts: tc.hosts}
		_ = repo.Create(ctx, run)
		var refused *agentmodule.RefusedError
		if _, err := s.PauseRun(ctx, run.ID, run.OrgID); !errors.As(err, &refused) || refused.Reason == "" {
			t.Fatalf("%s %s: err = %v, want a refusal", tc.mode, tc.hosts, err)
		}
		if repo.paused(run.ID) {
			t.Fatal("a refused pause must not be recorded")
		}
	}

	m := linuxpatch.Module(s)
	if m.Pause == nil || m.Resume == nil || m.CanPause == nil {
		t.Fatal("Linux Patch should register Pause, Resume and CanPause")
	}
	single := &model.LinuxPatchRun{ID: uuid.New(), OrgID: uuid.New(), Status: "running", Mode: "patch", Hosts: "a"}
	multi := &model.LinuxPatchRun{ID: uuid.New(), OrgID: uuid.New(), Status: "running", Mode: "patch", Hosts: "a\nb"}
	_ = repo.Create(ctx, single)
	_ = repo.Create(ctx, multi)
	if m.CanPause(ctx, single.OrgID, single.ID) {
		t.Fatal("single-server run offered Pause")
	}
	if !m.CanPause(ctx, multi.OrgID, multi.ID) {
		t.Fatal("multi-server run not offered Pause")
	}
}
