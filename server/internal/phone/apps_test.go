package phone

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/push"
)

type brokenWaker struct{ waker }

func (brokenWaker) Reachable(context.Context, uuid.UUID) (map[uuid.UUID]bool, error) {
	return nil, errors.New("down")
}

func TestWake_twoWays(t *testing.T) {
	r := newRig(t, time.Minute)
	browser := waker{map[uuid.UUID]bool{r.a: true}, make(chan Notice, 9)}
	app := waker{map[uuid.UUID]bool{r.b: true}, make(chan Notice, 9)}
	r.h.hub.Wake(browser)
	r.h.hub.Wake(app)
	r.h.hub.Wake(brokenWaker{waker{nil, make(chan Notice, 9)}}) // and one that fails
	if !r.h.Free(r.org, r.a) || !r.h.Free(r.org, r.b) || r.h.Free(r.org, r.alien) {
		t.Error("who can be rung is wrong")
	}
	a := r.tab(r.a)
	a.say(message{Type: "call", To: r.b})
	id := a.hear("calling").Call
	for _, w := range []waker{browser, app} {
		if n := w.next(t, noticeCall); n.Call != id {
			t.Errorf("%+v", n)
		}
	}
}

// A phone that was woken asks about its call as soon as it has a line.
func TestWokenTooLate(t *testing.T) {
	r := newRig(t, time.Minute)
	w := waker{map[uuid.UUID]bool{r.b: true}, make(chan Notice, 9)}
	r.h.hub.Wake(w)
	a := r.tab(r.a)
	a.say(message{Type: "call", To: r.b})
	id := a.hear("calling").Call
	a.say(message{Type: "hangup", Call: id})
	a.hear("ended")
	late := r.tab(r.b)
	late.say(message{Type: "ringing", Call: id})
	if e := late.hear("ended"); e.Call != id || e.Status != statusMissed {
		t.Errorf("the caller gave up: %+v", e)
	}

	a.say(message{Type: "call", To: r.b})
	id = a.hear("calling").Call
	late.hear("incoming")
	late.say(message{Type: "accept", Call: id})
	late.hear("accepted")
	other := r.tab(r.b)
	for _, ask := range []string{"ringing", "accept"} {
		other.say(message{Type: ask, Call: id})
		if e := other.hear("ended"); e.Reason != reasonElsewhere {
			t.Errorf("%s, answered on another phone: %+v", ask, e)
		}
	}
	// Neither ends the call, nor does a stranger asking learn of it.
	x := r.tab(r.alien)
	x.say(message{Type: "ringing", Call: id})
	x.silent()
	late.say(message{Type: "ringing", Call: id})
	late.silent()
	a.hear("accepted")
	a.silent()
}

func TestSTUN(t *testing.T) {
	for raw, want := range map[string]int{"": 0, " stun:a.example:3478 , stuns:b.example:5349,": 2, "turn:a.example": -1} {
		t.Setenv("PHONE_STUN_URLS", raw)
		if urls, err := LoadSTUN(); (err != nil) != (want < 0) || (want >= 0 && len(urls) != want) {
			t.Errorf("%q: %v %v", raw, urls, err)
		}
	}
	h := NewHub(nil, time.Minute, zap.NewNop())
	if h.ice(false) != nil {
		t.Error("servers out of nowhere")
	}
	h.UseSTUN([]string{"stun:a.example:3478"})
	if b, _ := json.Marshal(h.ice(true)); string(b) != `{"servers":[{"urls":["stun:a.example:3478"]}]}` {
		t.Errorf("%s", b)
	}
	h.UseTURN(&TURN{urls: []string{"turn:b.example"}, secret: strings.Repeat("x", 32), relayGuests: true})
	if i := h.ice(false); len(i.Servers) != 2 || i.Servers[1].Credential == "" || i.Relay {
		t.Errorf("%+v", i)
	}
	if i := h.ice(true); len(i.Servers) != 1 || !i.Relay || i.Servers[0].Username == "" {
		t.Errorf("a customer's call goes through the relay only: %+v", i)
	}
}

func TestAppsOff(t *testing.T) {
	t.Setenv("PHONE_APPS_ENABLED", "")
	if LoadApps(nil, zap.NewNop()) != nil {
		t.Error("on without being asked")
	}
	r := newRig(t, time.Minute)
	r.h.UseApps(nil)
	for _, x := range [][2]string{{"GET", "/phone/app"}, {"PUT", "/phone/devices/" + uuid.NewString()}, {"DELETE", "/phone/devices/" + uuid.NewString()}} {
		q, _ := http.NewRequest(x[0], r.srv.URL+x[1], strings.NewReader(`{}`))
		q.Header.Set("User", r.a.String())
		res, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("%v: %d", x, res.StatusCode)
		}
	}
}

type fakeAPNs struct {
	in   chan push.APNsPush
	gone string
}

func (f *fakeAPNs) Push(_ context.Context, p push.APNsPush) error {
	gone := p.Token == f.gone
	f.in <- p
	if gone {
		return push.ErrUnregistered
	}
	return nil
}

