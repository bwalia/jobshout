// Package phone is the internet phone: people of one workspace call each other
// from the browser. The server only introduces the two browsers and keeps the
// history; the sound goes between them (WebRTC) and never comes here.
//
// Who is signed in and which calls are live is held in memory, so it works
// with one API server, not several.
package phone

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jobshout/server/internal/model"
)

// Permission is what using the phone takes: the same as the AI Receptionist,
// which answers when a person does not. Admins and operators have it.
const Permission = model.PermAgentsUpdate

// ErrNotFound covers someone who does not exist, is in another workspace, or
// may not use the phone: callers cannot tell which.
var ErrNotFound = errors.New("not found")

// Person is someone who can be called.
type Person struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Online bool      `json:"online"`
	Me     bool      `json:"me,omitempty"`
	// Reachable: they can be rung while JobShout is closed.
	Reachable bool `json:"reachable,omitempty"`
	// Guest is a customer without an account. The name is what they
	// typed, and empty once it is no longer kept.
	Guest bool `json:"guest,omitempty"`
}

// Record is one call in someone's history.
type Record struct {
	ID         uuid.UUID  `json:"id"`
	Outgoing   bool       `json:"outgoing"`
	With       Person     `json:"with"`
	Status     string     `json:"status"`
	Reason     string     `json:"reason,omitempty"`
	AI         bool       `json:"ai"`
	FromAI     bool       `json:"from_ai"`
	StartedAt  time.Time  `json:"started_at"`
	AnsweredAt *time.Time `json:"answered_at,omitempty"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
}

// Store is what the phone keeps.
type Store interface {
	// People are those of a workspace who may use the phone; only, if set,
	// limits it to one of them.
	People(ctx context.Context, orgID uuid.UUID, only *uuid.UUID) ([]Person, error)
	// Start notes a call. From a guest, caller is nobody in particular.
	Start(ctx context.Context, id, orgID, caller, callee uuid.UUID, from *guest, fromAI bool) error
	Answer(ctx context.Context, id uuid.UUID, at time.Time) error
	Finish(ctx context.Context, id uuid.UUID, status, reason string, answered *time.Time, at time.Time) error
	// ToAI notes that the caller's own unanswered call went to the AI.
	ToAI(ctx context.Context, orgID, caller, id uuid.UUID) error
	History(ctx context.Context, orgID, userID uuid.UUID) ([]Record, error)
	// CloseLost ends calls a stopped server left open.
	CloseLost(ctx context.Context) error
}

// Repo is Store on Postgres.
type Repo struct{ pool *pgxpool.Pool }

// NewRepo builds a Repo.
func NewRepo(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

func (r *Repo) People(ctx context.Context, orgID uuid.UUID, only *uuid.UUID) ([]Person, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT u.id, u.full_name FROM users u
		WHERE u.org_id = $1 AND ($3::uuid IS NULL OR u.id = $3) AND EXISTS (
			SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id
			WHERE ur.user_id = u.id AND ur.org_id = $1 AND $2 = ANY(r.permissions))
		ORDER BY lower(u.full_name), u.id`, orgID, Permission, only)
	if err != nil {
		return nil, fmt.Errorf("phone: people: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (p Person, err error) {
		return p, row.Scan(&p.ID, &p.Name)
	})
}

func (r *Repo) exec(ctx context.Context, what, sql string, args ...any) error {
	if _, err := r.pool.Exec(ctx, sql, args...); err != nil {
		return fmt.Errorf("phone: %s: %w", what, err)
	}
	return nil
}

func (r *Repo) Start(ctx context.Context, id, orgID, caller, callee uuid.UUID, from *guest, fromAI bool) error {
	user, name, business := &caller, "", (*uuid.UUID)(nil)
	if from != nil {
		user, name, business = nil, from.name, &from.business
	}
	return r.exec(ctx, "start", `INSERT INTO phone_calls (id, org_id, caller_id, callee_id, guest_name, business_id, from_ai)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, orgID, user, callee, name, business, fromAI)
}

func (r *Repo) Answer(ctx context.Context, id uuid.UUID, at time.Time) error {
	return r.exec(ctx, "answer", `UPDATE phone_calls SET status='connected', answered_at=$2 WHERE id=$1 AND ended_at IS NULL`, id, at)
}

func (r *Repo) Finish(ctx context.Context, id uuid.UUID, status, reason string, answered *time.Time, at time.Time) error {
	return r.exec(ctx, "finish", `UPDATE phone_calls SET status=$2, reason=$3, answered_at=$4, ended_at=$5 WHERE id=$1 AND ended_at IS NULL`, id, status, reason, answered, at)
}

func (r *Repo) ToAI(ctx context.Context, orgID, caller, id uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, `UPDATE phone_calls SET ai=TRUE WHERE org_id=$1 AND caller_id=$2 AND id=$3 AND answered_at IS NULL`, orgID, caller, id)
	if err != nil {
		return fmt.Errorf("phone: to the ai: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repo) History(ctx context.Context, orgID, userID uuid.UUID) ([]Record, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT c.id, c.caller_id IS NOT DISTINCT FROM $2, COALESCE(u.id, '00000000-0000-0000-0000-000000000000'),
			COALESCE(u.full_name, c.guest_name), c.caller_id IS NULL, c.status, c.reason, c.ai, c.from_ai, c.started_at, c.answered_at, c.ended_at
		FROM phone_calls c LEFT JOIN users u ON u.id = CASE WHEN c.caller_id = $2 THEN c.callee_id ELSE c.caller_id END
		WHERE c.org_id = $1 AND (c.caller_id = $2 OR c.callee_id = $2)
		ORDER BY c.started_at DESC LIMIT 50`, orgID, userID)
	if err != nil {
		return nil, fmt.Errorf("phone: history: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (c Record, err error) {
		return c, row.Scan(&c.ID, &c.Outgoing, &c.With.ID, &c.With.Name, &c.With.Guest, &c.Status, &c.Reason, &c.AI, &c.FromAI, &c.StartedAt, &c.AnsweredAt, &c.EndedAt)
	})
}

func (r *Repo) CloseLost(ctx context.Context) error {
	return r.exec(ctx, "close lost", `UPDATE phone_calls SET ended_at=NOW(), reason='lost',
		status = CASE WHEN answered_at IS NULL THEN 'missed' ELSE 'ended' END WHERE ended_at IS NULL`)
}
