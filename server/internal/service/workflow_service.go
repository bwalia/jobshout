package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/executor"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/tools"
	wfengine "github.com/jobshout/server/internal/workflow"
)

// WorkflowService handles CRUD and execution of multi-agent workflows.
type WorkflowService interface {
	Create(ctx context.Context, orgID uuid.UUID, createdBy uuid.UUID, req model.CreateWorkflowRequest) (*model.Workflow, error)
	GetByID(ctx context.Context, id uuid.UUID) (*model.Workflow, error)
	ListByOrg(ctx context.Context, orgID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.Workflow], error)
	Update(ctx context.Context, id uuid.UUID, req model.UpdateWorkflowRequest) (*model.Workflow, error)
	Delete(ctx context.Context, id uuid.UUID) error

	Execute(ctx context.Context, wfID uuid.UUID, orgID uuid.UUID, triggeredBy uuid.UUID, req model.ExecuteWorkflowRequest) (*model.WorkflowRun, error)
	GetRunByID(ctx context.Context, id uuid.UUID) (*model.WorkflowRun, error)
	ListRuns(ctx context.Context, workflowID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.WorkflowRun], error)

	// RunJobControl: the Tasks menu's view of a run and its Stop, Resume and
	// Retry. Every run is recorded as a job (id = run id) when it starts.
	RunJobControl
}

// RunJobControl is what the Tasks menu drives on work that has its own run
// row (workflow runs, goals, multi-agent jobs). Job id = run id. Pause is a
// request the run reads between steps (jobs.Check); it then saves what it
// has and ends paused.
type RunJobControl interface {
	// RunState reports the run's status, progress and current step.
	RunState(ctx context.Context, orgID, runID uuid.UUID) (*jobs.State, error)
	// StopRun marks the run stopped and cancels it: at once on this replica,
	// within a few seconds on the replica executing it.
	StopRun(ctx context.Context, orgID, runID uuid.UUID, by *uuid.UUID) error
	// ResumeRun continues a paused run from its next step. checkpoint is what
	// the run saved on the job when it paused (may be empty).
	ResumeRun(ctx context.Context, orgID, runID uuid.UUID, by *uuid.UUID, checkpoint []byte) error
	// RetryRun starts the same work again and returns the new run's id,
	// which is its job's id.
	RetryRun(ctx context.Context, orgID, runID uuid.UUID, by uuid.UUID) (uuid.UUID, error)
	// AbandonRun fails a run left executing by a server that went away (its
	// task's heartbeat stopped). A paused or finished run is left alone.
	AbandonRun(ctx context.Context, orgID, runID uuid.UUID, reason string) error
}

// executingOnly drops paused from a list of live statuses: a paused run is
// not executing anywhere, so it can't have been abandoned.
func executingOnly(live []string, paused string) []string {
	out := make([]string, 0, len(live))
	for _, st := range live {
		if st != paused {
			out = append(out, st)
		}
	}
	return out
}

// dagRunner is the DAG engine (an interface so tests can stand in for it).
type dagRunner interface {
	ExecuteWith(ctx context.Context, wf *model.Workflow, run *model.WorkflowRun, input map[string]any, ctl wfengine.Control) (map[string]string, error)
}

type workflowService struct {
	wfRepo       repository.WorkflowRepository
	agentRepo    repository.AgentRepository
	execRepo     repository.ExecutionRepository
	toolPermRepo repository.AgentToolRepository
	dagEngine    dagRunner
	logger       *zap.Logger
	live         watchedRuns
}

// NewWorkflowService creates a WorkflowService wired to the given DAG engine.
func NewWorkflowService(
	wfRepo repository.WorkflowRepository,
	agentRepo repository.AgentRepository,
	execRepo repository.ExecutionRepository,
	toolPermRepo repository.AgentToolRepository,
	dagEngine *wfengine.Engine,
	logger *zap.Logger,
) WorkflowService {
	return &workflowService{
		wfRepo:       wfRepo,
		agentRepo:    agentRepo,
		execRepo:     execRepo,
		toolPermRepo: toolPermRepo,
		dagEngine:    dagEngine,
		logger:       logger,
	}
}

