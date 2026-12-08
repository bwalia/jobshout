package seo

import (
	"context"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/model"
)

// attachRunControls wires Stop and the Tasks-menu status to the service
// behind run, when it offers them.
func attachRunControls(m *agentmodule.Module, run any) {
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
				if p.Current != "" {
					st.Message = "Analysing " + p.Current
				}
			}
			return st, nil
		}
	}
}
