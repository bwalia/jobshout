package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
)

type ctlTasks struct {
	task    *model.Task
	deleted bool
	moved   string
}

func (s *ctlTasks) GetByID(context.Context, uuid.UUID) (*model.Task, error) {
	if s.task == nil || s.deleted {
		return nil, service.ErrTaskNotFound
	}
	cp := *s.task
	return &cp, nil
}
func (s *ctlTasks) Delete(context.Context, uuid.UUID) error { s.deleted = true; return nil }
func (s *ctlTasks) Transition(_ context.Context, _ uuid.UUID, status string, _ *uuid.UUID) error {
	s.moved = status
	s.task.Status = status
	return nil
}

type ctlProjects struct{ org uuid.UUID }

func (p ctlProjects) FindByID(_ context.Context, id uuid.UUID) (*model.Project, error) {
	return &model.Project{ID: id, OrgID: p.org}, nil
}

// fakeRunCtl applies the same transition rules as the service, on one run,
// and mirrors the run's status onto the task as the list query would.
type fakeRunCtl struct {
	run   *model.TaskRun
	task  *model.Task
	calls []string
}

func (f *fakeRunCtl) LatestRun(context.Context, uuid.UUID) (*model.TaskRun, error) {
	if f.run == nil {
		return nil, nil
	}
	cp := *f.run
	return &cp, nil
}
func (f *fakeRunCtl) CanPause(context.Context, *model.TaskRun) bool { return true }
func (f *fakeRunCtl) set(status string) (*model.TaskRun, error) {
	f.run.Status = status
	f.task.LastRunStatus = &status
	cp := *f.run
	return &cp, nil
}
func (f *fakeRunCtl) PauseRun(_ context.Context, r *model.TaskRun) (*model.TaskRun, error) {
	f.calls = append(f.calls, "pause")
	if r.Status != model.TaskRunStatusRunning {
		return nil, &service.ErrInvalidRunTransition{Reason: "Only a running task can be paused; this one is " + r.Status + "."}
	}
	p := "pause"
	f.task.LastRunControl = &p
	return f.set(model.TaskRunStatusRunning)
}
func (f *fakeRunCtl) ResumeRun(_ context.Context, r *model.TaskRun) (*model.TaskRun, error) {
	f.calls = append(f.calls, "resume")
	if r.Status != model.TaskRunStatusPaused {
		return nil, &service.ErrInvalidRunTransition{Reason: "Only a paused task can be resumed."}
	}
	return f.set(model.TaskRunStatusQueued)
}
func (f *fakeRunCtl) StopRun(_ context.Context, r *model.TaskRun, _ *uuid.UUID) (*model.TaskRun, error) {
	f.calls = append(f.calls, "stop")
	if !model.IsActiveRunStatus(r.Status) {
		return nil, &service.ErrInvalidRunTransition{Reason: "This task has already finished."}
	}
	return f.set(model.TaskRunStatusStopped)
}

type memAudit struct{ logs []model.AuditLog }

func (a *memAudit) RecordAction(_ context.Context, l *model.AuditLog) error {
	a.logs = append(a.logs, *l)
	return nil
}

type ctlFixture struct {
	org, owner uuid.UUID
	task       *model.Task
	tasks      *ctlTasks
	runs       *fakeRunCtl
	audit      *memAudit
	h          *TaskControlHandler
}

func newCtlFixture(runStatus string) *ctlFixture {
	f := &ctlFixture{org: uuid.New(), owner: uuid.New(), audit: &memAudit{}}
	f.task = &model.Task{ID: uuid.New(), ProjectID: uuid.New(), Title: "Write report", Status: "in_progress", CreatedBy: &f.owner}
	f.runs = &fakeRunCtl{task: f.task}
	if runStatus != "" {
		s := runStatus
		f.task.LastRunStatus = &s
		f.runs.run = &model.TaskRun{ID: uuid.New(), TaskID: f.task.ID, Status: runStatus}
	}
	f.tasks = &ctlTasks{task: f.task}
	f.h = NewTaskControlHandler(f.tasks, ctlProjects{org: f.org}, f.runs, f.audit, zap.NewNop())
	return f
}

type as struct {
	org  uuid.UUID
	user uuid.UUID
	role string
}

