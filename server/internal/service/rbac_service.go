package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
)

// Refusals from managing roles. They hold for every way in: the API, chat and
// Telegram.
var (
	ErrNotRoleManager   = errors.New("you need the " + model.PermRolesManage + " permission to change roles")
	ErrOwnRole          = errors.New("you cannot give yourself a role; ask another person who manages roles")
	ErrBeyondOwn        = errors.New("that role has permissions you do not have yourself")
	ErrInvalidRole      = errors.New("invalid role")
	ErrSystemRole       = errors.New("cannot delete system role")
	ErrRoleNotFound     = repository.ErrRoleNotFound
	ErrLastRoleManager  = repository.ErrLastRoleManager
	ErrNeedsFullControl = errors.New("setting up single sign-on needs every admin permission, because it decides who can sign in as whom")
)

// RBACService manages roles and permission checks. Changing roles takes
// roles:manage, never applies to the caller's own grants, and never reaches a
// role with permissions the caller lacks.
type RBACService interface {
	// UserHasPermission checks whether a user has a specific permission in the org.
	UserHasPermission(ctx context.Context, userID, orgID uuid.UUID, permission string) (bool, error)
	// UserPermissions returns all permissions the user holds in the org.
	UserPermissions(ctx context.Context, userID, orgID uuid.UUID) ([]string, error)
	// EffectiveRole is model.EffectiveRole of what the user holds now.
	EffectiveRole(ctx context.Context, userID, orgID uuid.UUID) (string, error)
	CreateRole(ctx context.Context, orgID, by uuid.UUID, req model.CreateRoleRequest) (*model.Role, error)
	ListRoles(ctx context.Context, orgID uuid.UUID) ([]model.Role, error)
	DeleteRole(ctx context.Context, orgID, by, id uuid.UUID) error
	AssignRole(ctx context.Context, orgID uuid.UUID, grantedBy uuid.UUID, req model.AssignRoleRequest) error
	RemoveRole(ctx context.Context, orgID, by, userID, roleID uuid.UUID) error
	ListUserRoles(ctx context.Context, userID, orgID uuid.UUID) ([]model.Role, error)
	EnsureSystemRoles(ctx context.Context, orgID uuid.UUID) error
}

type rbacService struct {
	repo   repository.RBACRepository
	logger *zap.Logger
}

// NewRBACService creates an RBACService.
func NewRBACService(repo repository.RBACRepository, logger *zap.Logger) RBACService {
	return &rbacService{repo: repo, logger: logger}
}

func (s *rbacService) UserHasPermission(ctx context.Context, userID, orgID uuid.UUID, permission string) (bool, error) {
	roles, err := s.repo.ListUserRoles(ctx, userID, orgID)
	if err != nil {
		return false, err
	}
	for _, role := range roles {
		for _, perm := range role.Permissions {
			if perm == permission {
				return true, nil
			}
		}
	}
	return false, nil
}

func (s *rbacService) UserPermissions(ctx context.Context, userID, orgID uuid.UUID) ([]string, error) {
	roles, err := s.repo.ListUserRoles(ctx, userID, orgID)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var perms []string
	for _, role := range roles {
		for _, perm := range role.Permissions {
			if !seen[perm] {
				seen[perm] = true
				perms = append(perms, perm)
			}
		}
	}
	return perms, nil
}

func (s *rbacService) EffectiveRole(ctx context.Context, userID, orgID uuid.UUID) (string, error) {
	roles, err := s.repo.ListUserRoles(ctx, userID, orgID)
	if err != nil {
		return "", err
	}
	return model.EffectiveRole(roles), nil
}

// managing is what someone who may change roles holds, or the refusal.
func (s *rbacService) managing(ctx context.Context, orgID, by uuid.UUID) ([]string, error) {
	mine, err := s.UserPermissions(ctx, by, orgID)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(mine, model.PermRolesManage) {
		return nil, ErrNotRoleManager
	}
	return mine, nil
}

func holdsAll(mine, wanted []string) bool {
	for _, p := range wanted {
		if !slices.Contains(mine, p) {
			return false
		}
	}
	return true
}

// roleToChange loads one of the org's roles for someone allowed to change it.
func (s *rbacService) roleToChange(ctx context.Context, orgID, by, id uuid.UUID) (*model.Role, error) {
	mine, err := s.managing(ctx, orgID, by)
	if err != nil {
		return nil, err
	}
	role, err := s.repo.GetRole(ctx, id)
	if err != nil {
		return nil, err
	}
	if role == nil || role.OrgID != orgID {
		return nil, ErrRoleNotFound
	}
	if !holdsAll(mine, role.Permissions) {
		return nil, ErrBeyondOwn
	}
	return role, nil
}

func (s *rbacService) CreateRole(ctx context.Context, orgID, by uuid.UUID, req model.CreateRoleRequest) (*model.Role, error) {
	mine, err := s.managing(ctx, orgID, by)
	if err != nil {
		return nil, err
	}
	if _, taken := model.SystemRolePermissions[req.Name]; taken {
		return nil, fmt.Errorf("%w: %q is a built-in role", ErrInvalidRole, req.Name)
	}
	for _, p := range req.Permissions {
		if !slices.Contains(model.SystemRolePermissions[model.RoleAdmin], p) {
			return nil, fmt.Errorf("%w: unknown permission %q", ErrInvalidRole, p)
		}
	}
	if !holdsAll(mine, req.Permissions) {
		return nil, ErrBeyondOwn
	}
	role := &model.Role{
		OrgID:       orgID,
		Name:        req.Name,
		Description: req.Description,
		Permissions: req.Permissions,
		IsSystem:    false,
	}
	return s.repo.CreateRole(ctx, role)
}

func (s *rbacService) ListRoles(ctx context.Context, orgID uuid.UUID) ([]model.Role, error) {
	return s.repo.ListRoles(ctx, orgID)
}

func (s *rbacService) DeleteRole(ctx context.Context, orgID, by, id uuid.UUID) error {
	role, err := s.roleToChange(ctx, orgID, by, id)
	if err != nil {
		return err
	}
	if role.IsSystem {
		return ErrSystemRole
	}
	return s.repo.DeleteRole(ctx, orgID, id)
}

func (s *rbacService) AssignRole(ctx context.Context, orgID, grantedBy uuid.UUID, req model.AssignRoleRequest) error {
	if _, err := s.roleToChange(ctx, orgID, grantedBy, req.RoleID); err != nil {
		return err
	}
	if req.UserID == grantedBy {
		return ErrOwnRole
	}
	ur := &model.UserRole{
		UserID:    req.UserID,
		RoleID:    req.RoleID,
		OrgID:     orgID,
		GrantedBy: &grantedBy,
	}
	return s.repo.AssignRole(ctx, ur)
}

func (s *rbacService) RemoveRole(ctx context.Context, orgID, by, userID, roleID uuid.UUID) error {
	if _, err := s.roleToChange(ctx, orgID, by, roleID); err != nil {
		return err
	}
	return s.repo.RemoveRole(ctx, userID, roleID, orgID)
}

func (s *rbacService) ListUserRoles(ctx context.Context, userID, orgID uuid.UUID) ([]model.Role, error) {
	return s.repo.ListUserRoles(ctx, userID, orgID)
}

func (s *rbacService) EnsureSystemRoles(ctx context.Context, orgID uuid.UUID) error {
	return s.repo.EnsureSystemRoles(ctx, orgID)
}
