package repository

import (
	"context"
	"testing"

	"go.uber.org/zap"

	"github.com/jobshout/server/internal/database"
)

// Paused runs must survive the migration replay on every boot: an older
// migration that re-created a status check without 'paused' would fail
// startup as soon as one run was paused.
func TestPlatformPG_ReplayWithPausedRuns(t *testing.T) {
	pool := platformPG(t)
	ctx := context.Background()
	org, agent := seedOrgAgent(t, pool)
	for _, sql := range []string{
		`INSERT INTO course_runs (agent_id, org_id, status) VALUES ($1, $2, 'paused')`,
		`INSERT INTO seo_runs (agent_id, org_id, status, url) VALUES ($1, $2, 'paused', 'https://example.test')`,
		`INSERT INTO linux_patch_runs (agent_id, org_id, status, hosts) VALUES ($1, $2, 'paused', 'h1,h2')`,
		`INSERT INTO blog_runs (org_id, status) SELECT $2, 'paused' WHERE $1::uuid IS NOT NULL`,
		`INSERT INTO agent_goals (agent_id, org_id, goal_text, status) VALUES ($1, $2, 'g', 'paused')`,
		`INSERT INTO agent_goals (agent_id, org_id, goal_text, status) VALUES ($1, $2, 'g', 'stopped')`,
		`INSERT INTO multi_agent_jobs (org_id, task_prompt, planner_id, executor_id, reviewer_id, status) VALUES ($2, 'p', $1, $1, $1, 'paused')`,
		`INSERT INTO multi_agent_jobs (org_id, task_prompt, planner_id, executor_id, reviewer_id, status) VALUES ($2, 'p', $1, $1, $1, 'stopped')`,
	} {
		if _, err := pool.Exec(ctx, sql, agent, org); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	if err := database.RunMigrations(ctx, pool, "../../migrations", zap.NewNop()); err != nil {
		t.Fatalf("replay with paused runs: %v", err)
	}
}
