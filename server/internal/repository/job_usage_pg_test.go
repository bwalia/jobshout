package repository

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/jobs"
)

// The Agents page's "Used 2h ago" / "New" comes from jobs per agent: the
// latest run's time and status, runs and failures, deleted jobs included,
// in the caller's scope.
func TestUsageByAgentPG(t *testing.T) {
	pool := usagePG(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var org, alice, bob, writer, video uuid.UUID
	must(pool.QueryRow(ctx, `INSERT INTO organizations (name, slug) VALUES ('Acme', 'acme-agent-use') RETURNING id`).Scan(&org))
	must(pool.QueryRow(ctx, `INSERT INTO users (email, password, full_name, org_id) VALUES ('a@x.test', 'x', 'Alice', $1) RETURNING id`, org).Scan(&alice))
	must(pool.QueryRow(ctx, `INSERT INTO users (email, password, full_name, org_id) VALUES ('b@x.test', 'x', 'Bob', $1) RETURNING id`, org).Scan(&bob))
	must(pool.QueryRow(ctx, `INSERT INTO agents (org_id, name) VALUES ($1, 'Article Writer') RETURNING id`, org).Scan(&writer))
	must(pool.QueryRow(ctx, `INSERT INTO agents (org_id, name) VALUES ($1, 'Video Producer') RETURNING id`, org).Scan(&video))

	now := time.Now().UTC().Truncate(time.Second)
	add := func(user, agent uuid.UUID, status string, at time.Time, deleted bool) {
		t.Helper()
		var del *time.Time
		if deleted {
			del = &now
		}
		_, err := pool.Exec(ctx, `INSERT INTO jobs (org_id, user_id, agent_id, title, status, created_at, deleted_at)
			VALUES ($1, $2, $3, 'run', $4, $5, $6)`, org, user, agent, status, at, del)
		must(err)
	}
	add(alice, writer, "failed", now.Add(-3*time.Hour), false)
	add(alice, writer, "completed", now.Add(-time.Hour), true) // cleared from the list: still a run
	add(bob, video, "running", now.Add(-time.Minute), false)

	repo := NewJobRepository(pool)
	mine, err := repo.UsageByAgent(ctx, jobs.Scope{OrgID: org, UserID: &alice})
	must(err)
	if len(mine) != 1 || mine[0].AgentID != writer || mine[0].Runs != 2 || mine[0].Failed != 1 ||
		mine[0].LastStatus != "completed" || !mine[0].LastAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("alice's use: %+v", mine)
	}
	all, err := repo.UsageByAgent(ctx, jobs.Scope{OrgID: org})
	must(err)
	if len(all) != 2 {
		t.Fatalf("the org has used two agents: %+v", all)
	}
}
