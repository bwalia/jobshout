package research

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps: plan searches, pick sources, pull claims from up to six pages,
// judge them and write the summary.
var costSteps = []agentmodule.CostStep{
	{Key: "research", Label: "Research", Does: "Plans searches, reads up to six sources and writes a summary",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent,
		Calls: 10, InTokens: 4000, OutTokens: 700},
}
