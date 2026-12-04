package entitlement

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

var (
	now   = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	later = now.Add(30 * 24 * time.Hour)
	ago   = now.Add(-time.Hour)

	testRules = []Rule{
		{Kind: KindText, Provider: "claude", Model: "*", AccessType: AccessSubscription, RequiredPlan: "pro"},
		{Kind: KindText, Provider: "claude", Model: "*opus*", AccessType: AccessSubscription, RequiredPlan: "pro_plus"},
		{Kind: KindText, Provider: "openai", Model: "*", AccessType: AccessSubscription, RequiredPlan: "pro"},
		{Kind: KindText, Provider: "gemini", Model: "*", AccessType: AccessSubscription, RequiredPlan: "pro"},
		{Kind: KindText, Provider: "ollama", Model: "*", AccessType: AccessFree},
		{Kind: KindImage, Provider: "claude-art", Model: "*", AccessType: AccessSubscription, RequiredPlan: "pro"},
		{Kind: KindImage, Provider: "gemini", Model: "*", AccessType: AccessSubscription, RequiredPlan: "pro"},
	}
	testPlans = []Plan{{Code: "pro", Name: "JobShout Pro", Rank: 10}, {Code: "pro_plus", Name: "JobShout Pro Plus", Rank: 20}}
)

type memStore struct {
	state   OrgState
	invalid map[string]string
}

func (m *memStore) Rules(context.Context) ([]Rule, error) { return testRules, nil }
func (m *memStore) Plans(context.Context) ([]Plan, error) { return testPlans, nil }
func (m *memStore) OrgState(context.Context, uuid.UUID, []string) (OrgState, error) {
	return m.state, nil
}
func (m *memStore) MarkKeyInvalid(_ context.Context, _ uuid.UUID, account, msg string) error {
	if m.invalid == nil {
		m.invalid = map[string]string{}
	}
	m.invalid[account] = msg
	k := m.state.Keys[account]
	k.Status = KeyInvalid
	m.state.Keys[account] = k
	return nil
}

func svc(st OrgState, mode Mode) (*Service, *memStore) {
	if st.Keys == nil {
		st.Keys = map[string]ProviderKey{}
	}
	if st.Modes == nil {
		st.Modes = map[string]string{}
	}
	m := &memStore{state: st}
	s := NewService(m, mode, []string{"Admin@Example.com"}, nil)
	s.now = func() time.Time { return now }
	return s, m
}

var org = uuid.New()

