package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/jobs"
	mw "github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
	"github.com/jobshout/server/internal/usage"
)

// Task controls: the actions the Tasks page offers on a task.
const (
	ControlPause  = "pause"
	ControlResume = "resume"
	ControlStop   = "stop"
	ControlDelete = "delete"
	// A stalled card (its run failed or went quiet): run the agent again from
	// the card's latest job, or give up and send the card back to todo.
	ControlRetry  = "retry"
	ControlCancel = "cancel"
)

// taskJobs is what Retry needs from the jobs service.
type taskJobs interface {
	LatestForBoardTask(ctx context.Context, orgID, taskID uuid.UUID) (*jobs.Job, error)
	Do(ctx context.Context, c jobs.Caller, id uuid.UUID, action string) (*jobs.Outcome, error)
}

type taskStore interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.Task, error)
	Delete(ctx context.Context, id uuid.UUID) error
	Transition(ctx context.Context, id uuid.UUID, status string, changedBy *uuid.UUID) error
}

type projectLookup interface {
	FindByID(ctx context.Context, id uuid.UUID) (*model.Project, error)
}

type auditRecorder interface {
	RecordAction(ctx context.Context, log *model.AuditLog) error
}

// TaskControlHandler serves pause, resume, stop and delete for a task, and
// works out which of them a caller may use on each task (Task.Controls).
//
// A task's live state is its newest run, so pause/resume/stop act on that run.
// A task launched by a specialist (Article Writer, Video Producer, ...) has no
// task run; Stop then goes through the Cancel the specialist registered.
//
// Who may act: an org admin on any task in the org; anyone else only on a task
// they created, are assigned to, or launched the current run of. Viewers and
// finance users never. Tasks in another org are a 404, not a 403.
type TaskControlHandler struct {
	tasks    taskStore
	projects projectLookup
	runs     service.TaskRunControl
	audit    auditRecorder
	logger   *zap.Logger
	jobs     taskJobs
}

// SetJobs enables Retry on stalled cards.
func (h *TaskControlHandler) SetJobs(j taskJobs) { h.jobs = j }

func NewTaskControlHandler(tasks taskStore, projects projectLookup, runs service.TaskRunControl, audit auditRecorder, logger *zap.Logger) *TaskControlHandler {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &TaskControlHandler{tasks: tasks, projects: projects, runs: runs, audit: audit, logger: logger}
}

type caller struct {
	orgID  uuid.UUID
	userID *uuid.UUID
	role   string
}

func callerFrom(r *http.Request) (caller, bool) {
	orgID, err := uuid.Parse(mw.GetOrgID(r.Context()))
	if err != nil {
		return caller{}, false
	}
	return caller{orgID: orgID, userID: optionalUserID(r), role: mw.GetRole(r.Context())}, true
}

// mayControl is the ownership rule above, for a task already known to be in
// the caller's org.
func mayControl(c caller, t *model.Task) bool {
	switch c.role {
	case "admin":
		return true
	case "viewer", "finance":
		return false
	}
	if c.userID == nil {
		return false
	}
	for _, owner := range []*uuid.UUID{t.CreatedBy, t.AssignedUserID, t.LastRunRequestedBy} {
		if owner != nil && *owner == *c.userID {
			return true
		}
	}
	return false
}

// specialistRun is the run a specialist launched for this task and the Cancel
// its module registered; ok is false for a generic task or one whose
// specialist can't be stopped.
func specialistRun(t *model.Task) (runID uuid.UUID, cancel func(context.Context, uuid.UUID, uuid.UUID) error, ok bool) {
	kind, _ := t.Metadata[model.TaskMetaLaunchKind].(string)
	if kind == "" || kind == "task_run" {
		return uuid.Nil, nil, false
	}
	raw, _ := t.Metadata[model.TaskMetaRunID].(string)
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, nil, false
	}
	mod, found := agentmodule.Lookup(kind)
	if !found || mod.Cancel == nil {
		return uuid.Nil, nil, false
	}
	return id, mod.Cancel, true
}

