package phone

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/database"
)

type waker struct {
	who  map[uuid.UUID]bool
	sent chan Notice
}

func (w waker) Reachable(context.Context, uuid.UUID) (map[uuid.UUID]bool, error) { return w.who, nil }
func (w waker) Send(_ context.Context, _ uuid.UUID, n Notice, _ time.Duration)   { w.sent <- n }

func (w waker) next(t *testing.T, kind string) Notice {
	t.Helper()
	select {
	case n := <-w.sent:
		if n.Kind != kind {
			t.Fatalf("sent %+v; want %s", n, kind)
		}
		return n
	case <-time.After(3 * time.Second):
		t.Fatalf("no %s was sent", kind)
		return Notice{}
	}
}

func TestWake(t *testing.T) {
	r := newRig(t, 100*time.Millisecond)
	w := waker{map[uuid.UUID]bool{r.b: true}, make(chan Notice, 9)}
	r.h.hub.Wake(w)
	if !r.h.Free(r.org, r.b) || r.h.Free(r.org, r.alien) {
		t.Error("who the AI can put callers through to is wrong")
	}
	a := r.tab(r.a)

	// Closed: it rings on past the usual time until they open JobShout.
	a.say(message{Type: "call", To: r.b})
	id := a.hear("calling").Call
	if n := w.next(t, noticeCall); n.Call != id || n.Name != r.a.String()[:4] {
		t.Errorf("%+v", n)
	}
	time.Sleep(200 * time.Millisecond)
	b := r.tab(r.b)
	if in := b.hear("incoming"); in.Call != id || in.With.ID != r.a {
		t.Errorf("%+v", in)
	}
	b.say(message{Type: "accept", Call: id})
	b.hear("accepted")
	w.next(t, noticeOver)
	b.say(message{Type: "hangup", Call: id})
	r.saved(id, saved{statusEnded, reasonHungUp})
	select {
	case n := <-w.sent:
		t.Errorf("sent %+v after an answered call", n)
	case <-time.After(50 * time.Millisecond):
	}

	// Open: closed browsers ring as well, for the usual time, then say missed.
	a.hear("accepted")
	a.hear("ended")
	a.say(message{Type: "call", To: r.b})
	id = a.hear("calling").Call
	w.next(t, noticeCall)
	b.hear("ended") // of the first call
	b.hear("incoming")
	w.next(t, noticeMissed)
	r.saved(id, saved{statusMissed, reasonNoAnswer})
}

func TestWake_closedWhileRinging(t *testing.T) {
	r := newRig(t, time.Minute)
	w := waker{map[uuid.UUID]bool{r.b: true}, make(chan Notice, 9)}
	r.h.hub.Wake(w)
	a, b := r.tab(r.a), r.tab(r.b)
	a.say(message{Type: "call", To: r.b})
	id := a.hear("calling").Call
	b.hear("incoming")
	b.ws.Close()
	r.until(func() bool { return r.count(r.b) == 0 })
	b = r.tab(r.b)
	b.hear("incoming")
	w.next(t, noticeCall)
	b.say(message{Type: "reject", Call: id})
	w.next(t, noticeOver)
	r.saved(id, saved{statusRejected, ""})
}

// phoneBrowser is a browser's side: its keys, and reading what it is sent.
type phoneBrowser struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newBrowser(t *testing.T, endpoint string) (phoneBrowser, Browser) {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b := phoneBrowser{k, make([]byte, 16)}
	_, _ = rand.Read(b.auth)
	var s Browser
	s.Endpoint, s.Keys.Auth = endpoint, base64.RawURLEncoding.EncodeToString(b.auth)
	s.Keys.P256dh = base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes())
	return b, s
}