type fcmSent struct {
	token string
	m     push.Message
}
type fakeFCM chan fcmSent

func (f fakeFCM) Send(_ context.Context, token string, m push.Message) error {
	f <- fcmSent{token, m}
	return nil
}

func TestApps(t *testing.T) {
	ctx := context.Background()
	pool, org, a, b := testDB(t)
	apns, fcm := &fakeAPNs{in: make(chan push.APNsPush, 9)}, make(fakeFCM, 9)
	p := &Apps{pool: pool, apns: apns, fcm: fcm, log: zap.NewNop()}
	device := func(user uuid.UUID, platform, provider, token string) uuid.UUID {
		id := uuid.New()
		if _, err := pool.Exec(ctx, `INSERT INTO devices (id, user_id, platform, push_provider, push_token, push_environment)
			VALUES ($1, $2, $3, $4, NULLIF($5, ''), 'sandbox')`, id, user, platform, provider, token); err != nil {
			t.Fatal(err)
		}
		return id
	}
	reach := func(p *Apps, want ...uuid.UUID) {
		t.Helper()
		who, err := p.Reachable(ctx, org)
		if err != nil || len(who) != len(want) {
			t.Errorf("%v %v; want %v", who, err, want)
		}
		for _, u := range want {
			if !who[u] {
				t.Errorf("%s is missing", u)
			}
		}
	}
	voip := strings.Repeat("ab", 32)
	iphone, android := device(a, "ios", "apns", "alert-token"), device(b, "android", "fcm", "fcm-token")
	reach(p) // having the app is not enough: older ones cannot ring
	for _, x := range []struct {
		user, device uuid.UUID
		token        string
		want         error
	}{
		{b, iphone, voip, ErrNotFound}, // not theirs
		{a, iphone, "", ErrNotFound},   // an iPhone needs a token of its own
		{a, iphone, "../x", errVoIPToken},
		{a, iphone, strings.ToUpper(voip), nil},
		{b, android, "", nil},
	} {
		if err := p.Add(ctx, x.user, x.device, x.token, true); !errors.Is(err, x.want) {
			t.Errorf("%+v: %v", x, err)
		}
	}
	reach(p, a, b)
	reach(&Apps{pool: pool, fcm: fcm}, b) // no key for iPhones: nobody waits for one to ring
	reach(&Apps{pool: pool})

	n := Notice{Kind: noticeCall, Call: uuid.New(), Name: "Gäil", AI: true}
	p.Send(ctx, a, n, wakeRing)
	got := <-apns.in
	body, _ := json.Marshal(got.Payload)
	if !got.VoIP || !got.Sandbox || got.Token != voip || got.TTL != 0 ||
		string(body) != `{"ai":true,"call":"`+n.Call.String()+`","kind":"phone_call","name":"Gäil"}` {
		t.Errorf("%+v %s", got, body)
	}
	p.Send(ctx, b, n, wakeRing)
	if g := <-fcm; g.token != "fcm-token" || g.m.TTL != wakeRing || g.m.Data["kind"] != appCall || g.m.Data["call"] != n.Call.String() || g.m.Data["ai"] != "true" {
		t.Errorf("%+v", g)
	}
	n.Kind = noticeMissed
	p.Send(ctx, a, n, time.Hour)
	if got := <-apns.in; got.VoIP || got.Token != "alert-token" || got.TTL != time.Hour {
		t.Errorf("a missed call must be a notification, never a wake-up: %+v", got)
	}
	n.Kind = noticeOver
	p.Send(ctx, a, n, wakeRing)
	p.Send(ctx, b, n, wakeRing)
	if g := <-fcm; g.m.Data["kind"] != appOver {
		t.Errorf("%+v", g)
	}
	select {
	case got := <-apns.in:
		t.Errorf("an iPhone was pushed that a call is over: %+v", got)
	case <-time.After(50 * time.Millisecond):
	}

	// The same phone signs in again, as someone else: it rings for them only.
	again := device(b, "ios", "apns", "")
	if err := p.Add(ctx, b, again, voip, true); err != nil {
		t.Fatal(err)
	}
	reach(p, b)
	// Signing out removes the device, and its ringing.
	if _, err := pool.Exec(ctx, `DELETE FROM devices WHERE id = $1`, android); err != nil {
		t.Fatal(err)
	}
	reach(p, b)
	_ = p.Remove(ctx, a, again) // not hers
	reach(p, b)
	// Uninstalled.
	apns.gone = voip
	n.Kind = noticeCall
	p.Send(ctx, b, n, wakeRing)
	<-apns.in
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if who, _ := p.Reachable(ctx, org); len(who) == 0 {
			break
		}
	}
	reach(p)
	if err := p.Add(ctx, b, again, voip, false); err != nil {
		t.Fatal(err)
	}
	reach(p, b)
	if err := p.Remove(ctx, b, again); err != nil {
		t.Fatal(err)
	}
	reach(p)
}
