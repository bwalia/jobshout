package repository

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/database"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/llmbench"
	"github.com/jobshout/server/internal/llmtrace"
	"github.com/jobshout/server/internal/usage"
)

// Runs every migration on a fresh database, then exercises usage tracking
// end to end:
//
//	USAGE_TEST_DATABASE_URL=<postgres URL of a throwaway server> go test ./internal/repository -run UsagePG
func usagePG(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("USAGE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("USAGE_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	db := "usage_test_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = db
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+db+" WITH (FORCE)")
		admin.Close(ctx)
	})
	// Twice: every migration replays on each boot.
	for i := 0; i < 2; i++ {
		if err := database.RunMigrations(ctx, pool, "../../migrations", zap.NewNop()); err != nil {
			t.Fatalf("migrations (pass %d): %v", i+1, err)
		}
	}
	return pool
}

type sinkFunc func(ctx context.Context, recs []llmbench.Record) error

func (f sinkFunc) InsertLLMCalls(ctx context.Context, recs []llmbench.Record) error {
	return f(ctx, recs)
}

func TestUsagePG(t *testing.T) {
	pool := usagePG(t)
	ctx := context.Background()
	repo := NewUsageEventRepository(pool)
	bench := NewLLMBenchmarkRepository(pool)

	var org, alice, bob uuid.UUID
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(pool.QueryRow(ctx, `INSERT INTO organizations (name, slug) VALUES ('Acme', 'acme-usage') RETURNING id`).Scan(&org))
	must(pool.QueryRow(ctx, `INSERT INTO users (email, password, full_name, org_id) VALUES ('a@x.test', 'x', 'Alice', $1) RETURNING id`, org).Scan(&alice))
	must(pool.QueryRow(ctx, `INSERT INTO users (email, password, full_name, org_id) VALUES ('b@x.test', 'x', 'Bob', $1) RETURNING id`, org).Scan(&bob))

	// Prices: seeding twice writes each row once.
	n, err := repo.SeedPrices(ctx, usage.SeedPrices())
	must(err)
	if n != len(usage.SeedPrices()) {
		t.Fatalf("seeded %d of %d", n, len(usage.SeedPrices()))
	}
	if n, _ := repo.SeedPrices(ctx, usage.SeedPrices()); n != 0 {
		t.Fatalf("reseed wrote %d rows", n)
	}
	prices, err := repo.LoadPrices(ctx)
	must(err)
	book := usage.NewBook(prices)
	if p, ok := book.Lookup(nil, "claude", "claude-sonnet-5-5", time.Now()); !ok || p.InputPerM != 2 || p.ID == uuid.Nil {
		t.Fatalf("loaded sonnet price: %+v %v", p, ok)
	}

	// An event for a task, and AI calls: one carrying the event, one found
	// through its task, one with no price.
	task := uuid.New()
	now := time.Now().UTC()
	runEv := usage.Event{ID: uuid.New(), OrgID: &org, UserID: &alice, Feature: usage.FeatureVideo, Action: "agent_run",
		AgentName: "Video Producer", ResourceType: "task", ResourceID: task.String(), ResourceName: "Summer Hiring Promo",
		TaskID: &task, Status: usage.StatusRunning, Source: usage.SourceWeb, CreatedAt: now.Add(-time.Minute)}
	other := usage.Event{ID: uuid.New(), OrgID: &org, UserID: &bob, Feature: usage.FeatureTasks, Action: "task_paused",
		ResourceType: "task", ResourceName: "Quarterly report", Status: usage.StatusSuccess, CreatedAt: now.Add(-30 * time.Second)}
	must(repo.InsertEvents(ctx, []usage.Event{runEv, other}))
	// Inserting the same backfilled event twice keeps one.
	bf := usage.Event{ID: uuid.New(), OrgID: &org, UserID: &alice, Feature: usage.FeatureTasks, Action: "task_created",
		Status: usage.StatusSuccess, BackfillKey: "task:x", CreatedAt: now.Add(-48 * time.Hour)}
	must(repo.InsertEvents(ctx, []usage.Event{bf}))
	bf.ID = uuid.New()
	must(repo.InsertEvents(ctx, []usage.Event{bf}))

	in, out, cached := 2000, 500, 1000
	rec := llmbench.New(sinkFunc(bench.InsertLLMCalls), zap.NewNop(), llmbench.Options{FlushInterval: 10 * time.Millisecond,
		Prices: book, FX: usage.NewFX(0.8)})
	evCtx := usage.WithEvent(usage.WithActor(ctx, org.String(), alice.String(), usage.SourceWeb), runEv.ID)
	rec.RecordCall(evCtx, llmbench.Call{Provider: "openai", Model: "gpt-5.4-mini",
		Usage: usageOf(in, out, cached), Start: now.Add(-50 * time.Second), End: now.Add(-49 * time.Second)})
	// Background call: no actor or event on ctx, only the task.
	bgCtx := withTask(ctx, org, task)
	rec.RecordCall(bgCtx, llmbench.Call{Provider: "workstation", Model: "ltx-2", ModelType: usage.TypeVideo,
		Units: 30, UnitType: "second", Start: now.Add(-40 * time.Second)})
	rec.RecordCall(evCtx, llmbench.Call{Provider: "midjourney", Model: "v7", ModelType: usage.TypeImage,
		Units: 1, UnitType: "image", Start: now.Add(-45 * time.Second)})
	must(rec.Close(ctx))

	must(repo.FinishEvent(ctx, usage.Finish{ID: runEv.ID, Status: usage.StatusSuccess, Quantity: usage.Float(30), Unit: "seconds"}))

	// Expected cost of the GPT call: 1000 plain × 0.75 + 1000 cached × 0.075 + 500 × 4.50, per 1M.
	wantUSD := (1000*0.75 + 1000*0.075 + 500*4.50) / 1e6

	var gotUSD, gotGBP float64
	var src string
	var ev *uuid.UUID
	var user *uuid.UUID
	var feature string
	must(pool.QueryRow(ctx, `SELECT cost_usd, cost_gbp, cost_source, usage_event_id, user_id, feature
		FROM ai_model_usage WHERE model = 'gpt-5.4-mini'`).Scan(&gotUSD, &gotGBP, &src, &ev, &user, &feature))
	if !near(gotUSD, wantUSD) || !near(gotGBP, wantUSD*0.8) || src != usage.CostCalculated || ev == nil || *ev != runEv.ID || feature != usage.FeatureVideo {
		t.Fatalf("gpt call: usd=%v gbp=%v src=%s ev=%v feature=%q", gotUSD, gotGBP, src, ev, feature)
	}
	// The background call found its event through the task, and the user too.
	must(pool.QueryRow(ctx, `SELECT cost_source, usage_event_id, user_id FROM ai_model_usage WHERE model = 'ltx-2'`).Scan(&src, &ev, &user))
	if src != usage.CostSelfHosted || ev == nil || *ev != runEv.ID || user == nil || *user != alice {
		t.Fatalf("video call: src=%s ev=%v user=%v", src, ev, user)
	}
	must(pool.QueryRow(ctx, `SELECT cost_source FROM usage_records WHERE model = 'v7'`).Scan(&src))
	if src != usage.CostMissing {
		t.Fatalf("unpriced call source %q", src)
	}

	// Jobs: Alice started one that finished, Bob one still running. Usage's
	// "jobs started / finished" and the Runs chart both count these rows.
	must(pool.QueryRow(ctx, `INSERT INTO jobs (org_id, user_id, title, status, created_at, completed_at)
		VALUES ($1, $2, 'Summer Hiring Promo', 'completed', $3, $4) RETURNING id`, org, alice, now.Add(-time.Minute), now.Add(-10*time.Second)).Scan(new(uuid.UUID)))
	must(pool.QueryRow(ctx, `INSERT INTO jobs (org_id, user_id, title, status, created_at)
		VALUES ($1, $2, 'Quarterly report', 'running', $3) RETURNING id`, org, bob, now.Add(-time.Minute)).Scan(new(uuid.UUID)))
	perDay, err := NewJobRepository(pool).FinishedPerDay(ctx, jobs.Scope{OrgID: org}, now.Add(-24*time.Hour), time.UTC)
	must(err)
	if d := perDay[now.Format("2006-01-02")]; len(perDay) != 1 || d.Completed != 1 || d.Failed != 0 {
		t.Fatalf("finished per day: %+v", perDay)
	}

	day := usage.Filter{Scope: usage.Scope{OrgID: &org}, From: now.Add(-time.Hour), To: now.Add(time.Hour), GroupBy: "day", TZ: "Europe/London"}
	mine := day
	mine.UserID = &alice

	// Summary: Alice sees her run and its cost, not Bob's pause.
	s, err := repo.Summary(ctx, mine, false)
	must(err)
	if s.TotalActions != 1 || s.AgentRuns != 1 || s.TasksRun != 1 || s.AICalls != 3 || s.UnpricedCalls != 1 || !near(*s.AICost.USD, wantUSD) {
		t.Fatalf("alice summary: %+v", s)
	}
	if s.MostCostlyModel == nil || s.MostCostlyModel.Model != "gpt-5.4-mini" || s.PlatformCost != nil || s.Previous == nil {
		t.Fatalf("alice summary models/previous: %+v", s)
	}
	s, err = repo.Summary(ctx, day, true)
	must(err)
	if s.TotalActions != 2 || s.PlatformCost == nil || !near(*s.PlatformCost.USD, wantUSD) {
		t.Fatalf("org summary: %+v", s)
	}

	// Events: newest first, filtered, with the cost of their calls.
	page, err := repo.Events(ctx, day, 1, 10)
	must(err)
	if page.Total != 2 || page.Data[0].ID != other.ID {
		t.Fatalf("events: %+v", page)
	}
	run := page.Data[1]
	if run.Status != "success" || run.DurationMs == nil || run.AICalls != 3 || !run.CostUnknown || !near(*run.Cost.USD, wantUSD) ||
		run.Description != "Ran “Summer Hiring Promo”" || run.Link != "/panel/tasks?task="+task.String() || run.UserName != "Alice" {
		t.Fatalf("run row: %+v", run)
	}
	for _, f := range []usage.Filter{
		withSearch(day, "summer"), withModel(day, "gpt-5.4-mini"), withStatus(day, "success"), withFeature(day, usage.FeatureVideo),
	} {
		p, err := repo.Events(ctx, f, 1, 10)
		must(err)
		if p.Total == 0 || p.Data[len(p.Data)-1].ID != runEv.ID {
			t.Fatalf("filter %+v: %+v", f, p)
		}
	}
	if p, _ := repo.Events(ctx, withSearch(day, "100%_"), 1, 10); p.Total != 0 {
		t.Fatalf("LIKE wildcards not escaped")
	}

	d, err := repo.Event(ctx, mine.Scope, runEv.ID)
	must(err)
	if len(d.Calls) != 3 || d.Calls[0].InputPerM == nil || *d.Calls[0].InputPerM != 0.75 {
		t.Fatalf("detail: %+v", d)
	}
	if _, err := repo.Event(ctx, usage.Scope{OrgID: &org, UserID: &bob}, runEv.ID); err != ErrUsageEventNotFound {
		t.Fatalf("bob read alice's event: %v", err)
	}

	chart, err := repo.Chart(ctx, day)
	must(err)
	if len(chart) == 0 || chart[len(chart)-1].Actions != 2 {
		t.Fatalf("chart: %+v", chart)
	}
	costs, err := repo.Costs(ctx, day)
	must(err)
	if len(costs) == 0 || !near(*costs[len(costs)-1].ByModel["gpt-5.4-mini"].USD, wantUSD) {
		t.Fatalf("costs: %+v", costs)
	}
	models, err := repo.Models(ctx, day)
	must(err)
	if len(models.Models) != 3 || len(models.ByAgent) != 1 || models.ByAgent[0].Agent != "Video Producer" {
		t.Fatalf("models: %+v", models)
	}
	users, err := repo.TopUsers(ctx, day, 5)
	must(err)
	if len(users) < 2 || users[0].UserID == nil || *users[0].UserID != alice || users[0].Email != "a@x.test" {
		t.Fatalf("top users: %+v", users)
	}

	rows := 0
	must(repo.ExportRows(ctx, day, func(e usage.EventRow, c usage.CallTotals) error {
		if e.ID == runEv.ID && (c.InputTokens != 2000 || c.Units != 31) {
			t.Fatalf("export totals: %+v", c)
		}
		rows++
		return nil
	}))
	if rows != 2 {
		t.Fatalf("exported %d rows", rows)
	}

	// History recorded before costing existed is priced once, as estimated.
	var oldID uuid.UUID
	must(pool.QueryRow(ctx, `INSERT INTO usage_records (org_id, provider, model, tokens_in, tokens_out, status, created_at)
		VALUES ($1, 'claude', 'claude-sonnet-5-5', 1000000, 0, 'success', NOW() - INTERVAL '3 days') RETURNING id`, org).Scan(&oldID))
	priced, err := repo.RepriceHistory(ctx, book, 0.8, 100)
	must(err)
	if priced != 1 {
		t.Fatalf("repriced %d", priced)
	}
	must(pool.QueryRow(ctx, `SELECT cost_usd, cost_source FROM usage_records WHERE id = $1`, oldID).Scan(&gotUSD, &src))
	if !near(gotUSD, 2.0) || src != usage.CostEstimated {
		t.Fatalf("repriced: %v %s", gotUSD, src)
	}
	if again, _ := repo.RepriceHistory(ctx, book, 0.8, 100); again != 0 {
		t.Fatalf("repriced again: %d", again)
	}
}

