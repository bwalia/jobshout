package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jobshout/server/internal/jobs"
)

// JobRepository is the Postgres jobs.Store.
type JobRepository struct{ pool *pgxpool.Pool }

var _ jobs.Store = (*JobRepository)(nil)

// NewJobRepository returns the jobs store.
func NewJobRepository(pool *pgxpool.Pool) *JobRepository { return &JobRepository{pool: pool} }

const jobColumns = `j.id, j.org_id, j.user_id, COALESCE(u.full_name, ''), j.title, j.source, j.type, j.status,
	j.progress, COALESCE(j.progress_message, ''), j.can_pause, j.can_stop, j.control_requested,
	j.checkpoint, j.input, j.result, COALESCE(j.error_message, ''), j.usage_event_id,
	COALESCE(j.run_kind, ''), j.run_id, j.board_task_id, j.agent_id, j.retry_of,
	j.started_at, j.paused_at, j.stopped_at, j.stopped_by, j.completed_at, j.created_at, j.updated_at`

const jobFrom = ` FROM jobs j LEFT JOIN users u ON u.id = j.user_id `

func scanJob(row pgx.Row) (*jobs.Job, error) {
	var j jobs.Job
	var progress *int16
	var checkpoint, input, result []byte
	err := row.Scan(&j.ID, &j.OrgID, &j.UserID, &j.UserName, &j.Title, &j.Source, &j.Type, &j.Status,
		&progress, &j.ProgressMessage, &j.CanPause, &j.CanStop, &j.ControlRequested,
		&checkpoint, &input, &result, &j.ErrorMessage, &j.UsageEventID,
		&j.RunKind, &j.RunID, &j.BoardTaskID, &j.AgentID, &j.RetryOf,
		&j.StartedAt, &j.PausedAt, &j.StoppedAt, &j.StoppedBy, &j.CompletedAt, &j.CreatedAt, &j.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if progress != nil {
		p := int(*progress)
		j.Progress = &p
	}
	j.Checkpoint = raw(checkpoint)
	j.Input = raw(input)
	j.Result = raw(result)
	return &j, nil
}

func raw(b []byte) json.RawMessage {
	if len(b) == 0 {
		return nil
	}
	return json.RawMessage(b)
}

func nullJSON(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

func (r *JobRepository) Insert(ctx context.Context, j *jobs.Job) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO jobs (id, org_id, user_id, title, source, type, status, progress, progress_message,
		    can_pause, can_stop, input, result, error_message, usage_event_id, run_kind, run_id,
		    board_task_id, agent_id, retry_of, started_at, completed_at, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''),$10,$11,$12::jsonb,$13::jsonb,NULLIF($14,''),$15,
		    NULLIF($16,''),$17,
		    (SELECT id FROM tasks WHERE id = $18),
		    (SELECT id FROM agents WHERE id = $19),
		    (SELECT id FROM jobs WHERE id = $20),
		    $21,$22,$23,$23)
		ON CONFLICT (id) DO NOTHING`,
		j.ID, j.OrgID, j.UserID, j.Title, j.Source, j.Type, j.Status, j.Progress, j.ProgressMessage,
		j.CanPause, j.CanStop, nullJSON(j.Input), nullJSON(j.Result), j.ErrorMessage, j.UsageEventID, j.RunKind, j.RunID,
		j.BoardTaskID, j.AgentID, j.RetryOf, j.StartedAt, j.CompletedAt, j.CreatedAt)
	if err != nil {
		return fmt.Errorf("job_repo: insert: %w", err)
	}
	return nil
}

func (r *JobRepository) Get(ctx context.Context, id uuid.UUID) (*jobs.Job, error) {
	j, err := scanJob(r.pool.QueryRow(ctx, `SELECT `+jobColumns+jobFrom+`WHERE j.id = $1 AND j.deleted_at IS NULL`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, jobs.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("job_repo: get: %w", err)
	}
	return j, nil
}

type jobWhere struct {
	conds []string
	args  []any
}

func (w *jobWhere) add(cond string, v ...any) {
	for _, a := range v {
		w.args = append(w.args, a)
		cond = strings.Replace(cond, "?", fmt.Sprintf("$%d", len(w.args)), 1)
	}
	w.conds = append(w.conds, cond)
}

func (w *jobWhere) sql() string { return strings.Join(w.conds, " AND ") }

func jobScopeWhere(s jobs.Scope) *jobWhere {
	w := &jobWhere{}
	w.add("j.deleted_at IS NULL")
	w.add("j.org_id = ?", s.OrgID)
	if s.UserID != nil {
		w.add("j.user_id = ?", *s.UserID)
	}
	return w
}

// jobScopeWhereWithDeleted is jobScopeWhere counting deleted jobs too: a
// job someone cleared from the list was still a run.
func jobScopeWhereWithDeleted(s jobs.Scope) *jobWhere {
	w := &jobWhere{}
	w.add("j.org_id = ?", s.OrgID)
	if s.UserID != nil {
		w.add("j.user_id = ?", *s.UserID)
	}
	return w
}

func jobFilterWhere(f jobs.Filter, withStatus bool) *jobWhere {
	w := jobScopeWhere(f.Scope)
	if withStatus && len(f.Statuses) > 0 {
		w.add("j.status = ANY(?)", f.Statuses)
	}
	if f.Source != "" {
		w.add("j.source = ?", f.Source)
	}
	if f.Type != "" {
		w.add("j.type = ?", f.Type)
	}
	if s := strings.TrimSpace(f.Search); s != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s) + "%"
		w.add("(j.title ILIKE ? OR j.source ILIKE ? OR COALESCE(j.progress_message,'') ILIKE ?)", like, like, like)
	}
	if f.AgentID != nil {
		w.add("j.agent_id = ?", *f.AgentID)
	}
	if f.BoardTaskID != nil {
		w.add("j.board_task_id = ?", *f.BoardTaskID)
	}
	if f.From != nil {
		w.add("j.created_at >= ?", *f.From)
	}
	if f.To != nil {
		w.add("j.created_at < ?", *f.To)
	}
	return w
}

func (r *JobRepository) List(ctx context.Context, f jobs.Filter) (*jobs.Page, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	if f.Page <= 0 {
		f.Page = 1
	}
	w := jobFilterWhere(f, true)
	var total int
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM jobs j WHERE `+w.sql(), w.args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("job_repo: count: %w", err)
	}
	args := append(append([]any{}, w.args...), f.Limit, (f.Page-1)*f.Limit)
	n := len(w.args)
	// Active work first, then newest.
	rows, err := r.pool.Query(ctx, `SELECT `+jobColumns+jobFrom+`WHERE `+w.sql()+
		fmt.Sprintf(` ORDER BY (j.status IN ('running','pending','paused')) DESC, j.created_at DESC LIMIT $%d OFFSET $%d`, n+1, n+2), args...)
	if err != nil {
		return nil, fmt.Errorf("job_repo: list: %w", err)
	}
	defer rows.Close()
	p := &jobs.Page{Data: []jobs.Job{}, Total: total, Page: f.Page, Limit: f.Limit}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, fmt.Errorf("job_repo: scan: %w", err)
		}
		p.Data = append(p.Data, *j)
	}
	p.TotalPages = (total + f.Limit - 1) / f.Limit
	return p, rows.Err()
}

