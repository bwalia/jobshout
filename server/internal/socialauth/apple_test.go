package socialauth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/jobshout/server/internal/appleauth"
)

type staticKeys struct{ k *rsa.PublicKey }

func (s staticKeys) Key(context.Context, string) (*rsa.PublicKey, error) { return s.k, nil }

func p8(t *testing.T) (string, *ecdsa.PrivateKey) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), k
}

type appleFixture struct {
	p        *appleProvider
	appleKey *rsa.PrivateKey
	teamKey  *ecdsa.PrivateKey
	idToken  func(r *http.Request) string // what the fake token endpoint returns
	form     url.Values
}

func newAppleFixture(t *testing.T) *appleFixture {
	t.Helper()
	pemKey, teamKey := p8(t)
	appleKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &appleFixture{appleKey: appleKey, teamKey: teamKey}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.form = r.Form
		if r.Form.Get("code") != "good" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": f.idToken(r)})
	}))
	t.Cleanup(srv.Close)
	prov, err := NewApple(AppleConfig{
		ServicesID: "uk.co.jobshout.web", TeamID: "TEAM123456", KeyID: "KEY1234567",
		PrivateKey: pemKey, RedirectURL: "https://app.example/api/v1/auth/apple/callback",
	}, staticKeys{&appleKey.PublicKey}, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	f.p = prov.(*appleProvider)
	f.p.tokenURL = srv.URL
	return f
}

func (f *appleFixture) sign(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "apple-kid"
	s, err := tok.SignedString(f.appleKey)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *appleFixture) claims(state string) jwt.MapClaims {
	now := time.Now()
	return jwt.MapClaims{
		"iss": appleauth.Issuer, "aud": "uk.co.jobshout.web", "sub": "001234.abc",
		"iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix(),
		"nonce": appleauth.HashNonce(state), "email": "Ada@PrivateRelay.AppleID.com", "email_verified": "true",
	}
}

