package receptionist

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest"

	"github.com/jobshout/server/internal/integration"
	"github.com/jobshout/server/internal/marketingmanager"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
)

// after is a rig with a stand-in CRM and channels.
type after struct {
	*rig
	ops   *fakeOps
	sites *sites
	slack *fakeSlack
}

type fakeSlack struct {
	mu   sync.Mutex
	sent []integration.NotificationMessage
	to   []uuid.UUID
	err  error
}

type slackTo struct {
	*fakeSlack
	id uuid.UUID
}

func (slackTo) Name() string               { return "slack" }
func (slackTo) Test(context.Context) error { return nil }
func (f slackTo) Send(_ context.Context, m integration.NotificationMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err == nil {
		f.sent, f.to = append(f.sent, m), append(f.to, f.id)
	}
	return f.err
}

func newAfter(t *testing.T) *after {
	g := &after{rig: newRig(t), ops: newOps(), slack: &fakeSlack{}, sites: &sites{list: map[uuid.UUID][]model.Integration{}}}
	g.svc.log = zaptest.NewLogger(t, zaptest.Level(zap.ErrorLevel), zaptest.WrapOptions(zap.Hooks(func(e zapcore.Entry) error {
		t.Errorf("logged: %s", e.Message) // background work has no other way to say it broke
		return nil
	})))
	g.svc.UseCRM(&OpsCRM{MM: &marketingmanager.Service{Integrations: g.sites}})
	g.svc.UseAlerts(repository.NewNotificationConfigRepository(g.pool), func(c model.NotificationConfig) (integration.NotificationAdapter, error) {
		return slackTo{g.slack, c.ID}, nil
	})
	return g
}

func (g *after) withCRM(b *Business) {
	g.t.Helper()
	srv := httptest.NewServer(g.ops)
	g.t.Cleanup(srv.Close)
	g.sites.add(b.OrgID, "Shop", srv.URL, g.ops.slug, g.ops.key)
	b.CRMWebsite = "Shop"
	if err := g.svc.SaveBusiness(context.Background(), b, nil); err != nil {
		g.t.Fatal(err)
	}
}

func (g *after) channel(org uuid.UUID) uuid.UUID {
	g.t.Helper()
	c := &model.NotificationConfig{OrgID: org, Name: "Team", ChannelType: "slack", WebhookURL: "https://hooks.example/secret", Enabled: true, Events: []string{"task.done"}}
	if err := repository.NewNotificationConfigRepository(g.pool).Create(context.Background(), c); err != nil {
		g.t.Fatal(err)
	}
	return c.ID
}

func (g *after) exec(sql string, args ...any) {
	g.t.Helper()
	if _, err := g.pool.Exec(context.Background(), sql, args...); err != nil {
		g.t.Fatal(err)
	}
}

func (g *after) count(sql string, args ...any) (n int) {
	g.t.Helper()
	if err := g.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		g.t.Fatal(err)
	}
	return n
}

// leave is a whole call that leaves a message.
func (g *after) leave(number, name, body string) uuid.UUID {
	g.t.Helper()
	return g.talk(number, "When do you close?", "Can I leave a message?", name, "Yes", body, "Yes")
}

func (g *after) talk(number string, says ...string) uuid.UUID {
	g.t.Helper()
	c := g.ring(number)
	for i, s := range says {
		if w := g.call(nil, c.Token, "POST", "/voice/turn", TurnRequest{Turn: i + 1, Text: s}); w.Code != 200 {
			g.t.Fatalf("%q: %d %s", s, w.Code, w.Body)
		}
	}
	g.call(nil, c.Token, "POST", "/voice/end", map[string]string{"reason": "caller"})
	return c.CallID
}

// run is one pass of the background work, everything due now.
func (g *after) run() {
	ctx := context.Background()
	g.svc.wrapUp(ctx, time.Now().Add(time.Minute))
	g.svc.deliverAll(ctx, KindAlert)
	g.svc.deliverAll(ctx, KindCRM)
}

func (g *after) due() {
	g.exec(`UPDATE receptionist_deliveries SET next_at=NOW() WHERE status='pending'`)
}

func (g *after) leads(b *Business) []Lead {
	g.t.Helper()
	l, err := g.svc.store.ListLeads(context.Background(), b.Scope(), "", 50)
	if err != nil {
		g.t.Fatal(err)
	}
	return l
}

