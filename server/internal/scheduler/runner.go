// Package scheduler provides a background cron dispatcher that executes
// due model.ScheduledTask rows. Tasks of type "blog" trigger the article
// pipeline — including runs that discover their own trending topic — and
// everything else routes to the existing WorkflowService/ExecutionService
// paths.
//
// The dispatcher ticks every 30s. That cadence matches typical "run every
// hour / run every Monday" schedules with negligible overhead, without
// requiring a full-cron-engine design.
package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/agentschema"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/marketingemail"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/orgroute"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/service"
	"github.com/jobshout/server/internal/usage"
)

// TickInterval is how often the dispatcher sweeps for due tasks.
const TickInterval = 30 * time.Second

// Runner is the cron dispatcher. It is started from main.go and runs
// until its context is cancelled.
type Runner struct {
	repo           repository.SchedulerRepository
	blogSvc        service.BlogService
	workflows      service.WorkflowService
	execs          service.ExecutionService
	multiAgents    service.MultiAgentService
	career         service.CareerService
	marketingEmail marketingemail.Runner
	agents         AgentFinder
	parser         cron.Parser
	logger         *zap.Logger
	// runNowWait is how long Run now waits for a run to finish before
	// answering that it is still going (it carries on in the background).
	runNowWait time.Duration
}

// RunNowWait is how long a manual run is waited for before Run now answers
// that it is still running. Under the 30s request deadline on purpose.
const RunNowWait = 20 * time.Second

// NewRunner wires the Runner. blogSvc / multiAgents may be nil — tasks of
// those types will be skipped with a clear warning rather than crashing.
func NewRunner(
	repo repository.SchedulerRepository,
	blogSvc service.BlogService,
	workflows service.WorkflowService,
	execs service.ExecutionService,
	multiAgents service.MultiAgentService,
	logger *zap.Logger,
) *Runner {
	return &Runner{
		repo:        repo,
		blogSvc:     blogSvc,
		workflows:   workflows,
		execs:       execs,
		multiAgents: multiAgents,
		// Standard 5-field cron spec ("0 9 * * 1") is what users know from
		// crontabs; the library also supports descriptors like @daily.
		parser:     cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor),
		logger:     logger,
		runNowWait: RunNowWait,
	}
}

// WithCareer enables scheduled portal scans (task_type career_scan).
func (r *Runner) WithCareer(svc service.CareerService) *Runner {
	r.career = svc
	return r
}

// WithMarketingEmail enables scheduled marketing email runs (task_type
// marketing_email, or kind/tag markers).
func (r *Runner) WithMarketingEmail(run marketingemail.Runner) *Runner {
	r.marketingEmail = run
	return r
}

// AgentFinder looks up the agent a schedule names.
type AgentFinder interface {
	FindByID(ctx context.Context, id uuid.UUID) (*model.Agent, error)
}

// WithAgents lets a schedule for a specialist run the specialist's own work
// (agentmodule.Module.RunScheduled) instead of a prompt.
func (r *Runner) WithAgents(agents AgentFinder) *Runner {
	r.agents = agents
	return r
}

// Start blocks until ctx is cancelled. Usually launched with `go runner.Start(ctx)`.
func (r *Runner) Start(ctx context.Context) {
	r.logger.Info("scheduler: runner started", zap.Duration("tick", TickInterval))
	t := time.NewTicker(TickInterval)
	defer t.Stop()

	// Fire immediately once so freshly-due tasks don't wait a full tick.
	r.tick(ctx)

	for {
		select {
		case <-ctx.Done():
			r.logger.Info("scheduler: runner stopping", zap.Error(ctx.Err()))
			return
		case <-t.C:
			r.tick(ctx)
		}
	}
}

func (r *Runner) tick(ctx context.Context) {
	tasks, err := r.repo.ListDueTasks(ctx)
	if err != nil {
		r.logger.Error("scheduler: list due tasks failed", zap.Error(err))
		return
	}
	if len(tasks) == 0 {
		return
	}

	r.logger.Info("scheduler: dispatching due tasks", zap.Int("count", len(tasks)))
	for i := range tasks {
		// Claim the task before dispatching it. Due tasks are selected by
		// next_run_at <= NOW(), and the run itself is asynchronous, so a task
		// that outlives one tick was being selected again on the next one —
		// and the one after that. A career_apply run takes minutes against a
		// 30s tick, which meant dozens of overlapping runs racing each other
		// and multiplying the model spend. Fast tasks hid this because they
		// finished inside a single tick.
		//
		// Pushing next_run_at forward here makes the claim atomic enough for a
		// single runner: the next tick no longer sees the task. runOne still
		// advances it properly on completion.
		if !r.claim(ctx, tasks[i]) {
			continue
		}
		// Spawn per-task so a slow LLM call can't block the tick loop.
		go r.runOne(ctx, tasks[i])
	}
}

