package repository

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/model"
)

// Organisation settings round-trip, and migration 000097 files the infra
// specialists under Admin / Infra and takes internal hosts out of their
// descriptions (replay-safe).
func TestOrgSettingsAndAdminInfraPG(t *testing.T) {
	pool := usagePG(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	repo := NewOrganizationRepository(pool)
	org := &model.Organization{ID: uuid.New(), Name: "Acme", Slug: "acme-settings"}
	must(repo.Create(ctx, org))
	got, err := repo.FindByID(ctx, org.ID)
	must(err)
	if got.Settings.HideAdminAgents {
		t.Fatal("agents are shown by default")
	}
	got.Settings.HideAdminAgents = true
	must(repo.Update(ctx, got))
	again, err := repo.FindByID(ctx, org.ID)
	must(err)
	if !again.Settings.HideAdminAgents {
		t.Fatal("setting not saved")
	}

	_, err = pool.Exec(ctx, `INSERT INTO agents (org_id, name, role, description, metadata) VALUES
		($1, 'AB Testing Agent', 'AB Testing & Canary', 'Replacement for the standalone abtesting.fictionally.org control UI.', '{"builtin":"ab_testing"}'),
		($1, 'Content Writer', 'Content Writer', 'Writes posts.', '{"builtin":"blog"}')`, org.ID)
	must(err)
	sql, err := os.ReadFile("../../migrations/000097_admin_infra_agents.up.sql")
	must(err)
	for i := 0; i < 2; i++ {
		_, err = pool.Exec(ctx, string(sql))
		must(err)
	}
	var cat, desc string
	must(pool.QueryRow(ctx, `SELECT coalesce(metadata->>'category',''), description FROM agents WHERE org_id = $1 AND name = 'AB Testing Agent'`, org.ID).Scan(&cat, &desc))
	if cat != model.CategoryAdminInfra || strings.Contains(desc, "fictionally") {
		t.Fatalf("infra agent: category %q description %q", cat, desc)
	}
	must(pool.QueryRow(ctx, `SELECT coalesce(metadata->>'category','') FROM agents WHERE org_id = $1 AND name = 'Content Writer'`, org.ID).Scan(&cat))
	if cat != "" {
		t.Fatalf("an everyday agent got category %q", cat)
	}
}
