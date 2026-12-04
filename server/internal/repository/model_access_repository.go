package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jobshout/server/internal/entitlement"
	"github.com/jobshout/server/internal/secretbox"
)

// ProviderAccessView is one provider account as the org sees it: its mode
// and its saved key, of which only the last four characters ever leave here.
type ProviderAccessView struct {
	Provider      string     `json:"provider"`
	AccessMode    string     `json:"access_mode"`
	HasKey        bool       `json:"has_key"`
	KeyLast4      string     `json:"key_last4,omitempty"`
	KeyStatus     string     `json:"key_status,omitempty"`
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
}

// SubscriptionRecord is an org_subscriptions row.
type SubscriptionRecord struct {
	OrgID                uuid.UUID  `json:"org_id"`
	PlanCode             string     `json:"plan_code"`
	Status               string     `json:"status"`
	CurrentPeriodEnd     *time.Time `json:"current_period_end,omitempty"`
	Source               string     `json:"source"`
	StripeCustomerID     string     `json:"-"`
	StripeSubscriptionID string     `json:"-"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

// ModelAccessRepository stores plans, rules, subscriptions, access modes and
// org-owned provider keys.
type ModelAccessRepository struct {
	pool *pgxpool.Pool
	box  *secretbox.Box
}

// NewModelAccessRepository seals org keys with box (nil = plaintext, as the
// provider-config repository does without SECRETS_ENCRYPTION_KEY).
func NewModelAccessRepository(pool *pgxpool.Pool, box *secretbox.Box) *ModelAccessRepository {
	return &ModelAccessRepository{pool: pool, box: box}
}

// ─── entitlement.Store ──────────────────────────────────────────────────────

func (r *ModelAccessRepository) Rules(ctx context.Context) ([]entitlement.Rule, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id::text, kind, provider, model, access_type, COALESCE(required_plan, '')
		FROM model_access_rules ORDER BY kind, provider, model`)
	if err != nil {
		return nil, fmt.Errorf("model_access_repo: rules: %w", err)
	}
	defer rows.Close()
	var out []entitlement.Rule
	for rows.Next() {
		var ru entitlement.Rule
		var kind string
		if err := rows.Scan(&ru.ID, &kind, &ru.Provider, &ru.Model, &ru.AccessType, &ru.RequiredPlan); err != nil {
			return nil, fmt.Errorf("model_access_repo: scan rule: %w", err)
		}
		ru.Kind = entitlement.Kind(kind)
		out = append(out, ru)
	}
	return out, rows.Err()
}

func (r *ModelAccessRepository) Plans(ctx context.Context) ([]entitlement.Plan, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT code, name, rank, description FROM plans WHERE is_active ORDER BY rank, code`)
	if err != nil {
		return nil, fmt.Errorf("model_access_repo: plans: %w", err)
	}
	defer rows.Close()
	var out []entitlement.Plan
	for rows.Next() {
		var p entitlement.Plan
		if err := rows.Scan(&p.Code, &p.Name, &p.Rank, &p.Description); err != nil {
			return nil, fmt.Errorf("model_access_repo: scan plan: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *ModelAccessRepository) OrgState(ctx context.Context, orgID uuid.UUID, adminEmails []string) (entitlement.OrgState, error) {
	st := entitlement.OrgState{Modes: map[string]string{}, Keys: map[string]entitlement.ProviderKey{}}

	sub, err := r.GetSubscription(ctx, orgID)
	if err != nil {
		return st, err
	}
	if sub != nil {
		st.Sub = &entitlement.Subscription{
			PlanCode: sub.PlanCode, Status: sub.Status, CurrentPeriodEnd: sub.CurrentPeriodEnd, Source: sub.Source,
		}
	}

	rows, err := r.pool.Query(ctx, `SELECT provider, access_mode FROM org_provider_access WHERE org_id = $1`, orgID)
	if err != nil {
		return st, fmt.Errorf("model_access_repo: modes: %w", err)
	}
	for rows.Next() {
		var p, m string
		if err := rows.Scan(&p, &m); err != nil {
			rows.Close()
			return st, err
		}
		st.Modes[p] = m
	}
	rows.Close()

	rows, err = r.pool.Query(ctx, `SELECT provider, api_key, key_status FROM org_provider_keys WHERE org_id = $1`, orgID)
	if err != nil {
		return st, fmt.Errorf("model_access_repo: keys: %w", err)
	}
	for rows.Next() {
		var p, k, s string
		if err := rows.Scan(&p, &k, &s); err != nil {
			rows.Close()
			return st, err
		}
		st.Keys[p] = entitlement.ProviderKey{APIKey: r.open(k), Status: s}
	}
	rows.Close()

	if len(adminEmails) > 0 {
		err = r.pool.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM users WHERE org_id = $1 AND lower(email) = ANY($2))`,
			orgID, adminEmails).Scan(&st.Internal)
		if err != nil {
			return st, fmt.Errorf("model_access_repo: internal org: %w", err)
		}
	}
	return st, nil
}