// ControlsFor lists the actions allowed on t right now. may is whether the
// caller passes the ownership rule.
func ControlsFor(t *model.Task, may bool) []string {
	if !may {
		return nil
	}
	if t.Status == "stalled" {
		return []string{ControlRetry, ControlCancel, ControlDelete}
	}
	if t.LastRunStatus != nil {
		pending := t.LastRunControl != nil && *t.LastRunControl != ""
		switch *t.LastRunStatus {
		case model.TaskRunStatusRunning:
			if pending {
				return []string{ControlStop, ControlDelete}
			}
			return []string{ControlPause, ControlStop, ControlDelete}
		case model.TaskRunStatusPaused:
			return []string{ControlResume, ControlStop, ControlDelete}
		case model.TaskRunStatusQueued, model.TaskRunStatusAwaitingApproval:
			return []string{ControlStop, ControlDelete}
		}
		return []string{ControlDelete}
	}
	if _, _, ok := specialistRun(t); ok && t.Status == "in_progress" {
		return []string{ControlStop, ControlDelete}
	}
	return []string{ControlDelete}
}

// Decorate fills Controls on tasks for the request's caller.
func (h *TaskControlHandler) Decorate(r *http.Request, tasks []model.Task) {
	c, ok := callerFrom(r)
	if !ok {
		return
	}
	for i := range tasks {
		tasks[i].Controls = ControlsFor(&tasks[i], mayControl(c, &tasks[i]))
	}
}

// load resolves the task in the URL for the caller, writing the error
// response itself when it returns ok=false.
func (h *TaskControlHandler) load(w http.ResponseWriter, r *http.Request) (*model.Task, caller, bool) {
	c, ok := callerFrom(r)
	if !ok {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return nil, c, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid task ID")
		return nil, c, false
	}
	task, err := h.tasks.GetByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, service.ErrTaskNotFound) {
			RespondError(w, http.StatusNotFound, "task not found")
		} else {
			RespondError(w, http.StatusInternalServerError, "failed to load task")
		}
		return nil, c, false
	}
	project, err := h.projects.FindByID(r.Context(), task.ProjectID)
	if err != nil || project == nil || project.OrgID != c.orgID {
		RespondError(w, http.StatusNotFound, "task not found")
		return nil, c, false
	}
	if !mayControl(c, task) {
		RespondError(w, http.StatusForbidden, "You can only control tasks you created or launched. Ask an admin.")
		return nil, c, false
	}
	return task, c, true
}

// Pause POST /api/v1/tasks/{taskID}/pause
func (h *TaskControlHandler) Pause(w http.ResponseWriter, r *http.Request) {
	h.runAction(w, r, ControlPause, func(ctx context.Context, run *model.TaskRun, _ caller) (*model.TaskRun, error) {
		return h.runs.PauseRun(ctx, run)
	})
}

// Resume POST /api/v1/tasks/{taskID}/resume
func (h *TaskControlHandler) Resume(w http.ResponseWriter, r *http.Request) {
	h.runAction(w, r, ControlResume, func(ctx context.Context, run *model.TaskRun, _ caller) (*model.TaskRun, error) {
		return h.runs.ResumeRun(ctx, run)
	})
}

// Stop POST /api/v1/tasks/{taskID}/stop
func (h *TaskControlHandler) Stop(w http.ResponseWriter, r *http.Request) {
	task, c, ok := h.load(w, r)
	if !ok {
		return
	}
	// A specialist's task has no task run: stop its own run.
	if task.LastRunStatus == nil {
		if err := h.stopSpecialist(r.Context(), task, c); err != nil {
			h.respondControlError(w, err)
			return
		}
		h.record(r, c, task, ControlStop, task.Status, "todo", nil)
		h.respondTask(w, r, task.ID)
		return
	}
	h.runAction(w, r, ControlStop, func(ctx context.Context, run *model.TaskRun, c caller) (*model.TaskRun, error) {
		return h.runs.StopRun(ctx, run, c.userID)
	})
}

