package agentmodules

import (
	"strings"
	"testing"

	"github.com/jobshout/server/internal/agentmodule"
)

// Chat offers each specialist's examples as one-click starters and as the
// message box's placeholder, so every specialist needs at least one, short
// enough to read on a pill and written as a task, not a question.
func TestEverySpecialistHasAnExample(t *testing.T) {
	for _, m := range agentmodule.All() {
		if len(m.Examples) == 0 {
			t.Errorf("%s: add an example task (Module.Examples)", m.Builtin)
		}
		for _, e := range m.Examples {
			e = strings.TrimSpace(e)
			if e == "" || len(e) > 60 {
				t.Errorf("%s: example %q should be 1-60 characters", m.Builtin, e)
			}
			if strings.HasSuffix(e, "?") || strings.HasSuffix(e, ".") {
				t.Errorf("%s: example %q is a task, without a trailing ? or .", m.Builtin, e)
			}
		}
	}
}
