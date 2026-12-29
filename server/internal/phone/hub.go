package phone

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// How a call ended, for the two people in it and the history.
const (
	statusEnded    = "ended"
	statusMissed   = "missed"
	statusRejected = "rejected"

	reasonHungUp    = "hung_up"
	reasonNoAnswer  = "no_answer"
	reasonOffline   = "offline"
	reasonBusy      = "busy"
	reasonCancelled = "cancelled"
	reasonDropped   = "dropped"
	// Shown to the person's other tabs only; the call itself goes on.
	reasonElsewhere = "elsewhere"
)

// message is everything said over the socket, either way.
type message struct {
	Type   string    `json:"type"`
	Call   uuid.UUID `json:"call,omitzero"`
	To     uuid.UUID `json:"to,omitzero"`
	With   *Person   `json:"with,omitempty"`
	Status string    `json:"status,omitempty"`
	Reason string    `json:"reason,omitempty"`
	// AI: the AI Receptionist is putting this caller through.
	AI   bool            `json:"ai,omitempty"`
	Data json.RawMessage `json:"data,omitempty"`
	// With accepted and resumed. Keep is for how many seconds a call outlives a
	// lost line, Ticket the way back in for a guest, who cannot ask for one.
	Keep   int    `json:"keep,omitempty"`
	Ticket string `json:"ticket,omitempty"`
	ICE    *ICE   `json:"ice,omitempty"`
}

// line is one open tab.
type line struct {
	org, user uuid.UUID // of a guest: one made up for this line
	guest     *guest
	send      chan []byte
	gone      bool // send is closed; under the hub's lock
}

type call struct {
	id, org        uuid.UUID
	caller, callee uuid.UUID
	from           *line
	to             *line // the tab that answered
	timer          *time.Timer
	answered       *time.Time
	over           bool
	// in is what the person being rung is told, on tabs opened later as well.
	in message
	// wakes: they are also rung where JobShout is closed.
	wakes bool
}

// Hub knows who is signed in and connects calls. Everything a tab may do is
// checked here against its own workspace and its own call.
type Hub struct {
	store Store
	log   *zap.Logger
	ring  time.Duration
	// keep is how long an answered call waits for someone whose line was lost.
	keep time.Duration
	turn *TURN
	stun []string
	// waker reaches people whose JobShout is closed. Nil is nobody.
	waker Waker
	// again makes a ticket with which a guest can come back to their call.
	again func(*line) string

	mu    sync.Mutex
	lines map[uuid.UUID]map[*line]bool // by user
	calls map[uuid.UUID]*call
	busy  map[uuid.UUID]*call // by user
}

// NewHub builds a Hub that lets a phone ring for ring.
func NewHub(store Store, ring time.Duration, log *zap.Logger) *Hub {
	return &Hub{store: store, log: log, ring: ring,
		lines: map[uuid.UUID]map[*line]bool{}, calls: map[uuid.UUID]*call{}, busy: map[uuid.UUID]*call{}}
}

// Keep lets an answered call outlive a lost line for d, for someone changing
// networks. Without it the call ends with the line.
func (h *Hub) Keep(d time.Duration) { h.keep = d }

// UseTURN gives those in a call logins for a TURN server.
func (h *Hub) UseTURN(t *TURN) { h.turn = t }

// UseSTUN tells those in a call where to ask for their own public address.
func (h *Hub) UseSTUN(urls []string) { h.stun = urls }

func (h *Hub) join(l *line) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lines[l.user] == nil {
		h.lines[l.user] = map[*line]bool{}
	}
	h.lines[l.user][l] = true
	// Opened because it was ringing.
	if c := h.busy[l.user]; c != nil && c.wakes && c.to == nil && c.callee == l.user {
		h.tell(l, c.in)
	}
}

// leave is a line that is gone. If it was closed, as by leaving the page, its
// call ends with it, so nobody is left talking to nothing. If it was lost, an
// answered call waits a while for them to come back.
func (h *Hub) leave(l *line, closed bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.drop(l)
	if delete(h.lines[l.user], l); len(h.lines[l.user]) == 0 {
		delete(h.lines, l.user)
	}
	c := h.busy[l.user]
	switch {
	case c == nil:
	case c.to != nil && (c.from == l || c.to == l):
		if closed || h.keep == 0 {
			h.finish(c, statusEnded, reasonDropped)
			return
		}
		time.AfterFunc(h.keep, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if c.from == l || c.to == l { // nobody took its place
				h.finish(c, statusEnded, reasonDropped)
			}
		})
	case c.to == nil && c.from == l:
		h.finish(c, statusMissed, reasonCancelled)
	case c.to == nil && c.callee == l.user && len(h.lines[l.user]) == 0 && !c.wakes:
		h.finish(c, statusMissed, reasonOffline)
	}
}

