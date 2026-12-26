package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/executor"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
)

// GoalService manages the lifecycle of autonomous agent goals.
type GoalService interface {
	CreateGoal(ctx context.Context, orgID, agentID uuid.UUID, req model.CreateGoalRequest) (*model.AgentGoal, error)
	GetGoal(ctx context.Context, id uuid.UUID) (*model.AgentGoal, error)
	ListGoals(ctx context.Context, agentID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.AgentGoal], error)

	// RunJobControl: every goal is a job in the Tasks menu (id = goal id).
	RunJobControl
}

// goalRunner runs the autonomous loop (executor.AutonomousExecutor).
type goalRunner interface {
	RunGoalWith(ctx context.Context, goalID uuid.UUID, agent *model.Agent, agentTools []string, ctl executor.GoalControl) executor.GoalResult
}

type goalService struct {
	goalRepo     repository.GoalRepository
	agentRepo    repository.AgentRepository
	autoExec     goalRunner
	toolPermRepo repository.AgentToolRepository
	logger       *zap.Logger
	live         watchedRuns
}

// goalLive are the statuses of a goal that is running or paused.
var goalLive = []string{
	model.GoalStatusPending, model.GoalStatusPlanning, model.GoalStatusExecuting,
	model.GoalStatusReflecting, model.GoalStatusPaused,
}

func NewGoalService(
	goalRepo repository.GoalRepository,
	agentRepo repository.AgentRepository,
	toolPermRepo repository.AgentToolRepository,
	autoExec *executor.AutonomousExecutor,
	logger *zap.Logger,
) GoalService {
	return &goalService{
		goalRepo:     goalRepo,
		agentRepo:    agentRepo,
		toolPermRepo: toolPermRepo,
		autoExec:     autoExec,
		logger:       logger,
	}
}

func (s *goalService) CreateGoal(ctx context.Context, orgID, agentID uuid.UUID, req model.CreateGoalRequest) (*model.AgentGoal, error) {
	agent, err := s.agentRepo.FindByID(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("goal_svc: agent not found: %w", err)
	}
	if agent == nil || agent.OrgID != orgID {
		return nil, ErrAgentNotFound
	}

	maxIter := req.MaxIter
	if maxIter <= 0 {
		maxIter = executor.MaxGoalIterations
	}

	goal := &model.AgentGoal{
		ID:        uuid.New(),
		AgentID:   agentID,
		OrgID:     orgID,
		SessionID: req.SessionID,
		GoalText:  req.GoalText,
		Plan:      []model.PlanStep{},
		Status:    model.GoalStatusPending,
		MaxIter:   maxIter,
	}

	if err := s.goalRepo.Create(ctx, goal); err != nil {
		return nil, fmt.Errorf("goal_svc: create: %w", err)
	}

	// Every goal, whoever sets it, is a task in the Tasks menu; the goal
	// driver keeps it in step with this row.
	jobs.Start(ctx, jobs.Spec{
		ID:       goal.ID,
		OrgID:    orgID,
		UserID:   req.StartedBy,
		Title:    "Goal: " + clipTitle(goal.GoalText, 200),
		Source:   "Goals",
		Type:     jobs.TypeAgentRun,
		AgentID:  &agentID,
		Input:    map[string]any{"agent_id": agentID, "goal_text": goal.GoalText, "max_iter": goal.MaxIter},
		CanPause: true,
		RunKind:  RunKindGoal,
		RunID:    &goal.ID,
	})

	// Load agent tools for execution.
	agentTools, _ := s.toolPermRepo.ListByAgent(ctx, agentID)

	// Run the autonomous loop asynchronously.
	go s.run(goal.ID, agent, agentTools, false)

	return goal, nil
}

// run runs the goal's loop; resume carries on from its saved plan.
func (s *goalService) run(goalID uuid.UUID, agent *model.Agent, agentTools []string, resume bool) {
	log := s.logger.With(zap.String("goal_id", goalID.String()))
	log.Info("starting autonomous goal execution", zap.Bool("resume", resume))

	ctx, end := s.live.begin(jobs.WithJob(context.Background(), goalID), goalID, func(ctx context.Context) bool {
		g, err := s.goalRepo.GetByID(ctx, goalID)
		return err == nil && g.Status == model.GoalStatusStopped
	})
	defer end()

	result := s.autoExec.RunGoalWith(ctx, goalID, agent, agentTools, executor.GoalControl{
		Resume:      resume,
		ShouldPause: pauseRequested,
	})
	switch {
	case errors.Is(result.Err, executor.ErrGoalPaused):
		jobs.Paused(goalID, nil)
		log.Info("autonomous goal paused", zap.Int("steps_done", result.Iterations))
	case stoppedByUser(ctx):
		log.Info("autonomous goal stopped", zap.Int("steps_done", result.Iterations))
	case result.Err != nil:
		log.Error("autonomous goal failed", zap.Error(result.Err))
	default:
		log.Info("autonomous goal completed",
			zap.Int("iterations", result.Iterations),
			zap.String("reflection", result.Reflection),
		)
	}
}

