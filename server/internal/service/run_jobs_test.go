package service

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/executor"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/jobs/jobstest"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	wfengine "github.com/jobshout/server/internal/workflow"
)

// ---- shared: a Tasks menu on an in-memory store ----

// fastWatch: runs read their row this often for a stop from another replica.
const fastWatch = 10 * time.Millisecond

type tasksFixture struct {
	store   *jobstest.MemStore
	tracker *jobs.Tracker
	svc     *jobs.Service
	org     uuid.UUID
	user    uuid.UUID
	caller  jobs.Caller
}

func newTasks(t *testing.T) *tasksFixture {
	t.Helper()
	st := jobstest.NewMemStore()
	tr := jobs.NewTracker(st, nil, jobs.Options{})
	prev := jobs.Default()
	jobs.SetDefault(tr)
	t.Cleanup(func() {
		jobs.SetDefault(prev)
		tr.Close()
	})
	org, user := uuid.New(), uuid.New()
	return &tasksFixture{
		store: st, tracker: tr, svc: jobs.NewService(st, tr, nil), org: org, user: user,
		caller: jobs.Caller{OrgID: org, UserID: &user, Role: "member"},
	}
}

func (f *tasksFixture) job(t *testing.T, id uuid.UUID) *jobs.Job {
	t.Helper()
	f.tracker.Flush()
	j, err := f.store.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("job %s: %v", id, err)
	}
	return j
}

// ---- workflows ----

type memWorkflows struct {
	repository.WorkflowRepository
	mu   sync.Mutex
	wf   *model.Workflow
	runs map[uuid.UUID]*model.WorkflowRun
}

func (m *memWorkflows) GetByID(context.Context, uuid.UUID) (*model.Workflow, error) { return m.wf, nil }
func (m *memWorkflows) CreateRun(_ context.Context, r *model.WorkflowRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := *r
	m.runs[r.ID] = &c
	return nil
}
func (m *memWorkflows) UpdateRun(_ context.Context, r *model.WorkflowRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs[r.ID].Status = r.Status
	return nil
}
func (m *memWorkflows) GetRunByID(_ context.Context, id uuid.UUID) (*model.WorkflowRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := *m.runs[id]
	c.Outputs = map[string]string{}
	for k, v := range m.runs[id].Outputs {
		c.Outputs[k] = v
	}
	return &c, nil
}
func (m *memWorkflows) SaveRunOutputs(_ context.Context, id uuid.UUID, o map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs[id].Outputs = o
	return nil
}
func (m *memWorkflows) SetRunStatus(_ context.Context, id uuid.UUID, to string, from []string, o map[string]string, e *string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runs[id]
	for _, f := range from {
		if r.Status == f {
			r.Status = to
			if o != nil {
				r.Outputs = o
			}
			if e != nil {
				r.ErrorMessage = e
			}
			return true, nil
		}
	}
	return false, nil
}
func (m *memWorkflows) status(id uuid.UUID) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runs[id].Status
}

// gatedLauncher runs each workflow step when the test releases it.
type gatedLauncher struct {
	mu      sync.Mutex
	started []string
	release chan struct{}
}

func (g *gatedLauncher) launch(ctx context.Context, _, _ uuid.UUID, _ *model.Agent, prompt string, _ map[string]any) (string, bool, error) {
	g.mu.Lock()
	g.started = append(g.started, prompt)
	g.mu.Unlock()
	select {
	case <-g.release:
		return "done " + prompt, true, nil
	case <-ctx.Done():
		return "", true, ctx.Err()
	}
}

func (g *gatedLauncher) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.started)
}

type nopDagPersister struct{}

func (nopDagPersister) RecordStarted(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, string) error {
	return nil
}
func (nopDagPersister) RecordCompleted(context.Context, uuid.UUID, executor.Result) error { return nil }