// drop closes a tab's queue, which closes its socket.
func (h *Hub) drop(l *line) {
	if !l.gone {
		l.gone = true
		close(l.send)
	}
}

func (h *Hub) tell(l *line, m message) {
	if l == nil || l.gone {
		return
	}
	b, _ := json.Marshal(m)
	select {
	case l.send <- b:
	default: // not reading: cut it off rather than wait
		h.drop(l)
	}
}

// connected tells one side of an answered call how to reach the other.
func (h *Hub) connected(kind string, c *call, l *line) {
	m := message{Type: kind, Call: c.id, Keep: int(h.keep.Seconds()), ICE: h.ice(c.from.guest != nil)}
	if h.keep > 0 && l.guest != nil && h.again != nil {
		m.Ticket = h.again(l)
	}
	h.tell(l, m)
}

// resume puts someone's new line in the place of the one they lost.
func (h *Hub) resume(c *call, l *line) {
	place := &c.from
	if c.callee == l.user {
		place = &c.to
	} else if c.caller != l.user {
		return
	}
	if h.keep == 0 || c.to == nil || *place == l {
		return
	}
	old := *place
	*place = l
	h.drop(old)
	h.connected("resumed", c, l)
}

func (h *Hub) online(user uuid.UUID) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.lines[user]) > 0
}

// finish ends a call once: tells everyone in it and writes it down.
func (h *Hub) finish(c *call, status, reason string) {
	if c.over {
		return
	}
	c.over = true
	if c.timer != nil {
		c.timer.Stop()
	}
	delete(h.calls, c.id)
	for _, u := range []uuid.UUID{c.caller, c.callee} {
		if h.busy[u] == c {
			delete(h.busy, u)
		}
	}
	m := message{Type: "ended", Call: c.id, Status: status, Reason: reason}
	h.tell(c.from, m)
	if c.to != nil {
		h.tell(c.to, m)
	} else if reason != reasonBusy { // they never heard of this one
		for l := range h.lines[c.callee] {
			h.tell(l, m)
		}
	}
	if c.to == nil {
		if status == statusMissed {
			h.wake(c, noticeMissed, 24*time.Hour)
		} else {
			h.wake(c, noticeOver, wakeRing)
		}
	}
	at := time.Now()
	h.save("finish", func(ctx context.Context) error { return h.store.Finish(ctx, c.id, status, reason, c.answered, at) })
}

func (h *Hub) save(what string, f func(context.Context) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := f(ctx); err != nil {
			h.log.Error("phone: saving a call", zap.String("step", what), zap.Error(err))
		}
	}()
}

