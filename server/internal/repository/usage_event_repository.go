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

	"github.com/jobshout/server/internal/usage"
)

// ErrUsageEventNotFound is returned when an event is not in the caller's scope.
var ErrUsageEventNotFound = errors.New("usage event not found")

// UsageEventRepository writes usage events and reads every Usage report.
// Every read is limited to a usage.Scope.
type UsageEventRepository interface {
	usage.Store
	Summary(ctx context.Context, f usage.Filter, admin bool) (*usage.Summary, error)
	Events(ctx context.Context, f usage.Filter, page, perPage int) (*usage.EventPage, error)
	Event(ctx context.Context, s usage.Scope, id uuid.UUID) (*usage.EventDetail, error)
	Chart(ctx context.Context, f usage.Filter) ([]usage.Bucket, error)
	Costs(ctx context.Context, f usage.Filter) ([]usage.CostBucket, error)
	Models(ctx context.Context, f usage.Filter) (*usage.ModelReport, error)
	TopUsers(ctx context.Context, f usage.Filter, limit int) ([]usage.UserTotal, error)
	Features(ctx context.Context, s usage.Scope) ([]string, error)
	// ExportRows streams every event in f (with its calls' models, tokens
	// and cost) to fn, oldest first.
	ExportRows(ctx context.Context, f usage.Filter, fn func(usage.EventRow, usage.CallTotals) error) error
	// LoadPrices returns every active price row; SeedPrices writes the
	// shipped prices that are missing.
	LoadPrices(ctx context.Context) ([]usage.Price, error)
	SeedPrices(ctx context.Context, prices []usage.Price) (int, error)
	// RepriceHistory prices up to limit older calls that were recorded
	// before costing existed; it returns how many it priced.
	RepriceHistory(ctx context.Context, book *usage.Book, fx float64, limit int) (int, error)
}

type usageEventRepository struct {
	pool *pgxpool.Pool
}

// NewUsageEventRepository creates a UsageEventRepository.
func NewUsageEventRepository(pool *pgxpool.Pool) UsageEventRepository {
	return &usageEventRepository{pool: pool}
}

// ── writes ──────────────────────────────────────────────────────────────────

// insertUsageEventSQL writes one event. An event about a board task that
// was recorded away from any request (a run finishing in the background)
// takes its org, user and task title from the task's newest earlier event.
const insertUsageEventSQL = `
	WITH prior AS (
	    SELECT org_id, user_id, resource_name FROM usage_events
	    WHERE $10::uuid IS NOT NULL AND task_id = $10 AND id <> $1
	    ORDER BY created_at DESC LIMIT 1
	)
	INSERT INTO usage_events (id, org_id, user_id, feature, action, agent_name,
	    resource_type, resource_id, resource_name, task_id, quantity, unit, credits_used,
	    status, error, duration_ms, source, metadata, backfill_key, created_at, updated_at, agent_id)
	VALUES ($1,
	    COALESCE($2::uuid, (SELECT org_id FROM prior)),
	    COALESCE($3::uuid, (SELECT user_id FROM prior)),
	    $4,$5,$6,$7,$8,
	    COALESCE(NULLIF($9::varchar, ''), (SELECT resource_name FROM prior), ''),
	    $10,$11,$12,$13,$14,$15,$16,$17,$18,NULLIF($19,''),$20,$20,
	    COALESCE($21::uuid, (SELECT t.assigned_agent_id FROM tasks t WHERE t.id = $10::uuid)))
	ON CONFLICT DO NOTHING`

func (r *usageEventRepository) InsertEvents(ctx context.Context, evs []usage.Event) error {
	if len(evs) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	for _, e := range evs {
		b.Queue(insertUsageEventSQL, e.ID, e.OrgID, e.UserID, e.Feature, e.Action, e.AgentName,
			e.ResourceType, e.ResourceID, e.ResourceName, e.TaskID, e.Quantity, e.Unit, e.CreditsUsed,
			e.Status, e.Error, e.DurationMs, e.Source, jsonObject(e.Metadata), e.BackfillKey, e.CreatedAt, e.AgentID)
	}
	if err := r.pool.SendBatch(ctx, b).Close(); err != nil {
		return fmt.Errorf("usage_event_repo: insert: %w", err)
	}
	return nil
}

