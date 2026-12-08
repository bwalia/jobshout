// Package workflow provides the DAG-based multi-agent workflow execution engine.
// Steps without dependencies are executed concurrently; dependent steps wait
// for all their prerequisites before starting.
package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentschema"
	"github.com/jobshout/server/internal/engine"
	"github.com/jobshout/server/internal/executor"
	"github.com/jobshout/server/internal/model"
)

// StepResult holds the output (or error) of a single workflow step.
type StepResult struct {
	StepName string
	Output   string
	Err      error
}

// AgentResolver fetches an Agent record by ID — supplied by the caller to
// avoid a hard dependency on the repository layer from within this package.
type AgentResolver func(ctx context.Context, agentID uuid.UUID) (*model.Agent, error)

// ToolPermissionResolver returns the list of tool names the agent may use.
type ToolPermissionResolver func(ctx context.Context, agentID uuid.UUID) ([]string, error)

// BuiltinLauncher runs a registered go_native specialist (agentmodule.Launch)
// for workflow steps. When handled is false, the DAG falls back to the LLM
// engine router. This is how Secrets Rotation → Linux Patch (and other
// specialist chains) orchestrate without special-casing each pair.
type BuiltinLauncher func(ctx context.Context, orgID, userID uuid.UUID, agent *model.Agent, prompt string, globalInput map[string]any) (output string, handled bool, err error)

// ExecutionPersister persists the start and finish of each agent execution.
// Returning an error from either method is non-fatal — the DAG continues.
type ExecutionPersister interface {
	RecordStarted(ctx context.Context, execID uuid.UUID, agentID uuid.UUID, orgID uuid.UUID, runID uuid.UUID, stepID uuid.UUID, prompt string) error
	RecordCompleted(ctx context.Context, execID uuid.UUID, result executor.Result) error
}

// Engine executes a workflow definition against the appropriate execution engine.
type Engine struct {
	engineRouter           *engine.Router
	resolveAgent           AgentResolver
	resolveToolPermissions ToolPermissionResolver
	persister              ExecutionPersister
	builtinLauncher        BuiltinLauncher
	logger                 *zap.Logger
}

// NewEngine creates a DAG Engine.
func NewEngine(
	engineRouter *engine.Router,
	resolveAgent AgentResolver,
	resolveToolPermissions ToolPermissionResolver,
	persister ExecutionPersister,
	logger *zap.Logger,
) *Engine {
	return &Engine{
		engineRouter:           engineRouter,
		resolveAgent:           resolveAgent,
		resolveToolPermissions: resolveToolPermissions,
		persister:              persister,
		logger:                 logger,
	}
}

// WithBuiltinLauncher enables specialist Launch for go_native workflow steps.
func (e *Engine) WithBuiltinLauncher(fn BuiltinLauncher) *Engine {
	e.builtinLauncher = fn
	return e
}

// ErrPaused is returned by ExecuteWith when Control.ShouldPause asked the run
// to pause. No step was cut short: the steps already running finished, and the
// outputs returned are every step done so far, which is what a later
// ExecuteWith needs in Control.Completed to carry on from the next step.
var ErrPaused = errors.New("workflow paused")

// Control lets a caller pause a run between steps and continue it later.
type Control struct {
	// Completed are the outputs of steps an earlier attempt finished, by step
	// name. They are not run again; their dependents start from them.
	Completed map[string]string
	// ShouldPause is asked before steps start. True starts no more steps:
	// the run waits for the steps already running and returns ErrPaused.
	ShouldPause func(ctx context.Context) bool
	// OnStepDone is called after each step that succeeded, with a copy of
	// every output so far, so the caller can persist them.
	OnStepDone func(step string, outputs map[string]string)
}

// Execute runs the workflow steps respecting their dependency graph.
// It returns a map of step name → output text, and any fatal error.
func (e *Engine) Execute(
	ctx context.Context,
	wf *model.Workflow,
	run *model.WorkflowRun,
	globalInput map[string]any,
) (map[string]string, error) {
	return e.ExecuteWith(ctx, wf, run, globalInput, Control{})
}

type stepResult struct {
	name string
	out  string
	err  error
}