// claim pushes next_run_at past the point where the next tick would re-select
// the task, and reports whether this runner should dispatch it.
//
// It is a compare-and-set because every API replica runs a scheduler: two
// replicas listing the same due task both used to dispatch it, and a trending
// article schedule wrote the same topic twice. The replica that loses the
// update skips the task. A database error is logged and still dispatches: a
// possible duplicate is better than dropping the run.
func (r *Runner) claim(ctx context.Context, t model.ScheduledTask) bool {
	next, err := r.computeNextRun(t)
	if err != nil || next == nil {
		// No computable next run (one-shot, or a bad expression). runOne's
		// scheduleNext handles both; hold it off for one tick meanwhile.
		hold := time.Now().Add(TickInterval)
		next = &hold
	}
	won, err := r.repo.ClaimTask(ctx, t.ID, t.NextRunAt, *next)
	if err != nil {
		r.logger.Error("scheduler: claim task failed — it may run twice",
			zap.String("task_id", t.ID.String()), zap.Error(err))
		return true
	}
	if !won {
		r.logger.Info("scheduler: task claimed by another runner",
			zap.String("task_id", t.ID.String()))
	}
	return won
}

func (r *Runner) runOne(ctx context.Context, t model.ScheduledTask) {
	log := r.logger.With(
		zap.String("task_id", t.ID.String()),
		zap.String("name", t.Name),
	)
	// runOne is its own goroutine: a panic in one task must not stop the
	// server and every other schedule with it.
	defer func() {
		if rec := recover(); rec != nil {
			log.Error("scheduler: task panicked", zap.Any("panic", rec), zap.Stack("stack"))
		}
	}()
	log.Info("scheduler: running scheduled task")

	// An automatic run is a usage event of its own (a manual Run now is
	// recorded with its request); the model calls it makes are linked to it.
	evCtx, eventID := usage.Begin(ctx, usage.Event{
		OrgID:        usage.ParseID(t.OrgID.String()),
		Feature:      usage.FeatureSchedules,
		Action:       "schedule_run",
		ResourceType: "schedule",
		ResourceID:   t.ID.String(),
		ResourceName: t.Name,
		Source:       usage.SourceScheduler,
		Metadata:     map[string]any{"task_type": t.TaskType},
	})
	runRec, dispatchErr := r.execute(evCtx, t, log)
	fin := usage.Finish{ID: eventID, Status: usage.StatusSuccess}
	if dispatchErr != nil {
		fin.Status, fin.Error = usage.StatusFailed, dispatchErr.Error()
	}
	usage.End(fin)
	if err := r.repo.CreateRun(ctx, runRec); err != nil {
		log.Error("scheduler: persist run failed", zap.Error(err))
	}

	// Advance the task: increment count + compute next_run_at.
	if err := r.repo.IncrementRunCount(ctx, t.ID); err != nil {
		log.Error("scheduler: increment run count failed", zap.Error(err))
	}
	if errors.Is(dispatchErr, errTaskMisconfigured) {
		r.pauseMisconfigured(ctx, t, log)
		return
	}
	r.scheduleNext(ctx, t, log)
}

