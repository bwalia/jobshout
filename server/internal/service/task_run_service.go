package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/llmtrace"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/runcontrol"
	"github.com/jobshout/server/internal/tools"
)

// ErrTaskRunNotFound is returned when a run does not exist, or exists but
// belongs to a different organization — the two cases are deliberately
// indistinguishable across the org boundary, matching PentestService.
var ErrTaskRunNotFound = errors.New("task run not found")

// TaskRunService launches and reads on-demand agent runs of a board task.
type TaskRunService interface {
	// CreateRun validates the task and agent against orgID, writes a queued run,
	// and launches it asynchronously. It returns the queued run immediately; the
	// caller polls GetRun for progress. requestedBy records who launched it and
	// may be nil.
	CreateRun(ctx context.Context, taskID uuid.UUID, req model.CreateTaskRunRequest, orgID uuid.UUID, requestedBy *uuid.UUID) (*model.TaskRun, error)
	// GetRun returns the run only if it belongs to orgID; otherwise ErrTaskRunNotFound.
	GetRun(ctx context.Context, runID, orgID uuid.UUID) (*model.TaskRun, error)
	// ListRuns lists the runs of a task, scoped to orgID.
	ListRuns(ctx context.Context, taskID, orgID uuid.UUID, pagination model.PaginationParams) (*model.PaginatedResponse[model.TaskRun], error)
	// ListOrgRuns lists every task run in the org, newest first. Optional
	// status and agentID narrow the page (empty / nil = no filter).
	ListOrgRuns(ctx context.Context, orgID uuid.UUID, pagination model.PaginationParams, status string, agentID *uuid.UUID) (*model.PaginatedResponse[model.TaskRun], error)
	// SyncFromExecution mirrors an execution's state onto the task run that
	// launched it, if any: used when a run paused for approval resumes
	// (running) and when the resume ends (completed, failed, or paused again).
	SyncFromExecution(ctx context.Context, exec *model.AgentExecution) error

	TaskRunControl
}

type taskRunService struct {
	runRepo     repository.TaskRunRepository
	taskRepo    repository.TaskRepository
	projectRepo repository.ProjectRepository
	agentRepo   repository.AgentRepository
	execSvc     ExecutionService
	logger      *zap.Logger
	// live holds the cancel func of each run executing in this process, so a
	// Stop served here aborts the in-flight model call at once. A run on
	// another replica sees the stop at its next iteration (PollControl).
	live liveRuns
}

func NewTaskRunService(
	runRepo repository.TaskRunRepository,
	taskRepo repository.TaskRepository,
	projectRepo repository.ProjectRepository,
	agentRepo repository.AgentRepository,
	execSvc ExecutionService,
	logger *zap.Logger,
) TaskRunService {
	return &taskRunService{
		runRepo:     runRepo,
		taskRepo:    taskRepo,
		projectRepo: projectRepo,
		agentRepo:   agentRepo,
		execSvc:     execSvc,
		logger:      logger,
	}
}

func (s *taskRunService) CreateRun(ctx context.Context, taskID uuid.UUID, req model.CreateTaskRunRequest, orgID uuid.UUID, requestedBy *uuid.UUID) (*model.TaskRun, error) {
	// Resolve the task and confirm it belongs to the caller's org via its
	// project. Tasks carry no org_id of their own — the boundary is the project.
	task, err := s.taskRepo.FindByID(ctx, taskID)
	if err != nil {
		return nil, ErrTaskRunNotFound
	}
	project, err := s.projectRepo.FindByID(ctx, task.ProjectID)
	if err != nil || project == nil || project.OrgID != orgID {
		return nil, ErrTaskRunNotFound
	}

	// Resolve which agent runs the task: an explicit override wins, else the
	// task's assigned agent. A task with neither cannot be run.
	agentID, err := resolveRunAgent(req.AgentID, task.AssignedAgentID)
	if err != nil {
		return nil, err
	}
	agent, err := s.agentRepo.FindByID(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("failed to load agent: %w", err)
	}
	if agent == nil {
		return nil, fmt.Errorf("agent not found")
	}
	if agent.OrgID != orgID {
		// Never run one org's task with another org's agent.
		return nil, fmt.Errorf("agent does not belong to organization")
	}

	prompt := buildRunPrompt(task, req)
	if strings.TrimSpace(prompt) == "" {
		return nil, fmt.Errorf("nothing to run: the task has no description and no prompt was provided")
	}

	provider, modelName := runModel(task, req)
	run := &model.TaskRun{
		ID:            uuid.New(),
		TaskID:        taskID,
		AgentID:       agentID,
		OrgID:         orgID,
		Status:        model.TaskRunStatusQueued,
		Prompt:        prompt,
		Engine:        req.Engine,
		ModelProvider: provider,
		ModelName:     modelName,
		SkillSlugs:    normalizeSlugs(req.SkillSlugs),
		Inputs:        req.Inputs,
		Debug:         req.Debug,
		RequestedBy:   requestedBy,
	}
	if err := s.runRepo.Create(ctx, run); err != nil {
		return nil, fmt.Errorf("failed to create task run: %w", err)
	}

	s.syncBoardStatus(ctx, taskID, run.Status, requestedBy)

	// Launch asynchronously and return the queued run at once: the HTTP request
	// must not block for the whole agent run (it can take minutes and would trip
	// the client's timeout). A detached context keeps the run alive past the
	// request. The Task Manager polls GetRun for progress.
	go s.execute(tools.WithOrg(context.Background(), run.OrgID), run, agentID, nil)

	s.logger.Info("task run queued",
		zap.String("run_id", run.ID.String()),
		zap.String("task_id", taskID.String()),
		zap.String("agent_id", agentID.String()),
	)
	return run, nil
}

