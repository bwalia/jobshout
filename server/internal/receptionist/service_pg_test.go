package receptionist

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/database"
	"github.com/jobshout/server/internal/entitlement"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/service"
)

var pgPool *pgxpool.Pool

func testPG(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("PLATFORM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PLATFORM_TEST_DATABASE_URL not set")
	}
	if pgPool != nil {
		return pgPool
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	name := "platform_test_" + uuid.NewString()[:8]
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	c, _ := pgxpool.ParseConfig(dsn)
	c.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // they replay on every boot
		if err := database.RunMigrations(ctx, pool, "../../migrations", zap.NewNop()); err != nil {
			t.Fatal(err)
		}
	}
	pgPool = pool
	return pool
}

// testSecret is built at run time so it does not look like a leaked one.
var testSecret = strings.Repeat("test-only-", 4)

type rig struct {
	t     *testing.T
	pool  *pgxpool.Pool
	svc   *Service
	model *fakeModel
	web   http.Handler
}

type identity struct{ user, org uuid.UUID }

func newRig(t *testing.T) *rig {
	pool := testPG(t)
	m := &fakeModel{reply: "We're open until 5:30 pm."}
	svc := NewService(NewRepo(pool), m, Config{On: true, VoiceSecret: testSecret, Model: "m", ReplyTimeout: time.Second, Orgs: map[uuid.UUID]bool{}}, nil)
	h := NewHandler(svc)
	rbac := service.NewRBACService(repository.NewRBACRepository(pool), zap.NewNop())
	r := chi.NewRouter()
	r.Route("/voice", h.VoiceRoutes)
	r.Route("/call-link", h.LinkRoutes)
	r.Route("/receptionist", func(r chi.Router) {
		r.Use(middleware.RequirePermission(rbac, model.PermAgentsUpdate))
		h.Routes(r)
	})
	return &rig{t: t, pool: pool, svc: svc, model: m, web: r}
}

func (g *rig) org() uuid.UUID {
	id := uuid.New()
	slug := "org-" + id.String()[:8]
	if _, err := g.pool.Exec(context.Background(), `INSERT INTO organizations (id, name, slug) VALUES ($1,$2,$2)`, id, slug); err != nil {
		g.t.Fatal(err)
	}
	g.svc.cfg.Orgs[id] = true
	return id
}

func (g *rig) user(org uuid.UUID, role string) identity {
	g.t.Helper()
	ctx, id := context.Background(), uuid.New()
	if _, err := g.pool.Exec(ctx, `INSERT INTO users (id, org_id, email, full_name, password) VALUES ($1,$2,$3,'T','x')`,
		id, org, id.String()+"@example.test"); err != nil {
		g.t.Fatal(err)
	}
	repo := repository.NewRBACRepository(g.pool)
	if err := repo.EnsureSystemRoles(ctx, org); err != nil {
		g.t.Fatal(err)
	}
	if _, err := g.pool.Exec(ctx, `INSERT INTO user_roles (user_id, role_id, org_id) SELECT $1, id, $2 FROM roles WHERE org_id=$2 AND name=$3`, id, org, role); err != nil {
		g.t.Fatal(err)
	}
	return identity{id, org}
}

func (g *rig) call(who *identity, token, method, path string, body any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	if who != nil {
		ctx := context.WithValue(req.Context(), middleware.ContextKeyUserID, who.user.String())
		req = req.WithContext(context.WithValue(ctx, middleware.ContextKeyOrgID, who.org.String()))
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	g.web.ServeHTTP(w, req)
	return w
}

func (g *rig) business(org uuid.UUID, name, number, fact string) *Business {
	g.t.Helper()
	ctx := context.Background()
	b := plumber()
	b.ID, b.OrgID, b.Name, b.Enabled = uuid.Nil, org, name, true
	if err := g.svc.SaveBusiness(ctx, b, nil); err != nil {
		g.t.Fatal(err)
	}
	if err := g.svc.AddNumber(ctx, b.Scope(), &Number{Number: number}); err != nil {
		g.t.Fatal(err)
	}
	if err := g.svc.SaveEntry(ctx, b.Scope(), &Entry{Kind: KindFact, Body: fact, Offered: true, Approved: true}, nil); err != nil {
		g.t.Fatal(err)
	}
	return b
}

func num() string {
	id := uuid.New()
	n := "+4479"
	for _, b := range id[:8] {
		n += string('0' + b%10)
	}
	return n
}

func serviceToken(aud string, exp time.Duration) string {
	s, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{Audience: jwt.ClaimStrings{aud},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(exp))}).SignedString([]byte(testSecret))
	return s
}

