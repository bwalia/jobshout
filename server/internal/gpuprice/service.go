package gpuprice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/model"
)

// Where a run came from.
const (
	SourcePerson   = "person"
	SourceSchedule = "schedule"
)

const proposer = "JobShout " + model.AgentNameGPUPrice

// OrgsFromEnv reads GPU_PRICE_ORGS: the workspaces (comma-separated ids) the
// agent is switched on for. Empty means nobody.
func OrgsFromEnv() map[uuid.UUID]bool {
	out := map[uuid.UUID]bool{}
	for _, v := range strings.Split(os.Getenv("GPU_PRICE_ORGS"), ",") {
		if id, err := uuid.Parse(strings.TrimSpace(v)); err == nil && id != uuid.Nil {
			out[id] = true
		}
	}
	return out
}

// Service runs price checks and passes on people's decisions. It never
// decides itself, and there is no chat tool for it to.
type Service struct {
	store Store
	shop  Shop
	orgs  map[uuid.UUID]bool
	log   *zap.Logger
	now   func() time.Time
}

// NewService builds a Service.
func NewService(store Store, shop Shop, orgs map[uuid.UUID]bool, log *zap.Logger) *Service {
	return &Service{store: store, shop: shop, orgs: orgs, log: log, now: time.Now}
}

// Allowed reports whether the agent is switched on for a workspace.
func (s *Service) Allowed(orgID uuid.UUID) bool { return s != nil && s.orgs[orgID] }

// Agents is what EnsureAgents needs of the agent repository.
type Agents interface {
	FindBuiltin(ctx context.Context, orgID uuid.UUID, builtin string) (*model.Agent, error)
	Create(ctx context.Context, a *model.Agent) error
}

// EnsureAgents gives each workspace the agent is switched on for its agent.
func (s *Service) EnsureAgents(ctx context.Context, agents Agents) {
	for id := range s.orgs {
		have, err := agents.FindBuiltin(ctx, id, model.BuiltinGPUPrice)
		if err == nil && have == nil {
			err = agents.Create(ctx, Seed(id))
		}
		if err != nil {
			s.log.Error("gpu prices: adding the agent", zap.String("org_id", id.String()), zap.Error(err))
		}
	}
}

// RunRequest starts one check.
type RunRequest struct {
	OrgID  uuid.UUID
	UserID *uuid.UUID
	Source string
	// LookOnly reports without sending anything for approval.
	LookOnly bool
}

// Run checks every GPU against the market and, unless LookOnly, sends what it
// finds for approval. It takes seconds, so it is done when it returns.
func (s *Service) Run(ctx context.Context, req RunRequest) (*Run, error) {
	if !s.Allowed(req.OrgID) {
		return nil, errors.New("the GPU Price Agent is not switched on for this workspace")
	}
	run := &Run{ID: uuid.New(), OrgID: req.OrgID, Source: req.Source, Proposing: !req.LookOnly, Status: "running",
		StartedBy: req.UserID, CreatedAt: s.now().UTC()}
	if err := s.store.SaveRun(ctx, run); err != nil {
		return nil, fmt.Errorf("save the price check: %w", err)
	}
	var err error
	if req.LookOnly {
		run.Report, err = s.shop.Analyse(ctx, req.OrgID)
	} else {
		run.Report, err = s.shop.Propose(ctx, req.OrgID, proposer)
	}
	done := s.now().UTC()
	run.FinishedAt, run.Status = &done, "completed"
	if err != nil {
		run.Status, run.Report, run.Error = "failed", nil, err.Error()
	}
	// Record how it ended even when the caller has gone.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if serr := s.store.SaveRun(saveCtx, run); serr != nil {
		s.log.Error("gpu prices: saving the run", zap.String("run_id", run.ID.String()), zap.Error(serr))
		if err == nil {
			err = fmt.Errorf("save the price check: %w", serr)
		}
	}
	return run, err
}

// Decide passes a person's yes or no to the shop, under their name.
func (s *Service) Decide(ctx context.Context, orgID, userID, changeID uuid.UUID, approve bool, note string) (*Change, error) {
	email, err := s.store.UserEmail(ctx, userID)
	if err != nil || email == "" {
		return nil, errors.New("could not tell who is deciding; sign in again")
	}
	return s.shop.Decide(ctx, orgID, changeID, approve, email, strings.TrimSpace(note))
}

func pounds(minor int64) string {
	whole := fmt.Sprint(minor / 100)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if p := minor % 100; p != 0 {
		return fmt.Sprintf("£%s.%02d", whole, p)
	}
	return "£" + whole
}

// Text is a run in words, for the board card, chat and the schedule's log.
func (r *Run) Text() string {
	if r.Report == nil {
		return "The price check failed: " + r.Error
	}
	sum := r.Report.Summary
	var b strings.Builder
	verb := "waiting for approval"
	if !r.Proposing {
		verb = "would be proposed (nothing was sent for approval)"
	}
	fmt.Fprintf(&b, "Checked %d GPUs: %d %s, %d unchanged, %d need attention, %d quote only. No shop price was changed.\n",
		sum.Products, sum.Proposed, verb, sum.Unchanged, sum.NeedsAttention, sum.QuoteOnly)
	for _, it := range r.Report.Items {
		if it.Outcome == "propose" && it.TargetMinor != nil {
			fmt.Fprintf(&b, "\n- %s: %s → %s. %s", it.Name, pounds(it.CurrentPriceMinor), pounds(*it.TargetMinor), it.Reason)
		}
	}
	for _, it := range r.Report.Items {
		if it.Outcome != "quote_only" && it.Outcome != "propose" && len(it.Alerts) > 0 {
			fmt.Fprintf(&b, "\n- %s: %s", it.Name, it.Reason)
		}
	}
	return b.String()
}
