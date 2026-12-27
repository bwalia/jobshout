package receptionist

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// The customer link: a page on which people without an account can call a
// business's receptionist. It is off until the business makes one. Whoever has
// it can call the AI and nothing else; only the AI can put them through.

const (
	// Of one link, so that sharing it cannot tie up the receptionist.
	guestsAtOnce = 2
	guestsHourly = 30
	guestName    = 60
)

// errBusy is a link that has had all the calls it may for now.
var errBusy = errors.New("the line is busy, try again in a few minutes")

// guests counts the calls made with each business's link. It is held in
// memory, like the calls themselves.
type guests struct {
	mu    sync.Mutex
	live  map[uuid.UUID]int
	begun map[uuid.UUID][]time.Time
}

// begin counts a call that is about to be made.
func (g *guests) begin(biz uuid.UUID, now time.Time) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	recent := g.begun[biz][:0]
	for _, t := range g.begun[biz] {
		if now.Sub(t) < time.Hour {
			recent = append(recent, t)
		}
	}
	if g.begun == nil {
		g.begun = map[uuid.UUID][]time.Time{}
	}
	g.begun[biz] = recent
	if len(recent) >= guestsHourly || g.live[biz] >= guestsAtOnce {
		return errBusy
	}
	g.begun[biz] = append(recent, now)
	return nil
}

// enter holds a place for a live call until leave is called.
func (g *guests) enter(biz uuid.UUID) (leave func(), err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.live[biz] >= guestsAtOnce {
		return nil, errBusy
	}
	if g.live == nil {
		g.live = map[uuid.UUID]int{}
	}
	g.live[biz]++
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.live[biz]--; g.live[biz] == 0 {
			delete(g.live, biz)
		}
	}, nil
}

// LinkRoutes mounts what the customer's page calls. There is no login: the
// link is what lets someone in.
func (h *Handler) LinkRoutes(r chi.Router) {
	r.Get("/{link}", h.linkPage)
	r.Post("/{link}", h.linkTicket)
}

// linked is the business of a link that can be called now. Every reason why
// not looks the same to a stranger.
func (s *Service) linked(ctx context.Context, link string) (*Business, error) {
	if s.phone == nil || link == "" {
		return nil, ErrNotFound
	}
	b, err := s.store.BusinessByLink(ctx, link)
	if err != nil {
		return nil, err
	}
	if !s.Allowed(b.OrgID) {
		return nil, ErrNotFound
	}
	if _, _, err := s.talkNumber(ctx, b.Scope()); err != nil {
		var inv *InvalidError
		if errors.As(err, &inv) {
			err = ErrNotFound
		}
		return nil, err
	}
	return b, nil
}

func (h *Handler) linkPage(w http.ResponseWriter, r *http.Request) {
	b, err := h.svc.linked(r.Context(), chi.URLParam(r, "link"))
	if err != nil {
		h.fail(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]string{"name": b.Name})
}

func (h *Handler) linkTicket(w http.ResponseWriter, r *http.Request) {
	b, err := h.svc.linked(r.Context(), chi.URLParam(r, "link"))
	if err != nil {
		h.fail(w, err)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &req) {
		return
	}
	name := cleanName(req.Name)
	if name == "" {
		h.fail(w, invalid("your name is needed"))
		return
	}
	if err := h.svc.guests.begin(b.ID, h.svc.now()); err != nil {
		h.fail(w, err)
		return
	}
	t, err := mintTicket(h.svc.cfg.VoiceSecret, b.Scope(), uuid.Nil, name, h.svc.now())
	h.reply(w, http.StatusOK, map[string]string{"ticket": t}, err)
}

// cleanName keeps what a stranger typed to one short line.
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(clip(strings.Join(strings.Fields(s), " "), guestName))
}

// ─── For the business ───────────────────────────────────────────────────────

func (h *Handler) onlyWithPhone(f func(Scope) (any, error)) func(Scope) (any, error) {
	return func(s Scope) (any, error) {
		if h.svc.phone == nil {
			return nil, ErrNotFound
		}
		return f(s)
	}
}

func (h *Handler) getLink(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, h.onlyWithPhone(func(s Scope) (any, error) {
		link, err := h.svc.store.Link(r.Context(), s)
		return map[string]string{"link": link}, err
	}))
}

// newLink makes a link. The one before it stops working.
func (h *Handler) newLink(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, h.onlyWithPhone(func(s Scope) (any, error) {
		b := make([]byte, 18)
		_, _ = rand.Read(b)
		link := base64.RawURLEncoding.EncodeToString(b)
		return map[string]string{"link": link}, h.svc.store.SetLink(r.Context(), s, link)
	}))
}

func (h *Handler) deleteLink(w http.ResponseWriter, r *http.Request) {
	h.inBusiness(w, r, h.onlyWithPhone(func(s Scope) (any, error) {
		return map[string]string{"link": ""}, h.svc.store.SetLink(r.Context(), s, "")
	}))
}