func newWorkflowFixture(f *tasksFixture) (*workflowService, *memWorkflows, *gatedLauncher) {
	wf := &model.Workflow{ID: uuid.New(), OrgID: f.org, Name: "Weekly hiring report", Steps: []model.WorkflowStep{
		{ID: uuid.New(), Name: "research", InputTemplate: "R"},
		{ID: uuid.New(), Name: "write", InputTemplate: "W {{.Outputs.research}}", DependsOn: []string{"research"}},
		{ID: uuid.New(), Name: "send", InputTemplate: "S", DependsOn: []string{"write"}},
	}}
	repo := &memWorkflows{wf: wf, runs: map[uuid.UUID]*model.WorkflowRun{}}
	g := &gatedLauncher{release: make(chan struct{})}
	resolve := func(_ context.Context, id uuid.UUID) (*model.Agent, error) { return &model.Agent{ID: id}, nil }
	perms := func(context.Context, uuid.UUID) ([]string, error) { return nil, nil }
	eng := wfengine.NewEngine(nil, resolve, perms, nopDagPersister{}, zap.NewNop()).WithBuiltinLauncher(g.launch)
	return &workflowService{wfRepo: repo, dagEngine: eng, logger: zap.NewNop(), live: watchedRuns{every: fastWatch}}, repo, g
}

func TestWorkflowRun_RecordedAsJobAndFollowsRun(t *testing.T) {
	f := newTasks(t)
	svc, repo, g := newWorkflowFixture(f)
	run, err := svc.Execute(context.Background(), repo.wf.ID, f.org, f.user, model.ExecuteWorkflowRequest{})
	if err != nil {
		t.Fatal(err)
	}
	j := f.job(t, run.ID)
	if j.Title != "Workflow: Weekly hiring report" || j.Source != "Workflows" || j.Type != jobs.TypeWorkflow ||
		j.RunKind != RunKindWorkflow || j.RunID == nil || *j.RunID != run.ID || j.UserID == nil || *j.UserID != f.user || !j.CanPause {
		t.Fatalf("job: %+v", j)
	}

	waitFor(t, "step 1", func() bool { return g.count() == 1 })
	st, err := svc.RunState(context.Background(), f.org, run.ID)
	if err != nil || st.Status != jobs.StatusRunning || *st.Progress != 0 || st.Message != "Step 1 of 3: research" {
		t.Fatalf("state: %+v %v", st, err)
	}
	g.release <- struct{}{}
	waitFor(t, "step 2", func() bool { return g.count() == 2 })
	waitFor(t, "outputs saved", func() bool { r, _ := repo.GetRunByID(context.Background(), run.ID); return len(r.Outputs) == 1 })
	st, _ = svc.RunState(context.Background(), f.org, run.ID)
	if *st.Progress != 33 || st.Message != "Step 2 of 3: write" {
		t.Fatalf("state after step 1: %+v", st)
	}
	g.release <- struct{}{}
	g.release <- struct{}{}
	waitFor(t, "completed", func() bool { return repo.status(run.ID) == model.WorkflowRunStatusCompleted })
	st, _ = svc.RunState(context.Background(), f.org, run.ID)
	if st.Status != jobs.StatusCompleted {
		t.Fatalf("final: %+v", st)
	}
	// The reconciler copies the state onto the job.
	if err := jobs.Apply(context.Background(), f.store, f.job(t, run.ID), st); err != nil {
		t.Fatal(err)
	}
	if j := f.job(t, run.ID); j.Status != jobs.StatusCompleted {
		t.Fatalf("job status %s", j.Status)
	}

	// Another org can't read it.
	if _, err := svc.RunState(context.Background(), uuid.New(), run.ID); err == nil {
		t.Fatal("other org read the run")
	}
}

