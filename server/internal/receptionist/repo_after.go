package receptionist

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// What is written after a call has ended: its record, the lead, what has to
// be passed on, and in time its deletion.

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func callMessages(ctx context.Context, q querier, s Scope, callID uuid.UUID) ([]Message, error) {
	rows, err := q.Query(ctx, `SELECT `+messageCols+` FROM receptionist_messages
		WHERE org_id=$1 AND business_id=$2 AND call_id=$3 ORDER BY seq`, s.OrgID, s.BusinessID, callID)
	return collect(rows, err, scanMessage)
}

// ─── The call's record ──────────────────────────────────────────────────────

// WrapFunc turns an ended call, what was said and its messages into the
// call's record (written back to c), the lead if the caller left their
// details, and what to pass on.
type WrapFunc func(b *Business, c *Call, turns []Turn, msgs []Message) (*Lead, []Delivery)

// WrapNext writes the record of one call that ended before a time, all of it
// or nothing. It reports false when there is none left. Two servers never take
// the same call.
func (r *Repo) WrapNext(ctx context.Context, orgs []uuid.UUID, before time.Time, make WrapFunc) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, wrap("wrap up", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	c, err := scanCall(tx.QueryRow(ctx, `SELECT `+callCols+` FROM receptionist_calls
		WHERE org_id=ANY($1) AND status='ended' AND wrapped_at IS NULL AND ended_at<$2
		ORDER BY ended_at LIMIT 1 FOR UPDATE SKIP LOCKED`, orgs, before))
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s := c.Scope
	b, err := scanBusiness(tx.QueryRow(ctx, `SELECT `+businessCols+` FROM receptionist_businesses b WHERE b.org_id=$1 AND b.id=$2`, s.OrgID, s.BusinessID))
	if err != nil {
		return false, err
	}
	turns, err := listTurns(ctx, tx, s, c.ID)
	if err != nil {
		return false, err
	}
	msgs, err := callMessages(ctx, tx, s, c.ID)
	if err != nil {
		return false, err
	}
	lead, out := make(b, c, turns, msgs)
	if lead != nil {
		// The first name given is kept; each message has the name given with it.
		if err := tx.QueryRow(ctx, `INSERT INTO receptionist_leads (org_id, business_id, name, phone, first_at, last_at)
			VALUES ($1,$2,$3,$4,$5,$5)
			ON CONFLICT (org_id, business_id, phone) WHERE phone <> '' DO UPDATE SET
				name=CASE WHEN receptionist_leads.name='' THEN EXCLUDED.name ELSE receptionist_leads.name END,
				status='new', last_at=GREATEST(receptionist_leads.last_at, EXCLUDED.last_at)
			RETURNING id`, s.OrgID, s.BusinessID, lead.Name, lead.Phone, c.StartedAt).Scan(&c.LeadID); err != nil {
			return false, wrap("save lead", err)
		}
	}
	questions, err := json.Marshal(c.Questions)
	if err != nil {
		return false, err
	}
	// The working state held the caller's details while they were on the line.
	if _, err := tx.Exec(ctx, `UPDATE receptionist_calls SET wrapped_at=NOW(), outcome=$4, urgent=$5, transferred_to=$6, summary=$7,
		questions=$8, lead_id=$9, state='{}' WHERE org_id=$1 AND business_id=$2 AND id=$3`,
		s.OrgID, s.BusinessID, c.ID, c.Outcome, c.Urgent, c.TransferredTo, c.Summary, questions, c.LeadID); err != nil {
		return false, wrap("save call record", err)
	}
	for _, d := range out {
		if _, err := tx.Exec(ctx, `INSERT INTO receptionist_deliveries (org_id, business_id, call_id, kind, channel_id)
			VALUES ($1,$2,$3,$4,$5) ON CONFLICT (call_id, kind, channel_id) DO NOTHING`,
			s.OrgID, s.BusinessID, c.ID, d.Kind, d.ChannelID); err != nil {
			return false, wrap("queue delivery", err)
		}
	}
	return true, wrap("wrap up", tx.Commit(ctx))
}

// ─── Leads ──────────────────────────────────────────────────────────────────

