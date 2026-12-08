package video

import (
	"context"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/model"
)

func attachRunStatus(m *agentmodule.Module, run any) {
	g, ok := run.(interface {
		Get(ctx context.Context, orgID, id uuid.UUID) (*model.VideoRun, error)
	})
	if !ok {
		return
	}
	m.Status = func(ctx context.Context, orgID, runID uuid.UUID) (*agentmodule.RunState, error) {
		r, err := g.Get(ctx, orgID, runID)
		if err != nil || r == nil {
			return nil, err
		}
		p := int(r.Progress * 100)
		st := &agentmodule.RunState{Status: r.Status, Progress: &p, Message: r.Message, Error: r.Error}
		if r.VideoURL != "" {
			st.ResultURL, st.ResultLabel = r.VideoURL, "Open video"
		}
		return st, nil
	}
}
