package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
)

// stepsRepo is a WorkflowRepository holding one workflow; it records runs
// so a test can see that none was created.
type stepsRepo struct {
	repository.WorkflowRepository
	wf      *model.Workflow
	runs    int
	updated bool
}

func (r *stepsRepo) GetByID(context.Context, uuid.UUID) (*model.Workflow, error) {
	cp := *r.wf
	return &cp, nil
}
func (r *stepsRepo) Update(context.Context, *model.Workflow) error { r.updated = true; return nil }
func (r *stepsRepo) CreateRun(context.Context, *model.WorkflowRun) error {
	r.runs++
	return nil
}

// "Vault SSH then Linux Patch" was seeded active with no steps and ran to an
// instant "completed". A workflow with no steps can't run or be activated.
func TestWorkflowWithoutStepsCantRunOrActivate(t *testing.T) {
	org := uuid.New()
	repo := &stepsRepo{wf: &model.Workflow{ID: uuid.New(), OrgID: org, Name: "Vault SSH then Linux Patch", Status: model.WorkflowStatusActive}}
	svc := NewWorkflowService(repo, nil, nil, nil, nil, zap.NewNop())

	if _, err := svc.Execute(context.Background(), repo.wf.ID, org, uuid.New(), model.ExecuteWorkflowRequest{}); !errors.Is(err, ErrWorkflowNoSteps) {
		t.Fatalf("execute: want ErrWorkflowNoSteps, got %v", err)
	}
	if repo.runs != 0 {
		t.Fatalf("no run should be recorded, got %d", repo.runs)
	}

	repo.wf.Status = model.WorkflowStatusDraft
	active := model.WorkflowStatusActive
	if _, err := svc.Update(context.Background(), repo.wf.ID, model.UpdateWorkflowRequest{Status: &active}); !errors.Is(err, ErrWorkflowNoSteps) {
		t.Fatalf("activate: want ErrWorkflowNoSteps, got %v", err)
	}
	if repo.updated {
		t.Fatal("an empty workflow must not be saved as active")
	}

	// Renaming a draft is fine.
	name := "Patch plan"
	if _, err := svc.Update(context.Background(), repo.wf.ID, model.UpdateWorkflowRequest{Name: &name}); err != nil {
		t.Fatalf("rename draft: %v", err)
	}
}
