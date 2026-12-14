package handler

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/jobdrivers"
	"github.com/jobshout/server/internal/jobs"
	"github.com/jobshout/server/internal/jobs/jobstest"
	"github.com/jobshout/server/internal/model"
)

// A run started from a board card gets a job, linked to the run, so the
// Jobs and Runs pages list it and the task_run driver follows it.
func TestBoardRunGetsAJob(t *testing.T) {
	st := jobstest.NewMemStore()
	tr := jobs.NewTracker(st, nil, jobs.Options{})
	prev := jobs.Default()
	jobs.SetDefault(tr)
	t.Cleanup(func() {
		jobs.SetDefault(prev)
		tr.Close()
	})

	org, user, task, agent := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	run := &model.TaskRun{ID: uuid.New(), TaskID: task, AgentID: agent, Prompt: "Draft the Q3 hiring plan\n\nMore detail here"}
	trackBoardRun(org, &user, run)
	tr.Flush()

	page, err := st.List(context.Background(), jobs.Filter{Scope: jobs.Scope{OrgID: org}})
	if err != nil || page.Total != 1 {
		t.Fatalf("want one job, got %+v (%v)", page, err)
	}
	j := page.Data[0]
	if j.Title != "Draft the Q3 hiring plan" || j.Source != "Projects" || j.BoardTaskID == nil || *j.BoardTaskID != task ||
		j.AgentID == nil || *j.AgentID != agent || j.UserID == nil || *j.UserID != user {
		t.Fatalf("job fields: %+v", j)
	}
	if j.RunKind != jobdrivers.KindTaskRun || j.RunID == nil || *j.RunID != run.ID {
		t.Fatalf("job not linked to the run: kind=%v id=%v", j.RunKind, j.RunID)
	}
}
