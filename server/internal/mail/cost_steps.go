package mail

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps are one inbox sync: each new thread is sorted, and the ones that
// need a reply get a draft (sometimes after a little research).
var costSteps = []agentmodule.CostStep{
	{Key: "classify", Label: "Sorting", Does: "Reads each new email and decides what it needs",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent, ProviderDefault: true,
		Calls: 10, InTokens: 1500, OutTokens: 200},
	{Key: "draft", Label: "Replies", Does: "Drafts a reply to the emails that need one",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent,
		Calls: 3, InTokens: 3500, OutTokens: 1200},
}