func TestPG_CallBecomesHistoryLeadCRMAndAlertOnce(t *testing.T) {
	g := newAfter(t)
	ctx := context.Background()
	org, n := g.org(), num()
	b := g.business(org, "One", n, "fact")
	b.Alerts.Channels = []uuid.UUID{g.channel(org)}
	g.withCRM(b)
	id := g.leave(n, "Sam Taylor", "Please ring about a leak")

	// Too soon: the last reply may still be being saved.
	g.svc.wrapUp(ctx, time.Now().Add(-settle))
	if c, _ := g.svc.store.GetCall(ctx, b.Scope(), id); c.WrappedAt != nil {
		t.Fatal("written before the call had settled")
	}
	for range 3 {
		g.run()
		g.due()
	}
	c, err := g.svc.store.GetCall(ctx, b.Scope(), id)
	if err != nil || c.Outcome != OutcomeMessage || !strings.Contains(c.Summary, "Sam Taylor left a message.") || len(c.Questions) != 1 ||
		!c.Questions[0].Answered || c.LeadID == nil || c.State.Name != "" || c.State.Before != nil {
		t.Fatalf("%v %+v", err, c)
	}
	ls := g.leads(b)
	if len(ls) != 1 || ls[0].Name != "Sam Taylor" || ls[0].Phone != "+447700900123" || ls[0].CRM != StatusDone || ls[0].CRMLeadID != g.ops.leads[0].UUID || ls[0].Calls != 1 {
		t.Fatalf("leads %+v", ls)
	}
	if len(g.ops.leads) != 1 || !strings.Contains(g.ops.leads[0].Notes, "Please ring about a leak") || strings.Contains(g.ops.leads[0].Notes, "When do you close") {
		t.Errorf("CRM %+v", g.ops.leads)
	}
	if len(g.slack.sent) != 1 || g.slack.sent[0].TaskTitle != "One: a caller left a message" {
		t.Errorf("alerts %+v", g.slack.sent)
	}
	// The same person again: one lead here and there, two alerts.
	if _, err := g.pool.Exec(ctx, `UPDATE receptionist_leads SET status='done'`); err != nil {
		t.Fatal(err)
	}
	g.leave(n, "Samuel", "Ring me again")
	g.run()
	ls = g.leads(b)
	if len(ls) != 1 || ls[0].Name != "Sam Taylor" || ls[0].Calls != 2 || ls[0].Status != LeadNew || len(g.ops.leads) != 1 ||
		!strings.Contains(g.ops.leads[0].Notes, "Ring me again") || len(g.slack.sent) != 2 {
		t.Errorf("leads %+v, CRM %+v, %d alerts", ls, g.ops.leads[0], len(g.slack.sent))
	}
}

