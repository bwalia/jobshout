package facebook

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps: one calendar for the whole period, then a picture per post.
// About three posts a week.
var costSteps = []agentmodule.CostStep{
	{Key: "facebook_calendar", Label: "Calendar", Does: "Plans and writes every post",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent, ModelEnv: []string{"FACEBOOK_MODEL"},
		Calls: 1, InTokens: 3000, OutTokens: 4000},
	{Key: "creatives", Stages: []string{"image_facebook_page_manager"}, Label: "Pictures",
		Does: "Draws a picture for each post", Optional: "images=yes",
		Kind: usage.TypeImage, Model: agentmodule.ModelImage, ImageSource: "facebook_page_manager",
		Units: 3.0 / 7, UnitType: "image", ScaleBy: "days", Default: 7, Max: 70},
}
