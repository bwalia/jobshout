package receptionist

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestGuestLimits(t *testing.T) {
	var g guests
	biz, now := uuid.New(), time.Now()
	for i := range guestsHourly {
		if err := g.begin(biz, now); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if g.begin(biz, now.Add(time.Minute)) != errBusy {
		t.Error("no hourly limit")
	}
	if g.begin(uuid.New(), now) != nil || g.begin(biz, now.Add(61*time.Minute)) != nil {
		t.Error("limited another business, or for ever")
	}
	leave, _ := g.enter(biz)
	if _, err := g.enter(biz); err != nil {
		t.Fatal(err)
	}
	if _, err := g.enter(biz); err != errBusy {
		t.Error("no limit on live calls")
	}
	if g.begin(biz, now.Add(3*time.Hour)) != errBusy {
		t.Error("gave a ticket with every place taken")
	}
	leave()
	if _, err := g.enter(biz); err != nil {
		t.Error("the place was not given back")
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{" Gail\n\tO'Neil ": "Gail O'Neil", "\u202egnirts\x00": "gnirts", " \n": "", "ज़ारा": "ज़ारा"} {
		if got := cleanName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestLink(t *testing.T) {
	g := newRig(t)
	voiced := g.svc.cfg
	voiced.VoiceURL, voiced.VoicePassword = "http://127.0.0.1:1", "pw"
	g.svc.cfg = voiced
	ours, theirs := g.org(), g.org()
	admin, viewer, alien := g.user(ours, "admin"), g.user(ours, "viewer"), g.user(theirs, "admin")
	b := &Business{OrgID: ours, Name: "Moss Lane", Enabled: true}
	if w := g.call(&admin, "", "POST", "/receptionist/businesses", b); w.Code >= 300 {
		t.Fatal(w.Body)
	} else {
		_ = json.Unmarshal(w.Body.Bytes(), b)
	}
	at := "/receptionist/businesses/" + b.ID.String()
	code := func(who *identity, method, path string, body any, want int) string {
		t.Helper()
		w := g.call(who, "", method, path, body)
		if w.Code != want {
			t.Errorf("%s %s: %d %s; want %d", method, path, w.Code, w.Body, want)
		}
		var out struct{ Link, Name, Ticket string }
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out.Link + out.Name + out.Ticket
	}
	code(&admin, "POST", at+"/link", nil, 404) // the phone is off
	g.svc.UsePhone(fakePhone{})
	code(&viewer, "POST", at+"/link", nil, 403)
	code(&alien, "POST", at+"/link", nil, 404)
	code(&alien, "GET", at+"/link", nil, 404)
	if l := code(&admin, "GET", at+"/link", nil, 200); l != "" {
		t.Errorf("there is a link before anyone made one: %q", l)
	}
	old := code(&admin, "POST", at+"/link", nil, 200)
	link := code(&admin, "POST", at+"/link", nil, 200)
	if len(link) != 24 || link == old {
		t.Errorf("%q then %q", old, link)
	}
	code(nil, "GET", "/call-link/"+link, nil, 404) // no number to answer on yet
	if err := g.svc.store.AddNumber(context.Background(), b.Scope(), &Number{ID: uuid.New(), Number: time.Now().Format("7150405")}); err != nil {
		t.Fatal(err)
	}
	if n := code(nil, "GET", "/call-link/"+link, nil, 200); n != "Moss Lane" {
		t.Errorf("name %q", n)
	}
	for _, bad := range []string{old, "guess"} {
		code(nil, "GET", "/call-link/"+bad, nil, 404)
		code(nil, "POST", "/call-link/"+bad, map[string]string{"name": "Gail"}, 404)
	}
	code(nil, "POST", "/call-link/"+link, map[string]string{"name": " \n"}, 400)
	c, err := parseTicket(testSecret, code(nil, "POST", "/call-link/"+link, map[string]string{"name": "Gail"}, 200))
	if err != nil || c.Guest != "Gail" || c.User != uuid.Nil || c.scope() != b.Scope() {
		t.Errorf("%+v %v", c, err)
	}
	code(&admin, "DELETE", at+"/link", nil, 200)
	code(nil, "GET", "/call-link/"+link, nil, 404)
}

func TestGuestNamesAreNotKept(t *testing.T) {
	g := newRig(t)
	ctx, org := context.Background(), g.org()
	owner := g.user(org, "admin")
	biz := func(days int) *Business {
		b := &Business{OrgID: org, Name: uuid.NewString(), TranscriptDays: 1, CallDays: days}
		if err := g.svc.SaveBusiness(ctx, b, nil); err != nil {
			t.Fatal(err)
		}
		return b
	}
	short, long, gone := biz(7), biz(90), biz(90)
	type row struct {
		id   uuid.UUID
		want string
	}
	rows := map[string]row{}
	add := func(name string, b *Business, age, want string) {
		id := uuid.New()
		rows[name] = row{id, want}
		if _, err := g.pool.Exec(ctx, `INSERT INTO phone_calls (id, org_id, callee_id, guest_name, business_id, status, started_at, ended_at)
			VALUES ($1,$2,$3,'Gail',$4,'ended',NOW()-$5::interval,NOW())`, id, org, owner.user, b.ID, age); err != nil {
			t.Fatal(err)
		}
	}
	add("within 7 days", short, "6 days 23 hours", "Gail")
	add("past 7 days", short, "7 days 1 minute", "")
	add("another business keeps 90", long, "89 days", "Gail")
	add("past 90 days", long, "90 days 1 minute", "")
	add("business deleted", gone, "1 hour", "")
	if err := g.svc.store.DeleteBusiness(ctx, gone.Scope()); err != nil {
		t.Fatal(err)
	}
	g.svc.cfg.On = false // it does not depend on being switched on
	g.svc.DeleteOld(ctx)
	for name, r := range rows {
		var got, status string
		if err := g.pool.QueryRow(ctx, `SELECT guest_name, status FROM phone_calls WHERE id=$1`, r.id).Scan(&got, &status); err != nil || got != r.want || status != "ended" {
			t.Errorf("%s: %q %s %v; want %q", name, got, status, err, r.want)
		}
	}
}