func (r *JobRepository) Counts(ctx context.Context, f jobs.Filter) (map[string]int, error) {
	w := jobFilterWhere(f, false)
	rows, err := r.pool.Query(ctx, `SELECT j.status, COUNT(*) FROM jobs j WHERE `+w.sql()+` GROUP BY j.status`, w.args...)
	if err != nil {
		return nil, fmt.Errorf("job_repo: counts: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for _, s := range jobs.AllStatuses {
		out[s] = 0
	}
	total := 0
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		out[s] = n
		total += n
	}
	out["all"] = total
	return out, rows.Err()
}

func (r *JobRepository) FinishedPerDay(ctx context.Context, s jobs.Scope, from time.Time, loc *time.Location) (map[string]jobs.DayCount, error) {
	w := jobScopeWhere(s)
	w.add("j.status IN ('completed','failed')")
	w.add("j.completed_at >= ?", from)
	w.args = append(w.args, loc.String())
	tz := fmt.Sprintf("$%d", len(w.args))
	rows, err := r.pool.Query(ctx, `SELECT to_char((j.completed_at AT TIME ZONE `+tz+`)::date, 'YYYY-MM-DD') AS day,
		    COUNT(*) FILTER (WHERE j.status = 'completed'),
		    COUNT(*) FILTER (WHERE j.status = 'failed')
		FROM jobs j WHERE `+w.sql()+` GROUP BY day`, w.args...)
	if err != nil {
		return nil, fmt.Errorf("job_repo: finished per day: %w", err)
	}
	defer rows.Close()
	out := map[string]jobs.DayCount{}
	for rows.Next() {
		var d jobs.DayCount
		if err := rows.Scan(&d.Day, &d.Completed, &d.Failed); err != nil {
			return nil, err
		}
		out[d.Day] = d
	}
	return out, rows.Err()
}

