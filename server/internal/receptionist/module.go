package receptionist

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/agentschema"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/usage"
)

// TabSlug is the agent's Workspace tab.
const TabSlug = "receptionist"

// Runner is the launch surface satisfied by *Service.
type Runner interface {
	Allowed(orgID uuid.UUID) bool
	Try(ctx context.Context, orgID uuid.UUID, business, question string) (string, error)
}

// Module is the AI Receptionist specialist. Calls arrive by phone, so a
// launch is a rehearsal: one question, answered as a caller would hear it.
func Module(run Runner) agentmodule.Module {
	return agentmodule.Module{
		Builtin:  model.BuiltinReceptionist,
		Label:    model.AgentNameReceptionist,
		Icon:     "phone",
		TabSlug:  TabSlug,
		Hint:     "Answers your phone from the facts you approve, takes messages and puts callers through. Try a question here to hear what a caller would be told.",
		Examples: []string{"Check what callers are told about our opening hours"},
		ChatHint: "The AI Receptionist answers phone calls by itself (nothing to launch). To check what it would tell a caller, call agent_execute on it with question and, when the org has several businesses, business.",
		Schema:   schema(),
		Seed:     Seed,
		// Switched on workspace by workspace; hidden everywhere else.
		Available: func(orgID uuid.UUID) bool { return run != nil && run.Allowed(orgID) },
		Launch:    launch(run),
		AbsorbPrompt: func(prompt string, vals map[string]string) {
			if strings.TrimSpace(vals["question"]) == "" {
				vals["question"] = strings.TrimSpace(prompt)
			}
		},
		// The model is our own and is fixed by the server, so it is named as a
		// service rather than offered (or priced) as a choice.
		Steps: []agentmodule.CostStep{
			{Key: "answer", Label: "Answer", Does: "Answers each question from your approved facts",
				Kind: usage.TypeText, Model: agentmodule.ModelExternal, Service: "JobShout self-hosted model", Calls: 1},
		},
	}
}

func schema() agentschema.Schema {
	return agentschema.Schema{
		Builtin: model.BuiltinReceptionist,
		Hint:    "Answers your phone from the facts you approve, takes messages and puts callers through. A task asks it one question, as a caller would, without making a call.",
		Fields: []agentschema.Field{
			{Key: "question", Label: "Caller's question", Type: "text", Required: true,
				Placeholder: "Are you open on Saturday?",
				Question:    "What would the caller ask?"},
			{Key: "business", Label: "Business (optional)", Type: "text",
				Placeholder: "Harbour Lane Plumbing",
				Help:        "Needed only when you have more than one."},
		},
		TitleRules: []agentschema.TitleRule{{Prefix: "Receptionist check: ", FromKey: "question", Fallback: "question"}},
		DescRules:  []agentschema.DescRule{{Key: "business", Prefix: "Business: "}},
	}
}

// Seed is the built-in AI Receptionist.
func Seed(orgID uuid.UUID) *model.Agent {
	desc := "Answers phone calls for one or more businesses with self-hosted speech and AI: answers from each business's approved facts, takes messages and puts callers through to a person."
	prompt := "You are the AI Receptionist. You answer callers only from the business's approved facts, say so when you do not know, and take a message or put the caller through."
	return &model.Agent{
		ID:           uuid.New(),
		OrgID:        orgID,
		Name:         model.AgentNameReceptionist,
		Role:         "Receptionist",
		Description:  &desc,
		SystemPrompt: &prompt,
		Status:       "active",
		EngineType:   model.EngineGoNative,
		EngineConfig: map[string]any{},
		Metadata:     map[string]any{model.MetadataKeyBuiltin: model.BuiltinReceptionist},
	}
}

func launch(run Runner) agentmodule.LaunchFunc {
	return func(ctx context.Context, in agentmodule.LaunchInput) (*agentmodule.LaunchOutput, error) {
		if run == nil {
			return nil, errors.New("the AI Receptionist is not configured")
		}
		q := strings.TrimSpace(in.Values["question"])
		if q == "" {
			return nil, errors.New("question is required")
		}
		answer, err := run.Try(ctx, in.OrgID, in.Values["business"], q)
		if err != nil {
			return nil, err
		}
		text := fmt.Sprintf("Caller: %s\n\nReceptionist: %s", q, answer)
		return &agentmodule.LaunchOutput{Message: text, Description: text, Status: "done"}, nil
	}
}
