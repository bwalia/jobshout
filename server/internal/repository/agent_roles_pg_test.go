package repository

import (
	"context"
	"os"
	"testing"
)

// Migration 000096: a builtin whose role repeats its name gets its job title;
// a role someone edited is kept; running it again changes nothing.
func TestAgentRolesMigrationPG(t *testing.T) {
	pool := usagePG(t)
	ctx := context.Background()
	sql, err := os.ReadFile("../../migrations/000096_agent_roles_not_names.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	var org string
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (name, slug) VALUES ('Acme', 'acme-roles') RETURNING id`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	ins := func(name, role, meta string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO agents (org_id, name, role, metadata) VALUES ($1, $2, $3, $4::jsonb)`, org, name, role, meta); err != nil {
			t.Fatal(err)
		}
	}
	ins("Hiring Assistant", "Hiring Assistant", `{"builtin":"hiringassist"}`)
	ins("Video Producer", "Our video person", `{"builtin":"video"}`)
	ins("Interview Prep", "Interview Prep", `{}`) // someone's own agent of that name
	for i := 0; i < 2; i++ {
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
	}
	role := func(name string) string {
		var r string
		if err := pool.QueryRow(ctx, `SELECT role FROM agents WHERE org_id = $1 AND name = $2`, org, name).Scan(&r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	if got := role("Hiring Assistant"); got != "Recruiter" {
		t.Fatalf("builtin role: %q", got)
	}
	if got := role("Video Producer"); got != "Our video person" {
		t.Fatalf("an edited role is kept: %q", got)
	}
	if got := role("Interview Prep"); got != "Interview Prep" {
		t.Fatalf("a non-builtin agent is left alone: %q", got)
	}
}
