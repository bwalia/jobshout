package phone

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/middleware"
)

const (
	ticketTTL = 30 * time.Second
	// A guest's way back into their call. It opens nothing once that is over.
	backTTL = 4 * time.Hour
	// A tab that has not answered a ping for this long is gone.
	silence   = 45 * time.Second
	pingEvery = 15 * time.Second
	// Room for a WebRTC offer, which is a few kilobytes.
	maxMessage = 32 << 10
)

type ticket struct {
	org, user uuid.UUID
	guest     *guest
	until     time.Time
}

// Handler serves the phone. Off, it answers 404 as if it did not exist.
type Handler struct {
	on    bool
	store Store
	hub   *Hub
	push  *WebPush
	apps  *Apps
	log   *zap.Logger

	mu      sync.Mutex
	tickets map[string]ticket
}

// NewHandler builds the handler.
func NewHandler(on bool, store Store, hub *Hub, log *zap.Logger) *Handler {
	h := &Handler{on: on, store: store, hub: hub, log: log, tickets: map[string]ticket{}}
	hub.again = func(l *line) string {
		return h.issue(ticket{org: l.org, user: l.user, guest: l.guest}, backTTL)
	}
	return h
}

// Routes mounts the signed-in routes, behind the permission main passes in.
func (h *Handler) Routes(r chi.Router) {
	r.Use(h.onOnly)
	r.Post("/ticket", h.newTicket)
	r.Get("/people", h.people)
	r.Get("/calls", h.calls)
	r.Post("/calls/{id}/ai", h.toAI)
	r.Get("/push", h.pushOnly(h.pushKey))
	r.Post("/push", h.pushOnly(h.addBrowser))
	r.Delete("/push", h.pushOnly(h.removeBrowser))
	r.Get("/app", h.appsOnly(h.app))
	r.Put("/devices/{deviceID}", h.appsOnly(h.addDevice))
	r.Delete("/devices/{deviceID}", h.appsOnly(h.removeDevice))
}

func (h *Handler) onOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.on {
			h.reply(w, nil, ErrNotFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) reply(w http.ResponseWriter, v any, err error) {
	status := http.StatusOK
	if err != nil {
		status, v = http.StatusInternalServerError, map[string]string{"error": "something went wrong"}
		if errors.Is(err, ErrNotFound) {
			status, v = http.StatusNotFound, map[string]string{"error": "not found"}
		} else if errors.Is(err, errBrowser) || errors.Is(err, errVoIPToken) {
			status, v = http.StatusBadRequest, map[string]string{"error": err.Error()}
		} else {
			h.log.Error("phone: request failed", zap.Error(err))
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func who(r *http.Request) (org, user uuid.UUID, err error) {
	if org, err = uuid.Parse(middleware.GetOrgID(r.Context())); err == nil {
		user, err = uuid.Parse(middleware.GetUserID(r.Context()))
	}
	if err != nil {
		err = ErrNotFound
	}
	return org, user, err
}

// newTicket lets this browser open one socket: it cannot send its login with
// one, and a login must not go in a URL.
func (h *Handler) newTicket(w http.ResponseWriter, r *http.Request) {
	org, user, err := who(r)
	if err != nil {
		h.reply(w, nil, err)
		return
	}
	h.reply(w, map[string]string{"ticket": h.issue(ticket{org: org, user: user}, ticketTTL)}, nil)
}

func (h *Handler) issue(t ticket, ttl time.Duration) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	key, now := base64.RawURLEncoding.EncodeToString(b), time.Now()
	h.mu.Lock()
	for k, old := range h.tickets {
		if now.After(old.until) {
			delete(h.tickets, k)
		}
	}
	t.until = now.Add(ttl)
	h.tickets[key] = t
	h.mu.Unlock()
	return key
}

func (h *Handler) redeem(key string) (ticket, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.tickets[key]
	delete(h.tickets, key)
	return t, ok && time.Now().Before(t.until)
}

func (h *Handler) people(w http.ResponseWriter, r *http.Request) {
	org, user, err := who(r)
	if err != nil {
		h.reply(w, nil, err)
		return
	}
	all, err := h.store.People(r.Context(), org, nil)
	var reach map[uuid.UUID]bool
	if err == nil && h.hub.waker != nil {
		reach, err = h.hub.waker.Reachable(r.Context(), org)
	}
	list := []Person{}
	for _, p := range all {
		p.Online, p.Me, p.Reachable = h.hub.online(p.ID), p.ID == user, reach[p.ID]
		list = append(list, p)
	}
	h.reply(w, list, err)
}

func (h *Handler) calls(w http.ResponseWriter, r *http.Request) {
	org, user, err := who(r)
	if err != nil {
		h.reply(w, nil, err)
		return
	}
	list, err := h.store.History(r.Context(), org, user)
	h.reply(w, list, err)
}

func (h *Handler) toAI(w http.ResponseWriter, r *http.Request) {
	org, user, err := who(r)
	id, idErr := uuid.Parse(chi.URLParam(r, "id"))
	if err == nil && idErr != nil {
		err = ErrNotFound
	}
	if err == nil {
		err = h.store.ToAI(r.Context(), org, user, id)
	}
	h.reply(w, map[string]bool{"ok": true}, err)
}

// Any origin may connect: what lets a page in is the ticket, not a cookie.
var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

// Socket is a tab's line, opened with a ticket. It stays outside the login.
func (h *Handler) Socket(w http.ResponseWriter, r *http.Request) {
	if !h.on {
		h.reply(w, nil, ErrNotFound)
		return
	}
	t, ok := h.redeem(r.URL.Query().Get("ticket"))
	if !ok {
		http.Error(w, "invalid or expired ticket", http.StatusUnauthorized)
		return
	}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // Upgrade has answered
	}
	// Not the request's context: that ends after 30 seconds.
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	l := &line{org: t.org, user: t.user, guest: t.guest, send: make(chan []byte, 128)}
	h.hub.join(l)
	closed := false
	defer func() { h.hub.leave(l, closed) }()
	go h.write(ctx, ws, l)

	ws.SetReadLimit(maxMessage)
	alive := func(string) error { return ws.SetReadDeadline(time.Now().Add(silence)) }
	_ = alive("")
	ws.SetPongHandler(alive)
	for {
		_, raw, err := ws.ReadMessage()
		if err != nil {
			// A page that is left or closed says so. A lost network does not.
			closed = websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseNoStatusReceived)
			return
		}
		var m message
		if json.Unmarshal(raw, &m) == nil {
			h.hub.handle(ctx, l, m)
		}
	}
}

// write sends what the hub queues, and closes the line of someone who may no
// longer use the phone.
func (h *Handler) write(ctx context.Context, ws *websocket.Conn, l *line) {
	defer ws.Close()
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		kind, data := websocket.TextMessage, []byte(nil)
		select {
		case <-ctx.Done():
			return
		case b, open := <-l.send:
			if !open {
				return
			}
			data = b
		case <-ping.C:
			if !h.may(ctx, l) {
				return
			}
			kind = websocket.PingMessage
		}
		_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if ws.WriteMessage(kind, data) != nil {
			return
		}
	}
}
