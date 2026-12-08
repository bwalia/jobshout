package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jobshout/server/internal/agentcost"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/usage"
)

// agentCostRepository reads an agent's runs for its page. It sums the same
// usage_records rows, with the same "priced" rule, as the Usage tab.
type agentCostRepository struct {
	pool *pgxpool.Pool
}

// NewAgentCostRepository returns the Postgres agentcost.Store.
func NewAgentCostRepository(pool *pgxpool.Pool) agentcost.Store {
	return &agentCostRepository{pool: pool}
}

// runCallsJoin joins a run (alias e) to its AI calls (alias r): every call
// recorded against an event of the run, or of the run's task. Calls are never
// older than the run, which keeps the scan to recent partitions.
const runCallsJoin = `
	JOIN usage_events x ON x.id = e.id OR (e.task_id IS NOT NULL AND x.task_id = e.task_id)
	JOIN usage_records r ON r.usage_event_id = x.id AND r.status <> '' AND r.created_at >= e.created_at - INTERVAL '1 minute'`

// runWhere scopes runs of one agent.
func runWhere(s usage.Scope, agentID uuid.UUID, from, to time.Time) *where {
	w := scopeWhere("e", s, from, to)
	w.add("e.agent_id = ?", agentID)
	w.conds = append(w.conds, "e.action = 'agent_run'")
	return w
}

func (r *agentCostRepository) PastRuns(ctx context.Context, s usage.Scope, agentID uuid.UUID, limit int) ([]agentcost.PastRun, error) {
	w := runWhere(s, agentID, time.Time{}, time.Time{})
	w.conds = append(w.conds, "e.status = 'success'")
	if limit <= 0 {
		limit = 20
	}
	q := `WITH runs AS (
	        SELECT e.id, e.task_id, e.created_at FROM usage_events e
	        WHERE ` + w.sql() + `
	        ORDER BY e.created_at DESC LIMIT ` + fmt.Sprintf("%d", limit) + `
	    )
	    SELECT e.id, e.created_at, COALESCE(t.metadata->'` + model.TaskMetaLaunchValues + `', '{}'::jsonb),
	           COALESCE(r.stage, ''), r.model_type, r.provider, r.model, COUNT(*),
	           COUNT(*) FILTER (WHERE NOT (r.` + priced + `)),
	           COALESCE(SUM(r.cost_usd) FILTER (WHERE r.` + priced + `), 0)
	    FROM runs e
	    LEFT JOIN tasks t ON t.id = e.task_id` + runCallsJoin + `
	    GROUP BY e.id, e.created_at, t.metadata, r.stage, r.model_type, r.provider, r.model
	    ORDER BY e.created_at DESC`
	rows, err := r.pool.Query(ctx, q, w.args...)
	if err != nil {
		return nil, fmt.Errorf("agent_cost_repo: past runs: %w", err)
	}
	defer rows.Close()
	var out []agentcost.PastRun
	idx := map[uuid.UUID]int{}
	for rows.Next() {
		var (
			id     uuid.UUID
			at     time.Time
			raw    []byte
			c      agentcost.PastCall
			usdNum float64
		)
		if err := rows.Scan(&id, &at, &raw, &c.Stage, &c.ModelType, &c.Provider, &c.Model, &c.Calls, &c.Unpriced, &usdNum); err != nil {
			return nil, err
		}
		c.USD = usdNum
		i, ok := idx[id]
		if !ok {
			i = len(out)
			idx[id] = i
			out = append(out, agentcost.PastRun{EventID: id, At: at, Values: launchValues(raw)})
		}
		out[i].Calls = append(out[i].Calls, c)
	}
	return out, rows.Err()
}

// launchValues reads a task's saved launch values; numbers and booleans are
// kept as their text.
func launchValues(raw []byte) map[string]string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		switch t := v.(type) {
		case string:
			out[k] = t
		case nil:
		default:
			b, _ := json.Marshal(t)
			out[k] = string(b)
		}
	}
	return out
}