const leadSelect = `SELECT l.id, l.name, l.phone, l.email, l.status, l.crm_lead_id, l.crm_target, l.first_at, l.last_at,
	(SELECT COUNT(*) FROM receptionist_calls c WHERE c.lead_id=l.id),
	COALESCE(d.status, 'none'), CASE WHEN d.status='done' THEN '' ELSE COALESCE(d.last_error, '') END
	FROM receptionist_leads l
	LEFT JOIN LATERAL (SELECT d.status, d.last_error FROM receptionist_deliveries d JOIN receptionist_calls c ON c.id=d.call_id
		WHERE c.lead_id=l.id AND d.kind='crm'
		ORDER BY CASE d.status WHEN 'failed' THEN 0 WHEN 'pending' THEN 1 ELSE 2 END, d.created_at DESC LIMIT 1) d ON TRUE
	WHERE l.org_id=$1 AND l.business_id=$2 `

func scanLead(row pgx.Row) (*Lead, error) {
	var l Lead
	err := row.Scan(&l.ID, &l.Name, &l.Phone, &l.Email, &l.Status, &l.CRMLeadID, &l.CRMTarget, &l.FirstAt, &l.LastAt, &l.Calls, &l.CRM, &l.CRMError)
	if err != nil {
		return nil, wrap("lead", err)
	}
	return &l, nil
}

// ListLeads lists a business's leads, latest caller first.
func (r *Repo) ListLeads(ctx context.Context, s Scope, status string, limit int) ([]Lead, error) {
	rows, err := r.pool.Query(ctx, leadSelect+`AND ($3='' OR l.status=$3) ORDER BY l.last_at DESC LIMIT $4`, s.OrgID, s.BusinessID, status, limit)
	return collect(rows, err, scanLead)
}

// LeadName is the name of the business's lead with this number.
func (r *Repo) LeadName(ctx context.Context, s Scope, phone string) (string, error) {
	var name string
	err := r.pool.QueryRow(ctx, `SELECT name FROM receptionist_leads WHERE org_id=$1 AND business_id=$2 AND phone=$3 AND phone<>''`,
		s.OrgID, s.BusinessID, phone).Scan(&name)
	return name, wrap("lead name", err)
}

func (r *Repo) GetLead(ctx context.Context, s Scope, id uuid.UUID) (*Lead, error) {
	return scanLead(r.pool.QueryRow(ctx, leadSelect+`AND l.id=$3`, s.OrgID, s.BusinessID, id))
}

// SaveLead corrects what was misheard. The number is what identifies a lead,
// so it stays.
func (r *Repo) SaveLead(ctx context.Context, s Scope, l *Lead) error {
	return r.one(ctx, "update lead", `UPDATE receptionist_leads SET name=$4, email=$5, status=$6
		WHERE org_id=$1 AND business_id=$2 AND id=$3`, s.OrgID, s.BusinessID, l.ID, l.Name, l.Email, l.Status)
}

// LinkCRM records where the lead is in the CRM.
func (r *Repo) LinkCRM(ctx context.Context, s Scope, id uuid.UUID, target, crmID string) error {
	return r.one(ctx, "link lead", `UPDATE receptionist_leads SET crm_target=$4, crm_lead_id=$5
		WHERE org_id=$1 AND business_id=$2 AND id=$3`, s.OrgID, s.BusinessID, id, target, crmID)
}

