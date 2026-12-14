package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/jobs"
	mw "github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/usage"
)

// JobHandler serves the Tasks menu: every piece of work a user started, with
// pause, resume, stop, retry and delete.
//
// Users see and control their own jobs; an org admin sees and controls every
// job in the org (?scope=all lists them). Viewers and finance users can look
// but not press buttons. Another org's job, or another user's for a non-admin,
// is a 404.
type JobHandler struct {
	svc    *jobs.Service
	audit  auditRecorder
	logger *zap.Logger
}

// NewJobHandler returns a JobHandler.
func NewJobHandler(svc *jobs.Service, audit auditRecorder, logger *zap.Logger) *JobHandler {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &JobHandler{svc: svc, audit: audit, logger: logger}
}

func jobCaller(r *http.Request) (jobs.Caller, bool) {
	orgID, err := uuid.Parse(mw.GetOrgID(r.Context()))
	if err != nil {
		return jobs.Caller{}, false
	}
	return jobs.Caller{OrgID: orgID, UserID: optionalUserID(r), Role: mw.GetRole(r.Context())}, true
}

// List handles GET /jobs?status=&source=&type=&search=&from=&to=&page=&limit=&scope=all
func (h *JobHandler) List(w http.ResponseWriter, r *http.Request) {
	c, ok := jobCaller(r)
	if !ok {
		RespondError(w, http.StatusUnauthorized, "Sign in again.")
		return
	}
	q := r.URL.Query()
	f := jobs.Filter{
		Source: strings.TrimSpace(q.Get("source")),
		Type:   strings.TrimSpace(q.Get("type")),
		Search: strings.TrimSpace(q.Get("search")),
	}
	for _, s := range strings.Split(q.Get("status"), ",") {
		s = strings.TrimSpace(s)
		if s == "" || s == "all" {
			continue
		}
		if !jobs.ValidStatus(s) {
			RespondError(w, http.StatusBadRequest, "Unknown status "+strconv.Quote(s)+".")
			return
		}
		f.Statuses = append(f.Statuses, s)
	}
	if v := strings.TrimSpace(q.Get("agent_id")); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			RespondError(w, http.StatusBadRequest, "agent_id must be an agent's id.")
			return
		}
		f.AgentID = &id
	}
	var err error
	if f.From, err = parseDay(q.Get("from"), false); err != nil {
		RespondError(w, http.StatusBadRequest, "from must be a date (YYYY-MM-DD) or a time.")
		return
	}
	if f.To, err = parseDay(q.Get("to"), true); err != nil {
		RespondError(w, http.StatusBadRequest, "to must be a date (YYYY-MM-DD) or a time.")
		return
	}
	f.Page, _ = strconv.Atoi(q.Get("page"))
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	page, err := h.svc.List(r.Context(), c, f, q.Get("scope") == "all")
	if err != nil {
		h.fail(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, page)
}

// Throughput handles GET /jobs/throughput?days=7&tz=Europe/London[&scope=all]:
// jobs finished per day, a zero for every quiet day. Same scope as List.
func (h *JobHandler) Throughput(w http.ResponseWriter, r *http.Request) {
	c, ok := jobCaller(r)
	if !ok {
		RespondError(w, http.StatusUnauthorized, "Sign in again.")
		return
	}
	q := r.URL.Query()
	days := 7
	if v := q.Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > jobs.MaxThroughputDays {
			RespondError(w, http.StatusBadRequest, fmt.Sprintf("days must be 1 to %d.", jobs.MaxThroughputDays))
			return
		}
		days = n
	}
	loc := time.UTC
	if tz := strings.TrimSpace(q.Get("tz")); tz != "" {
		l, err := time.LoadLocation(tz)
		if err != nil {
			RespondError(w, http.StatusBadRequest, "tz must be an IANA time zone, such as Europe/London.")
			return
		}
		loc = l
	}
	out, err := h.svc.Throughput(r.Context(), c, q.Get("scope") == "all", days, loc, time.Now())
	if err != nil {
		h.fail(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, map[string]any{"data": out})
}

