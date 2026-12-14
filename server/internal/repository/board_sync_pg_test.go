package repository

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/boardsync"
)

// The reported case end to end on Postgres: an Article Writer card left "In
// progress" for 4 days although its job completed is moved to done; a card
// whose run failed is stalled with the reason; a manual in-progress card with
// no agent work is never touched.
func TestBoardSyncPG(t *testing.T) {
	pool := usagePG(t) // skips without USAGE_TEST_DATABASE_URL
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var org, user, project, agent uuid.UUID
	must(pool.QueryRow(ctx, `INSERT INTO organizations (name, slug) VALUES ('Sync', 'sync-test') RETURNING id`).Scan(&org))
	must(pool.QueryRow(ctx, `INSERT INTO users (email, password, full_name, org_id) VALUES ('s@x.test', 'x', 'Sam', $1) RETURNING id`, org).Scan(&user))
	must(pool.QueryRow(ctx, `INSERT INTO projects (org_id, name) VALUES ($1, 'Content') RETURNING id`, org).Scan(&project))
	must(pool.QueryRow(ctx, `INSERT INTO agents (org_id, name) VALUES ($1, 'Article Writer') RETURNING id`, org).Scan(&agent))

	fourDays := time.Now().Add(-96 * time.Hour)
	card := func(title string, withAgent bool) uuid.UUID {
		var id uuid.UUID
		var a *uuid.UUID
		if withAgent {
			a = &agent
		}
		must(pool.QueryRow(ctx, `INSERT INTO tasks (project_id, title, status, assigned_agent_id, created_at, updated_at)
			VALUES ($1, $2, 'in_progress', $3, $4, $4) RETURNING id`, project, title, a, fourDays).Scan(&id))
		_, err := pool.Exec(ctx, `INSERT INTO task_status_history (id, task_id, old_status, new_status, changed_at)
			VALUES ($1, $2, 'todo', 'in_progress', $3)`, uuid.New(), id, fourDays)
		must(err)
		return id
	}
	job := func(task uuid.UUID, status, errMsg string) {
		_, err := pool.Exec(ctx, `INSERT INTO jobs (org_id, user_id, title, source, status, board_task_id, agent_id, error_message, created_at, completed_at)
			VALUES ($1, $2, 'Write: jensen huang raise 35 billion', 'Article Writer', $3, $4, $5, NULLIF($6, ''), $7, $8)`,
			org, user, status, task, agent, errMsg, fourDays, fourDays.Add(30*time.Minute))
		must(err)
	}
	stuck := card("Write: jensen huang raise 35 billion", true)
	job(stuck, "completed", "")
	failed := card("Write: quarterly outlook", true)
	job(failed, "failed", "Gemini quota exceeded")
	manual := card("Update the careers page", false)

	repo := NewBoardSyncRepository(pool)
	s := &boardsync.Sweeper{Store: repo, StaleAfter: 2 * time.Hour}
	if n := s.Sweep(ctx); n != 2 {
		t.Fatalf("want 2 moves, got %d", n)
	}
	status := func(id uuid.UUID) (st, note string) {
		must(pool.QueryRow(ctx, `SELECT status, COALESCE(metadata->>'board_note', '') FROM tasks WHERE id = $1`, id).Scan(&st, &note))
		return
	}
	if st, _ := status(stuck); st != "done" {
		t.Fatalf("stuck card: want done, got %s", st)
	}
	if st, note := status(failed); st != "stalled" || note != "The run failed: Gemini quota exceeded" {
		t.Fatalf("failed card: %s %q", st, note)
	}
	if st, _ := status(manual); st != "in_progress" {
		t.Fatalf("manual card was touched: %s", st)
	}
	var hist int
	must(pool.QueryRow(ctx, `SELECT COUNT(*) FROM task_status_history WHERE task_id = $1 AND new_status = 'done'`, stuck).Scan(&hist))
	if hist != 1 {
		t.Fatalf("the move should be in the card's history, got %d rows", hist)
	}
	// A second sweep has nothing to do: the failed card's outcome is now
	// older than its last status change.
	if n := s.Sweep(ctx); n != 0 {
		t.Fatalf("second sweep moved %d cards", n)
	}
}
