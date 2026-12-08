package executor

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/runcontrol"
	"github.com/jobshout/server/internal/tools"
)

// goalClient plans three steps, answers each step with "result N" and
// reflects with "reflected".
type goalClient struct {
	mu    sync.Mutex
	steps []string // the step prompts it answered
}

var stepNo = regexp.MustCompile(`Current step \((\d+)\)`)

func (c *goalClient) ProviderName() string { return "fake" }
func (c *goalClient) SupportsTools() bool  { return true }
func (c *goalClient) Generate(_ context.Context, req llm.GenerateRequest) (*llm.GenerateResponse, error) {
	var all strings.Builder
	for _, m := range req.Messages {
		all.WriteString(m.Content)
	}
	text := all.String()
	switch {
	case strings.Contains(text, "Break the following goal"):
		return &llm.GenerateResponse{Content: `{"steps":[{"index":0,"description":"one"},{"index":1,"description":"two"},{"index":2,"description":"three"}]}`}, nil
	case strings.Contains(text, "## Reflection Task"):
		return &llm.GenerateResponse{Content: "reflected"}, nil
	}
	m := stepNo.FindStringSubmatch(text)
	if m == nil {
		return &llm.GenerateResponse{Content: "?"}, nil
	}
	c.mu.Lock()
	c.steps = append(c.steps, text)
	c.mu.Unlock()
	return &llm.GenerateResponse{Content: "result " + m[1]}, nil
}

type memGoals struct {
	mu sync.Mutex
	g  map[uuid.UUID]*model.AgentGoal
}

func (m *memGoals) GetByID(_ context.Context, id uuid.UUID) (*model.AgentGoal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := *m.g[id]
	c.Plan = append([]model.PlanStep{}, c.Plan...)
	return &c, nil
}
func (m *memGoals) set(id uuid.UUID, fn func(g *model.AgentGoal)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.g[id].Status != model.GoalStatusStopped {
		fn(m.g[id])
	}
	return nil
}
func (m *memGoals) UpdateStatus(_ context.Context, id uuid.UUID, s string) error {
	return m.set(id, func(g *model.AgentGoal) { g.Status = s })
}
func (m *memGoals) UpdatePlan(_ context.Context, id uuid.UUID, p []model.PlanStep) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.g[id].Plan = append([]model.PlanStep{}, p...)
	return nil
}
func (m *memGoals) MarkStarted(_ context.Context, id uuid.UUID) error {
	return m.set(id, func(g *model.AgentGoal) { g.Status = model.GoalStatusExecuting })
}
func (m *memGoals) MarkCompleted(_ context.Context, id uuid.UUID, r string) error {
	return m.set(id, func(g *model.AgentGoal) { g.Status, g.Reflection = model.GoalStatusCompleted, &r })
}
func (m *memGoals) MarkFailed(_ context.Context, id uuid.UUID, e string) error {
	return m.set(id, func(g *model.AgentGoal) { g.Status, g.ErrorMsg = model.GoalStatusFailed, &e })
}
func (m *memGoals) IncrementIteration(_ context.Context, id uuid.UUID) error {
	return m.set(id, func(g *model.AgentGoal) { g.Iterations++ })
}
func (m *memGoals) SetStatus(_ context.Context, id uuid.UUID, to string, from []string, _ *string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range from {
		if m.g[id].Status == f {
			m.g[id].Status = to
			return true, nil
		}
	}
	return false, nil
}

type nopMemory struct{}

func (nopMemory) AppendLongTerm(context.Context, *model.AgentMemoryLongTerm) error { return nil }
func (nopMemory) SearchLongTerm(context.Context, uuid.UUID, string, int) ([]model.AgentMemoryLongTerm, error) {
	return nil, nil
}

func goalFixture() (*AutonomousExecutor, *goalClient, *memGoals, uuid.UUID) {
	client := &goalClient{}
	router := llm.NewTestRouter("fake", map[string]llm.Client{"fake": client})
	base := New(router, tools.NewRegistry(), zap.NewNop())
	goals := &memGoals{g: map[uuid.UUID]*model.AgentGoal{}}
	id := uuid.New()
	goals.g[id] = &model.AgentGoal{ID: id, GoalText: "ship it", Status: model.GoalStatusPending}
	return NewAutonomousExecutor(base, router, nopMemory{}, goals, zap.NewNop()), client, goals, id
}

// Pause before a step saves the goal paused with its plan; Resume carries on
// from the next step, with the earlier steps' results, without redoing them.
func TestRunGoalWith_PauseThenResumeFromNextStep(t *testing.T) {
	a, client, goals, id := goalFixture()
	agent := gatedAgent()

	checks := 0
	res := a.RunGoalWith(context.Background(), id, agent, nil, GoalControl{
		ShouldPause: func(context.Context) bool { checks++; return checks == 2 }, // after step 1
	})
	if !errors.Is(res.Err, ErrGoalPaused) {
		t.Fatalf("want ErrGoalPaused, got %v", res.Err)
	}
	g, _ := goals.GetByID(context.Background(), id)
	if g.Status != model.GoalStatusPaused || !g.Plan[0].Completed || g.Plan[1].Completed || g.Plan[0].Output != "result 1" {
		t.Fatalf("paused goal: %+v", g)
	}
	if len(client.steps) != 1 {
		t.Fatalf("ran %d steps before the pause", len(client.steps))
	}

	// The service moves it back to executing, then resumes.
	_, _ = goals.SetStatus(context.Background(), id, model.GoalStatusExecuting, []string{model.GoalStatusPaused}, nil)
	res = a.RunGoalWith(context.Background(), id, agent, nil, GoalControl{Resume: true})
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if len(client.steps) != 3 {
		t.Fatalf("steps run in all: %d, want 3 (step 1 not again)", len(client.steps))
	}
	if !strings.Contains(client.steps[1], "Current step (2)") || !strings.Contains(client.steps[1], "result 1") {
		t.Fatalf("step 2 lost step 1's result:\n%s", client.steps[1])
	}
	g, _ = goals.GetByID(context.Background(), id)
	if g.Status != model.GoalStatusCompleted || g.Iterations != 3 || len(res.Observations) != 3 {
		t.Fatalf("finished goal: %+v obs=%v", g, res.Observations)
	}
}

// A goal a person stopped ends without overwriting its stopped row.
func TestRunGoalWith_StoppedLeavesRowStopped(t *testing.T) {
	a, client, goals, id := goalFixture()
	ctx, cancel := context.WithCancelCause(context.Background())
	checks := 0
	res := a.RunGoalWith(ctx, id, gatedAgent(), nil, GoalControl{
		ShouldPause: func(context.Context) bool {
			checks++
			if checks == 2 {
				// Stop arrives during step 2's check: row marked, ctx cancelled.
				_, _ = goals.SetStatus(context.Background(), id, model.GoalStatusStopped, []string{model.GoalStatusExecuting}, nil)
				cancel(runcontrol.ErrStopped)
			}
			return false
		},
	})
	if !errors.Is(res.Err, runcontrol.ErrStopped) && !errors.Is(res.Err, context.Canceled) {
		t.Fatalf("err = %v", res.Err)
	}
	g, _ := goals.GetByID(context.Background(), id)
	if g.Status != model.GoalStatusStopped {
		t.Fatalf("status = %s, want stopped", g.Status)
	}
	if len(client.steps) != 1 {
		t.Fatalf("kept running after stop: %d steps", len(client.steps))
	}
}