func TestWorkflowRun_StopCancelsTheStep(t *testing.T) {
	f := newTasks(t)
	svc, repo, g := newWorkflowFixture(f)
	run, _ := svc.Execute(context.Background(), repo.wf.ID, f.org, f.user, model.ExecuteWorkflowRequest{})
	waitFor(t, "step 1", func() bool { return g.count() == 1 })

	if err := svc.StopRun(context.Background(), f.org, run.ID, &f.user); err != nil {
		t.Fatal(err)
	}
	// The step is cancelled; the run stays stopped (not failed) and nothing
	// else starts.
	waitFor(t, "run goroutine gone", func() bool { svc.live.mu.Lock(); defer svc.live.mu.Unlock(); return len(svc.live.m) == 0 })
	if s := repo.status(run.ID); s != model.WorkflowRunStatusStopped {
		t.Fatalf("status %s", s)
	}
	if g.count() != 1 {
		t.Fatalf("steps started after stop: %d", g.count())
	}
	if st, _ := svc.RunState(context.Background(), f.org, run.ID); st.Status != jobs.StatusStopped {
		t.Fatalf("state %+v", st)
	}
	// Stopping a finished run is not an error.
	if err := svc.StopRun(context.Background(), f.org, run.ID, nil); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowRun_StopFromAnotherReplica(t *testing.T) {
	f := newTasks(t)
	svc, repo, g := newWorkflowFixture(f)
	run, _ := svc.Execute(context.Background(), repo.wf.ID, f.org, f.user, model.ExecuteWorkflowRequest{})
	waitFor(t, "step 1", func() bool { return g.count() == 1 })

	// Another replica's service shares the database but not the goroutine.
	other := &workflowService{wfRepo: repo, logger: zap.NewNop()}
	if err := other.StopRun(context.Background(), f.org, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "watcher cancels the run", func() bool { svc.live.mu.Lock(); defer svc.live.mu.Unlock(); return len(svc.live.m) == 0 })
	if s := repo.status(run.ID); s != model.WorkflowRunStatusStopped || g.count() != 1 {
		t.Fatalf("status %s, steps %d", s, g.count())
	}
}

func TestWorkflowRun_PauseAtNextStepThenResume(t *testing.T) {
	f := newTasks(t)
	svc, repo, g := newWorkflowFixture(f)
	run, _ := svc.Execute(context.Background(), repo.wf.ID, f.org, f.user, model.ExecuteWorkflowRequest{})
	waitFor(t, "step 1", func() bool { return g.count() == 1 })
	f.tracker.Flush()

	// Pause from the Tasks menu while step 1 runs: it finishes, step 2
	// doesn't start.
	if _, err := f.svc.Do(context.Background(), f.caller, run.ID, jobs.ActionPause); err != nil {
		t.Fatal(err)
	}
	g.release <- struct{}{}
	waitFor(t, "paused", func() bool { return repo.status(run.ID) == model.WorkflowRunStatusPaused })
	if g.count() != 1 {
		t.Fatalf("a step started after the pause: %d", g.count())
	}
	if j := f.job(t, run.ID); j.Status != jobs.StatusPaused {
		t.Fatalf("job %s", j.Status)
	}
	if st, _ := svc.RunState(context.Background(), f.org, run.ID); st.Status != jobs.StatusPaused || st.Message != "Paused after 1 of 3 steps" {
		t.Fatalf("state %+v", st)
	}

	// Resume as the Tasks menu does (claim the job, then the driver), on
	// "another replica": a fresh service reading the same rows.
	if _, ok, _ := f.store.ClaimResume(context.Background(), run.ID, &f.user); !ok {
		t.Fatal("claim")
	}
	other := &workflowService{wfRepo: repo, dagEngine: svc.dagEngine, logger: zap.NewNop(), live: watchedRuns{every: fastWatch}}
	if err := other.ResumeRun(context.Background(), f.org, run.ID, &f.user, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "step 2", func() bool { return g.count() == 2 })
	g.mu.Lock()
	second := g.started[1]
	g.mu.Unlock()
	if second != "W done R" {
		t.Fatalf("step 2 ran with %q, want step 1's output", second)
	}
	g.release <- struct{}{}
	g.release <- struct{}{}
	waitFor(t, "completed", func() bool { return repo.status(run.ID) == model.WorkflowRunStatusCompleted })
	if g.count() != 3 {
		t.Fatalf("steps run: %d, want 3 (step 1 not again)", g.count())
	}

	// Only a paused run resumes.
	err := other.ResumeRun(context.Background(), f.org, run.ID, nil, nil)
	if !IsInvalidRunTransition(err) {
		t.Fatalf("resume a completed run: %v", err)
	}
}

func TestWorkflowRun_SchedulerWithoutUser(t *testing.T) {
	f := newTasks(t)
	svc, repo, g := newWorkflowFixture(f)
	run, err := svc.Execute(context.Background(), repo.wf.ID, f.org, uuid.Nil, model.ExecuteWorkflowRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if run.TriggeredBy != nil {
		t.Fatal("uuid.Nil is not a user")
	}
	if j := f.job(t, run.ID); j.UserID != nil {
		t.Fatalf("job user %v", j.UserID)
	}
	_ = svc.StopRun(context.Background(), f.org, run.ID, nil)
	waitFor(t, "stopped", func() bool { svc.live.mu.Lock(); defer svc.live.mu.Unlock(); return len(svc.live.m) == 0 })
	_ = g
}

// ---- goals ----

type memGoalRepo struct {
	repository.GoalRepository
	mu sync.Mutex
	g  map[uuid.UUID]*model.AgentGoal
}

func (m *memGoalRepo) Create(_ context.Context, g *model.AgentGoal) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := *g
	m.g[g.ID] = &c
	return nil
}
func (m *memGoalRepo) GetByID(_ context.Context, id uuid.UUID) (*model.AgentGoal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := *m.g[id]
	return &c, nil
}
func (m *memGoalRepo) SetStatus(_ context.Context, id uuid.UUID, to string, from []string, _ *string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range from {
		if m.g[id].Status == f {
			m.g[id].Status = to
			return true, nil
		}
	}
	return false, nil
}
func (m *memGoalRepo) MarkFailed(_ context.Context, id uuid.UUID, e string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.g[id].Status, m.g[id].ErrorMsg = model.GoalStatusFailed, &e
	return nil
}
func (m *memGoalRepo) set(id uuid.UUID, fn func(*model.AgentGoal)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fn(m.g[id])
}

type oneAgent struct {
	repository.AgentRepository
	agents map[uuid.UUID]*model.Agent
}

func (o oneAgent) FindByID(_ context.Context, id uuid.UUID) (*model.Agent, error) {
	if a, ok := o.agents[id]; ok {
		return a, nil
	}
	return nil, ErrAgentNotFound
}

type noTools struct{ repository.AgentToolRepository }

func (noTools) ListByAgent(context.Context, uuid.UUID) ([]string, error) { return nil, nil }

// blockingGoals runs a goal until its ctx ends, recording the controls.
type blockingGoals struct {
	mu   sync.Mutex
	ctls []executor.GoalControl
	ctxs []context.Context
}

func (b *blockingGoals) RunGoalWith(ctx context.Context, id uuid.UUID, _ *model.Agent, _ []string, ctl executor.GoalControl) executor.GoalResult {
	b.mu.Lock()
	b.ctls = append(b.ctls, ctl)
	b.ctxs = append(b.ctxs, ctx)
	b.mu.Unlock()
	<-ctx.Done()
	return executor.GoalResult{GoalID: id, Err: ctx.Err()}
}

func (b *blockingGoals) runs() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.ctls)
}

