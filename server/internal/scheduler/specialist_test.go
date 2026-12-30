package scheduler

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
)

type oneAgent struct{ a *model.Agent }

func (o oneAgent) FindByID(context.Context, uuid.UUID) (*model.Agent, error) { return o.a, nil }

type promptRuns struct {
	service.ExecutionService
	n int
}

func (p *promptRuns) Execute(context.Context, uuid.UUID, uuid.UUID, model.ExecuteAgentRequest) (*model.AgentExecution, error) {
	p.n++
	return &model.AgentExecution{ID: uuid.New()}, nil
}

// A schedule for a specialist with scheduled work runs that work, once, in
// the schedule's workspace; any other agent still runs as a prompt.
func TestScheduleRunsASpecialistsOwnWork(t *testing.T) {
	org, user := uuid.New(), uuid.New()
	var got []agentmodule.ScheduledInput
	fail := error(nil)
	agentmodule.Register(agentmodule.Module{Builtin: "sched_test",
		Available: func(o uuid.UUID) bool { return o == org },
		RunScheduled: func(_ context.Context, in agentmodule.ScheduledInput) (string, error) {
			got = append(got, in)
			return "checked", fail
		}})
	agent := func(o uuid.UUID, builtin string) *model.Agent {
		return &model.Agent{ID: uuid.New(), OrgID: o, Metadata: map[string]any{model.MetadataKeyBuiltin: builtin}}
	}
	run := func(a *model.Agent, taskOrg uuid.UUID) (*model.ScheduledTaskRun, int, error) {
		prompts := &promptRuns{}
		r := NewRunner(nil, nil, nil, prompts, nil, zap.NewNop()).WithAgents(oneAgent{a})
		rec := &model.ScheduledTaskRun{}
		err := r.dispatchAgent(context.Background(), model.ScheduledTask{OrgID: taskOrg, AgentID: &a.ID, CreatedBy: &user,
			InputJSON: map[string]any{"mode": "look"}}, rec)
		return rec, prompts.n, err
	}

	rec, prompts, err := run(agent(org, "sched_test"), org)
	if err != nil || prompts != 0 || len(got) != 1 || rec.Output == nil || *rec.Output != "checked" {
		t.Fatalf("specialist: err %v, prompts %d, runs %d, output %v", err, prompts, len(got), rec.Output)
	}
	if got[0].OrgID != org || *got[0].UserID != user || got[0].Values["mode"] != "look" {
		t.Errorf("input = %+v", got[0])
	}
	fail = errors.New("shop is down")
	if _, _, err = run(agent(org, "sched_test"), org); !errors.Is(err, fail) {
		t.Errorf("a failure is lost: %v", err)
	}
	other := uuid.New()
	if _, prompts, err = run(agent(other, "sched_test"), other); !errors.Is(err, errTaskMisconfigured) || prompts != 0 || len(got) != 2 {
		t.Errorf("switched off: err %v, prompts %d, runs %d", err, prompts, len(got))
	}
	if _, prompts, err = run(agent(org, "no_such_module"), org); err != nil || prompts != 1 {
		t.Errorf("ordinary agent: err %v, prompts %d", err, prompts)
	}
}