func TestResolve(t *testing.T) {
	pro := &Subscription{PlanCode: "pro", Status: SubActive, CurrentPeriodEnd: &later}
	cases := []struct {
		name     string
		st       OrgState
		kind     Kind
		provider string
		model    string
		allowed  bool
		source   KeySource
		reason   string
	}{
		{"free user, no key: blocked", OrgState{}, KindText, "claude", "claude-sonnet-5-5", false, "", ReasonSubscriptionRequired},
		{"free model needs nothing", OrgState{}, KindText, "ollama", "llama3", true, KeyPlatform, ""},
		{"model with no rule is free", OrgState{}, KindText, "mistral", "x", true, KeyPlatform, ""},
		{"subscribed: platform key", OrgState{Sub: pro}, KindText, "claude", "claude-sonnet-5-5", true, KeyPlatform, ""},
		{"lower plan, higher-plan model", OrgState{Sub: pro}, KindText, "claude", "claude-opus-5-5", false, "", ReasonPlanUpgradeRequired},
		{"higher-plan glob matches Bedrock ids", OrgState{Sub: pro}, KindText, "claude", "eu.anthropic.claude-opus-4-v1:0", false, "", ReasonPlanUpgradeRequired},
		{"pro plus gets opus", OrgState{Sub: &Subscription{PlanCode: "pro_plus", Status: SubActive}}, KindText, "claude", "claude-opus-5-5", true, KeyPlatform, ""},
		{"own key valid: customer key, plan ignored",
			OrgState{Modes: map[string]string{"claude": ModeOwnKey}, Keys: map[string]ProviderKey{"claude": {APIKey: "sk-ant-1234", Status: KeyValid}}},
			KindText, "claude", "claude-opus-5-5", true, KeyCustomer, ""},
		{"own key unchecked still used",
			OrgState{Modes: map[string]string{"openai": ModeOwnKey}, Keys: map[string]ProviderKey{"openai": {APIKey: "sk-1234", Status: KeyUnchecked}}},
			KindText, "openai", "gpt-5.4", true, KeyCustomer, ""},
		{"own key missing: blocked, no fallback even when subscribed",
			OrgState{Sub: pro, Modes: map[string]string{"claude": ModeOwnKey}},
			KindText, "claude", "claude-sonnet-5-5", false, "", ReasonOwnKeyMissing},
		{"own key invalid: blocked, no fallback",
			OrgState{Sub: pro, Modes: map[string]string{"claude": ModeOwnKey}, Keys: map[string]ProviderKey{"claude": {APIKey: "sk-ant-1234", Status: KeyInvalid}}},
			KindText, "claude", "claude-sonnet-5-5", false, "", ReasonOwnKeyInvalid},
		{"platform mode never uses a saved customer key",
			OrgState{Sub: pro, Keys: map[string]ProviderKey{"claude": {APIKey: "sk-ant-1234", Status: KeyValid}}},
			KindText, "claude", "claude-sonnet-5-5", true, KeyPlatform, ""},
		{"mixed: own openai key",
			OrgState{Modes: map[string]string{"openai": ModeOwnKey}, Keys: map[string]ProviderKey{"openai": {APIKey: "sk-1234"}}},
			KindText, "openai", "gpt-5.4", true, KeyCustomer, ""},
		{"mixed: claude still needs the subscription",
			OrgState{Modes: map[string]string{"openai": ModeOwnKey}, Keys: map[string]ProviderKey{"openai": {APIKey: "sk-1234"}}},
			KindText, "claude", "claude-sonnet-5-5", false, "", ReasonSubscriptionRequired},
		{"expired subscription: blocked",
			OrgState{Sub: &Subscription{PlanCode: "pro", Status: SubActive, CurrentPeriodEnd: &ago}},
			KindText, "gemini", "gemini-flash-latest", false, "", ReasonSubscriptionRequired},
		{"canceled keeps access to period end",
			OrgState{Sub: &Subscription{PlanCode: "pro", Status: SubCanceled, CurrentPeriodEnd: &later}},
			KindText, "gemini", "gemini-flash-latest", true, KeyPlatform, ""},
		{"canceled after period end: blocked",
			OrgState{Sub: &Subscription{PlanCode: "pro", Status: SubCanceled, CurrentPeriodEnd: &ago}},
			KindText, "gemini", "gemini-flash-latest", false, "", ReasonSubscriptionRequired},
		{"admin bypass", OrgState{Internal: true}, KindText, "claude", "claude-opus-5-5", true, KeyPlatform, ""},
		{"image: no subscription blocked", OrgState{}, KindImage, "gemini", "gemini-3-pro-image", false, "", ReasonSubscriptionRequired},
		{"image: claude-art runs on the claude key",
			OrgState{Modes: map[string]string{"claude": ModeOwnKey}, Keys: map[string]ProviderKey{"claude": {APIKey: "sk-ant-1234"}}},
			KindImage, "claude-art", "claude-sonnet-5-5", true, KeyCustomer, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := svc(tc.st, ModeOn)
			d, _ := s.Resolve(context.Background(), org, tc.kind, tc.provider, tc.model)
			if d.Allowed != tc.allowed || d.KeySource != tc.source || d.Reason != tc.reason {
				t.Fatalf("got allowed=%v source=%q reason=%q, want %v %q %q", d.Allowed, d.KeySource, d.Reason, tc.allowed, tc.source, tc.reason)
			}
			if d.KeySource == KeyCustomer && d.APIKey == "" {
				t.Fatal("customer decision without the key")
			}
			if d.KeySource == KeyPlatform && d.APIKey != "" {
				t.Fatal("platform decision carries a customer key")
			}
		})
	}
}