func (r *usageEventRepository) FinishEvent(ctx context.Context, f usage.Finish) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE usage_events SET
		    status = $2,
		    error = $3,
		    duration_ms = COALESCE($4, (EXTRACT(EPOCH FROM (NOW() - created_at)) * 1000)::int),
		    quantity = COALESCE($5, quantity),
		    unit = COALESCE(NULLIF($6, ''), unit),
		    metadata = metadata || $7::jsonb,
		    updated_at = NOW()
		WHERE ($1::uuid <> '00000000-0000-0000-0000-000000000000' AND id = $1)
		   OR ($1::uuid = '00000000-0000-0000-0000-000000000000' AND task_id = $8 AND status = 'running')`,
		f.ID, f.Status, f.Error, f.DurationMs, f.Quantity, f.Unit, jsonObject(f.Metadata), f.TaskID)
	if err != nil {
		return fmt.Errorf("usage_event_repo: finish: %w", err)
	}
	return nil
}

func jsonObject(m map[string]any) string {
	if len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// ── filters ─────────────────────────────────────────────────────────────────

// where builds a WHERE over alias a for a filter. Events and calls share the
// scope and period columns.
type where struct {
	conds []string
	args  []any
}

func (w *where) add(cond string, v any) {
	w.args = append(w.args, v)
	w.conds = append(w.conds, strings.ReplaceAll(cond, "?", fmt.Sprintf("$%d", len(w.args))))
}

func (w *where) sql() string {
	if len(w.conds) == 0 {
		return "TRUE"
	}
	return strings.Join(w.conds, " AND ")
}

func scopeWhere(a string, s usage.Scope, from, to time.Time) *where {
	w := &where{}
	if s.OrgID != nil {
		w.add(a+".org_id = ?", *s.OrgID)
	}
	if s.UserID != nil {
		w.add(a+".user_id = ?", *s.UserID)
	}
	if !from.IsZero() {
		w.add(a+".created_at >= ?", from)
	}
	if !to.IsZero() {
		w.add(a+".created_at < ?", to)
	}
	return w
}

// eventWhere adds the event filters (feature, action, ...) to the scope.
func eventWhere(f usage.Filter) *where {
	w := scopeWhere("e", f.Scope, f.From, f.To)
	if f.Feature != "" {
		w.add("e.feature = ?", f.Feature)
	}
	if f.Action != "" {
		w.add("e.action = ?", f.Action)
	}
	if f.Agent != "" {
		// An agent's id (from its page) or its name.
		if id, err := uuid.Parse(f.Agent); err == nil {
			w.add("e.agent_id = ?", id)
		} else {
			w.add("e.agent_name = ?", f.Agent)
		}
	}
	if f.Status != "" {
		w.add("e.status = ?", f.Status)
	}
	if f.Model != "" {
		w.add("EXISTS (SELECT 1 FROM usage_records m WHERE m.usage_event_id = e.id AND m.model = ?)", f.Model)
	}
	if s := strings.TrimSpace(f.Search); s != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s) + "%"
		w.add("(e.resource_name ILIKE ? OR e.feature ILIKE $X OR e.action ILIKE $X OR e.agent_name ILIKE $X)", like)
		n := fmt.Sprintf("$%d", len(w.args))
		w.conds[len(w.conds)-1] = strings.ReplaceAll(w.conds[len(w.conds)-1], "$X", n)
	}
	return w
}

// priced is the SQL condition for a call whose cost is known.
const priced = `cost_source IS NOT NULL AND cost_source <> 'missing'`

// moneySQL sums a known cost in both currencies over alias a.
func moneySQL(a string) string {
	return fmt.Sprintf(`COALESCE(SUM(%[1]s.cost_usd) FILTER (WHERE %[1]s.cost_source IS NOT NULL AND %[1]s.cost_source <> 'missing'), 0) AS usd,
	    COALESCE(SUM(%[1]s.cost_gbp) FILTER (WHERE %[1]s.cost_source IS NOT NULL AND %[1]s.cost_source <> 'missing'), 0) AS gbp`, a)
}

func money(usd, gbp float64) usage.Money { return usage.Money{USD: &usd, GBP: &gbp} }

// callWhere scopes usage_records (alias r) to a filter: the rows the
// recorder wrote (status <> ”), plus the event filters through the call's
// event when any is set.
func callWhere(f usage.Filter) *where {
	w := scopeWhere("r", f.Scope, f.From, f.To)
	w.conds = append(w.conds, "r.status <> ''")
	if f.Model != "" {
		w.add("r.model = ?", f.Model)
	}
	if f.Feature != "" {
		w.add("r.feature = ?", f.Feature)
	}
	return w
}

// ── summary ────────────────────────────────────────────────────────────────

func (r *usageEventRepository) Summary(ctx context.Context, f usage.Filter, admin bool) (*usage.Summary, error) {
	s := &usage.Summary{From: f.From, To: f.To, ByFeature: []usage.FeatureCount{}}
	cur, err := r.totals(ctx, f)
	if err != nil {
		return nil, err
	}
	s.TotalActions, s.VideosMade, s.AgentRuns, s.TasksRun, s.AICost = cur.TotalActions, cur.VideosMade, cur.AgentRuns, cur.TasksRun, cur.AICost
	if !f.From.IsZero() && !f.To.IsZero() {
		prev := f
		prev.To = f.From
		prev.From = f.From.Add(-f.To.Sub(f.From))
		p, err := r.totals(ctx, prev)
		if err != nil {
			return nil, err
		}
		s.Previous = p
	}

	w := eventWhere(f)
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE e.status = 'failed') FROM usage_events e WHERE `+w.sql(), w.args...).
		Scan(&s.FailedActions); err != nil {
		return nil, fmt.Errorf("usage_event_repo: summary failed: %w", err)
	}

	cw := callWhere(f)
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE r.cost_source IS NULL OR r.cost_source = 'missing')
		FROM usage_records r WHERE `+cw.sql(), cw.args...).Scan(&s.AICalls, &s.UnpricedCalls); err != nil {
		return nil, fmt.Errorf("usage_event_repo: summary calls: %w", err)
	}

	models, err := r.modelRows(ctx, f)
	if err != nil {
		return nil, err
	}
	for i := range models {
		m := models[i]
		ref := &usage.ModelRef{Provider: m.Provider, Model: m.Model, Calls: m.Calls, Cost: m.Cost}
		if s.MostUsedModel == nil || m.Calls > s.MostUsedModel.Calls {
			s.MostUsedModel = ref
		}
		if *m.Cost.USD > 0 && (s.MostCostlyModel == nil || *m.Cost.USD > *s.MostCostlyModel.Cost.USD) {
			s.MostCostlyModel = ref
		}
	}

	if s.ByFeature, err = r.byFeature(ctx, f); err != nil {
		return nil, err
	}

	if admin {
		var pu, pg, ou, og float64
		if err := r.pool.QueryRow(ctx, `SELECT
		    COALESCE(SUM(r.cost_usd) FILTER (WHERE r.key_source IS DISTINCT FROM 'customer' AND r.`+priced+`), 0),
		    COALESCE(SUM(r.cost_gbp) FILTER (WHERE r.key_source IS DISTINCT FROM 'customer' AND r.`+priced+`), 0),
		    COALESCE(SUM(r.cost_usd) FILTER (WHERE r.key_source = 'customer' AND r.`+priced+`), 0),
		    COALESCE(SUM(r.cost_gbp) FILTER (WHERE r.key_source = 'customer' AND r.`+priced+`), 0)
		    FROM usage_records r WHERE `+cw.sql(), cw.args...).Scan(&pu, &pg, &ou, &og); err != nil {
			return nil, fmt.Errorf("usage_event_repo: summary key split: %w", err)
		}
		pm, om := money(pu, pg), money(ou, og)
		s.PlatformCost, s.OwnKeyCost = &pm, &om
	}
	return s, nil
}

// Jobs started and finished come from the jobs table, the record the Jobs
// and Runs pages list, so the three pages agree. They used to be counted from
// usage events ("agent_run", "task_completed"...), which no list shows.
// Cleared (soft-deleted) jobs still count: this is a history of the period.
// Only the period, org, user and agent filters apply to them.
func jobTotalsWhere(f usage.Filter) *where {
	w := &where{}
	if f.OrgID != nil {
		w.add("j.org_id = ?", *f.OrgID)
	}
	if f.UserID != nil {
		w.add("j.user_id = ?", *f.UserID)
	}
	if f.Agent != "" {
		if id, err := uuid.Parse(f.Agent); err == nil {
			w.add("j.agent_id = ?", id)
		} else {
			w.add("j.input->>'agent_name' = ?", f.Agent)
		}
	}
	return w
}

// inPeriod appends from/to to w's args and returns the condition on col.
func inPeriod(col string, w *where, from, to time.Time) string {
	conds := []string{}
	if !from.IsZero() {
		w.args = append(w.args, from)
		conds = append(conds, fmt.Sprintf("%s >= $%d", col, len(w.args)))
	}
	if !to.IsZero() {
		w.args = append(w.args, to)
		conds = append(conds, fmt.Sprintf("%s < $%d", col, len(w.args)))
	}
	if len(conds) == 0 {
		return "TRUE"
	}
	return strings.Join(conds, " AND ")
}

func (r *usageEventRepository) totals(ctx context.Context, f usage.Filter) (*usage.PeriodTotals, error) {
	t := &usage.PeriodTotals{}
	w := eventWhere(f)
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*),
		    COUNT(*) FILTER (WHERE e.action = 'video_generated')
		FROM usage_events e WHERE `+w.sql(), w.args...).Scan(&t.TotalActions, &t.VideosMade); err != nil {
		return nil, fmt.Errorf("usage_event_repo: totals: %w", err)
	}
	jw := jobTotalsWhere(f)
	started := inPeriod("j.created_at", jw, f.From, f.To)
	finished := inPeriod("j.completed_at", jw, f.From, f.To)
	if err := r.pool.QueryRow(ctx, `SELECT
		    COUNT(*) FILTER (WHERE `+started+`),
		    COUNT(*) FILTER (WHERE j.status IN ('completed','failed') AND `+finished+`)
		FROM jobs j WHERE `+jw.sql(), jw.args...).Scan(&t.AgentRuns, &t.TasksRun); err != nil {
		return nil, fmt.Errorf("usage_event_repo: job totals: %w", err)
	}
	cw := callWhere(f)
	var usd, gbp float64
	if err := r.pool.QueryRow(ctx, `SELECT `+moneySQL("r")+` FROM usage_records r WHERE `+cw.sql(), cw.args...).Scan(&usd, &gbp); err != nil {
		return nil, fmt.Errorf("usage_event_repo: totals cost: %w", err)
	}
	t.AICost = money(usd, gbp)
	return t, nil
}

