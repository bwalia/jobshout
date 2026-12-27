package receptionist

import (
	"context"
	"strings"

	"github.com/google/uuid"
)

// Phone is the internet phone (internal/phone), on which a caller in a browser
// can be put through to someone who has JobShout open.
type Phone interface {
	// Free reports whether someone can be rung now.
	Free(orgID, userID uuid.UUID) bool
	// CanUse reports whether someone of this workspace has the phone at all.
	CanUse(ctx context.Context, orgID, userID uuid.UUID) (bool, error)
	// GuestTicket lets a customer of a business, who has no account, ring one
	// person, once.
	GuestTicket(orgID, business, to uuid.UUID, name string) string
}

// UsePhone lets callers be put through to people in JobShout.
func (s *Service) UsePhone(p Phone) { s.phone = p }

const (
	// webChannel begins the channel of a call from a browser.
	webChannel = "web-"
	// personTarget begins what a transfer to a person says in place of a number.
	personTarget = "user:"
)

// target is where a caller is sent.
func (t *Transfer) target() string {
	if t.UserID != nil {
		return personTarget + t.UserID.String()
	}
	return t.Number
}

// reachable is who this caller can be put through to now. A phone line cannot
// ring a browser. From a browser only people can be rung, so once a business
// has some its numbers are left out, and someone away or busy is too: the
// caller is then offered a message instead of a phone nobody answers.
func (s *Service) reachable(c *Call, all []Transfer) []Transfer {
	var numbers, free []Transfer
	people := false
	caller, _ := s.webCallers.Load(c.ChannelID)
	for _, t := range all {
		switch {
		case t.UserID == nil:
			numbers = append(numbers, t)
		case s.phone != nil:
			people = true
			if caller != *t.UserID && s.phone.Free(c.Scope.OrgID, *t.UserID) {
				free = append(free, t)
			}
		}
	}
	if people && strings.HasPrefix(c.ChannelID, webChannel) {
		return free
	}
	return numbers
}
