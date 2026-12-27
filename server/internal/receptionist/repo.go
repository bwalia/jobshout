package receptionist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jobshout/server/internal/model"
)

// Store is the receptionist's persistence. Everything that belongs to a
// business takes a Scope; BusinessByNumber looks across orgs, because a
// ringing phone knows nothing but the number that was dialled.
type Store interface {
	OrgsWithBusiness(ctx context.Context) ([]uuid.UUID, error)
	OrgsWithoutAgent(ctx context.Context) ([]uuid.UUID, error)

	ListBusinesses(ctx context.Context, orgID uuid.UUID) ([]Business, error)
	GetBusiness(ctx context.Context, s Scope) (*Business, error)
	SaveBusiness(ctx context.Context, b *Business, createdBy *uuid.UUID) error
	DeleteBusiness(ctx context.Context, s Scope) error
	BusinessByNumber(ctx context.Context, number string) (*Business, error)
	// BusinessByLink also looks across orgs: a customer has only the link.
	BusinessByLink(ctx context.Context, link string) (*Business, error)
	Link(ctx context.Context, s Scope) (string, error)
	SetLink(ctx context.Context, s Scope, link string) error // "" removes it

	ListNumbers(ctx context.Context, s Scope) ([]Number, error)
	AddNumber(ctx context.Context, s Scope, n *Number) error
	DeleteNumber(ctx context.Context, s Scope, id uuid.UUID) error

	ListTransfers(ctx context.Context, s Scope) ([]Transfer, error)
	SaveTransfer(ctx context.Context, s Scope, t *Transfer) error
	DeleteTransfer(ctx context.Context, s Scope, id uuid.UUID) error

	ListEntries(ctx context.Context, s Scope) ([]Entry, error)
	SaveEntry(ctx context.Context, s Scope, e *Entry) error
	DeleteEntry(ctx context.Context, s Scope, id uuid.UUID) error

	ListQuotes(ctx context.Context, s Scope) ([]Quote, error)
	SaveQuote(ctx context.Context, s Scope, q *Quote) error
	DeleteQuote(ctx context.Context, s Scope, id uuid.UUID) error

	CreateCall(ctx context.Context, c *Call) error
	GetCall(ctx context.Context, s Scope, id uuid.UUID) (*Call, error)
	SetCallState(ctx context.Context, s Scope, id uuid.UUID, st State) error
	FinishCall(ctx context.Context, s Scope, id uuid.UUID, reason string, at *time.Time) error
	LostCalls(ctx context.Context, orgID uuid.UUID) ([]Call, error)
	ListCalls(ctx context.Context, s Scope, f CallFilter) ([]Call, error)
	DeleteCall(ctx context.Context, s Scope, id uuid.UUID) error
	Usage(ctx context.Context, orgID uuid.UUID, from, to time.Time) ([]Usage, error)

	SaveTurn(ctx context.Context, s Scope, callID uuid.UUID, t Turn) error
	NoteTurn(ctx context.Context, s Scope, callID uuid.UUID, turn int, heard *string, timings json.RawMessage) error
	ListTurns(ctx context.Context, s Scope, callID uuid.UUID) ([]Turn, error)

	SaveMessage(ctx context.Context, s Scope, seq int, m *Message) error
	ListMessages(ctx context.Context, s Scope, limit int) ([]Message, error)
	CallMessages(ctx context.Context, s Scope, callID uuid.UUID) ([]Message, error)

	ListLeads(ctx context.Context, s Scope, status string, limit int) ([]Lead, error)
	LeadName(ctx context.Context, s Scope, phone string) (string, error)
	GetLead(ctx context.Context, s Scope, id uuid.UUID) (*Lead, error)
	SaveLead(ctx context.Context, s Scope, l *Lead) error
	DeleteLead(ctx context.Context, s Scope, id uuid.UUID) error
	LinkCRM(ctx context.Context, s Scope, id uuid.UUID, target, crmID string) error

	WrapNext(ctx context.Context, orgs []uuid.UUID, before time.Time, wrap WrapFunc) (bool, error)
	ListDeliveries(ctx context.Context, s Scope, callID uuid.UUID) ([]Delivery, error)
	QueueCRM(ctx context.Context, s Scope, leadID uuid.UUID) (int, error)
	ClaimDelivery(ctx context.Context, orgs []uuid.UUID, kind string, lease time.Duration) (*Delivery, error)
	FinishDelivery(ctx context.Context, d *Delivery) error

	DeleteOldTranscripts(ctx context.Context) (int, error)
	DeleteOldCalls(ctx context.Context) (int, error)
	DeleteOldLeads(ctx context.Context) (int, error)
	DeleteOldGuestNames(ctx context.Context) (int, error)
}

