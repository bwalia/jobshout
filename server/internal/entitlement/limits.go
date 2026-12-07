package entitlement

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// ReasonPlanLimitReached: the org's plan includes the model, but this
// month's use of it on JobShout's key is used up.
const ReasonPlanLimitReached = "PLAN_LIMIT_REACHED"

// Limit is a plan's monthly allowance for a scope of models on JobShout's
// key: one model, a pattern (*opus*) or every model of a provider ("*"), or
// every provider of a kind (Provider "*"). Calls count, not tokens.
type Limit struct {
	ID           string `json:"id"`
	PlanCode     string `json:"plan_code"`
	Kind         Kind   `json:"kind"`
	Provider     string `json:"provider"`
	Model        string `json:"model"`
	MonthlyLimit int    `json:"monthly_limit"`
}

// LimitStore is a Store that also knows plan limits and usage. A Store
// without it means no limits.
type LimitStore interface {
	PlanLimits(ctx context.Context) ([]Limit, error)
	// CountUsage counts the org's successful calls on JobShout's key since
	// since, in the scope: provider "" = every provider, modelLike "" = every
	// model (a SQL LIKE pattern otherwise).
	CountUsage(ctx context.Context, orgID uuid.UUID, kind Kind, provider, modelLike string, since time.Time) (int, error)
}

// MatchLimit is the plan's limit for a model: the most specific scope wins
// (provider before "*", then exact model, longest pattern, "*").
func MatchLimit(limits []Limit, plan string, kind Kind, provider, model string) *Limit {
	provider = strings.ToLower(strings.TrimSpace(provider))
	model = strings.ToLower(strings.TrimSpace(model))
	var best *Limit
	bestScore := -1
	for i := range limits {
		l := &limits[i]
		if l.PlanCode != plan || l.Kind != kind {
			continue
		}
		score := 0
		switch lp := strings.ToLower(strings.TrimSpace(l.Provider)); lp {
		case provider:
			score = 1000
		case "*", "":
		default:
			continue
		}
		pat := strings.ToLower(strings.TrimSpace(l.Model))
		switch {
		case pat == "*" || pat == "":
		case pat == model:
			score += 500
		default:
			ok, _ := path.Match(pat, model)
			if !ok || model == "" {
				continue
			}
			score += 1 + len(pat)
		}
		if score > bestScore {
			best, bestScore = l, score
		}
	}
	return best
}

// MonthStart and NextMonth bound the calendar month (UTC) limits count in.
func MonthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func NextMonth(t time.Time) time.Time { return MonthStart(t).AddDate(0, 1, 0) }

// likeOf turns a limit's model pattern into a SQL LIKE pattern ("" = all).
func likeOf(pat string) string {
	pat = strings.TrimSpace(pat)
	if pat == "" || pat == "*" {
		return ""
	}
	r := strings.NewReplacer("%", `\%`, "_", `\_`, "*", "%", "?", "_")
	return r.Replace(pat)
}

// applyLimit adds the plan's monthly allowance to a decision that runs on
// JobShout's key under a subscription, and turns it into PLAN_LIMIT_REACHED
// when the allowance is used up. Internal orgs and own keys have no limit. A
// count that cannot be read lets the call through: the limit is a fair-use
// cap, not access control.
func (s *Service) applyLimit(ctx context.Context, orgID uuid.UUID, st OrgState, kind Kind, provider, model string, d Decision) Decision {
	ls, ok := s.store.(LimitStore)
	if ok && !d.Allowed && d.Reason == ReasonSubscriptionRequired && !st.Internal && !subscribed(st, s.now()) {
		return s.applyFreeAllowance(ctx, ls, orgID, kind, provider, model, d)
	}
	if !ok || !d.Allowed || d.KeySource != KeyPlatform || d.AccessType != AccessSubscription || d.Bypassed || st.Internal ||
		st.Sub == nil || !st.Sub.Active(s.now()) {
		return d
	}
	limits, err := s.limits(ctx, ls)
	if err != nil {
		s.logger.Warn("entitlement: plan limits unavailable", zap.Error(err))
		return d
	}
	l := MatchLimit(limits, st.Sub.PlanCode, kind, provider, model)
	if l == nil || l.MonthlyLimit <= 0 {
		return d
	}
	used, err := s.used(ctx, ls, orgID, l)
	if err != nil {
		s.logger.Warn("entitlement: usage count unavailable", zap.String("org_id", orgID.String()), zap.Error(err))
		return d
	}
	reset := NextMonth(s.now())
	d.Limit, d.Used, d.ResetAt = l.MonthlyLimit, used, &reset
	if used >= l.MonthlyLimit {
		d.Allowed, d.KeySource = false, ""
		d.Reason = ReasonPlanLimitReached
		d.Message = fmt.Sprintf("This month's use of this model in your plan is used up. It resets on %s.", reset.Format("2 January"))
	}
	return d
}

// PlanFree holds the monthly free allowance of an org without a
// subscription. It is never sold (inactive in plans).
const PlanFree = "free"

