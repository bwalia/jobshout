package phone

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/middleware"
)

type saved struct{ status, reason string }

// memory is a Store with two workspaces.
type memory struct {
	Store
	mu    sync.Mutex
	orgs  map[uuid.UUID]uuid.UUID // user to org
	calls map[uuid.UUID]saved
}

func (s *memory) People(_ context.Context, org uuid.UUID, only *uuid.UUID) ([]Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Person
	for u, o := range s.orgs {
		if o == org && (only == nil || *only == u) {
			out = append(out, Person{ID: u, Name: u.String()[:4]})
		}
	}
	return out, nil
}
func (s *memory) Start(_ context.Context, id, _, _, _ uuid.UUID, _ *guest, _ bool) error {
	s.set(id, saved{"ringing", ""})
	return nil
}
func (s *memory) Answer(_ context.Context, id uuid.UUID, _ time.Time) error { return nil }
func (s *memory) Finish(_ context.Context, id uuid.UUID, status, reason string, _ *time.Time, _ time.Time) error {
	s.set(id, saved{status, reason})
	return nil
}
func (s *memory) set(id uuid.UUID, v saved) { s.mu.Lock(); s.calls[id] = v; s.mu.Unlock() }

type rig struct {
	t     *testing.T
	store *memory
	h     *Handler
	srv   *httptest.Server
	org   uuid.UUID
	a, b  uuid.UUID
	alien uuid.UUID // another workspace
}

func newRig(t *testing.T, ring time.Duration) *rig {
	r := &rig{t: t, org: uuid.New(), a: uuid.New(), b: uuid.New(), alien: uuid.New()}
	r.store = &memory{calls: map[uuid.UUID]saved{}, orgs: map[uuid.UUID]uuid.UUID{r.a: r.org, r.b: r.org, r.alien: uuid.New()}}
	r.h = NewHandler(true, r.store, NewHub(r.store, ring, zap.NewNop()), zap.NewNop())
	mux := chi.NewRouter()
	mux.Get("/phone-line", r.h.Socket)
	mux.Route("/phone", func(c chi.Router) {
		c.Use(func(next http.Handler) http.Handler { // the login, as a header
			return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				u := uuid.MustParse(q.Header.Get("User"))
				ctx := context.WithValue(q.Context(), middleware.ContextKeyUserID, u.String())
				next.ServeHTTP(w, q.WithContext(context.WithValue(ctx, middleware.ContextKeyOrgID, r.store.orgs[u].String())))
			})
		})
		r.h.Routes(c)
	})
	r.srv = httptest.NewServer(mux)
	t.Cleanup(r.srv.Close)
	return r
}

func (r *rig) ticket(u uuid.UUID) string {
	r.t.Helper()
	q, _ := http.NewRequest(http.MethodPost, r.srv.URL+"/phone/ticket", nil)
	q.Header.Set("User", u.String())
	res, err := http.DefaultClient.Do(q)
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	var out struct{ Ticket string }
	_ = json.NewDecoder(res.Body).Decode(&out)
	return out.Ticket
}

func (r *rig) connect(ticket string) (*websocket.Conn, *http.Response, error) {
	return websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(r.srv.URL, "http")+"/phone-line?ticket="+ticket, nil)
}

type tab struct {
	t  *testing.T
	ws *websocket.Conn
}

func (r *rig) tab(u uuid.UUID) *tab {
	r.t.Helper()
	before := r.count(u)
	ws, _, err := r.connect(r.ticket(u))
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { ws.Close() })
	r.until(func() bool { return r.count(u) > before })
	return &tab{r.t, ws}
}

func (r *rig) count(u uuid.UUID) int {
	r.h.hub.mu.Lock()
	defer r.h.hub.mu.Unlock()
	return len(r.h.hub.lines[u])
}

func (r *rig) until(ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	r.t.Fatal("did not happen in time")
}

func (r *rig) saved(id uuid.UUID, want saved) {
	r.t.Helper()
	r.until(func() bool { r.store.mu.Lock(); defer r.store.mu.Unlock(); return r.store.calls[id] == want })
	r.until(func() bool {
		r.h.hub.mu.Lock()
		defer r.h.hub.mu.Unlock()
		return len(r.h.hub.calls) == 0 && len(r.h.hub.busy) == 0
	})
}

func (x *tab) say(m message) {
	if err := x.ws.WriteJSON(m); err != nil {
		x.t.Fatal(err)
	}
}