func (r *usageEventRepository) byFeature(ctx context.Context, f usage.Filter) ([]usage.FeatureCount, error) {
	w := eventWhere(f)
	rows, err := r.pool.Query(ctx, `SELECT e.feature, COUNT(*), COUNT(*) FILTER (WHERE e.status = 'failed')
		FROM usage_events e WHERE `+w.sql()+` GROUP BY e.feature`, w.args...)
	if err != nil {
		return nil, fmt.Errorf("usage_event_repo: by feature: %w", err)
	}
	byName := map[string]*usage.FeatureCount{}
	var order []string
	for rows.Next() {
		fc := usage.FeatureCount{Cost: money(0, 0)}
		if err := rows.Scan(&fc.Feature, &fc.Actions, &fc.Failed); err != nil {
			rows.Close()
			return nil, err
		}
		byName[fc.Feature] = &fc
		order = append(order, fc.Feature)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	cw := callWhere(f)
	crows, err := r.pool.Query(ctx, `SELECT COALESCE(NULLIF(r.feature, ''), 'Other'), `+moneySQL("r")+`
		FROM usage_records r WHERE `+cw.sql()+` GROUP BY 1`, cw.args...)
	if err != nil {
		return nil, fmt.Errorf("usage_event_repo: feature cost: %w", err)
	}
	defer crows.Close()
	for crows.Next() {
		var name string
		var usd, gbp float64
		if err := crows.Scan(&name, &usd, &gbp); err != nil {
			return nil, err
		}
		fc, ok := byName[name]
		if !ok {
			fc = &usage.FeatureCount{Feature: name}
			byName[name] = fc
			order = append(order, name)
		}
		fc.Cost = money(usd, gbp)
	}
	out := make([]usage.FeatureCount, 0, len(order))
	for _, n := range order {
		out = append(out, *byName[n])
	}
	return out, crows.Err()
}

// ── events ─────────────────────────────────────────────────────────────────

const eventColumns = `e.id, e.created_at, e.user_id, COALESCE(u.full_name, ''), e.feature, e.action, e.agent_name,
	e.resource_type, e.resource_id, e.resource_name, e.task_id, e.quantity, e.unit, e.status, e.error,
	e.duration_ms, e.source, e.metadata,
	COALESCE(c.models, '{}'), COALESCE(c.calls, 0), COALESCE(c.usd, 0), COALESCE(c.gbp, 0), COALESCE(c.unpriced, 0) > 0`

// eventCalls aggregates an event's AI calls.
const eventCalls = `LEFT JOIN users u ON u.id = e.user_id
	LEFT JOIN LATERAL (
	    SELECT ARRAY_AGG(DISTINCT r.model) FILTER (WHERE r.model <> '') AS models, COUNT(*) AS calls,
	           SUM(r.cost_usd) FILTER (WHERE r.` + priced + `) AS usd,
	           SUM(r.cost_gbp) FILTER (WHERE r.` + priced + `) AS gbp,
	           COUNT(*) FILTER (WHERE r.cost_source IS NULL OR r.cost_source = 'missing') AS unpriced
	    FROM usage_records r WHERE r.usage_event_id = e.id
	) c ON TRUE`

func scanEvent(row pgx.Row) (usage.EventRow, error) {
	var e usage.EventRow
	var meta []byte
	var usd, gbp float64
	if err := row.Scan(&e.ID, &e.CreatedAt, &e.UserID, &e.UserName, &e.Feature, &e.Action, &e.AgentName,
		&e.ResourceType, &e.ResourceID, &e.ResourceName, &e.TaskID, &e.Quantity, &e.Unit, &e.Status, &e.Error,
		&e.DurationMs, &e.Source, &meta, &e.Models, &e.AICalls, &usd, &gbp, &e.CostUnknown); err != nil {
		return e, err
	}
	e.Cost = money(usd, gbp)
	// History made from older data has no AI calls of its own: its cost is
	// unknown, not zero.
	if e.Source == usage.SourceBackfill && e.AICalls == 0 {
		e.CostUnknown = true
	}
	if len(meta) > 2 {
		_ = json.Unmarshal(meta, &e.Metadata)
	}
	if e.Models == nil {
		e.Models = []string{}
	}
	task := ""
	if e.TaskID != nil {
		task = e.TaskID.String()
	}
	e.Description = usage.Describe(e.Action, e.ResourceName)
	e.Link = usage.Link(e.ResourceType, e.ResourceID, task)
	return e, nil
}

func (r *usageEventRepository) Events(ctx context.Context, f usage.Filter, page, perPage int) (*usage.EventPage, error) {
	if perPage <= 0 || perPage > 200 {
		perPage = 25
	}
	if page <= 0 {
		page = 1
	}
	w := eventWhere(f)
	out := &usage.EventPage{Data: []usage.EventRow{}, Page: page, PerPage: perPage}
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM usage_events e WHERE `+w.sql(), w.args...).Scan(&out.Total); err != nil {
		return nil, fmt.Errorf("usage_event_repo: count events: %w", err)
	}
	args := append(append([]any{}, w.args...), perPage, (page-1)*perPage)
	rows, err := r.pool.Query(ctx, fmt.Sprintf(`SELECT %s FROM usage_events e %s WHERE %s
		ORDER BY e.created_at DESC, e.id LIMIT $%d OFFSET $%d`, eventColumns, eventCalls, w.sql(), len(args)-1, len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("usage_event_repo: list events: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out.Data = append(out.Data, e)
	}
	return out, rows.Err()
}

func (r *usageEventRepository) Event(ctx context.Context, s usage.Scope, id uuid.UUID) (*usage.EventDetail, error) {
	w := scopeWhere("e", s, time.Time{}, time.Time{})
	w.add("e.id = ?", id)
	e, err := scanEvent(r.pool.QueryRow(ctx, `SELECT `+eventColumns+` FROM usage_events e `+eventCalls+` WHERE `+w.sql(), w.args...))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUsageEventNotFound
		}
		return nil, fmt.Errorf("usage_event_repo: event: %w", err)
	}
	d := &usage.EventDetail{EventRow: e, Calls: []usage.CallRow{}}
	rows, err := r.pool.Query(ctx, `SELECT r.id, r.created_at, r.provider, r.model, r.model_type, r.stage,
		    r.tokens_in, r.tokens_out, r.tokens_cached, r.units, r.unit_type,
		    CASE WHEN r.`+priced+` THEN r.cost_usd END, r.cost_gbp, COALESCE(r.cost_source, 'missing'),
		    p.input_price_per_m_token, p.output_price_per_m_token, NULLIF(p.unit_price, 0),
		    r.status, r.latency_ms, COALESCE(r.key_source, '')
		FROM usage_records r LEFT JOIN pricing_configs p ON p.id = r.pricing_id
		WHERE r.usage_event_id = $1 ORDER BY r.created_at`, id)
	if err != nil {
		return nil, fmt.Errorf("usage_event_repo: event calls: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var c usage.CallRow
		if err := rows.Scan(&c.ID, &c.CreatedAt, &c.Provider, &c.Model, &c.ModelType, &c.Stage,
			&c.InputTokens, &c.OutputTokens, &c.CachedTokens, &c.Units, &c.UnitType,
			&c.Cost.USD, &c.Cost.GBP, &c.CostSource, &c.InputPerM, &c.OutputPerM, &c.UnitPrice,
			&c.Status, &c.LatencyMs, &c.KeySource); err != nil {
			return nil, err
		}
		if c.Cost.USD == nil {
			c.Cost.GBP = nil
		}
		d.Calls = append(d.Calls, c)
	}
	return d, rows.Err()
}

// ── time series ────────────────────────────────────────────────────────────

func bucketUnit(g string) string {
	switch g {
	case "week", "month":
		return g
	}
	return "day"
}

func tzOrUTC(tz string) string {
	if _, err := time.LoadLocation(tz); err != nil || tz == "" {
		return "UTC"
	}
	return tz
}

func (r *usageEventRepository) Chart(ctx context.Context, f usage.Filter) ([]usage.Bucket, error) {
	w := eventWhere(f)
	args := append(append([]any{}, w.args...), bucketUnit(f.GroupBy), tzOrUTC(f.TZ))
	u, z := len(args)-1, len(args)
	rows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT date_trunc($%[1]d, e.created_at AT TIME ZONE $%[2]d) AT TIME ZONE $%[2]d AS b, e.feature,
		       COUNT(*), COUNT(*) FILTER (WHERE e.status = 'failed')
		FROM usage_events e WHERE %[3]s GROUP BY 1, 2 ORDER BY 1`, u, z, w.sql()), args...)
	if err != nil {
		return nil, fmt.Errorf("usage_event_repo: chart: %w", err)
	}
	defer rows.Close()
	out := []usage.Bucket{}
	idx := map[time.Time]int{}
	for rows.Next() {
		var start time.Time
		var feature string
		var n, failed int
		if err := rows.Scan(&start, &feature, &n, &failed); err != nil {
			return nil, err
		}
		i, ok := idx[start]
		if !ok {
			out = append(out, usage.Bucket{Start: start, ByFeature: map[string]int{}})
			i = len(out) - 1
			idx[start] = i
		}
		out[i].Actions += n
		out[i].Failed += failed
		out[i].ByFeature[feature] += n
	}
	return out, rows.Err()
}

