package executor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/runcontrol"
	"github.com/jobshout/server/internal/tools"
)

// signalAfter returns a Poll that reports sig from the n-th poll on (1-based).
func signalAfter(n int, sig runcontrol.Signal) func(context.Context) runcontrol.Signal {
	calls := 0
	return func(context.Context) runcontrol.Signal {
		calls++
		if calls >= n {
			return sig
		}
		return runcontrol.None
	}
}

// Pause between iterations: the loop saves a checkpoint holding the work so
// far and stops; resuming from it continues with the next iteration, the tool
// already run is not run again, and the run finishes.
func TestControl_PauseCheckpointsAndResumeContinues(t *testing.T) {
	client := &reactScriptClient{turns: []string{
		actionTurn("step", map[string]any{"n": 1}),
		finalTurn("finished after resume"),
	}}
	router := llm.NewTestRouter("fake", map[string]llm.Client{"fake": client})
	registry := tools.NewRegistry()
	tool := &recordingTool{name: "step", output: "step done"}
	registry.Register(tool)
	exec := New(router, registry, zap.NewNop())
	agent := gatedAgent()

	var checkpoint []byte
	ctx := runcontrol.With(context.Background(), runcontrol.Hooks{
		Poll: signalAfter(2, runcontrol.Pause), // let iteration 1 run, pause before 2
		SaveCheckpoint: func(_ context.Context, state []byte) error {
			checkpoint = state
			return nil
		},
	})
	paused := exec.Run(ctx, uuid.New(), agent, "do the steps", []string{"step"})

	if !errors.Is(paused.Err, runcontrol.ErrPaused) {
		t.Fatalf("want ErrPaused, got %v", paused.Err)
	}
	if paused.Iterations != 1 {
		t.Fatalf("paused after iteration %d, want 1", paused.Iterations)
	}
	if len(checkpoint) == 0 {
		t.Fatal("no checkpoint saved")
	}
	if client.call != 1 || len(tool.inputs) != 1 {
		t.Fatalf("before pause: %d model calls, %d tool runs; want 1 and 1", client.call, len(tool.inputs))
	}

	resumeCtx := runcontrol.With(context.Background(), runcontrol.Hooks{ResumeFrom: checkpoint})
	res := exec.Run(resumeCtx, uuid.New(), agent, "do the steps", []string{"step"})

	if res.Err != nil || res.FinalAnswer != "finished after resume" {
		t.Fatalf("resume: answer %q, err %v", res.FinalAnswer, res.Err)
	}
	if len(tool.inputs) != 1 {
		t.Fatalf("the tool ran again on resume (%d runs)", len(tool.inputs))
	}
	if res.Iterations != 2 {
		t.Fatalf("resume finished at iteration %d, want 2", res.Iterations)
	}
	// The resumed request carries the earlier tool result: progress was kept.
	last := client.requests[len(client.requests)-1]
	var sawResult bool
	for _, m := range last.Messages {
		if strings.Contains(m.Content, "step done") {
			sawResult = true
		}
	}
	if !sawResult {
		t.Fatal("resumed conversation lost the work done before the pause")
	}
	// The resumed segment meters only itself.
	if res.TotalTokens != 5 {
		t.Fatalf("resumed segment tokens %d, want 5", res.TotalTokens)
	}
}

func TestControl_StopEndsLoopBeforeNextModelCall(t *testing.T) {
	client := &reactScriptClient{turns: []string{
		actionTurn("step", map[string]any{}),
		finalTurn("never"),
	}}
	router := llm.NewTestRouter("fake", map[string]llm.Client{"fake": client})
	registry := tools.NewRegistry()
	registry.Register(&recordingTool{name: "step", output: "ok"})
	exec := New(router, registry, zap.NewNop())

	ctx := runcontrol.With(context.Background(), runcontrol.Hooks{Poll: signalAfter(2, runcontrol.Stop)})
	res := exec.Run(ctx, uuid.New(), gatedAgent(), "go", []string{"step"})

	if !errors.Is(res.Err, runcontrol.ErrStopped) {
		t.Fatalf("want ErrStopped, got %v", res.Err)
	}
	if client.call != 1 {
		t.Fatalf("model called %d times after stop, want 1", client.call)
	}
}

func TestControl_CancelledContextReadsAsStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := runcontrol.Check(ctx); got != runcontrol.Stop {
		t.Fatalf("cancelled context: got %q, want stop", got)
	}
}

// Without a checkpoint store a pause can't be honoured, so the run carries on
// rather than ending with nowhere to resume from.
func TestControl_PauseWithoutStoreIsIgnored(t *testing.T) {
	client := &reactScriptClient{turns: []string{finalTurn("done")}}
	router := llm.NewTestRouter("fake", map[string]llm.Client{"fake": client})
	exec := New(router, tools.NewRegistry(), zap.NewNop())

	ctx := runcontrol.With(context.Background(), runcontrol.Hooks{Poll: signalAfter(1, runcontrol.Pause)})
	res := exec.Run(ctx, uuid.New(), gatedAgent(), "go", nil)
	if res.Err != nil || res.FinalAnswer != "done" {
		t.Fatalf("answer %q, err %v", res.FinalAnswer, res.Err)
	}
}

func TestControl_CheckpointSaveFailureFailsRun(t *testing.T) {
	client := &reactScriptClient{turns: []string{finalTurn("never")}}
	router := llm.NewTestRouter("fake", map[string]llm.Client{"fake": client})
	exec := New(router, tools.NewRegistry(), zap.NewNop())

	ctx := runcontrol.With(context.Background(), runcontrol.Hooks{
		Poll:           signalAfter(1, runcontrol.Pause),
		SaveCheckpoint: func(context.Context, []byte) error { return errors.New("db down") },
	})
	res := exec.Run(ctx, uuid.New(), gatedAgent(), "go", nil)
	if res.Err == nil || errors.Is(res.Err, runcontrol.ErrPaused) || !strings.Contains(res.Err.Error(), "db down") {
		t.Fatalf("want a save-checkpoint failure, got %v", res.Err)
	}
}