// RunNow fires a schedule once through the same dispatch path as the cron
// tick, without claiming the task or moving next_run_at / status. Operators
// use this from the panel to test a schedule without waiting for the next
// tick or burning a one-shot.
//
// The run is not tied to the request: it carries on in the background
// (stoppable from Tasks) and RunNow waits up to runNowWait for it. A run
// still going is returned with status "running" and its job id; its record
// is written when it finishes. Before, the run used the request's context
// and anything slower than the 30s request deadline was cut off.
func (r *Runner) RunNow(ctx context.Context, t model.ScheduledTask) (*model.ScheduledTaskRun, error) {
	log := r.logger.With(
		zap.String("task_id", t.ID.String()),
		zap.String("name", t.Name),
		zap.String("trigger", "manual"),
	)
	log.Info("scheduler: manual run-once")

	runRec := newRunRecord(t)
	type outcome struct{ err error }
	done := make(chan outcome, 1)
	// Keeps the request's values (org, user, usage event) but not its
	// cancellation or deadline.
	bg := context.WithoutCancel(ctx)
	started := make(chan struct{})
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				log.Error("scheduler: manual run panicked", zap.Any("panic", rec), zap.Stack("stack"))
				done <- outcome{err: fmt.Errorf("scheduler: run panicked: %v", rec)}
			}
		}()
		dispatchErr := r.executeInto(bg, t, runRec, log, started)
		if err := r.repo.CreateRun(bg, runRec); err != nil {
			log.Error("scheduler: persist run failed", zap.Error(err))
			if dispatchErr == nil {
				dispatchErr = fmt.Errorf("persist run: %w", err)
			}
		}
		// Count the run for history, but leave cadence alone — a manual test
		// must not skip the next cron fire or mark a one-shot completed.
		if err := r.repo.IncrementRunCount(bg, t.ID); err != nil {
			log.Error("scheduler: increment run count failed", zap.Error(err))
		}
		done <- outcome{err: dispatchErr}
	}()

	wait := time.NewTimer(r.runNowWait)
	defer wait.Stop()
	select {
	case o := <-done:
		return runRec, o.err
	case <-wait.C:
		<-started // the record's job id is set before dispatch begins
		log.Info("scheduler: manual run still going; carrying on in the background")
		return snapshotRunning(runRec), nil
	}
}

// snapshotRunning is what Run now answers for a run still going.
func snapshotRunning(rec *model.ScheduledTaskRun) *model.ScheduledTaskRun {
	return &model.ScheduledTaskRun{
		ID:              rec.ID,
		ScheduledTaskID: rec.ScheduledTaskID,
		Status:          "running",
		StartedAt:       rec.StartedAt,
		JobID:           rec.JobID,
	}
}

func newRunRecord(t model.ScheduledTask) *model.ScheduledTaskRun {
	started := time.Now()
	return &model.ScheduledTaskRun{
		ID:              uuid.New(),
		ScheduledTaskID: t.ID,
		Status:          "running",
		StartedAt:       &started,
	}
}

// execute dispatches one scheduled task and returns the finished run record.
// Callers own persistence and schedule advancement.
func (r *Runner) execute(ctx context.Context, t model.ScheduledTask, log *zap.Logger) (*model.ScheduledTaskRun, error) {
	runRec := newRunRecord(t)
	err := r.executeInto(ctx, t, runRec, log, nil)
	return runRec, err
}

// executeInto dispatches t, filling runRec. started (optional) is closed
// once runRec.JobID is set, before the dispatch itself.
//
// Every run is a job in the Tasks menu:
//   - work the scheduler waits for (an agent, multi-agent, career runs) runs
//     under jobs.Track, so Stop cancels it;
//   - an article or marketing email is only queued here; its job is linked
//     to that run and follows it (status, Stop and Pause come from the
//     specialist);
//   - a workflow run records its own job in the workflow service.
func (r *Runner) executeInto(ctx context.Context, t model.ScheduledTask, runRec *model.ScheduledTaskRun, log *zap.Logger, started chan<- struct{}) error {
	signal := func() {
		if started != nil {
			close(started)
			started = nil
		}
	}
	defer signal()

	// Every model call a schedule makes is the org's: tagged so it gets the
	// org's access check and counts toward its allowance (career apply
	// called the model without an org, so it was never checked).
	if t.OrgID != uuid.Nil {
		ctx = orgroute.WithOrg(ctx, t.OrgID)
	}

	spec := scheduleJob(t)
	var err error
	switch {
	case isBlogTask(t):
		jctx, id := jobs.Start(ctx, spec)
		runRec.JobID = &id
		signal()
		var runID uuid.UUID
		if runID, err = r.dispatchBlog(jctx, t, runRec); err != nil {
			jobs.Fail(id, err.Error())
		} else {
			jobs.Link(id, model.BuiltinArticleWriter, &runID)
		}
	case isMarketingEmailTask(t):
		jctx, id := jobs.Start(ctx, spec)
		runRec.JobID = &id
		signal()
		var runID uuid.UUID
		if runID, err = r.dispatchMarketingEmail(jctx, t, runRec); err != nil {
			jobs.Fail(id, err.Error())
		} else {
			jobs.Link(id, model.BuiltinMarketingEmailWriter, &runID)
		}
	case t.TaskType == "workflow" && t.WorkflowID != nil:
		signal()
		err = r.dispatchWorkflow(ctx, t, runRec)
	default:
		jctx, id, finish := jobs.Track(ctx, spec)
		runRec.JobID = &id
		signal()
		err = r.dispatchSync(jctx, t, runRec)
		finish(err, nil)
	}

	completed := time.Now()
	runRec.CompletedAt = &completed
	if err != nil {
		msg := err.Error()
		runRec.Status = "failed"
		runRec.ErrorMessage = &msg
		log.Error("scheduler: task failed", zap.Error(err))
		return err
	}
	runRec.Status = "completed"
	return nil
}