// DeleteLead removes a person: the lead, their calls and all that hangs off
// them. The minutes stay counted.
func (r *Repo) DeleteLead(ctx context.Context, s Scope, id uuid.UUID) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return wrap("delete lead", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, deleteCalls(`c.org_id=$1 AND c.business_id=$2 AND c.lead_id=$3`), s.OrgID, s.BusinessID, id); err != nil {
		return wrap("delete lead's calls", err)
	}
	tag, err := tx.Exec(ctx, `DELETE FROM receptionist_leads WHERE org_id=$1 AND business_id=$2 AND id=$3`, s.OrgID, s.BusinessID, id)
	if err != nil {
		return wrap("delete lead", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrap("delete lead", tx.Commit(ctx))
}

// ─── Deliveries ─────────────────────────────────────────────────────────────

const deliveryCols = `id, org_id, business_id, call_id, kind, channel_id, status, attempts, next_at, last_error, created_at, done_at`

func scanDelivery(row pgx.Row) (*Delivery, error) {
	var d Delivery
	err := row.Scan(&d.ID, &d.Scope.OrgID, &d.Scope.BusinessID, &d.CallID, &d.Kind, &d.ChannelID, &d.Status, &d.Attempts,
		&d.NextAt, &d.LastError, &d.CreatedAt, &d.DoneAt)
	if err != nil {
		return nil, wrap("delivery", err)
	}
	return &d, nil
}

func (r *Repo) ListDeliveries(ctx context.Context, s Scope, callID uuid.UUID) ([]Delivery, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+deliveryCols+` FROM receptionist_deliveries
		WHERE org_id=$1 AND business_id=$2 AND call_id=$3 ORDER BY created_at, kind`, s.OrgID, s.BusinessID, callID)
	return collect(rows, err, scanDelivery)
}

// QueueCRM sends a lead's calls to the CRM: those never sent, and those that
// failed, from the start of their retries. Calls already there are left alone.
func (r *Repo) QueueCRM(ctx context.Context, s Scope, leadID uuid.UUID) (int, error) {
	tag, err := r.pool.Exec(ctx, `INSERT INTO receptionist_deliveries (org_id, business_id, call_id, kind, created_at)
		SELECT c.org_id, c.business_id, c.id, 'crm', c.started_at FROM receptionist_calls c
		WHERE c.org_id=$1 AND c.business_id=$2 AND c.lead_id=$3
			AND EXISTS (SELECT 1 FROM receptionist_messages m WHERE m.call_id=c.id)
		ON CONFLICT (call_id, kind, channel_id) DO UPDATE SET status='pending', attempts=0, next_at=NOW(), last_error=''
		WHERE receptionist_deliveries.status='failed'`, s.OrgID, s.BusinessID, leadID)
	return int(tag.RowsAffected()), wrap("queue crm", err)
}