func TestGoal_RecordedStateStopResume(t *testing.T) {
	f := newTasks(t)
	agent := &model.Agent{ID: uuid.New(), OrgID: f.org, Name: "Scout"}
	repo := &memGoalRepo{g: map[uuid.UUID]*model.AgentGoal{}}
	runner := &blockingGoals{}
	svc := &goalService{goalRepo: repo, agentRepo: oneAgent{agents: map[uuid.UUID]*model.Agent{agent.ID: agent}},
		toolPermRepo: noTools{}, autoExec: runner, logger: zap.NewNop(), live: watchedRuns{every: fastWatch}}

	g, err := svc.CreateGoal(context.Background(), f.org, agent.ID, model.CreateGoalRequest{GoalText: "Find ten candidates", StartedBy: &f.user})
	if err != nil {
		t.Fatal(err)
	}
	j := f.job(t, g.ID)
	if j.Title != "Goal: Find ten candidates" || j.Source != "Goals" || j.RunKind != RunKindGoal || *j.RunID != g.ID ||
		*j.UserID != f.user || *j.AgentID != agent.ID || !j.CanPause {
		t.Fatalf("job %+v", j)
	}
	waitFor(t, "goal running", func() bool { return runner.runs() == 1 })
	if jobs.From(runner.ctxs[0]) != g.ID || runner.ctls[0].ShouldPause == nil || runner.ctls[0].Resume {
		t.Fatal("goal should run with its job on ctx and a pause check")
	}

	// Status and progress follow the row.
	repo.set(g.ID, func(x *model.AgentGoal) {
		x.Status = model.GoalStatusExecuting
		x.Plan = []model.PlanStep{{Description: "search", Completed: true}, {Description: "shortlist"}, {Description: "email"}}
	})
	st, _ := svc.RunState(context.Background(), f.org, g.ID)
	if st.Status != jobs.StatusRunning || *st.Progress != 33 || st.Message != "Step 2 of 3: shortlist" {
		t.Fatalf("state %+v", st)
	}

	// Stop cancels the loop and marks the goal stopped.
	if err := svc.StopRun(context.Background(), f.org, g.ID, &f.user); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "loop cancelled", func() bool { return runner.ctxs[0].Err() != nil })
	if !stoppedByUser(runner.ctxs[0]) {
		t.Fatal("cancel cause should be a stop")
	}
	if st, _ := svc.RunState(context.Background(), f.org, g.ID); st.Status != jobs.StatusStopped {
		t.Fatalf("state %+v", st)
	}

	// Only a paused goal resumes.
	if err := svc.ResumeRun(context.Background(), f.org, g.ID, nil, nil); !IsInvalidRunTransition(err) {
		t.Fatalf("resume stopped goal: %v", err)
	}
	repo.set(g.ID, func(x *model.AgentGoal) { x.Status = model.GoalStatusPaused })
	if st, _ := svc.RunState(context.Background(), f.org, g.ID); st.Status != jobs.StatusPaused || st.Message != "Paused after 1 of 3 steps" {
		t.Fatalf("paused state %+v", st)
	}
	if err := svc.ResumeRun(context.Background(), f.org, g.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resumed loop", func() bool { return runner.runs() == 2 })
	if !runner.ctls[1].Resume || repo.g[g.ID].Status != model.GoalStatusExecuting {
		t.Fatal("resume should continue the saved plan")
	}
	if err := svc.ResumeRun(context.Background(), f.org, g.ID, nil, nil); !IsInvalidRunTransition(err) {
		t.Fatalf("second resume: %v", err)
	}
	_ = svc.StopRun(context.Background(), f.org, g.ID, nil)
}