func TestPG_CRMRetriesThenGivesUpThenByHand(t *testing.T) {
	g := newAfter(t)
	org, n := g.org(), num()
	b := g.business(org, "One", n, "fact")
	g.withCRM(b)
	who := g.user(org, model.RoleAdmin)
	g.ops.status = 503
	id := g.leave(n, "Sam", "Hello")
	delivery := func() Delivery {
		d, err := g.svc.store.ListDeliveries(context.Background(), b.Scope(), id)
		if err != nil || len(d) != 1 {
			t.Fatalf("%v %+v", err, d)
		}
		return d[0]
	}
	// The client's own quick retries would only slow the test down.
	g.svc.UseCRM(quick{g.svc.crm})
	g.run()
	d := delivery()
	if wait := time.Until(d.NextAt); d.Status != StatusPending || d.Attempts != 1 || wait < 50*time.Second || wait > 61*time.Second || !strings.Contains(d.LastError, "503") {
		t.Fatalf("after one failure: %+v", d)
	}
	g.run() // not due yet
	if delivery().Attempts != 1 {
		t.Error("tried again before its time")
	}
	total := time.Duration(0)
	for _, w := range retryAfter[KindCRM] {
		total += w
		g.due()
		g.run()
	}
	if total >= 24*time.Hour {
		t.Errorf("retries last %s, longer than the CRM remembers a request", total)
	}
	if d = delivery(); d.Status != StatusFailed || d.Attempts != len(retryAfter[KindCRM])+1 {
		t.Fatalf("after every retry: %+v", d)
	}
	l := g.leads(b)[0]
	if l.CRM != StatusFailed || l.CRMError == "" {
		t.Errorf("the lead does not say so: %+v", l)
	}
	g.ops.status = 0
	path := "/receptionist/businesses/" + b.ID.String() + "/leads/" + l.ID.String() + "/crm"
	for want := 1; want >= 0; want-- { // the second time there is nothing left to send
		if w := g.call(&who, "", "POST", path, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"queued":`+string(rune('0'+want))) {
			t.Fatalf("by hand: %d %s", w.Code, w.Body)
		}
		g.run()
	}
	if l = g.leads(b)[0]; l.CRM != StatusDone || len(g.ops.leads) != 1 {
		t.Errorf("%+v, %d in the CRM", l, len(g.ops.leads))
	}
}

// quick stops at the first failure a CRM call meets.
type quick struct{ CRM }

func (q quick) Sync(ctx context.Context, org uuid.UUID, site string, e Enquiry) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	return q.CRM.Sync(ctx, org, site, e)
}

// Two servers, and two businesses that share a CRM, with one new caller.
func TestPG_SharedCRMAndTwoServersMakeOneLead(t *testing.T) {
	g := newAfter(t)
	org, n1, n2 := g.org(), num(), num()
	b1, b2 := g.business(org, "One", n1, "fact"), g.business(org, "Two", n2, "fact")
	g.withCRM(b1)
	b2.CRMWebsite = "Shop"
	if err := g.svc.SaveBusiness(context.Background(), b2, nil); err != nil {
		t.Fatal(err)
	}
	g.leave(n1, "Sam", "For one")
	g.leave(n2, "Sam", "For two")
	g.ops.before = func(string, string) { time.Sleep(20 * time.Millisecond) }
	var wg sync.WaitGroup
	work := func(f func()) {
		for range 6 {
			wg.Go(f)
		}
		wg.Wait()
	}
	work(func() { g.svc.wrapUp(context.Background(), time.Now().Add(time.Minute)) })
	if n := g.count(`SELECT COUNT(*) FROM receptionist_deliveries WHERE org_id=$1`, org); n != 2 {
		t.Fatalf("%d deliveries", n)
	}
	for range 2 {
		work(func() { g.svc.deliverAll(context.Background(), KindCRM) })
	}
	if len(g.ops.leads) != 1 || g.ops.hits["POST "] != 1 || !strings.Contains(g.ops.leads[0].Notes, "For one") || !strings.Contains(g.ops.leads[0].Notes, "For two") {
		t.Errorf("%d leads, %v", len(g.ops.leads), g.ops.hits)
	}
	// Here they stay two leads, one for each business.
	if len(g.leads(b1)) != 1 || len(g.leads(b2)) != 1 || g.leads(b1)[0].ID == g.leads(b2)[0].ID {
		t.Error("businesses share a lead")
	}
}

func TestPG_ServerDiesMidDelivery(t *testing.T) {
	g := newAfter(t)
	ctx := context.Background()
	org, n := g.org(), num()
	b := g.business(org, "One", n, "fact")
	g.withCRM(b)
	g.leave(n, "Sam", "Hello")
	g.svc.wrapUp(ctx, time.Now().Add(time.Minute))
	claim := func() *Delivery {
		d, err := g.svc.store.ClaimDelivery(ctx, []uuid.UUID{org}, KindCRM, deliveryLease)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if claim() == nil || claim() != nil {
		t.Fatal("a delivery was not taken exactly once")
	}
	g.exec(`UPDATE receptionist_deliveries SET leased_until=NOW()-INTERVAL '1 second' WHERE org_id=$1`, org)
	g.svc.deliverAll(ctx, KindCRM)
	if len(g.ops.leads) != 1 || g.leads(b)[0].CRM != StatusDone {
		t.Errorf("not picked up again: %+v", g.leads(b))
	}
}

func TestPG_AlertsStayInTheirBusinessAndWorkspace(t *testing.T) {
	g := newAfter(t)
	ctx := context.Background()
	orgA, orgB := g.org(), g.org()
	n1, n2 := num(), num()
	a1, a2 := g.business(orgA, "One", n1, "fact"), g.business(orgA, "Two", n2, "fact")
	ch1, chB := g.channel(orgA), g.channel(orgB)
	who := g.user(orgA, model.RoleAdmin)
	base := "/receptionist/businesses/"
	if w := g.call(&who, "", "PUT", base+a1.ID.String(), map[string]any{"alerts": map[string]any{"channels": []uuid.UUID{chB}}}); w.Code != 400 {
		t.Errorf("another workspace's channel was accepted: %d", w.Code)
	}
	if w := g.call(&who, "", "PUT", base+a1.ID.String(), map[string]any{"alerts": map[string]any{"channels": []uuid.UUID{ch1}}}); w.Code != 200 {
		t.Fatalf("own channel: %d %s", w.Code, w.Body)
	}
	w := g.call(&who, "", "GET", "/receptionist/alert-channels", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), ch1.String()) || strings.Contains(w.Body.String(), chB.String()) || strings.Contains(w.Body.String(), "hooks.example") {
		t.Errorf("channels: %d %s", w.Code, w.Body)
	}
	g.leave(n1, "Sam", "Hello")
	g.leave(n2, "Al", "Hello") // Two told nobody to be told
	g.slack.err = errors.New("Post https://hooks.example/secret: refused")
	g.run()
	if e := g.count(`SELECT COUNT(*) FROM receptionist_deliveries WHERE last_error LIKE '%hooks%'`); e != 0 {
		t.Error("the channel's secret address was stored")
	}
	g.slack.err = nil
	g.due()
	g.run()
	if len(g.slack.sent) != 1 || g.slack.to[0] != ch1 || !strings.HasPrefix(g.slack.sent[0].TaskTitle, "One:") {
		t.Errorf("sent %+v to %v", g.slack.sent, g.slack.to)
	}
	// Switched off after the call: not sent.
	g.leave(n1, "Sam", "Again")
	g.svc.wrapUp(ctx, time.Now().Add(time.Minute))
	g.exec(`UPDATE notification_configs SET enabled=FALSE WHERE id=$1`, ch1)
	g.run()
	if len(g.slack.sent) != 1 {
		t.Error("sent to a channel that was switched off")
	}
	// Deleted for good: the business can still be edited, and forgets it.
	g.exec(`DELETE FROM notification_configs WHERE id=$1`, ch1)
	if w := g.call(&who, "", "PUT", base+a1.ID.String(), map[string]any{"greeting": "Hello"}); w.Code != 200 || strings.Contains(w.Body.String(), ch1.String()) {
		t.Errorf("after the channel was deleted: %d %s", w.Code, w.Body)
	}
	_ = a2
}

func TestPG_LeadsAreIsolatedAndProtected(t *testing.T) {
	g := newAfter(t)
	orgA, orgB := g.org(), g.org()
	n1, n2 := num(), num()
	a1, a2, b1 := g.business(orgA, "One", n1, "x"), g.business(orgA, "Two", n2, "x"), g.business(orgB, "Three", num(), "x")
	adminA, adminB, viewer := g.user(orgA, model.RoleAdmin), g.user(orgB, model.RoleAdmin), g.user(orgA, model.RoleViewer)
	call := g.leave(n1, "Sam", "Hello")
	g.run()
	lead := g.leads(a1)[0].ID
	try := func(who *identity, b *Business, want int) {
		t.Helper()
		base := "/receptionist/businesses/" + b.ID.String()
		for _, r := range [][2]string{{"GET", "/leads/" + lead.String()}, {"PUT", "/leads/" + lead.String()}, {"POST", "/leads/" + lead.String() + "/crm"},
			{"DELETE", "/calls/" + call.String()}, {"DELETE", "/leads/" + lead.String()}} {
			if w := g.call(who, "", r[0], base+r[1], map[string]any{"name": "Changed"}); w.Code != want {
				t.Errorf("%s %s through %s: %d; want %d", r[0], r[1][:6], b.Name, w.Code, want)
			}
		}
	}
	try(&adminB, a1, 404)
	try(&adminB, b1, 404)
	try(&adminA, a2, 404)
	try(&viewer, a1, 403)
	for _, p := range []string{"/leads", "/crm"} {
		if w := g.call(&adminB, "", "GET", "/receptionist/businesses/"+a1.ID.String()+p, nil); w.Code != 404 {
			t.Errorf("other org GET %s: %d", p, w.Code)
		}
		if w := g.call(&viewer, "", "GET", "/receptionist/businesses/"+a1.ID.String()+p, nil); w.Code != 403 {
			t.Errorf("viewer GET %s: %d", p, w.Code)
		}
	}
	if ls := g.leads(a1); len(ls) != 1 || ls[0].Name != "Sam" || len(g.leads(a2)) != 0 {
		t.Fatalf("changed from elsewhere: %+v", ls)
	}
	// The database refuses a call that names another business's lead.
	if _, err := g.pool.Exec(context.Background(), `INSERT INTO receptionist_calls (org_id, business_id, channel_id, lead_id) VALUES ($1,$2,$3,$4)`,
		orgA, a2.ID, uuid.NewString(), lead); err == nil {
		t.Error("the database let a call join another business's lead")
	}

	base := "/receptionist/businesses/" + a1.ID.String()
	w := g.call(&adminA, "", "PUT", base+"/leads/"+lead.String(), map[string]any{"email": "sam@example.test", "status": "done"})
	var l Lead
	_ = json.Unmarshal(w.Body.Bytes(), &l)
	if w.Code != 200 || l.Name != "Sam" || l.Email != "sam@example.test" || l.Status != LeadDone {
		t.Errorf("edit: %d %+v", w.Code, l)
	}
	for _, bad := range []map[string]any{{"email": "not an email"}, {"status": "maybe"}} {
		if w := g.call(&adminA, "", "PUT", base+"/leads/"+lead.String(), bad); w.Code != 400 {
			t.Errorf("%v: %d", bad, w.Code)
		}
	}
	w = g.call(&adminA, "", "GET", base+"/calls/"+call.String(), nil)
	for _, want := range []string{`"summary":"Sam left`, `"body":"Hello"`, `"deliveries":[]`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("call detail lacks %s: %s", want, w.Body)
		}
	}
	// Forget the person: everything about them goes, the minutes stay.
	before, _ := g.svc.UsageFor(context.Background(), orgA, time.Now().UTC())
	if w := g.call(&adminA, "", "DELETE", base+"/leads/"+lead.String(), nil); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if n := g.count(`SELECT (SELECT COUNT(*) FROM receptionist_calls WHERE id=$1)+(SELECT COUNT(*) FROM receptionist_turns WHERE call_id=$1)+(SELECT COUNT(*) FROM receptionist_messages WHERE call_id=$1)`, call); n != 0 {
		t.Errorf("%d rows left", n)
	}
	now, _ := g.svc.UsageFor(context.Background(), orgA, time.Now().UTC())
	if len(now) != 2 || now[0] != before[0] || now[0].Calls != 1 {
		t.Errorf("usage went from %+v to %+v", before, now)
	}
	// And a whole business, leads and all.
	g.leave(n1, "Sam", "Hello")
	g.run()
	if w := g.call(&adminA, "", "DELETE", base, nil); w.Code != 204 {
		t.Errorf("delete business: %d %s", w.Code, w.Body)
	}
}

