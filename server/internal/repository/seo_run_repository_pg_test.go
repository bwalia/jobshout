package repository

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jobshout/server/internal/model"
)

// seoPG builds seo_runs from its migrations in a throwaway schema of a real
// Postgres, for the guarded updates Pause/Resume/Stop rely on:
//
//	SEO_TEST_DATABASE_URL=postgres://postgres:pw@localhost:5432/postgres go test ./internal/repository -run SEOPG
func seoPG(t *testing.T) (SEORunRepository, *pgxpool.Pool, uuid.UUID, uuid.UUID) {
	t.Helper()
	dsn := os.Getenv("SEO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SEO_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "seo_test_" + uuid.NewString()[:8]
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
		pool.Close()
	})
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%v\n%s", err, sql[:min(200, len(sql))])
		}
	}
	exec(`CREATE SCHEMA ` + schema)
	exec(`CREATE TABLE organizations (id UUID PRIMARY KEY DEFAULT gen_random_uuid());
		CREATE TABLE tasks (id UUID PRIMARY KEY DEFAULT gen_random_uuid());
		CREATE TABLE agents (id UUID PRIMARY KEY DEFAULT gen_random_uuid(), org_id UUID);
		INSERT INTO organizations DEFAULT VALUES;
		INSERT INTO agents (org_id) SELECT id FROM organizations`)
	// Only the seo_runs statements: the rest of these migrations seed other tables.
	for _, name := range []string{"000048_seo_analyst.up.sql", "000077_seo_github_keywords.up.sql", "000089_pause_runs.up.sql"} {
		b, err := os.ReadFile("../../migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		// 089 is DO blocks, one per paragraph; the older ones are plain statements.
		sep := ";\n"
		if strings.HasPrefix(name, "000089") {
			sep = "\n\n"
		}
		for _, stmt := range strings.Split(string(b), sep) {
			if strings.Contains(stmt, "seo_runs") && !strings.Contains(stmt, "INSERT INTO") {
				exec(stmt)
			}
		}
	}
	var org, agent uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT org_id, id FROM agents LIMIT 1`).Scan(&org, &agent); err != nil {
		t.Fatal(err)
	}
	return NewSEORunRepository(pool), pool, org, agent
}

func TestSEOPG_PauseRequestSurvivesLoopWritesAndCancelSticks(t *testing.T) {
	repo, _, org, agent := seoPG(t)
	ctx := context.Background()
	now := time.Now()
	run := &model.SEORun{
		ID: uuid.New(), AgentID: agent, OrgID: org, Status: "queued", Mode: "analyze", Source: "urls",
		URL: "https://example.com", Platform: "auto", GitBranch: "main", Keywords: "k", StartedAt: &now,
		Progress: &model.SEOProgress{Phase: "queued", Total: 3},
		Pages:    []model.SEOPageReport{{Path: "a", Status: "queued"}, {Path: "b", Status: "queued"}, {Path: "c", Status: "queued"}},
	}
	if err := repo.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	if ok, err := repo.RequestPause(ctx, run.ID); err != nil || ok {
		t.Fatalf("RequestPause on queued: %v %v", ok, err)
	}
	if ok, err := repo.SetStatusIf(ctx, run.ID, []string{"queued"}, "running"); err != nil || !ok {
		t.Fatalf("queued→running: %v %v", ok, err)
	}
	if ok, err := repo.RequestPause(ctx, run.ID); err != nil || !ok {
		t.Fatalf("RequestPause on running: %v %v", ok, err)
	}
	// The page loop writes progress without the flag; the row keeps it.
	run.Status = "running"
	run.Progress = &model.SEOProgress{Phase: "analysing", Total: 3, Completed: 1}
	if err := repo.Update(ctx, run); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.GetByID(ctx, run.ID)
	if !got.Progress.PauseRequested || got.Progress.Completed != 1 {
		t.Fatalf("progress after loop write: %+v", got.Progress)
	}
	// Writing paused drops it.
	run.Status = "paused"
	run.Progress.Phase = "paused"
	if err := repo.Update(ctx, run); err != nil {
		t.Fatal(err)
	}
	got, _ = repo.GetByID(ctx, run.ID)
	if got.Status != "paused" || got.Progress.PauseRequested {
		t.Fatalf("after pause: %s %+v", got.Status, got.Progress)
	}
	if ok, _ := repo.SetStatusIf(ctx, run.ID, []string{"paused"}, "running"); !ok {
		t.Fatal("paused→running")
	}
	// Stop from elsewhere, then a late loop write: still cancelled.
	msg := "cancelled by operator"
	got.Status, got.ErrorMessage, got.CompletedAt = "cancelled", &msg, &now
	if err := repo.Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	run.Status = "running"
	run.ErrorMessage, run.CompletedAt = nil, nil
	if err := repo.Update(ctx, run); err != nil {
		t.Fatal(err)
	}
	got, _ = repo.GetByID(ctx, run.ID)
	if got.Status != "cancelled" || got.ErrorMessage == nil || *got.ErrorMessage != msg || got.CompletedAt == nil {
		t.Fatalf("cancel did not stick: %s %v %v", got.Status, got.ErrorMessage, got.CompletedAt)
	}
	if ok, _ := repo.RequestPause(ctx, run.ID); ok {
		t.Fatal("RequestPause on a cancelled run")
	}
	if err := repo.ClearPauseRequest(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
}