func (x *tab) hear(kind string) message {
	x.t.Helper()
	_ = x.ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	var m message
	if err := x.ws.ReadJSON(&m); err != nil {
		x.t.Fatalf("waiting for %q: %v", kind, err)
	}
	if m.Type != kind {
		x.t.Fatalf("heard %+v; want %q", m, kind)
	}
	return m
}

func (x *tab) silent() {
	x.t.Helper()
	_ = x.ws.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	if _, b, err := x.ws.ReadMessage(); err == nil {
		x.t.Fatalf("heard %s; want nothing", b)
	}
}

func TestCall_answeredAndHungUp(t *testing.T) {
	r := newRig(t, time.Minute)
	a, b, b2 := r.tab(r.a), r.tab(r.b), r.tab(r.b)
	free := func(org, u uuid.UUID, want bool) {
		t.Helper()
		if got := r.h.Free(org, u); got != want {
			t.Errorf("free: %v", got)
		}
	}
	free(r.org, r.b, true)
	free(uuid.New(), r.b, false)
	free(r.org, uuid.New(), false)
	a.say(message{Type: "call", To: r.b, AI: true})
	id := a.hear("calling").Call
	free(r.org, r.b, false)
	if in := b.hear("incoming"); in.Call != id || in.With.ID != r.a || !in.AI {
		t.Fatalf("%+v", in)
	}
	b2.hear("incoming")
	b.say(message{Type: "ringing", Call: id})
	a.hear("ringing")
	// Nothing about where someone is passes before they accept.
	a.say(message{Type: "signal", Call: id, Data: json.RawMessage(`{"early":1}`)})
	a.say(message{Type: "call", To: r.b}) // its answer shows the last one was read
	a.hear("refused")
	b.say(message{Type: "accept", Call: id})
	b.hear("accepted")
	a.hear("accepted")
	if e := b2.hear("ended"); e.Reason != reasonElsewhere {
		t.Fatalf("%+v", e)
	}
	// The tab that did not answer has no part in it.
	b2.say(message{Type: "signal", Call: id, Data: json.RawMessage(`{"wrong":1}`)})
	b2.say(message{Type: "hangup", Call: id})
	b2.say(message{Type: "accept", Call: id})
	b.say(message{Type: "signal", Call: id, Data: json.RawMessage(`{"x":1}`)})
	if s := a.hear("signal"); string(s.Data) != `{"x":1}` {
		t.Fatalf("%s", s.Data)
	}
	a.say(message{Type: "hangup", Call: id})
	if e := b.hear("ended"); e.Status != statusEnded {
		t.Fatalf("%+v", e)
	}
	a.hear("ended")
	r.saved(id, saved{statusEnded, reasonHungUp})
}

func TestCall_notAnswered(t *testing.T) {
	for name, tc := range map[string]struct {
		do   func(r *rig, id uuid.UUID, a, b *tab)
		want saved
	}{
		"rejected":    {func(_ *rig, id uuid.UUID, _, b *tab) { b.say(message{Type: "reject", Call: id}) }, saved{statusRejected, ""}},
		"cancelled":   {func(_ *rig, id uuid.UUID, a, _ *tab) { a.say(message{Type: "hangup", Call: id}) }, saved{statusMissed, reasonCancelled}},
		"rang out":    {func(*rig, uuid.UUID, *tab, *tab) {}, saved{statusMissed, reasonNoAnswer}},
		"caller gone": {func(_ *rig, _ uuid.UUID, a, _ *tab) { a.ws.Close() }, saved{statusMissed, reasonCancelled}},
		"callee gone": {func(_ *rig, _ uuid.UUID, _, b *tab) { b.ws.Close() }, saved{statusMissed, reasonOffline}},
		"tab refreshed": {func(_ *rig, id uuid.UUID, a, b *tab) {
			b.say(message{Type: "accept", Call: id})
			a.hear("accepted")
			b.ws.Close()
		}, saved{statusEnded, reasonDropped}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, 300*time.Millisecond)
			a, b := r.tab(r.a), r.tab(r.b)
			a.say(message{Type: "call", To: r.b})
			id := a.hear("calling").Call
			b.hear("incoming")
			tc.do(r, id, a, b)
			r.saved(id, tc.want)
		})
	}
}