func (r *usageEventRepository) Costs(ctx context.Context, f usage.Filter) ([]usage.CostBucket, error) {
	w := callWhere(f)
	args := append(append([]any{}, w.args...), bucketUnit(f.GroupBy), tzOrUTC(f.TZ))
	u, z := len(args)-1, len(args)
	rows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT date_trunc($%[1]d, r.created_at AT TIME ZONE $%[2]d) AT TIME ZONE $%[2]d AS b, r.model, %[3]s
		FROM usage_records r WHERE %[4]s GROUP BY 1, 2 ORDER BY 1`, u, z, moneySQL("r"), w.sql()), args...)
	if err != nil {
		return nil, fmt.Errorf("usage_event_repo: costs: %w", err)
	}
	defer rows.Close()
	out := []usage.CostBucket{}
	idx := map[time.Time]int{}
	for rows.Next() {
		var start time.Time
		var model string
		var usd, gbp float64
		if err := rows.Scan(&start, &model, &usd, &gbp); err != nil {
			return nil, err
		}
		i, ok := idx[start]
		if !ok {
			out = append(out, usage.CostBucket{Start: start, Total: money(0, 0), ByModel: map[string]usage.Money{}})
			i = len(out) - 1
			idx[start] = i
		}
		if usd == 0 {
			continue
		}
		*out[i].Total.USD += usd
		*out[i].Total.GBP += gbp
		out[i].ByModel[model] = money(usd, gbp)
	}
	return out, rows.Err()
}

// ── models ─────────────────────────────────────────────────────────────────

func (r *usageEventRepository) modelRows(ctx context.Context, f usage.Filter) ([]usage.ModelUsage, error) {
	w := callWhere(f)
	rows, err := r.pool.Query(ctx, `
		SELECT r.provider, r.model, MAX(r.model_type), COUNT(*),
		       COUNT(*) FILTER (WHERE r.status <> 'success'),
		       COALESCE(SUM(r.tokens_in), 0), COALESCE(SUM(r.tokens_out), 0), COALESCE(SUM(r.tokens_cached), 0),
		       COALESCE(SUM(r.units), 0), MAX(r.unit_type),
		       `+moneySQL("r")+`,
		       COUNT(*) FILTER (WHERE r.cost_source IS NULL OR r.cost_source = 'missing'),
		       BOOL_AND(r.cost_source = 'self_hosted')
		FROM usage_records r WHERE `+w.sql()+`
		GROUP BY r.provider, r.model`, w.args...)
	if err != nil {
		return nil, fmt.Errorf("usage_event_repo: models: %w", err)
	}
	defer rows.Close()
	out := []usage.ModelUsage{}
	for rows.Next() {
		var m usage.ModelUsage
		var usd, gbp float64
		var selfHosted *bool
		if err := rows.Scan(&m.Provider, &m.Model, &m.ModelType, &m.Calls, &m.Failed,
			&m.InputTokens, &m.OutputTokens, &m.CachedTokens, &m.Units, &m.UnitType,
			&usd, &gbp, &m.Unpriced, &selfHosted); err != nil {
			return nil, err
		}
		m.SelfHosted = selfHosted != nil && *selfHosted
		m.Cost = money(usd, gbp)
		pricedCalls := m.Calls - m.Unpriced
		if pricedCalls > 0 {
			m.AvgCost = money(usd/float64(pricedCalls), gbp/float64(pricedCalls))
		} else {
			m.AvgCost = money(0, 0)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *usageEventRepository) Models(ctx context.Context, f usage.Filter) (*usage.ModelReport, error) {
	models, err := r.modelRows(ctx, f)
	if err != nil {
		return nil, err
	}
	rep := &usage.ModelReport{Models: models, ByAgent: []usage.AgentCost{}}
	if rep.ByFeature, err = r.byFeature(ctx, f); err != nil {
		return nil, err
	}
	// Cost by agent: each call's event names the agent; calls of agents run
	// outside any event fall back to the agent row.
	w := callWhere(f)
	rows, err := r.pool.Query(ctx, `
		SELECT COALESCE(NULLIF(e.agent_name, ''), a.name, '') AS agent,
		       COUNT(DISTINCT COALESCE(r.usage_event_id::text, r.run_id)), `+moneySQL("r")+`
		FROM usage_records r
		LEFT JOIN usage_events e ON e.id = r.usage_event_id
		LEFT JOIN agents a ON a.id = r.agent_id
		WHERE `+w.sql()+`
		GROUP BY 1 HAVING COALESCE(NULLIF(MAX(e.agent_name), ''), MAX(a.name), '') <> ''
		ORDER BY 3 DESC`, w.args...)
	if err != nil {
		return nil, fmt.Errorf("usage_event_repo: by agent: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var a usage.AgentCost
		var usd, gbp float64
		if err := rows.Scan(&a.Agent, &a.Runs, &usd, &gbp); err != nil {
			return nil, err
		}
		a.Cost = money(usd, gbp)
		rep.ByAgent = append(rep.ByAgent, a)
	}
	return rep, rows.Err()
}

// ── admin ──────────────────────────────────────────────────────────────────

func (r *usageEventRepository) TopUsers(ctx context.Context, f usage.Filter, limit int) ([]usage.UserTotal, error) {
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	ew := eventWhere(f)
	cw := callWhere(f)
	// Two scoped aggregates joined on user; the call filter's placeholders
	// are renumbered after the event filter's.
	shift := len(ew.args)
	callSQL := cw.sql()
	for i := len(cw.args); i >= 1; i-- {
		callSQL = strings.ReplaceAll(callSQL, fmt.Sprintf("$%d", i), fmt.Sprintf("$%d", i+shift))
	}
	args := append(append(append([]any{}, ew.args...), cw.args...), limit)
	q := fmt.Sprintf(`
		WITH ev AS (SELECT e.user_id, MAX(e.org_id::text)::uuid AS org_id, COUNT(*) AS n FROM usage_events e WHERE %s GROUP BY 1),
		     ca AS (SELECT r.user_id, COUNT(*) AS n, %s FROM usage_records r WHERE %s GROUP BY 1)
		SELECT COALESCE(ev.user_id, ca.user_id), COALESCE(u.full_name, ''), COALESCE(u.email, ''), ev.org_id,
		       COALESCE(ev.n, 0), COALESCE(ca.n, 0), COALESCE(ca.usd, 0), COALESCE(ca.gbp, 0)
		FROM ev FULL JOIN ca
		    ON COALESCE(ca.user_id, '00000000-0000-0000-0000-000000000000') = COALESCE(ev.user_id, '00000000-0000-0000-0000-000000000000')
		LEFT JOIN users u ON u.id = COALESCE(ev.user_id, ca.user_id)
		ORDER BY COALESCE(ca.usd, 0) DESC, COALESCE(ev.n, 0) DESC
		LIMIT $%d`, ew.sql(), moneySQL("r"), callSQL, len(args))
	rows, err := r.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("usage_event_repo: top users: %w", err)
	}
	defer rows.Close()
	out := []usage.UserTotal{}
	for rows.Next() {
		var t usage.UserTotal
		var usd, gbp float64
		if err := rows.Scan(&t.UserID, &t.Name, &t.Email, &t.OrgID, &t.Actions, &t.AICalls, &usd, &gbp); err != nil {
			return nil, err
		}
		t.Cost = money(usd, gbp)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *usageEventRepository) Features(ctx context.Context, s usage.Scope) ([]string, error) {
	w := scopeWhere("e", s, time.Time{}, time.Time{})
	rows, err := r.pool.Query(ctx, `SELECT DISTINCT e.feature FROM usage_events e WHERE `+w.sql()+` ORDER BY 1`, w.args...)
	if err != nil {
		return nil, fmt.Errorf("usage_event_repo: features: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ── export ─────────────────────────────────────────────────────────────────

func (r *usageEventRepository) ExportRows(ctx context.Context, f usage.Filter, fn func(usage.EventRow, usage.CallTotals) error) error {
	w := eventWhere(f)
	rows, err := r.pool.Query(ctx, `SELECT `+eventColumns+`,
		    COALESCE(t.tin, 0), COALESCE(t.tout, 0), COALESCE(t.units, 0), COALESCE(t.unit_type, '')
		FROM usage_events e `+eventCalls+`
		LEFT JOIN LATERAL (
		    SELECT SUM(r.tokens_in) AS tin, SUM(r.tokens_out) AS tout, SUM(r.units) AS units, MAX(r.unit_type) AS unit_type
		    FROM usage_records r WHERE r.usage_event_id = e.id
		) t ON TRUE
		WHERE `+w.sql()+` ORDER BY e.created_at LIMIT 100000`, w.args...)
	if err != nil {
		return fmt.Errorf("usage_event_repo: export: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var e usage.EventRow
		var t usage.CallTotals
		var meta []byte
		var usd, gbp float64
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.UserID, &e.UserName, &e.Feature, &e.Action, &e.AgentName,
			&e.ResourceType, &e.ResourceID, &e.ResourceName, &e.TaskID, &e.Quantity, &e.Unit, &e.Status, &e.Error,
			&e.DurationMs, &e.Source, &meta, &e.Models, &e.AICalls, &usd, &gbp, &e.CostUnknown,
			&t.InputTokens, &t.OutputTokens, &t.Units, &t.UnitType); err != nil {
			return err
		}
		e.Cost = money(usd, gbp)
		e.Description = usage.Describe(e.Action, e.ResourceName)
		if err := fn(e, t); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ── prices ─────────────────────────────────────────────────────────────────

func (r *usageEventRepository) LoadPrices(ctx context.Context) ([]usage.Price, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, org_id, provider, model, model_type,
		    input_price_per_m_token, cached_input_price_per_m_token, cache_write_price_per_m_token,
		    output_price_per_m_token, unit_price, unit_type, self_hosted, effective_from, source_url
		FROM pricing_configs
		WHERE is_active AND (effective_until IS NULL OR effective_until > NOW())`)
	if err != nil {
		return nil, fmt.Errorf("usage_event_repo: load prices: %w", err)
	}
	defer rows.Close()
	var out []usage.Price
	for rows.Next() {
		var p usage.Price
		if err := rows.Scan(&p.ID, &p.OrgID, &p.Provider, &p.Model, &p.ModelType,
			&p.InputPerM, &p.CachedInputPerM, &p.CacheWritePerM, &p.OutputPerM, &p.UnitPrice, &p.UnitType,
			&p.SelfHosted, &p.EffectiveFrom, &p.SourceURL); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *usageEventRepository) SeedPrices(ctx context.Context, prices []usage.Price) (int, error) {
	n := 0
	for _, p := range prices {
		tag, err := r.pool.Exec(ctx, `
			INSERT INTO pricing_configs (provider, model, model_type, input_price_per_m_token,
			    cached_input_price_per_m_token, cache_write_price_per_m_token, output_price_per_m_token,
			    unit_price, unit_type, self_hosted, effective_from, source_url, currency, metadata)
			SELECT $1::varchar, $2::varchar, $3, $4, $5, $6, $7, $8, $9, $10, $11::timestamptz, $12, 'USD', '{"seed":true}'
			WHERE NOT EXISTS (SELECT 1 FROM pricing_configs
			    WHERE org_id IS NULL AND provider = $1::varchar AND model = $2::varchar AND effective_from = $11::timestamptz)`,
			p.Provider, p.Model, p.ModelType, p.InputPerM, p.CachedInputPerM, p.CacheWritePerM, p.OutputPerM,
			p.UnitPrice, p.UnitType, p.SelfHosted, p.EffectiveFrom, p.SourceURL)
		if err != nil {
			return n, fmt.Errorf("usage_event_repo: seed price %s/%s: %w", p.Provider, p.Model, err)
		}
		n += int(tag.RowsAffected())
	}
	return n, nil
}