// Retry POST /api/v1/tasks/{taskID}/retry: a stalled card runs its agent
// again, as a new job from the card's latest one (same input). The board
// sync moves the card back to in progress once the new job is running.
func (h *TaskControlHandler) Retry(w http.ResponseWriter, r *http.Request) {
	task, c, ok := h.load(w, r)
	if !ok {
		return
	}
	if task.Status != "stalled" {
		RespondError(w, http.StatusConflict, "Only a stalled task can be retried.")
		return
	}
	if h.jobs == nil {
		RespondError(w, http.StatusServiceUnavailable, "Retry isn't available right now.")
		return
	}
	j, err := h.jobs.LatestForBoardTask(r.Context(), c.orgID, task.ID)
	if err != nil {
		if errors.Is(err, jobs.ErrNotFound) {
			RespondError(w, http.StatusConflict, "There is no earlier run to retry. Run the agent from the card instead.")
			return
		}
		RespondError(w, http.StatusInternalServerError, "failed to find the task's last run")
		return
	}
	// The card passed the ownership rule; the job retry runs as an admin of
	// the org so a job started by a teammate can be retried too.
	jc := jobs.Caller{OrgID: c.orgID, UserID: c.userID, Role: "admin"}
	if _, err := h.jobs.Do(r.Context(), jc, j.ID, "retry"); err != nil {
		RespondError(w, http.StatusConflict, "Couldn't retry: "+err.Error())
		return
	}
	if err := h.tasks.Transition(r.Context(), task.ID, "in_progress", c.userID); err != nil {
		h.logger.Warn("retry: card not moved", zap.String("task_id", task.ID.String()), zap.Error(err))
	}
	h.record(r, c, task, ControlRetry, task.Status, "in_progress", &j.ID)
	h.respondTask(w, r, task.ID)
}

// Cancel POST /api/v1/tasks/{taskID}/cancel: give up on a stalled card and
// send it back to todo. Nothing is running, so there is nothing to stop.
func (h *TaskControlHandler) Cancel(w http.ResponseWriter, r *http.Request) {
	task, c, ok := h.load(w, r)
	if !ok {
		return
	}
	if task.Status != "stalled" {
		RespondError(w, http.StatusConflict, "Only a stalled task can be cancelled; stop a running one instead.")
		return
	}
	if err := h.tasks.Transition(r.Context(), task.ID, "todo", c.userID); err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to move the task")
		return
	}
	h.record(r, c, task, ControlCancel, task.Status, "todo", nil)
	h.respondTask(w, r, task.ID)
}

// Delete DELETE /api/v1/tasks/{taskID} — stops an active run first, so no
// agent keeps working (and spending) on a task that no longer exists.
func (h *TaskControlHandler) Delete(w http.ResponseWriter, r *http.Request) {
	task, c, ok := h.load(w, r)
	if !ok {
		return
	}
	before := task.Status
	var runID *uuid.UUID
	if task.LastRunStatus != nil && model.IsActiveRunStatus(*task.LastRunStatus) {
		run, err := h.runs.LatestRun(r.Context(), task.ID)
		if err != nil {
			RespondError(w, http.StatusInternalServerError, "failed to load the task's run")
			return
		}
		if run != nil {
			runID = &run.ID
			before = run.Status
			if _, err := h.runs.StopRun(r.Context(), run, c.userID); err != nil && !service.IsInvalidRunTransition(err) {
				RespondError(w, http.StatusInternalServerError, "failed to stop the task's run before deleting it")
				return
			}
		}
	} else if task.Status == "in_progress" {
		if err := h.stopSpecialist(r.Context(), task, c); err != nil && !errors.Is(err, errNothingToStop) {
			h.logger.Warn("delete: specialist stop failed; deleting anyway",
				zap.String("task_id", task.ID.String()), zap.Error(err))
		}
	}
	if err := h.tasks.Delete(r.Context(), task.ID); err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to delete task")
		return
	}
	h.record(r, c, task, ControlDelete, before, "deleted", runID)
	RespondJSON(w, http.StatusNoContent, nil)
}

var errNothingToStop = errors.New("this task has no run to stop")

