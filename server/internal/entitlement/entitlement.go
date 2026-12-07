// Package entitlement decides whether an org may use a built-in model, and on
// whose key.
//
// A built-in model is either free or needs a JobShout subscription (rules in
// model_access_rules, by provider and model). Per provider account, each org
// chooses to use that subscription (platform_subscription, JobShout's key) or
// its own API key (own_key). Resolve applies the org's choice and nothing
// else: there is no fallback from one key source to the other in either
// direction.
package entitlement

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

// Kind is what a model produces.
type Kind string

const (
	KindText  Kind = "text"
	KindImage Kind = "image"
)

// Access modes an org picks per provider account.
const (
	ModePlatform = "platform_subscription"
	ModeOwnKey   = "own_key"
)

// Access types of a rule.
const (
	AccessFree         = "free"
	AccessSubscription = "subscription"
)

// KeySource says whose key paid for a call.
type KeySource string

const (
	KeyPlatform KeySource = "platform"
	KeyCustomer KeySource = "customer"
)

// Key statuses.
const (
	KeyUnchecked = "unchecked"
	KeyValid     = "valid"
	KeyInvalid   = "invalid"
)

// Reason codes for a denied call. They reach the client in error bodies.
const (
	ReasonSubscriptionRequired = "SUBSCRIPTION_REQUIRED"
	ReasonPlanUpgradeRequired  = "PLAN_UPGRADE_REQUIRED"
	ReasonOwnKeyMissing        = "OWN_KEY_MISSING"
	ReasonOwnKeyInvalid        = "OWN_KEY_INVALID"
)

// Subscription statuses.
const (
	SubNone     = "none"
	SubActive   = "active"
	SubTrialing = "trialing"
	SubPastDue  = "past_due"
	SubCanceled = "canceled"
)

// Accounts are the provider accounts an org can bring its own key for. One
// key covers that provider's text and image models.
var Accounts = []string{"claude", "openai", "gemini", "grok", "flux"}

// IsAccount reports whether p is a provider account that takes a key.
func IsAccount(p string) bool {
	for _, a := range Accounts {
		if a == p {
			return true
		}
	}
	return false
}

// AccountFor maps a provider name, as the routers use it, to the account whose
// key it runs on. Providers with no account (ollama, mflux) return "".
func AccountFor(kind Kind, provider string) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	if kind == KindImage && p == "claude-art" {
		return "claude"
	}
	if IsAccount(p) {
		return p
	}
	return ""
}

// Rule is one model_access_rules row.
type Rule struct {
	ID           string `json:"id"`
	Kind         Kind   `json:"kind"`
	Provider     string `json:"provider"`
	Model        string `json:"model"`
	AccessType   string `json:"access_type"`
	RequiredPlan string `json:"required_plan,omitempty"`
}

// Plan is one plans row.
type Plan struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Rank        int    `json:"rank"`
	Description string `json:"description"`
}

// Subscription is an org's JobShout subscription.
type Subscription struct {
	PlanCode         string     `json:"plan_code"`
	Status           string     `json:"status"`
	CurrentPeriodEnd *time.Time `json:"current_period_end,omitempty"`
	Source           string     `json:"source"`
}

// Active reports whether the subscription grants platform access at now.
// Active and trialing subscriptions do while their period lasts (or with no
// period end recorded); a past-due or canceled one keeps access until its
// period ends, then loses it.
func (s *Subscription) Active(now time.Time) bool {
	if s == nil {
		return false
	}
	inPeriod := s.CurrentPeriodEnd == nil || now.Before(*s.CurrentPeriodEnd)
	switch s.Status {
	case SubActive, SubTrialing:
		return inPeriod
	case SubPastDue, SubCanceled:
		return s.CurrentPeriodEnd != nil && now.Before(*s.CurrentPeriodEnd)
	}
	return false
}

// ProviderKey is an org's own key for one account, opened.
type ProviderKey struct {
	APIKey string
	Status string
}

// MatchRule returns the rule covering kind/provider/model: an exact model
// first, then the longest matching glob, then the provider's "*" rule. nil
// when no rule covers it (the model is free).
func MatchRule(rules []Rule, kind Kind, provider, model string) *Rule {
	provider = strings.ToLower(strings.TrimSpace(provider))
	model = strings.ToLower(strings.TrimSpace(model))
	var exact, glob, star *Rule
	for i := range rules {
		r := &rules[i]
		if r.Kind != kind || !strings.EqualFold(r.Provider, provider) {
			continue
		}
		pat := strings.ToLower(strings.TrimSpace(r.Model))
		switch {
		case pat == "*" || pat == "":
			star = r
		case pat == model:
			exact = r
		case strings.ContainsAny(pat, "*?[") && model != "":
			if ok, _ := path.Match(pat, model); ok && (glob == nil || len(pat) > len(glob.Model)) {
				glob = r
			}
		}
	}
	switch {
	case exact != nil:
		return exact
	case glob != nil:
		return glob
	}
	return star
}

// Input is everything Decide needs about one call.
type Input struct {
	Rule  *Rule
	Plans map[string]Plan
	// Mode is the org's access mode for the model's account ("" = platform).
	Mode string
	// Key is the org's own key for the account; nil when none is saved.
	Key *ProviderKey
	Sub *Subscription
	// Bypass marks a platform-admin / internal org: platform access without a
	// subscription. It does not override an own_key choice.
	Bypass bool
	Now    time.Time
}

