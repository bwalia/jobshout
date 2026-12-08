package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jobshout/server/internal/model"
)

// TaskRunListFilter narrows ListByOrg. Empty fields mean no filter.
type TaskRunListFilter struct {
	Status  string     // exact status match when non-empty
	AgentID *uuid.UUID // nil = any agent
}

// TaskRunRepository persists on-demand task runs.
type TaskRunRepository interface {
	Create(ctx context.Context, run *model.TaskRun) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.TaskRun, error)
	Update(ctx context.Context, run *model.TaskRun) error
	ListByTask(ctx context.Context, taskID uuid.UUID, pagination model.PaginationParams) (*model.PaginatedResponse[model.TaskRun], error)
	ListByOrg(ctx context.Context, orgID uuid.UUID, pagination model.PaginationParams, filter TaskRunListFilter) (*model.PaginatedResponse[model.TaskRun], error)
	// CountActiveByTask is queued+running+awaiting_approval+paused runs for a board card. Used so a
	// finished run does not mark the card Done while another run is still live.
	CountActiveByTask(ctx context.Context, taskID uuid.UUID) (int, error)
	// GetByExecutionID returns the run linked to an agent execution, or
	// (nil, nil) when the execution was not launched as a task run.
	GetByExecutionID(ctx context.Context, executionID uuid.UUID) (*model.TaskRun, error)

	// LatestByTask is the task's newest run, or (nil, nil) when it has none.
	LatestByTask(ctx context.Context, taskID uuid.UUID) (*model.TaskRun, error)
	// RequestControl records a pending "pause" or "stop" for the loop to act on
	// at its next iteration. ok is false when the run is not running.
	RequestControl(ctx context.Context, id uuid.UUID, signal string) (ok bool, err error)
	// PollControl returns the run's pending request and current status: what
	// the loop reads between iterations.
	PollControl(ctx context.Context, id uuid.UUID) (signal, status string, err error)
	// SaveCheckpoint stores the paused loop's state for Resume.
	SaveCheckpoint(ctx context.Context, id uuid.UUID, state []byte) error
	// MarkStopped makes an active run stopped. ok is false when the run had
	// already ended (completed, failed or stopped).
	MarkStopped(ctx context.Context, id uuid.UUID, by *uuid.UUID) (ok bool, err error)
	// ClaimResume moves a paused run back to queued and returns its checkpoint.
	// Atomic, so two Resume clicks start one loop: ok is false for the second.
	ClaimResume(ctx context.Context, id uuid.UUID) (state []byte, ok bool, err error)
}

type taskRunRepository struct {
	pool *pgxpool.Pool
}

func NewTaskRunRepository(pool *pgxpool.Pool) TaskRunRepository {
	return &taskRunRepository{pool: pool}
}

const taskRunColumns = `
	id, task_id, agent_id, org_id, execution_id, status, prompt, engine,
	model_provider, model_name, skill_slugs, inputs, debug, output, error_message,
	total_tokens, cost_usd, latency_ms, iterations, requested_by,
	started_at, completed_at, created_at, updated_at, pending_approval_id,
	control_requested, paused_at, stopped_at, stopped_by`

func scanTaskRun(row pgx.Row) (*model.TaskRun, error) {
	run := &model.TaskRun{}
	var inputsRaw []byte
	if err := row.Scan(
		&run.ID, &run.TaskID, &run.AgentID, &run.OrgID, &run.ExecutionID, &run.Status,
		&run.Prompt, &run.Engine, &run.ModelProvider, &run.ModelName, &run.SkillSlugs,
		&inputsRaw, &run.Debug, &run.Output, &run.ErrorMessage,
		&run.TotalTokens, &run.CostUSD, &run.LatencyMs, &run.Iterations, &run.RequestedBy,
		&run.StartedAt, &run.CompletedAt, &run.CreatedAt, &run.UpdatedAt, &run.PendingApprovalID,
		&run.ControlRequested, &run.PausedAt, &run.StoppedAt, &run.StoppedBy,
	); err != nil {
		return nil, err
	}
	if len(inputsRaw) > 0 {
		_ = json.Unmarshal(inputsRaw, &run.Inputs)
	}
	return run, nil
}

func (r *taskRunRepository) Create(ctx context.Context, run *model.TaskRun) error {
	inputs, err := marshalInputs(run.Inputs)
	if err != nil {
		return err
	}
	if run.SkillSlugs == nil {
		run.SkillSlugs = []string{}
	}
	query := `
		INSERT INTO task_runs (
			id, task_id, agent_id, org_id, execution_id, status, prompt, engine,
			model_provider, model_name, skill_slugs, inputs, debug, output, error_message,
			total_tokens, cost_usd, latency_ms, iterations, requested_by,
			started_at, completed_at, created_at, updated_at, pending_approval_id
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
			$16, $17, $18, $19, $20, $21, $22, NOW(), NOW(), $23)
		RETURNING created_at, updated_at`

	return r.pool.QueryRow(ctx, query,
		run.ID, run.TaskID, run.AgentID, run.OrgID, run.ExecutionID, run.Status,
		run.Prompt, run.Engine, run.ModelProvider, run.ModelName, run.SkillSlugs,
		inputs, run.Debug, run.Output, run.ErrorMessage,
		run.TotalTokens, run.CostUSD, run.LatencyMs, run.Iterations, run.RequestedBy,
		run.StartedAt, run.CompletedAt, run.PendingApprovalID,
	).Scan(&run.CreatedAt, &run.UpdatedAt)
}

