package entitlement

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// fixtureKey is assembled at runtime: no credential-looking literal in git.
var fixtureKey = strings.Join([]string{"sk", "ant", "fixture", "9876543210wxyz"}, "-")

func ownKey(status string, internal bool) OrgState {
	st := OrgState{Modes: map[string]string{"claude": ModeOwnKey}, Internal: internal,
		Sub: &Subscription{PlanCode: "pro_plus", Status: SubActive, CurrentPeriodEnd: &later}}
	if status != "" {
		st.Keys = map[string]ProviderKey{"claude": {APIKey: fixtureKey, Status: status}}
	}
	return st
}

// Own-key mode is strict in every enforcement mode (int/test/acc run log,
// prod runs off): the org's key or nothing. Neither an internal org nor an
// active subscription gets the platform key.
func TestOwnKeyModeIsStrictEverywhere(t *testing.T) {
	cases := []struct {
		name   string
		st     OrgState
		reason string
	}{
		{"customer without a key", ownKey("", false), ReasonOwnKeyMissing},
		{"developer/internal without a key: no bypass", ownKey("", true), ReasonOwnKeyMissing},
		{"invalid key", ownKey(KeyInvalid, false), ReasonOwnKeyInvalid},
		{"internal with an invalid key: no bypass", ownKey(KeyInvalid, true), ReasonOwnKeyInvalid},
		{"valid key", ownKey(KeyValid, false), ""},
		{"unchecked key", ownKey(KeyUnchecked, true), ""},
	}
	for _, mode := range []Mode{ModeOff, ModeLog, ModeOn} {
		for _, tc := range cases {
			t.Run(string(mode)+"/"+tc.name, func(t *testing.T) {
				s, _ := svc(tc.st, mode)
				d, err := s.Gate(context.Background(), org, KindText, "claude", "claude-sonnet-5-5")
				if d.KeySource == KeyPlatform {
					t.Fatal("own-key mode ran on the platform key")
				}
				if tc.reason == "" {
					if err != nil || !d.Allowed || d.KeySource != KeyCustomer || d.APIKey != fixtureKey {
						t.Fatalf("want the org's key: %+v %v", d, err)
					}
					return
				}
				de, ok := AsDenied(err)
				if !ok || de.Decision.Reason != tc.reason || de.HTTPStatus() != 403 {
					t.Fatalf("want %s: %+v %v", tc.reason, d, err)
				}
			})
		}
	}
}

func TestSubscriptionMode(t *testing.T) {
	active := func(plan string) *Subscription {
		return &Subscription{PlanCode: plan, Status: SubActive, CurrentPeriodEnd: &later}
	}
	cases := []struct {
		name     string
		st       OrgState
		model    string
		allowed  bool
		reason   string
		bypassed bool
	}{
		{"customer with an active subscription", OrgState{Sub: active("pro")}, "claude-sonnet-5-5", true, "", false},
		{"customer without a subscription", OrgState{}, "claude-sonnet-5-5", false, ReasonSubscriptionRequired, false},
		{"lower plan, higher-plan model", OrgState{Sub: active("pro")}, "claude-opus-5-5", false, ReasonPlanUpgradeRequired, false},
		{"internal without a subscription", OrgState{Internal: true}, "claude-opus-5-5", true, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := svc(tc.st, ModeOn)
			d, err := s.Gate(context.Background(), org, KindText, "claude", tc.model)
			if tc.allowed {
				if err != nil || d.KeySource != KeyPlatform || d.APIKey != "" || d.Bypassed != tc.bypassed {
					t.Fatalf("want platform key: %+v %v", d, err)
				}
				return
			}
			de, ok := AsDenied(err)
			if !ok || de.Decision.Reason != tc.reason || de.HTTPStatus() != 402 {
				t.Fatalf("want %s: %+v %v", tc.reason, d, err)
			}
		})
	}
}

type failingStore struct{ memStore }

func (failingStore) OrgState(context.Context, uuid.UUID, []string) (OrgState, error) {
	return OrgState{}, errors.New("db down")
}

// When the org's state cannot be read the call is refused: it might be an
// own-key org, and the platform key must not stand in for its key.
func TestGateRefusesWhenStateCannotBeRead(t *testing.T) {
	for _, mode := range []Mode{ModeOff, ModeLog, ModeOn} {
		s := NewService(&failingStore{}, mode, nil, nil)
		if d, err := s.Gate(context.Background(), org, KindText, "claude", "x"); err == nil || d.Allowed {
			t.Fatalf("%s: allowed on unreadable state: %+v", mode, d)
		}
	}
}

func TestCallWithoutOrgIsTheServers(t *testing.T) {
	s, _ := svc(ownKey("", false), ModeOn)
	if d, err := s.Gate(context.Background(), uuid.Nil, KindText, "claude", "x"); err != nil || d.KeySource != KeyPlatform {
		t.Fatalf("no-org call: %+v %v", d, err)
	}
}

func TestPlatformFallbackOK(t *testing.T) {
	st := ownKey(KeyValid, true)
	for _, mode := range []Mode{ModeOff, ModeLog, ModeOn} {
		s, _ := svc(st, mode)
		if s.PlatformFallbackOK(context.Background(), org, KindImage, "claude-art") {
			t.Fatalf("%s: fallback to an own-key provider", mode)
		}
		if !s.PlatformFallbackOK(context.Background(), org, KindImage, "gemini") {
			t.Fatalf("%s: internal org may fall back to gemini on the platform key", mode)
		}
	}
	s, _ := svc(OrgState{}, ModeOn)
	if s.PlatformFallbackOK(context.Background(), org, KindImage, "gemini") {
		t.Fatal("unsubscribed org fell back onto a subscription provider")
	}
}

func TestGateLogsEveryCallWithoutTheKey(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	st := ownKey(KeyValid, true)
	m := &memStore{state: st}
	s := NewService(m, ModeLog, nil, zap.New(core)).
		WithLogContext("int", func(context.Context) string { return "user-1" })
	s.now = func() time.Time { return now }
	if _, err := s.Gate(context.Background(), org, KindText, "claude", "claude-sonnet-5-5"); err != nil {
		t.Fatal(err)
	}
	entries := logs.FilterMessage("entitlement: model access").All()
	if len(entries) != 1 {
		t.Fatalf("want one access line, got %d", len(entries))
	}
	f := entries[0].ContextMap()
	for k, want := range map[string]any{"env": "int", "user_id": "user-1", "internal": true, "provider": "claude",
		"model": "claude-sonnet-5-5", "access_mode": ModeOwnKey, "key_source": "customer"} {
		if f[k] != want {
			t.Errorf("%s = %v, want %v", k, f[k], want)
		}
	}
	for _, e := range logs.All() {
		for _, v := range e.ContextMap() {
			if s, ok := v.(string); ok && strings.Contains(s, fixtureKey) {
				t.Fatal("key in the log")
			}
		}
	}
}