// ---- sprint (multi-agent) jobs ----

type memMultiAgent struct {
	repository.MultiAgentRepository
	mu sync.Mutex
	j  map[uuid.UUID]*model.MultiAgentJob
}

func (m *memMultiAgent) Create(_ context.Context, j *model.MultiAgentJob) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := *j
	m.j[j.ID] = &c
	return nil
}
func (m *memMultiAgent) GetByID(_ context.Context, id uuid.UUID) (*model.MultiAgentJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := *m.j[id]
	return &c, nil
}
func (m *memMultiAgent) set(id uuid.UUID, fn func(*model.MultiAgentJob)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.j[id].Status != model.MultiAgentStatusStopped {
		fn(m.j[id])
	}
	return nil
}
func (m *memMultiAgent) UpdateStatus(_ context.Context, id uuid.UUID, s string) error {
	return m.set(id, func(j *model.MultiAgentJob) { j.Status = s })
}
func (m *memMultiAgent) UpdatePlanOutput(_ context.Context, id uuid.UUID, o string) error {
	return m.set(id, func(j *model.MultiAgentJob) { j.PlanOutput = &o })
}
func (m *memMultiAgent) UpdateExecOutput(_ context.Context, id uuid.UUID, o string) error {
	return m.set(id, func(j *model.MultiAgentJob) { j.ExecOutput = &o })
}
func (m *memMultiAgent) UpdateReviewOutput(_ context.Context, id uuid.UUID, o string, a bool) error {
	return m.set(id, func(j *model.MultiAgentJob) { j.ReviewOutput, j.Approved = &o, &a })
}
func (m *memMultiAgent) IncrementIteration(_ context.Context, id uuid.UUID) error {
	return m.set(id, func(j *model.MultiAgentJob) { j.Iterations++ })
}
func (m *memMultiAgent) MarkCompleted(_ context.Context, id uuid.UUID) error {
	return m.set(id, func(j *model.MultiAgentJob) { j.Status = model.MultiAgentStatusCompleted })
}
func (m *memMultiAgent) MarkFailed(_ context.Context, id uuid.UUID, e string) error {
	return m.set(id, func(j *model.MultiAgentJob) { j.Status, j.ErrorMsg = model.MultiAgentStatusFailed, &e })
}
func (m *memMultiAgent) SetStatus(_ context.Context, id uuid.UUID, to string, from []string, _ *string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range from {
		if m.j[id].Status == f {
			m.j[id].Status = to
			return true, nil
		}
	}
	return false, nil
}
func (m *memMultiAgent) status(id uuid.UUID) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.j[id].Status
}

