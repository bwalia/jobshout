package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
)

// stubSocialAuth implements only the social methods; the embedded nil
// interface panics if the handler reaches for anything else.
type stubSocialAuth struct {
	service.AuthService
	completeErr     error
	completeIntent  string
	abandonIntent   string
	abandonedState  string
	exchangeErr     error
	startErr        error
	gotProvider     string
	gotStartOrgName string
}

func (s *stubSocialAuth) StartSocial(_ context.Context, provider, _, orgName string) (string, error) {
	s.gotProvider, s.gotStartOrgName = provider, orgName
	return "https://idp.example/auth?state=x", s.startErr
}
func (s *stubSocialAuth) AbandonSocial(_ context.Context, provider, state string) string {
	s.gotProvider, s.abandonedState = provider, state
	return s.abandonIntent
}
func (s *stubSocialAuth) CompleteSocial(_ context.Context, provider, _, _ string) (string, string, error) {
	s.gotProvider = provider
	if s.completeErr != nil {
		return "", s.completeIntent, s.completeErr
	}
	return "tick/et", s.completeIntent, nil
}
func (s *stubSocialAuth) ExchangeSignInTicket(context.Context, string, *model.DeviceInfo) (*model.AuthResponse, error) {
	if s.exchangeErr != nil {
		return nil, s.exchangeErr
	}
	return &model.AuthResponse{AccessToken: "at", RefreshToken: "rt"}, nil
}

func redirectOf(t *testing.T, h http.HandlerFunc, target string) *url.URL {
	t.Helper()
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("%s: status %d, want 302", target, rec.Code)
	}
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestSocialCallbackRedirects(t *testing.T) {
	cases := []struct {
		name      string
		query     string
		stub      stubSocialAuth
		wantPath  string
		wantError string
		wantTick  string
	}{
		{name: "success", query: "?state=s&code=c", stub: stubSocialAuth{completeIntent: "login"},
			wantPath: "/auth/linkedin/callback", wantTick: "tick/et"},
		{name: "user cancelled on signup", query: "?state=s&error=user_cancelled_login",
			stub: stubSocialAuth{abandonIntent: "signup"}, wantPath: "/signup", wantError: "denied"},
		{name: "access denied", query: "?state=s&error=access_denied",
			stub: stubSocialAuth{abandonIntent: "login"}, wantPath: "/login", wantError: "denied"},
		{name: "provider error", query: "?state=s&error=server_error",
			stub: stubSocialAuth{abandonIntent: "login"}, wantPath: "/login", wantError: "failed"},
		{name: "missing code", query: "?state=s", stub: stubSocialAuth{abandonIntent: "login"},
			wantPath: "/login", wantError: "missing_code"},
		{name: "bad state", query: "?state=s&code=c",
			stub:     stubSocialAuth{completeErr: service.ErrInvalidSocialState, completeIntent: "login"},
			wantPath: "/login", wantError: "invalid_state"},
		{name: "unverified email on signup", query: "?state=s&code=c",
			stub:     stubSocialAuth{completeErr: service.ErrSocialEmailNotVerified, completeIntent: "signup"},
			wantPath: "/signup", wantError: "unverified_email"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := tc.stub
			h := NewAuthHandler(&stub, "https://app.example/")
			u := redirectOf(t, h.SocialCallback("linkedin"), "/api/v1/auth/linkedin/callback"+tc.query)
			if u.Host != "app.example" || u.Path != tc.wantPath {
				t.Fatalf("redirect = %s, want app.example%s", u, tc.wantPath)
			}
			q := u.Query()
			if q.Get("error") != tc.wantError || q.Get("ticket") != tc.wantTick {
				t.Fatalf("redirect query = %s", u.RawQuery)
			}
			if tc.wantError != "" && q.Get("provider") != "linkedin" {
				t.Fatalf("error redirect missing provider: %s", u.RawQuery)
			}
			if stub.gotProvider != "linkedin" {
				t.Fatalf("service called for %q", stub.gotProvider)
			}
			if q.Has("access_token") || q.Has("refresh_token") {
				t.Fatal("token in redirect URL")
			}
		})
	}
}

func TestSocialStart(t *testing.T) {
	stub := &stubSocialAuth{}
	h := NewAuthHandler(stub, "https://app.example")
	u := redirectOf(t, h.SocialStart("linkedin"), "/api/v1/auth/linkedin/start?intent=signup&org_name=Acme")
	if u.Host != "idp.example" || stub.gotStartOrgName != "Acme" {
		t.Fatalf("redirect = %s, org = %q", u, stub.gotStartOrgName)
	}

	stub = &stubSocialAuth{startErr: service.ErrSocialAuthNotConfigured}
	h = NewAuthHandler(stub, "https://app.example")
	u = redirectOf(t, h.SocialStart("linkedin"), "/api/v1/auth/linkedin/start?intent=signup")
	if u.Path != "/signup" || u.Query().Get("error") != "not_configured" {
		t.Fatalf("redirect = %s", u)
	}
}

func TestSocialComplete(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		err  error
		want int
	}{
		"ok":          {body: `{"ticket":"t"}`, want: http.StatusOK},
		"no ticket":   {body: `{}`, want: http.StatusBadRequest},
		"expired":     {body: `{"ticket":"t"}`, err: service.ErrInvalidSignInTicket, want: http.StatusUnauthorized},
		"server fail": {body: `{"ticket":"t"}`, err: context.DeadlineExceeded, want: http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			h := NewAuthHandler(&stubSocialAuth{exchangeErr: tc.err}, "https://app.example")
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/linkedin/complete", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			h.SocialComplete("linkedin")(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
		})
	}
}
