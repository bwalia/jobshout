package entitlement

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

var seedLimits = []Limit{
	{ID: "1", PlanCode: "pro", Kind: KindText, Provider: "claude", Model: "*", MonthlyLimit: 1000},
	{ID: "2", PlanCode: "pro_plus", Kind: KindText, Provider: "claude", Model: "*", MonthlyLimit: 3000},
	{ID: "3", PlanCode: "pro_plus", Kind: KindText, Provider: "claude", Model: "*opus*", MonthlyLimit: 300},
	{ID: "4", PlanCode: "pro", Kind: KindImage, Provider: "*", Model: "*", MonthlyLimit: 100},
}

// limitStore is memStore with plan limits and a fixed count per scope.
type limitStore struct {
	*memStore
	limits []Limit
	used   map[string]int // "kind|provider|modelLike"
	calls  int
}

func (l *limitStore) PlanLimits(context.Context) ([]Limit, error) { return l.limits, nil }

func (l *limitStore) CountUsage(_ context.Context, _ uuid.UUID, kind Kind, provider, like string, since time.Time) (int, error) {
	l.calls++
	if !since.Equal(MonthStart(now)) {
		panic("counted from the wrong month start: " + since.String())
	}
	return l.used[string(kind)+"|"+provider+"|"+like], nil
}

func limitSvc(st OrgState, used map[string]int) (*Service, *limitStore) {
	s, m := svc(st, ModeOn)
	ls := &limitStore{memStore: m, limits: seedLimits, used: used}
	s.store = ls
	return s, ls
}

func TestMatchLimit_MostSpecificWins(t *testing.T) {
	cases := []struct {
		plan, provider, model string
		kind                  Kind
		want                  string
	}{
		{"pro_plus", "claude", "claude-opus-5-5", KindText, "3"},
		{"pro_plus", "claude", "claude-sonnet-5-5", KindText, "2"},
		{"pro", "claude", "claude-opus-5-5", KindText, "1"},
		{"pro", "gemini", "imagen-5", KindImage, "4"},
		{"pro", "openai", "gpt-5.5", KindText, ""},
	}
	for _, tc := range cases {
		got := MatchLimit(seedLimits, tc.plan, tc.kind, tc.provider, tc.model)
		id := ""
		if got != nil {
			id = got.ID
		}
		if id != tc.want {
			t.Errorf("%s %s/%s: limit %q, want %q", tc.plan, tc.provider, tc.model, id, tc.want)
		}
	}
}

func TestPlanLimitReached(t *testing.T) {
	sub := &Subscription{PlanCode: "pro_plus", Status: SubActive, CurrentPeriodEnd: &later}
	s, _ := limitSvc(OrgState{Sub: sub}, map[string]int{"text|claude|%opus%": 300, "text|claude|": 12})

	_, err := s.Gate(context.Background(), org, KindText, "claude", "claude-opus-5-5")
	de, ok := AsDenied(err)
	if !ok || de.Decision.Reason != ReasonPlanLimitReached || de.HTTPStatus() != 402 {
		t.Fatalf("want PLAN_LIMIT_REACHED (402), got %v", err)
	}
	d := de.Decision
	if d.Limit != 300 || d.Used != 300 || d.ResetAt == nil || !d.ResetAt.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("limit details: %+v", d)
	}

	// Another model of the provider still has room.
	d, err = s.Gate(context.Background(), org, KindText, "claude", "claude-sonnet-5-5")
	if err != nil || !d.Allowed || d.Limit != 3000 || d.Used != 12 {
		t.Fatalf("sonnet: %+v %v", d, err)
	}
}

func TestPlanLimit_NotForInternalOrOwnKey(t *testing.T) {
	full := map[string]int{"text|claude|": 99999, "text|claude|%opus%": 99999}
	sub := &Subscription{PlanCode: "pro_plus", Status: SubActive, CurrentPeriodEnd: &later}

	s, ls := limitSvc(OrgState{Internal: true}, full)
	if d, err := s.Gate(context.Background(), org, KindText, "claude", "claude-opus-5-5"); err != nil || !d.Allowed {
		t.Fatalf("internal org was limited: %+v %v", d, err)
	}
	s, ls2 := limitSvc(OrgState{Sub: sub, Internal: true}, full)
	if d, err := s.Gate(context.Background(), org, KindText, "claude", "claude-opus-5-5"); err != nil || !d.Allowed {
		t.Fatalf("internal org with a plan was limited: %+v %v", d, err)
	}
	s, ls3 := limitSvc(ownKey(KeyValid, false), full)
	if d, err := s.Gate(context.Background(), org, KindText, "claude", "claude-opus-5-5"); err != nil || d.KeySource != KeyCustomer {
		t.Fatalf("own key was limited: %+v %v", d, err)
	}
	if ls.calls+ls2.calls+ls3.calls != 0 {
		t.Fatal("usage was counted for a call that has no limit")
	}
}

func TestPlanLimit_LogModeLetsItThrough(t *testing.T) {
	sub := &Subscription{PlanCode: "pro", Status: SubActive, CurrentPeriodEnd: &later}
	s, _ := limitSvc(OrgState{Sub: sub}, map[string]int{"text|claude|": 1000})
	s.mode = ModeLog
	if d, err := s.Gate(context.Background(), org, KindText, "claude", "claude-sonnet-5-5"); err != nil || !d.Allowed {
		t.Fatalf("log mode blocked: %+v %v", d, err)
	}
}

func TestUsageMeters(t *testing.T) {
	sub := &Subscription{PlanCode: "pro", Status: SubActive, CurrentPeriodEnd: &later}
	s, _ := limitSvc(OrgState{Sub: sub}, map[string]int{"text|claude|": 800, "image||": 95})
	meters, err := s.Usage(context.Background(), org)
	if err != nil || len(meters) != 2 {
		t.Fatalf("meters: %+v %v", meters, err)
	}
	for _, m := range meters {
		if (m.Kind == KindText && m.Used != 800) || (m.Kind == KindImage && (m.Used != 95 || m.Limit != 100)) {
			t.Fatalf("meter: %+v", m)
		}
	}
	s, _ = limitSvc(OrgState{Internal: true}, nil)
	if meters, _ := s.Usage(context.Background(), org); len(meters) != 0 {
		t.Fatalf("internal org has meters: %+v", meters)
	}
}

func TestLikeOf(t *testing.T) {
	for in, want := range map[string]string{"*": "", "": "", "*opus*": "%opus%", "gpt_5?": `gpt\_5_`} {
		if got := likeOf(in); got != want {
			t.Errorf("likeOf(%q) = %q, want %q", in, got, want)
		}
	}
}