// phaseGoals answers each role's goal when the test releases it.
type phaseGoals struct {
	mu       sync.Mutex
	roles    map[uuid.UUID]string
	calls    []string
	prompts  []string
	goals    *memGoalRepo
	release  chan struct{}
	approved bool
}

func (p *phaseGoals) RunGoal(ctx context.Context, goalID uuid.UUID, agent *model.Agent, _ []string) executor.GoalResult {
	role := p.roles[agent.ID]
	g, _ := p.goals.GetByID(ctx, goalID)
	p.mu.Lock()
	p.calls = append(p.calls, role)
	p.prompts = append(p.prompts, g.GoalText)
	p.mu.Unlock()
	select {
	case <-p.release:
	case <-ctx.Done():
		return executor.GoalResult{Err: ctx.Err()}
	}
	out := role + " output"
	if role == "reviewer" {
		out = `{"approved": true, "feedback": "ok"}`
	}
	return executor.GoalResult{Reflection: out}
}

func (p *phaseGoals) seen() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string{}, p.calls...)
}

func newSprintFixture(f *tasksFixture) (*multiAgentService, *memMultiAgent, *phaseGoals, model.RunMultiAgentRequest) {
	pl, ex, rv := uuid.New(), uuid.New(), uuid.New()
	agents := map[uuid.UUID]*model.Agent{
		pl: {ID: pl, OrgID: f.org}, ex: {ID: ex, OrgID: f.org}, rv: {ID: rv, OrgID: f.org},
	}
	goals := &memGoalRepo{g: map[uuid.UUID]*model.AgentGoal{}}
	runner := &phaseGoals{roles: map[uuid.UUID]string{pl: "planner", ex: "executor", rv: "reviewer"}, goals: goals, release: make(chan struct{})}
	repo := &memMultiAgent{j: map[uuid.UUID]*model.MultiAgentJob{}}
	svc := &multiAgentService{repo: repo, agentRepo: oneAgent{agents: agents}, toolPermRepo: noTools{},
		goalRepo: goals, autoExec: runner, logger: zap.NewNop(), live: watchedRuns{every: fastWatch}}
	req := model.RunMultiAgentRequest{TaskPrompt: "Draft the Q3 hiring plan", PlannerID: pl, ExecutorID: ex, ReviewerID: rv, StartedBy: &f.user}
	return svc, repo, runner, req
}