func near(a, b float64) bool { d := a - b; return d < 1e-9 && d > -1e-9 }

func withSearch(f usage.Filter, s string) usage.Filter  { f.Search = s; return f }
func withModel(f usage.Filter, s string) usage.Filter   { f.Model = s; return f }
func withStatus(f usage.Filter, s string) usage.Filter  { f.Status = s; return f }
func withFeature(f usage.Filter, s string) usage.Filter { f.Feature = s; return f }

func usageOf(in, out, cached int) llm.Usage {
	return llm.Usage{InputTokens: &in, OutputTokens: &out, CachedInputTokens: &cached}
}

func withTask(ctx context.Context, org, task uuid.UUID) context.Context {
	return llmtrace.WithTrace(ctx, llmtrace.TraceInfo{OrgID: org.String(), TaskID: task.String(), TraceName: "go-video-run"})
}

// Older data becomes usage history once, and only what predates live
// tracking.
func TestUsageBackfillPG(t *testing.T) {
	pool := usagePG(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var org, user, project, task, agent, run, video, blog uuid.UUID
	must(pool.QueryRow(ctx, `INSERT INTO organizations (name, slug) VALUES ('B', 'b-usage') RETURNING id`).Scan(&org))
	must(pool.QueryRow(ctx, `INSERT INTO users (email, password, full_name, org_id) VALUES ('c@x.test', 'x', 'Cleo', $1) RETURNING id`, org).Scan(&user))
	must(pool.QueryRow(ctx, `INSERT INTO projects (org_id, name) VALUES ($1, 'P') RETURNING id`, org).Scan(&project))
	must(pool.QueryRow(ctx, `INSERT INTO tasks (project_id, title, created_by, created_at) VALUES ($1, 'Old promo', $2, NOW() - INTERVAL '10 days') RETURNING id`, project, user).Scan(&task))
	must(pool.QueryRow(ctx, `INSERT INTO agents (org_id, name, role, metadata) VALUES ($1, 'Video Producer', 'Video', '{"builtin":"video_producer"}') RETURNING id`, org).Scan(&agent))
	must(pool.QueryRow(ctx, `INSERT INTO task_runs (task_id, agent_id, org_id, status, prompt, requested_by, started_at, completed_at, created_at)
		VALUES ($1, $2, $3, 'failed', 'p', $4, NOW() - INTERVAL '9 days', NOW() - INTERVAL '9 days' + INTERVAL '90 seconds', NOW() - INTERVAL '9 days') RETURNING id`,
		task, agent, org, user).Scan(&run))
	must(pool.QueryRow(ctx, `INSERT INTO video_runs (id, org_id, task_id, requested_by, topic, title, status, duration_seconds, created_at, started_at, finished_at)
		VALUES (gen_random_uuid(), $1, $2, $3, 'promo', 'Summer Promo', 'done', 45, NOW() - INTERVAL '8 days', NOW() - INTERVAL '8 days', NOW() - INTERVAL '8 days' + INTERVAL '20 minutes') RETURNING id`,
		org, task, user).Scan(&video))
	must(pool.QueryRow(ctx, `INSERT INTO blog_runs (id, org_id, triggered_by, status, topics, created_at) VALUES (gen_random_uuid(), $1, $2, 'completed', '["Hiring in 2027"]', NOW() - INTERVAL '7 days') RETURNING id`,
		org, user).Scan(&blog))
	_, err := pool.Exec(ctx, `INSERT INTO generated_images (id, org_id, created_by, prompt, provider, model, source, width, height, seed, url, duration_ms, created_at)
		VALUES (gen_random_uuid(), $1, $2, 'a red fox', 'openai', 'gpt-image-1', 'manual', 1024, 1024, 0, 'u', 900, NOW() - INTERVAL '6 days'),
		       (gen_random_uuid(), $1, $2, 'cover', 'openai', 'gpt-image-1', 'blog_cover', 1024, 1024, 0, 'u', 900, NOW() - INTERVAL '6 days')`, org, user)
	must(err)
	// A fresh database holds partitions from this month on; history needs older ones.
	must(database.EnsureUsagePartitions(ctx, pool, time.Now().AddDate(0, -1, 0)))
	_, err = pool.Exec(ctx, `INSERT INTO usage_records (org_id, task_run_id, provider, model, tokens_in, tokens_out, status, created_at)
		VALUES ($1, $2, 'openai', 'gpt-5.4-mini', 100, 50, 'success', NOW() - INTERVAL '9 days')`, org, run)
	must(err)

	b, err := os.ReadFile("../../migrations/000087_usage_tracking.up.sql")
	must(err)
	for i := 0; i < 3; i++ {
		if _, err := pool.Exec(ctx, string(b)); err != nil {
			t.Fatalf("replay %d: %v", i+1, err)
		}
	}

	// A live event now: a task created after it is not backfilled.
	_, err = pool.Exec(ctx, `INSERT INTO usage_events (org_id, user_id, feature, action, created_at) VALUES ($1, $2, 'Chat', 'chat_message', NOW() - INTERVAL '1 hour')`, org, user)
	must(err)
	_, err = pool.Exec(ctx, `INSERT INTO tasks (project_id, title, created_by) VALUES ($1, 'New', $2)`, project, user)
	must(err)
	_, err = pool.Exec(ctx, string(b))
	must(err)

	rows, err := pool.Query(ctx, `SELECT action, status, feature, resource_name, user_id = $1 FROM usage_events WHERE backfill_key IS NOT NULL ORDER BY created_at`, user)
	must(err)
	var got []string
	for rows.Next() {
		var a, s, f, n string
		var mine bool
		must(rows.Scan(&a, &s, &f, &n, &mine))
		if !mine {
			t.Fatalf("%s not attributed to its user", a)
		}
		got = append(got, a+"/"+s+"/"+f+"/"+n)
	}
	want := []string{
		"task_created/success/Tasks/Old promo",
		"agent_run/failed/Video Producer/Old promo",
		"video_generated/success/Video Producer/Summer Promo",
		"article_generated/success/Article Writer/Hiring in 2027",
		"image_generated/success/Images/a red fox",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("backfill:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	var linked bool
	must(pool.QueryRow(ctx, `SELECT r.usage_event_id = e.id AND r.user_id = $1 AND r.feature = 'Video Producer'
		FROM usage_records r JOIN usage_events e ON e.backfill_key = 'task_run:' || $2::text WHERE r.task_run_id = $2::uuid`, user, run).Scan(&linked))
	if !linked {
		t.Fatal("older call not linked to its backfilled run")
	}
}
