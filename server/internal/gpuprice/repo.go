package gpuprice

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Run is one price check.
type Run struct {
	ID         uuid.UUID  `json:"id"`
	OrgID      uuid.UUID  `json:"-"`
	Source     string     `json:"source"` // schedule | person
	Proposing  bool       `json:"proposing"`
	Status     string     `json:"status"` // running | completed | failed
	Report     *Report    `json:"report,omitempty"`
	Error      string     `json:"error,omitempty"`
	StartedBy  *uuid.UUID `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

// Point is one GPU on one day.
type Point struct {
	At           time.Time `json:"at"`
	CurrentMinor int64     `json:"current_price_minor"`
	MedianMinor  *int64    `json:"median_minor"`
	TargetMinor  *int64    `json:"target_minor"`
	Outcome      string    `json:"outcome"`
}

// Store keeps the runs.
type Store interface {
	SaveRun(ctx context.Context, r *Run) error
	LatestRun(ctx context.Context, orgID uuid.UUID) (*Run, error)
	ListRuns(ctx context.Context, orgID uuid.UUID, limit int) ([]Run, error)
	History(ctx context.Context, orgID uuid.UUID, productUUID string, limit int) ([]Point, error)
	UserEmail(ctx context.Context, userID uuid.UUID) (string, error)
}

// Repo is Store on Postgres.
type Repo struct{ pool *pgxpool.Pool }

// NewRepo builds a Repo.
func NewRepo(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

// SaveRun inserts a run, or records how it ended.
func (r *Repo) SaveRun(ctx context.Context, run *Run) error {
	var report []byte
	if run.Report != nil {
		b, err := json.Marshal(run.Report)
		if err != nil {
			return err
		}
		report = b
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO gpu_price_runs (id, org_id, source, proposing, status, report, error_message, started_by, created_at, finished_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (id) DO UPDATE SET status = EXCLUDED.status, report = EXCLUDED.report,
			error_message = EXCLUDED.error_message, finished_at = EXCLUDED.finished_at`,
		run.ID, run.OrgID, run.Source, run.Proposing, run.Status, report, run.Error, run.StartedBy, run.CreatedAt, run.FinishedAt)
	return err
}

const runCols = `id, org_id, source, proposing, status, error_message, created_at, finished_at`

// LatestRun is the newest finished check with its report; nil when there is none.
func (r *Repo) LatestRun(ctx context.Context, orgID uuid.UUID) (*Run, error) {
	var run Run
	var report []byte
	err := r.pool.QueryRow(ctx, `SELECT `+runCols+`, report FROM gpu_price_runs
		WHERE org_id = $1 AND status = 'completed' ORDER BY created_at DESC LIMIT 1`, orgID).
		Scan(&run.ID, &run.OrgID, &run.Source, &run.Proposing, &run.Status, &run.Error, &run.CreatedAt, &run.FinishedAt, &report)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &run, json.Unmarshal(report, &run.Report)
}

// ListRuns lists checks, newest first, with only the report's totals.
func (r *Repo) ListRuns(ctx context.Context, orgID uuid.UUID, limit int) ([]Run, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+runCols+`, report->'summary' FROM gpu_price_runs
		WHERE org_id = $1 ORDER BY created_at DESC LIMIT $2`, orgID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Run, error) {
		var run Run
		var summary []byte
		err := row.Scan(&run.ID, &run.OrgID, &run.Source, &run.Proposing, &run.Status, &run.Error, &run.CreatedAt, &run.FinishedAt, &summary)
		if err == nil && summary != nil {
			run.Report = &Report{}
			err = json.Unmarshal(summary, &run.Report.Summary)
		}
		return run, err
	})
}

// History is one GPU over the past checks, newest first.
func (r *Repo) History(ctx context.Context, orgID uuid.UUID, productUUID string, limit int) ([]Point, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT r.created_at, (i->>'current_price_minor')::bigint, (i->>'median_minor')::bigint, (i->>'target_minor')::bigint, i->>'outcome'
		  FROM gpu_price_runs r CROSS JOIN LATERAL jsonb_array_elements(r.report->'items') i
		 WHERE r.org_id = $1 AND r.status = 'completed' AND i->>'product_uuid' = $2
		 ORDER BY r.created_at DESC LIMIT $3`, orgID, productUUID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Point])
}

// UserEmail names the person who decided, for the shop's audit trail.
func (r *Repo) UserEmail(ctx context.Context, userID uuid.UUID) (string, error) {
	var email string
	err := r.pool.QueryRow(ctx, `SELECT email FROM users WHERE id = $1`, userID).Scan(&email)
	return email, err
}
