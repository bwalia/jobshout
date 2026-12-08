package workflow

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/executor"
	"github.com/jobshout/server/internal/model"
)

type nopPersister struct{}

func (nopPersister) RecordStarted(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, string) error {
	return nil
}
func (nopPersister) RecordCompleted(context.Context, uuid.UUID, executor.Result) error { return nil }

// stepLauncher answers every step as a specialist would, recording the
// prompts it ran.
type stepLauncher struct {
	mu      sync.Mutex
	prompts []string
	block   chan struct{} // non-nil: each step waits for it or ctx
}

func (l *stepLauncher) launch(ctx context.Context, _, _ uuid.UUID, _ *model.Agent, prompt string, _ map[string]any) (string, bool, error) {
	l.mu.Lock()
	l.prompts = append(l.prompts, prompt)
	l.mu.Unlock()
	if l.block != nil {
		select {
		case <-l.block:
		case <-ctx.Done():
			return "", true, ctx.Err()
		}
	}
	return "out(" + prompt + ")", true, nil
}

func (l *stepLauncher) ran() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string{}, l.prompts...)
}

func testEngine(l *stepLauncher) *Engine {
	resolve := func(_ context.Context, id uuid.UUID) (*model.Agent, error) { return &model.Agent{ID: id}, nil }
	perms := func(context.Context, uuid.UUID) ([]string, error) { return nil, nil }
	return NewEngine(nil, resolve, perms, nopPersister{}, zap.NewNop()).WithBuiltinLauncher(l.launch)
}

// a → b → c, each fed the previous output.
func chain() *model.Workflow {
	return &model.Workflow{Name: "chain", Steps: []model.WorkflowStep{
		{ID: uuid.New(), Name: "a", InputTemplate: "A {{.Input.topic}}"},
		{ID: uuid.New(), Name: "b", InputTemplate: "B {{.Outputs.a}}", DependsOn: []string{"a"}},
		{ID: uuid.New(), Name: "c", InputTemplate: "C {{.Outputs.b}}", DependsOn: []string{"b"}},
	}}
}

func TestExecuteWith_PauseBetweenStepsThenResumeFromNext(t *testing.T) {
	l := &stepLauncher{}
	e := testEngine(l)
	wf, run := chain(), &model.WorkflowRun{ID: uuid.New(), OrgID: uuid.New()}
	in := map[string]any{"topic": "hiring"}

	checks := 0
	var saved map[string]string
	outs, err := e.ExecuteWith(context.Background(), wf, run, in, Control{
		// Let step a start, then pause before b.
		ShouldPause: func(context.Context) bool { checks++; return checks >= 2 },
		OnStepDone:  func(_ string, o map[string]string) { saved = o },
	})
	if !errors.Is(err, ErrPaused) {
		t.Fatalf("want ErrPaused, got %v", err)
	}
	if len(outs) != 1 || outs["a"] != "out(A hiring)" || saved["a"] != outs["a"] {
		t.Fatalf("outputs at pause: %v (saved %v)", outs, saved)
	}
	if got := l.ran(); len(got) != 1 {
		t.Fatalf("ran %v before the pause", got)
	}

	// Resume with what the first attempt saved: a is not run again, and b
	// starts from a's output.
	outs, err = e.ExecuteWith(context.Background(), wf, run, in, Control{Completed: saved})
	if err != nil {
		t.Fatal(err)
	}
	got := l.ran()
	if len(got) != 3 || got[1] != "B out(A hiring)" || got[2] != "C out(B out(A hiring))" {
		t.Fatalf("resumed run ran %v", got)
	}
	if len(outs) != 3 || outs["a"] != "out(A hiring)" {
		t.Fatalf("final outputs %v", outs)
	}
}

func TestExecuteWith_CancelReturnsAtOnce(t *testing.T) {
	l := &stepLauncher{block: make(chan struct{})}
	e := testEngine(l)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := e.ExecuteWith(ctx, chain(), &model.WorkflowRun{ID: uuid.New()}, nil, Control{})
		done <- err
	}()
	for len(l.ran()) == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("a cancelled run should return at once")
	}
	if len(l.ran()) != 1 {
		t.Fatalf("no step should start after cancel: %v", l.ran())
	}
}

func TestExecuteWith_PauseWithNothingLeftCompletes(t *testing.T) {
	l := &stepLauncher{}
	wf := chain()
	all := map[string]string{"a": "1", "b": "2", "c": "3"}
	outs, err := testEngine(l).ExecuteWith(context.Background(), wf, &model.WorkflowRun{}, nil, Control{
		Completed:   all,
		ShouldPause: func(context.Context) bool { return true },
	})
	if err != nil || len(outs) != 3 || len(l.ran()) != 0 {
		t.Fatalf("all done: %v %v ran=%v", outs, err, l.ran())
	}
}

func TestExecuteWith_UnknownDependencyFailsInsteadOfHanging(t *testing.T) {
	wf := &model.Workflow{Name: "bad", Steps: []model.WorkflowStep{
		{ID: uuid.New(), Name: "a"},
		{ID: uuid.New(), Name: "b", DependsOn: []string{"missing"}},
	}}
	done := make(chan error, 1)
	go func() {
		_, err := testEngine(&stepLauncher{}).ExecuteWith(context.Background(), wf, &model.WorkflowRun{}, nil, Control{})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("want an error for a step that can never run")
		}
	case <-time.After(time.Second):
		t.Fatal("hung on a missing dependency")
	}
}