func (r *ModelAccessRepository) MarkKeyInvalid(ctx context.Context, orgID uuid.UUID, account, msg string) error {
	return r.SetKeyStatus(ctx, orgID, account, entitlement.KeyInvalid, msg)
}

// open decrypts a stored key; one that cannot be opened reads as empty, which
// Resolve treats as a missing key.
func (r *ModelAccessRepository) open(stored string) string {
	plain, err := r.box.Open(stored)
	if err != nil {
		return ""
	}
	return plain
}

// ─── Org view, modes and keys ───────────────────────────────────────────────

// ProviderAccess lists every account with the org's mode and key metadata.
func (r *ModelAccessRepository) ProviderAccess(ctx context.Context, orgID uuid.UUID) ([]ProviderAccessView, error) {
	byProvider := map[string]*ProviderAccessView{}
	out := make([]ProviderAccessView, len(entitlement.Accounts))
	for i, a := range entitlement.Accounts {
		out[i] = ProviderAccessView{Provider: a, AccessMode: entitlement.ModePlatform}
		byProvider[a] = &out[i]
	}
	rows, err := r.pool.Query(ctx, `SELECT provider, access_mode FROM org_provider_access WHERE org_id = $1`, orgID)
	if err != nil {
		return nil, fmt.Errorf("model_access_repo: modes: %w", err)
	}
	for rows.Next() {
		var p, m string
		if err := rows.Scan(&p, &m); err != nil {
			rows.Close()
			return nil, err
		}
		if v, ok := byProvider[p]; ok {
			v.AccessMode = m
		}
	}
	rows.Close()
	rows, err = r.pool.Query(ctx, `
		SELECT provider, last4, key_status, last_checked_at, last_error
		FROM org_provider_keys WHERE org_id = $1`, orgID)
	if err != nil {
		return nil, fmt.Errorf("model_access_repo: keys: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var p, last4, status, lastErr string
		var checked *time.Time
		if err := rows.Scan(&p, &last4, &status, &checked, &lastErr); err != nil {
			return nil, err
		}
		if v, ok := byProvider[p]; ok {
			v.HasKey, v.KeyLast4, v.KeyStatus, v.LastCheckedAt, v.LastError = true, last4, status, checked, lastErr
		}
	}
	return out, rows.Err()
}

// SetMode sets an org's access mode for one account. It never touches keys or
// the subscription.
func (r *ModelAccessRepository) SetMode(ctx context.Context, orgID uuid.UUID, account, mode string, by *uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO org_provider_access (org_id, provider, access_mode, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (org_id, provider) DO UPDATE
		SET access_mode = EXCLUDED.access_mode, updated_by = EXCLUDED.updated_by, updated_at = NOW()`,
		orgID, account, mode, by)
	if err != nil {
		return fmt.Errorf("model_access_repo: set mode: %w", err)
	}
	return nil
}

// SaveKey seals and stores an org's key for one account; its status resets to
// unchecked.
func (r *ModelAccessRepository) SaveKey(ctx context.Context, orgID uuid.UUID, account, key string, by *uuid.UUID) error {
	key = strings.TrimSpace(key)
	sealed, err := r.box.Seal(key)
	if err != nil {
		return fmt.Errorf("model_access_repo: seal key: %w", err)
	}
	_, err = r.pool.Exec(ctx, `
		INSERT INTO org_provider_keys (org_id, provider, api_key, last4, key_status, last_checked_at, last_error, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, 'unchecked', NULL, '', $5, NOW())
		ON CONFLICT (org_id, provider) DO UPDATE
		SET api_key = EXCLUDED.api_key, last4 = EXCLUDED.last4, key_status = 'unchecked',
		    last_checked_at = NULL, last_error = '', updated_by = EXCLUDED.updated_by, updated_at = NOW()`,
		orgID, account, sealed, entitlement.Last4(key), by)
	if err != nil {
		return fmt.Errorf("model_access_repo: save key: %w", err)
	}
	return nil
}

// DeleteKey removes an org's key for one account. The access mode stays as
// chosen, so an own_key provider becomes locked until a key is added.
func (r *ModelAccessRepository) DeleteKey(ctx context.Context, orgID uuid.UUID, account string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM org_provider_keys WHERE org_id = $1 AND provider = $2`, orgID, account)
	if err != nil {
		return fmt.Errorf("model_access_repo: delete key: %w", err)
	}
	return nil
}

// GetKey returns an org's opened key for one account; "" when none.
func (r *ModelAccessRepository) GetKey(ctx context.Context, orgID uuid.UUID, account string) (string, error) {
	var k string
	err := r.pool.QueryRow(ctx, `SELECT api_key FROM org_provider_keys WHERE org_id = $1 AND provider = $2`,
		orgID, account).Scan(&k)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("model_access_repo: get key: %w", err)
	}
	return r.open(k), nil
}

