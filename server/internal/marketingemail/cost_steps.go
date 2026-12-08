package marketingemail

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps: one structured draft, and a hero picture when the server draws
// them.
var costSteps = []agentmodule.CostStep{
	{Key: "draft", Stages: []string{"draft", "marketing_email_retry"}, Label: "Email",
		Does: "Writes the email, its subject lines and the page",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent,
		Calls: 1.3, InTokens: 4000, OutTokens: 3500},
	{Key: "hero", Stages: []string{"image_marketing_email"}, Label: "Picture", Does: "Draws the hero picture",
		Kind: usage.TypeImage, Model: agentmodule.ModelImage, ImageSource: "marketing_email", OnlyIf: "BLOG_COVER_IMAGES",
		Units: 1, UnitType: "image"},
}
