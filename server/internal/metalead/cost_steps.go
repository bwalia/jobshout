package metalead

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps: one look at each lead or message, then a summary of them all.
var costSteps = []agentmodule.CostStep{
	{Key: "qualify", Label: "Qualify", Does: "Reads each lead or message and rates it",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent, ModelEnv: []string{"META_LEAD_MODEL"},
		Calls: 1, InTokens: 1500, OutTokens: 500, ScaleBy: "limit", Default: 25, Max: 200},
	{Key: "rollup", Label: "Summary", Does: "Sums up what came in and what to do next",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent, ModelEnv: []string{"META_LEAD_MODEL"},
		Calls: 1, InTokens: 6000, OutTokens: 1200},
}
