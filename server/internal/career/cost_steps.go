package career

import (
	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// costSteps: score the job against the profile, then optionally tailor the
// CV, and write a cover letter when the job is worth applying for.
var costSteps = []agentmodule.CostStep{
	{Key: "career-eval", Label: "Job match", Does: "Scores how well the job fits you",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent,
		Calls: 1, InTokens: 5000, OutTokens: 1500},
	{Key: "career-cv", Label: "CV", Does: "Tailors your CV to the job", Optional: "tailor_cv",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent,
		Calls: 1, InTokens: 5000, OutTokens: 2500},
	{Key: "career-cover", Label: "Cover letter", Does: "Writes a cover letter when the job is a good fit",
		Kind: usage.TypeText, Model: agentmodule.ModelAgent,
		Calls: 0.6, InTokens: 4000, OutTokens: 1200},
}
