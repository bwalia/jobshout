package phone

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // what the TURN server's shared-secret logins use
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
)

// turnTTL is how long a TURN login works. It outlasts any call we expect, as a
// call that moves to another network signs in again.
const turnTTL = 4 * time.Hour

// minTURNSecret is the least length of the secret shared with the TURN server.
const minTURNSecret = 32

// ICE is what a browser needs to reach the other one.
type ICE struct {
	Servers []ICEServer `json:"servers"`
	// Relay: only through the TURN server, so neither side learns the other's
	// address. Otherwise it is used only when there is no direct way.
	Relay bool `json:"relay,omitempty"`
}

// ICEServer is a TURN server with a login, as RTCPeerConnection takes it.
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username"`
	Credential string   `json:"credential"`
}

// TURN hands out short-lived logins for our TURN server (deploy/turn). Nil is
// no TURN server: calls then only work where the browsers reach each other.
type TURN struct {
	urls        []string
	secret      string
	relayGuests bool
}

// LoadTURN reads PHONE_TURN_*. It is nil unless PHONE_TURN_ENABLED is true.
func LoadTURN() (*TURN, error) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("PHONE_TURN_ENABLED")), "true") {
		return nil, nil
	}
	t := &TURN{
		secret:      strings.TrimSpace(os.Getenv("PHONE_TURN_SECRET")),
		relayGuests: strings.EqualFold(strings.TrimSpace(os.Getenv("PHONE_TURN_RELAY_GUESTS")), "true"),
	}
	if len(t.secret) < minTURNSecret {
		return nil, fmt.Errorf("PHONE_TURN_SECRET needs %d characters or more", minTURNSecret)
	}
	for _, u := range strings.Split(os.Getenv("PHONE_TURN_URLS"), ",") {
		if u = strings.TrimSpace(u); u == "" {
			continue
		}
		if !strings.HasPrefix(u, "turn:") && !strings.HasPrefix(u, "turns:") {
			return nil, fmt.Errorf("PHONE_TURN_URLS: %q does not begin with turn: or turns:", u)
		}
		t.urls = append(t.urls, u)
	}
	if len(t.urls) == 0 {
		return nil, errors.New("PHONE_TURN_URLS is empty")
	}
	return t, nil
}

// ice is a new login. The name in it says nothing about who is calling.
func (t *TURN) ice(guest bool, now time.Time) *ICE {
	if t == nil {
		return nil
	}
	user := fmt.Sprintf("%d:%s", now.Add(turnTTL).Unix(), uuid.NewString())
	mac := hmac.New(sha1.New, []byte(t.secret))
	mac.Write([]byte(user))
	return &ICE{
		Servers: []ICEServer{{URLs: t.urls, Username: user, Credential: base64.StdEncoding.EncodeToString(mac.Sum(nil))}},
		Relay:   guest && t.relayGuests,
	}
}