func TestGate_LogModeLetsDeniedCallsRunOnPlatform(t *testing.T) {
	s, _ := svc(OrgState{}, ModeLog)
	d, err := s.Gate(context.Background(), org, KindText, "claude", "claude-sonnet-5-5")
	if err != nil || !d.Allowed || d.KeySource != KeyPlatform || d.Reason != ReasonSubscriptionRequired {
		t.Fatalf("log mode: %+v %v", d, err)
	}
}

func TestGate_OnModeDenies(t *testing.T) {
	s, _ := svc(OrgState{}, ModeOn)
	_, err := s.Gate(context.Background(), org, KindText, "claude", "claude-sonnet-5-5")
	de, ok := AsDenied(err)
	if !ok || de.HTTPStatus() != 402 {
		t.Fatalf("err = %v", err)
	}
	s2, _ := svc(OrgState{Modes: map[string]string{"claude": ModeOwnKey}}, ModeOn)
	_, err = s2.Gate(context.Background(), org, KindText, "claude", "x")
	if de, ok := AsDenied(err); !ok || de.HTTPStatus() != 403 {
		t.Fatalf("own key missing should be 403: %v", err)
	}
}

func TestOffModeSkipsOnlyTheSubscriptionCheck(t *testing.T) {
	s, _ := svc(OrgState{}, ModeOff)
	if d, err := s.Gate(context.Background(), org, KindText, "claude", "claude-opus-5-5"); err != nil || !d.Allowed || d.KeySource != KeyPlatform {
		t.Fatalf("off mode should let a subscription denial run: %+v %v", d, err)
	}
	if d := s.ResolveForDisplay(context.Background(), org, KindText, "claude", "claude-opus-5-5"); d.Allowed {
		t.Fatal("display should still show the lock")
	}
}

func TestKeyFailed_MarksInvalidOnAuthErrorsOnly(t *testing.T) {
	st := OrgState{Modes: map[string]string{"claude": ModeOwnKey}, Keys: map[string]ProviderKey{"claude": {APIKey: "sk-ant-1234", Status: KeyValid}}}
	s, m := svc(st, ModeOn)
	s.KeyFailed(context.Background(), org, KindText, "claude", errors.New("claude: status 429: rate limited"))
	if len(m.invalid) != 0 {
		t.Fatal("rate limit marked the key invalid")
	}
	s.KeyFailed(context.Background(), org, KindText, "claude", errors.New("claude: status 401: invalid x-api-key"))
	if _, ok := m.invalid["claude"]; !ok {
		t.Fatal("auth error did not mark the key invalid")
	}
	if d, _ := s.Resolve(context.Background(), org, KindText, "claude", "x"); d.Reason != ReasonOwnKeyInvalid {
		t.Fatalf("after invalidation: %+v", d)
	}
}

func TestPlatformAdmin(t *testing.T) {
	s, _ := svc(OrgState{}, ModeOn)
	if !s.IsPlatformAdmin(" admin@example.COM ") || s.IsPlatformAdmin("") || s.IsPlatformAdmin("x@example.com") {
		t.Fatal("platform admin match")
	}
}

func TestDecisionNeverSerialisesKey(t *testing.T) {
	d := Decision{Allowed: true, KeySource: KeyCustomer, APIKey: "sk-secret-value"}
	b, _ := jsonMarshal(d)
	if contains(string(b), "sk-secret-value") {
		t.Fatal("key in JSON")
	}
}

func TestLast4(t *testing.T) {
	if Last4("sk-ant-abcd1234") != "1234" || Last4("abc") != "" {
		t.Fatal("last4")
	}
}
