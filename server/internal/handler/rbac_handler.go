package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
)

// RBACHandler exposes role and permission management endpoints.
type RBACHandler struct {
	svc      service.RBACService
	validate *validator.Validate
}

// NewRBACHandler creates a RBACHandler.
func NewRBACHandler(svc service.RBACService) *RBACHandler {
	return &RBACHandler{svc: svc, validate: validator.New()}
}

// Routes mounts /rbac. Changing roles takes roles:manage; the service checks it
// again, along with who may give what to whom. Reading stays open to members.
func (h *RBACHandler) Routes(rbac middleware.RBACService) func(chi.Router) {
	return func(r chi.Router) {
		r.Get("/me/permissions", h.MyPermissions)
		r.Get("/roles", h.ListRoles)
		r.Get("/users/{userID}/roles", h.ListUserRoles)
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequirePermission(rbac, model.PermRolesManage))
			r.Post("/roles", h.CreateRole)
			r.Delete("/roles/{roleID}", h.DeleteRole)
			r.Post("/assignments", h.AssignRole)
			r.Delete("/assignments/{userID}/{roleID}", h.RemoveRole)
		})
	}
}

func respondRoleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrNotRoleManager), errors.Is(err, service.ErrOwnRole), errors.Is(err, service.ErrBeyondOwn):
		RespondError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, service.ErrRoleNotFound):
		RespondError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, service.ErrLastRoleManager):
		RespondError(w, http.StatusConflict, err.Error())
	case errors.Is(err, service.ErrInvalidRole), errors.Is(err, service.ErrSystemRole):
		RespondError(w, http.StatusBadRequest, err.Error())
	default:
		RespondError(w, http.StatusInternalServerError, "failed to change roles")
	}
}

// whoAndWhere is the caller and their workspace, from the token.
func whoAndWhere(w http.ResponseWriter, r *http.Request) (orgID, userID uuid.UUID, ok bool) {
	orgID, err := uuid.Parse(middleware.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return uuid.Nil, uuid.Nil, false
	}
	userID, err = uuid.Parse(middleware.GetUserID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid user_id in token")
		return uuid.Nil, uuid.Nil, false
	}
	return orgID, userID, true
}

// ListRoles handles GET /rbac/roles
func (h *RBACHandler) ListRoles(w http.ResponseWriter, r *http.Request) {
	orgID, err := uuid.Parse(middleware.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return
	}

	roles, err := h.svc.ListRoles(r.Context(), orgID)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to list roles")
		return
	}
	if roles == nil {
		roles = []model.Role{}
	}
	RespondJSON(w, http.StatusOK, roles)
}

// CreateRole handles POST /rbac/roles
func (h *RBACHandler) CreateRole(w http.ResponseWriter, r *http.Request) {
	orgID, by, ok := whoAndWhere(w, r)
	if !ok {
		return
	}

	var req model.CreateRoleRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	if err := h.validate.Struct(req); err != nil {
		RespondError(w, http.StatusBadRequest, "validation failed: "+err.Error())
		return
	}

	role, err := h.svc.CreateRole(r.Context(), orgID, by, req)
	if err != nil {
		respondRoleError(w, err)
		return
	}
	RespondJSON(w, http.StatusCreated, role)
}

// DeleteRole handles DELETE /rbac/roles/{roleID}
func (h *RBACHandler) DeleteRole(w http.ResponseWriter, r *http.Request) {
	orgID, by, ok := whoAndWhere(w, r)
	if !ok {
		return
	}
	roleID, err := uuid.Parse(chi.URLParam(r, "roleID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid role ID")
		return
	}

	if err := h.svc.DeleteRole(r.Context(), orgID, by, roleID); err != nil {
		respondRoleError(w, err)
		return
	}
	RespondJSON(w, http.StatusNoContent, nil)
}

// AssignRole handles POST /rbac/assignments
func (h *RBACHandler) AssignRole(w http.ResponseWriter, r *http.Request) {
	orgID, by, ok := whoAndWhere(w, r)
	if !ok {
		return
	}

	var req model.AssignRoleRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	if err := h.validate.Struct(req); err != nil {
		RespondError(w, http.StatusBadRequest, "validation failed: "+err.Error())
		return
	}

	if err := h.svc.AssignRole(r.Context(), orgID, by, req); err != nil {
		respondRoleError(w, err)
		return
	}
	RespondJSON(w, http.StatusOK, map[string]string{"status": "assigned"})
}

// RemoveRole handles DELETE /rbac/assignments/{userID}/{roleID}
func (h *RBACHandler) RemoveRole(w http.ResponseWriter, r *http.Request) {
	orgID, by, ok := whoAndWhere(w, r)
	if !ok {
		return
	}
	userID, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid user ID")
		return
	}
	roleID, err := uuid.Parse(chi.URLParam(r, "roleID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid role ID")
		return
	}

	if err := h.svc.RemoveRole(r.Context(), orgID, by, userID, roleID); err != nil {
		respondRoleError(w, err)
		return
	}
	RespondJSON(w, http.StatusNoContent, nil)
}

// ListUserRoles handles GET /rbac/users/{userID}/roles
func (h *RBACHandler) ListUserRoles(w http.ResponseWriter, r *http.Request) {
	orgID, err := uuid.Parse(middleware.GetOrgID(r.Context()))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid org_id in token")
		return
	}
	userID, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		RespondError(w, http.StatusBadRequest, "invalid user ID")
		return
	}

	roles, err := h.svc.ListUserRoles(r.Context(), userID, orgID)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to list user roles")
		return
	}
	if roles == nil {
		roles = []model.Role{}
	}
	RespondJSON(w, http.StatusOK, roles)
}

// MyPermissions handles GET /rbac/me/permissions
func (h *RBACHandler) MyPermissions(w http.ResponseWriter, r *http.Request) {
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

	perms, err := h.svc.UserPermissions(r.Context(), userID, orgID)
	if err != nil {
		RespondError(w, http.StatusInternalServerError, "failed to get permissions")
		return
	}
	if perms == nil {
		perms = []string{}
	}
	RespondJSON(w, http.StatusOK, map[string]any{"permissions": perms})
}

// parseLimit extracts a limit query param with a default.
func parseLimit(r *http.Request, defaultLimit int) int {
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return defaultLimit
}