func TestAppleProfile(t *testing.T) {
	f := newAppleFixture(t)
	f.idToken = func(*http.Request) string { return f.sign(t, f.claims("st8")) }
	prof, err := f.p.ProfileFromCallback(context.Background(), Callback{
		Code: "good", State: "st8", User: `{"name":{"firstName":"Ada","lastName":"Lovelace"},"email":"x@y.z"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := Profile{Subject: "001234.abc", Email: "ada@privaterelay.appleid.com", Name: "Ada Lovelace", EmailVerified: true}
	if prof != want {
		t.Fatalf("profile = %+v, want %+v", prof, want)
	}

	// The client secret is an ES256 JWT from the team key, for this Services ID.
	secret := f.form.Get("client_secret")
	tok, err := jwt.Parse(secret, func(*jwt.Token) (any, error) { return &f.teamKey.PublicKey, nil },
		jwt.WithValidMethods([]string{"ES256"}), jwt.WithAudience("https://appleid.apple.com"),
		jwt.WithIssuer("TEAM123456"), jwt.WithSubject("uk.co.jobshout.web"))
	if err != nil {
		t.Fatalf("client secret: %v", err)
	}
	if tok.Header["kid"] != "KEY1234567" {
		t.Fatalf("client secret kid = %v", tok.Header["kid"])
	}
	if f.form.Get("client_id") != "uk.co.jobshout.web" || f.form.Get("redirect_uri") != "https://app.example/api/v1/auth/apple/callback" {
		t.Fatalf("token form = %v", f.form)
	}
}

func TestAppleRejectsBadIDTokens(t *testing.T) {
	for name, mutate := range map[string]func(jwt.MapClaims){
		"nonce from another sign-in": func(c jwt.MapClaims) { c["nonce"] = appleauth.HashNonce("other") },
		"no nonce":                   func(c jwt.MapClaims) { delete(c, "nonce") },
		"other app's audience":       func(c jwt.MapClaims) { c["aud"] = "com.someone.else" },
		"wrong issuer":               func(c jwt.MapClaims) { c["iss"] = "https://evil.example" },
		"expired":                    func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Minute).Unix() },
	} {
		t.Run(name, func(t *testing.T) {
			f := newAppleFixture(t)
			f.idToken = func(*http.Request) string {
				c := f.claims("st8")
				mutate(c)
				return f.sign(t, c)
			}
			if _, err := f.p.ProfileFromCallback(context.Background(), Callback{Code: "good", State: "st8"}); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

func TestAppleTokenError(t *testing.T) {
	f := newAppleFixture(t)
	_, err := f.p.ProfileFromCallback(context.Background(), Callback{Code: "expired", State: "st8"})
	if err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("err = %v", err)
	}
}

func TestAppleUnverifiedOrMissingEmail(t *testing.T) {
	for name, mutate := range map[string]func(jwt.MapClaims){
		"unverified": func(c jwt.MapClaims) { c["email_verified"] = "false" },
		"no email":   func(c jwt.MapClaims) { delete(c, "email") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newAppleFixture(t)
			f.idToken = func(*http.Request) string { c := f.claims("st8"); mutate(c); return f.sign(t, c) }
			prof, err := f.p.ProfileFromCallback(context.Background(), Callback{Code: "good", State: "st8"})
			if err != nil {
				t.Fatal(err)
			}
			if prof.EmailVerified {
				t.Fatalf("profile = %+v, want unverified", prof)
			}
		})
	}
}

func TestAppleAuthURL(t *testing.T) {
	f := newAppleFixture(t)
	u, _ := url.Parse(f.p.AuthURL("st8"))
	q := u.Query()
	if u.Host != "appleid.apple.com" || q.Get("response_mode") != "form_post" || q.Get("scope") != "name email" ||
		q.Get("client_id") != "uk.co.jobshout.web" || q.Get("state") != "st8" || q.Get("nonce") != appleauth.HashNonce("st8") {
		t.Fatalf("auth url = %s", u)
	}
	if q.Has("client_secret") {
		t.Fatal("secret in the consent URL")
	}
}

func TestAppleBadKeyAndConfig(t *testing.T) {
	if _, err := NewApple(AppleConfig{PrivateKey: "not a key"}, nil, nil); err == nil {
		t.Fatal("accepted a non-PEM key")
	}
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(rsaKey)
	if _, err := NewApple(AppleConfig{PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))}, nil, nil); err == nil {
		t.Fatal("accepted an RSA key")
	}

	pemKey, _ := p8(t)
	t.Setenv("APPLE_SERVICES_ID", "uk.co.jobshout.web")
	t.Setenv("APPLE_TEAM_ID", "T")
	t.Setenv("APPLE_KEY_ID", "K")
	t.Setenv("APPLE_PRIVATE_KEY", strings.ReplaceAll(pemKey, "\n", `\n`)) // one-line secret form
	t.Setenv("FRONTEND_BASE_URL", "https://int.example")
	t.Setenv("APPLE_WEB_SIGNIN_ENABLED", "")
	if LoadAppleConfig().Configured() {
		t.Fatal("on without APPLE_WEB_SIGNIN_ENABLED")
	}
	t.Setenv("APPLE_WEB_SIGNIN_ENABLED", "true")
	c := LoadAppleConfig()
	if !c.Configured() || c.RedirectURL != "https://int.example/api/v1/auth/apple/callback" {
		t.Fatalf("config = %+v", c)
	}
	if _, err := NewApple(c, nil, nil); err != nil {
		t.Fatalf("escaped-newline key rejected: %v", err)
	}
}

func TestAppleUserName(t *testing.T) {
	for raw, want := range map[string]string{
		"": "", "not json": "", `{"name":{"firstName":" Ada "}}`: "Ada",
		`{"name":{"firstName":"Ada","lastName":"Lovelace"}}`: "Ada Lovelace",
	} {
		if got := appleUserName(raw); got != want {
			t.Errorf("appleUserName(%q) = %q, want %q", raw, got, want)
		}
	}
}