// SetKeyStatus records the outcome of a key test or a provider auth error.
func (r *ModelAccessRepository) SetKeyStatus(ctx context.Context, orgID uuid.UUID, account, status, msg string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE org_provider_keys SET key_status = $3, last_error = $4, last_checked_at = NOW()
		WHERE org_id = $1 AND provider = $2`, orgID, account, status, msg)
	if err != nil {
		return fmt.Errorf("model_access_repo: key status: %w", err)
	}
	return nil
}

// ─── Subscriptions ──────────────────────────────────────────────────────────

const subscriptionCols = `org_id, COALESCE(plan_code, ''), status, current_period_end, source,
	COALESCE(stripe_customer_id, ''), COALESCE(stripe_subscription_id, ''), updated_at`

func scanSubscription(row pgx.Row) (*SubscriptionRecord, error) {
	var s SubscriptionRecord
	err := row.Scan(&s.OrgID, &s.PlanCode, &s.Status, &s.CurrentPeriodEnd, &s.Source,
		&s.StripeCustomerID, &s.StripeSubscriptionID, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("model_access_repo: subscription: %w", err)
	}
	return &s, nil
}

// GetSubscription returns the org's subscription, nil when it has none.
func (r *ModelAccessRepository) GetSubscription(ctx context.Context, orgID uuid.UUID) (*SubscriptionRecord, error) {
	return scanSubscription(r.pool.QueryRow(ctx,
		`SELECT `+subscriptionCols+` FROM org_subscriptions WHERE org_id = $1`, orgID))
}

// FindSubscriptionByStripe finds the org a Stripe subscription belongs to.
func (r *ModelAccessRepository) FindSubscriptionByStripe(ctx context.Context, stripeSubID string) (*SubscriptionRecord, error) {
	return scanSubscription(r.pool.QueryRow(ctx,
		`SELECT `+subscriptionCols+` FROM org_subscriptions WHERE stripe_subscription_id = $1`, stripeSubID))
}

// UpsertSubscription writes the org's subscription. Stripe ids are kept when
// the new record leaves them empty (an admin change does not unlink Stripe).
func (r *ModelAccessRepository) UpsertSubscription(ctx context.Context, s SubscriptionRecord) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO org_subscriptions (org_id, plan_code, status, current_period_end, source,
		    stripe_customer_id, stripe_subscription_id, updated_at)
		VALUES ($1, NULLIF($2, ''), $3, $4, $5, NULLIF($6, ''), NULLIF($7, ''), NOW())
		ON CONFLICT (org_id) DO UPDATE SET
		    plan_code = EXCLUDED.plan_code, status = EXCLUDED.status,
		    current_period_end = EXCLUDED.current_period_end, source = EXCLUDED.source,
		    stripe_customer_id = COALESCE(EXCLUDED.stripe_customer_id, org_subscriptions.stripe_customer_id),
		    stripe_subscription_id = COALESCE(EXCLUDED.stripe_subscription_id, org_subscriptions.stripe_subscription_id),
		    updated_at = NOW()`,
		s.OrgID, s.PlanCode, s.Status, s.CurrentPeriodEnd, s.Source, s.StripeCustomerID, s.StripeSubscriptionID)
	if err != nil {
		return fmt.Errorf("model_access_repo: upsert subscription: %w", err)
	}
	return nil
}

