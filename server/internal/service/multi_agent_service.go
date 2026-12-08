package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/executor"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/metrics"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
)

// Source labels passed to the multi-agent metrics. Kept private to the
// service so the values are guaranteed consistent with the dashboards.
const (
	sourceAPI      = "api"
	sourceSchedule = "schedule"
)

// MultiAgentService orchestrates planner → executor → reviewer collaboration.
type MultiAgentService interface {
	RunJob(ctx context.Context, orgID uuid.UUID, req model.RunMultiAgentRequest) (*model.MultiAgentJob, error)
	// RunJobSync runs the same collaboration loop but blocks until the job
	// finishes (success or failure). The scheduler dispatcher uses this so it
	// can write a single ScheduledTaskRun row tying the run to the produced
	// MultiAgentJob.
	RunJobSync(ctx context.Context, orgID uuid.UUID, req model.RunMultiAgentRequest) (*model.MultiAgentJob, error)
	GetJob(ctx context.Context, id uuid.UUID) (*model.MultiAgentJob, error)
	ListJobs(ctx context.Context, orgID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.MultiAgentJob], error)
	// Board returns the agent-board entries for the org, used by the UI to
	// render the live "what is each agent doing right now" Kanban.
	Board(ctx context.Context, orgID uuid.UUID) ([]model.AgentBoardEntry, error)

	// RunJobControl: every job is a task in the Tasks menu (id = job id).
	RunJobControl
}

// goalRunOnce runs one autonomous goal (executor.AutonomousExecutor).
type goalRunOnce interface {
	RunGoal(ctx context.Context, goalID uuid.UUID, agent *model.Agent, agentTools []string) executor.GoalResult
}

type multiAgentService struct {
	repo         repository.MultiAgentRepository
	agentRepo    repository.AgentRepository
	toolPermRepo repository.AgentToolRepository
	goalRepo     repository.GoalRepository
	autoExec     goalRunOnce
	logger       *zap.Logger
	live         watchedRuns
}

// Phases a multi-agent job pauses between.
const (
	maPhaseExecute = "execute"
	maPhaseReview  = "review"
)

// maCheckpoint is where a paused job carries on: the phase it had not
// started, in which review round, and what the earlier phases produced.
// It is saved on the job's task (jobs.Paused), so any replica can resume it.
type maCheckpoint struct {
	Phase      string `json:"phase"`
	Iteration  int    `json:"iteration"`
	Plan       string `json:"plan"`
	ExecOutput string `json:"exec_output,omitempty"`
}

// maLive are the statuses of a job that is running or paused.
var maLive = []string{
	model.MultiAgentStatusPending, model.MultiAgentStatusPlanning, model.MultiAgentStatusExecuting,
	model.MultiAgentStatusReviewing, model.MultiAgentStatusPaused,
}

func NewMultiAgentService(
	repo repository.MultiAgentRepository,
	agentRepo repository.AgentRepository,
	toolPermRepo repository.AgentToolRepository,
	goalRepo repository.GoalRepository,
	autoExec *executor.AutonomousExecutor,
	logger *zap.Logger,
) MultiAgentService {
	return &multiAgentService{
		repo:         repo,
		agentRepo:    agentRepo,
		toolPermRepo: toolPermRepo,
		goalRepo:     goalRepo,
		autoExec:     autoExec,
		logger:       logger,
	}
}

func (s *multiAgentService) RunJob(ctx context.Context, orgID uuid.UUID, req model.RunMultiAgentRequest) (*model.MultiAgentJob, error) {
	job, err := s.createJob(ctx, orgID, req)
	if err != nil {
		return nil, err
	}
	s.recordJob(ctx, job, req.StartedBy, true)

	// Run the collaboration loop asynchronously so HTTP callers see 202.
	go s.runCollaboration(jobs.WithJob(context.Background(), job.ID), job, sourceAPI, nil)

	return job, nil
}

