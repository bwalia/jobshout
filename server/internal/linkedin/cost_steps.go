package linkedin

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps: one short draft per post style ("both" makes two).
var costSteps = []agentmodule.CostStep{
	{Key: "linkedin", Stages: []string{"linkedin_*"},
		Label: "Post", Does: "Writes the LinkedIn post",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent, ModelEnv: []string{"LINKEDIN_MODEL"},
		Calls: 2, InTokens: 3000, OutTokens: 600},
}