func (r *agentCostRepository) Run(ctx context.Context, s usage.Scope, agentID uuid.UUID, taskID *uuid.UUID) (*agentcost.Run, error) {
	w := runWhere(s, agentID, time.Time{}, time.Time{})
	if taskID != nil {
		w.add("e.task_id = ?", *taskID)
	}
	run := &agentcost.Run{Models: []agentcost.RunModel{}}
	var updated time.Time
	err := r.pool.QueryRow(ctx, `SELECT e.id, e.task_id, e.resource_name, e.status, e.error, e.created_at, e.updated_at, e.duration_ms
		FROM usage_events e WHERE `+w.sql()+` ORDER BY e.created_at DESC LIMIT 1`, w.args...).
		Scan(&run.EventID, &run.TaskID, &run.Title, &run.Status, &run.Error, &run.StartedAt, &updated, &run.DurationMs)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("agent_cost_repo: run: %w", err)
	}
	if run.Status != usage.StatusRunning {
		run.EndedAt = &updated
		if run.DurationMs == nil {
			ms := int(updated.Sub(run.StartedAt).Milliseconds())
			run.DurationMs = &ms
		}
	}
	rows, err := r.pool.Query(ctx, `SELECT r.provider, r.model, r.model_type, COALESCE(r.stage, ''), COUNT(*),
		    COALESCE(SUM(r.tokens_in), 0), COALESCE(SUM(r.tokens_out), 0),
		    COALESCE(SUM(r.units), 0), COALESCE(MAX(r.unit_type), ''),
		    `+moneySQL("r")+`,
		    COUNT(*) FILTER (WHERE NOT (r.`+priced+`)),
		    BOOL_AND(COALESCE(r.cost_source, '') = 'self_hosted'),
		    MAX(r.created_at)
		FROM usage_events e`+runCallsJoin+`
		WHERE e.id = $1
		GROUP BY r.provider, r.model, r.model_type, COALESCE(r.stage, '')
		ORDER BY MIN(r.created_at)`, run.EventID)
	if err != nil {
		return nil, fmt.Errorf("agent_cost_repo: run calls: %w", err)
	}
	defer rows.Close()
	var usd, gbp float64
	for rows.Next() {
		var m agentcost.RunModel
		var mu, mg float64
		if err := rows.Scan(&m.Provider, &m.Model, &m.ModelType, &m.Stage, &m.Calls, &m.InputTokens, &m.OutputTokens,
			&m.Units, &m.UnitType, &mu, &mg, &m.Unpriced, &m.SelfHosted, &m.LastAt); err != nil {
			return nil, err
		}
		m.Cost = money(mu, mg)
		usd += mu
		gbp += mg
		run.Calls += m.Calls
		run.Unpriced += m.Unpriced
		run.Models = append(run.Models, m)
	}
	run.Cost = money(usd, gbp)
	return run, rows.Err()
}

