// Package gpuprice is the GPU Price Agent: every day it compares the shop's
// GPU prices with the UK market and sends the changes it suggests to a person.
//
// OpsAPI owns the prices, collects the market data and does the sums (market
// median + 10%, no AI). This package schedules the check, keeps its reports,
// and passes on people's decisions. It cannot change a price on its own.
package gpuprice

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/agentschema"
	"github.com/jobshout/server/internal/model"
)

// TabSlug is the agent's Workspace tab.
const TabSlug = "gpu-prices"

// Runner is the launch surface satisfied by *Service.
type Runner interface {
	Allowed(orgID uuid.UUID) bool
	Run(ctx context.Context, req RunRequest) (*Run, error)
}

const (
	modePropose = "propose"
	modeLook    = "look"
)

// Module is the GPU Price Agent specialist.
func Module(run Runner) agentmodule.Module {
	return agentmodule.Module{
		Builtin:   model.BuiltinGPUPrice,
		Label:     model.AgentNameGPUPrice,
		Icon:      "tag",
		TabSlug:   TabSlug,
		Hint:      "Compares the shop's GPU prices with UK retailers and suggests new ones. Nothing changes in the shop until a person approves.",
		Examples:  []string{"Check our GPU prices against the market"},
		ChatHint:  "To compare the shop's GPU prices with the market, call agent_execute on the GPU Price Agent; mode is propose (send suggestions for approval) or look (report only). It never changes a price: a person approves or rejects each suggestion in its tab, which you cannot do for them.",
		Schema:    schema(),
		Seed:      Seed,
		StayOnTab: true,
		TaskType:  "report",
		// Switched on workspace by workspace; hidden everywhere else.
		Available: func(orgID uuid.UUID) bool { return run != nil && run.Allowed(orgID) },
		Launch: func(ctx context.Context, in agentmodule.LaunchInput) (*agentmodule.LaunchOutput, error) {
			if run == nil {
				return nil, errors.New("the GPU Price Agent is not configured")
			}
			user := in.UserID
			res, err := run.Run(ctx, RunRequest{OrgID: in.OrgID, UserID: &user, Source: SourcePerson, LookOnly: in.Values["mode"] == modeLook})
			if err != nil {
				return nil, err
			}
			return &agentmodule.LaunchOutput{Message: "GPU prices checked", Description: res.Text(), Status: "done",
				ExtraMeta: map[string]any{"gpu_price_run_id": res.ID.String()}}, nil
		},
		RunScheduled: func(ctx context.Context, in agentmodule.ScheduledInput) (string, error) {
			if run == nil {
				return "", errors.New("the GPU Price Agent is not configured")
			}
			res, err := run.Run(ctx, RunRequest{OrgID: in.OrgID, UserID: in.UserID, Source: SourceSchedule, LookOnly: in.Values["mode"] == modeLook})
			if err != nil {
				return "", err
			}
			return res.Text(), nil
		},
	}
}

func schema() agentschema.Schema {
	return agentschema.Schema{
		Builtin: model.BuiltinGPUPrice,
		Hint:    "Compares every GPU with the market prices the shop collects: median of at least two UK retailers + 10%, never below cost.",
		Fields: []agentschema.Field{
			{Key: "mode", Label: "What to do with the results", Type: "select", Default: modePropose,
				Options: []agentschema.Option{
					{Label: "Send suggested prices for approval", Value: modePropose},
					{Label: "Report only", Value: modeLook},
				},
				Help: "Either way, no shop price changes until a person approves it."},
		},
		TitleRules: []agentschema.TitleRule{{Prefix: "GPU price check: ", FromKey: "mode", Fallback: modePropose}},
	}
}

// Seed is the built-in GPU Price Agent.
func Seed(orgID uuid.UUID) *model.Agent {
	desc := "Compares the shop's GPU prices with UK retailers every day and suggests new ones (market median + 10%, never below cost). A person approves or rejects each change."
	prompt := "You are the GPU Price Agent. You report the shop's GPU prices against the market using only the figures you are given, and never work out or invent a price. You cannot change or approve a price: a person does that in your tab."
	return &model.Agent{
		ID:           uuid.New(),
		OrgID:        orgID,
		Name:         model.AgentNameGPUPrice,
		Role:         "Pricing Analyst",
		Description:  &desc,
		SystemPrompt: &prompt,
		Status:       "active",
		EngineType:   model.EngineGoNative,
		EngineConfig: map[string]any{},
		Metadata:     map[string]any{model.MetadataKeyBuiltin: model.BuiltinGPUPrice},
	}
}
