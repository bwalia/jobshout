package linuxpatch

import (
	"context"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/model"
)

// attachRunControls wires Stop, Pause/Resume and the Tasks-menu status to
// the service behind run, when it offers them.
func attachRunControls(m *agentmodule.Module, run any) {
	if a, ok := run.(interface {
		AbandonRun(ctx context.Context, runID, orgID uuid.UUID, reason string) error
	}); ok && m.Abandon == nil {
		m.Abandon = func(ctx context.Context, orgID, runID uuid.UUID, reason string) error {
			return a.AbandonRun(ctx, runID, orgID, reason)
		}
	}
	if c, ok := run.(interface {
		CancelRun(ctx context.Context, runID, orgID uuid.UUID) (*model.LinuxPatchRun, error)
	}); ok && m.Cancel == nil {
		m.Cancel = func(ctx context.Context, orgID, runID uuid.UUID) error {
			_, err := c.CancelRun(ctx, runID, orgID)
			return err
		}
	}
	if g, ok := run.(interface {
		GetRun(ctx context.Context, runID, orgID uuid.UUID) (*model.LinuxPatchRun, error)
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
			for _, p := range r.Phases {
				if p.Key == "execute" && (p.Status == "active" || p.Status == "paused") {
					st.Message = p.Message
				}
			}
			return st, nil
		}
		// Pause only between servers: a run with one server, or a read-only
		// plan/verify run, has no safe point to pause at.
		m.CanPause = func(ctx context.Context, orgID, runID uuid.UUID) bool {
			r, err := g.GetRun(ctx, runID, orgID)
			return err == nil && r != nil && PauseRefusal(r.Mode, r.Hosts) == ""
		}
	}
	if p, ok := run.(interface {
		PauseRun(ctx context.Context, runID, orgID uuid.UUID) (*model.LinuxPatchRun, error)
		ResumeRun(ctx context.Context, runID, orgID uuid.UUID) (*model.LinuxPatchRun, error)
	}); ok {
		m.Pause = func(ctx context.Context, orgID, runID uuid.UUID) error {
			_, err := p.PauseRun(ctx, runID, orgID)
			return err
		}
		m.Resume = func(ctx context.Context, orgID, runID uuid.UUID) error {
			_, err := p.ResumeRun(ctx, runID, orgID)
			return err
		}
	} else {
		m.CanPause = nil
	}
}