// Repo is Store on Postgres.
type Repo struct{ pool *pgxpool.Pool }

// OrgsWithBusiness are the workspaces that can have calls to look after.
func (r *Repo) OrgsWithBusiness(ctx context.Context) ([]uuid.UUID, error) {
	return r.orgIDs(ctx, `SELECT DISTINCT org_id FROM receptionist_businesses`)
}

// OrgsWithoutAgent are the workspaces that do not have the agent yet.
func (r *Repo) OrgsWithoutAgent(ctx context.Context) ([]uuid.UUID, error) {
	return r.orgIDs(ctx, `SELECT o.id FROM organizations o WHERE NOT EXISTS (
		SELECT 1 FROM agents a WHERE a.org_id = o.id AND a.metadata->>'builtin' = $1)`, model.BuiltinReceptionist)
}

func (r *Repo) orgIDs(ctx context.Context, sql string, args ...any) ([]uuid.UUID, error) {
	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// NewRepo builds a Repo.
func NewRepo(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

func wrap(what string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "23505":
			return ErrConflict
		case "23503": // names a business or call outside its scope
			return ErrNotFound
		}
	}
	return fmt.Errorf("receptionist: %s: %w", what, err)
}

func (r *Repo) one(ctx context.Context, what, sql string, args ...any) error {
	tag, err := r.pool.Exec(ctx, sql, args...)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrap(what, err)
}

const businessCols = `b.id, b.org_id, b.name, b.enabled, b.greeting, b.timezone, b.hours, b.special_days, b.emergency_info, b.voice,
	b.max_call_seconds, b.recording_enabled, b.transcript_days, b.call_days, b.crm_website, b.alerts, b.greet_by_name, b.created_at, b.updated_at`

func scanBusiness(row pgx.Row) (*Business, error) {
	var b Business
	err := row.Scan(&b.ID, &b.OrgID, &b.Name, &b.Enabled, &b.Greeting, &b.Timezone, &b.Hours, &b.SpecialDays, &b.EmergencyInfo, &b.Voice,
		&b.MaxCallSeconds, &b.RecordingEnabled, &b.TranscriptDays, &b.CallDays, &b.CRMWebsite, &b.Alerts, &b.GreetByName, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		return nil, wrap("business", err)
	}
	if b.Alerts.Channels == nil {
		b.Alerts.Channels = []uuid.UUID{}
	}
	return &b, nil
}

func (r *Repo) ListBusinesses(ctx context.Context, orgID uuid.UUID) ([]Business, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+businessCols+` FROM receptionist_businesses b WHERE b.org_id=$1 ORDER BY lower(b.name)`, orgID)
	return collect(rows, err, scanBusiness)
}

func (r *Repo) GetBusiness(ctx context.Context, s Scope) (*Business, error) {
	return scanBusiness(r.pool.QueryRow(ctx, `SELECT `+businessCols+` FROM receptionist_businesses b WHERE b.org_id=$1 AND b.id=$2`, s.OrgID, s.BusinessID))
}

func (r *Repo) BusinessByNumber(ctx context.Context, number string) (*Business, error) {
	return scanBusiness(r.pool.QueryRow(ctx, `SELECT `+businessCols+` FROM receptionist_numbers n
		JOIN receptionist_businesses b ON b.org_id=n.org_id AND b.id=n.business_id
		WHERE n.number=$1 AND b.enabled`, number))
}

func (r *Repo) BusinessByLink(ctx context.Context, link string) (*Business, error) {
	return scanBusiness(r.pool.QueryRow(ctx, `SELECT `+businessCols+` FROM receptionist_businesses b WHERE b.link=$1 AND b.enabled`, link))
}

