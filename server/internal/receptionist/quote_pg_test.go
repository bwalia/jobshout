package receptionist

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/model"
)

func (g *rig) lead(b *Business, name, phone string) {
	g.t.Helper()
	if _, err := g.pool.Exec(context.Background(), `INSERT INTO receptionist_leads (org_id, business_id, name, phone, first_at, last_at)
		VALUES ($1,$2,$3,$4,NOW(),NOW())`, b.OrgID, b.ID, name, phone); err != nil {
		g.t.Fatal(err)
	}
}

func (g *rig) turn(c StartResponse, n int, text string) string {
	g.t.Helper()
	w := g.call(nil, c.Token, "POST", "/voice/turn", TurnRequest{Turn: n, Text: text})
	if w.Code != 200 {
		g.t.Fatalf("turn: %d %s", w.Code, w.Body)
	}
	return w.Body.String()
}

// ring always calls from 07700 900123.
func TestPG_KnownCallerIsGreetedByNameInOneBusinessOnly(t *testing.T) {
	g := newRig(t)
	org, n1, n2 := g.org(), num(), num()
	one, two := g.business(org, "One", n1, "fact"), g.business(org, "Two", n2, "fact")
	one.GreetByName, two.GreetByName = true, true
	for _, b := range []*Business{one, two} {
		if err := g.svc.SaveBusiness(context.Background(), b, nil); err != nil {
			t.Fatal(err)
		}
	}
	g.lead(one, "Jen Walsh", "+447700900123")
	c := g.ring(n1)
	if !strings.Contains(c.Greeting, "Hi Jen.") || strings.Contains(c.Greeting, "Walsh") {
		t.Fatalf("greeting %q", c.Greeting)
	}
	if got := g.turn(c, 1, "Can I leave a message?"); !strings.Contains(got, "Am I speaking to Jen?") {
		t.Errorf("got %s", got)
	}
	if other := g.ring(n2); strings.Contains(other.Greeting, "Jen") {
		t.Errorf("another business knew the caller: %q", other.Greeting)
	}
	one.GreetByName = false
	if err := g.svc.SaveBusiness(context.Background(), one, nil); err != nil {
		t.Fatal(err)
	}
	if off := g.ring(n1); strings.Contains(off.Greeting, "Jen") {
		t.Errorf("greeted by name while switched off: %q", off.Greeting)
	}
}

func TestPG_QuoteFromSettingsToSummary(t *testing.T) {
	g := newRig(t)
	org, n := g.org(), num()
	b := g.business(org, "One", n, "fact")
	who := g.user(org, model.RoleAdmin)
	base := "/receptionist/businesses/" + b.ID.String()

	q := moveOut()
	q.ID, q.Approved = uuid.Nil, false
	w := g.call(&who, "", "POST", base+"/quotes", q)
	if err := json.Unmarshal(w.Body.Bytes(), &q); w.Code != http.StatusOK || err != nil || q.Items[0].Ask != "How many bedrooms?" {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if got := g.turn(g.ring(n), 1, "How much is a move-out clean?"); strings.Contains(got, "bedrooms") {
		t.Fatalf("a draft was used: %s", got)
	}
	q.Approved = true
	if w := g.call(&who, "", "PUT", base+"/quotes/"+q.ID.String(), q); w.Code != 200 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	again := moveOut()
	if w := g.call(&who, "", "POST", base+"/quotes", again); w.Code != 409 {
		t.Errorf("two quotes with one name: %d", w.Code)
	}
	bad := moveOut()
	bad.Items = nil
	if w := g.call(&who, "", "POST", base+"/quotes", bad); w.Code != 400 {
		t.Errorf("an empty quote: %d", w.Code)
	}
	setup, _ := g.svc.SetupOf(context.Background(), b.Scope())
	if all := strings.Join(setup.Knows, "\n"); !strings.Contains(all, "Quote for Move-out clean: starts at £200, £30 for each bedroom after the first 1") {
		t.Errorf("setup does not list it: %s", all)
	}

	c := g.ring(n)
	if !strings.Contains(c.Hint, "Move-out clean.") {
		t.Errorf("hint %q", c.Hint)
	}
	g.turn(c, 1, "How much is a move-out clean for one bedroom and two bathrooms with the oven and fridge?")
	if got := g.turn(c, 2, "No thanks."); !strings.Contains(got, "comes to £330.") {
		t.Fatalf("got %s", got)
	}
	g.call(nil, c.Token, "POST", "/voice/end", map[string]string{"reason": "caller"})
	g.svc.wrapUp(context.Background(), time.Now().Add(time.Minute))
	got, err := g.svc.store.GetCall(context.Background(), b.Scope(), c.CallID)
	if err != nil || !strings.Contains(got.Summary, "£330") || got.Outcome != OutcomeAnswered {
		t.Errorf("record: %+v %v", got, err)
	}
	if w := g.call(&who, "", "DELETE", base+"/quotes/"+q.ID.String(), nil); w.Code != 200 {
		t.Errorf("delete: %d", w.Code)
	}
}
