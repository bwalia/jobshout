package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/runcontrol"
	"github.com/jobshout/server/internal/tools"
)

// honourControl is called at the top of every loop iteration, before the next
// LLM call: the boundary between units of work. A stop ends the loop; a pause
// saves the conversation so far as a checkpoint and ends it, and a run started
// with that checkpoint (ResumeFrom) picks up at the next iteration.
// ok is false when the loop should carry on.
func (e *Executor) honourControl(ctx context.Context, st *reactLoopState, iteration int) (Result, bool) {
	switch runcontrol.Check(ctx) {
	case runcontrol.Stop:
		st.log.Info("run stopped by user", zap.Int("iteration", iteration))
		return st.result("", iteration-1, runcontrol.ErrStopped), true
	case runcontrol.Pause:
		if !runcontrol.CanPause(ctx) {
			return Result{}, false
		}
		st.iteration = iteration - 1
		raw, err := json.Marshal(resumableState{
			Mode:         st.mode(),
			Provider:     st.provider,
			ModelName:    st.modelName,
			AgentTools:   st.agentTools,
			Messages:     toPersistedMessages(st.messages),
			Iteration:    st.iteration,
			InputTokens:  st.inputTokens,
			OutputTokens: st.outputTokens,
			TotalTokens:  st.totalTokens,
			ElapsedMs:    int(time.Since(st.runStart).Milliseconds()),
		})
		if err == nil {
			err = runcontrol.SaveCheckpoint(ctx, raw)
		}
		if err != nil {
			return st.result("", st.iteration, fmt.Errorf("executor: pause: save checkpoint: %w", err)), true
		}
		st.log.Info("run paused by user", zap.Int("after_iteration", st.iteration))
		return st.result("", st.iteration, runcontrol.ErrPaused), true
	}
	return Result{}, false
}

// resumeCheckpoint continues a run a person paused, from the checkpoint the
// loop saved. Unlike an approval resume there is no pending tool: the pause
// happened between iterations, so the loop simply asks the model again with
// the conversation as it was.
//
// The resumed segment is a new execution, so it meters only its own tokens and
// records only its own tool calls; the task run adds the segments together.
func (e *Executor) resumeCheckpoint(ctx context.Context, execID uuid.UUID, agent *model.Agent, raw []byte, log *zap.Logger) Result {
	var rs resumableState
	if err := json.Unmarshal(raw, &rs); err != nil {
		return Result{Err: fmt.Errorf("executor: resume: unmarshal checkpoint: %w", err)}
	}
	ctx = tools.WithOrg(ctx, agent.OrgID)
	ctx = tools.WithAgent(ctx, agent.ID)

	client, err := e.llmRouter.ForWithFallback(rs.Provider)
	if err != nil {
		return Result{Err: fmt.Errorf("executor: resume: resolve LLM client: %w", err)}
	}
	st := &reactLoopState{
		client:       client,
		modelName:    rs.ModelName,
		provider:     client.ProviderName(),
		toolRegistry: e.registry.Subset(rs.AgentTools),
		agentID:      agent.ID,
		orgID:        agent.OrgID,
		execID:       execID,
		agentTools:   rs.AgentTools,
		messages:     fromPersistedMessages(rs.Messages),
		iteration:    rs.Iteration,
		runStart:     time.Now(),
		log:          log.With(zap.Bool("resumed", true)),
	}
	st.log.Info("resuming paused run", zap.Int("from_iteration", rs.Iteration+1))

	if rs.Mode == loopModeNative {
		defs, ok := buildToolDefs(st.toolRegistry)
		if !ok || len(defs) == 0 || !clientSupportsTools(client) {
			return st.result("", st.iteration,
				fmt.Errorf("executor: resume: run paused on the native tool-calling path, but provider %q no longer supports it", rs.Provider))
		}
		st.toolDefs = defs
		return e.nativeLoop(ctx, st)
	}
	return e.reactLoop(ctx, st)
}