func (g *rig) ring(number string) StartResponse {
	g.t.Helper()
	w := g.call(nil, serviceToken(audService, time.Minute), "POST", "/voice/calls", StartRequest{Dialled: number, Caller: "07700900123", ChannelID: uuid.NewString()})
	if w.Code != 201 {
		g.t.Fatalf("start call: %d %s", w.Code, w.Body)
	}
	var r StartResponse
	_ = json.Unmarshal(w.Body.Bytes(), &r)
	return r
}

func TestPG_IsolationBetweenBusinessesAndOrgs(t *testing.T) {
	g := newRig(t)
	orgA, orgB := g.org(), g.org()
	n1, n2, n3 := num(), num(), num()
	a1 := g.business(orgA, "One", n1, "secret-one")
	a2 := g.business(orgA, "Two", n2, "secret-two")
	b1 := g.business(orgB, "Three", n3, "secret-three")
	adminA, adminB := g.user(orgA, model.RoleAdmin), g.user(orgB, model.RoleAdmin)

	// The dialled number alone picks the business, and only its facts reach
	// the model.
	c1 := g.ring(n1)
	if !strings.Contains(c1.Greeting, "One") {
		t.Fatalf("greeting %q", c1.Greeting)
	}
	if w := g.call(nil, c1.Token, "POST", "/voice/turn", TurnRequest{Turn: 1, Text: "When do you close?"}); w.Code != 200 {
		t.Fatalf("turn: %d %s", w.Code, w.Body)
	}
	sys := g.model.system()
	if !strings.Contains(sys, "secret-one") || strings.Contains(sys, "secret-two") || strings.Contains(sys, "secret-three") {
		t.Fatalf("facts leaked between businesses:\n%s", sys)
	}

	// Another org's admin, and the right org with the wrong business.
	for _, p := range []string{"", "/numbers", "/entries", "/quotes", "/transfers", "/setup", "/calls", "/messages", "/calls/" + c1.CallID.String()} {
		if w := g.call(&adminB, "", "GET", "/receptionist/businesses/"+a1.ID.String()+p, nil); w.Code != 404 {
			t.Errorf("other org GET %s: %d %s", p, w.Code, w.Body)
		}
		if w := g.call(&adminA, "", "GET", "/receptionist/businesses/"+a1.ID.String()+p, nil); w.Code != 200 {
			t.Errorf("own org GET %s: %d %s", p, w.Code, w.Body)
		}
	}
	if w := g.call(&adminA, "", "GET", "/receptionist/businesses/"+a2.ID.String()+"/calls/"+c1.CallID.String(), nil); w.Code != 404 {
		t.Errorf("a call of One was readable through Two: %d", w.Code)
	}
	ctx := context.Background()
	entries, _ := g.svc.store.ListEntries(ctx, a1.Scope())
	q := moveOut()
	q.ID = uuid.Nil
	if err := g.svc.SaveQuote(ctx, a1.Scope(), &q, nil); err != nil {
		t.Fatal(err)
	}
	line := &Transfer{Label: "Office", Number: "200"}
	if err := g.svc.SaveTransfer(ctx, a1.Scope(), line); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		who *identity
		biz uuid.UUID
	}{{&adminB, a1.ID}, {&adminB, b1.ID}, {&adminA, a2.ID}} {
		base := "/receptionist/businesses/" + c.biz.String()
		for path, body := range map[string]any{
			base + "/entries/" + entries[0].ID.String(): Entry{Kind: KindFact, Body: "changed", Approved: true},
			base + "/transfers/" + line.ID.String():     Transfer{Label: "Mine", Number: "999"},
			base + "/quotes/" + q.ID.String():           moveOut(),
		} {
			for _, method := range []string{"PUT", "DELETE"} {
				if w := g.call(c.who, "", method, path, body); w.Code != 404 {
					t.Errorf("%s of One's row from elsewhere: %d", method, w.Code)
				}
			}
		}
	}
	entries, _ = g.svc.store.ListEntries(ctx, a1.Scope())
	lines, _ := g.svc.store.ListTransfers(ctx, a1.Scope())
	if quotes, _ := g.svc.store.ListQuotes(ctx, a1.Scope()); len(quotes) != 1 || quotes[0].BasePence != 20000 || len(quotes[0].Items) != 5 {
		t.Errorf("One's quotes changed: %+v", quotes)
	}
	if len(entries) != 1 || entries[0].Body != "secret-one" || len(lines) != 1 || lines[0].Number != "200" {
		t.Errorf("One's setup changed: %+v %+v", entries, lines)
	}
	setup, _ := g.svc.SetupOf(ctx, a2.Scope())
	if all := strings.Join(setup.Knows, "\n"); !strings.Contains(all, "secret-two") || strings.Contains(all, "secret-one") {
		t.Errorf("setup mixes businesses: %s", all)
	}
	if w := g.call(&adminB, "", "PUT", "/receptionist/businesses/"+a1.ID.String(), Business{Name: "x"}); w.Code != 404 {
		t.Errorf("other org changed settings: %d", w.Code)
	}
	if w := g.call(&adminB, "", "DELETE", "/receptionist/businesses/"+a1.ID.String(), nil); w.Code != 404 {
		t.Errorf("other org deleted a business: %d", w.Code)
	}
	// A number belongs to one business anywhere.
	if w := g.call(&adminB, "", "POST", "/receptionist/businesses/"+b1.ID.String()+"/numbers", Number{Number: n1}); w.Code != 409 {
		t.Errorf("took another org's number: %d", w.Code)
	}
	// The database itself refuses a row that mixes businesses.
	if _, err := g.pool.Exec(context.Background(), `INSERT INTO receptionist_messages (org_id, business_id, call_id, body) VALUES ($1,$2,$3,'x')`,
		orgA, a2.ID, c1.CallID); err == nil {
		t.Error("the database let a message join another business's call")
	}
	for _, q := range []string{
		`INSERT INTO receptionist_entries (org_id, business_id, kind, body) VALUES ($1,$2,'fact','x')`,
		`INSERT INTO receptionist_transfers (org_id, business_id, label, number) VALUES ($1,$2,'x','1')`,
		`INSERT INTO receptionist_quotes (org_id, business_id, title) VALUES ($1,$2,'x')`,
	} {
		if _, err := g.pool.Exec(context.Background(), q, orgB, a1.ID); err == nil {
			t.Error("the database let a row name another org's business")
		}
	}
}

