package receptionist

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"go.uber.org/zap"
)

// A caller's number is a hint of who they are, not proof: phones are shared
// and numbers can be faked. So it gets them greeted by name and saves them
// saying it again. Nothing else we hold about them is ever said.

const (
	stepKnown  = "known"
	askForName = "Could I take your name, please?"
)

// callerName is the name on file for a call's number, or "".
func (s *Service) callerName(ctx context.Context, b *Business, c *Call) string {
	// Short numbers are extensions, which many people ring from.
	if !b.GreetByName || !strings.HasPrefix(c.Caller, "+") {
		return ""
	}
	name, err := s.store.LeadName(ctx, c.Scope, c.Caller)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			s.log.Warn("receptionist: looking up the caller", zap.String("call_id", c.ID.String()), zap.Error(err))
		}
		return ""
	}
	return sayable(name)
}

// sayable returns a name fit to greet someone by, or "": what is on file was
// heard down a phone line, and is sometimes not a name at all.
func sayable(name string) string {
	f := strings.Fields(name)
	if len(f) == 0 || len(f) > 4 || parseName(name) == "" {
		return ""
	}
	for _, w := range f {
		for i, r := range w {
			if i == 0 && !unicode.IsUpper(r) || !unicode.IsLetter(r) && !strings.ContainsRune("'’-.", r) {
				return ""
			}
		}
	}
	return strings.Join(f, " ")
}

// short is what to call them: "Jen" for Jen Walsh, "Mrs Walsh" for Mrs Walsh.
func short(name string) string {
	f := strings.Fields(name)
	if len(f) == 0 {
		return ""
	}
	switch strings.ToLower(strings.Trim(f[0], ".")) {
	case "mr", "mrs", "ms", "miss", "mx", "dr", "sir", "professor", "prof":
		return name
	}
	return f[0]
}

// known takes the answer to "Am I speaking to Jen?".
func (x *exchange) known(text string) error {
	st := &x.call.State
	name := st.Known
	if isYes(text) || strings.EqualFold(strings.Trim(text, " .!"), "speaking") {
		return x.gotName(name)
	}
	// "No, it's Tom": anyone else is asked who they are.
	st.Known = ""
	rest := strings.TrimLeft(reNo.ReplaceAllString(text, ""), " ,.!")
	if reName.MatchString(rest) {
		if n := sayable(parseName(rest)); n != "" {
			return x.gotName(n)
		}
	}
	return x.goTo(stepName, "Sorry about that. "+askForName)
}
