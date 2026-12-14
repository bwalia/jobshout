package repository

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
)

// Migration 000098 drops the access checks and estimates that were recorded
// as actions, keeps real ones, and unlinks AI calls that pointed at them.
func TestUsageDropReadPostsPG(t *testing.T) {
	pool := usagePG(t)
	ctx := context.Background()
	org := uuid.New()
	for _, e := range []struct {
		id              uuid.UUID
		feature, action string
	}{
		{uuid.New(), "Settings", "check_created"},
		{uuid.New(), "Agents", "agent_estimate"},
		{uuid.New(), "Settings", "mode_updated"},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO usage_events (id, org_id, feature, action) VALUES ($1, $2, $3, $4)`,
			e.id, org, e.feature, e.action); err != nil {
			t.Fatal(err)
		}
	}
	sql, err := os.ReadFile("../../migrations/000098_usage_drop_read_posts.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // replays on every boot
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
	var left []string
	rows, err := pool.Query(ctx, `SELECT action FROM usage_events WHERE org_id = $1`, org)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		left = append(left, a)
	}
	if len(left) != 1 || left[0] != "mode_updated" {
		t.Fatalf("left %v, want only the real Settings action", left)
	}
}