// RecordStripeEvent stores a webhook event id; false when it was seen before.
func (r *ModelAccessRepository) RecordStripeEvent(ctx context.Context, id, typ string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		INSERT INTO stripe_webhook_events (event_id, type) VALUES ($1, $2) ON CONFLICT DO NOTHING`, id, typ)
	if err != nil {
		return false, fmt.Errorf("model_access_repo: stripe event: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ForgetStripeEvent removes a recorded event whose processing failed, so
// Stripe's retry is applied.
func (r *ModelAccessRepository) ForgetStripeEvent(ctx context.Context, id string) {
	_, _ = r.pool.Exec(ctx, `DELETE FROM stripe_webhook_events WHERE event_id = $1`, id)
}

// ─── Rules (platform admin) ─────────────────────────────────────────────────

// UpsertRule creates or replaces the rule for kind/provider/model.
func (r *ModelAccessRepository) UpsertRule(ctx context.Context, ru entitlement.Rule, by *uuid.UUID) (string, error) {
	var id string
	err := r.pool.QueryRow(ctx, `
		INSERT INTO model_access_rules (kind, provider, model, access_type, required_plan, updated_by, updated_at)
		VALUES ($1, lower($2), $3, $4, NULLIF($5, ''), $6, NOW())
		ON CONFLICT (kind, provider, model) DO UPDATE SET
		    access_type = EXCLUDED.access_type, required_plan = EXCLUDED.required_plan,
		    updated_by = EXCLUDED.updated_by, updated_at = NOW()
		RETURNING id::text`,
		string(ru.Kind), ru.Provider, ru.Model, ru.AccessType, ru.RequiredPlan, by).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("model_access_repo: upsert rule: %w", err)
	}
	return id, nil
}

// DeleteRule removes a rule; the models it covered fall to the next rule.
func (r *ModelAccessRepository) DeleteRule(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM model_access_rules WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("model_access_repo: delete rule: %w", err)
	}
	return nil
}

// OrgEmail is an email of a user in the org, for Stripe's checkout form.
func (r *ModelAccessRepository) UserEmail(ctx context.Context, userID uuid.UUID) string {
	var e string
	_ = r.pool.QueryRow(ctx, `SELECT email FROM users WHERE id = $1`, userID).Scan(&e)
	return e
}

// PlanLimits are the monthly allowances per plan (entitlement.LimitStore).
func (r *ModelAccessRepository) PlanLimits(ctx context.Context) ([]entitlement.Limit, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id::text, plan_code, kind, provider, model, monthly_limit
		FROM plan_limits ORDER BY plan_code, kind, provider, model`)
	if err != nil {
		return nil, fmt.Errorf("model_access_repo: plan limits: %w", err)
	}
	defer rows.Close()
	var out []entitlement.Limit
	for rows.Next() {
		var l entitlement.Limit
		var kind string
		if err := rows.Scan(&l.ID, &l.PlanCode, &kind, &l.Provider, &l.Model, &l.MonthlyLimit); err != nil {
			return nil, fmt.Errorf("model_access_repo: scan plan limit: %w", err)
		}
		l.Kind = entitlement.Kind(kind)
		out = append(out, l)
	}
	return out, rows.Err()
}

// CountUsage counts the org's successful calls on JobShout's key since since:
// text from usage_records, images from generated_images.
func (r *ModelAccessRepository) CountUsage(ctx context.Context, orgID uuid.UUID, kind entitlement.Kind, provider, modelLike string, since time.Time) (int, error) {
	q := `SELECT COUNT(*) FROM usage_records
		WHERE org_id = $1 AND key_source = 'platform' AND NOT is_error AND created_at >= $2
		  AND ($3 = '' OR provider = $3) AND ($4 = '' OR lower(model) LIKE lower($4))`
	if kind == entitlement.KindImage {
		q = `SELECT COUNT(*) FROM generated_images
		WHERE org_id = $1 AND key_source = 'platform' AND created_at >= $2
		  AND ($3 = '' OR provider = $3) AND ($4 = '' OR lower(model) LIKE lower($4))`
	}
	var n int
	if err := r.pool.QueryRow(ctx, q, orgID, since, provider, modelLike).Scan(&n); err != nil {
		return 0, fmt.Errorf("model_access_repo: count usage: %w", err)
	}
	return n, nil
}
