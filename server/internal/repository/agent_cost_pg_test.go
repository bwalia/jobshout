package repository

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentcost"
	"github.com/jobshout/server/internal/llmbench"
	"github.com/jobshout/server/internal/usage"
)

// An agent's runs on its page, read from the same rows as the Usage tab:
//
//	USAGE_TEST_DATABASE_URL=<postgres URL of a throwaway server> go test ./internal/repository -run AgentCostPG
func TestAgentCostPG(t *testing.T) {
	pool := usagePG(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var org, alice, bob, project uuid.UUID
	must(pool.QueryRow(ctx, `INSERT INTO organizations (name, slug) VALUES ('Acme', 'acme-agentcost') RETURNING id`).Scan(&org))
	must(pool.QueryRow(ctx, `INSERT INTO users (email, password, full_name, org_id) VALUES ('a@x.test', 'x', 'Alice', $1) RETURNING id`, org).Scan(&alice))
	must(pool.QueryRow(ctx, `INSERT INTO users (email, password, full_name, org_id) VALUES ('b@x.test', 'x', 'Bob', $1) RETURNING id`, org).Scan(&bob))
	must(pool.QueryRow(ctx, `INSERT INTO projects (org_id, name) VALUES ($1, 'p') RETURNING id`, org).Scan(&project))
	agent, otherAgent := uuid.New(), uuid.New()
	_, err := pool.Exec(ctx, `INSERT INTO agents (id, org_id, name, role) VALUES ($1, $3, 'Video Producer', 'r'), ($2, $3, 'Other', 'r')`,
		agent, otherAgent, org)
	must(err)

	repo := NewUsageEventRepository(pool)
	store := NewAgentCostRepository(pool)
	bench := NewLLMBenchmarkRepository(pool)
	_, err = repo.SeedPrices(ctx, usage.SeedPrices())
	must(err)
	prices, err := repo.LoadPrices(ctx)
	must(err)
	rec := llmbench.New(sinkFunc(bench.InsertLLMCalls), zap.NewNop(), llmbench.Options{FlushInterval: 10 * time.Millisecond,
		Prices: usage.NewBook(prices), FX: usage.NewFX(0.8)})

	now := time.Now().UTC()
	// newRun makes a task with launch values, its run event (agent_id from
	// the task's agent when not given) and calls.
	newRun := func(user uuid.UUID, agentID uuid.UUID, length string, at time.Time, status string, setAgent bool) (uuid.UUID, uuid.UUID) {
		t.Helper()
		task := uuid.New()
		_, err := pool.Exec(ctx, `INSERT INTO tasks (id, project_id, title, assigned_agent_id, metadata)
			VALUES ($1, $2, 'Video '||$4, $3, jsonb_build_object('launch_values', jsonb_build_object('length', $4::text)))`,
			task, project, agentID, length)
		must(err)
		ev := usage.Event{ID: uuid.New(), OrgID: &org, UserID: &user, Feature: "Video Producer", Action: "agent_run",
			AgentName: "Video Producer", ResourceType: "task", ResourceName: "Video " + length, TaskID: &task,
			Status: status, Source: usage.SourceWeb, CreatedAt: at}
		if setAgent {
			ev.AgentID = &agentID
		}
		must(repo.InsertEvents(ctx, []usage.Event{ev}))
		return task, ev.ID
	}
	call := func(evID uuid.UUID, stage, provider, model string, in, out int, at time.Time) {
		c := usage.WithEvent(usage.WithActor(ctx, org.String(), "", usage.SourceWeb), evID)
		rec.RecordCall(c, llmbench.Call{Provider: provider, Model: model, Stage: stage,
			Usage: usageOf(in, out, 0), Start: at, End: at.Add(time.Second)})
	}

	// Alice: two finished runs and one running; Bob one run; another agent one.
	t1, e1 := newRun(alice, agent, "60", now.Add(-3*time.Hour), usage.StatusSuccess, true)
	call(e1, "video_script", "openai", "gpt-5.4-mini", 1_000_000, 0, now.Add(-3*time.Hour+time.Minute)) // $0.75
	_, e2 := newRun(alice, agent, "120", now.Add(-2*time.Hour), usage.StatusSuccess, false)             // agent from the task
	call(e2, "video_script", "openai", "gpt-5.4-mini", 2_000_000, 0, now.Add(-2*time.Hour+time.Minute)) // $1.50
	call(e2, "", "midjourney", "v7", 0, 0, now.Add(-2*time.Hour+2*time.Minute))                         // unpriced
	_, e3 := newRun(alice, agent, "30", now.Add(-time.Hour), usage.StatusRunning, true)
	call(e3, "video_script", "openai", "gpt-5.4-mini", 0, 100_000, now.Add(-time.Hour+time.Minute)) // $0.45
	_, eb := newRun(bob, agent, "60", now.Add(-90*time.Minute), usage.StatusSuccess, true)
	call(eb, "video_script", "openai", "gpt-5.4-mini", 4_000_000, 0, now.Add(-89*time.Minute)) // $3.00
	_, eo := newRun(alice, otherAgent, "60", now.Add(-time.Hour), usage.StatusSuccess, true)
	call(eo, "", "openai", "gpt-5.4-mini", 8_000_000, 0, now.Add(-59*time.Minute))
	must(rec.Close(ctx))

	// A second event of run 1's task (its video finishing) with a call of its
	// own: still run 1's cost.
	vidEv := usage.Event{ID: uuid.New(), OrgID: &org, UserID: &alice, Feature: "Video Producer", Action: "video_generated",
		TaskID: &t1, Status: usage.StatusSuccess, CreatedAt: now.Add(-170 * time.Minute)}
	must(repo.InsertEvents(ctx, []usage.Event{vidEv}))
	rec2 := llmbench.New(sinkFunc(bench.InsertLLMCalls), zap.NewNop(), llmbench.Options{FlushInterval: 10 * time.Millisecond,
		Prices: usage.NewBook(prices), FX: usage.NewFX(0.8)})
	rec2.RecordCall(usage.WithEvent(ctx, vidEv.ID), llmbench.Call{Provider: "workstation", Model: "ltx-2",
		ModelType: usage.TypeVideo, Units: 60, UnitType: "second", Stage: "video_render", Start: now.Add(-170 * time.Minute)})
	must(rec2.Close(ctx))

	aliceScope := usage.Scope{OrgID: &org, UserID: &alice}

	// The event found its agent through its task.
	var got *uuid.UUID
	must(pool.QueryRow(ctx, `SELECT agent_id FROM usage_events WHERE id = $1`, e2).Scan(&got))
	if got == nil || *got != agent {
		t.Fatalf("agent_id from the task: %v", got)
	}

	// Past runs: Alice's finished runs only, newest first, with launch values.
	past, err := store.PastRuns(ctx, aliceScope, agent, 20)
	must(err)
	if len(past) != 2 || past[0].EventID != e2 || past[0].Values["length"] != "120" || past[1].EventID != e1 {
		t.Fatalf("past runs: %+v", past)
	}
	var unpriced, calls int
	var usd float64
	for _, c := range past[0].Calls {
		unpriced += c.Unpriced
		calls += c.Calls
		usd += c.USD
	}
	if calls != 2 || unpriced != 1 || !near(usd, 1.50) {
		t.Fatalf("run 2 calls: %+v", past[0].Calls)
	}
	if len(past[1].Calls) != 2 { // the script, and the render filed under the video's event
		t.Fatalf("run 1 calls: %+v", past[1].Calls)
	}

	// The latest run is the running one; its live cost and current model.
	run, err := store.Run(ctx, aliceScope, agent, nil)
	must(err)
	if run == nil || run.EventID != e3 || run.Status != usage.StatusRunning || run.EndedAt != nil || !near(*run.Cost.USD, 0.45) ||
		!near(*run.Cost.GBP, 0.45*0.8) || len(run.Models) != 1 || run.Models[0].OutputTokens != 100_000 {
		t.Fatalf("latest run: %+v", run)
	}
	// One run by its task: the receipt, with both of its events' calls.
	run, err = store.Run(ctx, aliceScope, agent, &t1)
	must(err)
	if run == nil || run.EventID != e1 || run.Calls != 2 || !near(*run.Cost.USD, 0.75) || run.EndedAt == nil || run.DurationMs == nil {
		t.Fatalf("run 1: %+v", run)
	}
	var render *agentcost.RunModel
	for i := range run.Models {
		if run.Models[i].Stage == "video_render" {
			render = &run.Models[i]
		}
	}
	if render == nil || render.Units != 60 || !render.SelfHosted {
		t.Fatalf("render line: %+v", run.Models)
	}
	// Bob's run is not Alice's to see.
	if run, err := store.Run(ctx, usage.Scope{OrgID: &org, UserID: &bob}, agent, &t1); err != nil || run != nil {
		t.Fatalf("bob read alice's run: %+v %v", run, err)
	}

	// Stats: Alice's three runs of this agent today.
	loc := time.UTC
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	q := agentcost.StatsQuery{Scope: aliceScope, AgentID: agent, From: now.Add(-24 * time.Hour), To: now.Add(time.Hour),
		Today: now.Add(-24 * time.Hour), Month: now.Add(-24 * time.Hour), Days: today.AddDate(0, 0, -29), TZ: "UTC"}
	st, err := store.Stats(ctx, q)
	must(err)
	if st.Runs != 3 || st.RunsThisMonth != 3 || st.Unpriced != 1 || !near(*st.Total.USD, 0.75+1.50+0.45) ||
		!near(*st.Average.USD, (0.75+1.50+0.45)/3) || !near(*st.Today.USD, 2.70) || !near(*st.Month.GBP, 2.70*0.8) {
		t.Fatalf("stats: %+v total=%v", st, *st.Total.USD)
	}
	// The last finished run (the running one isn't finished).
	if st.LastRun == nil || !near(*st.LastRun.USD, 1.50) {
		t.Fatalf("last run: %+v", st.LastRun)
	}
	if len(st.ByModel) != 3 || st.ByModel[0].Model != "gpt-5.4-mini" || st.ByModel[0].Calls != 3 {
		t.Fatalf("by model: %+v", st.ByModel)
	}
	var dayTotal float64
	for _, d := range st.Daily {
		dayTotal += *d.Cost.USD
	}
	if len(st.Daily) == 0 || !near(dayTotal, 2.70) {
		t.Fatalf("daily: %+v", st.Daily)
	}

	// The org (an admin's view) includes Bob's run.
	st, err = store.Stats(ctx, agentcost.StatsQuery{Scope: usage.Scope{OrgID: &org}, AgentID: agent,
		From: q.From, To: q.To, Today: q.Today, Month: q.Month, TZ: "UTC"})
	must(err)
	if st.Runs != 4 || !near(*st.Total.USD, 2.70+3.00) {
		t.Fatalf("org stats: %+v", st)
	}

	// The same calls, summed by the Usage tab for this agent, agree.
	f := usage.Filter{Scope: aliceScope, From: q.From, To: q.To, Agent: agent.String(), TZ: "UTC"}
	page, err := repo.Events(ctx, f, 1, 50)
	must(err)
	// Alice's three runs, and the video run 1 finished: every event of the
	// agent's tasks is the agent's.
	if page.Total != 4 {
		t.Fatalf("usage tab filtered by agent id: %d events", page.Total)
	}
	var tabUSD float64
	for _, e := range page.Data {
		if e.Cost.USD != nil {
			tabUSD += *e.Cost.USD
		}
	}
	if !near(tabUSD, 0.75+1.50+0.45) {
		t.Fatalf("usage tab cost %v, agent page %v", tabUSD, 0.75+1.50+0.45)
	}
}