// handle does what a tab asks. Anything not its business is ignored.
func (h *Hub) handle(ctx context.Context, l *line, m message) {
	if m.Type == "call" {
		h.dial(ctx, l, m.To, m.AI)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.calls[m.Call]
	if c == nil || l.gone {
		switch m.Type {
		// Ringing: an app woken for a call that was over by the time it got here.
		case "accept", "ringing":
			h.tell(l, message{Type: "ended", Call: m.Call, Status: statusMissed, Reason: reasonCancelled})
		case "resume":
			h.tell(l, message{Type: "ended", Call: m.Call, Status: statusEnded, Reason: reasonDropped})
		}
		return
	}
	// A tab of the person being rung, while nobody has answered.
	rung := c.to == nil && c.callee == l.user
	inCall := c.from == l || c.to == l
	switch m.Type {
	case "ringing":
		if rung {
			h.tell(c.from, message{Type: "ringing", Call: c.id})
		} else if c.callee == l.user && c.to != l {
			h.tell(l, message{Type: "ended", Call: c.id, Status: statusEnded, Reason: reasonElsewhere})
		}
	case "accept":
		if !rung {
			if c.callee == l.user && c.to != l { // they were quicker elsewhere
				h.tell(l, message{Type: "ended", Call: c.id, Status: statusEnded, Reason: reasonElsewhere})
			}
			return
		}
		c.timer.Stop()
		now := time.Now()
		c.to, c.answered = l, &now
		for other := range h.lines[l.user] {
			if other != l {
				h.tell(other, message{Type: "ended", Call: c.id, Status: statusEnded, Reason: reasonElsewhere})
			}
		}
		h.connected("accepted", c, l)
		h.connected("accepted", c, c.from)
		h.wake(c, noticeOver, wakeRing)
		h.save("answer", func(ctx context.Context) error { return h.store.Answer(ctx, c.id, now) })
	case "resume":
		h.resume(c, l)
	case "reject":
		if rung {
			h.finish(c, statusRejected, "")
		}
	case "hangup":
		switch {
		case !inCall:
		case c.to == nil:
			h.finish(c, statusMissed, reasonCancelled)
		default:
			h.finish(c, statusEnded, reasonHungUp)
		}
	case "signal":
		// Addresses pass only between the two who are talking, and only once
		// the call was accepted: ringing someone does not reveal where they are.
		if inCall && c.to != nil {
			other := c.to
			if c.to == l {
				other = c.from
			}
			h.tell(other, message{Type: "signal", Call: c.id, Data: m.Data})
		}
	}
}

func (h *Hub) dial(ctx context.Context, l *line, to uuid.UUID, fromAI bool) {
	refuse := func(why string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.tell(l, message{Type: "refused", Reason: why})
	}
	if g := l.guest; g != nil {
		h.mu.Lock()
		again := g.rung
		g.rung = true
		h.mu.Unlock()
		if again {
			refuse("you have already been put through")
			return
		}
		to, fromAI = g.to, true
	}
	if to == l.user {
		refuse("you cannot call yourself")
		return
	}
	// Asked again for each call: a role may have been taken away since.
	var me []Person
	var err error
	if l.guest != nil {
		me = []Person{{Name: l.guest.name, Guest: true}}
	} else {
		me, err = h.store.People(ctx, l.org, &l.user)
	}
	var them []Person
	if err == nil {
		them, err = h.store.People(ctx, l.org, &to)
	}
	if err != nil || len(me) == 0 || len(them) == 0 {
		if err != nil {
			h.log.Error("phone: looking up who to call", zap.Error(err))
		}
		refuse("they cannot be called")
		return
	}
	c := &call{id: uuid.New(), org: l.org, caller: l.user, callee: to, from: l}

	h.mu.Lock()
	if h.busy[l.user] != nil || l.gone {
		h.tell(l, message{Type: "refused", Reason: "you are already in a call"})
		h.mu.Unlock()
		return
	}
	h.busy[l.user] = c // holds the caller's place while the call is written down
	h.mu.Unlock()

	wakes := h.canWake(ctx, c.org, to)
	err = h.store.Start(ctx, c.id, c.org, c.caller, c.callee, l.guest, fromAI)

	h.mu.Lock()
	defer h.mu.Unlock()
	if err != nil {
		h.log.Error("phone: starting a call", zap.Error(err))
		delete(h.busy, l.user)
		h.tell(l, message{Type: "refused", Reason: "the call could not be started"})
		return
	}
	if c.over || l.gone { // the tab closed meanwhile
		h.finish(c, statusMissed, reasonCancelled)
		return
	}
	h.calls[c.id] = c
	calling := message{Type: "calling", Call: c.id}
	if l.guest == nil { // a guest is not told who it is
		calling.With = &Person{ID: them[0].ID, Name: them[0].Name}
	}
	h.tell(l, calling)
	switch {
	case h.busy[to] != nil:
		h.finish(c, statusMissed, reasonBusy)
	case len(h.lines[to]) == 0 && !wakes:
		h.finish(c, statusMissed, reasonOffline)
	default:
		h.busy[to] = c
		c.in = message{Type: "incoming", Call: c.id, With: &Person{ID: me[0].ID, Name: me[0].Name, Guest: me[0].Guest}, AI: fromAI}
		c.wakes = wakes
		ring := h.ring
		if len(h.lines[to]) == 0 {
			ring = wakeRing
		}
		h.wake(c, noticeCall, ring)
		c.timer = time.AfterFunc(ring, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if c.to == nil {
				h.finish(c, statusMissed, reasonNoAnswer)
			}
		})
		for other := range h.lines[to] {
			h.tell(other, c.in)
		}
	}
}
