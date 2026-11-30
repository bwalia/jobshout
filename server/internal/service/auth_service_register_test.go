package service

import (
	"context"
	"errors"
	"testing"

	"github.com/jobshout/server/internal/model"
)

// Two people may name their organization the same thing; only the slug must
// be unique. This used to fail the second signup with a bare 500.
func TestRegisterAllowsDuplicateOrgName(t *testing.T) {
	f := newMobileFixture(t)
	ctx := context.Background()

	for _, email := range []string{"a@example.com", "b@example.com"} {
		if _, err := f.svc.Register(ctx, model.RegisterRequest{
			Email: email, Password: "password1", FullName: "Ada", OrgName: "Workstation",
		}); err != nil {
			t.Fatalf("register %s: %v", email, err)
		}
	}

	orgs := f.svc.(*authService).orgRepo.(*memOrgs)
	if len(orgs.bySlug) != 2 {
		t.Fatalf("want 2 orgs with distinct slugs, got %d", len(orgs.bySlug))
	}
	if orgs.bySlug["workstation"] == nil {
		t.Fatal("first org should keep the plain slug")
	}
}

func TestRegisterDuplicateEmail(t *testing.T) {
	f := newMobileFixture(t)
	ctx := context.Background()
	req := model.RegisterRequest{Email: "a@example.com", Password: "password1", FullName: "Ada", OrgName: "Ada Co"}

	if _, err := f.svc.Register(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Register(ctx, req); !errors.Is(err, ErrEmailAlreadyExists) {
		t.Fatalf("want ErrEmailAlreadyExists, got %v", err)
	}
}
