package push

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	apnsProduction = "https://api.push.apple.com"
	apnsSandbox    = "https://api.sandbox.push.apple.com"
	// Apple refuses a login older than an hour, and one renewed more often than
	// every 20 minutes.
	apnsLogin = 45 * time.Minute
)

// APNs sends to iPhones with a token signing key (.p8), which works for every
// app of the team, on both of Apple's gateways and for calls.
type APNs struct {
	keyID, teamID string
	// topic is the bundle id of the app that talks to this server.
	topic  string
	key    *ecdsa.PrivateKey
	client *http.Client
	// base replaces Apple's gateways in tests.
	base string

	mu     sync.Mutex
	login  string
	signed time.Time
}

// APNsPush is one push as Apple takes it.
type APNsPush struct {
	Token   string
	Sandbox bool
	// VoIP wakes the app to ring. The app must then show a call, every time, or
	// iOS stops waking it.
	VoIP    bool
	Payload any
	// TTL is how long it is worth delivering. Zero is now or never.
	TTL time.Duration
}

// LoadAPNs reads APNS_KEY (the .p8 file's contents), APNS_KEY_ID, APNS_TEAM_ID
// and APNS_TOPIC. With no key it returns nil and no error.
func LoadAPNs() (*APNs, error) {
	raw := strings.TrimSpace(os.Getenv("APNS_KEY"))
	if raw == "" {
		return nil, nil
	}
	return NewAPNs([]byte(raw), os.Getenv("APNS_KEY_ID"), os.Getenv("APNS_TEAM_ID"), os.Getenv("APNS_TOPIC"))
}

// NewAPNs builds a sender from a .p8 key.
func NewAPNs(p8 []byte, keyID, teamID, topic string) (*APNs, error) {
	key, err := jwt.ParseECPrivateKeyFromPEM(p8)
	if err != nil {
		return nil, errors.New("apns: APNS_KEY is not the contents of a .p8 key") // never the key
	}
	a := &APNs{keyID: strings.TrimSpace(keyID), teamID: strings.TrimSpace(teamID), topic: strings.TrimSpace(topic), key: key,
		client: &http.Client{Timeout: 10 * time.Second}}
	if a.keyID == "" || a.teamID == "" || a.topic == "" {
		return nil, errors.New("apns: APNS_KEY_ID, APNS_TEAM_ID and APNS_TOPIC are needed as well")
	}
	return a, nil
}

// Push delivers one push. ErrUnregistered means the token is no longer good.
func (a *APNs) Push(ctx context.Context, p APNsPush) error {
	login, err := a.bearer()
	if err != nil {
		return err
	}
	body, err := json.Marshal(p.Payload)
	if err != nil {
		return fmt.Errorf("apns: payload: %w", err)
	}
	base := apnsProduction
	if p.Sandbox {
		base = apnsSandbox
	}
	if a.base != "" {
		base = a.base
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/3/device/"+url.PathEscape(p.Token), bytes.NewReader(body))
	if err != nil {
		return errors.New("apns: bad device token")
	}
	kind, topic := "alert", a.topic
	if p.VoIP {
		kind, topic = "voip", a.topic+".voip"
	}
	expires := "0"
	if p.TTL > 0 {
		expires = strconv.FormatInt(time.Now().Add(p.TTL).Unix(), 10)
	}
	req.Header.Set("Authorization", "bearer "+login)
	req.Header.Set("Apns-Push-Type", kind)
	req.Header.Set("Apns-Topic", topic)
	req.Header.Set("Apns-Priority", "10")
	req.Header.Set("Apns-Expiration", expires)
	res, err := a.client.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err // the address holds the device token
		}
		return fmt.Errorf("apns: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusOK {
		return nil
	}
	var why struct{ Reason string }
	_ = json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&why)
	// Not DeviceTokenNotForTopic: that is a wrong APNS_TOPIC, and must not cost
	// everyone their token.
	if res.StatusCode == http.StatusGone || why.Reason == "BadDeviceToken" {
		return ErrUnregistered
	}
	if why.Reason == "ExpiredProviderToken" {
		a.mu.Lock()
		a.login = ""
		a.mu.Unlock()
	}
	return fmt.Errorf("apns: HTTP %d: %s", res.StatusCode, why.Reason)
}

func (a *APNs) bearer() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if a.login != "" && now.Sub(a.signed) < apnsLogin {
		return a.login, nil
	}
	t := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{"iss": a.teamID, "iat": now.Unix()})
	t.Header["kid"] = a.keyID
	s, err := t.SignedString(a.key)
	if err != nil {
		return "", errors.New("apns: signing the login")
	}
	a.login, a.signed = s, now
	return s, nil
}
