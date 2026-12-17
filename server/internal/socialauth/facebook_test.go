package socialauth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func fakeGraph(t *testing.T, me string) *facebookProvider {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v23.0/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("code") != "good" || q.Get("client_secret") != "sec" ||
			q.Get("redirect_uri") != "https://app.example/api/v1/auth/facebook/callback" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Invalid verification code format.","type":"OAuthException","code":100}}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"utok","token_type":"bearer","expires_in":5183944}`))
	})
	mux.HandleFunc("/v23.0/me", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mac := hmac.New(sha256.New, []byte("sec"))
		mac.Write([]byte("utok"))
		if q.Get("access_token") != "utok" || q.Get("appsecret_proof") != hex.EncodeToString(mac.Sum(nil)) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Invalid appsecret_proof","type":"GraphMethodException","code":100}}`))
			return
		}
		if !strings.Contains(q.Get("fields"), "email") {
			t.Errorf("fields = %q", q.Get("fields"))
		}
		_, _ = w.Write([]byte(me))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	p := NewFacebook(FacebookConfig{Config: Config{ClientID: "app", ClientSecret: "sec",
		RedirectURL: "https://app.example/api/v1/auth/facebook/callback"}}, srv.Client()).(*facebookProvider)
	p.graphURL = srv.URL + "/v23.0"
	return p
}

func TestFacebookProfile(t *testing.T) {
	p := fakeGraph(t, `{"id":"1029","name":"Ada Lovelace","email":"Ada@Example.com",
		"picture":{"data":{"url":"https://lookaside.fbsbx.com/a.jpg","is_silhouette":false}}}`)
	prof, err := p.ProfileFromCallback(context.Background(), Callback{Code: "good", State: "s"})
	if err != nil {
		t.Fatal(err)
	}
	want := Profile{Subject: "1029", Name: "Ada Lovelace", Email: "ada@example.com",
		Picture: "https://lookaside.fbsbx.com/a.jpg", EmailVerified: true}
	if prof != want {
		t.Fatalf("profile = %+v, want %+v", prof, want)
	}
}

// Graph omits email when the person has no confirmed one (phone sign-ups).
func TestFacebookNoEmailIsUnverified(t *testing.T) {
	p := fakeGraph(t, `{"id":"1029","name":"Ada","picture":{"data":{"url":"https://x/default.jpg","is_silhouette":true}}}`)
	prof, err := p.ProfileFromCallback(context.Background(), Callback{Code: "good"})
	if err != nil {
		t.Fatal(err)
	}
	if prof.EmailVerified || prof.Email != "" || prof.Picture != "" {
		t.Fatalf("profile = %+v, want no email, unverified, no silhouette picture", prof)
	}
}

func TestFacebookErrors(t *testing.T) {
	p := fakeGraph(t, `{"name":"no id"}`)
	if _, err := p.ProfileFromCallback(context.Background(), Callback{Code: "bad"}); err == nil ||
		!strings.Contains(err.Error(), "Invalid verification code") {
		t.Fatalf("token error = %v", err)
	}
	if _, err := p.ProfileFromCallback(context.Background(), Callback{Code: "good"}); err == nil {
		t.Fatal("accepted a profile with no id")
	}
}

func TestFacebookAuthURL(t *testing.T) {
	p := NewFacebook(FacebookConfig{Config: Config{ClientID: "app", ClientSecret: "sec", RedirectURL: "https://h/cb"}}, nil)
	u, _ := url.Parse(p.AuthURL("st8"))
	q := u.Query()
	if u.Host != "www.facebook.com" || u.Path != "/v23.0/dialog/oauth" || q.Get("client_id") != "app" ||
		q.Get("scope") != "public_profile,email" || q.Get("state") != "st8" || q.Get("redirect_uri") != "https://h/cb" {
		t.Fatalf("auth url = %s", u)
	}
	if q.Has("client_secret") {
		t.Fatal("secret in the dialog URL")
	}
}

func TestLoadFacebookConfig(t *testing.T) {
	t.Setenv("FACEBOOK_APP_ID", "page-mgr")
	t.Setenv("FACEBOOK_APP_SECRET", "page-mgr-secret")
	t.Setenv("FRONTEND_BASE_URL", "https://int.example")
	t.Setenv("FACEBOOK_LOGIN_ENABLED", "")
	if LoadFacebookConfig().Configured() {
		t.Fatal("on without FACEBOOK_LOGIN_ENABLED")
	}
	t.Setenv("FACEBOOK_LOGIN_ENABLED", "true")
	c := LoadFacebookConfig()
	if c.ClientID != "page-mgr" || c.RedirectURL != "https://int.example/api/v1/auth/facebook/callback" || c.GraphVersion != "v23.0" {
		t.Fatalf("config = %+v", c)
	}
	t.Setenv("FACEBOOK_LOGIN_APP_ID", "login")
	t.Setenv("FACEBOOK_LOGIN_APP_SECRET", "login-secret")
	if c = LoadFacebookConfig(); c.ClientID != "login" || c.ClientSecret != "login-secret" {
		t.Fatalf("overrides ignored: %+v", c)
	}
}