func TestPG_CallTokensAreLimitedToOneCall(t *testing.T) {
	g := newRig(t)
	n := num()
	b := g.business(g.org(), "One", n, "fact")
	c1, c2 := g.ring(n), g.ring(n)
	for name, tok := range map[string]string{
		"none": "", "call token": c1.Token, "expired": serviceToken(audService, -time.Hour), "wrong audience": serviceToken("other", time.Minute),
	} {
		if w := g.call(nil, tok, "POST", "/voice/calls", StartRequest{Dialled: n, ChannelID: uuid.NewString()}); w.Code != 401 {
			t.Errorf("starting a call with %s: %d", name, w.Code)
		}
	}
	if w := g.call(nil, serviceToken(audService, time.Minute), "POST", "/voice/turn", TurnRequest{Turn: 1, Text: "hi"}); w.Code != 401 {
		t.Errorf("the service token answered a call: %d", w.Code)
	}
	g.call(nil, c1.Token, "POST", "/voice/turn", TurnRequest{Turn: 1, Text: "When do you close?"})
	turns, _ := g.svc.store.ListTurns(context.Background(), b.Scope(), c2.CallID)
	if len(turns) != 1 {
		t.Errorf("a turn of one call was written to another: %+v", turns)
	}
	g.call(nil, c1.Token, "POST", "/voice/end", map[string]string{"reason": "caller"})
	if w := g.call(nil, c1.Token, "POST", "/voice/turn", TurnRequest{Turn: 2, Text: "hello"}); w.Code != 409 {
		t.Errorf("an ended call was answered: %d", w.Code)
	}
}