func (r *usageEventRepository) RepriceHistory(ctx context.Context, book *usage.Book, fx float64, limit int) (int, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, created_at, org_id, provider, model, requested_model, tokens_in, tokens_out
		FROM usage_records
		WHERE status <> '' AND cost_source IS NULL
		ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return 0, fmt.Errorf("usage_event_repo: reprice scan: %w", err)
	}
	type row struct {
		id                   uuid.UUID
		at                   time.Time
		org                  *uuid.UUID
		provider, model, req string
		in, out              *int
	}
	var todo []row
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.id, &x.at, &x.org, &x.provider, &x.model, &x.req, &x.in, &x.out); err != nil {
			rows.Close()
			return 0, err
		}
		todo = append(todo, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	b := &pgx.Batch{}
	for _, x := range todo {
		m := usage.Measure{InputTokens: x.in, OutputTokens: x.out}
		// Priced at today's list price: the price in force then is unknown.
		q := book.Quote(x.org, x.provider, x.model, time.Now(), m)
		if !q.Known && x.req != "" {
			q = book.Quote(x.org, x.provider, x.req, time.Now(), m)
		}
		src := usage.CostEstimated
		var usd, gbp *float64
		switch {
		case !q.Known:
			src = usage.CostMissing
		case q.Source == usage.CostSelfHosted:
			src = usage.CostSelfHosted
			usd, gbp = usage.Float(0), usage.Float(0)
		default:
			usd, gbp = usage.Float(q.USD), usage.Float(q.USD*fx)
		}
		b.Queue(`UPDATE usage_records SET cost_usd = COALESCE($3::numeric, 0), cost_gbp = $4, fx_usd_gbp = $5,
		    cost_source = $6, pricing_id = $7 WHERE id = $1 AND created_at = $2`,
			x.id, x.at, usd, gbp, fx, src, q.PriceID)
	}
	if len(todo) > 0 {
		if err := r.pool.SendBatch(ctx, b).Close(); err != nil {
			return 0, fmt.Errorf("usage_event_repo: reprice: %w", err)
		}
	}
	return len(todo), nil
}
