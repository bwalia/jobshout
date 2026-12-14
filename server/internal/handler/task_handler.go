package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	mw "github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
	"github.com/jobshout/server/internal/tasklaunch"
	"github.com/jobshout/server/internal/usage"
)

type TaskHandler struct {
	svc      service.TaskService
	launch   *tasklaunch.Service
	validate *validator.Validate
	// controls fills each task's allowed actions (pause/resume/stop/delete)
	// on list and get; nil leaves them empty.
	controls *TaskControlHandler
}

// SetControls makes list and get answers carry each task's controls.
func (h *TaskHandler) SetControls(c *TaskControlHandler) { h.controls = c }

func (h *TaskHandler) decorate(r *http.Request, tasks []model.Task) {
	if h.controls != nil {
		h.controls.Decorate(r, tasks)
	}
}

func NewTaskHandler(svc service.TaskService, launch *tasklaunch.Service) *TaskHandler {
	return &TaskHandler{svc: svc, launch: launch, validate: validator.New()}
}

type launchTaskBody struct {
	AgentID   string            `json:"agent_id" validate:"required,uuid"`
	ProjectID string            `json:"project_id" validate:"omitempty,uuid"`
	TaskID    string            `json:"task_id" validate:"omitempty,uuid"`
	Values    map[string]string `json:"values"`
	// Context is the role context (role, user_ref, workspace_ref) for the
	// run this launch starts. Honoured for generic agents (task runs);
	// specialist modules ignore it.
	Context *model.RunContext `json:"context"`
	// SkillSlugs are extra skills for this run only (generic agents).
	SkillSlugs []string `json:"skill_slugs"`
}

// Launch POST /api/v1/tasks/launch — create or reuse a board task and start the agent.
func (h *TaskHandler) Launch(w http.ResponseWriter, r *http.Request) {
	if h.launch == nil {
		RespondError(w, http.StatusServiceUnavailable, "task launch is not configured")
		return
	}
	var body launchTaskBody
	if !DecodeJSON(w, r, &body) {
		return
	}
	if err := h.validate.Struct(body); err != nil {
		RespondError(w, http.StatusBadRequest, "validation failed: "+err.Error())
		return
	}
	orgID, err := uuid.Parse(mw.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return
	}
	userID, _ := uuid.Parse(mw.GetUserID(r.Context()))
	agentID, _ := uuid.Parse(body.AgentID)
	req := tasklaunch.Request{
		OrgID: orgID, UserID: userID, AgentID: agentID,
		Values: body.Values, Source: "task_manager",
		RunContext: body.Context.Normalize(), SkillSlugs: body.SkillSlugs,
	}
	if body.ProjectID != "" {
		req.ProjectID, _ = uuid.Parse(body.ProjectID)
	}
	if body.TaskID != "" {
		id, perr := uuid.Parse(body.TaskID)
		if perr == nil {
			req.TaskID = &id
		}
	}
	if req.ProjectID == uuid.Nil && req.TaskID != nil {
		task, gerr := h.svc.GetByID(r.Context(), *req.TaskID)
		if gerr != nil {
			RespondError(w, http.StatusNotFound, "task not found")
			return
		}
		req.ProjectID = task.ProjectID
	}
	result, err := h.launch.Launch(model.WithRunContext(r.Context(), req.RunContext), req)
	if err != nil {
		RespondError(w, http.StatusBadRequest, err.Error())
		return
	}
	RespondJSON(w, http.StatusAccepted, result)
}

func (h *TaskHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req model.CreateTaskRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	if err := h.validate.Struct(req); err != nil {
		RespondError(w, http.StatusBadRequest, "validation failed: "+err.Error())
		return
	}

	userID, _ := uuid.Parse(mw.GetUserID(r.Context()))

	task, err := h.svc.Create(r.Context(), userID, req)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to create task: "+err.Error())
		return
	}
	usage.DescribeTask(r.Context(), task.ID.String(), task.Title)
	RespondJSON(w, http.StatusCreated, task)
}

func (h *TaskHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid task ID")
		return
	}

	task, err := h.svc.GetByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, service.ErrTaskNotFound) {
			RespondError(w, http.StatusNotFound, err.Error())
			return
		}
		RespondError(w, http.StatusInternalServerError, "failed to get task")
		return
	}
	one := []model.Task{*task}
	h.decorate(r, one)
	RespondJSON(w, http.StatusOK, one[0])
}