func TestPG_Permissions(t *testing.T) {
	g := newRig(t)
	org := g.org()
	b := g.business(org, "One", num(), "fact")
	base := "/receptionist/businesses/" + b.ID.String()
	want := map[string]int{model.RoleAdmin: 200, model.RoleOperator: 200, model.RoleFinance: 403, model.RoleViewer: 403}
	for role, code := range want {
		who := g.user(org, role)
		for _, p := range []string{"/receptionist/status", "/receptionist/usage", "/receptionist/businesses", base, base + "/calls", base + "/messages", base + "/entries", base + "/quotes", base + "/transfers", base + "/setup", base + "/numbers"} {
			if w := g.call(&who, "", "GET", p, nil); w.Code != code {
				t.Errorf("%s GET %s = %d; want %d", role, p, w.Code, code)
			}
		}
		if w := g.call(&who, "", "PUT", base, map[string]any{"greeting": "Hi."}); w.Code != code {
			t.Errorf("%s PUT = %d; want %d", role, w.Code, code)
		}
	}
	if w := g.call(nil, "", "GET", base+"/calls", nil); w.Code != 403 {
		t.Errorf("signed out: %d", w.Code)
	}
	got, _ := g.svc.store.GetBusiness(context.Background(), b.Scope())
	if got.Greeting != "Hi." || got.Name != "One" || len(got.Hours) != 5 || !got.Enabled {
		t.Errorf("a partial update lost settings: %+v", got)
	}
}

func TestPG_DefaultsAndOff(t *testing.T) {
	g := newRig(t)
	org := g.org()
	who := g.user(org, model.RoleAdmin)
	w := g.call(&who, "", "POST", "/receptionist/businesses", map[string]any{"name": "New"})
	var b Business
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if w.Code != 201 || b.Enabled || b.RecordingEnabled || b.TranscriptDays != 30 || b.CallDays != 90 {
		t.Fatalf("defaults: %d %+v", w.Code, b)
	}
	if w := g.call(&who, "", "PUT", "/receptionist/businesses/"+b.ID.String(), map[string]any{"recording_enabled": true}); w.Code != 400 {
		t.Errorf("recording was switched on: %d", w.Code)
	}
	// A business that is off, or an unknown number, is not answered.
	n := num()
	_ = g.svc.AddNumber(context.Background(), Scope{org, b.ID}, &Number{Number: n})
	for _, dial := range []string{n, num()} {
		if w := g.call(nil, serviceToken(audService, time.Minute), "POST", "/voice/calls", StartRequest{Dialled: dial, ChannelID: uuid.NewString()}); w.Code != 404 {
			t.Errorf("answered %s: %d", dial, w.Code)
		}
	}
	g.svc.cfg.On = false
	if w := g.call(nil, serviceToken(audService, time.Minute), "POST", "/voice/calls", StartRequest{Dialled: n}); w.Code != 404 {
		t.Errorf("answered while the feature is off: %d", w.Code)
	}
}

