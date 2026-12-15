package repository

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jobshout/server/internal/model"
)

// PushTargetRepository finds the device tokens a notification goes to.
type PushTargetRepository interface {
	// OrgTargets is every push-enabled device of the org's users.
	OrgTargets(ctx context.Context, orgID uuid.UUID) ([]model.PushTarget, error)
	// UserTargets is every push-enabled device of one user.
	UserTargets(ctx context.Context, userID uuid.UUID) ([]model.PushTarget, error)
	// Forget clears a token the push service says is no longer registered
	// (the app was uninstalled, or the token rotated).
	Forget(ctx context.Context, token string) error
}

type pushTargetRepository struct {
	pool *pgxpool.Pool
}

// NewPushTargetRepository creates a PushTargetRepository backed by PostgreSQL.
func NewPushTargetRepository(pool *pgxpool.Pool) PushTargetRepository {
	return &pushTargetRepository{pool: pool}
}

func (r *pushTargetRepository) OrgTargets(ctx context.Context, orgID uuid.UUID) ([]model.PushTarget, error) {
	return r.targets(ctx, `
		SELECT d.push_token, d.push_provider FROM devices d
		JOIN users u ON u.id = d.user_id
		WHERE u.org_id = $1 AND d.push_token IS NOT NULL AND d.push_token <> ''`, orgID)
}

func (r *pushTargetRepository) UserTargets(ctx context.Context, userID uuid.UUID) ([]model.PushTarget, error) {
	return r.targets(ctx, `
		SELECT push_token, push_provider FROM devices
		WHERE user_id = $1 AND push_token IS NOT NULL AND push_token <> ''`, userID)
}

func (r *pushTargetRepository) targets(ctx context.Context, query string, id uuid.UUID) ([]model.PushTarget, error) {
	rows, err := r.pool.Query(ctx, query, id)
	if err != nil {
		return nil, fmt.Errorf("listing push targets: %w", err)
	}
	defer rows.Close()
	var out []model.PushTarget
	for rows.Next() {
		var t model.PushTarget
		if err := rows.Scan(&t.Token, &t.Provider); err != nil {
			return nil, fmt.Errorf("scanning push target: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *pushTargetRepository) Forget(ctx context.Context, token string) error {
	if _, err := r.pool.Exec(ctx,
		`UPDATE devices SET push_token = NULL, push_environment = NULL WHERE push_token = $1`, token); err != nil {
		return fmt.Errorf("forgetting push token: %w", err)
	}
	return nil
}
