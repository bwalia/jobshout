package jobshoutcomwriter

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/blog"
	"github.com/jobshout/server/internal/usage"
)

// costSteps: a topic when none was given, then one article on the Article
// Writer's pipeline.
var costSteps = append([]agentmodule.CostStep{
	{Key: "discovery", Label: "Topic", Does: "Picks a timely topic when you leave it blank",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent, AgentChoice: true,
		Calls: 1, InTokens: 4000, OutTokens: 800},
}, blog.CostSteps...)