func TestPG_CallFromGreetingToMinutes(t *testing.T) {
	g := newRig(t)
	n := num()
	b := g.business(g.org(), "One", n, "fact")
	c := g.ring(n)
	turn := 0
	say := func(text string) string {
		turn++
		w := g.call(nil, c.Token, "POST", "/voice/turn", TurnRequest{Turn: turn, Text: text})
		if w.Code != 200 || !strings.HasSuffix(strings.TrimSpace(w.Body.String()), `}`) || !strings.Contains(w.Body.String(), `"type":"done"`) {
			t.Fatalf("%q: %d %s", text, w.Code, w.Body)
		}
		return w.Body.String()
	}
	say("When do you close?")
	// The caller spoke over that reply.
	heard := "We're open"
	g.call(nil, c.Token, "POST", "/voice/note", NoteRequest{Turn: 1, Heard: &heard, Timings: json.RawMessage(`{"first_audio_ms":900}`)})
	say("Can I leave a message?")
	say("Sam Taylor")
	say("Yes") // the number they are calling from
	say("Please call me about a leak")
	if got := say("Yes"); !strings.Contains(got, "saved") {
		t.Fatalf("got %s", got)
	}
	if _, err := g.pool.Exec(context.Background(), `UPDATE receptionist_calls SET started_at=NOW()-INTERVAL '90 seconds' WHERE id=$1`, c.CallID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		g.call(nil, c.Token, "POST", "/voice/end", map[string]string{"reason": "caller"})
	}
	ctx := context.Background()
	turns, _ := g.svc.store.ListTurns(ctx, b.Scope(), c.CallID)
	if turns[2].Content != heard || !turns[2].Interrupted || !strings.Contains(string(turns[2].Timings), "900") {
		t.Errorf("the interrupted turn is %+v", turns[2])
	}
	msgs, _ := g.svc.store.ListMessages(ctx, b.Scope(), 10)
	if len(msgs) != 1 || msgs[0].Phone != "+447700900123" || !msgs[0].Confirmed {
		t.Errorf("messages %+v", msgs)
	}
	u, err := g.svc.UsageFor(ctx, b.OrgID, time.Now().UTC())
	if err != nil || len(u) != 1 || u[0].Calls != 1 || u[0].Seconds < 90 || u[0].Seconds > 95 {
		t.Errorf("usage %+v %v", u, err)
	}
}

func TestPG_HangUpBeforeConfirmingKeepsMessage(t *testing.T) {
	g := newRig(t)
	n := num()
	b := g.business(g.org(), "One", n, "fact")
	c := g.ring(n)
	for i, s := range []string{"Can I leave a message?", "Sam", "yes", "Call me back"} {
		g.call(nil, c.Token, "POST", "/voice/turn", TurnRequest{Turn: i + 1, Text: s})
	}
	g.call(nil, c.Token, "POST", "/voice/end", map[string]string{"reason": "caller"})
	msgs, _ := g.svc.store.ListMessages(context.Background(), b.Scope(), 10)
	if len(msgs) != 1 || msgs[0].Confirmed {
		t.Fatalf("messages %+v; want one, unconfirmed", msgs)
	}
}

func TestPG_ReceptionistCallsAreOutsideTheReplyAllowance(t *testing.T) {
	g := newRig(t)
	org := g.org()
	ctx := context.Background()
	for _, src := range []string{UsageSource, UsageSource, "platform"} {
		if _, err := g.pool.Exec(ctx, `INSERT INTO usage_records (org_id, provider, model, key_source) VALUES ($1,'ollama','m',$2)`, org, src); err != nil {
			t.Fatal(err)
		}
	}
	text, err := repository.NewModelAccessRepository(g.pool, nil).CountUsage(ctx, org, entitlement.KindText, "", "", time.Now().Add(-time.Hour))
	if err != nil || text != 1 {
		t.Fatalf("counted %d replies (%v); want only the platform one", text, err)
	}
}