// recordJob makes job a task in the Tasks menu; the multi-agent driver keeps
// it in step with the job's row.
func (s *multiAgentService) recordJob(ctx context.Context, job *model.MultiAgentJob, by *uuid.UUID, canPause bool) {
	jobs.Start(ctx, jobs.Spec{
		ID:     job.ID,
		OrgID:  job.OrgID,
		UserID: by,
		Title:  "Sprint job: " + clipTitle(job.TaskPrompt, 200),
		Source: "Sprints",
		Type:   jobs.TypeAgentRun,
		Input: map[string]any{
			"task_prompt": job.TaskPrompt, "planner_id": job.PlannerID, "executor_id": job.ExecutorID,
			"reviewer_id": job.ReviewerID, "max_review": job.MaxReview,
		},
		CanPause: canPause,
		RunKind:  RunKindMultiAgent,
		RunID:    &job.ID,
	})
}

func (s *multiAgentService) RunJobSync(ctx context.Context, orgID uuid.UUID, req model.RunMultiAgentRequest) (*model.MultiAgentJob, error) {
	job, err := s.createJob(ctx, orgID, req)
	if err != nil {
		return nil, err
	}
	// A caller that already tracks this work (the scheduler runs it under
	// jobs.Track, whose Stop cancels ctx) gets no second task. Otherwise the
	// job is its own task; the caller waits for it, so it can't pause.
	if jobs.From(ctx) == uuid.Nil {
		s.recordJob(ctx, job, req.StartedBy, false)
		ctx = jobs.WithJob(ctx, job.ID)
	}
	// Sync entry is exclusively used by the scheduler today, so the source is
	// fixed. If a future caller needs sync-from-API this should grow into an
	// explicit option.
	s.runCollaboration(ctx, job, sourceSchedule, nil)
	// Re-load so the caller sees the final status / outputs the loop wrote.
	return s.repo.GetByID(ctx, job.ID)
}

func (s *multiAgentService) createJob(ctx context.Context, orgID uuid.UUID, req model.RunMultiAgentRequest) (*model.MultiAgentJob, error) {
	// All three roles must be the org's own agents: the loop runs them with
	// their prompts and model keys. Checked here so the API, the chat tool
	// and the scheduler all get it.
	for _, id := range []uuid.UUID{req.PlannerID, req.ExecutorID, req.ReviewerID} {
		a, err := s.agentRepo.FindByID(ctx, id)
		if err != nil || a == nil || a.OrgID != orgID {
			return nil, ErrAgentNotFound
		}
	}

	maxReview := req.MaxReview
	if maxReview <= 0 {
		maxReview = 2
	}

	job := &model.MultiAgentJob{
		ID:         uuid.New(),
		OrgID:      orgID,
		TaskPrompt: req.TaskPrompt,
		PlannerID:  req.PlannerID,
		ExecutorID: req.ExecutorID,
		ReviewerID: req.ReviewerID,
		Status:     model.MultiAgentStatusPending,
		MaxReview:  maxReview,
	}

	if err := s.repo.Create(ctx, job); err != nil {
		return nil, fmt.Errorf("multi_agent_svc: create: %w", err)
	}
	return job, nil
}

func (s *multiAgentService) GetJob(ctx context.Context, id uuid.UUID) (*model.MultiAgentJob, error) {
	return s.repo.GetByID(ctx, id)
}

func (s *multiAgentService) ListJobs(ctx context.Context, orgID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.MultiAgentJob], error) {
	return s.repo.ListByOrg(ctx, orgID, params)
}

func (s *multiAgentService) Board(ctx context.Context, orgID uuid.UUID) ([]model.AgentBoardEntry, error) {
	return s.repo.BoardEntries(ctx, orgID)
}

