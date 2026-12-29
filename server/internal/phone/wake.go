package phone

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// wakeRing is how long someone is rung whose JobShout is closed: the push has
// to arrive, and they have to open it.
const wakeRing = 45 * time.Second

// What a Notice is about.
const (
	noticeCall   = "call"
	noticeMissed = "missed"
	noticeOver   = "over" // answered or refused: nothing to tell
)

// errBrowser is a browser that cannot be rung.
var errBrowser = errors.New("this browser cannot be rung")

// Notice is what a closed JobShout is told about a call.
type Notice struct {
	Kind string    `json:"kind"`
	Call uuid.UUID `json:"call"`
	Name string    `json:"name"`
	AI   bool      `json:"ai,omitempty"`
}

// Waker reaches people whose JobShout is closed.
type Waker interface {
	// Reachable is who of a workspace can be rung that way.
	Reachable(ctx context.Context, org uuid.UUID) (map[uuid.UUID]bool, error)
	Send(ctx context.Context, user uuid.UUID, n Notice, ttl time.Duration)
}

// Wake lets calls ring people whose JobShout is closed. Each Waker given is
// another way to reach them.
func (h *Hub) Wake(w Waker) {
	if h.waker != nil {
		w = wakers{h.waker, w}
	}
	h.waker = w
}

type wakers [2]Waker

func (w wakers) Reachable(ctx context.Context, org uuid.UUID) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	var errs [2]error
	for i, x := range w {
		var who map[uuid.UUID]bool
		who, errs[i] = x.Reachable(ctx, org) // one that fails does not take the other along
		for id, ok := range who {
			out[id] = out[id] || ok
		}
	}
	return out, errors.Join(errs[:]...)
}

func (w wakers) Send(ctx context.Context, user uuid.UUID, n Notice, ttl time.Duration) {
	for _, x := range w {
		x.Send(ctx, user, n, ttl)
	}
}

// canWake reports whether a call to someone may wait for their JobShout.
func (h *Hub) canWake(ctx context.Context, org, user uuid.UUID) bool {
	if h.waker == nil {
		return false
	}
	who, err := h.waker.Reachable(ctx, org)
	if err != nil {
		h.log.Error("phone: who can be woken", zap.Error(err))
	}
	return who[user]
}

func (h *Hub) wake(c *call, kind string, ttl time.Duration) {
	if !c.wakes {
		return
	}
	n := Notice{Kind: kind, Call: c.id, Name: c.in.With.Name, AI: c.in.AI}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		// Send goes on by itself; this only bounds it.
		time.AfterFunc(15*time.Second, cancel)
		h.waker.Send(ctx, c.callee, n, ttl)
	}()
}

// ── the routes ──

func (h *Handler) pushOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.push == nil {
			h.reply(w, nil, ErrNotFound)
			return
		}
		next(w, r)
	}
}

// UseWebPush rings closed browsers. Nil leaves it off.
func (h *Handler) UseWebPush(p *WebPush) {
	if p != nil {
		h.push = p
		h.hub.Wake(p)
	}
}

func (h *Handler) pushKey(w http.ResponseWriter, _ *http.Request) {
	h.reply(w, map[string]string{"key": h.push.public}, nil)
}

func (h *Handler) addBrowser(w http.ResponseWriter, r *http.Request) {
	_, user, err := who(r)
	var b Browser
	if err == nil && json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&b) != nil {
		err = errBrowser
	}
	if err == nil {
		err = h.push.Add(r.Context(), user, b)
	}
	h.reply(w, map[string]bool{"ok": true}, err)
}

func (h *Handler) removeBrowser(w http.ResponseWriter, r *http.Request) {
	_, user, err := who(r)
	var b Browser
	if err == nil && json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&b) != nil {
		err = errBrowser
	}
	if err == nil {
		err = h.push.Remove(r.Context(), user, b.Endpoint)
	}
	h.reply(w, map[string]bool{"ok": true}, err)
}