func TestPG_CrashedCallIsClosedWithItsMinutesAndMessage(t *testing.T) {
	g := newRig(t)
	n := num()
	b := g.business(g.org(), "One", n, "fact")
	c := g.ring(n)
	for i, s := range []string{"Can I leave a message?", "Sam", "yes", "Call me back"} {
		g.call(nil, c.Token, "POST", "/voice/turn", TurnRequest{Turn: i + 1, Text: s})
	}
	ctx := context.Background()
	if _, err := g.pool.Exec(ctx, `UPDATE receptionist_calls SET started_at=NOW()-INTERVAL '1 hour' WHERE id=$1`, c.CallID); err != nil {
		t.Fatal(err)
	}
	if _, err := g.pool.Exec(ctx, `UPDATE receptionist_turns SET created_at=NOW()-INTERVAL '58 minutes' WHERE call_id=$1`, c.CallID); err != nil {
		t.Fatal(err)
	}
	calls, err := g.svc.Calls(ctx, b.Scope(), CallFilter{Limit: 10})
	if err != nil || len(calls) != 1 || calls[0].Status != CallEnded || calls[0].EndReason != "lost" || calls[0].DurationSeconds < 119 || calls[0].DurationSeconds > 122 {
		t.Fatalf("calls %+v %v", calls, err)
	}
	if msgs, _ := g.svc.store.ListMessages(ctx, b.Scope(), 10); len(msgs) != 1 {
		t.Errorf("the message was lost: %+v", msgs)
	}
}

func TestPG_SameTurnAgainStartsFromBeforeIt(t *testing.T) {
	g := newRig(t)
	n := num()
	b := g.business(g.org(), "One", n, "fact")
	c := g.ring(n)
	for _, r := range []TurnRequest{{Turn: 1, Text: "Can I leave a message?"}, {Turn: 2, Text: "It's Sam"}, {Turn: 2, Text: "It's Sam Taylor"}} {
		g.call(nil, c.Token, "POST", "/voice/turn", r)
	}
	got, _ := g.svc.store.GetCall(context.Background(), b.Scope(), c.CallID)
	if got.State.Name != "Sam Taylor" || got.State.Step != stepCallerID {
		t.Fatalf("state %+v", got.State)
	}
}

func TestPG_OnlyApprovedEntriesReachCallers(t *testing.T) {
	g := newRig(t)
	org, n := g.org(), num()
	who := g.user(org, model.RoleAdmin)
	b := g.business(org, "One", n, "We cover Leeds.")
	base := "/receptionist/businesses/" + b.ID.String()
	save := func(method, path string, body map[string]any) Entry {
		t.Helper()
		w := g.call(&who, "", method, base+path, body)
		if w.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		var e Entry
		_ = json.Unmarshal(w.Body.Bytes(), &e)
		return e
	}
	heard := func() string {
		t.Helper()
		c := g.ring(n)
		g.call(nil, c.Token, "POST", "/voice/turn", TurnRequest{Turn: 1, Text: "When do you close?"})
		return g.model.system()
	}
	e := save("POST", "/entries", map[string]any{"kind": "service", "title": "Drain clearing", "price_pence": 9000})
	if e.Approved || e.ApprovedBy != nil || strings.Contains(heard(), "Drain") {
		t.Fatalf("a draft was used: %+v", e)
	}
	body := map[string]any{"kind": "service", "title": "Drain clearing", "price_pence": 9000, "approved": true}
	e = save("PUT", "/entries/"+e.ID.String(), body)
	if !e.Approved || e.ApprovedBy == nil || *e.ApprovedBy != who.user || e.ApprovedAt == nil || !strings.Contains(heard(), "Drain clearing: we offer this. The price is £90.") {
		t.Fatalf("an approved service was not used: %+v\n%s", e, g.model.system())
	}
	// A change nobody approved takes it out of use.
	body["price_pence"] = 9900
	delete(body, "approved")
	if e = save("PUT", "/entries/"+e.ID.String(), body); e.Approved || strings.Contains(heard(), "Drain") {
		t.Fatalf("an unapproved change was used: %+v", e)
	}
	setup, err := g.svc.SetupOf(context.Background(), b.Scope())
	if err != nil || setup.Drafts != 1 {
		t.Fatalf("setup %+v %v", setup, err)
	}
	missing := map[string]bool{}
	for _, c := range setup.Checks {
		missing[c.Key] = !c.Done
	}
	if missing["number"] || missing["opening_hours"] || !missing["emergencies"] || !missing["holidays"] || !missing["services"] || !missing["transfer_number"] {
		t.Errorf("checklist %+v", setup.Checks)
	}
	// Settings survive a round trip, and a list is replaced whole.
	w := g.call(&who, "", "PUT", base, map[string]any{"emergency_info": "Turn off your stopcock.",
		"special_days": []map[string]any{{"date": "2026-12-25", "label": "Christmas Day", "closed": true}}})
	got, _ := g.svc.store.GetBusiness(context.Background(), b.Scope())
	if w.Code != 200 || got.EmergencyInfo != "Turn off your stopcock." || len(got.SpecialDays) != 1 || !got.SpecialDays[0].Closed || len(got.Hours) != 5 {
		t.Errorf("%d %+v", w.Code, got)
	}
	if w := g.call(&who, "", "PUT", base, map[string]any{"special_days": []map[string]any{{"date": "25 December"}}}); w.Code != 400 {
		t.Errorf("a bad date: %d", w.Code)
	}
}