func (s *workflowService) Create(ctx context.Context, orgID uuid.UUID, createdBy uuid.UUID, req model.CreateWorkflowRequest) (*model.Workflow, error) {
	wf := &model.Workflow{
		ID:          uuid.New(),
		OrgID:       orgID,
		Name:        req.Name,
		Description: req.Description,
		Status:      "draft",
		CreatedBy:   &createdBy,
	}

	steps, err := buildSteps(wf.ID, req.Steps)
	if err != nil {
		return nil, err
	}
	wf.Steps = steps

	if err := s.wfRepo.Create(ctx, wf); err != nil {
		return nil, fmt.Errorf("workflow_svc: create: %w", err)
	}
	return wf, nil
}

// buildSteps converts step requests into model steps with fresh IDs.
func buildSteps(workflowID uuid.UUID, reqs []model.CreateWorkflowStepRequest) ([]model.WorkflowStep, error) {
	var steps []model.WorkflowStep
	for i, sr := range reqs {
		agentID, err := uuid.Parse(sr.AgentID)
		if err != nil {
			return nil, fmt.Errorf("workflow_svc: invalid agent_id in step %d: %w", i, err)
		}
		steps = append(steps, model.WorkflowStep{
			ID:            uuid.New(),
			WorkflowID:    workflowID,
			Name:          sr.Name,
			AgentID:       agentID,
			InputTemplate: sr.InputTemplate,
			Position:      sr.Position,
			DependsOn:     sr.DependsOn,
			EngineType:    sr.EngineType,
		})
	}
	return steps, nil
}

func (s *workflowService) GetByID(ctx context.Context, id uuid.UUID) (*model.Workflow, error) {
	wf, err := s.wfRepo.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("workflow_svc: get: %w", err)
	}
	return wf, nil
}

func (s *workflowService) ListByOrg(ctx context.Context, orgID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.Workflow], error) {
	return s.wfRepo.ListByOrg(ctx, orgID, params)
}

func (s *workflowService) Update(ctx context.Context, id uuid.UUID, req model.UpdateWorkflowRequest) (*model.Workflow, error) {
	wf, err := s.wfRepo.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("workflow_svc: find for update: %w", err)
	}

	if req.Name != nil {
		wf.Name = *req.Name
	}
	if req.Description != nil {
		wf.Description = req.Description
	}
	if req.Status != nil {
		wf.Status = *req.Status
	}
	// A workflow with no steps is a draft: it can't be made active. The
	// steps it will have are the ones in this request, if any.
	stepCount := len(wf.Steps)
	if req.Steps != nil {
		stepCount = len(req.Steps)
	}
	if wf.Status == model.WorkflowStatusActive && stepCount == 0 {
		return nil, ErrWorkflowNoSteps
	}

	if err := s.wfRepo.Update(ctx, wf); err != nil {
		return nil, fmt.Errorf("workflow_svc: update: %w", err)
	}

	// A steps payload replaces the whole DAG — this is how the visual builder
	// persists canvas edits.
	if req.Steps != nil {
		steps, err := buildSteps(wf.ID, req.Steps)
		if err != nil {
			return nil, err
		}
		if err := s.wfRepo.ReplaceSteps(ctx, wf.ID, steps); err != nil {
			return nil, fmt.Errorf("workflow_svc: replace steps: %w", err)
		}
		wf.Steps = steps
	}
	wf.StepCount = len(wf.Steps)
	return wf, nil
}

func (s *workflowService) Delete(ctx context.Context, id uuid.UUID) error {
	return s.wfRepo.Delete(ctx, id)
}

// ErrWorkflowNoSteps: a workflow with no steps can't be run or made active.
var ErrWorkflowNoSteps = errors.New("this workflow has no steps yet: add at least one step before running or activating it")

// activeWorkflowRun are the statuses a run can still be stopped from.
var activeWorkflowRun = []string{
	model.WorkflowRunStatusPending, model.WorkflowRunStatusRunning, model.WorkflowRunStatusPaused,
}

