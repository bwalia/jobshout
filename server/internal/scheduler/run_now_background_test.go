package scheduler

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/jobs/jobstest"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
)

// slowExecs is an agent run that lasts until it is released or cancelled.
type slowExecs struct {
	service.ExecutionService
	release chan struct{}
	mu      sync.Mutex
	ctxErr  error
}

func (s *slowExecs) Execute(ctx context.Context, _, _ uuid.UUID, _ model.ExecuteAgentRequest) (*model.AgentExecution, error) {
	select {
	case <-s.release:
		return &model.AgentExecution{ID: uuid.New()}, nil
	case <-ctx.Done():
		s.mu.Lock()
		s.ctxErr = ctx.Err()
		s.mu.Unlock()
		return nil, ctx.Err()
	}
}

type syncRepo struct {
	runNowRepo
	mu   sync.Mutex
	runs []model.ScheduledTaskRun
}

func (r *syncRepo) CreateRun(_ context.Context, run *model.ScheduledTaskRun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs = append(r.runs, *run)
	return nil
}

func (r *syncRepo) IncrementRunCount(context.Context, uuid.UUID) error { return nil }

func (r *syncRepo) saved() []model.ScheduledTaskRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]model.ScheduledTaskRun(nil), r.runs...)
}

func withJobs(t *testing.T) (*jobs.Tracker, *jobs.Service, *jobstest.MemStore) {
	t.Helper()
	st := jobstest.NewMemStore()
	tr := jobs.NewTracker(st, nil, jobs.Options{WatchInterval: 20 * time.Millisecond})
	prev := jobs.Default()
	jobs.SetDefault(tr)
	t.Cleanup(func() { jobs.SetDefault(prev); tr.Close() })
	return tr, jobs.NewService(st, tr, nil), st
}

func agentTask() model.ScheduledTask {
	agent, user := uuid.New(), uuid.New()
	return model.ScheduledTask{ID: uuid.New(), OrgID: uuid.New(), Name: "Weekly digest", TaskType: "agent", AgentID: &agent, CreatedBy: &user}
}

// A run longer than the wait answers "running" with its job, is not cut off
// when the request ends, and is recorded when it finishes.
func TestRunNow_SlowRunCarriesOnInTheBackground(t *testing.T) {
	tr, _, st := withJobs(t)
	repo := &syncRepo{}
	execs := &slowExecs{release: make(chan struct{})}
	runner := NewRunner(repo, nil, nil, execs, nil, zap.NewNop())
	runner.runNowWait = 20 * time.Millisecond

	reqCtx, endRequest := context.WithCancel(context.Background())
	run, err := runner.RunNow(reqCtx, agentTask())
	if err != nil || run.Status != "running" || run.JobID == nil {
		t.Fatalf("run = %+v, err = %v", run, err)
	}
	endRequest() // the HTTP request is over
	time.Sleep(30 * time.Millisecond)
	if len(repo.saved()) != 0 {
		t.Fatal("recorded before it finished")
	}
	tr.Flush()
	if j, _ := st.Get(context.Background(), *run.JobID); j == nil || j.Status != jobs.StatusRunning || j.Source != "Schedules" {
		t.Fatalf("job = %+v", j)
	}

	close(execs.release)
	deadline := time.Now().Add(2 * time.Second)
	for len(repo.saved()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	saved := repo.saved()
	if len(saved) != 1 || saved[0].Status != "completed" || saved[0].ID != run.ID {
		t.Fatalf("saved = %+v", saved)
	}
	if execs.ctxErr != nil {
		t.Fatalf("the run was cancelled with the request: %v", execs.ctxErr)
	}
	tr.Flush()
	if j, _ := st.Get(context.Background(), *run.JobID); j.Status != jobs.StatusCompleted {
		t.Fatalf("job status = %s", j.Status)
	}
}

func TestRunNow_StopFromTasksCancelsTheRun(t *testing.T) {
	tr, svc, st := withJobs(t)
	repo := &syncRepo{}
	execs := &slowExecs{release: make(chan struct{})}
	runner := NewRunner(repo, nil, nil, execs, nil, zap.NewNop())
	runner.runNowWait = 10 * time.Millisecond
	task := agentTask()

	run, err := runner.RunNow(context.Background(), task)
	if err != nil || run.JobID == nil {
		t.Fatal(err)
	}
	tr.Flush()
	owner := jobs.Caller{OrgID: task.OrgID, UserID: task.CreatedBy, Role: "member"}
	if _, err := svc.Do(context.Background(), owner, *run.JobID, jobs.ActionStop); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(repo.saved()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if saved := repo.saved(); len(saved) != 1 || saved[0].Status != "failed" {
		t.Fatalf("stopped run record = %+v", saved)
	}
	tr.Flush()
	if j, _ := st.Get(context.Background(), *run.JobID); j.Status != jobs.StatusStopped {
		t.Fatalf("job status = %s, want stopped", j.Status)
	}
}

// A quick run still answers with the finished record, as before.
func TestRunNow_QuickRunAnswersWithTheResult(t *testing.T) {
	withJobs(t)
	repo := &syncRepo{}
	execs := &slowExecs{release: make(chan struct{})}
	close(execs.release)
	runner := NewRunner(repo, nil, nil, execs, nil, zap.NewNop())
	run, err := runner.RunNow(context.Background(), agentTask())
	if err != nil || run.Status != "completed" || run.ExecutionID == nil || len(repo.saved()) != 1 {
		t.Fatalf("run = %+v err = %v saved = %d", run, err, len(repo.saved()))
	}
}