// TestPG_FeatureFlag: in a workspace that is not named, the receptionist does
// not exist, even one that had it before.
func TestPG_FeatureFlag(t *testing.T) {
	g := newRig(t)
	on, off := g.org(), g.org()
	nOn, nOff := num(), num()
	g.business(on, "On", nOn, "x")
	b := g.business(off, "Off", nOff, "x")
	live := g.ring(nOff) // a call already under way when it is switched off
	whoOn, whoOff := g.user(on, model.RoleAdmin), g.user(off, model.RoleAdmin)
	agents := repository.NewAgentRepository(g.pool)
	ctx := context.Background()
	agentmodule.Register(Module(g.svc))
	g.svc.EnsureAgents(ctx, agents)
	g.svc.EnsureAgents(ctx, agents) // every boot
	had, _ := agents.FindBuiltin(ctx, off, model.BuiltinReceptionist)
	if had == nil {
		t.Fatal("no agent was made for a named workspace")
	}
	delete(g.svc.cfg.Orgs, off)

	never := g.newOrgNotNamed()
	g.svc.EnsureAgents(ctx, agents)
	var rows int
	_ = g.pool.QueryRow(ctx, `SELECT COUNT(*) FROM agents WHERE org_id=$1`, never).Scan(&rows)
	if rows != 0 {
		t.Errorf("an unnamed workspace got %d agents", rows)
	}
	_ = g.pool.QueryRow(ctx, `SELECT COUNT(*) FROM agents WHERE org_id=$1`, on).Scan(&rows)
	if rows != 1 {
		t.Errorf("two boots made %d agents", rows)
	}

	for org, want := range map[uuid.UUID]int{on: 1, off: 0} {
		list, err := agents.ListByOrg(ctx, org, model.PaginationParams{Page: 1, PerPage: 50}, repository.AgentListFilter{})
		if err != nil || len(list.Data) != want || int(list.Total) != want {
			t.Errorf("list: %+v %v; want %d", list, err, want)
		}
		found, _ := agents.FindBuiltin(ctx, org, model.BuiltinReceptionist)
		if (found != nil) != (want == 1) {
			t.Errorf("FindBuiltin = %v; want %d", found, want)
		}
		if got := len(agentmodule.Hidden(org)); got != 1-want {
			t.Errorf("hidden %d; want %d", got, 1-want)
		}
		if got := agentmodule.LimitedChatHints(org) != ""; got != (want == 1) {
			t.Errorf("chat hint shown = %v", got)
		}
	}
	if a, _ := agents.FindByID(ctx, had.ID); a != nil {
		t.Error("the hidden agent opens by its id")
	}
	if strings.Contains(agentmodule.ChatHints(), "eceptionist") {
		t.Error("every workspace's chat mentions the receptionist")
	}

	for _, p := range []string{"/status", "/usage", "/businesses", "/businesses/" + b.ID.String() + "/entries"} {
		if w := g.call(&whoOff, "", "GET", "/receptionist"+p, nil); w.Code != 404 {
			t.Errorf("switched off, GET %s = %d", p, w.Code)
		}
	}
	if w := g.call(&whoOff, "", "POST", "/receptionist/businesses", map[string]any{"name": "New"}); w.Code != 404 {
		t.Errorf("switched off, create = %d", w.Code)
	}
	if w := g.call(&whoOn, "", "GET", "/receptionist/status", nil); w.Code != 200 {
		t.Errorf("switched on, status = %d", w.Code)
	}
	if w := g.call(nil, serviceToken(audService, time.Minute), "POST", "/voice/calls", StartRequest{Dialled: nOff, ChannelID: uuid.NewString()}); w.Code != 404 {
		t.Errorf("switched off, a call was answered: %d", w.Code)
	}
	// The caller already on the line is not cut off mid-sentence.
	if w := g.call(nil, live.Token, "POST", "/voice/turn", TurnRequest{Turn: 1, Text: "When do you close?"}); w.Code != 200 {
		t.Errorf("the live call: %d", w.Code)
	}
}

