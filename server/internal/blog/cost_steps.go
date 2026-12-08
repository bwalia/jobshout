package blog

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps are one article: research, plan, draft, review and fixes, and
// pictures when the server makes them. Shared with the JobShout.com writer,
// which runs the same pipeline.
var CostSteps = []agentmodule.CostStep{
	{Key: "research", Label: "Research", Does: "Searches the web and reads sources on the topic",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent, ModelEnv: []string{"BLOG_MODEL"}, AgentChoice: true,
		Calls: 10, InTokens: 4000, OutTokens: 700},
	{Key: "plan", Stages: []string{"plan", "review"}, Label: "Plan & review",
		Does: "Plans the article, then checks the draft against the plan",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent, ModelEnv: []string{"BLOG_STRUCTURED_MODEL", "BLOG_MODEL"}, AgentChoice: true,
		Calls: 2, InTokens: 7000, OutTokens: 1500},
	{Key: "draft", Stages: []string{"draft", "revise", "expand"}, Label: "Writing",
		Does: "Writes the article and improves it",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent, ModelEnv: []string{"BLOG_PROSE_MODEL", "BLOG_MODEL"}, AgentChoice: true,
		Calls: 1.6, InTokens: 8000, OutTokens: 3500},
	{Key: "images", Stages: []string{"image_blog_cover", "image_blog_inline"}, Label: "Pictures",
		Does: "Draws the cover and figures", OnlyIf: "BLOG_COVER_IMAGES",
		Kind: usage.TypeImage, Model: agentmodule.ModelImage, ImageSource: "blog_cover",
		Units: 3, UnitType: "image"},
}