func (b phoneBrowser) read(t *testing.T, body []byte) (n Notice) {
	t.Helper()
	salt, from, text := body[:16], body[21:21+65], body[21+65:]
	pub, err := ecdh.P256().NewPublicKey(from)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := b.key.ECDH(pub)
	derive := func(secret, salt []byte, info string, n int) []byte {
		out, err := hkdf.Key(sha256.New, secret, salt, info, n)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	ikm := derive(shared, b.auth, "WebPush: info\x00"+string(b.key.PublicKey().Bytes())+string(from), 32)
	block, _ := aes.NewCipher(derive(ikm, salt, "Content-Encoding: aes128gcm\x00", 16))
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, derive(ikm, salt, "Content-Encoding: nonce\x00", 12), text, nil)
	if err != nil {
		t.Fatalf("the browser could not read it: %v", err)
	}
	if err := json.Unmarshal(plain[:strings.LastIndexByte(string(plain), 2)], &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLoadWebPush(t *testing.T) {
	t.Setenv("PHONE_WEB_PUSH_ENABLED", "")
	if p, err := LoadWebPush(nil, zap.NewNop()); p != nil || err != nil {
		t.Errorf("on without being asked: %v", err)
	}
	t.Setenv("PHONE_WEB_PUSH_ENABLED", "true")
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	good := base64.StdEncoding.EncodeToString(raw)
	for _, x := range []struct {
		key, contact string
		ok           bool
	}{{good, "https://x.example", true}, {good, "", false}, {"", "https://x.example", false}, {good[:20], "https://x.example", false}} {
		t.Setenv("PHONE_WEB_PUSH_KEY", x.key)
		t.Setenv("PHONE_WEB_PUSH_CONTACT", x.contact)
		if p, err := LoadWebPush(nil, zap.NewNop()); (p != nil) != x.ok || (err == nil) != x.ok {
			t.Errorf("%+v: %v", x, err)
		}
	}
}

func TestKnownPushHost(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/x":                true,
		"https://updates.push.services.mozilla.com/wpush/v2/x": true,
		"https://web.push.apple.com/x":                         true,
		"https://db5p.notify.windows.com/w/?token=x":           true,
		"http://fcm.googleapis.com/x":                          false,
		"https://fcm.googleapis.com:8443/x":                    false,
		"https://fcm.googleapis.com@10.0.0.1/x":                false,
		"https://x@fcm.googleapis.com/x":                       false,
		"https://fcm.googleapis.com.evil.example/x":            false,
		"https://evilpush.apple.com/x":                         false,
		"https://jobshout-voice.int.svc.cluster.local:8775/x":  false,
		"https://169.254.169.254/latest/meta-data":             false,
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if knownPushHost(u) != want {
			t.Errorf("%s: want %v", raw, want)
		}
	}
}

// testDB is a new database with one workspace and two people in it.
// PLATFORM_TEST_DATABASE_URL must be able to create databases.
func testDB(t *testing.T) (pool *pgxpool.Pool, org, a, b uuid.UUID) {
	t.Helper()
	dsn := os.Getenv("PLATFORM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PLATFORM_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	name := "platform_test_" + uuid.NewString()[:8]
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	c, _ := pgxpool.ParseConfig(dsn)
	c.ConnConfig.Database = name
	if pool, err = pgxpool.NewWithConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	for range 2 {
		if err := database.RunMigrations(ctx, pool, "../../migrations", zap.NewNop()); err != nil {
			t.Fatal(err)
		}
	}
	org, a, b = uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'x', $2)`, org, org.String()); err != nil {
		t.Fatal(err)
	}
	for _, u := range []uuid.UUID{a, b} {
		if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, password, full_name, org_id) VALUES ($1, $2, '', 'x', $3)`, u, u.String()+"@test.example", org); err != nil {
			t.Fatal(err)
		}
	}
	return pool, org, a, b
}

func TestWebPush(t *testing.T) {
	ctx := context.Background()
	pool, org, a, b := testDB(t)

	type got struct {
		path string
		h    http.Header
		body []byte
	}
	in := make(chan got, 20)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		in <- got{r.URL.Path, r.Header, body}
		if r.URL.Path == "/gone" {
			w.WriteHeader(http.StatusGone)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer service.Close()
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	private, public, err := pushKeys(base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		t.Fatal(err)
	}
	p := &WebPush{pool: pool, public: public, private: private, contact: "https://x.example", client: service.Client(), allowed: knownPushHost, log: zap.NewNop()}
	reads, one := newBrowser(t, service.URL+"/one")
	if err := p.Add(ctx, a, one); !errors.Is(err, errBrowser) {
		t.Fatalf("an address of nobody's push service was taken: %v", err)
	}
	p.allowed = func(*url.URL) bool { return true }
	bad := one
	bad.Keys.P256dh = "AAAA"
	if err := p.Add(ctx, a, bad); !errors.Is(err, errBrowser) {
		t.Errorf("a bad key was taken: %v", err)
	}
	_, gone := newBrowser(t, service.URL+"/gone")
	for _, x := range []Browser{one, one, gone} {
		if err := p.Add(ctx, a, x); err != nil {
			t.Fatal(err)
		}
	}
	reach := func(org uuid.UUID, want ...uuid.UUID) {
		t.Helper()
		who, err := p.Reachable(ctx, org)
		if err != nil || len(who) != len(want) {
			t.Errorf("%v %v", who, err)
		}
		for _, u := range want {
			if !who[u] {
				t.Errorf("%s is missing", u)
			}
		}
	}
	reach(org, a)
	reach(uuid.New())

	want := Notice{Kind: noticeCall, Call: uuid.New(), Name: "Gäil", AI: true}
	p.Send(ctx, a, want, wakeRing)
	for range 2 {
		g := <-in
		if g.path == "/gone" {
			continue
		}
		if n := reads.read(t, g.body); n != want {
			t.Errorf("%+v", n)
		}
		if g.h.Get("TTL") != "45" || g.h.Get("Urgency") != "high" || !strings.HasPrefix(g.h.Get("Authorization"), "vapid t=") || !strings.HasSuffix(g.h.Get("Authorization"), "k="+public) {
			t.Errorf("%v", g.h)
		}
	}
	count := func(u uuid.UUID) (n int) {
		_ = pool.QueryRow(ctx, `SELECT count(*) FROM phone_web_push WHERE user_id=$1`, u).Scan(&n)
		return n
	}
	for end := time.Now().Add(3 * time.Second); count(a) != 1 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if count(a) != 1 {
		t.Error("a browser that is gone was kept")
	}

	// Ben signs in on Asha's computer: it rings for him only.
	if err := p.Add(ctx, b, one); err != nil {
		t.Fatal(err)
	}
	reach(org, b)
	_ = p.Remove(ctx, a, one.Endpoint) // not hers any more
	reach(org, b)
	for i := range maxBrowsers + 3 {
		_, x := newBrowser(t, service.URL+"/"+string(rune('a'+i)))
		if err := p.Add(ctx, a, x); err != nil {
			t.Fatal(err)
		}
	}
	if count(a) != maxBrowsers {
		t.Errorf("%d browsers", count(a))
	}
	if err := p.Remove(ctx, b, one.Endpoint); err != nil {
		t.Fatal(err)
	}
	reach(org, a)
}
