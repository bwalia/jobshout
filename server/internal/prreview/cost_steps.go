package prreview

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps: the review runs in the review bot, on its own self-hosted model.
var costSteps = []agentmodule.CostStep{
	{Key: "review", Label: "Code review", Does: "Reads the pull request and comments on it",
		Kind: usage.TypeText, Model: agentmodule.ModelExternal, Service: "Review bot"},
}