func (r *JobRepository) UsageByAgent(ctx context.Context, s jobs.Scope) ([]jobs.AgentUse, error) {
	w := jobScopeWhereWithDeleted(s)
	w.add("j.agent_id IS NOT NULL")
	rows, err := r.pool.Query(ctx, `SELECT j.agent_id,
		    MAX(j.created_at),
		    (array_agg(j.status ORDER BY j.created_at DESC))[1],
		    COUNT(*),
		    COUNT(*) FILTER (WHERE j.status = 'failed')
		FROM jobs j WHERE `+w.sql()+` GROUP BY j.agent_id`, w.args...)
	if err != nil {
		return nil, fmt.Errorf("job_repo: usage by agent: %w", err)
	}
	defer rows.Close()
	out := []jobs.AgentUse{}
	for rows.Next() {
		var u jobs.AgentUse
		if err := rows.Scan(&u.AgentID, &u.LastAt, &u.LastStatus, &u.Runs, &u.Failed); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (r *JobRepository) Sources(ctx context.Context, s jobs.Scope) ([]string, error) {
	w := jobScopeWhere(s)
	rows, err := r.pool.Query(ctx, `SELECT DISTINCT j.source FROM jobs j WHERE `+w.sql()+` AND j.source <> '' ORDER BY 1 LIMIT 100`, w.args...)
	if err != nil {
		return nil, fmt.Errorf("job_repo: sources: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *JobRepository) Events(ctx context.Context, id uuid.UUID, limit int) ([]jobs.Event, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT e.id, e.kind, COALESCE(e.status,''), e.progress, COALESCE(e.message,''), e.actor_id,
		       COALESCE(u.full_name,''), e.created_at
		FROM job_events e LEFT JOIN users u ON u.id = e.actor_id
		WHERE e.job_id = $1 ORDER BY e.id DESC LIMIT $2`, id, limit)
	if err != nil {
		return nil, fmt.Errorf("job_repo: events: %w", err)
	}
	defer rows.Close()
	out := []jobs.Event{}
	for rows.Next() {
		var e jobs.Event
		var p *int16
		if err := rows.Scan(&e.ID, &e.Kind, &e.Status, &p, &e.Message, &e.ActorID, &e.ActorName, &e.CreatedAt); err != nil {
			return nil, err
		}
		if p != nil {
			v := int(*p)
			e.Progress = &v
		}
		out = append(out, e)
	}
	// Oldest first reads as a story.
	for i, k := 0, len(out)-1; i < k; i, k = i+1, k-1 {
		out[i], out[k] = out[k], out[i]
	}
	return out, rows.Err()
}

func (r *JobRepository) Link(ctx context.Context, id uuid.UUID, runKind string, runID *uuid.UUID, canPause bool) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE jobs SET run_kind = NULLIF($2,''), run_id = COALESCE($3, run_id),
		    can_pause = can_pause OR $4, updated_at = NOW()
		WHERE id = $1`, id, runKind, runID, canPause)
	if err != nil {
		return fmt.Errorf("job_repo: link: %w", err)
	}
	return nil
}

func (r *JobRepository) Progress(ctx context.Context, id uuid.UUID, pct *int, msg string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE jobs SET progress = COALESCE($2, progress),
		    progress_message = COALESCE(NULLIF($3,''), progress_message),
		    status = CASE WHEN status = 'pending' THEN 'running' ELSE status END,
		    started_at = COALESCE(started_at, NOW()),
		    updated_at = NOW()
		WHERE id = $1 AND status IN ('pending','running') AND deleted_at IS NULL`, id, pct, msg)
	if err != nil {
		return fmt.Errorf("job_repo: progress: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	if msg == "" && pct == nil {
		return nil
	}
	return r.AddEvent(ctx, id, jobs.Event{Kind: jobs.EventProgress, Progress: pct, Message: msg})
}

func (r *JobRepository) SetStatus(ctx context.Context, id uuid.UUID, c jobs.Change) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE jobs SET
		    status = $2::varchar,
		    control_requested = NULL,
		    progress = COALESCE($3, progress),
		    error_message = CASE WHEN $2::varchar = 'failed' THEN NULLIF($4,'') ELSE error_message END,
		    result = COALESCE($5::jsonb, result),
		    started_at = CASE WHEN $2::varchar = 'running' THEN COALESCE(started_at, NOW()) ELSE started_at END,
		    paused_at = CASE WHEN $2::varchar = 'paused' THEN NOW() WHEN $2::varchar = 'running' THEN NULL ELSE paused_at END,
		    stopped_at = CASE WHEN $2::varchar = 'stopped' THEN NOW() ELSE stopped_at END,
		    stopped_by = CASE WHEN $2::varchar = 'stopped' THEN $6 ELSE stopped_by END,
		    completed_at = CASE WHEN $2::varchar IN ('completed','failed','stopped') THEN NOW() ELSE completed_at END,
		    updated_at = NOW()
		WHERE id = $1 AND status = ANY($7) AND deleted_at IS NULL`,
		id, c.To, c.Progress, c.Error, nullJSON(c.Result), c.By, c.From)
	if err != nil {
		return false, fmt.Errorf("job_repo: set status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	return true, r.AddEvent(ctx, id, jobs.Event{Kind: jobs.EventStatus, Status: c.To, Message: c.Message, ActorID: c.By})
}

func (r *JobRepository) RequestControl(ctx context.Context, id uuid.UUID, sig jobs.Signal, by *uuid.UUID) (bool, error) {
	var v any
	if sig == jobs.Pause || sig == jobs.Stop {
		v = string(sig)
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE jobs SET control_requested = $2, updated_at = NOW()
		WHERE id = $1 AND status = 'running' AND deleted_at IS NULL`, id, v)
	if err != nil {
		return false, fmt.Errorf("job_repo: request control: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *JobRepository) PollControl(ctx context.Context, id uuid.UUID) (jobs.Signal, string, error) {
	var sig *string
	var status string
	var deleted *time.Time
	err := r.pool.QueryRow(ctx, `SELECT control_requested, status, deleted_at FROM jobs WHERE id = $1`, id).Scan(&sig, &status, &deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		// Never recorded (tracking was down): let the work carry on.
		return jobs.Continue, jobs.StatusRunning, nil
	}
	if err != nil {
		return jobs.Continue, "", err
	}
	if deleted != nil {
		return jobs.Stop, jobs.StatusStopped, nil
	}
	if sig == nil {
		return jobs.Continue, status, nil
	}
	return jobs.Signal(*sig), status, nil
}

func (r *JobRepository) SaveCheckpoint(ctx context.Context, id uuid.UUID, cp json.RawMessage) error {
	_, err := r.pool.Exec(ctx, `UPDATE jobs SET checkpoint = $2::jsonb, updated_at = NOW() WHERE id = $1`, id, nullJSON(cp))
	if err != nil {
		return fmt.Errorf("job_repo: checkpoint: %w", err)
	}
	return nil
}

func (r *JobRepository) ClaimResume(ctx context.Context, id uuid.UUID, by *uuid.UUID) (json.RawMessage, bool, error) {
	var cp []byte
	err := r.pool.QueryRow(ctx, `
		UPDATE jobs SET status = 'running', paused_at = NULL, control_requested = NULL, updated_at = NOW()
		WHERE id = $1 AND status = 'paused' AND deleted_at IS NULL
		RETURNING checkpoint`, id).Scan(&cp)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("job_repo: claim resume: %w", err)
	}
	_ = r.AddEvent(ctx, id, jobs.Event{Kind: jobs.EventStatus, Status: jobs.StatusRunning, Message: "Resumed", ActorID: by})
	return raw(cp), true, nil
}

func (r *JobRepository) SoftDelete(ctx context.Context, id uuid.UUID, by *uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `UPDATE jobs SET deleted_at = NOW(), updated_at = NOW() WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return fmt.Errorf("job_repo: delete: %w", err)
	}
	return r.AddEvent(ctx, id, jobs.Event{Kind: jobs.EventControl, Message: "Deleted", ActorID: by})
}

func (r *JobRepository) AddEvent(ctx context.Context, id uuid.UUID, ev jobs.Event) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO job_events (job_id, kind, status, progress, message, actor_id)
		VALUES ($1, $2, NULLIF($3,''), $4, NULLIF($5,''), (SELECT id FROM users WHERE id = $6))`,
		id, ev.Kind, ev.Status, ev.Progress, ev.Message, ev.ActorID)
	if err != nil {
		return fmt.Errorf("job_repo: event: %w", err)
	}
	return nil
}

func (r *JobRepository) list(ctx context.Context, where string, args ...any) ([]jobs.Job, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+jobColumns+jobFrom+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []jobs.Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

func (r *JobRepository) ActiveLinked(ctx context.Context, limit int) ([]jobs.Job, error) {
	return r.list(ctx, `WHERE j.status IN ('pending','running','paused') AND j.deleted_at IS NULL
		AND j.run_kind IS NOT NULL ORDER BY j.updated_at ASC LIMIT $1`, limit)
}

func (r *JobRepository) ActiveByBoardTask(ctx context.Context, taskID uuid.UUID) ([]jobs.Job, error) {
	return r.list(ctx, `WHERE j.board_task_id = $1 AND j.status IN ('pending','running','paused') AND j.deleted_at IS NULL`, taskID)
}

func (r *JobRepository) Finished(ctx context.Context, s jobs.Scope, since time.Time, limit int) ([]jobs.Job, error) {
	w := jobScopeWhere(s)
	w.add("j.status IN ('completed','failed')")
	w.add("j.completed_at > ?", since)
	args := append(w.args, limit)
	return r.list(ctx, `WHERE `+w.sql()+fmt.Sprintf(` ORDER BY j.completed_at DESC LIMIT $%d`, len(args)), args...)
}

func (r *JobRepository) Stale(ctx context.Context, before time.Time, limit int) ([]jobs.Job, error) {
	return r.list(ctx, `WHERE j.status IN ('pending','running') AND j.deleted_at IS NULL AND j.updated_at < $1
		AND j.heartbeat_at IS NULL
		ORDER BY j.updated_at ASC LIMIT $2`, before, limit)
}

// Beat does not touch updated_at: a heartbeat is not news to show.
func (r *JobRepository) Beat(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `UPDATE jobs SET heartbeat_at = NOW()
		WHERE id = $1 AND status IN ('pending','running') AND deleted_at IS NULL`, id)
	if err != nil {
		return fmt.Errorf("job_repo: beat: %w", err)
	}
	return nil
}

func (r *JobRepository) BeatRun(ctx context.Context, kind string, runID uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `UPDATE jobs SET heartbeat_at = NOW()
		WHERE run_kind = $1 AND run_id = $2 AND status IN ('pending','running') AND deleted_at IS NULL`, kind, runID)
	if err != nil {
		return fmt.Errorf("job_repo: beat run: %w", err)
	}
	return nil
}

func (r *JobRepository) Orphaned(ctx context.Context, before time.Time, limit int) ([]jobs.Job, error) {
	return r.list(ctx, `WHERE j.status IN ('pending','running') AND j.deleted_at IS NULL
		AND j.heartbeat_at IS NOT NULL AND j.heartbeat_at < $1
		ORDER BY j.heartbeat_at ASC LIMIT $2`, before, limit)
}
