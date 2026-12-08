package creditcontroller

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps: invoices are drafted and triaged by the AIVC agents service,
// on its own models.
var costSteps = []agentmodule.CostStep{
	{Key: "aivc", Label: "Invoices", Does: "Drafts invoices and decides which to chase",
		Kind: usage.TypeText, Model: agentmodule.ModelExternal, Service: "AIVC agents"},
}
