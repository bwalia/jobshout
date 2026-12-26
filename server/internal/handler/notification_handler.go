package handler

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/jobshout/server/internal/integration"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/service"
)

type NotificationHandler struct {
	svc      service.NotificationService
	validate *validator.Validate
}

func NewNotificationHandler(svc service.NotificationService) *NotificationHandler {
	return &NotificationHandler{svc: svc, validate: validator.New()}
}

// Routes mounts the notification channels. All of them, reads included, take
// the permission to change agents: a channel's webhook address is a secret that
// lets anyone holding it post. Viewers and finance users do not have it.
func (h *NotificationHandler) Routes(rbac middleware.RBACService) func(chi.Router) {
	return func(r chi.Router) {
		r.Use(middleware.RequirePermission(rbac, model.PermAgentsUpdate))
		r.Get("/", h.List)
		r.Post("/", h.Create)
		r.Route("/{configID}", func(r chi.Router) {
			r.Get("/", h.Get)
			r.Put("/", h.Update)
			r.Delete("/", h.Delete)
			r.Post("/test", h.Test)
		})
	}
}

// Create handles POST /notifications
func (h *NotificationHandler) Create(w http.ResponseWriter, r *http.Request) {
	orgID, err := uuid.Parse(middleware.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return
	}
	userID, err := uuid.Parse(middleware.GetUserID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid user_id in token")
		return
	}

	var req model.CreateNotificationConfigRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	if err := h.validate.Struct(req); err != nil {
		RespondError(w, http.StatusBadRequest, "validation failed: "+err.Error())
		return
	}

	cfg, err := h.svc.Create(r.Context(), orgID, userID, req)
	if err != nil {
		respondNotificationError(w, err)
		return
	}
	RespondJSON(w, http.StatusCreated, cfg)
}

// List handles GET /notifications
func (h *NotificationHandler) List(w http.ResponseWriter, r *http.Request) {
	orgID, err := uuid.Parse(middleware.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return
	}

	items, err := h.svc.List(r.Context(), orgID)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []model.NotificationConfig{}
	}
	RespondJSON(w, http.StatusOK, items)
}

// notificationTarget is the caller's org and the config named in the path. The
// service matches both, so another org's config is simply not found.
func notificationTarget(w http.ResponseWriter, r *http.Request) (orgID, id uuid.UUID, ok bool) {
	orgID, err := uuid.Parse(middleware.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return orgID, id, false
	}
	id, err = uuid.Parse(chi.URLParam(r, "configID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid config id")
		return orgID, id, false
	}
	return orgID, id, true
}

func respondNotificationError(w http.ResponseWriter, err error) {
	if errors.Is(err, repository.ErrNotificationConfigNotFound) {
		RespondError(w, http.StatusNotFound, err.Error())
		return
	}
	if errors.Is(err, integration.ErrWebhookAddress) {
		RespondError(w, http.StatusBadRequest, err.Error())
		return
	}
	RespondError(w, http.StatusInternalServerError, err.Error())
}

// Get handles GET /notifications/{configID}
func (h *NotificationHandler) Get(w http.ResponseWriter, r *http.Request) {
	orgID, id, ok := notificationTarget(w, r)
	if !ok {
		return
	}

	cfg, err := h.svc.Get(r.Context(), orgID, id)
	if err != nil {
		respondNotificationError(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, cfg)
}

// Update handles PUT /notifications/{configID}
func (h *NotificationHandler) Update(w http.ResponseWriter, r *http.Request) {
	orgID, id, ok := notificationTarget(w, r)
	if !ok {
		return
	}

	var req model.UpdateNotificationConfigRequest
	if !DecodeJSON(w, r, &req) {
		return
	}

	cfg, err := h.svc.Update(r.Context(), orgID, id, req)
	if err != nil {
		respondNotificationError(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, cfg)
}

// Delete handles DELETE /notifications/{configID}
func (h *NotificationHandler) Delete(w http.ResponseWriter, r *http.Request) {
	orgID, id, ok := notificationTarget(w, r)
	if !ok {
		return
	}

	if err := h.svc.Delete(r.Context(), orgID, id); err != nil {
		respondNotificationError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Test handles POST /notifications/{configID}/test
func (h *NotificationHandler) Test(w http.ResponseWriter, r *http.Request) {
	orgID, id, ok := notificationTarget(w, r)
	if !ok {
		return
	}

	if err := h.svc.TestConfig(r.Context(), orgID, id); err != nil {
		respondNotificationError(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, map[string]string{"status": "ok", "message": "test notification sent"})
}