// execute drives one queued run to a terminal state, or to paused. It runs in
// its own goroutine with a detached context; every failure path writes a
// terminal run row so a run is never left stuck as "running". resumeFrom is
// the checkpoint of a paused run being resumed, nil for a fresh run.
func (s *taskRunService) execute(ctx context.Context, run *model.TaskRun, agentID uuid.UUID, resumeFrom []byte) {
	ctx, cancel := context.WithCancel(ctx)
	s.live.add(run.ID, cancel)
	defer func() {
		s.live.remove(run.ID)
		cancel()
	}()

	now := time.Now()
	run.Status = model.TaskRunStatusRunning
	if run.StartedAt == nil {
		run.StartedAt = &now
	}
	if err := s.runRepo.Update(ctx, run); err != nil {
		s.logger.Warn("failed to mark task run running", zap.String("run_id", run.ID.String()), zap.Error(err))
	}
	if run.Status == model.TaskRunStatusStopped {
		return // stopped while queued
	}

	// Earlier segments of a resumed run: the new execution meters only itself.
	prior := struct {
		tokens  int
		cost    float64
		latency int
	}{run.TotalTokens, run.CostUSD, run.LatencyMs}

	ctx = runcontrol.With(ctx, runcontrol.Hooks{
		Poll:           s.pollControl(run.ID),
		SaveCheckpoint: func(ctx context.Context, state []byte) error { return s.runRepo.SaveCheckpoint(ctx, run.ID, state) },
		ResumeFrom:     resumeFrom,
	})

	// Link every LLM call of the execution to this task run and its task;
	// the executor's own trace label inherits both.
	ctx = llmtrace.WithTaskRun(ctx, run.TaskID.String(), run.ID.String())
	exec, err := s.execSvc.Execute(ctx, run.OrgID, agentID, model.ExecuteAgentRequest{
		Prompt:         run.Prompt,
		EngineOverride: run.Engine,
		ModelProvider:  run.ModelProvider,
		ModelName:      run.ModelName,
		SkillSlugs:     run.SkillSlugs,
	})

	// Persist with a context the Stop did not cancel.
	ctx = context.WithoutCancel(ctx)
	if err != nil {
		completedAt := time.Now()
		run.CompletedAt = &completedAt
		run.Status = model.TaskRunStatusFailed
		msg := err.Error()
		run.ErrorMessage = &msg
		s.finalize(ctx, run)
		return
	}

	applyExecution(run, exec)
	run.TotalTokens += prior.tokens
	run.CostUSD += prior.cost
	run.LatencyMs += prior.latency
	switch {
	case exec.ErrorMessage != nil && *exec.ErrorMessage == runcontrol.ErrPaused.Error():
		run.Status = model.TaskRunStatusPaused
		run.ErrorMessage = nil
		run.CompletedAt = nil
	case exec.ErrorMessage != nil && *exec.ErrorMessage == runcontrol.ErrStopped.Error():
		// Normally already stopped by StopRun; the guarded Update keeps it so.
		run.Status = model.TaskRunStatusStopped
	}
	s.finalize(ctx, run)
}

