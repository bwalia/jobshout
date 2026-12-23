package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jobshout/server/internal/model"
)

var (
	// ErrRoleNotFound: no such role, assignment or member in this workspace.
	ErrRoleNotFound = errors.New("no such role or member in this workspace")
	// ErrLastRoleManager: the change would leave nobody able to manage roles.
	ErrLastRoleManager = errors.New("this would leave nobody in the workspace who can manage roles")
)

// RBACRepository handles role and user_role persistence.
type RBACRepository interface {
	CreateRole(ctx context.Context, role *model.Role) (*model.Role, error)
	GetRole(ctx context.Context, id uuid.UUID) (*model.Role, error)
	GetRoleByName(ctx context.Context, orgID uuid.UUID, name string) (*model.Role, error)
	ListRoles(ctx context.Context, orgID uuid.UUID) ([]model.Role, error)
	DeleteRole(ctx context.Context, orgID, id uuid.UUID) error
	AssignRole(ctx context.Context, userRole *model.UserRole) error
	RemoveRole(ctx context.Context, userID, roleID, orgID uuid.UUID) error
	ListUserRoles(ctx context.Context, userID, orgID uuid.UUID) ([]model.Role, error)
	EnsureSystemRoles(ctx context.Context, orgID uuid.UUID) error
}

type rbacRepository struct {
	pool *pgxpool.Pool
}

// NewRBACRepository creates an RBACRepository.
func NewRBACRepository(pool *pgxpool.Pool) RBACRepository {
	return &rbacRepository{pool: pool}
}

func (r *rbacRepository) CreateRole(ctx context.Context, role *model.Role) (*model.Role, error) {
	const sql = `
		INSERT INTO roles (org_id, name, description, permissions, is_system)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, org_id, name, description, permissions, is_system, created_at, updated_at`

	out := &model.Role{}
	if err := r.pool.QueryRow(ctx, sql,
		role.OrgID, role.Name, role.Description, role.Permissions, role.IsSystem,
	).Scan(&out.ID, &out.OrgID, &out.Name, &out.Description, &out.Permissions,
		&out.IsSystem, &out.CreatedAt, &out.UpdatedAt,
	); err != nil {
		return nil, fmt.Errorf("rbac_repo: create role: %w", err)
	}
	return out, nil
}

func (r *rbacRepository) GetRole(ctx context.Context, id uuid.UUID) (*model.Role, error) {
	const sql = `
		SELECT id, org_id, name, description, permissions, is_system, created_at, updated_at
		FROM roles WHERE id = $1`

	out := &model.Role{}
	if err := r.pool.QueryRow(ctx, sql, id).Scan(
		&out.ID, &out.OrgID, &out.Name, &out.Description, &out.Permissions,
		&out.IsSystem, &out.CreatedAt, &out.UpdatedAt,
	); err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("rbac_repo: get role: %w", err)
	}
	return out, nil
}

func (r *rbacRepository) GetRoleByName(ctx context.Context, orgID uuid.UUID, name string) (*model.Role, error) {
	const sql = `
		SELECT id, org_id, name, description, permissions, is_system, created_at, updated_at
		FROM roles WHERE org_id = $1 AND name = $2`

	out := &model.Role{}
	if err := r.pool.QueryRow(ctx, sql, orgID, name).Scan(
		&out.ID, &out.OrgID, &out.Name, &out.Description, &out.Permissions,
		&out.IsSystem, &out.CreatedAt, &out.UpdatedAt,
	); err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("rbac_repo: get role by name: %w", err)
	}
	return out, nil
}

func (r *rbacRepository) ListRoles(ctx context.Context, orgID uuid.UUID) ([]model.Role, error) {
	const sql = `
		SELECT id, org_id, name, description, permissions, is_system, created_at, updated_at
		FROM roles WHERE org_id = $1 ORDER BY is_system DESC, name`

	rows, err := r.pool.Query(ctx, sql, orgID)
	if err != nil {
		return nil, fmt.Errorf("rbac_repo: list roles: %w", err)
	}
	defer rows.Close()

	var roles []model.Role
	for rows.Next() {
		var role model.Role
		if err := rows.Scan(&role.ID, &role.OrgID, &role.Name, &role.Description,
			&role.Permissions, &role.IsSystem, &role.CreatedAt, &role.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("rbac_repo: scan role: %w", err)
		}
		roles = append(roles, role)
	}
	return roles, rows.Err()
}

func (r *rbacRepository) DeleteRole(ctx context.Context, orgID, id uuid.UUID) error {
	return r.keepingAManager(ctx, orgID, `DELETE FROM roles WHERE org_id = $1 AND id = $2 AND is_system = false`, id)
}

