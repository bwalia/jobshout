package repository

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/jobs"
)

// Run against a real Postgres (same harness as the approval tests):
//
//	APPROVALS_TEST_DATABASE_URL=postgres://postgres:pw@localhost:5432/postgres go test ./internal/repository -run JobsPG
func TestJobsPG(t *testing.T) {
	pool, ids := approvalPG(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `ALTER TABLE users ADD COLUMN IF NOT EXISTS full_name TEXT;
		UPDATE users SET full_name = 'Asha Patel'`); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../../migrations/000088_jobs.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ { // replays on every boot
		if _, err := pool.Exec(ctx, string(b)); err != nil {
			t.Fatalf("migration 088 (pass %d): %v", i+1, err)
		}
	}
	hb, err := os.ReadFile("../../migrations/000091_jobs_heartbeat.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := pool.Exec(ctx, string(hb)); err != nil {
			t.Fatalf("migration 091 (pass %d): %v", i+1, err)
		}
	}

	repo := NewJobRepository(pool)
	org, user, task, agent := ids["org"], ids["user"], ids["task"], ids["agent"]
	tr := jobs.NewTracker(repo, nil, jobs.Options{})
	defer tr.Close()
	start := func(s jobs.Spec) uuid.UUID {
		t.Helper()
		s.OrgID, s.UserID = org, &user
		_, id := tr.Start(ctx, s)
		tr.Flush()
		return id
	}

	// A launch: linked to its board task, agent and a run.
	missing := uuid.New()
	id := start(jobs.Spec{Title: "Generating video: Summer Hiring Promo", Source: "Video Producer", Type: jobs.TypeVideoGeneration,
		Input: map[string]string{"topic": "Summer hiring"}, BoardTaskID: &task, AgentID: &agent, RetryOf: &missing})
	run := uuid.New()
	tr.Link(id, "video_producer", &run)
	forty := 40
	tr.Progress(id, &forty, "Rendering scene 2 of 5")
	tr.Flush()
	j, err := repo.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != "running" || *j.Progress != 40 || j.ProgressMessage != "Rendering scene 2 of 5" || j.UserName != "Asha Patel" ||
		j.RunKind != "video_producer" || *j.RunID != run || *j.BoardTaskID != task || *j.AgentID != agent ||
		j.RetryOf != nil || string(j.Input) != `{"topic": "Summer hiring"}` {
		t.Fatalf("job: %+v input=%s", j, j.Input)
	}

	// Pause request, poll, acknowledge with a checkpoint, claim resume once.
	if ok, err := repo.RequestControl(ctx, id, jobs.Pause, &user); err != nil || !ok {
		t.Fatalf("request: %v %v", ok, err)
	}
	if sig, status, _ := repo.PollControl(ctx, id); sig != jobs.Pause || status != "running" {
		t.Fatalf("poll: %s %s", sig, status)
	}
	tr.Paused(id, map[string]int{"scene": 3})
	tr.Flush()
	if j, _ = repo.Get(ctx, id); j.Status != "paused" || j.PausedAt == nil || j.ControlRequested != nil {
		t.Fatalf("paused: %+v", j)
	}
	cp, ok, err := repo.ClaimResume(ctx, id, &user)
	if err != nil || !ok || string(cp) != `{"scene": 3}` {
		t.Fatalf("claim: %s %v %v", cp, ok, err)
	}
	if _, ok, _ := repo.ClaimResume(ctx, id, &user); ok {
		t.Fatal("resume claimed twice")
	}

	// Stop wins over a late completion.
	if ok, err := repo.SetStatus(ctx, id, jobs.Change{To: "stopped", From: jobs.ActiveStatuses, By: &user}); err != nil || !ok {
		t.Fatalf("stop: %v %v", ok, err)
	}
	tr.Complete(id, jobs.Result{URL: "late"})
	tr.Flush()
	if j, _ = repo.Get(ctx, id); j.Status != "stopped" || j.StoppedAt == nil || *j.StoppedBy != user || j.CompletedAt == nil || len(j.Result) != 0 {
		t.Fatalf("stopped: %+v", j)
	}
	if sig, status, _ := repo.PollControl(ctx, id); status != "stopped" || sig != jobs.Continue {
		t.Fatalf("poll stopped: %s %s", sig, status)
	}

	// History reads oldest first, with the actor's name.
	evs, err := repo.Events(ctx, id, 100)
	if err != nil || len(evs) < 4 || evs[0].Status != "running" || evs[len(evs)-1].Status != "stopped" || evs[len(evs)-1].ActorName != "Asha Patel" {
		t.Fatalf("events: %+v %v", evs, err)
	}

	// Lists, counts, filters, sources.
	done := start(jobs.Spec{Title: "Weekly report", Source: "Reports", Type: jobs.TypeReport})
	tr.Complete(done, nil)
	failed := start(jobs.Spec{Title: "Import 100%_contacts", Source: "Import", Type: jobs.TypeImport})
	tr.Fail(failed, "bad CSV")
	tr.Flush()
	scope := jobs.Scope{OrgID: org, UserID: &user}
	p, err := repo.List(ctx, jobs.Filter{Scope: scope, Statuses: []string{"completed", "failed"}})
	if err != nil || p.Total != 2 {
		t.Fatalf("list: %+v %v", p, err)
	}
	if p, _ = repo.List(ctx, jobs.Filter{Scope: scope, Search: "100%_"}); p.Total != 1 || p.Data[0].ID != failed {
		t.Fatalf("search escapes LIKE wildcards: %+v", p.Data)
	}
	if p, _ = repo.List(ctx, jobs.Filter{Scope: scope, Source: "Reports"}); p.Total != 1 {
		t.Fatalf("source filter: %d", p.Total)
	}
	future := time.Now().Add(time.Hour)
	if p, _ = repo.List(ctx, jobs.Filter{Scope: scope, From: &future}); p.Total != 0 {
		t.Fatalf("date filter: %d", p.Total)
	}
	other := uuid.New()
	if p, _ = repo.List(ctx, jobs.Filter{Scope: jobs.Scope{OrgID: org, UserID: &other}}); p.Total != 0 {
		t.Fatalf("another user's scope: %d", p.Total)
	}
	counts, err := repo.Counts(ctx, jobs.Filter{Scope: scope, Statuses: []string{"failed"}})
	if err != nil || counts["stopped"] != 1 || counts["completed"] != 1 || counts["failed"] != 1 || counts["all"] != 3 || counts["running"] != 0 {
		t.Fatalf("counts: %v %v", counts, err)
	}
	srcs, _ := repo.Sources(ctx, scope)
	if len(srcs) != 3 {
		t.Fatalf("sources: %v", srcs)
	}
	fin, err := repo.Finished(ctx, scope, time.Now().Add(-time.Minute), 10)
	if err != nil || len(fin) != 2 {
		t.Fatalf("finished: %d %v", len(fin), err)
	}

	// Board task done completes its active job; stale; soft delete.
	b2 := start(jobs.Spec{Title: "LinkedIn drafts", BoardTaskID: &task})
	tr.BoardTaskDone(task)
	tr.Flush()
	if j, _ = repo.Get(ctx, b2); j.Status != "completed" || *j.Progress != 100 {
		t.Fatalf("board done: %+v", j)
	}
	quiet := start(jobs.Spec{Title: "quiet"})
	if _, err := pool.Exec(ctx, `UPDATE jobs SET updated_at = NOW() - interval '2 hours' WHERE id = $1`, quiet); err != nil {
		t.Fatal(err)
	}
	stale, _ := repo.Stale(ctx, time.Now().Add(-time.Hour), 10)
	if len(stale) != 1 || stale[0].ID != quiet {
		t.Fatalf("stale: %+v", stale)
	}
	if err := repo.SoftDelete(ctx, quiet, &user); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Get(ctx, quiet); err != jobs.ErrNotFound {
		t.Fatalf("deleted job: %v", err)
	}
	if sig, _, _ := repo.PollControl(ctx, quiet); sig != jobs.Stop {
		t.Fatal("a deleted job's worker should stop")
	}
	if active, _ := repo.ActiveLinked(ctx, 10); len(active) != 0 {
		t.Fatalf("active linked: %+v", active)
	}

	// Heartbeats: a beaten job is judged by its heartbeat, not by the
	// stale sweep; one whose heartbeat stopped is orphaned.
	beaten := start(jobs.Spec{Title: "rolling servers"})
	beatRun := uuid.New()
	tr.Link(beaten, "linux_patch", &beatRun)
	tr.Flush()
	if err := repo.BeatRun(ctx, "linux_patch", beatRun); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET updated_at = NOW() - interval '3 hours' WHERE id = $1`, beaten); err != nil {
		t.Fatal(err)
	}
	for _, sj := range must(repo.Stale(ctx, time.Now().Add(-time.Hour), 10)) {
		if sj.ID == beaten {
			t.Fatal("a job with a heartbeat is not judged by the stale sweep")
		}
	}
	if orph, _ := repo.Orphaned(ctx, time.Now().Add(-time.Minute), 10); len(orph) != 0 {
		t.Fatalf("a fresh heartbeat is not orphaned: %+v", orph)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET heartbeat_at = NOW() - interval '5 minutes' WHERE id = $1`, beaten); err != nil {
		t.Fatal(err)
	}
	if orph, _ := repo.Orphaned(ctx, time.Now().Add(-2*time.Minute), 10); len(orph) != 1 || orph[0].ID != beaten {
		t.Fatalf("orphaned: %+v", orph)
	}
	if err := repo.Beat(ctx, beaten); err != nil {
		t.Fatal(err)
	}
	if orph, _ := repo.Orphaned(ctx, time.Now().Add(-2*time.Minute), 10); len(orph) != 0 {
		t.Fatalf("beat again, not orphaned: %+v", orph)
	}
	tr.Complete(beaten, nil)
	tr.Flush()
	if err := repo.Beat(ctx, beaten); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET heartbeat_at = NOW() - interval '5 minutes' WHERE id = $1`, beaten); err != nil {
		t.Fatal(err)
	}
	if orph, _ := repo.Orphaned(ctx, time.Now().Add(-2*time.Minute), 10); len(orph) != 0 {
		t.Fatalf("a finished job is never orphaned: %+v", orph)
	}

	// Constraints.
	if _, err := pool.Exec(ctx, `UPDATE jobs SET status = 'bogus' WHERE id = $1`, done); err == nil {
		t.Fatal("status check allowed bogus")
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET progress = 101 WHERE id = $1`, done); err == nil {
		t.Fatal("progress check allowed 101")
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