func (s *workflowService) Execute(ctx context.Context, wfID uuid.UUID, orgID uuid.UUID, triggeredBy uuid.UUID, req model.ExecuteWorkflowRequest) (*model.WorkflowRun, error) {
	wf, err := s.wfRepo.GetByID(ctx, wfID)
	if err != nil {
		return nil, fmt.Errorf("workflow_svc: load workflow: %w", err)
	}
	// Every caller (API, chat, scheduler) runs a workflow as an org; it must
	// be that org's.
	if wf.OrgID != orgID {
		return nil, fmt.Errorf("workflow_svc: workflow %s is not in this org", wfID)
	}
	// An empty DAG used to "complete" at once, which read as success.
	if len(wf.Steps) == 0 {
		return nil, ErrWorkflowNoSteps
	}

	input := req.Input
	if input == nil {
		input = map[string]any{}
	}

	run := &model.WorkflowRun{
		ID:         uuid.New(),
		WorkflowID: wfID,
		OrgID:      orgID,
		Status:     model.WorkflowRunStatusPending,
		Input:      input,
		Outputs:    map[string]string{},
		// A schedule with no creator runs as nobody (uuid.Nil is not a user).
		TriggeredBy: userRef(triggeredBy),
	}

	if err := s.wfRepo.CreateRun(ctx, run); err != nil {
		return nil, fmt.Errorf("workflow_svc: create run record: %w", err)
	}

	// Mark as running.
	now := time.Now()
	run.Status = model.WorkflowRunStatusRunning
	run.StartedAt = &now
	_ = s.wfRepo.UpdateRun(ctx, run)

	// Every run, whoever starts it, is a task in the Tasks menu; the
	// workflow driver keeps it in step with this row.
	jobs.Start(ctx, jobs.Spec{
		ID:       run.ID,
		OrgID:    orgID,
		UserID:   run.TriggeredBy,
		Title:    "Workflow: " + clipTitle(wf.Name, 200),
		Source:   "Workflows",
		Type:     jobs.TypeWorkflow,
		Input:    map[string]any{"workflow_id": wfID, "input": input},
		CanPause: true,
		RunKind:  RunKindWorkflow,
		RunID:    &run.ID,
	})

	// Execute asynchronously so the HTTP handler can return immediately with
	// the run record, and callers can poll GET /runs/{id} for the result.
	go s.runAsync(wf, run, input, nil)

	return run, nil
}

// runAsync runs the workflow's steps; done are the outputs of steps an
// earlier attempt finished (a resumed run), which are not run again.
func (s *workflowService) runAsync(wf *model.Workflow, run *model.WorkflowRun, input map[string]any, done map[string]string) {
	log := s.logger.With(
		zap.String("workflow_id", wf.ID.String()),
		zap.String("run_id", run.ID.String()),
	)
	log.Info("workflow run started", zap.Int("steps_already_done", len(done)))

	base := jobs.WithJob(tools.WithOrg(context.Background(), run.OrgID), run.ID)
	ctx, end := s.live.begin(base, run.ID, func(ctx context.Context) bool {
		r, err := s.wfRepo.GetRunByID(ctx, run.ID)
		return err == nil && r.Status == model.WorkflowRunStatusStopped
	})
	defer end()
	// Writes after a Stop still need a live context; the guards keep the row
	// stopped.
	db := context.WithoutCancel(ctx)

	outputs, err := s.dagEngine.ExecuteWith(ctx, wf, run, input, wfengine.Control{
		Completed:   done,
		ShouldPause: pauseRequested,
		OnStepDone: func(_ string, outputs map[string]string) {
			if serr := s.wfRepo.SaveRunOutputs(db, run.ID, outputs); serr != nil {
				log.Warn("failed to save step outputs", zap.Error(serr))
			}
		},
	})
	if outputs == nil {
		outputs = map[string]string{}
	}
	run.Outputs = outputs

	running := []string{model.WorkflowRunStatusRunning, model.WorkflowRunStatusPending}
	switch {
	case errors.Is(err, wfengine.ErrPaused):
		ok, perr := s.wfRepo.SetRunStatus(db, run.ID, model.WorkflowRunStatusPaused, running, outputs, nil)
		if perr != nil || !ok {
			log.Warn("workflow run could not be marked paused", zap.Bool("updated", ok), zap.Error(perr))
			return
		}
		run.Status = model.WorkflowRunStatusPaused
		jobs.Paused(run.ID, nil)
		log.Info("workflow run paused", zap.Int("steps_done", len(outputs)))
	case stoppedByUser(ctx):
		// StopRun already marked the row; keep the outputs of finished steps.
		_ = s.wfRepo.SaveRunOutputs(db, run.ID, outputs)
		run.Status = model.WorkflowRunStatusStopped
		log.Info("workflow run stopped", zap.Int("steps_done", len(outputs)))
	case err != nil:
		log.Error("workflow run failed", zap.Error(err))
		errMsg := err.Error()
		run.Status = model.WorkflowRunStatusFailed
		run.ErrorMessage = &errMsg
		if _, uerr := s.wfRepo.SetRunStatus(db, run.ID, run.Status, running, outputs, &errMsg); uerr != nil {
			log.Error("failed to update run record", zap.Error(uerr))
		}
	default:
		log.Info("workflow run completed", zap.Int("steps", len(outputs)))
		run.Status = model.WorkflowRunStatusCompleted
		if _, uerr := s.wfRepo.SetRunStatus(db, run.ID, run.Status, running, outputs, nil); uerr != nil {
			log.Error("failed to update run record", zap.Error(uerr))
		}
	}
}

