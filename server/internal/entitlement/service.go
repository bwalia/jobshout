package entitlement

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Mode is how strictly decisions are applied (MODEL_ACCESS_ENFORCE).
type Mode string

// The mode governs the subscription check only. An org's own-key choice is
// strict in every mode: its key or nothing, never the platform's.
const (
	// ModeOff does not apply the subscription check.
	ModeOff Mode = "off"
	// ModeLog decides every call and logs the subscription denials, but lets
	// those calls run on the platform key.
	ModeLog Mode = "log"
	// ModeOn denies.
	ModeOn Mode = "on"
)

// ParseMode reads MODEL_ACCESS_ENFORCE; anything unknown is off.
func ParseMode(s string) Mode {
	switch Mode(strings.ToLower(strings.TrimSpace(s))) {
	case ModeLog:
		return ModeLog
	case ModeOn:
		return ModeOn
	}
	return ModeOff
}

// OrgState is what Resolve needs to know about one org.
type OrgState struct {
	Sub   *Subscription
	Modes map[string]string // account -> access mode
	Keys  map[string]ProviderKey
	// Internal is true when the org belongs to a platform admin: it gets
	// platform access without a subscription.
	Internal bool
}

// Store reads and writes access state. Keys come back opened.
type Store interface {
	Rules(ctx context.Context) ([]Rule, error)
	Plans(ctx context.Context) ([]Plan, error)
	OrgState(ctx context.Context, orgID uuid.UUID, adminEmails []string) (OrgState, error)
	MarkKeyInvalid(ctx context.Context, orgID uuid.UUID, account, msg string) error
}

// Service resolves access with short caches, so a model call costs no
// database round trip.
type Service struct {
	store       Store
	mode        Mode
	adminEmails []string
	logger      *zap.Logger
	// env names the environment in access logs (int, test, acc, prod).
	env string
	// user names the user a call is made for, from its context, for logs.
	user func(context.Context) string
	ttl  time.Duration
	now  func() time.Time

	mu       sync.Mutex
	rules    []Rule
	plans    map[string]Plan
	globalAt time.Time
	orgs     map[uuid.UUID]cachedOrg

	planLimits []Limit
	limitsAt   time.Time
	usage      map[string]cachedCount
}

type cachedOrg struct {
	state OrgState
	at    time.Time
}

// NewService builds a Service. adminEmails are the platform admins
// (PLATFORM_ADMIN_EMAILS): they and their orgs bypass the subscription check.
func NewService(store Store, mode Mode, adminEmails []string, logger *zap.Logger) *Service {
	if logger == nil {
		logger = zap.NewNop()
	}
	var emails []string
	for _, e := range adminEmails {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			emails = append(emails, e)
		}
	}
	return &Service{
		store: store, mode: mode, adminEmails: emails, logger: logger,
		ttl: 30 * time.Second, now: time.Now, orgs: map[uuid.UUID]cachedOrg{}, usage: map[string]cachedCount{},
	}
}

// WithLogContext sets what access logs name: the environment, and how to find
// the user a call is made for.
func (s *Service) WithLogContext(env string, user func(context.Context) string) *Service {
	s.env, s.user = env, user
	return s
}

// Mode is the enforcement mode.
func (s *Service) Mode() Mode {
	if s == nil {
		return ModeOff
	}
	return s.mode
}

// Enforcing reports whether denials block calls.
func (s *Service) Enforcing() bool { return s.Mode() == ModeOn }

// IsPlatformAdmin reports whether email is a platform admin.
func (s *Service) IsPlatformAdmin(email string) bool {
	if s == nil {
		return false
	}
	email = strings.ToLower(strings.TrimSpace(email))
	for _, e := range s.adminEmails {
		if e == email && email != "" {
			return true
		}
	}
	return false
}

// AdminEmails are the platform admins.
func (s *Service) AdminEmails() []string { return s.adminEmails }

// Invalidate drops cached state: one org's, or (uuid.Nil) the rules and plans.
func (s *Service) Invalidate(orgID uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if orgID == uuid.Nil {
		s.globalAt, s.limitsAt = time.Time{}, time.Time{}
		return
	}
	delete(s.orgs, orgID)
	for k := range s.usage {
		if strings.HasPrefix(k, orgID.String()+"|") {
			delete(s.usage, k)
		}
	}
}

