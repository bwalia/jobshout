package phone

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// guest is someone without an account whom the AI Receptionist is putting
// through. They can ring the one person it chose, once, and see nobody.
type guest struct {
	name string
	// business is whose link they used.
	business uuid.UUID
	to       uuid.UUID
	rung     bool // under the hub's lock
}

// GuestTicket opens a line for a guest of a business to ring one person of its
// workspace.
func (h *Handler) GuestTicket(orgID, business, to uuid.UUID, name string) string {
	return h.issue(ticket{org: orgID, user: uuid.New(), guest: &guest{name: name, business: business, to: to}}, ticketTTL)
}

// Free reports whether someone can be rung now: not in a call, and JobShout
// open or able to ring them closed.
func (h *Handler) Free(orgID, userID uuid.UUID) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	wakes := h.hub.canWake(ctx, orgID, userID)
	h.hub.mu.Lock()
	defer h.hub.mu.Unlock()
	if h.hub.busy[userID] != nil {
		return false
	}
	for l := range h.hub.lines[userID] {
		if l.org == orgID {
			return true
		}
	}
	return wakes
}

// CanUse reports whether someone of this workspace has the phone.
func (h *Handler) CanUse(ctx context.Context, orgID, userID uuid.UUID) (bool, error) {
	p, err := h.store.People(ctx, orgID, &userID)
	return len(p) > 0, err
}

// may reports whether a line may stay open: a guest's for its call only,
// anyone else's while their role has the phone.
func (h *Handler) may(ctx context.Context, l *line) bool {
	if l.guest != nil {
		h.hub.mu.Lock()
		defer h.hub.mu.Unlock()
		return h.hub.busy[l.user] != nil
	}
	me, err := h.store.People(ctx, l.org, &l.user)
	return err != nil || len(me) > 0
}