func (h *TaskHandler) List(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	status := r.URL.Query().Get("status")
	switch status {
	case "", "backlog", "todo", "in_progress", "stalled", "review", "done":
	default:
		RespondError(w, http.StatusBadRequest, "invalid status")
		return
	}
	params := model.PaginationParams{
		Page:            page,
		PerPage:         perPage,
		Status:          status,
		AssignedAgentID: r.URL.Query().Get("assigned_agent_id"),
	}

	projectIDStr := r.URL.Query().Get("project_id")
	if projectIDStr != "" {
		projectID, err := uuid.Parse(projectIDStr)
		if err != nil {
			RespondError(w, http.StatusBadRequest, "invalid project_id")
			return
		}
		result, err := h.svc.List(r.Context(), projectID, params)
		if err != nil {
			RespondError(w, http.StatusInternalServerError, "failed to list tasks")
			return
		}
		h.decorate(r, result.Data)
		RespondJSON(w, http.StatusOK, result)
		return
	}

	// No project_id: list all tasks for the user's org
	orgID, err := uuid.Parse(mw.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return
	}
	result, err := h.svc.ListByOrg(r.Context(), orgID, params)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to list tasks")
		return
	}
	h.decorate(r, result.Data)
	RespondJSON(w, http.StatusOK, result)
}

func (h *TaskHandler) ListComments(w http.ResponseWriter, r *http.Request) {
	taskID, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid task ID")
		return
	}

	comments, err := h.svc.ListComments(r.Context(), taskID)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to list comments")
		return
	}
	RespondJSON(w, http.StatusOK, comments)
}

func (h *TaskHandler) AddComment(w http.ResponseWriter, r *http.Request) {
	taskID, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid task ID")
		return
	}

	var req model.AddCommentRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	if err := h.validate.Struct(req); err != nil {
		RespondError(w, http.StatusBadRequest, "validation failed: "+err.Error())
		return
	}

	userID, _ := uuid.Parse(mw.GetUserID(r.Context()))

	comment, err := h.svc.AddComment(r.Context(), taskID, userID, req.Body)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to add comment")
		return
	}
	RespondJSON(w, http.StatusCreated, comment)
}

func (h *TaskHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid task ID")
		return
	}

	var req model.UpdateTaskRequest
	if !DecodeJSON(w, r, &req) {
		return
	}

	task, err := h.svc.Update(r.Context(), id, req)
	if err != nil {
		if errors.Is(err, service.ErrTaskNotFound) {
			RespondError(w, http.StatusNotFound, err.Error())
			return
		}
		if errors.Is(err, service.ErrInvalidTaskStatus) {
			RespondError(w, http.StatusBadRequest, err.Error())
			return
		}
		RespondError(w, http.StatusInternalServerError, "failed to update task")
		return
	}
	usage.DescribeTask(r.Context(), task.ID.String(), task.Title)
	RespondJSON(w, http.StatusOK, task)
}

func (h *TaskHandler) Transition(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid task ID")
		return
	}

	var req model.TransitionTaskRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	if err := h.validate.Struct(req); err != nil {
		RespondError(w, http.StatusBadRequest, "validation failed: "+err.Error())
		return
	}

	userID := optionalUserID(r)
	if err := h.svc.Transition(r.Context(), id, req.Status, userID); err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to transition task")
		return
	}
	task, err := h.svc.GetByID(r.Context(), id)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to load task after transition")
		return
	}
	usage.DescribeTask(r.Context(), task.ID.String(), task.Title)
	RespondJSON(w, http.StatusOK, task)
}

func (h *TaskHandler) Reorder(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid task ID")
		return
	}

	var req model.ReorderTaskRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	if err := h.validate.Struct(req); err != nil {
		RespondError(w, http.StatusBadRequest, "validation failed: "+err.Error())
		return
	}

	userID := optionalUserID(r)
	if err := h.svc.Reorder(r.Context(), id, req.Status, req.Position, userID); err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to reorder task")
		return
	}
	task, err := h.svc.GetByID(r.Context(), id)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to load task after reorder")
		return
	}
	usage.DescribeTask(r.Context(), task.ID.String(), task.Title)
	RespondJSON(w, http.StatusOK, task)
}

func (h *TaskHandler) History(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid task ID")
		return
	}
	hist, err := h.svc.History(r.Context(), id)
	if err != nil {
		if errors.Is(err, service.ErrTaskNotFound) {
			RespondError(w, http.StatusNotFound, err.Error())
			return
		}
		RespondError(w, http.StatusInternalServerError, "failed to get task history")
		return
	}
	RespondJSON(w, http.StatusOK, hist)
}

func optionalUserID(r *http.Request) *uuid.UUID {
	id, err := uuid.Parse(mw.GetUserID(r.Context()))
	if err != nil {
		return nil
	}
	return &id
}