// ExecuteWith is Execute with pause and resume (see Control). Steps whose
// dependencies are met run concurrently; only this loop touches the outputs,
// so a cancelled ctx returns at once without racing the steps still running.
func (e *Engine) ExecuteWith(
	ctx context.Context,
	wf *model.Workflow,
	run *model.WorkflowRun,
	globalInput map[string]any,
	ctl Control,
) (map[string]string, error) {
	byName := make(map[string]*model.WorkflowStep, len(wf.Steps))
	for i := range wf.Steps {
		byName[wf.Steps[i].Name] = &wf.Steps[i]
	}

	outputs := make(map[string]string, len(wf.Steps))
	for name, out := range ctl.Completed {
		if _, ok := byName[name]; ok {
			outputs[name] = out
		}
	}
	if len(byName) == 0 {
		return outputs, nil
	}

	// pending: unmet dependencies per step; dependents: who waits on whom.
	pending := make(map[string]int, len(byName))
	dependents := make(map[string][]string)
	for _, step := range byName {
		pending[step.Name] = len(step.DependsOn)
		for _, dep := range step.DependsOn {
			dependents[dep] = append(dependents[dep], step.Name)
		}
	}
	done := make(map[string]bool, len(byName))
	finish := func(name string) []string {
		done[name] = true
		var next []string
		for _, d := range dependents[name] {
			pending[d]--
			if pending[d] == 0 && !done[d] {
				next = append(next, d)
			}
		}
		return next
	}
	for name := range outputs {
		finish(name)
	}
	var ready []string
	for _, step := range wf.Steps {
		if !done[step.Name] && pending[step.Name] == 0 && !contains(ready, step.Name) {
			ready = append(ready, step.Name)
		}
	}

	results := make(chan stepResult, len(byName))
	inflight := 0
	paused := false
	var allErrs []string

	for {
		if len(ready) > 0 && !paused && ctx.Err() == nil {
			if ctl.ShouldPause != nil && ctl.ShouldPause(ctx) {
				paused = true
			} else {
				for _, name := range ready {
					inflight++
					go func(s *model.WorkflowStep, prior map[string]string) {
						out, err := e.runStep(ctx, wf, run, s, globalInput, prior)
						results <- stepResult{name: s.Name, out: out, err: err}
					}(byName[name], copyMap(outputs))
				}
				ready = nil
			}
		}
		if inflight == 0 {
			break
		}
		select {
		case <-ctx.Done():
			return outputs, ctx.Err()
		case r := <-results:
			inflight--
			if r.err != nil {
				// Dependents still run, with an empty output for this step.
				allErrs = append(allErrs, r.err.Error())
			} else {
				outputs[r.name] = r.out
				if ctl.OnStepDone != nil {
					ctl.OnStepDone(r.name, copyMap(outputs))
				}
			}
			ready = append(ready, finish(r.name)...)
		}
	}

	if len(allErrs) > 0 {
		return outputs, fmt.Errorf("workflow %q encountered errors: %s", wf.Name, strings.Join(allErrs, "; "))
	}
	if err := ctx.Err(); err != nil {
		return outputs, err
	}
	if paused {
		return outputs, ErrPaused
	}
	if len(done) < len(byName) {
		var never []string
		for _, step := range wf.Steps {
			if !done[step.Name] {
				never = append(never, step.Name)
			}
		}
		return outputs, fmt.Errorf("workflow %q: step(s) %s wait on steps that don't exist or on each other", wf.Name, strings.Join(never, ", "))
	}
	return outputs, nil
}

// runStep runs one step with the outputs of the steps before it.
func (e *Engine) runStep(
	ctx context.Context,
	wf *model.Workflow,
	run *model.WorkflowRun,
	s *model.WorkflowStep,
	globalInput map[string]any,
	prior map[string]string,
) (string, error) {
	prompt := renderTemplate(s.InputTemplate, globalInput, prior)

	e.logger.Info("starting workflow step",
		zap.String("workflow", wf.Name),
		zap.String("step", s.Name),
		zap.String("agent_id", s.AgentID.String()),
	)

	agent, err := e.resolveAgent(ctx, s.AgentID)
	if err != nil {
		return "", fmt.Errorf("step %q: resolve agent: %w", s.Name, err)
	}

	agentTools, err := e.resolveToolPermissions(ctx, s.AgentID)
	if err != nil {
		agentTools = []string{} // safe fallback — no tools
	}

	execID := uuid.New()
	_ = e.persister.RecordStarted(ctx, execID, agent.ID, run.OrgID, run.ID, s.ID, prompt)

	// Prefer registered specialist Launch for go_native builtins
	// (Secrets Rotation, Linux Patch, SEO, …) so workflows can chain agents.
	if e.builtinLauncher != nil {
		var userID uuid.UUID
		if run.TriggeredBy != nil {
			userID = *run.TriggeredBy
		}
		out, handled, lerr := e.builtinLauncher(ctx, run.OrgID, userID, agent, prompt, globalInput)
		if handled {
			res := executor.Result{FinalAnswer: out, Err: lerr}
			_ = e.persister.RecordCompleted(ctx, execID, res)
			if lerr != nil {
				return "", fmt.Errorf("step %q: specialist launch failed: %w", s.Name, lerr)
			}
			e.logger.Info("workflow step completed via specialist launch",
				zap.String("step", s.Name),
				zap.String("builtin", agentschema.BuiltinOf(agent)),
			)
			return out, nil
		}
	}

	// Resolve engine: step override > agent default > go_native.
	engineType := engine.ResolveEngine(agent, nil, s.EngineType)
	runner := e.engineRouter.For(engineType)
	res := runner.Run(ctx, execID, agent, prompt, agentTools)
	_ = e.persister.RecordCompleted(ctx, execID, res)

	if res.Err != nil {
		return "", fmt.Errorf("step %q: agent execution failed: %w", s.Name, res.Err)
	}

	e.logger.Info("workflow step completed",
		zap.String("step", s.Name),
		zap.Int("iterations", res.Iterations),
	)
	return res.FinalAnswer, nil
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// renderTemplate performs simple substitution of {{.Input.<key>}} and
// {{.Outputs.<step_name>}} placeholders in the step input template.
func renderTemplate(tmpl string, input map[string]any, outputs map[string]string) string {
	result := tmpl

	for k, v := range input {
		result = strings.ReplaceAll(result, fmt.Sprintf("{{.Input.%s}}", k), fmt.Sprintf("%v", v))
	}
	for stepName, out := range outputs {
		result = strings.ReplaceAll(result, fmt.Sprintf("{{.Outputs.%s}}", stepName), out)
	}
	return result
}

func copyMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
