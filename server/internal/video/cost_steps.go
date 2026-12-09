package video

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps are what one video costs to make: the script on a hosted or
// local text model, then narration, keyframes and motion on the workstation.
// Everything grows with the video's length in seconds.
var costSteps = []agentmodule.CostStep{
	{Key: "video_script", Label: "Script", Does: "Writes the script and plans each shot",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent, ModelEnv: []string{"VIDEO_MODEL"},
		Calls: 1.0 / 60, InTokens: 2500, OutTokens: 2500, ScaleBy: "length", Default: 60, Max: 180},
	{Key: "voice", Label: "Voice", Does: "Reads the script aloud as the voice-over",
		Kind: usage.TypeAudio, Model: agentmodule.ModelSpeech,
		Units: 1, UnitType: "second", ScaleBy: "length", Default: 60, Max: 180},
	{Key: "keyframes", Label: "Pictures", Does: "Draws a still picture for each shot",
		Kind: usage.TypeImage, Model: agentmodule.ModelKeyframes,
		Units: 1.0 / 6, UnitType: "image", ScaleBy: "length", Default: 60, Max: 180},
	{Key: "video_render", Label: "Video", Does: "Animates the pictures and puts the video together",
		Kind: usage.TypeVideo, Model: agentmodule.ModelVideo, Optional: "motion=animated",
		Units: 1, UnitType: "second", ScaleBy: "length", Default: 60, Max: 180},
	// Billed per second asked for: each shot rounds up to a whole second,
	// at least three, so a little over the video's length.
	{Key: "video_render_omni", Label: "Video", Does: "Animates each picture with Gemini Omni Flash and puts the video together",
		Kind: usage.TypeVideo, Model: agentmodule.ModelVideoHosted, Optional: "motion=" + MotionOmni,
		Units: 1.1, UnitType: "second", ScaleBy: "length", Default: 60, Max: 180},
}