// runCollaboration runs the planner → executor → reviewer loop. from is
// where a resumed job carries on (nil: from the start). Between phases it
// honours a pause from the Tasks menu; a stop cancels ctx.
func (s *multiAgentService) runCollaboration(parent context.Context, job *model.MultiAgentJob, source string, from *maCheckpoint) {
	log := s.logger.With(zap.String("job_id", job.ID.String()), zap.String("source", source))

	ctx, end := s.live.begin(parent, job.ID, func(ctx context.Context) bool {
		j, err := s.repo.GetByID(ctx, job.ID)
		return err == nil && j.Status == model.MultiAgentStatusStopped
	})
	defer end()
	// Writes after a Stop still need a live context; the repository's
	// guards keep a stopped job stopped.
	db := context.WithoutCancel(ctx)

	orgIDLabel := job.OrgID.String()
	metrics.MultiAgentJobsActive.WithLabelValues(orgIDLabel).Inc()
	startedAt := time.Now()

	// Always emit terminal metrics regardless of how runCollaboration exits.
	defer func() {
		metrics.MultiAgentJobsActive.WithLabelValues(orgIDLabel).Dec()

		// Re-fetch so we see the status / approval / iteration count the loop
		// actually persisted (failJob / MarkCompleted both update the row).
		final, err := s.repo.GetByID(context.Background(), job.ID)
		if err != nil {
			log.Warn("multi-agent: could not fetch terminal state for metrics", zap.Error(err))
			return
		}
		status := final.Status
		switch status {
		case model.MultiAgentStatusPaused:
			return // not finished; counted when it is
		case model.MultiAgentStatusFailed, model.MultiAgentStatusStopped:
		default:
			// Anything that escaped the loop without the failed marker is
			// counted as completed for dashboard purposes — the review loop
			// itself decides approved/rejected via the Approved field.
			status = model.MultiAgentStatusCompleted
		}
		metrics.RecordMultiAgentJob(
			orgIDLabel, source, status,
			time.Since(startedAt).Seconds(),
			final.Iterations,
			final.Approved,
		)
	}()

	// ended reports whether ctx was cancelled, and if so records why: a
	// person's stop is already on the row; anything else fails the job.
	ended := func(what string) bool {
		if ctx.Err() == nil {
			return false
		}
		if stoppedByUser(ctx) {
			s.markStopped(db, job.ID)
			log.Info("multi-agent: stopped", zap.String("during", what))
		} else {
			s.failJob(db, job.ID, log, what+": "+ctx.Err().Error())
		}
		return true
	}
	// pause saves cp and ends the job paused, if a pause was asked for.
	pause := func(cp maCheckpoint) bool {
		if !pauseRequested(ctx) {
			return false
		}
		ok, err := s.repo.SetStatus(db, job.ID, model.MultiAgentStatusPaused, maLive, nil)
		if err != nil || !ok {
			// Stopped meanwhile, or the database can't record a pause yet
			// (migration 090): carry on.
			log.Warn("multi-agent: could not pause; carrying on", zap.Bool("updated", ok), zap.Error(err))
			return false
		}
		jobs.Paused(job.ID, cp)
		log.Info("multi-agent: paused", zap.String("next", cp.Phase), zap.Int("iteration", cp.Iteration))
		return true
	}

	// Load all three agents.
	planner, err := s.agentRepo.FindByID(ctx, job.PlannerID)
	if err != nil {
		s.failJob(db, job.ID, log, "load planner agent: "+err.Error())
		return
	}
	execAgent, err := s.agentRepo.FindByID(ctx, job.ExecutorID)
	if err != nil {
		s.failJob(db, job.ID, log, "load executor agent: "+err.Error())
		return
	}
	reviewer, err := s.agentRepo.FindByID(ctx, job.ReviewerID)
	if err != nil {
		s.failJob(db, job.ID, log, "load reviewer agent: "+err.Error())
		return
	}

	// Load executor tools.
	execTools, _ := s.toolPermRepo.ListByAgent(ctx, job.ExecutorID)

	cp := maCheckpoint{Phase: maPhaseExecute}
	if from != nil {
		cp = *from
	} else {
		// ── Phase 1: Planner creates the plan ────────────────────────────────
		log.Info("multi-agent: planning phase")
		_ = s.repo.UpdateStatus(db, job.ID, model.MultiAgentStatusPlanning)

		planGoal := &model.AgentGoal{
			ID:       uuid.New(),
			AgentID:  planner.ID,
			OrgID:    job.OrgID,
			GoalText: fmt.Sprintf("Create a detailed step-by-step execution plan for: %s", job.TaskPrompt),
			Plan:     []model.PlanStep{},
			Status:   model.GoalStatusPending,
			MaxIter:  executor.MaxGoalIterations,
		}

		if err := s.goalRepo.Create(db, planGoal); err != nil {
			s.failJob(db, job.ID, log, "create plan goal: "+err.Error())
			return
		}

		planResult := s.autoExec.RunGoal(ctx, planGoal.ID, planner, nil)
		if ended("planning") {
			return
		}
		if planResult.Err != nil {
			s.failJob(db, job.ID, log, "planner failed: "+planResult.Err.Error())
			return
		}

		planOutput := planResult.Reflection
		if planOutput == "" && len(planResult.Observations) > 0 {
			planOutput = planResult.Observations[len(planResult.Observations)-1]
		}
		_ = s.repo.UpdatePlanOutput(db, job.ID, planOutput)
		cp.Plan = planOutput
	}

	// ── Phase 2+3: Executor runs, reviewer validates (with retry) ────────────
	for ; cp.Iteration < job.MaxReview; cp.Iteration++ {
		iteration := cp.Iteration
		if cp.Phase != maPhaseReview {
			if ended("before execution") || pause(maCheckpoint{Phase: maPhaseExecute, Iteration: iteration, Plan: cp.Plan}) {
				return
			}
			_ = s.repo.IncrementIteration(db, job.ID)

			// Execute
			log.Info("multi-agent: execution phase", zap.Int("iteration", iteration))
			_ = s.repo.UpdateStatus(db, job.ID, model.MultiAgentStatusExecuting)

			execGoal := &model.AgentGoal{
				ID:       uuid.New(),
				AgentID:  execAgent.ID,
				OrgID:    job.OrgID,
				GoalText: fmt.Sprintf("Execute the following plan for task %q:\n\n%s", job.TaskPrompt, cp.Plan),
				Plan:     []model.PlanStep{},
				Status:   model.GoalStatusPending,
				MaxIter:  executor.MaxGoalIterations,
			}

			if err := s.goalRepo.Create(db, execGoal); err != nil {
				s.failJob(db, job.ID, log, "create exec goal: "+err.Error())
				return
			}

			execResult := s.autoExec.RunGoal(ctx, execGoal.ID, execAgent, execTools)
			if ended("execution") {
				return
			}
			execOutput := execResult.Reflection
			if execOutput == "" && len(execResult.Observations) > 0 {
				execOutput = execResult.Observations[len(execResult.Observations)-1]
			}
			_ = s.repo.UpdateExecOutput(db, job.ID, execOutput)
			cp.ExecOutput = execOutput
		}

		if ended("before review") || pause(maCheckpoint{Phase: maPhaseReview, Iteration: iteration, Plan: cp.Plan, ExecOutput: cp.ExecOutput}) {
			return
		}

		// Review
		log.Info("multi-agent: review phase", zap.Int("iteration", iteration))
		_ = s.repo.UpdateStatus(db, job.ID, model.MultiAgentStatusReviewing)

		reviewGoal := &model.AgentGoal{
			ID:      uuid.New(),
			AgentID: reviewer.ID,
			OrgID:   job.OrgID,
			GoalText: fmt.Sprintf(
				"Review the execution result for task %q.\n\nPlan:\n%s\n\nExecution result:\n%s\n\n"+
					"Respond with a JSON object: {\"approved\": true/false, \"feedback\": \"...\"}",
				job.TaskPrompt, cp.Plan, cp.ExecOutput,
			),
			Plan:    []model.PlanStep{},
			Status:  model.GoalStatusPending,
			MaxIter: 3,
		}

		if err := s.goalRepo.Create(db, reviewGoal); err != nil {
			s.failJob(db, job.ID, log, "create review goal: "+err.Error())
			return
		}

		reviewResult := s.autoExec.RunGoal(ctx, reviewGoal.ID, reviewer, nil)
		if ended("review") {
			return
		}
		reviewOutput := reviewResult.Reflection
		if reviewOutput == "" && len(reviewResult.Observations) > 0 {
			reviewOutput = reviewResult.Observations[len(reviewResult.Observations)-1]
		}

		// Try to parse approval from the review output.
		approved := true
		type reviewDecision struct {
			Approved bool   `json:"approved"`
			Feedback string `json:"feedback"`
		}
		var decision reviewDecision
		if err := json.Unmarshal([]byte(extractReviewJSON(reviewOutput)), &decision); err == nil {
			approved = decision.Approved
			if decision.Feedback != "" {
				reviewOutput = decision.Feedback
			}
		}

		_ = s.repo.UpdateReviewOutput(db, job.ID, reviewOutput, approved)

		if approved {
			log.Info("multi-agent: approved")
			_ = s.repo.MarkCompleted(db, job.ID)
			return
		}

		log.Info("multi-agent: rejected, will retry", zap.String("feedback", reviewOutput))
		// Feed the feedback back into the next execution iteration.
		cp.Plan = fmt.Sprintf("%s\n\nReviewer feedback (iteration %d): %s", cp.Plan, iteration+1, reviewOutput)
		cp.Phase, cp.ExecOutput = maPhaseExecute, ""
	}

	// Exhausted review cycles — mark completed anyway with the last result.
	_ = s.repo.MarkCompleted(db, job.ID)
	log.Info("multi-agent: completed after max review cycles")
}