func (r *Repo) Link(ctx context.Context, s Scope) (link string, err error) {
	err = r.pool.QueryRow(ctx, `SELECT COALESCE(link, '') FROM receptionist_businesses WHERE org_id=$1 AND id=$2`, s.OrgID, s.BusinessID).Scan(&link)
	return link, wrap("link", err)
}

func (r *Repo) SetLink(ctx context.Context, s Scope, link string) error {
	return r.one(ctx, "set link", `UPDATE receptionist_businesses SET link=NULLIF($3, '') WHERE org_id=$1 AND id=$2`, s.OrgID, s.BusinessID, link)
}

func (r *Repo) SaveBusiness(ctx context.Context, b *Business, createdBy *uuid.UUID) error {
	if b.Hours == nil {
		b.Hours = Hours{}
	}
	if b.SpecialDays == nil {
		b.SpecialDays = []SpecialDay{}
	}
	hours, err := json.Marshal(b.Hours)
	if err != nil {
		return err
	}
	days, err := json.Marshal(b.SpecialDays)
	if err != nil {
		return err
	}
	alerts, err := json.Marshal(b.Alerts)
	if err != nil {
		return err
	}
	if b.ID == uuid.Nil {
		b.ID = uuid.New()
		return wrap("create business", r.pool.QueryRow(ctx, `INSERT INTO receptionist_businesses
			(id, org_id, name, enabled, greeting, timezone, hours, voice, max_call_seconds,
			 recording_enabled, transcript_days, call_days, crm_website, created_by, special_days, emergency_info, alerts, greet_by_name)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18) RETURNING created_at, updated_at`,
			b.ID, b.OrgID, b.Name, b.Enabled, b.Greeting, b.Timezone, hours, b.Voice, b.MaxCallSeconds,
			b.RecordingEnabled, b.TranscriptDays, b.CallDays, b.CRMWebsite, createdBy, days, b.EmergencyInfo, alerts, b.GreetByName).Scan(&b.CreatedAt, &b.UpdatedAt))
	}
	return wrap("update business", r.pool.QueryRow(ctx, `UPDATE receptionist_businesses SET
		name=$3, enabled=$4, greeting=$5, timezone=$6, hours=$7, voice=$8, max_call_seconds=$9,
		recording_enabled=$10, transcript_days=$11, call_days=$12, crm_website=$13, special_days=$14, emergency_info=$15, alerts=$16, greet_by_name=$17, updated_at=NOW()
		WHERE org_id=$1 AND id=$2 RETURNING created_at, updated_at`,
		b.OrgID, b.ID, b.Name, b.Enabled, b.Greeting, b.Timezone, hours, b.Voice, b.MaxCallSeconds,
		b.RecordingEnabled, b.TranscriptDays, b.CallDays, b.CRMWebsite, days, b.EmergencyInfo, alerts, b.GreetByName).Scan(&b.CreatedAt, &b.UpdatedAt))
}

func (r *Repo) DeleteBusiness(ctx context.Context, s Scope) error {
	return r.one(ctx, "delete business", `DELETE FROM receptionist_businesses WHERE org_id=$1 AND id=$2`, s.OrgID, s.BusinessID)
}

func (r *Repo) ListNumbers(ctx context.Context, s Scope) ([]Number, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, number, label, created_at FROM receptionist_numbers
		WHERE org_id=$1 AND business_id=$2 ORDER BY created_at`, s.OrgID, s.BusinessID)
	return collect(rows, err, func(row pgx.Row) (*Number, error) {
		var n Number
		return &n, row.Scan(&n.ID, &n.Number, &n.Label, &n.CreatedAt)
	})
}

func (r *Repo) AddNumber(ctx context.Context, s Scope, n *Number) error {
	n.ID = uuid.New()
	return wrap("add number", r.pool.QueryRow(ctx, `INSERT INTO receptionist_numbers (id, org_id, business_id, number, label)
		VALUES ($1,$2,$3,$4,$5) RETURNING created_at`, n.ID, s.OrgID, s.BusinessID, n.Number, n.Label).Scan(&n.CreatedAt))
}

func (r *Repo) DeleteNumber(ctx context.Context, s Scope, id uuid.UUID) error {
	return r.one(ctx, "delete number", `DELETE FROM receptionist_numbers WHERE org_id=$1 AND business_id=$2 AND id=$3`, s.OrgID, s.BusinessID, id)
}

func (r *Repo) ListTransfers(ctx context.Context, s Scope) ([]Transfer, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, label, number, user_id, always, position FROM receptionist_transfers
		WHERE org_id=$1 AND business_id=$2 ORDER BY position, created_at`, s.OrgID, s.BusinessID)
	return collect(rows, err, func(row pgx.Row) (*Transfer, error) {
		var t Transfer
		return &t, row.Scan(&t.ID, &t.Label, &t.Number, &t.UserID, &t.Always, &t.Position)
	})
}