// Decision is the outcome for one call.
type Decision struct {
	Allowed   bool      `json:"allowed"`
	KeySource KeySource `json:"key_source,omitempty"`
	// APIKey is the customer's key when KeySource is customer. Never
	// serialised.
	APIKey       string `json:"-"`
	Reason       string `json:"reason,omitempty"`
	Message      string `json:"message,omitempty"`
	AccessType   string `json:"access_type"`
	RequiredPlan string `json:"required_plan,omitempty"`
	// Bypassed is true when an internal org got in without a subscription.
	Bypassed bool `json:"bypassed,omitempty"`
	// AccessMode is the org's mode for the model's account: own_key or
	// platform_subscription.
	AccessMode string `json:"access_mode,omitempty"`
	// Internal is true for an internal (platform admin) org.
	Internal bool `json:"internal,omitempty"`
	// Limit, Used and ResetAt are this month's allowance for the model on
	// JobShout's key under the org's plan, when it has one.
	Limit   int        `json:"limit,omitempty"`
	Used    int        `json:"used,omitempty"`
	ResetAt *time.Time `json:"reset_at,omitempty"`
	// FreeAllowance is true when the call runs on the monthly free allowance
	// of an org without a subscription (JobShout's self-hosted models).
	FreeAllowance bool `json:"free_allowance,omitempty"`
}

// Decide applies the rules. It is pure, so every case is unit-tested.
func Decide(in Input) Decision {
	d := Decision{AccessType: AccessFree}
	if in.Rule != nil {
		d.AccessType = in.Rule.AccessType
		d.RequiredPlan = in.Rule.RequiredPlan
	}

	// The org chose its own key for this account: use it or nothing. The plan
	// requirement does not apply; the org pays the provider.
	if in.Mode == ModeOwnKey {
		switch {
		case in.Key == nil || strings.TrimSpace(in.Key.APIKey) == "":
			d.Reason = ReasonOwnKeyMissing
			d.Message = "This provider is set to use your own API key, but none is saved. Add a key or switch it to the JobShout subscription."
		case in.Key.Status == KeyInvalid:
			d.Reason = ReasonOwnKeyInvalid
			d.Message = "Your API key for this provider was rejected. Update the key or switch the provider to the JobShout subscription."
		default:
			d.Allowed, d.KeySource, d.APIKey = true, KeyCustomer, in.Key.APIKey
		}
		return d
	}

	if d.AccessType != AccessSubscription {
		d.Allowed, d.KeySource = true, KeyPlatform
		return d
	}
	if in.Bypass {
		d.Allowed, d.KeySource, d.Bypassed = true, KeyPlatform, true
		return d
	}
	if !in.Sub.Active(in.Now) {
		d.Reason = ReasonSubscriptionRequired
		d.Message = "This model is included in a JobShout subscription. Subscribe, or add your own API key for this provider."
		return d
	}
	if in.Rule.RequiredPlan != "" {
		need, ok := in.Plans[in.Rule.RequiredPlan]
		have := in.Plans[in.Sub.PlanCode]
		if ok && have.Rank < need.Rank {
			d.Reason = ReasonPlanUpgradeRequired
			d.Message = fmt.Sprintf("This model needs %s. Upgrade your plan, or add your own API key for this provider.", need.Name)
			return d
		}
	}
	d.Allowed, d.KeySource = true, KeyPlatform
	return d
}

// DeniedError is returned for a call the org may not make. Handlers turn it
// into a 402 (subscription) or 403 (own key) with the reason code.
type DeniedError struct {
	Provider, Model string
	Decision        Decision
}

func (e *DeniedError) Error() string {
	return fmt.Sprintf("model access denied (%s) for %s/%s: %s", e.Decision.Reason, e.Provider, e.Model, e.Decision.Message)
}

// AsDenied finds a DeniedError in err's chain.
func AsDenied(err error) (*DeniedError, bool) {
	var d *DeniedError
	if errors.As(err, &d) {
		return d, true
	}
	return nil, false
}

// HTTPStatus is the status a denied call returns: 402 when paying JobShout
// would fix it, 403 when the org's own key is the problem.
func (e *DeniedError) HTTPStatus() int {
	switch e.Decision.Reason {
	case ReasonSubscriptionRequired, ReasonPlanUpgradeRequired, ReasonPlanLimitReached:
		return 402
	}
	return 403
}

// IsAuthError reports whether a provider error means the key itself was
// rejected (as opposed to a model the account cannot use, a rate limit or an
// outage), so the key should be marked invalid.
func IsAuthError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, m := range []string{
		"status 401", "http 401", " 401 ", "(401)", "401 unauthorized",
		"invalid x-api-key", "invalid api key", "incorrect api key", "invalid_api_key",
		"api key not valid", "authentication_error", "permission_denied: api key",
	} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// Last4 is the part of a key the API may show.
func Last4(key string) string {
	key = strings.TrimSpace(key)
	if len(key) <= 4 {
		return ""
	}
	return key[len(key)-4:]
}