func (s *goalService) orgGoal(ctx context.Context, orgID, goalID uuid.UUID) (*model.AgentGoal, error) {
	g, err := s.goalRepo.GetByID(ctx, goalID)
	if err != nil {
		return nil, err
	}
	if g.OrgID != orgID {
		return nil, fmt.Errorf("goal_svc: goal %s is not in this org", goalID)
	}
	return g, nil
}

func (s *goalService) RunState(ctx context.Context, orgID, goalID uuid.UUID) (*jobs.State, error) {
	g, err := s.orgGoal(ctx, orgID, goalID)
	if err != nil {
		return nil, err
	}
	done := 0
	next := -1
	for i, step := range g.Plan {
		if step.Completed {
			done++
		} else if next < 0 {
			next = i
		}
	}
	total := len(g.Plan)
	st := &jobs.State{Status: jobs.StatusRunning}
	switch g.Status {
	case model.GoalStatusPending:
		st.Message = "Starting"
	case model.GoalStatusPlanning:
		st.Message = "Planning the steps"
	case model.GoalStatusExecuting:
		st.Progress = stepPct(done, total)
		if next >= 0 {
			st.Message = fmt.Sprintf("Step %d of %d: %s", next+1, total, clipTitle(g.Plan[next].Description, 200))
		}
	case model.GoalStatusReflecting:
		st.Progress = stepPct(total, total)
		st.Message = "Reflecting on the results"
	case model.GoalStatusPaused:
		st.Status = jobs.StatusPaused
		st.Progress = stepPct(done, total)
		st.Message = fmt.Sprintf("Paused after %d of %d steps", done, total)
	case model.GoalStatusStopped:
		st.Status = jobs.StatusStopped
	case model.GoalStatusCompleted:
		st.Status = jobs.StatusCompleted
		st.Result = jobs.Result{URL: "/agents/" + g.AgentID.String(), Label: "Open agent"}
	case model.GoalStatusFailed:
		st.Status = jobs.StatusFailed
		if g.ErrorMsg != nil {
			st.Error = *g.ErrorMsg
		}
	}
	return st, nil
}

func (s *goalService) StopRun(ctx context.Context, orgID, goalID uuid.UUID, _ *uuid.UUID) error {
	if _, err := s.orgGoal(ctx, orgID, goalID); err != nil {
		return err
	}
	msg := "Stopped by a user"
	if _, err := s.goalRepo.SetStatus(ctx, goalID, model.GoalStatusStopped, goalLive, &msg); err != nil {
		// A database without the stopped status (migration 090 not applied)
		// still ends the goal, as failed with the reason.
		s.logger.Warn("goal_svc: could not mark goal stopped; marking it failed", zap.Error(err))
		if ferr := s.goalRepo.MarkFailed(ctx, goalID, msg); ferr != nil {
			return ferr
		}
	}
	s.live.stop(goalID)
	return nil
}

func (s *goalService) AbandonRun(ctx context.Context, orgID, goalID uuid.UUID, reason string) error {
	if _, err := s.orgGoal(ctx, orgID, goalID); err != nil {
		return err
	}
	_, err := s.goalRepo.SetStatus(ctx, goalID, model.GoalStatusFailed, executingOnly(goalLive, model.GoalStatusPaused), &reason)
	return err
}

func (s *goalService) ResumeRun(ctx context.Context, orgID, goalID uuid.UUID, _ *uuid.UUID, _ []byte) error {
	g, err := s.orgGoal(ctx, orgID, goalID)
	if err != nil {
		return err
	}
	if g.Status != model.GoalStatusPaused {
		return invalidTransition("Only a paused goal can be resumed; this one is " + g.Status + ".")
	}
	agent, err := s.agentRepo.FindByID(ctx, g.AgentID)
	if err != nil {
		return fmt.Errorf("goal_svc: agent not found: %w", err)
	}
	ok, err := s.goalRepo.SetStatus(ctx, goalID, model.GoalStatusExecuting, []string{model.GoalStatusPaused}, nil)
	if err != nil {
		return err
	}
	if !ok {
		return invalidTransition("This goal is no longer paused.")
	}
	agentTools, _ := s.toolPermRepo.ListByAgent(ctx, g.AgentID)
	go s.run(goalID, agent, agentTools, true)
	return nil
}

func (s *goalService) RetryRun(ctx context.Context, orgID, goalID uuid.UUID, by uuid.UUID) (uuid.UUID, error) {
	g, err := s.orgGoal(ctx, orgID, goalID)
	if err != nil {
		return uuid.Nil, err
	}
	ng, err := s.CreateGoal(ctx, orgID, g.AgentID, model.CreateGoalRequest{
		GoalText: g.GoalText, SessionID: g.SessionID, MaxIter: g.MaxIter, StartedBy: userRef(by),
	})
	if err != nil {
		return uuid.Nil, err
	}
	return ng.ID, nil
}

func (s *goalService) GetGoal(ctx context.Context, id uuid.UUID) (*model.AgentGoal, error) {
	return s.goalRepo.GetByID(ctx, id)
}

func (s *goalService) ListGoals(ctx context.Context, agentID uuid.UUID, params model.PaginationParams) (*model.PaginatedResponse[model.AgentGoal], error) {
	return s.goalRepo.ListByAgent(ctx, agentID, params)
}
