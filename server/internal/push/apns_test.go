package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func p8(t *testing.T) ([]byte, *ecdsa.PrivateKey) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), k
}

func TestAPNs(t *testing.T) {
	raw, key := p8(t)
	var h http.Header
	var path string
	var body map[string]any
	status, reply := http.StatusOK, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, path = r.Header, r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	defer srv.Close()
	a, err := NewAPNs(raw, "KID", "TEAM", "com.jobshout.app.dev")
	if err != nil {
		t.Fatal(err)
	}
	a.base = srv.URL

	if err := a.Push(context.Background(), APNsPush{Token: "abc", VoIP: true, Payload: map[string]string{"call": "1"}}); err != nil {
		t.Fatal(err)
	}
	if path != "/3/device/abc" || body["call"] != "1" || h.Get("apns-push-type") != "voip" || h.Get("apns-topic") != "com.jobshout.app.dev.voip" ||
		h.Get("apns-priority") != "10" || h.Get("apns-expiration") != "0" {
		t.Errorf("%s %v %v", path, h, body)
	}
	login := h.Get("Authorization")
	tok, err := jwt.Parse(login[len("bearer "):], func(*jwt.Token) (any, error) { return &key.PublicKey, nil }, jwt.WithValidMethods([]string{"ES256"}))
	if err != nil || tok.Header["kid"] != "KID" || tok.Claims.(jwt.MapClaims)["iss"] != "TEAM" {
		t.Errorf("login: %v %v", tok, err)
	}

	if err := a.Push(context.Background(), APNsPush{Token: "abc", TTL: time.Hour}); err != nil {
		t.Fatal(err)
	}
	until, _ := strconv.ParseInt(h.Get("apns-expiration"), 10, 64)
	if h.Get("apns-push-type") != "alert" || h.Get("apns-topic") != "com.jobshout.app.dev" || time.Until(time.Unix(until, 0)) < 50*time.Minute {
		t.Errorf("%v", h)
	}
	if h.Get("Authorization") != login {
		t.Error("signed in again at once: Apple refuses that")
	}

	for _, x := range []struct {
		status int
		reply  string
		gone   bool
	}{
		{410, `{"reason":"Unregistered"}`, true},
		{400, `{"reason":"BadDeviceToken"}`, true},
		{400, `{"reason":"DeviceTokenNotForTopic"}`, false},
		{403, `{"reason":"InvalidProviderToken"}`, false},
		{500, ``, false},
	} {
		status, reply = x.status, x.reply
		if err := a.Push(context.Background(), APNsPush{Token: "abc"}); err == nil || errors.Is(err, ErrUnregistered) != x.gone {
			t.Errorf("%+v: %v", x, err)
		}
	}
}

func TestLoadAPNs(t *testing.T) {
	raw, _ := p8(t)
	for _, x := range []struct {
		key, id, team, topic string
		on, ok               bool
	}{
		{"", "", "", "", false, true},
		{string(raw), "K", "T", "x", true, true},
		{string(raw), "K", "T", "", false, false},
		{"nonsense", "K", "T", "x", false, false},
	} {
		t.Setenv("APNS_KEY", x.key)
		t.Setenv("APNS_KEY_ID", x.id)
		t.Setenv("APNS_TEAM_ID", x.team)
		t.Setenv("APNS_TOPIC", x.topic)
		if a, err := LoadAPNs(); (a != nil) != x.on || (err == nil) != x.ok {
			t.Errorf("%q: %v", x.topic, err)
		}
	}
}