// pollControl is the run's between-iterations check. A read error never
// interrupts the run: it reads as "no request".
func (s *taskRunService) pollControl(runID uuid.UUID) func(context.Context) runcontrol.Signal {
	return func(ctx context.Context) runcontrol.Signal {
		pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		signal, status, err := s.runRepo.PollControl(pctx, runID)
		if err != nil {
			s.logger.Warn("task run control poll failed", zap.String("run_id", runID.String()), zap.Error(err))
			return runcontrol.None
		}
		if status == model.TaskRunStatusStopped || signal == string(runcontrol.Stop) {
			return runcontrol.Stop
		}
		if signal == string(runcontrol.Pause) {
			return runcontrol.Pause
		}
		return runcontrol.None
	}
}

// applyExecution mirrors the execution's summary onto the run so the runs list
// renders without a join; the full tool-call trace stays on the execution
// record. A paused execution makes the run awaiting_approval (not terminal, no
// completed_at) with the pending approval's id; a resuming one makes it running.
func applyExecution(run *model.TaskRun, exec *model.AgentExecution) {
	run.ExecutionID = &exec.ID
	run.Output = exec.Output
	run.ErrorMessage = exec.ErrorMessage
	run.TotalTokens = exec.TotalTokens
	run.CostUSD = exec.CostUSD
	run.LatencyMs = exec.LatencyMs
	run.Iterations = exec.Iterations
	run.PendingApprovalID = nil

	switch {
	case exec.Status == model.ExecutionStatusAwaitingApproval:
		run.Status = model.TaskRunStatusAwaitingApproval
		run.PendingApprovalID = exec.PendingApprovalID
		run.CompletedAt = nil
	case exec.Status == model.ExecutionStatusRunning || exec.Status == model.ExecutionStatusPending:
		run.Status = model.TaskRunStatusRunning
		run.CompletedAt = nil
	case exec.Status == model.ExecutionStatusFailed || exec.Status == model.ExecutionStatusCancelled || exec.ErrorMessage != nil:
		run.Status = model.TaskRunStatusFailed
		run.CompletedAt = completedAt(exec)
	default:
		run.Status = model.TaskRunStatusCompleted
		run.CompletedAt = completedAt(exec)
	}
}

func completedAt(exec *model.AgentExecution) *time.Time {
	if exec.CompletedAt != nil {
		return exec.CompletedAt
	}
	now := time.Now()
	return &now
}

func (s *taskRunService) SyncFromExecution(ctx context.Context, exec *model.AgentExecution) error {
	if exec == nil {
		return nil
	}
	run, err := s.runRepo.GetByExecutionID(ctx, exec.ID)
	if err != nil {
		return fmt.Errorf("task_run_svc: find run for execution %s: %w", exec.ID, err)
	}
	if run == nil {
		return nil // not launched as a task run (chat, workflow, API execute)
	}
	applyExecution(run, exec)
	s.finalize(ctx, run)
	return nil
}

func (s *taskRunService) finalize(ctx context.Context, run *model.TaskRun) {
	if err := s.runRepo.Update(ctx, run); err != nil {
		s.logger.Error("failed to persist terminal task run",
			zap.String("run_id", run.ID.String()),
			zap.String("status", run.Status),
			zap.Error(err),
		)
	}
	s.syncBoardStatus(ctx, run.TaskID, run.Status, nil)
}

// boardStatusForRun maps a generic task-run status onto the board column.
// A run paused for approval keeps the card in progress. Failed runs stay where they are (in_progress after start) so the card does
// not pretend the work is finished.
func boardStatusForRun(runStatus string) (taskStatus string, ok bool) {
	switch runStatus {
	case model.TaskRunStatusQueued, model.TaskRunStatusRunning, model.TaskRunStatusAwaitingApproval,
		model.TaskRunStatusPaused:
		return "in_progress", true
	case model.TaskRunStatusCompleted:
		return "done", true
	case model.TaskRunStatusStopped:
		// Stopped work is not done: back to To Do, ready to run again.
		return "todo", true
	default:
		return "", false
	}
}

func (s *taskRunService) syncBoardStatus(ctx context.Context, taskID uuid.UUID, runStatus string, changedBy *uuid.UUID) {
	status, ok := boardStatusForRun(runStatus)
	if !ok {
		return
	}
	if status == "done" || status == "todo" {
		active, err := s.runRepo.CountActiveByTask(ctx, taskID)
		if err != nil {
			s.logger.Warn("failed to count active task runs before done sync",
				zap.String("task_id", taskID.String()),
				zap.Error(err),
			)
			return
		}
		if active > 0 {
			return
		}
	}
	if err := s.taskRepo.TransitionStatus(ctx, taskID, status, changedBy); err != nil {
		s.logger.Warn("failed to sync board status from task run",
			zap.String("task_id", taskID.String()),
			zap.String("run_status", runStatus),
			zap.Error(err),
		)
	}
}

