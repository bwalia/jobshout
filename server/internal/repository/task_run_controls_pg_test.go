package repository

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/model"
)

// Run against a real Postgres (same as the approval tests):
//
//	APPROVALS_TEST_DATABASE_URL=postgres://postgres:pw@localhost:5432/postgres go test ./internal/repository -run TaskRunControlsPG
func TestTaskRunControlsPG(t *testing.T) {
	pool, ids := approvalPG(t)
	ctx := context.Background()

	b, err := os.ReadFile("../../migrations/000085_task_run_controls.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	// Replays on every boot must be harmless.
	for i := 0; i < 3; i++ {
		if _, err := pool.Exec(ctx, string(b)); err != nil {
			t.Fatalf("migration 085 (pass %d): %v", i+1, err)
		}
	}

	repo := NewTaskRunRepository(pool)
	newRun := func(status string) *model.TaskRun {
		t.Helper()
		run := &model.TaskRun{ID: uuid.New(), TaskID: ids["task"], AgentID: ids["agent"], OrgID: ids["org"],
			Status: status, Prompt: "p"}
		if err := repo.Create(ctx, run); err != nil {
			t.Fatalf("create %s run: %v", status, err)
		}
		return run
	}

	// Pause: requested only while running; polled; spent when the loop writes paused.
	run := newRun(model.TaskRunStatusQueued)
	if ok, err := repo.RequestControl(ctx, run.ID, "pause"); err != nil || ok {
		t.Fatalf("pause on queued: ok=%v err=%v", ok, err)
	}
	run.Status = model.TaskRunStatusRunning
	if err := repo.Update(ctx, run); err != nil {
		t.Fatal(err)
	}
	if ok, err := repo.RequestControl(ctx, run.ID, "pause"); err != nil || !ok {
		t.Fatalf("pause on running: ok=%v err=%v", ok, err)
	}
	if sig, status, err := repo.PollControl(ctx, run.ID); err != nil || sig != "pause" || status != "running" {
		t.Fatalf("poll: %q %q %v", sig, status, err)
	}
	// A running-status update (the loop's own progress) keeps the request.
	if err := repo.Update(ctx, run); err != nil {
		t.Fatal(err)
	}
	if sig, _, _ := repo.PollControl(ctx, run.ID); sig != "pause" {
		t.Fatalf("running update dropped the pending pause: %q", sig)
	}
	if err := repo.SaveCheckpoint(ctx, run.ID, []byte(`{"iteration":3}`)); err != nil {
		t.Fatal(err)
	}
	run.Status = model.TaskRunStatusPaused
	run.TotalTokens = 42
	if err := repo.Update(ctx, run); err != nil {
		t.Fatalf("write paused: %v", err)
	}
	got, err := repo.GetByID(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "paused" || got.ControlRequested != nil || got.PausedAt == nil {
		t.Fatalf("paused row: status=%s control=%v paused_at=%v", got.Status, got.ControlRequested, got.PausedAt)
	}

	// Resume is claimed once and hands back the checkpoint.
	state, ok, err := repo.ClaimResume(ctx, run.ID)
	if err != nil || !ok || string(state) != `{"iteration": 3}` && string(state) != `{"iteration":3}` {
		t.Fatalf("claim: %q ok=%v err=%v", state, ok, err)
	}
	if _, ok, _ := repo.ClaimResume(ctx, run.ID); ok {
		t.Fatal("a second resume claimed the same run")
	}
	if got, _ := repo.GetByID(ctx, run.ID); got.Status != "queued" || got.PausedAt != nil {
		t.Fatalf("after claim: %s paused_at=%v", got.Status, got.PausedAt)
	}

	// Stop wins: the goroutine that was running can't write it back.
	run.Status = model.TaskRunStatusRunning
	_ = repo.Update(ctx, run)
	by := ids["user"]
	if ok, err := repo.MarkStopped(ctx, run.ID, &by); err != nil || !ok {
		t.Fatalf("stop: ok=%v err=%v", ok, err)
	}
	if ok, _ := repo.MarkStopped(ctx, run.ID, &by); ok {
		t.Fatal("stopped a stopped run twice")
	}
	run.Status = model.TaskRunStatusCompleted
	if err := repo.Update(ctx, run); err != nil {
		t.Fatalf("late update: %v", err)
	}
	if run.Status != model.TaskRunStatusStopped {
		t.Fatalf("late update should report stopped, got %s", run.Status)
	}
	got, _ = repo.GetByID(ctx, run.ID)
	if got.Status != "stopped" || got.StoppedAt == nil || got.StoppedBy == nil || *got.StoppedBy != by || got.CompletedAt == nil {
		t.Fatalf("stopped row: %+v", got)
	}
	if sig, status, _ := repo.PollControl(ctx, run.ID); status != "stopped" || sig != "" {
		t.Fatalf("poll stopped: %q %q", sig, status)
	}

	// Finished runs can't be stopped; paused counts as active for the board.
	done := newRun(model.TaskRunStatusCompleted)
	if ok, _ := repo.MarkStopped(ctx, done.ID, nil); ok {
		t.Fatal("stopped a completed run")
	}
	before, err := repo.CountActiveByTask(ctx, ids["task"])
	if err != nil {
		t.Fatal(err)
	}
	newRun(model.TaskRunStatusPaused)
	if n, _ := repo.CountActiveByTask(ctx, ids["task"]); n != before+1 {
		t.Fatalf("active runs %d, want %d: a paused run is still active", n, before+1)
	}
	if latest, err := repo.LatestByTask(ctx, ids["task"]); err != nil || latest == nil || latest.Status != "paused" {
		t.Fatalf("latest: %+v %v", latest, err)
	}

	// The constraint rejects anything else.
	if _, err := pool.Exec(ctx, `UPDATE task_runs SET status = 'bogus' WHERE id = $1`, done.ID); err == nil {
		t.Fatal("status check allowed 'bogus'")
	}
}
