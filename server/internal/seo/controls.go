package seo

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
	if a, ok := run.(interface {
		AbandonRun(ctx context.Context, runID, orgID uuid.UUID, reason string) error
	}); ok && m.Abandon == nil {
		m.Abandon = func(ctx context.Context, orgID, runID uuid.UUID, reason string) error {
			return a.AbandonRun(ctx, runID, orgID, reason)
		}
	}
	if c, ok := run.(interface {
		CancelRun(ctx context.Context, runID, orgID uuid.UUID) (*model.SEORun, error)
	}); ok && m.Cancel == nil {
		m.Cancel = func(ctx context.Context, orgID, runID uuid.UUID) error {
			_, err := c.CancelRun(ctx, runID, orgID)
			return err
		}
	}
	if g, ok := run.(interface {
		GetRun(ctx context.Context, runID, orgID uuid.UUID) (*model.SEORun, error)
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
			if p := r.Progress; p != nil {
				st.Progress = agentmodule.Percent(p.Completed, p.Total)
				switch {
				case r.Status == "paused":
					st.Message = PausedMessage(p.Completed, p.Total)
				case p.PauseRequested:
					st.Message = "Pausing after the current page"
				case p.Current != "":
					st.Message = "Analysing " + p.Current
				}
			} else if r.Status == "paused" {
				st.Message = PausedMessage(0, 0)
			}
			return st, nil
		}
	}
	// Pause between pages: the run keeps its analysed pages and resumes from
	// the next one.
	if p, ok := run.(interface {
		PauseRun(ctx context.Context, runID, orgID uuid.UUID) error
		ResumeRun(ctx context.Context, runID, orgID uuid.UUID) error
	}); ok && m.Pause == nil && m.Resume == nil {
		m.Pause = func(ctx context.Context, orgID, runID uuid.UUID) error {
			return p.PauseRun(ctx, runID, orgID)
		}
		m.Resume = func(ctx context.Context, orgID, runID uuid.UUID) error {
			return p.ResumeRun(ctx, runID, orgID)
		}
		if c, ok := run.(interface {
			CanPause(ctx context.Context, runID, orgID uuid.UUID) bool
		}); ok && m.CanPause == nil {
			m.CanPause = func(ctx context.Context, orgID, runID uuid.UUID) bool {
				return c.CanPause(ctx, runID, orgID)
			}
		}
	}
}

// PausedMessage is the Tasks-menu line for a paused run.
func PausedMessage(done, total int) string {
	if done == 0 || total == 0 {
		return "Paused before the first page"
	}
	return fmt.Sprintf("Paused after page %d of %d", done, total)
}