// dispatchSync runs the schedule types the scheduler waits for.
func (r *Runner) dispatchSync(ctx context.Context, t model.ScheduledTask, runRec *model.ScheduledTaskRun) error {
	switch {
	case t.TaskType == "career_scan":
		return r.dispatchCareerScan(ctx, t)
	case t.TaskType == "career_apply":
		return r.dispatchCareerApply(ctx, t)
	case t.TaskType == "multi_agent":
		return r.dispatchMultiAgent(ctx, t, runRec)
	case t.TaskType == "agent" && t.AgentID != nil:
		return r.dispatchAgent(ctx, t, runRec)
	}
	return fmt.Errorf("scheduler: task %q has no dispatchable target", t.Name)
}

// scheduleJob describes a schedule's run for the Tasks menu. It belongs to
// whoever created the schedule.
func scheduleJob(t model.ScheduledTask) jobs.Spec {
	title := strings.TrimSpace(t.Name)
	if title == "" {
		title = "Scheduled run"
	}
	return jobs.Spec{
		OrgID:   t.OrgID,
		UserID:  t.CreatedBy,
		Title:   "Schedule: " + title,
		Source:  "Schedules",
		Type:    jobs.TypeScheduled,
		AgentID: t.AgentID,
		Input: map[string]any{
			"scheduled_task_id": t.ID,
			"schedule":          t.Name,
			"task_type":         t.TaskType,
		},
	}
}

// errTaskMisconfigured marks a failure that no amount of waiting will fix: the
// task itself does not say what to do. Such a task is paused rather than left
// to fail on every firing — two article schedules with no topic were failing
// every five hours, with nothing on the schedule but a growing list of
// identical errors.
var errTaskMisconfigured = errors.New("schedule is not configured")

// pauseMisconfigured stops a task that cannot run as written. The failed run
// recorded just before this carries the reason, and Resume in the scheduler
// puts the task back once it has been edited.
func (r *Runner) pauseMisconfigured(ctx context.Context, t model.ScheduledTask, log *zap.Logger) {
	status := "paused"
	if _, err := r.repo.UpdateTask(ctx, t.ID, model.UpdateScheduledTaskRequest{Status: &status}); err != nil {
		log.Error("scheduler: pause misconfigured task failed", zap.Error(err))
		r.scheduleNext(ctx, t, log)
		return
	}
	log.Warn("scheduler: paused a task that is not configured to do anything")
}

func (r *Runner) scheduleNext(ctx context.Context, t model.ScheduledTask, log *zap.Logger) {
	// If the task exceeded max_runs, mark it completed so we stop picking it up.
	if t.MaxRuns != nil && t.RunCount+1 >= *t.MaxRuns {
		status := "completed"
		_, err := r.repo.UpdateTask(ctx, t.ID, model.UpdateScheduledTaskRequest{Status: &status})
		if err != nil {
			log.Error("scheduler: mark completed failed", zap.Error(err))
		}
		return
	}

	next, err := r.computeNextRun(t)
	if err != nil {
		log.Warn("scheduler: could not compute next run — pausing task",
			zap.Error(err))
		status := "paused"
		_, _ = r.repo.UpdateTask(ctx, t.ID, model.UpdateScheduledTaskRequest{Status: &status})
		return
	}
	if next == nil {
		// One-shot task — stop picking it up.
		status := "completed"
		_, _ = r.repo.UpdateTask(ctx, t.ID, model.UpdateScheduledTaskRequest{Status: &status})
		return
	}
	if err := r.repo.SetNextRunAt(ctx, t.ID, *next); err != nil {
		log.Error("scheduler: set next_run_at failed", zap.Error(err))
	}
}

