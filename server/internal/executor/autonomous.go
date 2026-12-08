package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/llmtrace"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/modelselect"
	"github.com/jobshout/server/internal/runcontrol"
)

// MaxGoalIterations caps how many plan+act cycles a goal can run.
const MaxGoalIterations = 5

// MemoryStore is the subset of repository.MemoryRepository needed by the executor.
// Defined here to avoid an import cycle (repository → executor → repository).
type MemoryStore interface {
	AppendLongTerm(ctx context.Context, mem *model.AgentMemoryLongTerm) error
	SearchLongTerm(ctx context.Context, agentID uuid.UUID, query string, limit int) ([]model.AgentMemoryLongTerm, error)
}

// GoalStore is the subset of repository.GoalRepository needed by the executor.
type GoalStore interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.AgentGoal, error)
	UpdateStatus(ctx context.Context, id uuid.UUID, status string) error
	UpdatePlan(ctx context.Context, id uuid.UUID, plan []model.PlanStep) error
	MarkStarted(ctx context.Context, id uuid.UUID) error
	MarkCompleted(ctx context.Context, id uuid.UUID, reflection string) error
	MarkFailed(ctx context.Context, id uuid.UUID, errMsg string) error
	IncrementIteration(ctx context.Context, id uuid.UUID) error
	// SetStatus moves a goal to status to only while it is in one of from.
	SetStatus(ctx context.Context, id uuid.UUID, to string, from []string, errMsg *string) (bool, error)
}

// ErrGoalPaused ends RunGoalWith when GoalControl.ShouldPause asked it to
// pause: the goal is saved as paused with its plan (finished steps marked,
// with their outputs), and a later RunGoalWith with Resume carries on from
// the next step.
var ErrGoalPaused = errors.New("goal paused")

// GoalControl lets a caller pause a goal between steps and resume it later.
type GoalControl struct {
	// Resume continues from the plan the goal already has: its completed
	// steps are not run again, and their outputs are the earlier results.
	Resume bool
	// ShouldPause is asked before each step.
	ShouldPause func(ctx context.Context) bool
}

// goalActive are the statuses a running goal can be paused from.
var goalActive = []string{model.GoalStatusPending, model.GoalStatusPlanning, model.GoalStatusExecuting, model.GoalStatusReflecting}

// GoalResult holds the outcome of an autonomous goal execution.
type GoalResult struct {
	GoalID       uuid.UUID
	Plan         []model.PlanStep
	Observations []string
	Reflection   string
	Iterations   int
	Err          error
}

// AutonomousExecutor wraps the base ReAct Executor to provide a
// Goal → Plan → Act → Observe → Reflect loop.
type AutonomousExecutor struct {
	base     *Executor
	llm      *llm.Router
	memory   MemoryStore
	goalRepo GoalStore
	selector *modelselect.Selector
	logger   *zap.Logger
}

// NewAutonomousExecutor creates an AutonomousExecutor that delegates Act-phase
// execution to the existing ReAct executor.
func NewAutonomousExecutor(
	base *Executor,
	llmRouter *llm.Router,
	memoryRepo MemoryStore,
	goalRepo GoalStore,
	logger *zap.Logger,
) *AutonomousExecutor {
	return &AutonomousExecutor{
		base:     base,
		llm:      llmRouter,
		memory:   memoryRepo,
		goalRepo: goalRepo,
		logger:   logger,
	}
}

// WithAutoSelect attaches a per-task model selector, so an agent whose
// ModelProvider is "auto" gets planning and reflection sized independently —
// planning is held to a higher quality bar than an individual step, because a
// bad plan wastes every step that follows it. Returns the receiver for fluent
// wiring; leaving it unset keeps the previous behaviour.
func (a *AutonomousExecutor) WithAutoSelect(s *modelselect.Selector) *AutonomousExecutor {
	a.selector = s
	return a
}

// RunGoal executes the full autonomous loop for a goal.
func (a *AutonomousExecutor) RunGoal(
	ctx context.Context,
	goalID uuid.UUID,
	agent *model.Agent,
	agentTools []string,
) GoalResult {
	return a.RunGoalWith(ctx, goalID, agent, agentTools, GoalControl{})
}

