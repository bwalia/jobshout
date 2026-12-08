package handler

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/jobs/jobstest"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
	"github.com/jobshout/server/internal/usage"
)

type blockingExec struct {
	service.ExecutionService
	started chan struct{}
}

func (b *blockingExec) Execute(ctx context.Context, _, _ uuid.UUID, _ model.ExecuteAgentRequest) (*model.AgentExecution, error) {
	close(b.started)
	<-ctx.Done()
	return nil, ctx.Err()
}

// Running an agent directly is a task in the Tasks menu, owned by the
// caller, and Stop there ends the request with a clear answer.
func TestExecuteIsATaskAndStopEndsIt(t *testing.T) {
	jobs.ResetDrivers()
	t.Cleanup(jobs.ResetDrivers)
	st := jobstest.NewMemStore()
	tr := jobs.NewTracker(st, nil, jobs.Options{})
	prev := jobs.Default()
	jobs.SetDefault(tr)
	t.Cleanup(func() { jobs.SetDefault(prev); tr.Close() })
	svc := jobs.NewService(st, tr, nil)

	exec := &blockingExec{started: make(chan struct{})}
	h := NewExecutionHandler(exec)
	r := chi.NewRouter()
	r.Post("/agents/{agentID}/execute", h.Execute)

	org, user, agent := uuid.New(), uuid.New(), uuid.New()
	req := httptest.NewRequest(http.MethodPost, "/agents/"+agent.String()+"/execute", bytes.NewBufferString(`{"prompt":"Summarise this week's hires"}`))
	ctx := context.WithValue(req.Context(), middleware.ContextKeyOrgID, org.String())
	ctx = context.WithValue(ctx, middleware.ContextKeyUserID, user.String())
	ctx = usage.WithActor(ctx, org.String(), user.String(), "web")
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()
	served := make(chan struct{})
	go func() { r.ServeHTTP(rec, req); close(served) }()

	<-exec.started
	tr.Flush()
	page, err := svc.List(context.Background(), jobs.Caller{OrgID: org, UserID: &user, Role: "member"}, jobs.Filter{}, false)
	if err != nil || len(page.Data) != 1 {
		t.Fatalf("the run should be the caller's task: %+v %v", page, err)
	}
	j := page.Data[0]
	if j.Source != "API" || j.Status != jobs.StatusRunning || j.Title != "Agent run: Summarise this week's hires" {
		t.Fatalf("job = %+v", j)
	}
	if _, err := svc.Do(context.Background(), jobs.Caller{OrgID: org, UserID: &user, Role: "member"}, j.ID, jobs.ActionStop); err != nil {
		t.Fatal(err)
	}
	select {
	case <-served:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop should end the run")
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("code = %d %s", rec.Code, rec.Body)
	}
	tr.Flush()
	if got, _ := st.Get(context.Background(), j.ID); got.Status != jobs.StatusStopped {
		t.Fatalf("status = %s", got.Status)
	}
}
