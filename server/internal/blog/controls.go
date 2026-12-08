package blog

import (
	"context"
	"fmt"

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
		switch r.Status {
		case model.BlogRunStatusPausing:
			st.Message = "Pausing after the article in progress"
		case model.BlogRunStatusPaused:
			st.Message = PausedMessage(r)
			st.Progress = agentmodule.Percent(len(r.Articles), r.PlannedArticles())
		}
		return st, nil
	}
}

// PausedMessage says where a paused run stopped: "Paused after article 2 of 4".
func PausedMessage(r *model.BlogRun) string {
	n, total := len(r.Articles), r.PlannedArticles()
	if total < n {
		total = n
	}
	if n == 0 {
		return fmt.Sprintf("Paused before article 1 of %d", total)
	}
	return fmt.Sprintf("Paused after article %d of %d", n, total)
}

// WirePause gives m Pause, Resume and CanPause when the service behind w
// supports them. Both article writers use it: a pause stops a run between
// articles, keeping the ones it wrote, and resume writes the rest.
func WirePause(m *agentmodule.Module, w any) {
	p, ok := w.(interface {
		Pause(ctx context.Context, orgID, runID uuid.UUID) error
		Resume(ctx context.Context, orgID, runID uuid.UUID) error
		CanPause(ctx context.Context, orgID, runID uuid.UUID) bool
	})
	if !ok {
		return
	}
	m.Pause, m.Resume, m.CanPause = p.Pause, p.Resume, p.CanPause
}