func subscribed(st OrgState, now time.Time) bool {
	return st.Sub != nil && st.Sub.Active(now)
}

// applyFreeAllowance lets an org without a subscription use a model its
// plan-less allowance covers (JobShout's self-hosted models) until this
// month's allowance is used up. Other models stay refused.
func (s *Service) applyFreeAllowance(ctx context.Context, ls LimitStore, orgID uuid.UUID, kind Kind, provider, model string, d Decision) Decision {
	limits, err := s.limits(ctx, ls)
	if err != nil {
		s.logger.Warn("entitlement: plan limits unavailable", zap.Error(err))
		return d
	}
	l := MatchLimit(limits, PlanFree, kind, provider, model)
	if l == nil || l.MonthlyLimit <= 0 {
		return d
	}
	used, err := s.used(ctx, ls, orgID, l)
	if err != nil {
		s.logger.Warn("entitlement: usage count unavailable", zap.String("org_id", orgID.String()), zap.Error(err))
		return d
	}
	reset := NextMonth(s.now())
	d.Limit, d.Used, d.ResetAt = l.MonthlyLimit, used, &reset
	if used >= l.MonthlyLimit {
		d.Message = fmt.Sprintf("This month's free use of JobShout's own models is used up. Subscribe to keep going, or wait until %s.", reset.Format("2 January"))
		return d
	}
	d.Allowed, d.KeySource, d.FreeAllowance = true, KeyPlatform, true
	d.Reason, d.Message = "", ""
	return d
}

func (s *Service) limits(ctx context.Context, ls LimitStore) ([]Limit, error) {
	s.mu.Lock()
	if s.planLimits != nil && s.now().Sub(s.limitsAt) < s.ttl {
		l := s.planLimits
		s.mu.Unlock()
		return l, nil
	}
	s.mu.Unlock()
	l, err := ls.PlanLimits(ctx)
	if err != nil {
		return nil, err
	}
	if l == nil {
		l = []Limit{}
	}
	s.mu.Lock()
	s.planLimits, s.limitsAt = l, s.now()
	s.mu.Unlock()
	return l, nil
}

func (s *Service) used(ctx context.Context, ls LimitStore, orgID uuid.UUID, l *Limit) (int, error) {
	key := orgID.String() + "|" + l.ID + "|" + string(l.Kind) + "|" + l.Provider + "|" + l.Model
	s.mu.Lock()
	if c, ok := s.usage[key]; ok && s.now().Sub(c.at) < s.ttl {
		s.mu.Unlock()
		return c.n, nil
	}
	s.mu.Unlock()
	provider := l.Provider
	if provider == "*" {
		provider = ""
	}
	n, err := ls.CountUsage(ctx, orgID, l.Kind, provider, likeOf(l.Model), MonthStart(s.now()))
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	s.usage[key] = cachedCount{n: n, at: s.now()}
	s.mu.Unlock()
	return n, nil
}

type cachedCount struct {
	n  int
	at time.Time
}

// PlanLimits are the configured limits, for the admin page.
func (s *Service) PlanLimits(ctx context.Context) []Limit {
	ls, ok := s.store.(LimitStore)
	if !ok {
		return nil
	}
	l, err := s.limits(ctx, ls)
	if err != nil {
		return nil
	}
	return l
}

// Meter is one allowance of the org's plan and this month's use of it.
type Meter struct {
	Kind     Kind      `json:"kind"`
	Provider string    `json:"provider"`
	Model    string    `json:"model"`
	Limit    int       `json:"limit"`
	Used     int       `json:"used"`
	ResetAt  time.Time `json:"reset_at"`
}

// Usage is the org's plan allowances with this month's use on JobShout's
// key; without a subscription, the free allowance. Empty for an internal org
// or no limits.
func (s *Service) Usage(ctx context.Context, orgID uuid.UUID) ([]Meter, error) {
	ls, ok := s.store.(LimitStore)
	if !ok || orgID == uuid.Nil {
		return []Meter{}, nil
	}
	st, err := s.org(ctx, orgID)
	if err != nil {
		return nil, err
	}
	if st.Internal {
		return []Meter{}, nil
	}
	// Without a subscription, the meters are the free allowance.
	plan := PlanFree
	if subscribed(st, s.now()) {
		plan = st.Sub.PlanCode
	}
	limits, err := s.limits(ctx, ls)
	if err != nil {
		return nil, err
	}
	reset := NextMonth(s.now())
	out := []Meter{}
	for i := range limits {
		l := &limits[i]
		if l.PlanCode != plan || l.MonthlyLimit <= 0 {
			continue
		}
		used, err := s.used(ctx, ls, orgID, l)
		if err != nil {
			return nil, err
		}
		out = append(out, Meter{Kind: l.Kind, Provider: l.Provider, Model: l.Model,
			Limit: l.MonthlyLimit, Used: used, ResetAt: reset})
	}
	return out, nil
}
