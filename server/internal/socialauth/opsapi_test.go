package socialauth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const longCode = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// fakeOpsAPI answers /auth/me for the token "a.b.c" with me, and redeems
// longCode once for that token.
func fakeOpsAPI(t *testing.T, me string) Provider {
	t.Helper()
	redeemed := false
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/me", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer a.b.c" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(me))
	})
	mux.HandleFunc("/auth/saml/exchange", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Code string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if r.Method != http.MethodPost || in.Code != longCode || redeemed {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"This sign-in link has expired."}`))
			return
		}
		redeemed = true
		_, _ = w.Write([]byte(`{"success":true,"token":"a.b.c"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return NewOpsAPI(OpsAPIConfig{URL: srv.URL, FrontendURL: "https://app.example"}, srv.Client())
}

const verifiedMe = `{"user":{"uuid":"u-1","email":" Ada@Example.com ","email_verified":true,
	"first_name":"Ada","last_name":"Lovelace","active":true},"namespaces":[]}`

func TestOpsAPIProfile(t *testing.T) {
	p := fakeOpsAPI(t, verifiedMe)
	want := Profile{Subject: "u-1", Email: "ada@example.com", Name: "Ada Lovelace", EmailVerified: true}
	prof, err := p.ProfileFromCallback(context.Background(), Callback{Code: "a.b.c", State: "st8"})
	if err != nil || prof != want {
		t.Fatalf("token: profile = %+v, %v; want %+v", prof, err, want)
	}
	// A long token arrives as a one-time login code.
	prof, err = p.ProfileFromCallback(context.Background(), Callback{Code: longCode})
	if err != nil || prof != want {
		t.Fatalf("login code: profile = %+v, %v", prof, err)
	}
	if _, err = p.ProfileFromCallback(context.Background(), Callback{Code: longCode}); err == nil {
		t.Fatal("a login code works once")
	}
}

// Anyone can register an OpsAPI account under any address: only OpsAPI's
// email_verified may vouch for it, and an OpsAPI too old to send it doesn't.
func TestOpsAPIEmailIsVerifiedOnlyWhenOpsAPISaysSo(t *testing.T) {
	for name, me := range map[string]string{
		"false":   `{"user":{"uuid":"u-1","email":"ada@example.com","email_verified":false}}`,
		"missing": `{"user":{"uuid":"u-1","email":"ada@example.com"}}`,
		"odd":     `{"user":{"uuid":"u-1","email":"ada@example.com","email_verified":{"x":1}}}`,
	} {
		prof, err := fakeOpsAPI(t, me).ProfileFromCallback(context.Background(), Callback{Code: "a.b.c"})
		if err != nil || prof.EmailVerified || prof.Email != "ada@example.com" {
			t.Errorf("%s: profile = %+v, %v", name, prof, err)
		}
	}
}

func TestOpsAPIRefusals(t *testing.T) {
	p := fakeOpsAPI(t, verifiedMe)
	for name, code := range map[string]string{"empty": "", "rejected token": "x.y.z"} {
		if _, err := p.ProfileFromCallback(context.Background(), Callback{Code: code}); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := fakeOpsAPI(t, `{"user":{"email":"ada@example.com"}}`).
		ProfileFromCallback(context.Background(), Callback{Code: "a.b.c"}); err == nil {
		t.Error("no uuid: want an error")
	}
}

func TestOpsAPIAuthURLAndCallback(t *testing.T) {
	p := NewOpsAPI(OpsAPIConfig{URL: "https://opsapi.example", FrontendURL: "https://app.example"}, nil)
	u, _ := url.Parse(p.AuthURL("st8"))
	if u.Host != "opsapi.example" || u.Path != "/auth/signin" ||
		u.Query().Get("frontend_url") != "https://app.example" || u.Query().Get("from") != "st8" {
		t.Fatalf("auth URL = %s", u)
	}
	if got := p.RedirectURL(); got != "https://app.example/api/v1/auth/opsapi/callback" {
		t.Fatalf("redirect URL = %s", got)
	}
	q := url.Values{"token": {"a.b.c"}, "redirect": {"st8"}}
	if cb := ReadCallback(OpsAPI, q); cb != (Callback{Code: "a.b.c", State: "st8"}) {
		t.Fatalf("token callback = %+v", cb)
	}
	q = url.Values{"login_code": {longCode}, "redirect": {"st8"}}
	if cb := ReadCallback(OpsAPI, q); cb.Code != longCode || cb.State != "st8" {
		t.Fatalf("login code callback = %+v", cb)
	}
	q = url.Values{"code": {"c"}, "state": {"st8"}, "token": {"ignored"}}
	if cb := ReadCallback(LinkedIn, q); cb != (Callback{Code: "c", State: "st8"}) {
		t.Fatalf("oauth callback = %+v", cb)
	}
}

func TestLoadOpsAPIConfig(t *testing.T) {
	t.Setenv("OPSAPI_LOGIN_URL", "")
	if LoadOpsAPIConfig().Configured() {
		t.Fatal("off without OPSAPI_LOGIN_URL")
	}
	t.Setenv("OPSAPI_LOGIN_URL", "https://opsapi.example/")
	t.Setenv("FRONTEND_BASE_URL", "https://app.example/some/path")
	if c := LoadOpsAPIConfig(); c != (OpsAPIConfig{URL: "https://opsapi.example", FrontendURL: "https://app.example"}) {
		t.Fatalf("config = %+v (OpsAPI takes a bare origin)", c)
	}
	t.Setenv("OPSAPI_LOGIN_URL", "opsapi.example")
	if LoadOpsAPIConfig().Configured() || strings.Contains(LoadOpsAPIConfig().URL, "opsapi") {
		t.Fatal("a URL without a scheme is off, not guessed")
	}
}
