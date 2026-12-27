package phone

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// lose cuts a tab's network: its socket ends without a goodbye.
func (x *tab) lose() { _ = x.ws.UnderlyingConn().Close() }

func (r *rig) talking(a, b *tab, to uuid.UUID) uuid.UUID {
	r.t.Helper()
	a.say(message{Type: "call", To: to})
	id := a.hear("calling").Call
	b.hear("incoming")
	b.say(message{Type: "accept", Call: id})
	return id
}

func TestResume(t *testing.T) {
	r := newRig(t, time.Minute)
	r.h.hub.Keep(time.Minute)
	a, b, x := r.tab(r.a), r.tab(r.b), r.tab(r.alien)
	id := r.talking(a, b, r.b)
	if m := a.hear("accepted"); m.Keep != 60 || m.Ticket != "" || m.ICE != nil {
		t.Errorf("%+v", m)
	}
	b.hear("accepted")
	b.lose()
	r.until(func() bool { return r.count(r.b) == 0 })
	if r.h.Free(r.org, r.b) {
		t.Error("someone coming back to a call is free for another")
	}
	x.say(message{Type: "resume", Call: id})
	b = r.tab(r.b)
	b.say(message{Type: "resume", Call: id})
	b.hear("resumed")
	a.say(message{Type: "signal", Call: id, Data: json.RawMessage(`1`)})
	b.hear("signal")
	x.silent()
	// The new line may be there before the server notices the old one is gone.
	b2 := r.tab(r.b)
	b2.say(message{Type: "resume", Call: id})
	b2.hear("resumed")
	r.until(func() bool { return r.count(r.b) == 1 })
	b2.say(message{Type: "signal", Call: id, Data: json.RawMessage(`2`)})
	a.hear("signal")
	a.say(message{Type: "hangup", Call: id})
	b2.hear("ended")
	r.saved(id, saved{statusEnded, reasonHungUp})
	b2.say(message{Type: "resume", Call: id})
	if e := b2.hear("ended"); e.Reason != reasonDropped {
		t.Errorf("%+v", e)
	}
}

func TestLostOrClosed(t *testing.T) {
	for name, tc := range map[string]struct {
		keep  time.Duration
		leave func(*tab)
	}{
		"never comes back": {50 * time.Millisecond, (*tab).lose},
		"off":              {0, (*tab).lose},
		"left the page": {time.Hour, func(x *tab) {
			_ = x.ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, ""))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, time.Minute)
			r.h.hub.Keep(tc.keep)
			a, b := r.tab(r.a), r.tab(r.b)
			id := r.talking(a, b, r.b)
			a.hear("accepted")
			tc.leave(b)
			if e := a.hear("ended"); e.Reason != reasonDropped {
				t.Errorf("%+v", e)
			}
			r.saved(id, saved{statusEnded, reasonDropped})
		})
	}
}

// A guest has no login: the call itself gives them the way back, once each.
func TestGuestResumes(t *testing.T) {
	r := newRig(t, time.Minute)
	r.h.hub.Keep(time.Minute)
	b := r.tab(r.b)
	open := func(ticket string) *tab {
		t.Helper()
		ws, _, err := r.connect(ticket)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.Close() })
		return &tab{t, ws}
	}
	g := open(r.h.GuestTicket(r.org, uuid.New(), r.b, "Gail"))
	id := r.talking(g, b, uuid.Nil)
	back := g.hear("accepted").Ticket
	if b.hear("accepted").Ticket != "" {
		t.Error("someone signed in was given a guest's ticket")
	}
	g.lose()
	g = open(back)
	g.say(message{Type: "resume", Call: id})
	next := g.hear("resumed").Ticket
	if _, _, err := r.connect(back); err == nil {
		t.Error("a ticket worked twice")
	}
	g.say(message{Type: "signal", Call: id, Data: json.RawMessage(`1`)})
	b.hear("signal")
	b.say(message{Type: "hangup", Call: id})
	g.hear("ended")
	r.saved(id, saved{statusEnded, reasonHungUp})
	g = open(next)
	g.say(message{Type: "call"})
	g.hear("refused")
}

func TestTURN(t *testing.T) {
	secret := strings.Repeat("s", minTURNSecret)
	set := func(on, urls, secret, guests string) {
		t.Setenv("PHONE_TURN_ENABLED", on)
		t.Setenv("PHONE_TURN_URLS", urls)
		t.Setenv("PHONE_TURN_SECRET", secret)
		t.Setenv("PHONE_TURN_RELAY_GUESTS", guests)
	}
	set("", "turn:x", secret, "")
	if got, err := LoadTURN(); got != nil || err != nil {
		t.Errorf("on without being asked: %v %v", got, err)
	}
	for _, bad := range [][2]string{{"", secret}, {"turn:x", "short"}, {"http://x", secret}} {
		set("true", bad[0], bad[1], "")
		if got, err := LoadTURN(); got != nil || err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	set("true", "turn:x:3478?transport=udp, turns:x:5349", secret, "true")
	turn, err := LoadTURN()
	if err != nil {
		t.Fatal(err)
	}

	r := newRig(t, time.Minute)
	r.h.hub.UseTURN(turn)
	a, b := r.tab(r.a), r.tab(r.b)
	id := r.talking(a, b, r.b)
	one, two := a.hear("accepted").ICE, b.hear("accepted").ICE
	if one.Relay || len(one.Servers) != 1 || len(one.Servers[0].URLs) != 2 {
		t.Fatalf("%+v", one)
	}
	s := one.Servers[0]
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write([]byte(s.Username))
	if s.Credential != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
		t.Error("the TURN server would refuse this login")
	}
	until, _, _ := strings.Cut(s.Username, ":")
	if n, _ := strconv.ParseInt(until, 10, 64); time.Until(time.Unix(n, 0)) > turnTTL || n < time.Now().Unix() {
		t.Errorf("works until %s", until)
	}
	if s.Username == two.Servers[0].Username {
		t.Error("both sides share a login")
	}
	a.say(message{Type: "hangup", Call: id})
	b.hear("ended")

	ws, _, err := r.connect(r.h.GuestTicket(r.org, uuid.New(), r.b, "Gail"))
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	g := &tab{t, ws}
	r.talking(g, b, uuid.Nil)
	if !g.hear("accepted").ICE.Relay || !b.hear("accepted").ICE.Relay {
		t.Error("a guest's call may go direct")
	}
}
