package blog

import (
	"context"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/model"
)

// RunStatus reports an article run for the Tasks menu: its status, how many
// of its steps are done and the step it is on. Both writers use it.
func RunStatus(w any) func(ctx context.Context, orgID, runID uuid.UUID) (*agentmodule.RunState, error) {
	g, ok := w.(interface {
		GetByID(ctx context.Context, id uuid.UUID) (*model.BlogRun, error)
	})
	if !ok {
		return nil
	}
	return func(ctx context.Context, orgID, runID uuid.UUID) (*agentmodule.RunState, error) {
		r, err := g.GetByID(ctx, runID)
		if err != nil || r == nil || r.OrgID != orgID {
			return nil, err
		}
		st := &agentmodule.RunState{Status: r.Status}
		if r.ErrorMessage != nil {
			st.Error = *r.ErrorMessage
		}
		done := 0
		for _, s := range r.Steps {
			switch s.Status {
			case "done", "completed", "skipped":
				done++
			case "running":
				st.Message = s.Label
			}
		}
		st.Progress = agentmodule.Percent(done, len(r.Steps))
		return st, nil
	}
}