func (f *ctlFixture) do(method, action string, who as) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.Delete("/tasks/{taskID}", f.h.Delete)
	r.Post("/tasks/{taskID}/pause", f.h.Pause)
	r.Post("/tasks/{taskID}/resume", f.h.Resume)
	r.Post("/tasks/{taskID}/stop", f.h.Stop)
	r.Post("/tasks/{taskID}/retry", f.h.Retry)
	r.Post("/tasks/{taskID}/cancel", f.h.Cancel)
	path := "/tasks/" + f.task.ID.String()
	if action != "" {
		path += "/" + action
	}
	req := httptest.NewRequest(method, path, nil)
	ctx := context.WithValue(req.Context(), middleware.ContextKeyOrgID, who.org.String())
	ctx = context.WithValue(ctx, middleware.ContextKeyUserID, who.user.String())
	ctx = context.WithValue(ctx, middleware.ContextKeyRole, who.role)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req.WithContext(ctx))
	return rr
}

func (f *ctlFixture) asOwner() as { return as{org: f.org, user: f.owner, role: "member"} }

func decodeTask(t *testing.T, rr *httptest.ResponseRecorder) model.Task {
	t.Helper()
	var task model.Task
	if err := json.Unmarshal(rr.Body.Bytes(), &task); err != nil {
		t.Fatalf("decode %q: %v", rr.Body.String(), err)
	}
	return task
}

func TestTaskControl_PauseResumeStop(t *testing.T) {
	f := newCtlFixture(model.TaskRunStatusRunning)

	rr := f.do(http.MethodPost, "pause", f.asOwner())
	if rr.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rr.Code, rr.Body)
	}
	got := decodeTask(t, rr)
	if got.LastRunControl == nil || *got.LastRunControl != "pause" {
		t.Fatal("pause answer should show the pending pause")
	}
	if !reflect.DeepEqual(got.Controls, []string{"stop", "delete"}) {
		t.Fatalf("controls while pausing: %v", got.Controls)
	}

	// The loop acts on it.
	f.runs.run.Status = model.TaskRunStatusPaused
	paused := model.TaskRunStatusPaused
	f.task.LastRunStatus, f.task.LastRunControl = &paused, nil

	rr = f.do(http.MethodPost, "resume", f.asOwner())
	if rr.Code != http.StatusOK || *decodeTask(t, rr).LastRunStatus != model.TaskRunStatusQueued {
		t.Fatalf("resume: %d %s", rr.Code, rr.Body)
	}

	rr = f.do(http.MethodPost, "stop", f.asOwner())
	if rr.Code != http.StatusOK {
		t.Fatalf("stop: %d %s", rr.Code, rr.Body)
	}
	if got := decodeTask(t, rr); *got.LastRunStatus != "stopped" || !reflect.DeepEqual(got.Controls, []string{"delete"}) {
		t.Fatalf("after stop: %v %v", *got.LastRunStatus, got.Controls)
	}

	var actions []string
	for _, l := range f.audit.logs {
		actions = append(actions, l.Action)
		if l.UserID == nil || *l.UserID != f.owner || l.ResourceID == nil || *l.ResourceID != f.task.ID {
			t.Fatalf("audit row lacks who/which: %+v", l)
		}
	}
	if !reflect.DeepEqual(actions, []string{"task.pause", "task.resume", "task.stop"}) {
		t.Fatalf("audit actions %v", actions)
	}
}

func TestTaskControl_InvalidTransitionIs409(t *testing.T) {
	for _, tc := range []struct{ status, action string }{
		{model.TaskRunStatusCompleted, "pause"},
		{model.TaskRunStatusRunning, "resume"},
		{model.TaskRunStatusFailed, "stop"},
		{model.TaskRunStatusQueued, "pause"},
	} {
		f := newCtlFixture(tc.status)
		rr := f.do(http.MethodPost, tc.action, f.asOwner())
		if rr.Code != http.StatusConflict {
			t.Fatalf("%s on %s: %d, want 409", tc.action, tc.status, rr.Code)
		}
		var body map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &body)
		if len(f.audit.logs) != 0 {
			t.Fatalf("%s on %s: a refused action was audited", tc.action, tc.status)
		}
	}
}