func (r *taskRunRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.TaskRun, error) {
	query := `SELECT ` + taskRunColumns + ` FROM task_runs WHERE id = $1`
	run, err := scanTaskRun(r.pool.QueryRow(ctx, query, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("task run not found")
		}
		return nil, fmt.Errorf("finding task run: %w", err)
	}
	return run, nil
}

func (r *taskRunRepository) Update(ctx context.Context, run *model.TaskRun) error {
	inputs, err := marshalInputs(run.Inputs)
	if err != nil {
		return err
	}
	if run.SkillSlugs == nil {
		run.SkillSlugs = []string{}
	}
	query := `
		UPDATE task_runs
		SET execution_id = $2, status = $3, prompt = $4, engine = $5,
		    model_provider = $6, model_name = $7, skill_slugs = $8, inputs = $9,
		    debug = $10, output = $11, error_message = $12, total_tokens = $13,
		    cost_usd = $14, latency_ms = $15, iterations = $16,
		    started_at = $17, completed_at = $18, pending_approval_id = $19, updated_at = NOW(),
		    -- A request is spent once the run leaves running/queued.
		    -- $3 is also the status column's value; the casts keep Postgres
		    -- deducing one type for it.
		    control_requested = CASE WHEN $3::varchar IN ('queued', 'running') THEN control_requested END,
		    paused_at = CASE WHEN $3::varchar = 'paused' THEN NOW() ELSE paused_at END
		-- A person's Stop wins: the goroutine that was running the run must
		-- never write it back to running, completed or failed.
		WHERE id = $1 AND status <> 'stopped'
		RETURNING created_at, updated_at`

	err = r.pool.QueryRow(ctx, query,
		run.ID, run.ExecutionID, run.Status, run.Prompt, run.Engine,
		run.ModelProvider, run.ModelName, run.SkillSlugs, inputs,
		run.Debug, run.Output, run.ErrorMessage, run.TotalTokens,
		run.CostUSD, run.LatencyMs, run.Iterations,
		run.StartedAt, run.CompletedAt, run.PendingApprovalID,
	).Scan(&run.CreatedAt, &run.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		// Stopped meanwhile (or deleted): keep the caller's copy honest.
		run.Status = model.TaskRunStatusStopped
		return nil
	}
	return err
}

func (r *taskRunRepository) LatestByTask(ctx context.Context, taskID uuid.UUID) (*model.TaskRun, error) {
	query := `SELECT ` + taskRunColumns + ` FROM task_runs WHERE task_id = $1
		ORDER BY created_at DESC LIMIT 1`
	run, err := scanTaskRun(r.pool.QueryRow(ctx, query, taskID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("finding latest task run: %w", err)
	}
	return run, nil
}

func (r *taskRunRepository) RequestControl(ctx context.Context, id uuid.UUID, signal string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE task_runs SET control_requested = $2, updated_at = NOW()
		WHERE id = $1 AND status = 'running'`, id, signal)
	if err != nil {
		return false, fmt.Errorf("requesting task run control: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *taskRunRepository) PollControl(ctx context.Context, id uuid.UUID) (string, string, error) {
	var signal *string
	var status string
	err := r.pool.QueryRow(ctx,
		`SELECT control_requested, status FROM task_runs WHERE id = $1`, id).Scan(&signal, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		// Deleted under the loop: nothing left to run for.
		return "stop", model.TaskRunStatusStopped, nil
	}
	if err != nil {
		return "", "", fmt.Errorf("polling task run control: %w", err)
	}
	if signal == nil {
		return "", status, nil
	}
	return *signal, status, nil
}

func (r *taskRunRepository) SaveCheckpoint(ctx context.Context, id uuid.UUID, state []byte) error {
	if _, err := r.pool.Exec(ctx,
		`UPDATE task_runs SET resume_state = $2, updated_at = NOW() WHERE id = $1`, id, state); err != nil {
		return fmt.Errorf("saving task run checkpoint: %w", err)
	}
	return nil
}

func (r *taskRunRepository) MarkStopped(ctx context.Context, id uuid.UUID, by *uuid.UUID) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE task_runs
		SET status = 'stopped', stopped_at = NOW(), stopped_by = $2, completed_at = NOW(),
		    control_requested = NULL, pending_approval_id = NULL,
		    error_message = COALESCE(error_message, 'Stopped by user'), updated_at = NOW()
		WHERE id = $1 AND status IN ('queued', 'running', 'awaiting_approval', 'paused')`, id, by)
	if err != nil {
		return false, fmt.Errorf("stopping task run: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *taskRunRepository) ClaimResume(ctx context.Context, id uuid.UUID) ([]byte, bool, error) {
	var state []byte
	err := r.pool.QueryRow(ctx, `
		UPDATE task_runs
		SET status = 'queued', paused_at = NULL, control_requested = NULL, updated_at = NOW()
		WHERE id = $1 AND status = 'paused'
		RETURNING resume_state`, id).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("claiming task run resume: %w", err)
	}
	return state, true, nil
}

func (r *taskRunRepository) GetByExecutionID(ctx context.Context, executionID uuid.UUID) (*model.TaskRun, error) {
	query := `SELECT ` + taskRunColumns + ` FROM task_runs WHERE execution_id = $1
		ORDER BY created_at DESC LIMIT 1`
	run, err := scanTaskRun(r.pool.QueryRow(ctx, query, executionID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("finding task run by execution: %w", err)
	}
	return run, nil
}

func (r *taskRunRepository) CountActiveByTask(ctx context.Context, taskID uuid.UUID) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM task_runs
		WHERE task_id = $1 AND status IN ('queued', 'running', 'awaiting_approval', 'paused')`, taskID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("counting active task runs: %w", err)
	}
	return n, nil
}

func (r *taskRunRepository) ListByTask(ctx context.Context, taskID uuid.UUID, pagination model.PaginationParams) (*model.PaginatedResponse[model.TaskRun], error) {
	pagination.Normalize()

	var total int
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM task_runs WHERE task_id = $1`, taskID).Scan(&total); err != nil {
		return nil, fmt.Errorf("counting task runs: %w", err)
	}

	query := `SELECT ` + taskRunColumns + `
		FROM task_runs WHERE task_id = $1
		ORDER BY created_at DESC LIMIT $2 OFFSET $3`
	return r.listPaged(ctx, query, taskID, pagination, total)
}