func (r *Repo) SaveTransfer(ctx context.Context, s Scope, t *Transfer) error {
	if t.ID == uuid.Nil {
		t.ID = uuid.New()
		return r.one(ctx, "add transfer", `INSERT INTO receptionist_transfers (id, org_id, business_id, label, number, always, position, user_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, t.ID, s.OrgID, s.BusinessID, t.Label, t.Number, t.Always, t.Position, t.UserID)
	}
	return r.one(ctx, "update transfer", `UPDATE receptionist_transfers SET label=$4, number=$5, always=$6, position=$7, user_id=$8
		WHERE org_id=$1 AND business_id=$2 AND id=$3`, s.OrgID, s.BusinessID, t.ID, t.Label, t.Number, t.Always, t.Position, t.UserID)
}

func (r *Repo) DeleteTransfer(ctx context.Context, s Scope, id uuid.UUID) error {
	return r.one(ctx, "delete transfer", `DELETE FROM receptionist_transfers WHERE org_id=$1 AND business_id=$2 AND id=$3`, s.OrgID, s.BusinessID, id)
}

func (r *Repo) ListEntries(ctx context.Context, s Scope) ([]Entry, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, kind, title, body, price_pence, price_kind, plus_vat, offered,
		approved, approved_by, approved_at, updated_at FROM receptionist_entries
		WHERE org_id=$1 AND business_id=$2 ORDER BY created_at, id`, s.OrgID, s.BusinessID)
	return collect(rows, err, func(row pgx.Row) (*Entry, error) {
		var e Entry
		return &e, row.Scan(&e.ID, &e.Kind, &e.Title, &e.Body, &e.PricePence, &e.PriceKind, &e.PlusVAT, &e.Offered,
			&e.Approved, &e.ApprovedBy, &e.ApprovedAt, &e.UpdatedAt)
	})
}

func (r *Repo) SaveEntry(ctx context.Context, s Scope, e *Entry) error {
	if e.ID == uuid.Nil {
		e.ID = uuid.New()
		return wrap("add entry", r.pool.QueryRow(ctx, `INSERT INTO receptionist_entries
			(id, org_id, business_id, kind, title, body, price_pence, price_kind, plus_vat, offered, approved, approved_by, approved_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING updated_at`,
			e.ID, s.OrgID, s.BusinessID, e.Kind, e.Title, e.Body, e.PricePence, e.PriceKind, e.PlusVAT, e.Offered,
			e.Approved, e.ApprovedBy, e.ApprovedAt).Scan(&e.UpdatedAt))
	}
	return wrap("update entry", r.pool.QueryRow(ctx, `UPDATE receptionist_entries SET kind=$4, title=$5, body=$6, price_pence=$7,
		price_kind=$8, plus_vat=$9, offered=$10, approved=$11, approved_by=$12, approved_at=$13, updated_at=NOW()
		WHERE org_id=$1 AND business_id=$2 AND id=$3 RETURNING updated_at`,
		s.OrgID, s.BusinessID, e.ID, e.Kind, e.Title, e.Body, e.PricePence, e.PriceKind, e.PlusVAT, e.Offered,
		e.Approved, e.ApprovedBy, e.ApprovedAt).Scan(&e.UpdatedAt))
}

func (r *Repo) DeleteEntry(ctx context.Context, s Scope, id uuid.UUID) error {
	return r.one(ctx, "delete entry", `DELETE FROM receptionist_entries WHERE org_id=$1 AND business_id=$2 AND id=$3`, s.OrgID, s.BusinessID, id)
}

func (r *Repo) ListQuotes(ctx context.Context, s Scope) ([]Quote, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, title, base_pence, plus_vat, items, approved, approved_by, approved_at, updated_at
		FROM receptionist_quotes WHERE org_id=$1 AND business_id=$2 ORDER BY created_at, id`, s.OrgID, s.BusinessID)
	return collect(rows, err, func(row pgx.Row) (*Quote, error) {
		var q Quote
		return &q, row.Scan(&q.ID, &q.Title, &q.BasePence, &q.PlusVAT, &q.Items, &q.Approved, &q.ApprovedBy, &q.ApprovedAt, &q.UpdatedAt)
	})
}

func (r *Repo) SaveQuote(ctx context.Context, s Scope, q *Quote) error {
	items, err := json.Marshal(q.Items)
	if err != nil {
		return err
	}
	if q.ID == uuid.Nil {
		q.ID = uuid.New()
		return wrap("add quote", r.pool.QueryRow(ctx, `INSERT INTO receptionist_quotes
			(id, org_id, business_id, title, base_pence, plus_vat, items, approved, approved_by, approved_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING updated_at`,
			q.ID, s.OrgID, s.BusinessID, q.Title, q.BasePence, q.PlusVAT, items, q.Approved, q.ApprovedBy, q.ApprovedAt).Scan(&q.UpdatedAt))
	}
	return wrap("update quote", r.pool.QueryRow(ctx, `UPDATE receptionist_quotes SET title=$4, base_pence=$5, plus_vat=$6, items=$7,
		approved=$8, approved_by=$9, approved_at=$10, updated_at=NOW()
		WHERE org_id=$1 AND business_id=$2 AND id=$3 RETURNING updated_at`,
		s.OrgID, s.BusinessID, q.ID, q.Title, q.BasePence, q.PlusVAT, items, q.Approved, q.ApprovedBy, q.ApprovedAt).Scan(&q.UpdatedAt))
}

func (r *Repo) DeleteQuote(ctx context.Context, s Scope, id uuid.UUID) error {
	return r.one(ctx, "delete quote", `DELETE FROM receptionist_quotes WHERE org_id=$1 AND business_id=$2 AND id=$3`, s.OrgID, s.BusinessID, id)
}

func (r *Repo) CreateCall(ctx context.Context, c *Call) error {
	c.ID = uuid.New()
	c.Status = CallActive
	return wrap("create call", r.pool.QueryRow(ctx, `INSERT INTO receptionist_calls (id, org_id, business_id, channel_id, caller, dialled)
		VALUES ($1,$2,$3,$4,$5,$6) RETURNING started_at`,
		c.ID, c.Scope.OrgID, c.Scope.BusinessID, c.ChannelID, c.Caller, c.Dialled).Scan(&c.StartedAt))
}

const callCols = `id, org_id, business_id, channel_id, caller, dialled, status, end_reason, state, started_at, ended_at, duration_seconds,
	wrapped_at, outcome, urgent, transferred_to, summary, questions, lead_id, transcript_deleted_at`

func scanCall(row pgx.Row) (*Call, error) {
	var c Call
	err := row.Scan(&c.ID, &c.Scope.OrgID, &c.Scope.BusinessID, &c.ChannelID, &c.Caller, &c.Dialled, &c.Status, &c.EndReason,
		&c.State, &c.StartedAt, &c.EndedAt, &c.DurationSeconds,
		&c.WrappedAt, &c.Outcome, &c.Urgent, &c.TransferredTo, &c.Summary, &c.Questions, &c.LeadID, &c.TranscriptDeletedAt)
	if err != nil {
		return nil, wrap("call", err)
	}
	return &c, nil
}

func (r *Repo) GetCall(ctx context.Context, s Scope, id uuid.UUID) (*Call, error) {
	return scanCall(r.pool.QueryRow(ctx, `SELECT `+callCols+` FROM receptionist_calls WHERE org_id=$1 AND business_id=$2 AND id=$3`,
		s.OrgID, s.BusinessID, id))
}

func (r *Repo) SetCallState(ctx context.Context, s Scope, id uuid.UUID, st State) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return r.one(ctx, "call state", `UPDATE receptionist_calls SET state=CASE WHEN wrapped_at IS NULL THEN $4 ELSE state END WHERE org_id=$1 AND business_id=$2 AND id=$3`,
		s.OrgID, s.BusinessID, id, raw)
}

// FinishCall ends an active call once; ending it again changes nothing.
func (r *Repo) FinishCall(ctx context.Context, s Scope, id uuid.UUID, reason string, at *time.Time) error {
	_, err := r.pool.Exec(ctx, `UPDATE receptionist_calls SET status='ended', end_reason=$4, ended_at=COALESCE($5, NOW()),
		duration_seconds=GREATEST(0, CEIL(EXTRACT(EPOCH FROM COALESCE($5, NOW())-started_at)))::int
		WHERE org_id=$1 AND business_id=$2 AND id=$3 AND status='active'`, s.OrgID, s.BusinessID, id, reason, at)
	return wrap("finish call", err)
}

// LostCalls are the org's calls still marked active a minute past their
// longest length. EndedAt is their last sign of life.
func (r *Repo) LostCalls(ctx context.Context, orgID uuid.UUID) ([]Call, error) {
	rows, err := r.pool.Query(ctx, `SELECT c.id, c.org_id, c.business_id, c.channel_id, c.caller, c.dialled, c.status, c.end_reason, c.state,
		c.started_at, COALESCE((SELECT MAX(t.created_at) FROM receptionist_turns t WHERE t.call_id=c.id), c.started_at), c.duration_seconds,
		c.wrapped_at, c.outcome, c.urgent, c.transferred_to, c.summary, c.questions, c.lead_id, c.transcript_deleted_at
		FROM receptionist_calls c JOIN receptionist_businesses b ON b.org_id=c.org_id AND b.id=c.business_id
		WHERE c.org_id=$1 AND c.status='active' AND c.started_at < NOW() - make_interval(secs => b.max_call_seconds + 60)
		LIMIT 200`, orgID)
	return collect(rows, err, scanCall)
}

// CallFilter narrows a call list.
type CallFilter struct {
	Limit   int
	Before  *time.Time // older than this: the next page
	Outcome string
	LeadID  *uuid.UUID
}

func (r *Repo) ListCalls(ctx context.Context, s Scope, f CallFilter) ([]Call, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+callCols+` FROM receptionist_calls WHERE org_id=$1 AND business_id=$2
		AND ($4::timestamptz IS NULL OR started_at < $4) AND ($5='' OR outcome=$5) AND ($6::uuid IS NULL OR lead_id=$6)
		ORDER BY started_at DESC LIMIT $3`, s.OrgID, s.BusinessID, f.Limit, f.Before, f.Outcome, f.LeadID)
	return collect(rows, err, scanCall)
}

// Usage counts the calls on record and those since deleted.
func (r *Repo) Usage(ctx context.Context, orgID uuid.UUID, from, to time.Time) ([]Usage, error) {
	rows, err := r.pool.Query(ctx, `SELECT b.id, b.name,
			(SELECT COUNT(*) FROM receptionist_calls c WHERE c.org_id=b.org_id AND c.business_id=b.id AND c.started_at>=$2 AND c.started_at<$3)
			+ COALESCE(SUM(m.calls),0),
			(SELECT COALESCE(SUM(c.duration_seconds),0) FROM receptionist_calls c WHERE c.org_id=b.org_id AND c.business_id=b.id AND c.started_at>=$2 AND c.started_at<$3)
			+ COALESCE(SUM(m.seconds),0)::bigint
		FROM receptionist_businesses b
		LEFT JOIN receptionist_minutes m ON m.org_id=b.org_id AND m.business_id=b.id
			AND m.month>=($2::timestamptz AT TIME ZONE 'UTC')::date AND m.month<($3::timestamptz AT TIME ZONE 'UTC')::date
		WHERE b.org_id=$1 GROUP BY b.org_id, b.id, b.name ORDER BY lower(b.name)`, orgID, from, to)
	return collect(rows, err, func(row pgx.Row) (*Usage, error) {
		var u Usage
		err := row.Scan(&u.BusinessID, &u.BusinessName, &u.Calls, &u.Seconds)
		u.Minutes = float64(u.Seconds*10/60) / 10
		return &u, err
	})
}

// SaveTurn writes one side of an exchange. A turn already marked as
// interrupted keeps what the caller actually heard.
func (r *Repo) SaveTurn(ctx context.Context, s Scope, callID uuid.UUID, t Turn) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO receptionist_turns (org_id, business_id, call_id, turn, role, content)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (call_id, turn, role) DO UPDATE SET content=EXCLUDED.content
		WHERE NOT receptionist_turns.interrupted AND receptionist_turns.org_id=$1 AND receptionist_turns.business_id=$2`,
		s.OrgID, s.BusinessID, callID, t.Turn, t.Role, t.Content)
	return wrap("save turn", err)
}

// NoteTurn records how the agent's side of a turn went: its timings and, when
// the caller spoke over it, the part they heard. It may arrive before the
// turn itself is saved.
func (r *Repo) NoteTurn(ctx context.Context, s Scope, callID uuid.UUID, turn int, heard *string, timings json.RawMessage) error {
	if len(timings) == 0 {
		timings = json.RawMessage(`{}`)
	}
	_, err := r.pool.Exec(ctx, `INSERT INTO receptionist_turns (org_id, business_id, call_id, turn, role, content, interrupted, timings)
		VALUES ($1,$2,$3,$4,'agent',COALESCE($5,''),$5::text IS NOT NULL,$6)
		ON CONFLICT (call_id, turn, role) DO UPDATE SET
			content=COALESCE($5, receptionist_turns.content),
			interrupted=receptionist_turns.interrupted OR $5::text IS NOT NULL,
			timings=receptionist_turns.timings || $6
		WHERE receptionist_turns.org_id=$1 AND receptionist_turns.business_id=$2`,
		s.OrgID, s.BusinessID, callID, turn, heard, timings)
	return wrap("note turn", err)
}

func (r *Repo) ListTurns(ctx context.Context, s Scope, callID uuid.UUID) ([]Turn, error) {
	return listTurns(ctx, r.pool, s, callID)
}

func listTurns(ctx context.Context, q querier, s Scope, callID uuid.UUID) ([]Turn, error) {
	rows, err := q.Query(ctx, `SELECT turn, role, content, interrupted, timings, created_at FROM receptionist_turns
		WHERE org_id=$1 AND business_id=$2 AND call_id=$3 ORDER BY turn, role DESC`, s.OrgID, s.BusinessID, callID)
	return collect(rows, err, func(row pgx.Row) (*Turn, error) {
		var t Turn
		return &t, row.Scan(&t.Turn, &t.Role, &t.Content, &t.Interrupted, &t.Timings, &t.CreatedAt)
	})
}

// SaveMessage stores the seq-th message of a call; saving it again (a retried
// request) updates it rather than adding another.
func (r *Repo) SaveMessage(ctx context.Context, s Scope, seq int, m *Message) error {
	return wrap("save message", r.pool.QueryRow(ctx, `INSERT INTO receptionist_messages
		(org_id, business_id, call_id, seq, caller_name, phone, body, confirmed) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (call_id, seq) DO UPDATE SET caller_name=EXCLUDED.caller_name, phone=EXCLUDED.phone,
			body=EXCLUDED.body, confirmed=EXCLUDED.confirmed
		WHERE receptionist_messages.org_id=$1 AND receptionist_messages.business_id=$2
		RETURNING id, created_at`,
		s.OrgID, s.BusinessID, m.CallID, seq, m.CallerName, m.Phone, m.Body, m.Confirmed).Scan(&m.ID, &m.CreatedAt))
}

func (r *Repo) ListMessages(ctx context.Context, s Scope, limit int) ([]Message, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+messageCols+` FROM receptionist_messages
		WHERE org_id=$1 AND business_id=$2 ORDER BY created_at DESC LIMIT $3`, s.OrgID, s.BusinessID, limit)
	return collect(rows, err, scanMessage)
}

// CallMessages are one call's messages, in order.
func (r *Repo) CallMessages(ctx context.Context, s Scope, callID uuid.UUID) ([]Message, error) {
	return callMessages(ctx, r.pool, s, callID)
}

const messageCols = `id, call_id, caller_name, phone, body, confirmed, created_at`

func scanMessage(row pgx.Row) (*Message, error) {
	var m Message
	return &m, row.Scan(&m.ID, &m.CallID, &m.CallerName, &m.Phone, &m.Body, &m.Confirmed, &m.CreatedAt)
}

func collect[T any](rows pgx.Rows, err error, scan func(pgx.Row) (*T, error)) ([]T, error) {
	if err != nil {
		return nil, wrap("query", err)
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, wrap("query", rows.Err())
}