// UsageByAgent serves GET /jobs/agents: per agent, when it last ran and how
// often, from the jobs table (?scope=all for an admin's whole org).
func (h *JobHandler) UsageByAgent(w http.ResponseWriter, r *http.Request) {
	c, ok := jobCaller(r)
	if !ok {
		RespondError(w, http.StatusUnauthorized, "Sign in again.")
		return
	}
	out, err := h.svc.UsageByAgent(r.Context(), c, r.URL.Query().Get("scope") == "all")
	if err != nil {
		h.fail(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, map[string]any{"data": out})
}

// parseDay reads a date or an RFC 3339 time. A bare date as an upper bound
// means the end of that day.
func parseDay(s string, end bool) (*time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return &t, nil
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return nil, err
	}
	if end {
		t = t.Add(24 * time.Hour)
	}
	return &t, nil
}

// Summary handles GET /jobs/summary?since=<time>: the running count for the
// menu badge and the jobs finished since the last poll, for toasts.
func (h *JobHandler) Summary(w http.ResponseWriter, r *http.Request) {
	c, ok := jobCaller(r)
	if !ok {
		RespondError(w, http.StatusUnauthorized, "Sign in again.")
		return
	}
	var since *time.Time
	if v := r.URL.Query().Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			RespondError(w, http.StatusBadRequest, "since must be an RFC 3339 time.")
			return
		}
		since = &t
	}
	sum, err := h.svc.Summary(r.Context(), c, since)
	if err != nil {
		h.fail(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, sum)
}

// Get handles GET /jobs/{jobID}.
func (h *JobHandler) Get(w http.ResponseWriter, r *http.Request) {
	c, id, ok := h.target(w, r)
	if !ok {
		return
	}
	j, err := h.svc.Get(r.Context(), c, id)
	if err != nil {
		h.fail(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, j)
}

// Events handles GET /jobs/{jobID}/events: the job's history.
func (h *JobHandler) Events(w http.ResponseWriter, r *http.Request) {
	c, id, ok := h.target(w, r)
	if !ok {
		return
	}
	evs, err := h.svc.Events(r.Context(), c, id)
	if err != nil {
		h.fail(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, map[string]any{"data": evs})
}

func (h *JobHandler) Pause(w http.ResponseWriter, r *http.Request)  { h.act(w, r, jobs.ActionPause) }
func (h *JobHandler) Resume(w http.ResponseWriter, r *http.Request) { h.act(w, r, jobs.ActionResume) }
func (h *JobHandler) Stop(w http.ResponseWriter, r *http.Request)   { h.act(w, r, jobs.ActionStop) }
func (h *JobHandler) Retry(w http.ResponseWriter, r *http.Request)  { h.act(w, r, jobs.ActionRetry) }
func (h *JobHandler) Delete(w http.ResponseWriter, r *http.Request) { h.act(w, r, jobs.ActionDelete) }

func (h *JobHandler) act(w http.ResponseWriter, r *http.Request, action string) {
	c, id, ok := h.target(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Do(r.Context(), c, id, action)
	if err != nil {
		h.fail(w, err)
		return
	}
	h.record(r, c, id, action, out)
	switch {
	case action == jobs.ActionDelete:
		w.WriteHeader(http.StatusNoContent)
	case action == jobs.ActionRetry && out.NewJob != nil:
		RespondJSON(w, http.StatusCreated, out.NewJob)
	case action == jobs.ActionRetry:
		RespondJSON(w, http.StatusAccepted, map[string]string{"message": "Retry started"})
	default:
		RespondJSON(w, http.StatusOK, out.Job)
	}
}

type bulkRequest struct {
	Action string   `json:"action"`
	IDs    []string `json:"ids"`
}

const maxBulk = 200

// Bulk handles POST /jobs/bulk {action, ids}. Each id succeeds or fails on
// its own; the answer lists both.
func (h *JobHandler) Bulk(w http.ResponseWriter, r *http.Request) {
	c, ok := jobCaller(r)
	if !ok {
		RespondError(w, http.StatusUnauthorized, "Sign in again.")
		return
	}
	var req bulkRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		RespondError(w, http.StatusBadRequest, "Send {action, ids}.")
		return
	}
	switch req.Action {
	case jobs.ActionPause, jobs.ActionResume, jobs.ActionStop, jobs.ActionDelete:
	default:
		RespondError(w, http.StatusBadRequest, "action must be pause, resume, stop or delete.")
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > maxBulk {
		RespondError(w, http.StatusBadRequest, "Choose between 1 and 200 tasks.")
		return
	}
	ids := make([]uuid.UUID, 0, len(req.IDs))
	for _, s := range req.IDs {
		id, err := uuid.Parse(s)
		if err != nil {
			RespondError(w, http.StatusBadRequest, "Invalid task id "+strconv.Quote(s)+".")
			return
		}
		ids = append(ids, id)
	}
	usage.SkipRequest(r.Context()) // each task's action is recorded below
	results := h.svc.Bulk(r.Context(), c, req.Action, ids)
	done := 0
	for i := range results {
		if results[i].OK {
			done++
			h.record(r, c, results[i].ID, req.Action, results[i].Outcome)
		}
	}
	RespondJSON(w, http.StatusOK, map[string]any{"results": results, "succeeded": done, "failed": len(results) - done})
}

// ClearCompleted handles POST /jobs/clear-completed: deletes the caller's
// own completed jobs.
func (h *JobHandler) ClearCompleted(w http.ResponseWriter, r *http.Request) {
	c, ok := jobCaller(r)
	if !ok {
		RespondError(w, http.StatusUnauthorized, "Sign in again.")
		return
	}
	if c.Role == "viewer" || c.Role == "finance" {
		RespondError(w, http.StatusForbidden, jobs.ErrForbidden.Error())
		return
	}
	ids, err := h.svc.ClearFinished(r.Context(), c)
	if err != nil {
		h.fail(w, err)
		return
	}
	for _, id := range ids {
		h.record(r, c, id, "clear", &jobs.Outcome{From: jobs.StatusCompleted, To: "deleted"})
	}
	RespondJSON(w, http.StatusOK, map[string]int{"deleted": len(ids)})
}

func (h *JobHandler) target(w http.ResponseWriter, r *http.Request) (jobs.Caller, uuid.UUID, bool) {
	c, ok := jobCaller(r)
	if !ok {
		RespondError(w, http.StatusUnauthorized, "Sign in again.")
		return c, uuid.Nil, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "jobID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "Invalid task id.")
		return c, uuid.Nil, false
	}
	return c, id, true
}

func (h *JobHandler) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, jobs.ErrNotFound):
		RespondError(w, http.StatusNotFound, "Task not found.")
	case errors.Is(err, jobs.ErrForbidden):
		RespondError(w, http.StatusForbidden, "You can't change this task.")
	case jobs.IsInvalid(err):
		RespondError(w, http.StatusConflict, err.Error())
	default:
		h.logger.Error("jobs: request failed", zap.Error(err))
		RespondError(w, http.StatusInternalServerError, "Something went wrong. Try again.")
	}
}