func TestPG_HistoryPagesAndFilters(t *testing.T) {
	g := newAfter(t)
	org, n := g.org(), num()
	b := g.business(org, "One", n, "fact")
	who := g.user(org, model.RoleAdmin)
	g.talk(n, "When do you close?")
	g.leave(n, "Sam", "Hello")
	g.talk(n)
	g.run()
	get := func(q string) (out []Call) {
		w := g.call(&who, "", "GET", "/receptionist/businesses/"+b.ID.String()+"/calls"+q, nil)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body)
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return
	}
	first := get("?limit=2")
	if len(first) != 2 || first[0].Outcome != OutcomeNone || first[1].Outcome != OutcomeMessage {
		t.Fatalf("%+v", first)
	}
	rest := get("?before=" + first[1].StartedAt.UTC().Format(time.RFC3339Nano))
	if len(rest) != 1 || rest[0].Outcome != OutcomeAnswered {
		t.Errorf("next page %+v", rest)
	}
	if got := get("?outcome=message"); len(got) != 1 || got[0].ID != first[1].ID {
		t.Errorf("filter %+v", got)
	}
}

func TestPG_DeletionAfter30And90Days(t *testing.T) {
	g := newAfter(t)
	ctx := context.Background()
	org, n := g.org(), num()
	b := g.business(org, "One", n, "fact")
	age := func(id uuid.UUID, days string) {
		g.exec(`UPDATE receptionist_calls SET started_at=NOW()-$2::interval, duration_seconds=60 WHERE id=$1`, id, days)
		g.exec(`UPDATE receptionist_leads SET last_at=(SELECT MAX(started_at) FROM receptionist_calls WHERE lead_id=receptionist_leads.id) WHERE org_id=$1`, org)
	}
	id := g.leave(n, "Sam", "Call about zzleak")
	fresh := g.talk(n, "When do you close?")
	g.run()
	words := func(id uuid.UUID) int {
		return g.count(`SELECT (SELECT COUNT(*) FROM receptionist_turns WHERE call_id=$1)+(SELECT jsonb_array_length(questions) FROM receptionist_calls WHERE id=$1)`, id)
	}
	had := words(fresh)
	// Deletion does not depend on the receptionist being switched on.
	delete(g.svc.cfg.Orgs, org)
	g.svc.cfg.On = false

	age(id, "29 days 23 hours")
	g.svc.DeleteOld(ctx)
	if words(id) == 0 {
		t.Fatal("deleted a transcript before its 30 days")
	}
	age(id, "30 days 1 minute")
	g.svc.DeleteOld(ctx)
	c, err := g.svc.store.GetCall(ctx, b.Scope(), id)
	if err != nil || words(id) != 0 || c.TranscriptDeletedAt == nil || c.Summary == "" {
		t.Fatalf("after 30 days: %v, %d left, %+v", err, words(id), c)
	}
	if m, _ := g.svc.store.CallMessages(ctx, b.Scope(), id); len(m) != 1 || len(g.leads(b)) != 1 {
		t.Error("the message or lead went with the transcript")
	}
	age(id, "89 days 23 hours")
	g.svc.DeleteOld(ctx)
	if g.count(`SELECT COUNT(*) FROM receptionist_calls WHERE id=$1`, id) != 1 {
		t.Fatal("deleted a call before its 90 days")
	}
	var old time.Time
	age(id, "90 days 1 minute")
	_ = g.pool.QueryRow(ctx, `SELECT started_at FROM receptionist_calls WHERE id=$1`, id).Scan(&old)
	g.svc.DeleteOld(ctx)
	g.svc.DeleteOld(ctx)
	for _, table := range []string{"receptionist_turns WHERE call_id=$1", "receptionist_messages WHERE call_id=$1", "receptionist_deliveries WHERE call_id=$1", "receptionist_calls WHERE id=$1"} {
		if n := g.count(`SELECT COUNT(*) FROM `+table, id); n != 0 {
			t.Errorf("%d left in %s", n, table)
		}
	}
	if len(g.leads(b)) != 0 {
		t.Error("the lead outlived its last call")
	}
	if words(fresh) != had {
		t.Error("a new call lost its words")
	}
	u, _ := g.svc.UsageFor(ctx, org, old.UTC())
	if len(u) != 1 || u[0].Calls != 1 || u[0].Seconds != 60 {
		t.Errorf("the month's minutes went too: %+v", u)
	}
	// A business may keep less, never more.
	b.TranscriptDays, b.CallDays = 7, 14
	if err := g.svc.SaveBusiness(ctx, b, nil); err != nil {
		t.Error(err)
	}
	for _, d := range [][2]int{{31, 90}, {30, 91}, {20, 10}} {
		b.TranscriptDays, b.CallDays = d[0], d[1]
		if g.svc.SaveBusiness(ctx, b, nil) == nil {
			t.Errorf("%v days accepted", d)
		}
	}
}

func TestPG_SwitchedOffWorkspaceSendsNothing(t *testing.T) {
	g := newAfter(t)
	org, n := g.org(), num()
	b := g.business(org, "One", n, "fact")
	b.Alerts.Channels = []uuid.UUID{g.channel(org)}
	g.withCRM(b)
	g.leave(n, "Sam", "Hello")
	delete(g.svc.cfg.Orgs, org)
	g.run()
	if len(g.ops.leads) != 0 || len(g.slack.sent) != 0 {
		t.Errorf("%d leads, %d alerts from a workspace that is off", len(g.ops.leads), len(g.slack.sent))
	}
}
