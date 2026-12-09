package agentmodules

import (
	"strings"
	"testing"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/usage"
)

// Every specialist's cost steps must be something its agent page can show
// and price: named, explained, with a known model source, and scaled by a
// field its launch form really has.
func TestCostStepsWellFormed(t *testing.T) {
	kinds := map[string]bool{usage.TypeText: true, usage.TypeImage: true, usage.TypeVideo: true,
		usage.TypeAudio: true, usage.TypeEmbedding: true}
	sources := map[string]bool{agentmodule.ModelAgent: true, agentmodule.ModelChat: true, agentmodule.ModelImage: true,
		agentmodule.ModelVideo: true, agentmodule.ModelSpeech: true, agentmodule.ModelKeyframes: true, agentmodule.ModelVideoHosted: true, agentmodule.ModelExternal: true}
	withSteps := 0
	for _, m := range agentmodule.All() {
		fields := map[string]bool{}
		for _, f := range m.Schema.Fields {
			fields[f.Key] = true
		}
		keys := map[string]bool{}
		for _, st := range m.Steps {
			where := m.Builtin + "/" + st.Key
			if st.Key == "" || st.Label == "" || st.Does == "" {
				t.Errorf("%s: a step needs a key, a label and what it does", where)
			}
			if keys[st.Key] {
				t.Errorf("%s: duplicate step key", where)
			}
			keys[st.Key] = true
			if !kinds[st.Kind] {
				t.Errorf("%s: unknown kind %q", where, st.Kind)
			}
			if !sources[st.Model] {
				t.Errorf("%s: unknown model source %q", where, st.Model)
			}
			if (st.Model == agentmodule.ModelExternal) != (st.Service != "") {
				t.Errorf("%s: an external step, and only one, names its service", where)
			}
			if st.AgentChoice && (st.Kind != usage.TypeText || st.Model != agentmodule.ModelAgent) {
				t.Errorf("%s: only the agent's text model can be chosen", where)
			}
			if st.ImageSource != "" && st.Model != agentmodule.ModelImage {
				t.Errorf("%s: ImageSource on a step that draws no image", where)
			}
			if st.ScaleBy != "" {
				if !fields[st.ScaleBy] {
					t.Errorf("%s: scales by %q, which is not a launch field", where, st.ScaleBy)
				}
				if st.Default <= 0 {
					t.Errorf("%s: a scaled step needs a default", where)
				}
			}
			if st.Optional != "" {
				key, _, _ := strings.Cut(st.Optional, "=")
				if !fields[key] {
					t.Errorf("%s: optional on %q, which is not a launch field", where, key)
				}
			}
			if st.Model == agentmodule.ModelExternal {
				continue
			}
			if st.Kind == usage.TypeText {
				if st.Calls <= 0 || st.InTokens <= 0 || st.OutTokens <= 0 {
					t.Errorf("%s: a text step needs a typical number of calls and tokens", where)
				}
			} else if st.Units <= 0 || st.UnitType == "" {
				t.Errorf("%s: a %s step needs typical units and their type", where, st.Kind)
			}
			for _, env := range st.ModelEnv {
				if env != strings.ToUpper(env) || strings.ContainsAny(env, "-/:. ") {
					t.Errorf("%s: ModelEnv %q must name a variable, never a model", where, env)
				}
			}
		}
		if len(m.Steps) > 0 {
			withSteps++
		}
	}
	if withSteps == 0 {
		t.Fatal("no specialist declares cost steps")
	}
}