func (s *taskRunService) GetRun(ctx context.Context, runID, orgID uuid.UUID) (*model.TaskRun, error) {
	run, err := s.runRepo.GetByID(ctx, runID)
	if err != nil {
		return nil, ErrTaskRunNotFound
	}
	if run.OrgID != orgID {
		return nil, ErrTaskRunNotFound
	}
	return run, nil
}

func (s *taskRunService) ListRuns(ctx context.Context, taskID, orgID uuid.UUID, pagination model.PaginationParams) (*model.PaginatedResponse[model.TaskRun], error) {
	// Confirm the task belongs to the caller's org before listing its runs, so a
	// task ID from another org cannot be probed through the runs list.
	task, err := s.taskRepo.FindByID(ctx, taskID)
	if err != nil {
		return nil, ErrTaskRunNotFound
	}
	project, err := s.projectRepo.FindByID(ctx, task.ProjectID)
	if err != nil || project == nil || project.OrgID != orgID {
		return nil, ErrTaskRunNotFound
	}
	pagination.Normalize()
	return s.runRepo.ListByTask(ctx, taskID, pagination)
}

func (s *taskRunService) ListOrgRuns(ctx context.Context, orgID uuid.UUID, pagination model.PaginationParams, status string, agentID *uuid.UUID) (*model.PaginatedResponse[model.TaskRun], error) {
	pagination.Normalize()
	return s.runRepo.ListByOrg(ctx, orgID, pagination, repository.TaskRunListFilter{
		Status:  strings.TrimSpace(status),
		AgentID: agentID,
	})
}

// resolveRunAgent picks the agent for a run: the explicit override if present,
// otherwise the task's assigned agent. A task with neither is an error the
// caller surfaces as a 400.
func resolveRunAgent(override, assigned *uuid.UUID) (uuid.UUID, error) {
	if override != nil && *override != uuid.Nil {
		return *override, nil
	}
	if assigned != nil && *assigned != uuid.Nil {
		return *assigned, nil
	}
	return uuid.Nil, fmt.Errorf("no agent to run this task: assign an agent or pass agent_id")
}

// buildRunPrompt derives the prompt for a run: an explicit prompt override wins
// over the task's title+description, and any key/value inputs are appended as a
// context block regardless.
func buildRunPrompt(task *model.Task, req model.CreateTaskRunRequest) string {
	var b strings.Builder
	if req.Prompt != nil && strings.TrimSpace(*req.Prompt) != "" {
		b.WriteString(strings.TrimSpace(*req.Prompt))
	} else {
		b.WriteString(strings.TrimSpace(task.Title))
		if task.Description != nil && strings.TrimSpace(*task.Description) != "" {
			b.WriteString("\n\n")
			b.WriteString(strings.TrimSpace(*task.Description))
		}
	}
	if len(req.Inputs) > 0 {
		b.WriteString("\n\n## Inputs\n")
		// Deterministic order so re-runs with the same inputs read identically.
		keys := make([]string, 0, len(req.Inputs))
		for k := range req.Inputs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(fmt.Sprintf("- %s: %v\n", k, req.Inputs[k]))
		}
	}
	return strings.TrimSpace(b.String())
}

// normalizeSlugs trims, lowercases and de-duplicates skill slugs, dropping
// blanks, so the stored set is clean and the executor lookup is stable.
func normalizeSlugs(slugs []string) []string {
	if len(slugs) == 0 {
		return []string{}
	}
	seen := make(map[string]bool, len(slugs))
	out := make([]string, 0, len(slugs))
	for _, s := range slugs {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// runModel is the model a run uses: the run request's own choice, else the
// task's model override, else nothing (the agent's model applies).
func runModel(task *model.Task, req model.CreateTaskRunRequest) (*string, *string) {
	if req.ModelProvider != nil || req.ModelName != nil {
		return req.ModelProvider, req.ModelName
	}
	if o := model.ModelOverrideFrom(task.Metadata); o != nil {
		p, m := o.Provider, o.Model
		return &p, &m
	}
	return nil, nil
}
