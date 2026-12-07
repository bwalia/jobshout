package entitlement

import (
	"context"
	"testing"
)

// selfHostedStore has migration 083's rules: JobShout's self-hosted models
// need Basic (or a higher plan), with a monthly free allowance without one.
type selfHostedStore struct{ *limitStore }

func (selfHostedStore) Rules(context.Context) ([]Rule, error) {
	return append(testRules[:0:0],
		Rule{Kind: KindText, Provider: "ollama", Model: "*", AccessType: AccessSubscription, RequiredPlan: "basic"},
		Rule{Kind: KindImage, Provider: "mflux", Model: "*", AccessType: AccessSubscription, RequiredPlan: "basic"},
		Rule{Kind: KindText, Provider: "claude", Model: "*", AccessType: AccessSubscription, RequiredPlan: "pro"},
	), nil
}

func (selfHostedStore) Plans(context.Context) ([]Plan, error) {
	// 'free' is inactive, so it is not among the plans.
	return append([]Plan{{Code: "basic", Name: "JobShout Basic", Rank: 5}}, testPlans...), nil
}

var selfHostedLimits = []Limit{
	{ID: "f1", PlanCode: PlanFree, Kind: KindText, Provider: "ollama", Model: "*", MonthlyLimit: 50},
	{ID: "f2", PlanCode: PlanFree, Kind: KindImage, Provider: "mflux", Model: "*", MonthlyLimit: 10},
	{ID: "b1", PlanCode: "basic", Kind: KindText, Provider: "ollama", Model: "*", MonthlyLimit: 2000},
	{ID: "p1", PlanCode: "pro", Kind: KindText, Provider: "ollama", Model: "*", MonthlyLimit: 5000},
	{ID: "pp", PlanCode: "pro_plus", Kind: KindText, Provider: "ollama", Model: "*", MonthlyLimit: 0},
}

func selfHostedSvc(st OrgState, used map[string]int) *Service {
	s, ls := limitSvc(st, used)
	ls.limits = selfHostedLimits
	s.store = selfHostedStore{ls}
	return s
}

func active(plan string) *Subscription {
	return &Subscription{PlanCode: plan, Status: SubActive, CurrentPeriodEnd: &later}
}

func TestSelfHosted_FreeAllowanceThenSubscribe(t *testing.T) {
	ctx := context.Background()
	// Under the allowance: allowed on JobShout's key, marked free allowance.
	s := selfHostedSvc(OrgState{}, map[string]int{"text|ollama|": 49})
	d, err := s.Gate(ctx, org, KindText, "ollama", "qwen3-coder:30b")
	if err != nil || !d.Allowed || !d.FreeAllowance || d.KeySource != KeyPlatform || d.Limit != 50 || d.Used != 49 {
		t.Fatalf("under allowance: %+v %v", d, err)
	}
	// Used up: refused, asking for a subscription (Basic).
	s = selfHostedSvc(OrgState{}, map[string]int{"text|ollama|": 50})
	_, err = s.Gate(ctx, org, KindText, "ollama", "qwen3-coder:30b")
	de, ok := AsDenied(err)
	if !ok || de.Decision.Reason != ReasonSubscriptionRequired || de.Decision.RequiredPlan != "basic" || de.HTTPStatus() != 402 {
		t.Fatalf("used up: want SUBSCRIPTION_REQUIRED for basic, got %v", err)
	}
	if de.Decision.Message == "" || de.Decision.Used != 50 {
		t.Fatalf("used up: want the allowance in the message: %+v", de.Decision)
	}
	// Images have their own allowance.
	s = selfHostedSvc(OrgState{}, map[string]int{"image|mflux|": 10})
	if _, err := s.Gate(ctx, org, KindImage, "mflux", "schnell"); err == nil {
		t.Fatal("image allowance used up: want refused")
	}
}

func TestSelfHosted_AllowanceOnlyForSelfHosted(t *testing.T) {
	s := selfHostedSvc(OrgState{}, nil)
	_, err := s.Gate(context.Background(), org, KindText, "claude", "claude-sonnet-5-5")
	if de, ok := AsDenied(err); !ok || de.Decision.FreeAllowance {
		t.Fatalf("hosted models have no free allowance: %v", err)
	}
}

func TestSelfHosted_PlansIncludeIt(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		plan  string
		limit int
	}{{"basic", 2000}, {"pro", 5000}, {"pro_plus", 0}} {
		s := selfHostedSvc(OrgState{Sub: active(tc.plan)}, map[string]int{"text|ollama|": 1999})
		d, err := s.Gate(ctx, org, KindText, "ollama", "qwen3-coder:30b")
		if err != nil || !d.Allowed || d.FreeAllowance || d.Limit != tc.limit {
			t.Fatalf("%s: %+v %v", tc.plan, d, err)
		}
	}
	// Basic does not open hosted models.
	s := selfHostedSvc(OrgState{Sub: active("basic")}, nil)
	_, err := s.Gate(ctx, org, KindText, "claude", "claude-sonnet-5-5")
	if de, ok := AsDenied(err); !ok || de.Decision.Reason != ReasonPlanUpgradeRequired {
		t.Fatalf("basic on claude: want PLAN_UPGRADE_REQUIRED, got %v", err)
	}
}

func TestSelfHosted_InternalOrgHasNoAllowance(t *testing.T) {
	s := selfHostedSvc(OrgState{Internal: true}, map[string]int{"text|ollama|": 500})
	d, err := s.Gate(context.Background(), org, KindText, "ollama", "qwen3-coder:30b")
	if err != nil || !d.Allowed || d.FreeAllowance || !d.Bypassed {
		t.Fatalf("internal: %+v %v", d, err)
	}
}

func TestSelfHosted_UsageShowsFreeAllowance(t *testing.T) {
	s := selfHostedSvc(OrgState{}, map[string]int{"text|ollama|": 7})
	m, err := s.Usage(context.Background(), org)
	if err != nil || len(m) != 2 || m[0].Provider != "ollama" || m[0].Used != 7 || m[0].Limit != 50 {
		t.Fatalf("free meters: %+v %v", m, err)
	}
}