func (s *Service) global(ctx context.Context) ([]Rule, map[string]Plan, error) {
	s.mu.Lock()
	if s.rules != nil && s.now().Sub(s.globalAt) < s.ttl {
		r, p := s.rules, s.plans
		s.mu.Unlock()
		return r, p, nil
	}
	s.mu.Unlock()
	rules, err := s.store.Rules(ctx)
	if err != nil {
		return nil, nil, err
	}
	plans, err := s.store.Plans(ctx)
	if err != nil {
		return nil, nil, err
	}
	pm := make(map[string]Plan, len(plans))
	for _, p := range plans {
		pm[p.Code] = p
	}
	if rules == nil {
		rules = []Rule{}
	}
	s.mu.Lock()
	s.rules, s.plans, s.globalAt = rules, pm, s.now()
	s.mu.Unlock()
	return rules, pm, nil
}

func (s *Service) org(ctx context.Context, orgID uuid.UUID) (OrgState, error) {
	s.mu.Lock()
	if c, ok := s.orgs[orgID]; ok && s.now().Sub(c.at) < s.ttl {
		s.mu.Unlock()
		return c.state, nil
	}
	s.mu.Unlock()
	st, err := s.store.OrgState(ctx, orgID, s.adminEmails)
	if err != nil {
		return OrgState{}, err
	}
	s.mu.Lock()
	s.orgs[orgID] = cachedOrg{state: st, at: s.now()}
	s.mu.Unlock()
	return st, nil
}

// Resolve decides one call. A call with no org is the server's own (health
// checks, discovery) and runs on the platform key. When access state cannot be
// read it returns an error: an org that chose its own key must not silently
// run on the platform's because the database blinked.
func (s *Service) Resolve(ctx context.Context, orgID uuid.UUID, kind Kind, provider, model string) (Decision, error) {
	allow := Decision{Allowed: true, KeySource: KeyPlatform, AccessType: AccessFree}
	if s == nil || orgID == uuid.Nil {
		return allow, nil
	}
	rules, plans, err := s.global(ctx)
	if err != nil {
		return Decision{}, fmt.Errorf("model access could not be checked: %w", err)
	}
	st, err := s.org(ctx, orgID)
	if err != nil {
		return Decision{}, fmt.Errorf("model access could not be checked: %w", err)
	}
	d := s.decide(rules, plans, st, kind, provider, model)
	return s.applyLimit(ctx, orgID, st, kind, provider, model, d), nil
}

func (s *Service) decide(rules []Rule, plans map[string]Plan, st OrgState, kind Kind, provider, model string) Decision {
	account := AccountFor(kind, provider)
	in := Input{
		Rule:   MatchRule(rules, kind, provider, model),
		Plans:  plans,
		Sub:    st.Sub,
		Bypass: st.Internal,
		Now:    s.now(),
	}
	if account != "" {
		in.Mode = st.Modes[account]
		if k, ok := st.Keys[account]; ok {
			in.Key = &k
		}
	}
	d := Decide(in)
	d.Internal = st.Internal
	d.AccessMode = ModePlatform
	if in.Mode == ModeOwnKey {
		d.AccessMode = ModeOwnKey
	}
	return d
}

// Check is Resolve for the UI: the decision for each item, without keys.
func (s *Service) Check(ctx context.Context, orgID uuid.UUID, items []CheckItem) []CheckResult {
	out := make([]CheckResult, 0, len(items))
	for _, it := range items {
		d := s.ResolveForDisplay(ctx, orgID, it.Kind, it.Provider, it.Model)
		d.APIKey = ""
		out = append(out, CheckResult{CheckItem: it, Account: AccountFor(it.Kind, it.Provider), Decision: d})
	}
	return out
}

// ResolveForDisplay is Resolve but decides even when enforcement is off, so
// the UI can show the lock state an org will have.
func (s *Service) ResolveForDisplay(ctx context.Context, orgID uuid.UUID, kind Kind, provider, model string) Decision {
	if s == nil || orgID == uuid.Nil {
		return Decision{Allowed: true, KeySource: KeyPlatform, AccessType: AccessFree}
	}
	rules, plans, err := s.global(ctx)
	if err != nil {
		return Decision{Allowed: true, KeySource: KeyPlatform, AccessType: AccessFree}
	}
	st, err := s.org(ctx, orgID)
	if err != nil {
		return Decision{Allowed: true, KeySource: KeyPlatform, AccessType: AccessFree}
	}
	return s.applyLimit(ctx, orgID, st, kind, provider, model, s.decide(rules, plans, st, kind, provider, model))
}