func (r *Runner) computeNextRun(t model.ScheduledTask) (*time.Time, error) {
	now := time.Now()
	switch t.ScheduleType {
	case "cron":
		if t.CronExpression == nil || *t.CronExpression == "" {
			return nil, fmt.Errorf("cron schedule with empty expression")
		}
		sched, err := r.parser.Parse(*t.CronExpression)
		if err != nil {
			return nil, fmt.Errorf("parse cron %q: %w", *t.CronExpression, err)
		}
		next := sched.Next(now)
		return &next, nil
	case "interval":
		if t.IntervalSeconds == nil || *t.IntervalSeconds <= 0 {
			return nil, fmt.Errorf("interval schedule with non-positive interval")
		}
		next := now.Add(time.Duration(*t.IntervalSeconds) * time.Second)
		return &next, nil
	case "once":
		// One-shot — no next run.
		return nil, nil
	default:
		return nil, fmt.Errorf("unknown schedule_type %q", t.ScheduleType)
	}
}

// dispatch helpers.

func (r *Runner) dispatchBlog(ctx context.Context, t model.ScheduledTask, runRec *model.ScheduledTaskRun) (uuid.UUID, error) {
	req, err := blogRequestFromInput(t.InputJSON)
	if err != nil {
		return uuid.Nil, err
	}
	// A schedule pointed at a writer agent — the Article Writer or a clone of
	// it — runs as that agent, with its model, style and keywords.
	if t.AgentID != nil && req.AgentID == nil {
		req.AgentID = t.AgentID
	}
	if r.blogSvc == nil {
		return uuid.Nil, fmt.Errorf("scheduler: article writer is not configured")
	}
	run, err := r.blogSvc.Generate(ctx, t.OrgID, t.CreatedBy, "schedule", req)
	if err != nil {
		return uuid.Nil, err
	}
	runRec.WorkflowRunID = nil
	// Stash the blog run ID in Output so the ScheduledTaskRun is traceable.
	// Only the ID: Generate returns as soon as the run is queued, so anything
	// the pipeline produces later is not knowable here.
	out := fmt.Sprintf(`{"blog_run_id":%q}`, run.ID.String())
	runRec.Output = &out
	return run.ID, nil
}

func (r *Runner) dispatchMarketingEmail(ctx context.Context, t model.ScheduledTask, runRec *model.ScheduledTaskRun) (uuid.UUID, error) {
	if r.marketingEmail == nil {
		return uuid.Nil, fmt.Errorf("scheduler: marketing email writer is not configured")
	}
	values, err := stringMapFromInput(t.InputJSON)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: %v", errTaskMisconfigured, err)
	}
	brief := marketingemail.BriefFromValues(values)
	if strings.TrimSpace(brief.Brief) == "" {
		return uuid.Nil, fmt.Errorf("%w: this email schedule has no brief — edit it and resume", errTaskMisconfigured)
	}
	userID := uuid.Nil
	if t.CreatedBy != nil {
		userID = *t.CreatedBy
	}
	agentID := uuid.Nil
	if t.AgentID != nil {
		agentID = *t.AgentID
	}
	runID, err := r.marketingEmail.Start(ctx, marketingemail.StartRequest{
		OrgID:   t.OrgID,
		UserID:  userID,
		AgentID: agentID,
		Brief:   brief,
	})
	if err != nil {
		return uuid.Nil, err
	}
	out := fmt.Sprintf(`{"marketing_email_run_id":%q}`, runID.String())
	runRec.Output = &out
	return runID, nil
}

func (r *Runner) dispatchWorkflow(ctx context.Context, t model.ScheduledTask, runRec *model.ScheduledTaskRun) error {
	triggered := uuid.Nil
	if t.CreatedBy != nil {
		triggered = *t.CreatedBy
	}
	wfRun, err := r.workflows.Execute(ctx, *t.WorkflowID, t.OrgID, triggered, model.ExecuteWorkflowRequest{
		Input: t.InputJSON,
	})
	if err != nil {
		return err
	}
	runRec.WorkflowRunID = &wfRun.ID
	return nil
}

