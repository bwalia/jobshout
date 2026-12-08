package course

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/model"
)

// attachRunControls wires Stop and the Tasks-menu status to the service
// behind run, when it offers them.
func attachRunControls(m *agentmodule.Module, run any) {
	if c, ok := run.(interface {
		CancelRun(ctx context.Context, runID, orgID uuid.UUID) (*model.CourseRun, error)
	}); ok && m.Cancel == nil {
		m.Cancel = func(ctx context.Context, orgID, runID uuid.UUID) error {
			_, err := c.CancelRun(ctx, runID, orgID)
			return err
		}
	}
	if p, ok := run.(interface {
		PauseRun(ctx context.Context, runID, orgID uuid.UUID) (*model.CourseRun, error)
		ResumeRun(ctx context.Context, runID, orgID uuid.UUID) (*model.CourseRun, error)
	}); ok {
		m.Pause = func(ctx context.Context, orgID, runID uuid.UUID) error {
			_, err := p.PauseRun(ctx, runID, orgID)
			return err
		}
		m.Resume = func(ctx context.Context, orgID, runID uuid.UUID) error {
			_, err := p.ResumeRun(ctx, runID, orgID)
			return err
		}
	}
	if g, ok := run.(interface {
		GetRun(ctx context.Context, runID, orgID uuid.UUID) (*model.CourseRun, error)
	}); ok {
		m.Status = func(ctx context.Context, orgID, runID uuid.UUID) (*agentmodule.RunState, error) {
			r, err := g.GetRun(ctx, runID, orgID)
			if err != nil || r == nil {
				return nil, err
			}
			st := &agentmodule.RunState{Status: r.Status}
			if r.ErrorMessage != nil {
				st.Error = *r.ErrorMessage
			}
			done := 0
			for _, s := range r.Steps {
				switch s.Status {
				case "done", "skipped":
					done++
				case "running":
					st.Message = s.Detail
				}
			}
			st.Progress = agentmodule.Percent(done, len(r.Steps))
			if r.Status == model.CourseRunPaused {
				st.Message = pausedMessage(r)
			}
			return st, nil
		}
	}
}

// pausedMessage says where a paused course will carry on from.
func pausedMessage(r *model.CourseRun) string {
	if r.Outline == nil || len(r.Outline.Chapters) == 0 {
		return "Paused before the outline; resume carries on from the research"
	}
	if r.Progress != nil && r.Progress.Draft != nil {
		return fmt.Sprintf("Paused in chapter %d of %d; its finished stages are kept", r.Progress.Draft.Position, len(r.Outline.Chapters))
	}
	return fmt.Sprintf("Paused between chapters (%d in the outline)", len(r.Outline.Chapters))
}