// CheckItem names a model to check.
type CheckItem struct {
	Kind     Kind   `json:"kind"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// CheckResult is a CheckItem's decision.
type CheckResult struct {
	CheckItem
	Account  string   `json:"account,omitempty"`
	Decision Decision `json:"decision"`
}

// Gate is Resolve plus the enforcement mode, and logs every call.
//
// An own-key denial (no key, rejected key) is returned as a *DeniedError in
// every mode: those calls never run on the platform key. A subscription
// denial is returned only in ModeOn; in ModeLog and ModeOff the call runs on
// the platform key with the reason kept on the decision.
func (s *Service) Gate(ctx context.Context, orgID uuid.UUID, kind Kind, provider, model string) (Decision, error) {
	d, err := s.Resolve(ctx, orgID, kind, provider, model)
	if err != nil {
		s.logger.Warn("entitlement: model access could not be checked; refusing",
			zap.String("env", s.envName()), zap.String("org_id", orgID.String()),
			zap.String("provider", provider), zap.String("model", model), zap.Error(err))
		return d, err
	}
	if !d.Allowed && (d.AccessMode == ModeOwnKey || s.Mode() == ModeOn) {
		s.logDecision(ctx, orgID, kind, provider, model, d, "denied")
		return d, &DeniedError{Provider: provider, Model: model, Decision: d}
	}
	if !d.Allowed {
		// A subscription denial while the check is only previewed.
		s.logDecision(ctx, orgID, kind, provider, model, d, "would deny")
		d = Decision{Allowed: true, KeySource: KeyPlatform, AccessType: d.AccessType,
			RequiredPlan: d.RequiredPlan, Reason: d.Reason, Internal: d.Internal, AccessMode: d.AccessMode}
		return d, nil
	}
	s.logDecision(ctx, orgID, kind, provider, model, d, "allowed")
	return d, nil
}

// logDecision writes one line per call: never the key.
func (s *Service) logDecision(ctx context.Context, orgID uuid.UUID, kind Kind, provider, model string, d Decision, outcome string) {
	user := ""
	if s.user != nil {
		user = s.user(ctx)
	}
	org := ""
	if orgID != uuid.Nil {
		org = orgID.String()
	}
	fields := []zap.Field{
		zap.String("env", s.envName()),
		zap.String("org_id", org),
		zap.String("user_id", user),
		zap.Bool("internal", d.Internal),
		zap.String("kind", string(kind)),
		zap.String("provider", provider),
		zap.String("model", model),
		zap.String("access_mode", d.AccessMode),
		zap.String("key_source", string(d.KeySource)),
		zap.String("outcome", outcome),
		zap.String("enforce", string(s.Mode())),
	}
	if d.Reason != "" {
		fields = append(fields, zap.String("reason", d.Reason))
	}
	s.logger.Info("entitlement: model access", fields...)
}

func (s *Service) envName() string {
	if s.env == "" {
		return "unknown"
	}
	return s.env
}

// PlatformFallbackOK reports whether a call that failed may be retried on
// provider's platform client for this org: not when the org chose its own key
// for that provider, and not when the subscription check would refuse it.
func (s *Service) PlatformFallbackOK(ctx context.Context, orgID uuid.UUID, kind Kind, provider string) bool {
	d, err := s.Resolve(ctx, orgID, kind, provider, "")
	if err != nil || d.AccessMode == ModeOwnKey || d.KeySource == KeyCustomer {
		return false
	}
	return d.Allowed || s.Mode() != ModeOn
}

// KeyFailed records that a provider rejected an org's own key, so later calls
// are denied with OWN_KEY_INVALID instead of failing at the provider.
func (s *Service) KeyFailed(ctx context.Context, orgID uuid.UUID, kind Kind, provider string, err error) {
	if s == nil || !IsAuthError(err) {
		return
	}
	account := AccountFor(kind, provider)
	if account == "" {
		return
	}
	msg := err.Error()
	if len(msg) > 300 {
		msg = msg[:300]
	}
	if e := s.store.MarkKeyInvalid(ctx, orgID, account, msg); e != nil {
		s.logger.Warn("entitlement: could not mark key invalid", zap.Error(e))
	}
	s.Invalidate(orgID)
}
