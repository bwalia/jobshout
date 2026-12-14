package repository

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jobshout/server/internal/boardsync"
)

// BoardSyncRepository is boardsync.Store on Postgres.
type BoardSyncRepository struct {
	pool  *pgxpool.Pool
	tasks *taskRepository
}

// NewBoardSyncRepository returns the board sync store.
func NewBoardSyncRepository(pool *pgxpool.Pool) *BoardSyncRepository {
	return &BoardSyncRepository{pool: pool, tasks: &taskRepository{pool: pool}}
}

// Candidates lists agent-run board tasks that are in progress or stalled:
// cards with an agent assigned and some agent work behind them (a job, a
// task run, or a launch's run id). Cleared jobs still count, so a card whose
// finished job was deleted from the Jobs list is not mistaken for a quiet one.
func (r *BoardSyncRepository) Candidates(ctx context.Context, limit int) ([]boardsync.Candidate, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT t.id, t.status,
		       COALESCE(h.changed_at, t.created_at) AS status_changed_at,
		       GREATEST(t.updated_at, COALESCE(h.changed_at, t.created_at), COALESCE(lr.updated_at, t.created_at)) AS last_activity,
		       COALESCE(lj.status, ''), COALESCE(lj.error_message, ''),
		       CASE WHEN lj.status IN ('completed','failed','stopped')
		            THEN COALESCE(lj.completed_at, lj.stopped_at, lj.updated_at) END AS job_ended_at,
		       COALESCE(lr.status IN ('queued','running','awaiting_approval','paused'), FALSE) AS run_active
		FROM tasks t
		LEFT JOIN LATERAL (
		    SELECT MAX(changed_at) AS changed_at FROM task_status_history WHERE task_id = t.id
		) h ON TRUE
		LEFT JOIN LATERAL (
		    SELECT j.status, j.error_message, j.completed_at, j.stopped_at, j.updated_at
		    FROM jobs j WHERE j.board_task_id = t.id ORDER BY j.created_at DESC LIMIT 1
		) lj ON TRUE
		LEFT JOIN LATERAL (
		    SELECT tr.status, tr.updated_at FROM task_runs tr WHERE tr.task_id = t.id ORDER BY tr.created_at DESC LIMIT 1
		) lr ON TRUE
		WHERE t.status IN ('in_progress','stalled')
		  AND t.assigned_agent_id IS NOT NULL
		  AND (lj.status IS NOT NULL OR lr.status IS NOT NULL OR t.metadata ? 'run_id')
		ORDER BY t.updated_at
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("board_sync: candidates: %w", err)
	}
	defer rows.Close()
	var out []boardsync.Candidate
	for rows.Next() {
		var c boardsync.Candidate
		if err := rows.Scan(&c.TaskID, &c.Status, &c.StatusChangedAt, &c.LastActivity,
			&c.JobStatus, &c.JobError, &c.JobEndedAt, &c.RunActive); err != nil {
			return nil, fmt.Errorf("board_sync: scan: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Apply moves the card through the usual transition (history, position,
// completed_at) and keeps the reason as metadata.board_note.
func (r *BoardSyncRepository) Apply(ctx context.Context, m boardsync.Move) error {
	if err := r.tasks.TransitionStatus(ctx, m.TaskID, m.To, nil); err != nil {
		return err
	}
	_, err := r.pool.Exec(ctx, `UPDATE tasks
		SET metadata = COALESCE(metadata, '{}'::jsonb) || jsonb_build_object('board_note', $2::text, 'board_note_at', NOW())
		WHERE id = $1`, m.TaskID, m.Reason)
	if err != nil {
		return fmt.Errorf("board_sync: note: %w", err)
	}
	return nil
}