func TestTaskControl_NoRunIs409(t *testing.T) {
	f := newCtlFixture("")
	if rr := f.do(http.MethodPost, "pause", f.asOwner()); rr.Code != http.StatusConflict {
		t.Fatalf("pause with no run: %d", rr.Code)
	}
	if rr := f.do(http.MethodPost, "stop", f.asOwner()); rr.Code != http.StatusConflict {
		t.Fatalf("stop with no run: %d", rr.Code)
	}
}

func TestTaskControl_Access(t *testing.T) {
	f := newCtlFixture(model.TaskRunStatusRunning)
	stranger := uuid.New()

	cases := []struct {
		name string
		who  as
		want int
	}{
		{"other org", as{org: uuid.New(), user: f.owner, role: "admin"}, http.StatusNotFound},
		{"member, not owner", as{org: f.org, user: stranger, role: "member"}, http.StatusForbidden},
		{"viewer who created it", as{org: f.org, user: f.owner, role: "viewer"}, http.StatusForbidden},
		{"admin, not owner", as{org: f.org, user: stranger, role: "admin"}, http.StatusOK},
		{"owner", f.asOwner(), http.StatusOK},
	}
	for _, tc := range cases {
		f.runs.run.Status = model.TaskRunStatusRunning
		rr := f.do(http.MethodPost, "stop", tc.who)
		if rr.Code != tc.want {
			t.Fatalf("%s: %d, want %d (%s)", tc.name, rr.Code, tc.want, rr.Body)
		}
	}
	// Another org can't delete either.
	if rr := f.do(http.MethodDelete, "", as{org: uuid.New(), user: f.owner, role: "admin"}); rr.Code != http.StatusNotFound || f.tasks.deleted {
		t.Fatalf("cross-org delete: %d, deleted=%v", rr.Code, f.tasks.deleted)
	}
}

func TestTaskControl_UnknownTaskIs404(t *testing.T) {
	f := newCtlFixture(model.TaskRunStatusRunning)
	f.tasks.task = nil
	if rr := f.do(http.MethodPost, "pause", f.asOwner()); rr.Code != http.StatusNotFound {
		t.Fatalf("got %d", rr.Code)
	}
}

// Deleting a task with a live run stops the run first, then deletes, and
// audits it.
func TestTaskControl_DeleteStopsActiveRunFirst(t *testing.T) {
	f := newCtlFixture(model.TaskRunStatusPaused)
	rr := f.do(http.MethodDelete, "", f.asOwner())
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rr.Code, rr.Body)
	}
	if !reflect.DeepEqual(f.runs.calls, []string{"stop"}) || !f.tasks.deleted {
		t.Fatalf("calls %v, deleted %v", f.runs.calls, f.tasks.deleted)
	}
	if len(f.audit.logs) != 1 || f.audit.logs[0].Action != "task.delete" || f.audit.logs[0].OldValue["status"] != "paused" {
		t.Fatalf("audit %+v", f.audit.logs)
	}
}

func TestTaskControl_DeleteFinishedTaskDoesNotStop(t *testing.T) {
	f := newCtlFixture(model.TaskRunStatusCompleted)
	if rr := f.do(http.MethodDelete, "", f.asOwner()); rr.Code != http.StatusNoContent || !f.tasks.deleted {
		t.Fatalf("delete: %d", rr.Code)
	}
	if len(f.runs.calls) != 0 {
		t.Fatalf("stopped a finished run: %v", f.runs.calls)
	}
}

// A specialist's task (no task run) stops through the Cancel its module
// registered, and goes back to To Do.
func TestTaskControl_StopSpecialistRun(t *testing.T) {
	const kind = "test_specialist_stoppable"
	var cancelled uuid.UUID
	agentmodule.Register(agentmodule.Module{
		Builtin: kind,
		Cancel: func(_ context.Context, _ uuid.UUID, runID uuid.UUID) error {
			cancelled = runID
			return nil
		},
	})
	f := newCtlFixture("")
	runID := uuid.New()
	f.task.Metadata = map[string]any{model.TaskMetaLaunchKind: kind, model.TaskMetaRunID: runID.String()}

	if got := ControlsFor(f.task, true); !reflect.DeepEqual(got, []string{"stop", "delete"}) {
		t.Fatalf("specialist controls %v", got)
	}
	rr := f.do(http.MethodPost, "stop", f.asOwner())
	if rr.Code != http.StatusOK || cancelled != runID || f.tasks.moved != "todo" {
		t.Fatalf("stop: %d, cancelled %v, moved %q", rr.Code, cancelled, f.tasks.moved)
	}
}

