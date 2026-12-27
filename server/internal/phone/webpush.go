package phone

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// maxBrowsers is how many browsers ring for one person: the newest ones.
const maxBrowsers = 10

// pushHosts are the push services of the browsers. The address a browser
// registers comes from its page, so the server must not send just anywhere.
var pushHosts = []string{"fcm.googleapis.com", ".push.services.mozilla.com", ".push.apple.com", ".notify.windows.com"}

// Browser is one that rings while JobShout is closed, as PushSubscription
// describes itself.
type Browser = webpush.Subscription

// WebPush rings people's browsers while JobShout is closed in them.
type WebPush struct {
	pool            *pgxpool.Pool
	public, private string
	contact         string
	client          *http.Client
	allowed         func(*url.URL) bool
	log             *zap.Logger
}

// LoadWebPush reads PHONE_WEB_PUSH_*. It is nil unless
// PHONE_WEB_PUSH_ENABLED is true.
func LoadWebPush(pool *pgxpool.Pool, log *zap.Logger) (*WebPush, error) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("PHONE_WEB_PUSH_ENABLED")), "true") {
		return nil, nil
	}
	contact := strings.TrimSpace(os.Getenv("PHONE_WEB_PUSH_CONTACT"))
	if !strings.HasPrefix(contact, "https://") {
		return nil, errors.New("PHONE_WEB_PUSH_CONTACT must be our https address, for the push services to know who is sending")
	}
	private, public, err := pushKeys(os.Getenv("PHONE_WEB_PUSH_KEY"))
	if err != nil {
		return nil, err
	}
	return &WebPush{pool: pool, public: public, private: private, contact: contact, allowed: knownPushHost, log: log,
		client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// pushKeys takes 32 random bytes in base64 and works out the public half.
func pushKeys(raw string) (private, public string, err error) {
	raw = strings.TrimRight(strings.NewReplacer("+", "-", "/", "_").Replace(strings.TrimSpace(raw)), "=")
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err == nil {
		var k *ecdh.PrivateKey
		if k, err = ecdh.P256().NewPrivateKey(b); err == nil {
			return raw, base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()), nil
		}
	}
	return "", "", errors.New("PHONE_WEB_PUSH_KEY must be 32 random bytes in base64 (openssl rand -base64 32)")
}

func knownPushHost(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	h := strings.ToLower(u.Hostname())
	for _, k := range pushHosts {
		if h == k || (k[0] == '.' && strings.HasSuffix(h, k)) {
			return true
		}
	}
	return false
}

// Add makes a browser ring for someone, and for nobody else.
func (p *WebPush) Add(ctx context.Context, user uuid.UUID, b Browser) error {
	u, err := url.Parse(b.Endpoint)
	key, keyErr := base64.RawURLEncoding.DecodeString(strings.TrimRight(b.Keys.P256dh, "="))
	if keyErr == nil {
		_, keyErr = ecdh.P256().NewPublicKey(key)
	}
	auth, authErr := base64.RawURLEncoding.DecodeString(strings.TrimRight(b.Keys.Auth, "="))
	if err != nil || len(b.Endpoint) > 1000 || !p.allowed(u) || keyErr != nil || authErr != nil || len(auth) != 16 {
		return errBrowser
	}
	_, err = p.pool.Exec(ctx, `INSERT INTO phone_web_push (endpoint, user_id, p256dh, auth) VALUES ($1, $2, $3, $4)
		ON CONFLICT (endpoint) DO UPDATE SET user_id=$2, p256dh=$3, auth=$4, created_at=NOW()`, b.Endpoint, user, b.Keys.P256dh, b.Keys.Auth)
	if err == nil {
		_, err = p.pool.Exec(ctx, `DELETE FROM phone_web_push WHERE user_id=$1 AND endpoint NOT IN
			(SELECT endpoint FROM phone_web_push WHERE user_id=$1 ORDER BY created_at DESC LIMIT $2)`, user, maxBrowsers)
	}
	if err != nil {
		return fmt.Errorf("phone: adding a browser: %w", err)
	}
	return nil
}

// Remove stops a browser of someone's from ringing.
func (p *WebPush) Remove(ctx context.Context, user uuid.UUID, endpoint string) error {
	if _, err := p.pool.Exec(ctx, `DELETE FROM phone_web_push WHERE user_id=$1 AND endpoint=$2`, user, endpoint); err != nil {
		return fmt.Errorf("phone: removing a browser: %w", err)
	}
	return nil
}

// Reachable is who of a workspace has a browser that rings while closed.
func (p *WebPush) Reachable(ctx context.Context, org uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := p.pool.Query(ctx, `SELECT DISTINCT u.id FROM phone_web_push b JOIN users u ON u.id = b.user_id WHERE u.org_id = $1`, org)
	if err != nil {
		return nil, fmt.Errorf("phone: reachable: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	out := map[uuid.UUID]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

// Send tells all of someone's browsers. ttl is how long it is worth delivering.
func (p *WebPush) Send(ctx context.Context, user uuid.UUID, n Notice, ttl time.Duration) {
	rows, err := p.pool.Query(ctx, `SELECT endpoint, p256dh, auth FROM phone_web_push WHERE user_id = $1`, user)
	if err != nil {
		p.log.Error("phone: finding browsers to ring", zap.Error(err))
		return
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (b Browser, err error) {
		return b, row.Scan(&b.Endpoint, &b.Keys.P256dh, &b.Keys.Auth)
	})
	if err != nil {
		p.log.Error("phone: finding browsers to ring", zap.Error(err))
		return
	}
	body, _ := json.Marshal(n)
	for _, b := range all {
		go func() {
			gone, err := p.send(ctx, b, slices.Clone(body), ttl) // the library writes into it
			if gone {
				err = p.Remove(ctx, user, b.Endpoint)
			}
			if err != nil {
				// Not the address: whoever has it can send to that browser.
				p.log.Warn("phone: ringing a browser", zap.String("kind", n.Kind), zap.Error(scrub(err)))
			}
		}()
	}
}

func (p *WebPush) send(ctx context.Context, b Browser, body []byte, ttl time.Duration) (gone bool, err error) {
	res, err := webpush.SendNotificationWithContext(ctx, body, &b, &webpush.Options{
		HTTPClient: p.client, Subscriber: p.contact, TTL: int(ttl.Seconds()), Urgency: webpush.UrgencyHigh,
		VAPIDPublicKey: p.public, VAPIDPrivateKey: p.private, RecordSize: 2048,
	})
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return true, nil
	case res.StatusCode >= 300:
		why, _ := io.ReadAll(io.LimitReader(res.Body, 200))
		return false, fmt.Errorf("push service: HTTP %d: %s", res.StatusCode, why)
	}
	return false, nil
}

func scrub(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}
