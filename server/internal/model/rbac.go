package model

import (
	"time"

	"github.com/google/uuid"
)

// ─── RBAC ───────────────────────────────────────────────────────────────────

// Role defines a named set of permissions within an organization.
type Role struct {
	ID          uuid.UUID `json:"id"`
	OrgID       uuid.UUID `json:"org_id"`
	Name        string    `json:"name"`
	Description *string   `json:"description"`
	Permissions []string  `json:"permissions"`
	IsSystem    bool      `json:"is_system"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// UserRole is a many-to-many link between users and roles.
type UserRole struct {
	ID        uuid.UUID  `json:"id"`
	UserID    uuid.UUID  `json:"user_id"`
	RoleID    uuid.UUID  `json:"role_id"`
	OrgID     uuid.UUID  `json:"org_id"`
	GrantedBy *uuid.UUID `json:"granted_by"`
	GrantedAt time.Time  `json:"granted_at"`
}

// System role names.
const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleViewer   = "viewer"
	RoleFinance  = "finance"
)

// RoleMember is what EffectiveRole calls someone with none of the system roles.
const RoleMember = "member"

// EffectiveRole sums up a person's grants in one word, for code that asks "is
// this an admin" or "is this a read-only person". It is the only source of that
// word: users.role is a note of how the account was created and is never asked.
//
// An admin holds the admin role, or custom roles that add up to all of it. The
// read-only words (finance, viewer) are for people who hold nothing else.
func EffectiveRole(roles []Role) string {
	held, system := map[string]bool{}, map[string]bool{}
	custom := false
	for _, r := range roles {
		for _, p := range r.Permissions {
			held[p] = true
		}
		if r.IsSystem {
			system[r.Name] = true
		} else {
			custom = true
		}
	}
	all := true
	for _, p := range SystemRolePermissions[RoleAdmin] {
		all = all && held[p]
	}
	switch {
	case system[RoleAdmin] || all:
		return RoleAdmin
	case system[RoleOperator]:
		return RoleOperator
	case custom:
		return RoleMember
	case system[RoleFinance]:
		return RoleFinance
	case system[RoleViewer]:
		return RoleViewer
	}
	return RoleMember
}

// Permission constants — granular actions.
const (
	PermAgentsCreate    = "agents:create"
	PermAgentsRead      = "agents:read"
	PermAgentsUpdate    = "agents:update"
	PermAgentsDelete    = "agents:delete"
	PermAgentsExecute   = "agents:execute"
	PermTasksCreate     = "tasks:create"
	PermTasksRead       = "tasks:read"
	PermTasksUpdate     = "tasks:update"
	PermTasksDelete     = "tasks:delete"
	PermProjectsCreate  = "projects:create"
	PermProjectsRead    = "projects:read"
	PermProjectsUpdate  = "projects:update"
	PermProjectsDelete  = "projects:delete"
	PermWorkflowsCreate = "workflows:create"
	PermWorkflowsRead   = "workflows:read"
	PermWorkflowsUpdate = "workflows:update"
	PermWorkflowsDelete = "workflows:delete"
	PermWorkflowsExec   = "workflows:execute"
	PermBudgetsRead     = "budgets:read"
	PermBudgetsManage   = "budgets:manage"
	PermPoliciesRead    = "policies:read"
	PermPoliciesManage  = "policies:manage"
	PermAnalyticsRead   = "analytics:read"
	PermCostRead        = "cost:read"
	PermAuditRead       = "audit:read"
	PermUsersManage     = "users:manage"
	PermRolesManage     = "roles:manage"
	PermSSOManage       = "sso:manage"
	PermOrgManage       = "org:manage"
)

// SystemRolePermissions maps system roles to their permissions.
var SystemRolePermissions = map[string][]string{
	RoleAdmin: {
		PermAgentsCreate, PermAgentsRead, PermAgentsUpdate, PermAgentsDelete, PermAgentsExecute,
		PermTasksCreate, PermTasksRead, PermTasksUpdate, PermTasksDelete,
		PermProjectsCreate, PermProjectsRead, PermProjectsUpdate, PermProjectsDelete,
		PermWorkflowsCreate, PermWorkflowsRead, PermWorkflowsUpdate, PermWorkflowsDelete, PermWorkflowsExec,
		PermBudgetsRead, PermBudgetsManage, PermPoliciesRead, PermPoliciesManage,
		PermAnalyticsRead, PermCostRead, PermAuditRead,
		PermUsersManage, PermRolesManage, PermSSOManage, PermOrgManage,
	},
	RoleOperator: {
		PermAgentsCreate, PermAgentsRead, PermAgentsUpdate, PermAgentsExecute,
		PermTasksCreate, PermTasksRead, PermTasksUpdate,
		PermProjectsCreate, PermProjectsRead, PermProjectsUpdate,
		PermWorkflowsCreate, PermWorkflowsRead, PermWorkflowsUpdate, PermWorkflowsExec,
		PermAnalyticsRead,
	},
	RoleViewer: {
		PermAgentsRead, PermTasksRead, PermProjectsRead, PermWorkflowsRead,
		PermAnalyticsRead,
	},
	RoleFinance: {
		PermBudgetsRead, PermBudgetsManage,
		PermAnalyticsRead, PermCostRead, PermAuditRead,
		PermPoliciesRead,
	},
}

// ─── Requests ───────────────────────────────────────────────────────────────

// CreateRoleRequest creates a custom role.
type CreateRoleRequest struct {
	Name        string   `json:"name" validate:"required,min=2,max=50"`
	Description *string  `json:"description"`
	Permissions []string `json:"permissions" validate:"required,min=1"`
}

// AssignRoleRequest assigns a role to a user.
type AssignRoleRequest struct {
	UserID uuid.UUID `json:"user_id" validate:"required"`
	RoleID uuid.UUID `json:"role_id" validate:"required"`
}