// ClaimDelivery takes the next thing that is due, or nil. It is leased, so a
// server that dies halfway leaves it to be taken again. A workspace has one
// CRM delivery under way at a time: two calls from one new number, to two
// businesses that share a CRM, must not both find it missing and both add it.
func (r *Repo) ClaimDelivery(ctx context.Context, orgs []uuid.UUID, kind string, lease time.Duration) (*Delivery, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, wrap("claim", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('receptionist_deliveries'))`); err != nil {
		return nil, wrap("claim", err)
	}
	d, err := scanDelivery(tx.QueryRow(ctx, `UPDATE receptionist_deliveries SET attempts=attempts+1, leased_until=NOW()+make_interval(secs => $2)
		WHERE id=(SELECT d.id FROM receptionist_deliveries d
			WHERE d.org_id=ANY($1) AND d.kind=$3 AND d.status='pending' AND d.next_at<=NOW() AND (d.leased_until IS NULL OR d.leased_until<NOW())
				AND (d.kind<>'crm' OR NOT EXISTS (SELECT 1 FROM receptionist_deliveries o
					WHERE o.org_id=d.org_id AND o.kind='crm' AND o.status='pending' AND o.leased_until>NOW()))
			ORDER BY d.next_at, d.created_at LIMIT 1)
		RETURNING `+deliveryCols, orgs, lease.Seconds(), kind))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return d, wrap("claim", tx.Commit(ctx))
}

// FinishDelivery records how an attempt went and ends its lease.
func (r *Repo) FinishDelivery(ctx context.Context, d *Delivery) error {
	_, err := r.pool.Exec(ctx, `UPDATE receptionist_deliveries SET status=$2::text, next_at=$3, last_error=$4, leased_until=NULL,
		done_at=CASE WHEN $2::text='done' THEN NOW() END WHERE id=$1`, d.ID, d.Status, d.NextAt, d.LastError)
	return wrap("finish delivery", err)
}

// ─── Deletion ───────────────────────────────────────────────────────────────

const deleteBatch = 500

// deleteCalls removes calls with their transcript, messages and deliveries,
// and adds their minutes to the month's count in the same statement.
func deleteCalls(where string) string {
	return `WITH gone AS (DELETE FROM receptionist_calls c WHERE ` + where + `
		RETURNING c.org_id, c.business_id, date_trunc('month', c.started_at AT TIME ZONE 'UTC')::date AS month, c.duration_seconds)
	INSERT INTO receptionist_minutes (org_id, business_id, month, calls, seconds)
		SELECT org_id, business_id, month, COUNT(*), SUM(duration_seconds) FROM gone GROUP BY 1,2,3
	ON CONFLICT (org_id, business_id, month) DO UPDATE SET
		calls=receptionist_minutes.calls+EXCLUDED.calls, seconds=receptionist_minutes.seconds+EXCLUDED.seconds`
}

// DeleteCall removes one finished call.
func (r *Repo) DeleteCall(ctx context.Context, s Scope, id uuid.UUID) error {
	return r.one(ctx, "delete call", deleteCalls(`c.org_id=$1 AND c.business_id=$2 AND c.id=$3 AND c.status='ended'`), s.OrgID, s.BusinessID, id)
}

// DeleteOldTranscripts removes the words of calls older than their business
// keeps them: the turns, the questions quoted from them, and any working
// state. It covers every workspace, switched on or not.
func (r *Repo) DeleteOldTranscripts(ctx context.Context) (int, error) {
	total := 0
	for {
		tag, err := r.pool.Exec(ctx, `WITH old AS (
				SELECT c.id FROM receptionist_calls c JOIN receptionist_businesses b ON b.org_id=c.org_id AND b.id=c.business_id
				WHERE c.transcript_deleted_at IS NULL AND c.started_at < NOW()-make_interval(days => b.transcript_days) LIMIT $1),
			words AS (DELETE FROM receptionist_turns t USING old WHERE t.call_id=old.id)
			UPDATE receptionist_calls c SET transcript_deleted_at=NOW(), questions='[]', state='{}' FROM old WHERE c.id=old.id`, deleteBatch)
		if err != nil {
			return total, wrap("delete transcripts", err)
		}
		total += int(tag.RowsAffected())
		if tag.RowsAffected() < deleteBatch {
			return total, nil
		}
	}
}

// DeleteOldCalls removes call records older than their business keeps them.
func (r *Repo) DeleteOldCalls(ctx context.Context) (int, error) {
	const old = `SELECT c.id FROM receptionist_calls c JOIN receptionist_businesses b ON b.org_id=c.org_id AND b.id=c.business_id
		WHERE c.started_at < NOW()-make_interval(days => b.call_days)`
	total := 0
	for {
		rows, err := r.pool.Query(ctx, old+` LIMIT $1`, deleteBatch)
		ids, err := collect(rows, err, func(row pgx.Row) (*uuid.UUID, error) {
			var id uuid.UUID
			return &id, row.Scan(&id)
		})
		if err != nil || len(ids) == 0 {
			return total, err
		}
		if _, err := r.pool.Exec(ctx, deleteCalls(`c.id=ANY($1)`), ids); err != nil {
			return total, wrap("delete calls", err)
		}
		total += len(ids)
	}
}

// DeleteOldLeads removes leads whose last call has gone.
func (r *Repo) DeleteOldLeads(ctx context.Context) (int, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM receptionist_leads l USING receptionist_businesses b
		WHERE b.org_id=l.org_id AND b.id=l.business_id AND l.last_at < NOW()-make_interval(days => b.call_days)
			AND NOT EXISTS (SELECT 1 FROM receptionist_calls c WHERE c.lead_id=l.id)`)
	return int(tag.RowsAffected()), wrap("delete leads", err)
}

// DeleteOldGuestNames takes the names customers gave on a business's link out
// of the internet phone's history once the business no longer keeps its calls,
// or is gone. That there was a call, and how it ended, stays.
func (r *Repo) DeleteOldGuestNames(ctx context.Context) (int, error) {
	tag, err := r.pool.Exec(ctx, `UPDATE phone_calls c SET guest_name='' WHERE c.guest_name<>'' AND NOT EXISTS (
		SELECT 1 FROM receptionist_businesses b WHERE b.id=c.business_id AND c.started_at >= NOW()-make_interval(days => b.call_days))`)
	return int(tag.RowsAffected()), wrap("delete guest names", err)
}
