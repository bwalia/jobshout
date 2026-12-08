package course

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps: research once, an outline, then write, review, revise, quiz and
// one illustration per chapter.
var costSteps = []agentmodule.CostStep{
	{Key: "research", Label: "Research", Does: "Searches the web and reads sources on the topic",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent, ModelEnv: []string{"COURSE_MODEL"}, AgentChoice: true,
		Calls: 10, InTokens: 4000, OutTokens: 700},
	{Key: "outline", Label: "Outline", Does: "Plans the chapters",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent, ModelEnv: []string{"COURSE_MODEL"}, AgentChoice: true,
		Calls: 1, InTokens: 5000, OutTokens: 1500},
	{Key: "write", Stages: []string{"write", "review", "revise", "quiz"}, Label: "Chapters",
		Does: "Writes, checks and improves each chapter, and its quiz",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent, ModelEnv: []string{"COURSE_MODEL"}, AgentChoice: true,
		Calls: 3.5, InTokens: 4500, OutTokens: 2800, ScaleBy: "chapters", Default: 5, Max: 12},
	{Key: "illustrations", Stages: []string{"image_course"}, Label: "Illustrations",
		Does: "Draws the cover and a picture for each chapter",
		Kind: usage.TypeImage, Model: agentmodule.ModelImage, ImageSource: "course", OnlyIf: "!COURSE_IMAGES",
		Units: 1.2, UnitType: "image", ScaleBy: "chapters", Default: 5, Max: 12},
}
