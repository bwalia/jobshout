package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/jobshout/server/internal/jobdrivers"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
)

type TaskRunHandler struct {
	svc      service.TaskRunService
	validate *validator.Validate
}

func NewTaskRunHandler(svc service.TaskRunService) *TaskRunHandler {
	return &TaskRunHandler{
		svc:      svc,
		validate: validator.New(),
	}
}

// CreateRun POST /api/v1/tasks/{taskID}/run
func (h *TaskRunHandler) CreateRun(w http.ResponseWriter, r *http.Request) {
	taskID, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid task ID")
		return
	}

	var req model.CreateTaskRunRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	if err := h.validate.Struct(req); err != nil {
		RespondError(w, http.StatusBadRequest, "validation failed: "+err.Error())
		return
	}

	orgID, err := uuid.Parse(middleware.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return
	}

	var requestedBy *uuid.UUID
	if userID, err := uuid.Parse(middleware.GetUserID(r.Context())); err == nil {
		requestedBy = &userID
	}

	// Role context: rendered into the prompt's Inputs block and stored on
	// the run (the task-run repository reads it from the context).
	ctx := r.Context()
	if rc := req.Context.Normalize(); rc != nil {
		req.Context = rc
		req.Inputs = rc.MergeInto(req.Inputs)
		ctx = model.WithRunContext(ctx, rc)
	}

	run, err := h.svc.CreateRun(ctx, taskID, req, orgID, requestedBy)
	if err != nil {
		if errors.Is(err, service.ErrTaskRunNotFound) {
			RespondError(w, http.StatusNotFound, "task not found")
			return
		}
		RespondError(w, http.StatusBadRequest, err.Error())
		return
	}
	trackBoardRun(orgID, requestedBy, run)

	RespondJSON(w, http.StatusAccepted, run)
}

// trackBoardRun gives a run started from a board card its job, as an agent
// launch gets one, so it is listed on Jobs and Runs and counted in Usage.
// The task_run job driver follows the run to its end from here.
func trackBoardRun(orgID uuid.UUID, by *uuid.UUID, run *model.TaskRun) {
	if run == nil {
		return
	}
	title := strings.TrimSpace(strings.SplitN(strings.TrimSpace(run.Prompt), "\n", 2)[0])
	if r := []rune(title); len(r) > 120 {
		title = string(r[:119]) + "…"
	}
	if title == "" {
		title = "Board task run"
	}
	taskID, agentID := run.TaskID, run.AgentID
	spec := jobs.Spec{
		OrgID:       orgID,
		UserID:      by,
		Title:       title,
		Source:      "Projects",
		Type:        jobs.TypeAgentRun,
		BoardTaskID: &taskID,
	}
	if agentID != uuid.Nil {
		spec.AgentID = &agentID
	}
	_, id := jobs.Start(context.Background(), spec)
	runID := run.ID
	jobs.Link(id, jobdrivers.KindTaskRun, &runID)
}

// ListRuns GET /api/v1/tasks/{taskID}/runs
func (h *TaskRunHandler) ListRuns(w http.ResponseWriter, r *http.Request) {
	taskID, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid task ID")
		return
	}

	orgID, err := uuid.Parse(middleware.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return
	}

	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	params := model.PaginationParams{Page: page, PerPage: perPage}

	result, err := h.svc.ListRuns(r.Context(), taskID, orgID, params)
	if err != nil {
		if errors.Is(err, service.ErrTaskRunNotFound) {
			RespondError(w, http.StatusNotFound, "task not found")
			return
		}
		RespondError(w, http.StatusInternalServerError, "failed to list task runs: "+err.Error())
		return
	}

	RespondJSON(w, http.StatusOK, result)
}

// ListOrgRuns GET /api/v1/task-runs
// Query: page, per_page, status, agent_id
func (h *TaskRunHandler) ListOrgRuns(w http.ResponseWriter, r *http.Request) {
	orgID, err := uuid.Parse(middleware.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return
	}

	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	params := model.PaginationParams{Page: page, PerPage: perPage}
	status := r.URL.Query().Get("status")

	var agentID *uuid.UUID
	if raw := r.URL.Query().Get("agent_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			RespondError(w, http.StatusBadRequest, "invalid agent_id")
			return
		}
		agentID = &id
	}

	result, err := h.svc.ListOrgRuns(r.Context(), orgID, params, status, agentID)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to list task runs: "+err.Error())
		return
	}
	RespondJSON(w, http.StatusOK, result)
}

// GetRun GET /api/v1/task-runs/{runID}
func (h *TaskRunHandler) GetRun(w http.ResponseWriter, r *http.Request) {
	runID, err := uuid.Parse(chi.URLParam(r, "runID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid run ID")
		return
	}

	orgID, err := uuid.Parse(middleware.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return
	}

	run, err := h.svc.GetRun(r.Context(), runID, orgID)
	if err != nil {
		RespondError(w, http.StatusNotFound, "run not found")
		return
	}

	RespondJSON(w, http.StatusOK, run)
}