// RunGoalWith is RunGoal with pause and resume (see GoalControl). A goal
// whose ctx is cancelled ends at once; if a person stopped it (cause
// runcontrol.ErrStopped) its row is left as the Stop wrote it.
func (a *AutonomousExecutor) RunGoalWith(
	ctx context.Context,
	goalID uuid.UUID,
	agent *model.Agent,
	agentTools []string,
	ctl GoalControl,
) GoalResult {
	log := a.logger.With(
		zap.String("goal_id", goalID.String()),
		zap.String("agent_id", agent.ID.String()),
	)

	// Label the goal's own LLM calls (plan, reflect) for Langfuse. Steps
	// delegated to Executor.Run re-label themselves as executor runs with
	// their own execution session, which is what they are.
	ctx = llmtrace.WithTrace(ctx, llmtrace.TraceInfo{
		TraceName: "go-autonomous-run",
		SessionID: goalID.String(),
		AgentID:   agent.ID.String(),
		OrgID:     agent.OrgID.String(),
	})

	goal, err := a.goalRepo.GetByID(ctx, goalID)
	if err != nil {
		return GoalResult{GoalID: goalID, Err: fmt.Errorf("autonomous: load goal: %w", err)}
	}

	// Writes made after a cancel still need a live context; the store's
	// guards keep a stopped goal stopped.
	db := context.WithoutCancel(ctx)

	var plan []model.PlanStep
	var observations []string
	if ctl.Resume && len(goal.Plan) > 0 {
		plan = goal.Plan
		for _, step := range plan {
			if step.Completed {
				observations = append(observations, step.Output)
			}
		}
		log.Info("resuming goal", zap.Int("steps_done", len(observations)), zap.Int("steps", len(plan)))
	} else {
		// ── Phase 1: Plan ────────────────────────────────────────────────────────
		log.Info("phase: planning")
		if err := a.goalRepo.UpdateStatus(ctx, goalID, model.GoalStatusPlanning); err != nil {
			log.Warn("failed to update goal status to planning", zap.Error(err))
		}

		// Recall relevant long-term memories.
		var memories []string
		if mems, err := a.memory.SearchLongTerm(ctx, agent.ID, goal.GoalText, 5); err == nil {
			for _, m := range mems {
				memories = append(memories, m.Summary)
			}
		}

		generated, err := a.generatePlan(ctx, agent, goal.GoalText, memories)
		if err != nil {
			if ctx.Err() != nil {
				return a.cancelled(ctx, db, goalID, nil, nil)
			}
			errMsg := fmt.Sprintf("planning failed: %v", err)
			_ = a.goalRepo.MarkFailed(db, goalID, errMsg)
			return GoalResult{GoalID: goalID, Err: err}
		}
		plan = generated

		if err := a.goalRepo.UpdatePlan(ctx, goalID, plan); err != nil {
			log.Warn("failed to persist plan", zap.Error(err))
		}

		// ── Phase 2: Act + Observe (per step) ────────────────────────────────────
		log.Info("phase: executing", zap.Int("steps", len(plan)))
		if err := a.goalRepo.MarkStarted(ctx, goalID); err != nil {
			log.Warn("failed to mark goal started", zap.Error(err))
		}
	}

	for i, step := range plan {
		if step.Completed {
			continue
		}
		if ctx.Err() == nil && ctl.ShouldPause != nil && ctl.ShouldPause(ctx) {
			ok, err := a.goalRepo.SetStatus(db, goalID, model.GoalStatusPaused, goalActive, nil)
			if err == nil && ok {
				log.Info("goal paused", zap.Int("next_step", i))
				return GoalResult{GoalID: goalID, Plan: plan, Observations: observations, Iterations: len(observations), Err: ErrGoalPaused}
			}
			// Stopped meanwhile, or the store can't record a pause: carry on
			// (a stop ends the goal at the next check).
			log.Warn("goal could not be paused; carrying on", zap.Bool("updated", ok), zap.Error(err))
		}
		if ctx.Err() != nil {
			return a.cancelled(ctx, db, goalID, plan, observations)
		}

		log.Info("executing step", zap.Int("step", i), zap.String("description", step.Description))
		_ = a.goalRepo.IncrementIteration(ctx, goalID)

		// Build a focused prompt for this step, including prior observations.
		stepPrompt := a.buildStepPrompt(goal.GoalText, step, observations)

		// Delegate to the base ReAct executor.
		execID := uuid.New()
		result := a.base.Run(ctx, execID, agent, stepPrompt, agentTools)

		observation := result.FinalAnswer
		if result.Err != nil {
			observation = fmt.Sprintf("Error: %v", result.Err)
			log.Warn("step execution failed", zap.Int("step", i), zap.Error(result.Err))
		}

		observations = append(observations, observation)
		plan[i].Completed = true
		plan[i].Output = truncate(observation, 2000)

		// Persist progress after each step: a resumed goal starts from here.
		_ = a.goalRepo.UpdatePlan(db, goalID, plan)

		// Store observation as long-term memory.
		_ = a.memory.AppendLongTerm(ctx, &model.AgentMemoryLongTerm{
			AgentID: agent.ID,
			OrgID:   agent.OrgID,
			Content: observation,
			Summary: fmt.Sprintf("Step %d of goal %q: %s", i+1, truncate(goal.GoalText, 100), step.Description),
		})
	}

	if ctx.Err() != nil {
		return a.cancelled(ctx, db, goalID, plan, observations)
	}

	// ── Phase 3: Reflect ─────────────────────────────────────────────────────
	log.Info("phase: reflecting")
	if err := a.goalRepo.UpdateStatus(ctx, goalID, model.GoalStatusReflecting); err != nil {
		log.Warn("failed to update goal status to reflecting", zap.Error(err))
	}

	reflection, err := a.generateReflection(ctx, agent, goal.GoalText, observations)
	if err != nil {
		log.Warn("reflection generation failed, using fallback", zap.Error(err))
		reflection = "Reflection could not be generated. Steps were executed successfully."
	}

	if ctx.Err() != nil {
		return a.cancelled(ctx, db, goalID, plan, observations)
	}
	if err := a.goalRepo.MarkCompleted(db, goalID, reflection); err != nil {
		log.Error("failed to mark goal completed", zap.Error(err))
	}

	log.Info("goal completed", zap.Int("steps", len(plan)))
	return GoalResult{
		GoalID:       goalID,
		Plan:         plan,
		Observations: observations,
		Reflection:   reflection,
		Iterations:   len(plan),
	}
}