// keepingAManager runs a delete in the org ($1), and undoes it if nobody would
// be left who can manage roles: since nobody may give themselves a role, that
// workspace could not recover. The org's row is locked so that two admins
// removing each other cannot both succeed.
func (r *rbacRepository) keepingAManager(ctx context.Context, orgID uuid.UUID, sql string, args ...any) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM organizations WHERE id = $1 FOR UPDATE`, orgID); err != nil {
			return fmt.Errorf("rbac_repo: lock org: %w", err)
		}
		tag, err := tx.Exec(ctx, sql, append([]any{orgID}, args...)...)
		if err != nil {
			return fmt.Errorf("rbac_repo: remove role: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrRoleNotFound
		}
		var left bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM user_roles ur
				JOIN roles r ON r.id = ur.role_id AND r.org_id = ur.org_id
				JOIN users u ON u.id = ur.user_id AND u.org_id = ur.org_id
				WHERE ur.org_id = $1 AND $2 = ANY(r.permissions))`, orgID, model.PermRolesManage).Scan(&left); err != nil {
			return fmt.Errorf("rbac_repo: count role managers: %w", err)
		}
		if !left {
			return ErrLastRoleManager
		}
		return nil
	})
}

// AssignRole gives a member of the org one of the org's own roles. A user or a
// role of another org is ErrRoleNotFound.
func (r *rbacRepository) AssignRole(ctx context.Context, ur *model.UserRole) error {
	const sql = `
		INSERT INTO user_roles (user_id, role_id, org_id, granted_by)
		SELECT u.id, r.id, r.org_id, $4
		FROM users u JOIN roles r ON r.org_id = u.org_id
		WHERE u.id = $1 AND r.id = $2 AND r.org_id = $3
		ON CONFLICT (user_id, role_id, org_id) DO UPDATE SET role_id = EXCLUDED.role_id`

	tag, err := r.pool.Exec(ctx, sql, ur.UserID, ur.RoleID, ur.OrgID, ur.GrantedBy)
	if err != nil {
		return fmt.Errorf("rbac_repo: assign role: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrRoleNotFound
	}
	return nil
}

// RemoveRole also takes "admin" off the account's legacy role field when the
// person no longer holds the admin role. Nothing here reads that field, but
// migration 000032 falls back to it, and versions before this one gave the role
// back from it on every start: without this a rollback would undo the removal.
func (r *rbacRepository) RemoveRole(ctx context.Context, userID, roleID, orgID uuid.UUID) error {
	return r.keepingAManager(ctx, orgID, `
		WITH gone AS (
			DELETE FROM user_roles WHERE org_id = $1 AND user_id = $2 AND role_id = $3 RETURNING user_id
		), legacy AS (
			UPDATE users u SET role = 'member', updated_at = NOW()
			FROM gone
			WHERE u.id = gone.user_id AND u.org_id = $1 AND u.role = 'admin' AND NOT EXISTS (
				SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id AND r.org_id = ur.org_id
				WHERE ur.user_id = u.id AND ur.org_id = $1 AND ur.role_id <> $3 AND r.is_system AND r.name = 'admin')
		)
		SELECT 1 FROM gone`, userID, roleID)
}

func (r *rbacRepository) ListUserRoles(ctx context.Context, userID, orgID uuid.UUID) ([]model.Role, error) {
	const sql = `
		SELECT r.id, r.org_id, r.name, r.description, r.permissions, r.is_system, r.created_at, r.updated_at
		FROM roles r
		JOIN user_roles ur ON ur.role_id = r.id AND ur.org_id = r.org_id
		WHERE ur.user_id = $1 AND ur.org_id = $2
		ORDER BY r.name`

	rows, err := r.pool.Query(ctx, sql, userID, orgID)
	if err != nil {
		return nil, fmt.Errorf("rbac_repo: list user roles: %w", err)
	}
	defer rows.Close()

	var roles []model.Role
	for rows.Next() {
		var role model.Role
		if err := rows.Scan(&role.ID, &role.OrgID, &role.Name, &role.Description,
			&role.Permissions, &role.IsSystem, &role.CreatedAt, &role.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("rbac_repo: scan user role: %w", err)
		}
		roles = append(roles, role)
	}
	return roles, rows.Err()
}

// EnsureSystemRoles creates the four system roles for an org if they don't exist.
func (r *rbacRepository) EnsureSystemRoles(ctx context.Context, orgID uuid.UUID) error {
	for name, perms := range model.SystemRolePermissions {
		const sql = `
			INSERT INTO roles (org_id, name, permissions, is_system)
			VALUES ($1, $2, $3, true)
			ON CONFLICT (org_id, name) DO NOTHING`
		if _, err := r.pool.Exec(ctx, sql, orgID, name, perms); err != nil {
			return fmt.Errorf("rbac_repo: ensure system role %q: %w", name, err)
		}
	}
	return nil
}
