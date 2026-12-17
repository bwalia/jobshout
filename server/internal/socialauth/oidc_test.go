package socialauth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func fakeIdP(t *testing.T, userinfo string, tokenStatus int) (*httptest.Server, *oidcProvider) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("code") != "the-code" || r.Form.Get("client_secret") != "sec" ||
			r.Form.Get("redirect_uri") != "https://app.example/api/v1/auth/linkedin/callback" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_request","error_description":"bad form"}`))
			return
		}
		w.WriteHeader(tokenStatus)
		if tokenStatus >= 400 {
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"code expired"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"at","expires_in":3600}`))
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(userinfo))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	ep := linkedInEndpoints
	ep.TokenURL = srv.URL + "/token"
	ep.UserInfoURL = srv.URL + "/userinfo"
	cfg := Config{ClientID: "cid", ClientSecret: "sec", RedirectURL: "https://app.example/api/v1/auth/linkedin/callback"}
	return srv, newOIDC(LinkedIn, cfg, ep, srv.Client())
}

func TestLinkedInProfile(t *testing.T) {
	_, p := fakeIdP(t, `{"sub":"li-123","email":" Ada@Example.com ","email_verified":true,
		"given_name":"Ada","family_name":"Lovelace","picture":"https://media.licdn.com/a.jpg"}`, 200)
	prof, err := p.ProfileFromCallback(context.Background(), Callback{Code: "the-code"})
	if err != nil {
		t.Fatal(err)
	}
	want := Profile{Subject: "li-123", Email: "ada@example.com", Name: "Ada Lovelace",
		Picture: "https://media.licdn.com/a.jpg", EmailVerified: true}
	if prof != want {
		t.Fatalf("profile = %+v, want %+v", prof, want)
	}
}

func TestEmailVerifiedAsString(t *testing.T) {
	_, p := fakeIdP(t, `{"sub":"s","email":"a@b.co","email_verified":"true","name":"A"}`, 200)
	if _, err := p.ProfileFromCallback(context.Background(), Callback{Code: "the-code"}); err != nil {
		t.Fatal(err)
	}
}

// The client reports verification; the service decides when it matters.
func TestUnverifiedOrMissingEmail(t *testing.T) {
	for name, body := range map[string]string{
		"unverified": `{"sub":"s","email":"a@b.co","email_verified":false}`,
		"absent":     `{"sub":"s","email":"a@b.co"}`,
		"no email":   `{"sub":"s","email_verified":true}`,
		"odd shape":  `{"sub":"s","email":"a@b.co","email_verified":{"x":1}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, p := fakeIdP(t, body, 200)
			prof, err := p.ProfileFromCallback(context.Background(), Callback{Code: "the-code"})
			if err != nil {
				t.Fatal(err)
			}
			if prof.EmailVerified || prof.Subject != "s" {
				t.Fatalf("profile = %+v, want subject s, unverified", prof)
			}
		})
	}
}

func TestMissingSubject(t *testing.T) {
	_, p := fakeIdP(t, `{"email":"a@b.co","email_verified":true}`, 200)
	if _, err := p.ProfileFromCallback(context.Background(), Callback{Code: "the-code"}); err == nil {
		t.Fatal("accepted a profile with no subject")
	}
}

func TestTokenExchangeError(t *testing.T) {
	_, p := fakeIdP(t, `{}`, 400)
	_, err := p.ProfileFromCallback(context.Background(), Callback{Code: "the-code"})
	if err == nil || !strings.Contains(err.Error(), "code expired") {
		t.Fatalf("err = %v, want the provider's description", err)
	}
}

func TestLinkedInAuthURL(t *testing.T) {
	p := NewLinkedIn(Config{ClientID: "cid", ClientSecret: "sec", RedirectURL: "https://h/cb"}, nil)
	u, err := url.Parse(p.AuthURL("st8"))
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "www.linkedin.com" || u.Path != "/oauth/v2/authorization" {
		t.Fatalf("auth url = %s", u)
	}
	q := u.Query()
	for k, want := range map[string]string{
		"client_id": "cid", "redirect_uri": "https://h/cb", "response_type": "code",
		"scope": "openid profile email", "state": "st8",
	} {
		if q.Get(k) != want {
			t.Errorf("%s = %q, want %q", k, q.Get(k), want)
		}
	}
	if q.Has("client_secret") {
		t.Error("client secret leaked into the consent URL")
	}
}

func TestLoadLinkedInConfig(t *testing.T) {
	t.Setenv("LINKEDIN_CLIENT_ID", "poster-id")
	t.Setenv("LINKEDIN_CLIENT_SECRET", "poster-secret")
	t.Setenv("FRONTEND_BASE_URL", "https://int.example/")

	t.Setenv("LINKEDIN_LOGIN_ENABLED", "")
	if LoadLinkedInConfig().Configured() {
		t.Fatal("configured without LINKEDIN_LOGIN_ENABLED")
	}

	t.Setenv("LINKEDIN_LOGIN_ENABLED", "true")
	c := LoadLinkedInConfig()
	if c.ClientID != "poster-id" || c.ClientSecret != "poster-secret" {
		t.Fatalf("did not fall back to the Poster client: %+v", c)
	}
	if c.RedirectURL != "https://int.example/api/v1/auth/linkedin/callback" {
		t.Fatalf("redirect = %q", c.RedirectURL)
	}

	t.Setenv("LINKEDIN_LOGIN_CLIENT_ID", "login-id")
	t.Setenv("LINKEDIN_LOGIN_CLIENT_SECRET", "login-secret")
	t.Setenv("LINKEDIN_LOGIN_REDIRECT_URL", "https://www.example/api/v1/auth/linkedin/callback")
	c = LoadLinkedInConfig()
	if c.ClientID != "login-id" || c.ClientSecret != "login-secret" ||
		c.RedirectURL != "https://www.example/api/v1/auth/linkedin/callback" {
		t.Fatalf("overrides ignored: %+v", c)
	}
}
