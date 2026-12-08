package marketingemail

import (
	"context"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/model"
)

func attachRunStatus(m *agentmodule.Module, run any) {
	g, ok := run.(interface {
		Get(ctx context.Context, orgID, id uuid.UUID) (*model.MarketingEmailRun, error)
	})
	if !ok {
		return
	}
	m.Status = func(ctx context.Context, orgID, runID uuid.UUID) (*agentmodule.RunState, error) {
		r, err := g.Get(ctx, orgID, runID)
		if err != nil || r == nil {
			return nil, err
		}
		st := &agentmodule.RunState{Status: r.Status, Message: r.Message, Error: r.Error}
		if r.BrowserURL != "" {
			st.ResultURL, st.ResultLabel = r.BrowserURL, "Open email"
		}
		return st, nil
	}
}