func (g *rig) newOrgNotNamed() uuid.UUID {
	id := g.org()
	delete(g.svc.cfg.Orgs, id)
	return id
}

// "*" reaches workspaces nobody named, those made after the boot included.
func TestAllOrgs_everyWorkspaceHasIt(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	agents := repository.NewAgentRepository(g.pool)
	before := g.newOrgNotNamed()
	g.svc.cfg.AllOrgs = true
	agentmodule.Register(Module(g.svc))
	g.svc.EnsureAgents(ctx, agents)
	g.svc.EnsureAgents(ctx, agents) // every boot
	var rows int
	_ = g.pool.QueryRow(ctx, `SELECT COUNT(*) FROM agents WHERE org_id=$1 AND metadata->>'builtin'=$2`, before, model.BuiltinReceptionist).Scan(&rows)
	if rows != 1 {
		t.Errorf("two boots made %d agents; want 1", rows)
	}
	after := g.newOrgNotNamed()
	for _, org := range []uuid.UUID{before, after} {
		who := g.user(org, model.RoleAdmin)
		if w := g.call(&who, "", "GET", "/receptionist/status", nil); w.Code != 200 {
			t.Errorf("status = %d; want 200", w.Code)
		}
	}
	g.business(after, "Later", num(), "x")
	ids, err := g.svc.orgs(ctx, g.svc.store.OrgsWithBusiness)
	if err != nil || !slices.Contains(ids, after) || slices.Contains(ids, before) {
		t.Errorf("workspaces with calls to look after: %v %v", ids, err)
	}
	g.svc.cfg.On = false
	if ids, _ := g.svc.orgs(ctx, g.svc.store.OrgsWithBusiness); g.svc.Allowed(before) || len(ids) != 0 {
		t.Error("it is still on after being switched off")
	}
}

func TestConfig_OrgsAreNamedOneByOne(t *testing.T) {
	id := uuid.New()
	t.Setenv("RECEPTIONIST_ENABLED", "true")
	t.Setenv("RECEPTIONIST_VOICE_SECRET", testSecret)
	for v, n := range map[string]int{"": 0, "*": 0, "all": 0, uuid.Nil.String(): 0, " " + id.String() + " , nonsense": 1} {
		t.Setenv("RECEPTIONIST_ORGS", v)
		if c := LoadConfig(); len(c.Orgs) != n {
			t.Errorf("%q named %d workspaces; want %d", v, len(c.Orgs), n)
		} else if c.AllOrgs != (v == "*") {
			t.Errorf("%q: every workspace = %v", v, c.AllOrgs)
		}
	}
}