// record writes who did what to which job: the audit log, the server log and
// (for bulk actions, which skip the request's own event) the Usage tab.
func (h *JobHandler) record(r *http.Request, c jobs.Caller, id uuid.UUID, action string, out *jobs.Outcome) {
	var from, to, title string
	var boardTask string
	if out != nil {
		from, to = out.From, out.To
		if out.Job != nil {
			title = out.Job.Title
			if out.Job.BoardTaskID != nil {
				boardTask = out.Job.BoardTaskID.String()
			}
		}
	}
	usage.DescribeTask(r.Context(), boardTask, title)
	if strings.HasSuffix(r.URL.Path, "/bulk") || strings.HasSuffix(r.URL.Path, "/clear-completed") {
		jobID := id
		usage.Track(context.WithoutCancel(r.Context()), usage.Event{
			OrgID: &c.OrgID, UserID: c.UserID, Feature: usage.FeatureTasks,
			Action: "task_" + pastTense(action), ResourceType: "job", ResourceID: jobID.String(),
			ResourceName: title, Source: usage.SourceWeb,
		})
	}
	h.logger.Info("job control",
		zap.String("action", action), zap.String("job_id", id.String()),
		zap.Stringp("user_id", uuidString(c.UserID)), zap.String("from", from), zap.String("to", to))
	if h.audit == nil {
		return
	}
	var ip *string
	if host := clientHost(r); host != "" {
		ip = &host
	}
	jobID := id
	entry := &model.AuditLog{
		OrgID: c.OrgID, UserID: c.UserID, Action: "job." + action, Resource: "job", ResourceID: &jobID,
		OldValue: map[string]any{"status": from}, NewValue: map[string]any{"status": to},
		Metadata: map[string]any{"title": title}, IPAddress: ip,
	}
	if err := h.audit.RecordAction(context.WithoutCancel(r.Context()), entry); err != nil {
		h.logger.Warn("jobs: audit write failed", zap.Error(err))
	}
}

func pastTense(action string) string {
	switch action {
	case jobs.ActionStop:
		return "stopped"
	case jobs.ActionRetry:
		return "retried"
	case "clear":
		return "cleared"
	}
	return action + "d"
}