func (h *TaskControlHandler) stopSpecialist(ctx context.Context, task *model.Task, c caller) error {
	runID, cancel, ok := specialistRun(task)
	if !ok || task.Status != "in_progress" {
		return errNothingToStop
	}
	if err := cancel(ctx, c.orgID, runID); err != nil {
		return fmt.Errorf("stop %s run: %w", task.Metadata[model.TaskMetaLaunchKind], err)
	}
	return h.tasks.Transition(ctx, task.ID, "todo", c.userID)
}

type runActionFunc func(ctx context.Context, run *model.TaskRun, c caller) (*model.TaskRun, error)

func (h *TaskControlHandler) runAction(w http.ResponseWriter, r *http.Request, action string, act runActionFunc) {
	task, c, ok := h.load(w, r)
	if !ok {
		return
	}
	run, err := h.runs.LatestRun(r.Context(), task.ID)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to load the task's run")
		return
	}
	if run == nil {
		RespondError(w, http.StatusConflict, "This task has not been run, so there is nothing to "+action+".")
		return
	}
	before := run.Status
	updated, err := act(r.Context(), run, c)
	if err != nil {
		h.respondControlError(w, err)
		return
	}
	after := updated.Status
	if action == ControlPause {
		after = "pausing"
	}
	h.record(r, c, task, action, before, after, &run.ID)
	h.respondTask(w, r, task.ID)
}

func (h *TaskControlHandler) respondControlError(w http.ResponseWriter, err error) {
	switch {
	case service.IsInvalidRunTransition(err):
		RespondError(w, http.StatusConflict, err.Error())
	case errors.Is(err, errNothingToStop):
		RespondError(w, http.StatusConflict, "This task isn't running, so there is nothing to stop.")
	default:
		h.logger.Error("task control failed", zap.Error(err))
		RespondError(w, http.StatusInternalServerError, "The action failed. Try again.")
	}
}

// respondTask answers with the task as it is now, controls included.
func (h *TaskControlHandler) respondTask(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	task, err := h.tasks.GetByID(r.Context(), id)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to load task")
		return
	}
	one := []model.Task{*task}
	h.Decorate(r, one)
	RespondJSON(w, http.StatusOK, one[0])
}

// record writes the audit trail: who did what to which task, when (the row's
// created_at). Never fails the request.
func (h *TaskControlHandler) record(r *http.Request, c caller, task *model.Task, action, from, to string, runID *uuid.UUID) {
	usage.DescribeTask(r.Context(), task.ID.String(), task.Title)
	if action == "stop" || action == "delete" {
		usage.EndTask(task.ID, usage.StatusCancelled, "stopped by a user")
	}
	meta := map[string]any{"title": task.Title}
	if runID != nil {
		meta["run_id"] = runID.String()
	}
	var ip *string
	if host := clientHost(r); host != "" {
		ip = &host
	}
	id := task.ID
	entry := &model.AuditLog{
		OrgID:      c.orgID,
		UserID:     c.userID,
		Action:     "task." + action,
		Resource:   "task",
		ResourceID: &id,
		OldValue:   map[string]any{"status": from},
		NewValue:   map[string]any{"status": to},
		Metadata:   meta,
		IPAddress:  ip,
	}
	h.logger.Info("task control",
		zap.String("action", action),
		zap.String("task_id", task.ID.String()),
		zap.Stringp("run_id", uuidString(runID)),
		zap.Stringp("user_id", uuidString(c.userID)),
		zap.String("from", from), zap.String("to", to))
	if h.audit == nil {
		return
	}
	if err := h.audit.RecordAction(context.WithoutCancel(r.Context()), entry); err != nil {
		h.logger.Warn("task control: audit write failed", zap.Error(err))
	}
}

func uuidString(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

// clientHost is the caller's address without the port; audit_logs.ip_address
// holds 45 characters.
func clientHost(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		first := strings.TrimSpace(strings.Split(fwd, ",")[0])
		if len(first) <= 45 {
			return first
		}
	}
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > 0 && !strings.HasSuffix(host, "]") {
		host = host[:i]
	}
	if len(host) > 45 {
		return ""
	}
	return strings.Trim(host, "[]")
}