// dispatchSpecialist runs a schedule through the agent's own module, when that
// has scheduled work. done is false when the agent should run as a prompt.
func (r *Runner) dispatchSpecialist(ctx context.Context, t model.ScheduledTask, runRec *model.ScheduledTaskRun) (done bool, err error) {
	if r.agents == nil {
		return false, nil
	}
	agent, err := r.agents.FindByID(ctx, *t.AgentID)
	if err != nil || agent == nil || agent.OrgID != t.OrgID {
		return false, nil // the ordinary path reports a missing agent
	}
	mod, ok := agentmodule.Lookup(agentschema.BuiltinOf(agent))
	if !ok || mod.RunScheduled == nil {
		return false, nil
	}
	if !mod.AvailableTo(t.OrgID) {
		return true, fmt.Errorf("%w: %s is not switched on for this workspace", errTaskMisconfigured, mod.Label)
	}
	values, err := stringMapFromInput(t.InputJSON)
	if err != nil {
		return true, fmt.Errorf("%w: %v", errTaskMisconfigured, err)
	}
	out, err := mod.RunScheduled(ctx, agentmodule.ScheduledInput{OrgID: t.OrgID, UserID: t.CreatedBy, Agent: agent, Values: values})
	if out != "" {
		runRec.Output = &out
	}
	return true, err
}

func (r *Runner) dispatchAgent(ctx context.Context, t model.ScheduledTask, runRec *model.ScheduledTaskRun) error {
	if done, err := r.dispatchSpecialist(ctx, t, runRec); done {
		return err
	}
	exec, err := r.execs.Execute(ctx, t.OrgID, *t.AgentID, model.ExecuteAgentRequest{
		Prompt: t.InputPrompt,
	})
	if err != nil {
		return err
	}
	runRec.ExecutionID = &exec.ID
	return nil
}

func (r *Runner) dispatchMultiAgent(ctx context.Context, t model.ScheduledTask, runRec *model.ScheduledTaskRun) error {
	if r.multiAgents == nil {
		return fmt.Errorf("scheduler: multi-agent service not configured")
	}
	if t.PlannerID == nil || t.ExecutorID == nil || t.ReviewerID == nil {
		return fmt.Errorf("scheduler: multi-agent task missing planner/executor/reviewer")
	}

	job, err := r.multiAgents.RunJobSync(ctx, t.OrgID, model.RunMultiAgentRequest{
		TaskPrompt: t.InputPrompt,
		PlannerID:  *t.PlannerID,
		ExecutorID: *t.ExecutorID,
		ReviewerID: *t.ReviewerID,
		MaxReview:  t.MaxReview,
	})
	if err != nil {
		return err
	}
	runRec.MultiAgentJobID = &job.ID
	if job.Status == model.MultiAgentStatusFailed && job.ErrorMsg != nil {
		// Surface the underlying failure to the run record so operators don't
		// have to chase the job ID to see why a scheduled run failed.
		return fmt.Errorf("multi-agent job failed: %s", *job.ErrorMsg)
	}
	return nil
}

func (r *Runner) dispatchCareerScan(ctx context.Context, t model.ScheduledTask) error {
	if r.career == nil {
		return fmt.Errorf("scheduler: career scan is not configured")
	}
	if t.CreatedBy == nil || *t.CreatedBy == uuid.Nil {
		return fmt.Errorf("scheduler: career scan needs the user who created the schedule")
	}
	req := model.ScanCareerRequest{}
	if t.InputJSON != nil {
		if s, ok := t.InputJSON["board"].(string); ok {
			req.Board = s
		}
		if s, ok := t.InputJSON["slug"].(string); ok {
			req.Slug = s
		}
		if s, ok := t.InputJSON["company"].(string); ok {
			req.Company = s
		}
		if s, ok := t.InputJSON["query"].(string); ok {
			req.Query = s
		}
	}
	_, err := r.career.Scan(ctx, t.OrgID, *t.CreatedBy, req)
	return err
}

