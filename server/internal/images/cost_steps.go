package images

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps: one picture.
var costSteps = []agentmodule.CostStep{
	{Key: "image", Stages: []string{"image_task_manager"}, Label: "Picture", Does: "Draws the picture you describe",
		Kind: usage.TypeImage, Model: agentmodule.ModelImage, ImageSource: "task_manager",
		Units: 1, UnitType: "image"},
}
