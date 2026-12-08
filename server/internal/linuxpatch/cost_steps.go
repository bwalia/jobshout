package linuxpatch

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps: one look over the inventory to plan the patch, when LLM
// planning is on. Patching itself runs over SSH with no model.
var costSteps = []agentmodule.CostStep{
	{Key: "plan", Label: "Plan", Does: "Reviews the servers and plans a safe patch order", Optional: "use_llm",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent,
		Calls: 1, InTokens: 3000, OutTokens: 800},
}
