package tasklaunch

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/jobs/jobstest"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
)

type stubAgents struct {
	service.AgentService
	agent *model.Agent
}

func (s stubAgents) GetByID(context.Context, uuid.UUID) (*model.Agent, error) { return s.agent, nil }

type stubTasks struct {
	service.TaskService
	task *model.Task
}

func (s *stubTasks) Create(_ context.Context, by uuid.UUID, req model.CreateTaskRequest) (*model.Task, error) {
	pid, _ := uuid.Parse(req.ProjectID)
	s.task = &model.Task{ID: uuid.New(), ProjectID: pid, Title: req.Title, Status: "todo", CreatedBy: &by, Metadata: req.Metadata}
	return s.task, nil
}
func (s *stubTasks) GetByID(context.Context, uuid.UUID) (*model.Task, error) { return s.task, nil }
func (s *stubTasks) Update(context.Context, uuid.UUID, model.UpdateTaskRequest) (*model.Task, error) {
	return s.task, nil
}
func (s *stubTasks) Transition(_ context.Context, _ uuid.UUID, status string, _ *uuid.UUID) error {
	s.task.Status = status
	return nil
}

func launchFixture(t *testing.T, launch agentmodule.LaunchFunc) (*Service, *jobstest.MemStore, *jobs.Tracker, uuid.UUID, uuid.UUID) {
	t.Helper()
	// Registered, not Reset: other tests here rely on the real specialists.
	agentmodule.Register(agentmodule.Module{Builtin: "test_maker", Launch: launch, TaskType: jobs.TypeVideoGeneration})
	st := jobstest.NewMemStore()
	tr := jobs.NewTracker(st, nil, jobs.Options{})
	jobs.SetDefault(tr)
	t.Cleanup(func() { jobs.SetDefault(nil); tr.Close() })
	org := uuid.New()
	project := model.Project{ID: uuid.New(), OrgID: org, Name: "P"}
	agent := &model.Agent{ID: uuid.New(), OrgID: org, Name: "Video Producer",
		Metadata: map[string]any{model.MetadataKeyBuiltin: "test_maker"}}
	s := &Service{Agents: stubAgents{agent: agent}, Tasks: &stubTasks{}, Projects: stubProjects{items: []model.Project{project}}}
	return s, st, tr, org, project.ID
}

func TestLaunchRecordsAJob(t *testing.T) {
	runID := uuid.New()
	s, st, tr, org, project := launchFixture(t, func(context.Context, agentmodule.LaunchInput) (*agentmodule.LaunchOutput, error) {
		return &agentmodule.LaunchOutput{RunID: &runID}, nil
	})
	user := uuid.New()
	res, err := s.Launch(context.Background(), Request{OrgID: org, UserID: user, AgentID: uuid.New(), ProjectID: project,
		Values: map[string]string{"topic": "Summer hiring"}})
	if err != nil || res.JobID == nil {
		t.Fatalf("launch: %+v %v", res, err)
	}
	tr.Flush()
	j, err := st.Get(context.Background(), *res.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != jobs.StatusRunning || j.Source != "Video Producer" || j.Type != jobs.TypeVideoGeneration ||
		j.RunKind != "test_maker" || j.RunID == nil || *j.RunID != runID ||
		j.BoardTaskID == nil || *j.BoardTaskID != res.Task.ID || j.UserID == nil || *j.UserID != user || j.UsageEventID == nil {
		t.Fatalf("job: %+v", j)
	}
	var in map[string]any
	_ = json.Unmarshal(j.Input, &in)
	if in["agent_id"] == nil || in["values"].(map[string]any)["topic"] != "Summer hiring" {
		t.Fatalf("input must be enough to retry: %s", j.Input)
	}
}

func TestLaunchFailureFailsTheJob(t *testing.T) {
	s, st, tr, org, project := launchFixture(t, func(context.Context, agentmodule.LaunchInput) (*agentmodule.LaunchOutput, error) {
		return nil, errors.New("workstation unreachable")
	})
	if _, err := s.Launch(context.Background(), Request{OrgID: org, UserID: uuid.New(), AgentID: uuid.New(), ProjectID: project}); err == nil {
		t.Fatal("want error")
	}
	tr.Flush()
	p, _ := st.List(context.Background(), jobs.Filter{Scope: jobs.Scope{OrgID: org}})
	if len(p.Data) != 1 || p.Data[0].Status != jobs.StatusFailed || p.Data[0].ErrorMessage != "workstation unreachable" {
		t.Fatalf("job: %+v", p.Data)
	}
}

func TestInstantLaunchCompletesTheJob(t *testing.T) {
	s, st, tr, org, project := launchFixture(t, func(context.Context, agentmodule.LaunchInput) (*agentmodule.LaunchOutput, error) {
		return &agentmodule.LaunchOutput{Status: "done", ImageURL: "https://img/x.png"}, nil
	})
	res, err := s.Launch(context.Background(), Request{OrgID: org, UserID: uuid.New(), AgentID: uuid.New(), ProjectID: project})
	if err != nil {
		t.Fatal(err)
	}
	tr.Flush()
	j, _ := st.Get(context.Background(), *res.JobID)
	if j.Status != jobs.StatusCompleted || string(j.Result) != `{"url":"https://img/x.png","label":"Open image"}` {
		t.Fatalf("job: %+v %s", j, j.Result)
	}
}