func (r *taskRunRepository) ListByOrg(ctx context.Context, orgID uuid.UUID, pagination model.PaginationParams, filter TaskRunListFilter) (*model.PaginatedResponse[model.TaskRun], error) {
	pagination.Normalize()

	where, args := buildOrgRunWhere(orgID, filter)
	var total int
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM task_runs WHERE `+where, args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("counting task runs: %w", err)
	}

	limitIdx := len(args) + 1
	offsetIdx := len(args) + 2
	query := fmt.Sprintf(
		`SELECT %s FROM task_runs WHERE %s ORDER BY created_at DESC LIMIT $%d OFFSET $%d`,
		taskRunColumns, where, limitIdx, offsetIdx,
	)
	args = append(args, pagination.PerPage, pagination.Offset())
	return r.listPagedArgs(ctx, query, args, pagination, total)
}

// buildOrgRunWhere returns the WHERE clause (without the WHERE keyword) and
// its bind args for an org-scoped run list. Exported for unit tests via the
// package-level test of the same name.
func buildOrgRunWhere(orgID uuid.UUID, filter TaskRunListFilter) (string, []any) {
	where := "org_id = $1"
	args := []any{orgID}
	if filter.Status != "" {
		args = append(args, filter.Status)
		where += fmt.Sprintf(" AND status = $%d", len(args))
	}
	if filter.AgentID != nil {
		args = append(args, *filter.AgentID)
		where += fmt.Sprintf(" AND agent_id = $%d", len(args))
	}
	return where, args
}

func (r *taskRunRepository) listPaged(ctx context.Context, query string, scope uuid.UUID, pagination model.PaginationParams, total int) (*model.PaginatedResponse[model.TaskRun], error) {
	return r.listPagedArgs(ctx, query, []any{scope, pagination.PerPage, pagination.Offset()}, pagination, total)
}

func (r *taskRunRepository) listPagedArgs(ctx context.Context, query string, args []any, pagination model.PaginationParams, total int) (*model.PaginatedResponse[model.TaskRun], error) {
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing task runs: %w", err)
	}
	defer rows.Close()

	runs := make([]model.TaskRun, 0, pagination.PerPage)
	for rows.Next() {
		run, err := scanTaskRun(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning task run: %w", err)
		}
		runs = append(runs, *run)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &model.PaginatedResponse[model.TaskRun]{
		Data:       runs,
		Total:      total,
		Page:       pagination.Page,
		PerPage:    pagination.PerPage,
		TotalPages: (total + pagination.PerPage - 1) / pagination.PerPage,
	}, nil
}

// marshalInputs renders the free-form inputs map as JSONB bytes, defaulting to
// an empty object so the NOT NULL column is always satisfied.
func marshalInputs(inputs map[string]any) ([]byte, error) {
	if len(inputs) == 0 {
		return []byte("{}"), nil
	}
	b, err := json.Marshal(inputs)
	if err != nil {
		return nil, fmt.Errorf("marshalling task run inputs: %w", err)
	}
	return b, nil
}