// cancelled ends a goal whose ctx was cancelled. A goal a person stopped is
// already marked stopped; any other cancel fails it.
func (a *AutonomousExecutor) cancelled(ctx, db context.Context, goalID uuid.UUID, plan []model.PlanStep, observations []string) GoalResult {
	if errors.Is(context.Cause(ctx), runcontrol.ErrStopped) {
		return GoalResult{GoalID: goalID, Plan: plan, Observations: observations, Iterations: len(observations), Err: runcontrol.ErrStopped}
	}
	_ = a.goalRepo.MarkFailed(db, goalID, "context cancelled")
	return GoalResult{GoalID: goalID, Plan: plan, Observations: observations, Iterations: len(observations), Err: ctx.Err()}
}

// generatePlan calls the LLM to decompose a goal into concrete steps.
func (a *AutonomousExecutor) generatePlan(
	ctx context.Context,
	agent *model.Agent,
	goalText string,
	memories []string,
) ([]model.PlanStep, error) {
	prompt := llm.BuildPlanningPrompt(agent.Name, agent.Role, goalText, memories)

	choice, err := resolveModel(a.llm, a.selector, a.logger, agent, modelselect.TaskSignals{
		Kind:            modelselect.KindPlan,
		PromptTokens:    estimateTokens(prompt),
		MaxOutputTokens: 2048,
	})
	if err != nil {
		return nil, err
	}

	resp, err := choice.Client.Generate(ctx, llm.GenerateRequest{
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: prompt},
		},
		Model:       choice.Model,
		MaxTokens:   capTokens(ctx, 2048),
		Temperature: 0.3,
	})
	if err != nil {
		return nil, fmt.Errorf("autonomous: plan generation: %w", err)
	}

	// Parse JSON response.
	type planResponse struct {
		Steps []model.PlanStep `json:"steps"`
	}

	content := extractJSON(resp.Content)
	var parsed planResponse
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		// Fallback: single-step plan with the entire goal.
		a.logger.Warn("failed to parse plan JSON, using single-step fallback",
			zap.String("raw", resp.Content), zap.Error(err))
		return []model.PlanStep{
			{Index: 0, Description: goalText},
		}, nil
	}

	if len(parsed.Steps) == 0 {
		return []model.PlanStep{
			{Index: 0, Description: goalText},
		}, nil
	}

	return parsed.Steps, nil
}

// generateReflection calls the LLM to produce a summary of the goal execution.
func (a *AutonomousExecutor) generateReflection(
	ctx context.Context,
	agent *model.Agent,
	goalText string,
	observations []string,
) (string, error) {
	prompt := llm.BuildReflectionPrompt(agent.Name, goalText, observations)

	choice, err := resolveModel(a.llm, a.selector, a.logger, agent, modelselect.TaskSignals{
		Kind:            modelselect.KindReflect,
		PromptTokens:    estimateTokens(prompt),
		MaxOutputTokens: 1024,
	})
	if err != nil {
		return "", err
	}

	resp, err := choice.Client.Generate(ctx, llm.GenerateRequest{
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: prompt},
		},
		Model:       choice.Model,
		MaxTokens:   capTokens(ctx, 1024),
		Temperature: 0.4,
	})
	if err != nil {
		return "", fmt.Errorf("autonomous: reflection generation: %w", err)
	}

	return strings.TrimSpace(resp.Content), nil
}

// buildStepPrompt creates the user prompt for a single plan step, including context.
func (a *AutonomousExecutor) buildStepPrompt(goalText string, step model.PlanStep, priorObservations []string) string {
	var sb strings.Builder

	sb.WriteString(fmt.Sprintf("You are working toward the goal: %q\n\n", goalText))
	sb.WriteString(fmt.Sprintf("Current step (%d): %s\n", step.Index+1, step.Description))

	if step.ToolHint != "" {
		sb.WriteString(fmt.Sprintf("Suggested tool: %s\n", step.ToolHint))
	}

	if len(priorObservations) > 0 {
		sb.WriteString("\nPrevious step results:\n")
		for i, obs := range priorObservations {
			sb.WriteString(fmt.Sprintf("  Step %d: %s\n", i+1, truncate(obs, 500)))
		}
	}

	sb.WriteString("\nExecute this step and provide the result.")
	return sb.String()
}

// extractJSON finds and returns the first JSON object in a string.
func extractJSON(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)

	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start == -1 || end == -1 || end < start {
		return s
	}
	return s[start : end+1]
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