func TestCall_offlineAndBusy(t *testing.T) {
	r := newRig(t, time.Minute)
	c := uuid.New()
	r.store.orgs[c] = r.org
	a, third := r.tab(r.a), r.tab(c)
	a.say(message{Type: "call", To: r.b})
	a.hear("calling")
	if e := a.hear("ended"); e.Reason != reasonOffline || e.Status != statusMissed {
		t.Fatalf("%+v", e)
	}
	b := r.tab(r.b)
	a.say(message{Type: "call", To: r.b})
	a.hear("calling")
	b.hear("incoming")
	third.say(message{Type: "call", To: r.b})
	third.hear("calling")
	if e := third.hear("ended"); e.Reason != reasonBusy {
		t.Fatalf("%+v", e)
	}
	a.say(message{Type: "call", To: c})
	a.hear("refused")
	b.silent() // the ringing goes on undisturbed
}

func TestOtherWorkspace(t *testing.T) {
	r := newRig(t, time.Minute)
	a, b, x := r.tab(r.a), r.tab(r.b), r.tab(r.alien)
	x.say(message{Type: "call", To: r.b})
	x.hear("refused")
	a.say(message{Type: "call", To: r.b})
	id := a.hear("calling").Call
	b.hear("incoming")
	for _, k := range []string{"ringing", "accept", "reject", "hangup", "signal"} {
		x.say(message{Type: k, Call: id, Data: json.RawMessage(`1`)})
	}
	time.Sleep(50 * time.Millisecond)
	b.say(message{Type: "accept", Call: id})
	a.hear("accepted")
}

func TestRoleTakenAway(t *testing.T) {
	r := newRig(t, time.Minute)
	a := r.tab(r.a)
	r.store.mu.Lock()
	delete(r.store.orgs, r.b)
	r.store.mu.Unlock()
	a.say(message{Type: "call", To: r.b})
	a.hear("refused")
}

func TestTicket_onceAndNotForever(t *testing.T) {
	r := newRig(t, time.Minute)
	key := r.ticket(r.a)
	ws, _, err := r.connect(key)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	old := r.ticket(r.a)
	r.h.mu.Lock()
	r.h.tickets[old] = ticket{org: r.org, user: r.a, until: time.Now().Add(-time.Second)}
	r.h.mu.Unlock()
	for _, bad := range []string{key, old, "", "guess"} {
		if _, res, err := r.connect(bad); err == nil || res.StatusCode != http.StatusUnauthorized {
			t.Errorf("ticket %q was let in", bad)
		}
	}
}

func TestOff(t *testing.T) {
	r := newRig(t, time.Minute)
	r.h.on = false
	if _, res, err := r.connect("x"); err == nil || res.StatusCode != http.StatusNotFound {
		t.Error("the line is open while the phone is off")
	}
	if r.ticket(r.a) != "" {
		t.Error("a ticket was given while the phone is off")
	}
}

// A customer rings whoever the AI chose, whatever they ask for, and only once.
func TestGuest(t *testing.T) {
	r := newRig(t, time.Minute)
	a, b := r.tab(r.a), r.tab(r.b)
	open := func(org, to uuid.UUID) *tab {
		ws, _, err := r.connect(r.h.GuestTicket(org, uuid.New(), to, "Gail"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.Close() })
		return &tab{t, ws}
	}
	g := open(r.org, r.b)
	g.say(message{Type: "call", To: r.a})
	c := g.hear("calling")
	if c.With != nil {
		t.Errorf("a guest was told who it is: %+v", c.With)
	}
	in := b.hear("incoming")
	if in.With.Name != "Gail" || !in.With.Guest || in.With.ID != uuid.Nil || !in.AI {
		t.Errorf("%+v %+v", in, in.With)
	}
	a.silent()
	b.say(message{Type: "accept", Call: c.Call})
	b.hear("accepted")
	g.hear("accepted")
	b.say(message{Type: "hangup", Call: c.Call})
	g.hear("ended")
	r.saved(c.Call, saved{statusEnded, reasonHungUp})
	g.say(message{Type: "call", To: r.b})
	g.hear("refused")
	x := open(r.org, r.alien)
	x.say(message{Type: "call"})
	x.hear("refused")
}

func TestGuestLineLastsAsLongAsItsCall(t *testing.T) {
	r := newRig(t, time.Minute)
	l := &line{org: r.org, user: uuid.New(), guest: &guest{}}
	if r.h.may(context.Background(), l) {
		t.Error("an idle guest keeps a line")
	}
	r.h.hub.busy[l.user] = &call{}
	if !r.h.may(context.Background(), l) {
		t.Error("cut off during the call")
	}
}