func (r *agentCostRepository) Stats(ctx context.Context, q agentcost.StatsQuery) (*agentcost.Stats, error) {
	st := &agentcost.Stats{From: q.From, To: q.To, ByModel: []agentcost.ModelCost{}, Daily: []agentcost.DayCost{}}

	// Earliest of the windows asked about, so one scan covers them all.
	since := q.From
	for _, t := range []time.Time{q.Month, q.Days, q.Today} {
		if !t.IsZero() && t.Before(since) {
			since = t
		}
	}
	w := runWhere(q.Scope, q.AgentID, since, time.Time{})
	base := `WITH runs AS (
	        SELECT e.id, e.task_id, e.created_at, e.status FROM usage_events e WHERE ` + w.sql() + `
	    ),
	    run_cost AS (
	        SELECT e.id, e.created_at, e.status,
	               COALESCE(SUM(r.cost_usd) FILTER (WHERE r.` + priced + `), 0) AS usd,
	               COALESCE(SUM(r.cost_gbp) FILTER (WHERE r.` + priced + `), 0) AS gbp,
	               COUNT(r.id) FILTER (WHERE NOT (r.` + priced + `)) AS unpriced
	        FROM runs e
	        LEFT JOIN usage_events x ON x.id = e.id OR (e.task_id IS NOT NULL AND x.task_id = e.task_id)
	        LEFT JOIN usage_records r ON r.usage_event_id = x.id AND r.status <> '' AND r.created_at >= e.created_at - INTERVAL '1 minute'
	        GROUP BY e.id, e.created_at, e.status
	    )`
	n := len(w.args)
	arg := func(v any) string {
		w.args = append(w.args, v)
		n++
		return fmt.Sprintf("$%d", n)
	}
	from, to, today, month := arg(q.From), arg(q.To), arg(q.Today), arg(q.Month)
	var tu, tg, du, dg, mu, mg float64
	err := r.pool.QueryRow(ctx, base+`
	    SELECT COUNT(*) FILTER (WHERE created_at >= `+from+` AND created_at < `+to+`),
	           COUNT(*) FILTER (WHERE created_at >= `+from+` AND created_at < `+to+` AND status = 'failed'),
	           COALESCE(SUM(usd) FILTER (WHERE created_at >= `+from+` AND created_at < `+to+`), 0),
	           COALESCE(SUM(gbp) FILTER (WHERE created_at >= `+from+` AND created_at < `+to+`), 0),
	           COALESCE(SUM(unpriced) FILTER (WHERE created_at >= `+from+` AND created_at < `+to+`), 0),
	           COALESCE(SUM(usd) FILTER (WHERE created_at >= `+today+`), 0),
	           COALESCE(SUM(gbp) FILTER (WHERE created_at >= `+today+`), 0),
	           COALESCE(SUM(usd) FILTER (WHERE created_at >= `+month+`), 0),
	           COALESCE(SUM(gbp) FILTER (WHERE created_at >= `+month+`), 0),
	           COUNT(*) FILTER (WHERE created_at >= `+month+`)
	    FROM run_cost`, w.args...).Scan(&st.Runs, &st.Failed, &tu, &tg, &st.Unpriced, &du, &dg, &mu, &mg, &st.RunsThisMonth)
	if err != nil {
		return nil, fmt.Errorf("agent_cost_repo: stats: %w", err)
	}
	st.Total, st.Today, st.Month = money(tu, tg), money(du, dg), money(mu, mg)
	if st.Runs > 0 {
		st.Average = money(tu/float64(st.Runs), tg/float64(st.Runs))
	} else {
		st.Average = money(0, 0)
	}

	// The newest finished run.
	var lu, lg float64
	var lat time.Time
	err = r.pool.QueryRow(ctx, base+`
	    SELECT usd, gbp, created_at FROM run_cost WHERE status <> 'running' ORDER BY created_at DESC LIMIT 1`,
		w.args[:len(w.args)-4]...).Scan(&lu, &lg, &lat)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, fmt.Errorf("agent_cost_repo: last run: %w", err)
	default:
		m := money(lu, lg)
		st.LastRun, st.LastRunAt = &m, &lat
	}

	// Cost by model over the period.
	mw := runWhere(q.Scope, q.AgentID, q.From, q.To)
	rows, err := r.pool.Query(ctx, `SELECT r.provider, r.model, MAX(r.model_type), COUNT(*), `+moneySQL("r")+`,
		    COUNT(*) FILTER (WHERE NOT (r.`+priced+`))
		FROM usage_events e`+runCallsJoin+`
		WHERE `+mw.sql()+`
		GROUP BY r.provider, r.model ORDER BY 6 DESC, 4 DESC`, mw.args...)
	if err != nil {
		return nil, fmt.Errorf("agent_cost_repo: by model: %w", err)
	}
	for rows.Next() {
		var m agentcost.ModelCost
		var u, g float64
		if err := rows.Scan(&m.Provider, &m.Model, &m.ModelType, &m.Calls, &u, &g, &m.Unpriced); err != nil {
			rows.Close()
			return nil, err
		}
		m.Cost = money(u, g)
		st.ByModel = append(st.ByModel, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Cost per day, in the viewer's zone, from Days on.
	if !q.Days.IsZero() {
		dw := runWhere(q.Scope, q.AgentID, q.Days, time.Time{})
		tzArg := fmt.Sprintf("$%d", len(dw.args)+1)
		dw.args = append(dw.args, q.TZ)
		rows, err := r.pool.Query(ctx, `WITH runs AS (
		        SELECT e.id, e.task_id, e.created_at FROM usage_events e WHERE `+dw.sql()+`
		    )
		    SELECT to_char(e.created_at AT TIME ZONE `+tzArg+`, 'YYYY-MM-DD') AS day,
		           COUNT(DISTINCT e.id),
		           COALESCE(SUM(r.cost_usd) FILTER (WHERE r.`+priced+`), 0),
		           COALESCE(SUM(r.cost_gbp) FILTER (WHERE r.`+priced+`), 0)
		    FROM runs e
		    LEFT JOIN usage_events x ON x.id = e.id OR (e.task_id IS NOT NULL AND x.task_id = e.task_id)
		    LEFT JOIN usage_records r ON r.usage_event_id = x.id AND r.status <> '' AND r.created_at >= e.created_at - INTERVAL '1 minute'
		    GROUP BY 1 ORDER BY 1`, dw.args...)
		if err != nil {
			return nil, fmt.Errorf("agent_cost_repo: daily: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var d agentcost.DayCost
			var u, g float64
			if err := rows.Scan(&d.Day, &d.Runs, &u, &g); err != nil {
				return nil, err
			}
			d.Cost = money(u, g)
			st.Daily = append(st.Daily, d)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return st, nil
}