// markStopped records a person's stop on the job's row. A database that
// can't hold the stopped status yet (migration 090) gets failed, with why.
func (s *multiAgentService) markStopped(ctx context.Context, id uuid.UUID) {
	msg := "Stopped by a user"
	if _, err := s.repo.SetStatus(ctx, id, model.MultiAgentStatusStopped, maLive, &msg); err != nil {
		s.logger.Warn("multi_agent_svc: could not mark job stopped; marking it failed", zap.Error(err))
		_ = s.repo.MarkFailed(ctx, id, msg)
	}
}

func (s *multiAgentService) orgJob(ctx context.Context, orgID, id uuid.UUID) (*model.MultiAgentJob, error) {
	j, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if j.OrgID != orgID {
		return nil, fmt.Errorf("multi_agent_svc: job %s is not in this org", id)
	}
	return j, nil
}

func (s *multiAgentService) RunState(ctx context.Context, orgID, id uuid.UUID) (*jobs.State, error) {
	j, err := s.orgJob(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	// Phases: plan, then execute + review per round, at most MaxReview rounds.
	rounds := j.MaxReview
	if rounds < 1 {
		rounds = 1
	}
	total := 1 + 2*rounds
	round := j.Iterations
	if round < 1 {
		round = 1
	}
	st := &jobs.State{Status: jobs.StatusRunning}
	switch j.Status {
	case model.MultiAgentStatusPending:
		st.Message = "Starting"
	case model.MultiAgentStatusPlanning:
		st.Progress = stepPct(0, total)
		st.Message = "Planning"
	case model.MultiAgentStatusExecuting:
		st.Progress = stepPct(1+2*(round-1), total)
		st.Message = fmt.Sprintf("Executing the plan (round %d of %d)", round, rounds)
	case model.MultiAgentStatusReviewing:
		st.Progress = stepPct(2+2*(round-1), total)
		st.Message = fmt.Sprintf("Reviewing the result (round %d of %d)", round, rounds)
	case model.MultiAgentStatusPaused:
		st.Status = jobs.StatusPaused
	case model.MultiAgentStatusStopped:
		st.Status = jobs.StatusStopped
	case model.MultiAgentStatusCompleted:
		st.Status = jobs.StatusCompleted
		st.Result = jobs.Result{URL: "/panel/sprints", Label: "Open sprints"}
	case model.MultiAgentStatusFailed:
		st.Status = jobs.StatusFailed
		if j.ErrorMsg != nil {
			st.Error = *j.ErrorMsg
		}
	}
	return st, nil
}

func (s *multiAgentService) StopRun(ctx context.Context, orgID, id uuid.UUID, _ *uuid.UUID) error {
	if _, err := s.orgJob(ctx, orgID, id); err != nil {
		return err
	}
	s.markStopped(ctx, id)
	s.live.stop(id)
	return nil
}

func (s *multiAgentService) AbandonRun(ctx context.Context, orgID, id uuid.UUID, reason string) error {
	if _, err := s.orgJob(ctx, orgID, id); err != nil {
		return err
	}
	_, err := s.repo.SetStatus(ctx, id, model.MultiAgentStatusFailed, executingOnly(maLive, model.MultiAgentStatusPaused), &reason)
	return err
}

func (s *multiAgentService) ResumeRun(ctx context.Context, orgID, id uuid.UUID, _ *uuid.UUID, checkpoint []byte) error {
	j, err := s.orgJob(ctx, orgID, id)
	if err != nil {
		return err
	}
	if j.Status != model.MultiAgentStatusPaused {
		return invalidTransition("Only a paused job can be resumed; this one is " + j.Status + ".")
	}
	from := resumePoint(j, checkpoint)
	next := model.MultiAgentStatusExecuting
	if from != nil && from.Phase == maPhaseReview {
		next = model.MultiAgentStatusReviewing
	} else if from == nil {
		next = model.MultiAgentStatusPlanning
	}
	ok, err := s.repo.SetStatus(ctx, id, next, []string{model.MultiAgentStatusPaused}, nil)
	if err != nil {
		return err
	}
	if !ok {
		return invalidTransition("This job is no longer paused.")
	}
	j.Status = next
	go s.runCollaboration(jobs.WithJob(context.Background(), id), j, sourceAPI, from)
	return nil
}

// resumePoint is where a paused job carries on: its saved checkpoint, or,
// if that didn't reach the task, the best the row can tell (the plan and
// the latest reviewer feedback; nil = plan again).
func resumePoint(j *model.MultiAgentJob, checkpoint []byte) *maCheckpoint {
	var cp maCheckpoint
	if len(checkpoint) > 0 && json.Unmarshal(checkpoint, &cp) == nil && cp.Phase != "" {
		return &cp
	}
	if j.PlanOutput == nil {
		return nil
	}
	cp = maCheckpoint{Phase: maPhaseExecute, Iteration: j.Iterations, Plan: *j.PlanOutput}
	if j.ReviewOutput != nil && j.Approved != nil && !*j.Approved {
		cp.Plan = fmt.Sprintf("%s\n\nReviewer feedback (iteration %d): %s", cp.Plan, j.Iterations, *j.ReviewOutput)
	}
	return &cp
}

func (s *multiAgentService) RetryRun(ctx context.Context, orgID, id uuid.UUID, by uuid.UUID) (uuid.UUID, error) {
	j, err := s.orgJob(ctx, orgID, id)
	if err != nil {
		return uuid.Nil, err
	}
	nj, err := s.RunJob(ctx, orgID, model.RunMultiAgentRequest{
		TaskPrompt: j.TaskPrompt, PlannerID: j.PlannerID, ExecutorID: j.ExecutorID,
		ReviewerID: j.ReviewerID, MaxReview: j.MaxReview, StartedBy: userRef(by),
	})
	if err != nil {
		return uuid.Nil, err
	}
	return nj.ID, nil
}

func (s *multiAgentService) failJob(ctx context.Context, id uuid.UUID, log *zap.Logger, msg string) {
	log.Error("multi-agent job failed", zap.String("reason", msg))
	_ = s.repo.MarkFailed(ctx, id, msg)
}

func extractReviewJSON(s string) string {
	start := 0
	for i, ch := range s {
		if ch == '{' {
			start = i
			break
		}
	}
	end := len(s) - 1
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '}' {
			end = i
			break
		}
	}
	if start < end {
		return s[start : end+1]
	}
	return s
}