// dispatchCareerApply runs the apply sequence unattended: score the open
// pipeline, rewrite the CV for each posting that clears the threshold, draft
// the cover letter, and assemble a submission package.
//
// It prepares. It does not apply. career.NeverSubmit holds here exactly as it
// does for a run started by hand — there is no submission path for a scheduled
// task to reach — so what this produces is a tracker full of ready-to-send
// material, still waiting on a person. A schedule that could file applications
// on its own would need a browser driver per ATS and a consent model, neither
// of which exists.
func (r *Runner) dispatchCareerApply(ctx context.Context, t model.ScheduledTask) error {
	if r.career == nil {
		return fmt.Errorf("scheduler: career apply is not configured")
	}
	if t.CreatedBy == nil || *t.CreatedBy == uuid.Nil {
		return fmt.Errorf("scheduler: career apply needs the user who created the schedule")
	}

	req := model.CareerApplyRequest{}
	if t.InputJSON != nil {
		if v, ok := numFrom(t.InputJSON["limit"]); ok {
			req.Limit = int(v)
		}
		if v, ok := numFrom(t.InputJSON["concurrency"]); ok {
			req.Concurrency = int(v)
		}
		if v, ok := numFrom(t.InputJSON["min_score"]); ok {
			req.MinScore = v
		}
	}

	out, err := r.career.ApplyRun(ctx, t.OrgID, *t.CreatedBy, req)
	if err != nil {
		return err
	}
	r.logger.Info("scheduler: career apply finished",
		zap.String("task", t.Name),
		zap.Int("considered", out.Considered),
		zap.Int("prepared", out.Prepared),
		zap.Int("skipped", out.Skipped),
		zap.Int("failed", out.Failed),
		zap.Int("submitted", out.Submitted), // always zero; logged so it is auditable
	)
	return nil
}

// numFrom reads a number out of InputJSON. JSON numbers decode as float64, but
// a task written by hand may carry an int, so both are accepted.
func numFrom(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

func isBlogTask(t model.ScheduledTask) bool {
	// The task type is the current way to say this. The tag and the input
	// marker below predate it and are still honoured, because tasks created
	// that way are sitting in the database and must keep firing.
	if t.TaskType == "blog" {
		return true
	}
	if len(t.Tags) > 0 {
		for _, tag := range t.Tags {
			if tag == "blog" {
				return true
			}
		}
	}
	// Also accept a "kind":"blog" marker in input_json for users who don't use tags.
	if kind, ok := t.InputJSON["kind"].(string); ok && kind == "blog" {
		return true
	}
	return false
}

func isMarketingEmailTask(t model.ScheduledTask) bool {
	if t.TaskType == "marketing_email" {
		return true
	}
	for _, tag := range t.Tags {
		if tag == "marketing_email" {
			return true
		}
	}
	if kind, ok := t.InputJSON["kind"].(string); ok && kind == "marketing_email" {
		return true
	}
	return false
}

// stringMapFromInput flattens schedule input_json into launch string values.
func stringMapFromInput(in map[string]any) (map[string]string, error) {
	out := map[string]string{}
	if in == nil {
		return out, nil
	}
	for k, v := range in {
		if k == "kind" {
			continue
		}
		switch x := v.(type) {
		case string:
			out[k] = x
		case float64, bool:
			out[k] = fmt.Sprint(x)
		case nil:
			// skip
		default:
			b, err := json.Marshal(x)
			if err != nil {
				return nil, fmt.Errorf("field %q: %w", k, err)
			}
			out[k] = string(b)
		}
	}
	return out, nil
}

func blogRequestFromInput(in map[string]any) (model.GenerateBlogRequest, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return model.GenerateBlogRequest{}, fmt.Errorf("marshal input: %w", err)
	}
	var req model.GenerateBlogRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return model.GenerateBlogRequest{}, fmt.Errorf("%w: decode blog input: %v", errTaskMisconfigured, err)
	}
	// Tasks stored before briefs existed carry a bare topics array; Normalize
	// folds either shape into briefs so a schedule created months ago keeps
	// firing without being rewritten.
	req.Normalize()
	if err := req.Validate(); err != nil {
		// The reason leads, because there are now two of them — a schedule with
		// nothing to write, and one naming an audience that does not exist —
		// and the fix is different for each. Both pause the task, so the
		// message is the only thing the owner has to go on.
		return model.GenerateBlogRequest{}, fmt.Errorf(
			"%w: this article schedule cannot run: %v. Edit it and resume it — it has "+
				"been paused. An article schedule needs \"Anything trending\", focus areas "+
				"or a fixed topic, and a valid audience",
			errTaskMisconfigured, err)
	}
	return req, nil
}