func TestSprintJob_RecordedPauseBetweenPhasesResume(t *testing.T) {
	f := newTasks(t)
	svc, repo, runner, req := newSprintFixture(f)
	job, err := svc.RunJob(context.Background(), f.org, req)
	if err != nil {
		t.Fatal(err)
	}
	j := f.job(t, job.ID)
	if j.Title != "Sprint job: Draft the Q3 hiring plan" || j.Source != "Sprints" || j.RunKind != RunKindMultiAgent ||
		*j.RunID != job.ID || *j.UserID != f.user || !j.CanPause {
		t.Fatalf("job %+v", j)
	}

	waitFor(t, "planner", func() bool { return len(runner.seen()) == 1 })
	runner.release <- struct{}{}
	waitFor(t, "executor", func() bool { return len(runner.seen()) == 2 })
	st, _ := svc.RunState(context.Background(), f.org, job.ID)
	if st.Status != jobs.StatusRunning || *st.Progress != 20 || st.Message != "Executing the plan (round 1 of 2)" {
		t.Fatalf("state %+v", st)
	}

	// Pause while the executor works: it finishes, the review waits.
	if _, err := f.svc.Do(context.Background(), f.caller, job.ID, jobs.ActionPause); err != nil {
		t.Fatal(err)
	}
	runner.release <- struct{}{}
	waitFor(t, "paused", func() bool { return repo.status(job.ID) == model.MultiAgentStatusPaused })
	jp := f.job(t, job.ID)
	if jp.Status != jobs.StatusPaused || len(jp.Checkpoint) == 0 {
		t.Fatalf("job at pause: %+v", jp)
	}
	var cp maCheckpoint
	if err := json.Unmarshal(jp.Checkpoint, &cp); err != nil || cp.Phase != maPhaseReview || cp.ExecOutput != "executor output" || cp.Plan != "planner output" {
		t.Fatalf("checkpoint %+v %v", cp, err)
	}
	if got := runner.seen(); len(got) != 2 {
		t.Fatalf("phases run before pause: %v", got)
	}

	// Resume (as the Tasks menu does: claim, then the driver's Resume).
	cpRaw, ok, _ := f.store.ClaimResume(context.Background(), job.ID, &f.user)
	if !ok {
		t.Fatal("claim")
	}
	if err := svc.ResumeRun(context.Background(), f.org, job.ID, &f.user, cpRaw); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "reviewer", func() bool { return len(runner.seen()) == 3 })
	if got := runner.seen(); got[2] != "reviewer" {
		t.Fatalf("resumed at %v, want the review", got)
	}
	runner.mu.Lock()
	reviewPrompt := runner.prompts[2]
	runner.mu.Unlock()
	if !containsAll(reviewPrompt, "planner output", "executor output") {
		t.Fatalf("review lost earlier phases: %s", reviewPrompt)
	}
	runner.release <- struct{}{}
	waitFor(t, "completed", func() bool { return repo.status(job.ID) == model.MultiAgentStatusCompleted })
	if got := runner.seen(); len(got) != 3 {
		t.Fatalf("phases run in all: %v (nothing redone)", got)
	}
	if repo.j[job.ID].Iterations != 1 {
		t.Fatalf("iterations %d", repo.j[job.ID].Iterations)
	}
}

func TestSprintJob_StopCancelsPhase(t *testing.T) {
	f := newTasks(t)
	svc, repo, runner, req := newSprintFixture(f)
	job, _ := svc.RunJob(context.Background(), f.org, req)
	waitFor(t, "planner", func() bool { return len(runner.seen()) == 1 })
	if err := svc.StopRun(context.Background(), f.org, job.ID, &f.user); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "loop ended", func() bool { svc.live.mu.Lock(); defer svc.live.mu.Unlock(); return len(svc.live.m) == 0 })
	if s := repo.status(job.ID); s != model.MultiAgentStatusStopped {
		t.Fatalf("status %s", s)
	}
	if len(runner.seen()) != 1 {
		t.Fatalf("phases after stop: %v", runner.seen())
	}
	if err := svc.ResumeRun(context.Background(), f.org, job.ID, nil, nil); !IsInvalidRunTransition(err) {
		t.Fatalf("resume stopped: %v", err)
	}
}

// The scheduler runs a job under its own tracked job: no second task, and
// its Stop (a cancel with jobs.ErrStopped) stops the job.
func TestSprintJob_SyncUnderCallerJob(t *testing.T) {
	f := newTasks(t)
	svc, repo, runner, req := newSprintFixture(f)
	ctx, callerJob, finish := jobs.Track(context.Background(), jobs.Spec{OrgID: f.org, UserID: &f.user, Title: "Schedule: plan"})
	done := make(chan *model.MultiAgentJob, 1)
	go func() {
		j, _ := svc.RunJobSync(ctx, f.org, req)
		done <- j
	}()
	waitFor(t, "planner", func() bool { return len(runner.seen()) == 1 })
	f.tracker.Flush()
	if _, err := f.svc.Do(context.Background(), f.caller, callerJob, jobs.ActionStop); err != nil {
		t.Fatal(err)
	}
	var j *model.MultiAgentJob
	select {
	case j = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("sync job didn't stop")
	}
	finish(ctx.Err(), nil)
	if repo.status(j.ID) != model.MultiAgentStatusStopped {
		t.Fatalf("status %s", repo.status(j.ID))
	}
	f.tracker.Flush()
	if _, err := f.store.Get(context.Background(), j.ID); err == nil {
		t.Fatal("a job the caller tracks must not get a second task")
	}
}

func containsAll(s string, subs ...string) bool {
	for _, x := range subs {
		if !strings.Contains(s, x) {
			return false
		}
	}
	return true
}