func TestControlsFor(t *testing.T) {
	pause := "pause"
	cases := []struct {
		status  string
		control *string
		want    []string
	}{
		{model.TaskRunStatusRunning, nil, []string{"pause", "stop", "delete"}},
		{model.TaskRunStatusRunning, &pause, []string{"stop", "delete"}},
		{model.TaskRunStatusPaused, nil, []string{"resume", "stop", "delete"}},
		{model.TaskRunStatusQueued, nil, []string{"stop", "delete"}},
		{model.TaskRunStatusAwaitingApproval, nil, []string{"stop", "delete"}},
		{model.TaskRunStatusStopped, nil, []string{"delete"}},
		{model.TaskRunStatusCompleted, nil, []string{"delete"}},
		{model.TaskRunStatusFailed, nil, []string{"delete"}},
	}
	for _, tc := range cases {
		s := tc.status
		got := ControlsFor(&model.Task{LastRunStatus: &s, LastRunControl: tc.control}, true)
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s: %v, want %v", tc.status, got, tc.want)
		}
	}
	if got := ControlsFor(&model.Task{}, true); !reflect.DeepEqual(got, []string{"delete"}) {
		t.Fatalf("never run: %v", got)
	}
	s := model.TaskRunStatusRunning
	if got := ControlsFor(&model.Task{LastRunStatus: &s}, false); got != nil {
		t.Fatalf("caller who may not act: %v", got)
	}
}

type fakeTaskJobs struct {
	latest  *jobs.Job
	retried []uuid.UUID
}

func (f *fakeTaskJobs) LatestForBoardTask(context.Context, uuid.UUID, uuid.UUID) (*jobs.Job, error) {
	if f.latest == nil {
		return nil, jobs.ErrNotFound
	}
	return f.latest, nil
}
func (f *fakeTaskJobs) Do(_ context.Context, _ jobs.Caller, id uuid.UUID, action string) (*jobs.Outcome, error) {
	if action == "retry" {
		f.retried = append(f.retried, id)
	}
	return &jobs.Outcome{}, nil
}

// A stalled card offers Retry and Cancel. Retry re-runs its latest job and
// puts the card back in progress; Cancel sends it to todo.
func TestTaskControl_StalledRetryAndCancel(t *testing.T) {
	f := newCtlFixture("")
	f.task.Status = "stalled"
	if got := ControlsFor(f.task, true); len(got) != 3 || got[0] != ControlRetry || got[1] != ControlCancel {
		t.Fatalf("stalled controls: %v", got)
	}
	fj := &fakeTaskJobs{latest: &jobs.Job{ID: uuid.New()}}
	f.h.SetJobs(fj)
	rr := f.do("POST", "retry", f.asOwner())
	if rr.Code != 200 || len(fj.retried) != 1 || fj.retried[0] != fj.latest.ID || f.tasks.moved != "in_progress" {
		t.Fatalf("retry: %d %s retried=%v moved=%s", rr.Code, rr.Body, fj.retried, f.tasks.moved)
	}
	// Retry and Cancel are only for stalled cards.
	if rr := f.do("POST", "cancel", f.asOwner()); rr.Code != 409 {
		t.Fatalf("cancel on an in-progress card: want 409, got %d", rr.Code)
	}
	f.task.Status = "stalled"
	if rr := f.do("POST", "cancel", f.asOwner()); rr.Code != 200 || f.tasks.moved != "todo" {
		t.Fatalf("cancel: %d moved=%s", rr.Code, f.tasks.moved)
	}
	// No earlier job: say so instead of failing quietly.
	f.task.Status = "stalled"
	f.h.SetJobs(&fakeTaskJobs{})
	if rr := f.do("POST", "retry", f.asOwner()); rr.Code != 409 {
		t.Fatalf("retry without a job: want 409, got %d", rr.Code)
	}
	// Someone with no claim on the card can't do either.
	stranger := as{org: f.org, user: uuid.New(), role: "member"}
	if rr := f.do("POST", "cancel", stranger); rr.Code != 403 {
		t.Fatalf("stranger cancel: want 403, got %d", rr.Code)
	}
}