// orgRun loads a run of org orgID.
func (s *workflowService) orgRun(ctx context.Context, orgID, runID uuid.UUID) (*model.WorkflowRun, error) {
	run, err := s.wfRepo.GetRunByID(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.OrgID != orgID {
		return nil, fmt.Errorf("workflow_svc: run %s is not in this org", runID)
	}
	return run, nil
}

func (s *workflowService) RunState(ctx context.Context, orgID, runID uuid.UUID) (*jobs.State, error) {
	run, err := s.orgRun(ctx, orgID, runID)
	if err != nil {
		return nil, err
	}
	st := &jobs.State{}
	switch run.Status {
	case model.WorkflowRunStatusPending, model.WorkflowRunStatusRunning:
		st.Status = jobs.StatusRunning
		wf, werr := s.wfRepo.GetByID(ctx, run.WorkflowID)
		if werr == nil {
			st.Progress, st.Message = workflowProgress(wf, run.Outputs)
		}
	case model.WorkflowRunStatusPaused:
		st.Status = jobs.StatusPaused
		if wf, werr := s.wfRepo.GetByID(ctx, run.WorkflowID); werr == nil {
			st.Progress, _ = workflowProgress(wf, run.Outputs)
			st.Message = fmt.Sprintf("Paused after %d of %d steps", doneSteps(wf, run.Outputs), len(wf.Steps))
		}
	case model.WorkflowRunStatusStopped:
		st.Status = jobs.StatusStopped
	case model.WorkflowRunStatusCompleted:
		st.Status = jobs.StatusCompleted
		st.Result = jobs.Result{URL: "/workflows/" + run.WorkflowID.String(), Label: "Open workflow"}
	case model.WorkflowRunStatusFailed:
		st.Status = jobs.StatusFailed
		if run.ErrorMessage != nil {
			st.Error = *run.ErrorMessage
		}
	default:
		st.Status = jobs.StatusRunning
	}
	return st, nil
}

func doneSteps(wf *model.Workflow, outputs map[string]string) int {
	n := 0
	for _, step := range wf.Steps {
		if _, ok := outputs[step.Name]; ok {
			n++
		}
	}
	return n
}

// workflowProgress is steps done / total, and the step(s) running now: those
// not done whose dependencies all are.
func workflowProgress(wf *model.Workflow, outputs map[string]string) (*int, string) {
	total := len(wf.Steps)
	done := doneSteps(wf, outputs)
	var running []string
	for _, step := range wf.Steps {
		if _, ok := outputs[step.Name]; ok {
			continue
		}
		ready := true
		for _, dep := range step.DependsOn {
			if _, ok := outputs[dep]; !ok {
				ready = false
				break
			}
		}
		if ready {
			running = append(running, step.Name)
		}
	}
	var msg string
	switch {
	case total == 0:
		msg = "Starting"
	case len(running) == 1:
		msg = fmt.Sprintf("Step %d of %d: %s", done+1, total, running[0])
	case len(running) > 1:
		msg = fmt.Sprintf("Steps %d–%d of %d: %s", done+1, done+len(running), total, strings.Join(running, ", "))
	default:
		msg = fmt.Sprintf("%d of %d steps done", done, total)
	}
	return stepPct(done, total), msg
}

func (s *workflowService) StopRun(ctx context.Context, orgID, runID uuid.UUID, _ *uuid.UUID) error {
	if _, err := s.orgRun(ctx, orgID, runID); err != nil {
		return err
	}
	msg := "Stopped by a user"
	if _, err := s.wfRepo.SetRunStatus(ctx, runID, model.WorkflowRunStatusStopped, activeWorkflowRun, nil, &msg); err != nil {
		return err
	}
	// Whether or not the row moved (it may have just finished), make sure
	// nothing keeps running here.
	s.live.stop(runID)
	return nil
}

func (s *workflowService) AbandonRun(ctx context.Context, orgID, runID uuid.UUID, reason string) error {
	if _, err := s.orgRun(ctx, orgID, runID); err != nil {
		return err
	}
	_, err := s.wfRepo.SetRunStatus(ctx, runID, model.WorkflowRunStatusFailed,
		executingOnly(activeWorkflowRun, model.WorkflowRunStatusPaused), nil, &reason)
	return err
}

func (s *workflowService) ResumeRun(ctx context.Context, orgID, runID uuid.UUID, _ *uuid.UUID, _ []byte) error {
	run, err := s.orgRun(ctx, orgID, runID)
	if err != nil {
		return err
	}
	if run.Status != model.WorkflowRunStatusPaused {
		return invalidTransition("Only a paused workflow run can be resumed; this one is " + run.Status + ".")
	}
	wf, err := s.wfRepo.GetByID(ctx, run.WorkflowID)
	if err != nil {
		return fmt.Errorf("workflow_svc: load workflow: %w", err)
	}
	ok, err := s.wfRepo.SetRunStatus(ctx, runID, model.WorkflowRunStatusRunning, []string{model.WorkflowRunStatusPaused}, nil, nil)
	if err != nil {
		return err
	}
	if !ok {
		return invalidTransition("This workflow run is no longer paused.")
	}
	run.Status = model.WorkflowRunStatusRunning
	// The run carries on from its next step: the finished steps' outputs are
	// in the row (whichever replica ran them).
	go s.runAsync(wf, run, run.Input, run.Outputs)
	return nil
}

func (s *workflowService) RetryRun(ctx context.Context, orgID, runID uuid.UUID, by uuid.UUID) (uuid.UUID, error) {
	run, err := s.orgRun(ctx, orgID, runID)
	if err != nil {
		return uuid.Nil, err
	}
	nr, err := s.Execute(ctx, run.WorkflowID, orgID, by, model.ExecuteWorkflowRequest{Input: run.Input})
	if err != nil {
		return uuid.Nil, err
	}
	return nr.ID, nil
}

func (s *workflowService) GetRunByID(ctx context.Context, id uuid.UUID) (*model.WorkflowRun, error) {
	return s.wfRepo.GetRunByID(ctx, id)
}

func (s *workflowService) ListRuns(ctx context.Context, workflowID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.WorkflowRun], error) {
	return s.wfRepo.ListRuns(ctx, workflowID, params)
}

// dagPersister adapts ExecutionRepository to the wfengine.ExecutionPersister interface.
type dagPersister struct {
	execRepo repository.ExecutionRepository
}

func NewDagPersister(execRepo repository.ExecutionRepository) wfengine.ExecutionPersister {
	return &dagPersister{execRepo: execRepo}
}

func (p *dagPersister) RecordStarted(ctx context.Context, execID uuid.UUID, agentID uuid.UUID, orgID uuid.UUID, runID uuid.UUID, stepID uuid.UUID, prompt string) error {
	exec := &model.AgentExecution{
		ID:            execID,
		AgentID:       agentID,
		OrgID:         orgID,
		WorkflowRunID: &runID,
		StepID:        &stepID,
		InputPrompt:   prompt,
		Status:        model.ExecutionStatusPending,
	}
	if err := p.execRepo.Create(ctx, exec); err != nil {
		return err
	}
	return p.execRepo.MarkStarted(ctx, execID)
}

func (p *dagPersister) RecordCompleted(ctx context.Context, execID uuid.UUID, result executor.Result) error {
	return p.execRepo.PersistResult(ctx, execID, result)
}
