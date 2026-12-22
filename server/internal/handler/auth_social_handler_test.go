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
	"github.com/jobshout/server/internal/socialauth"
)

const testCallback = "https://app.example/api/v1/auth/linkedin/callback"

// stubSocialAuth implements only the social methods; the embedded nil
// interface panics if the handler reaches for anything else.
type stubSocialAuth struct {
	service.AuthService
	redirectURL     string
	completeErr     error
	completeIntent  string
	completed       bool
	abandonIntent   string
	abandoned       bool
	exchangeErr     error
	exchangedTicket string
	startErr        error
	gotProvider     string
	gotStartOrgName string
	gotCallback     socialauth.Callback
}

func (s *stubSocialAuth) SocialRedirectURL(string) string {
	if s.redirectURL == "" {
		return testCallback
	}
	return s.redirectURL
}
func (s *stubSocialAuth) StartSocial(_ context.Context, provider, _, orgName string) (string, string, error) {
	s.gotProvider, s.gotStartOrgName = provider, orgName
	return "https://idp.example/auth?state=st8", "st8", s.startErr
}
func (s *stubSocialAuth) AbandonSocial(_ context.Context, provider, _ string) string {
	s.gotProvider, s.abandoned = provider, true
	return s.abandonIntent
}
func (s *stubSocialAuth) CompleteSocial(_ context.Context, provider string, cb socialauth.Callback) (string, string, error) {
	s.gotProvider, s.completed, s.gotCallback = provider, true, cb
	if s.completeErr != nil {
		return "", s.completeIntent, s.completeErr
	}
	return "tick3t", s.completeIntent, nil
}
func (s *stubSocialAuth) ExchangeSignInTicket(_ context.Context, ticket string, _ *model.DeviceInfo) (*model.AuthResponse, error) {
	s.exchangedTicket = ticket
	if s.exchangeErr != nil {
		return nil, s.exchangeErr
	}
	return &model.AuthResponse{AccessToken: "at", RefreshToken: "rt"}, nil
}

func cookieNamed(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func serve(h http.HandlerFunc, req *http.Request) (*httptest.ResponseRecorder, *url.URL) {
	rec := httptest.NewRecorder()
	h(rec, req)
	u, _ := url.Parse(rec.Header().Get("Location"))
	return rec, u
}

func TestSocialStartBindsStateToBrowser(t *testing.T) {
	stub := &stubSocialAuth{}
	h := NewAuthHandler(stub, "https://app.example")
	req := httptest.NewRequest(http.MethodGet, "https://app.example/api/v1/auth/linkedin/start?intent=signup&org_name=Acme", nil)
	rec, u := serve(h.SocialStart("linkedin"), req)
	if rec.Code != http.StatusFound || u.Host != "idp.example" || stub.gotStartOrgName != "Acme" {
		t.Fatalf("status %d, redirect %s, org %q", rec.Code, u, stub.gotStartOrgName)
	}
	c := cookieNamed(rec, "js_signin_state_linkedin")
	if c == nil || c.Value != "st8" {
		t.Fatalf("state cookie = %+v", c)
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/api/v1/auth/linkedin/callback" || c.MaxAge <= 0 {
		t.Fatalf("state cookie attributes = %+v", c)
	}
}

func TestSocialStartMovesToCallbackHostOnce(t *testing.T) {
	stub := &stubSocialAuth{}
	h := NewAuthHandler(stub, "https://app.example")

	// Started on a hostAlias: hop to the callback host so the cookie lands there.
	req := httptest.NewRequest(http.MethodGet, "https://www.app.example/api/v1/auth/linkedin/start?intent=login", nil)
	rec, u := serve(h.SocialStart("linkedin"), req)
	if u.Host != "app.example" || u.Path != "/api/v1/auth/linkedin/start" || u.Query().Get("hop") != "1" || u.Query().Get("intent") != "login" {
		t.Fatalf("hop redirect = %s", u)
	}
	if stub.gotProvider != "" || cookieNamed(rec, "js_signin_state_linkedin") != nil {
		t.Fatal("state issued on the wrong host")
	}

	// A proxy that hides the browser's host cannot loop: hop=1 proceeds.
	req = httptest.NewRequest(http.MethodGet, "http://api:8190/api/v1/auth/linkedin/start?intent=login&hop=1", nil)
	if _, u = serve(h.SocialStart("linkedin"), req); u.Host != "idp.example" {
		t.Fatalf("second hop = %s", u)
	}

	// X-Forwarded-Host is the browser's host.
	stub = &stubSocialAuth{}
	h = NewAuthHandler(stub, "https://app.example")
	req = httptest.NewRequest(http.MethodGet, "http://api:8190/api/v1/auth/linkedin/start", nil)
	req.Header.Set("X-Forwarded-Host", "app.example")
	if _, u = serve(h.SocialStart("linkedin"), req); u.Host != "idp.example" {
		t.Fatalf("forwarded host ignored: %s", u)
	}
}

func TestSocialStartNotConfigured(t *testing.T) {
	stub := &stubSocialAuth{redirectURL: "-", startErr: service.ErrSocialAuthNotConfigured}
	h := NewAuthHandler(stub, "https://app.example")
	_, u := serve(h.SocialStart("linkedin"), httptest.NewRequest(http.MethodGet, "/api/v1/auth/linkedin/start?intent=signup", nil))
	if u.Path != "/signup" || u.Query().Get("error") != "not_configured" || u.Query().Get("provider") != "linkedin" {
		t.Fatalf("redirect = %s", u)
	}
}

func callbackReq(query, cookieState string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, testCallback+query, nil)
	if cookieState != "" {
		req.AddCookie(&http.Cookie{Name: "js_signin_state_linkedin", Value: cookieState})
	}
	return req
}

func TestSocialCallbackSuccessHandsTicketInCookie(t *testing.T) {
	stub := &stubSocialAuth{completeIntent: "login"}
	h := NewAuthHandler(stub, "https://app.example")
	rec, u := serve(h.SocialCallback("linkedin"), callbackReq("?state=st8&code=c", "st8"))
	if u.Host != "app.example" || u.Path != "/auth/linkedin/callback" || u.RawQuery != "" {
		t.Fatalf("redirect = %s (the ticket must not ride the URL)", u)
	}
	c := cookieNamed(rec, "js_signin_ticket_linkedin")
	if c == nil || c.Value != "tick3t" || !c.HttpOnly || !c.Secure || c.Path != "/api/v1/auth/linkedin/complete" || c.MaxAge <= 0 {
		t.Fatalf("ticket cookie = %+v", c)
	}
	if st := cookieNamed(rec, "js_signin_state_linkedin"); st == nil || st.MaxAge >= 0 {
		t.Fatalf("state cookie not cleared: %+v", st)
	}
}

// Login CSRF: a callback URL minted in another browser must not sign this one in.
func TestSocialCallbackRejectsUnboundState(t *testing.T) {
	for name, cookie := range map[string]string{"no cookie": "", "other state": "mine"} {
		t.Run(name, func(t *testing.T) {
			stub := &stubSocialAuth{abandonIntent: "login"}
			h := NewAuthHandler(stub, "https://app.example")
			rec, u := serve(h.SocialCallback("linkedin"), callbackReq("?state=attackers&code=c", cookie))
			if u.Path != "/login" || u.Query().Get("error") != "invalid_state" {
				t.Fatalf("redirect = %s", u)
			}
			if stub.completed || !stub.abandoned {
				t.Fatalf("completed=%v abandoned=%v; want the state burned, not used", stub.completed, stub.abandoned)
			}
			if cookieNamed(rec, "js_signin_ticket_linkedin") != nil {
				t.Fatal("ticket issued")
			}
		})
	}
}

func TestSocialCallbackErrorRedirects(t *testing.T) {
	cases := []struct {
		name, query string
		stub        stubSocialAuth
		wantPath    string
		wantError   string
	}{
		{"user cancelled on signup", "?state=st8&error=user_cancelled_login", stubSocialAuth{abandonIntent: "signup"}, "/signup", "denied"},
		{"access denied", "?state=st8&error=access_denied", stubSocialAuth{abandonIntent: "login"}, "/login", "denied"},
		{"provider error", "?state=st8&error=server_error", stubSocialAuth{abandonIntent: "login"}, "/login", "failed"},
		{"missing code", "?state=st8", stubSocialAuth{abandonIntent: "login"}, "/login", "missing_code"},
		{"bad state", "?state=st8&code=c",
			stubSocialAuth{completeErr: service.ErrInvalidSocialState, completeIntent: "login"}, "/login", "invalid_state"},
		{"unverified email on signup", "?state=st8&code=c",
			stubSocialAuth{completeErr: service.ErrSocialEmailNotVerified, completeIntent: "signup"}, "/signup", "unverified_email"},
		{"server failure", "?state=st8&code=c",
			stubSocialAuth{completeErr: context.DeadlineExceeded, completeIntent: "login"}, "/login", "failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := tc.stub
			h := NewAuthHandler(&stub, "https://app.example/")
			rec, u := serve(h.SocialCallback("linkedin"), callbackReq(tc.query, "st8"))
			if u.Host != "app.example" || u.Path != tc.wantPath {
				t.Fatalf("redirect = %s, want app.example%s", u, tc.wantPath)
			}
			q := u.Query()
			if q.Get("error") != tc.wantError || q.Get("provider") != "linkedin" || q.Has("ticket") {
				t.Fatalf("redirect query = %s", u.RawQuery)
			}
			if cookieNamed(rec, "js_signin_ticket_linkedin") != nil {
				t.Fatal("ticket cookie set on an error")
			}
		})
	}
}

func TestSocialComplete(t *testing.T) {
	for name, tc := range map[string]struct {
		cookie string
		body   string
		err    error
		want   int
	}{
		"ok":                  {cookie: "tick3t", want: http.StatusOK},
		"ok with device":      {cookie: "tick3t", body: `{"device":{"platform":"web"}}`, want: http.StatusOK},
		"no cookie":           {want: http.StatusUnauthorized},
		"ticket in body only": {body: `{"ticket":"tick3t"}`, want: http.StatusUnauthorized},
		"expired":             {cookie: "tick3t", err: service.ErrInvalidSignInTicket, want: http.StatusUnauthorized},
		"server fail":         {cookie: "tick3t", err: context.DeadlineExceeded, want: http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			stub := &stubSocialAuth{exchangeErr: tc.err}
			h := NewAuthHandler(stub, "https://app.example")
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/linkedin/complete", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			if tc.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "js_signin_ticket_linkedin", Value: tc.cookie})
			}
			rec := httptest.NewRecorder()
			h.SocialComplete("linkedin")(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
			if tc.cookie == "" && stub.exchangedTicket != "" {
				t.Fatal("a ticket from the body was exchanged")
			}
			if c := cookieNamed(rec, "js_signin_ticket_linkedin"); c == nil || c.MaxAge >= 0 {
				t.Fatalf("ticket cookie not cleared: %+v", c)
			}
		})
	}
}

// Apple returns with a cross-site form POST: the state cookie must be
// SameSite=None to come back, and the form fields must be read.
func TestAppleFormPostCallback(t *testing.T) {
	stub := &stubSocialAuth{redirectURL: "https://app.example/api/v1/auth/apple/callback", completeIntent: "signup"}
	h := NewAuthHandler(stub, "https://app.example")

	rec, _ := serve(h.SocialStart("apple"), httptest.NewRequest(http.MethodGet, "https://app.example/api/v1/auth/apple/start", nil))
	c := cookieNamed(rec, "js_signin_state_apple")
	if c == nil || c.SameSite != http.SameSiteNoneMode || !c.Secure || !c.HttpOnly || c.Path != "/api/v1/auth/apple/callback" {
		t.Fatalf("apple state cookie = %+v", c)
	}

	form := url.Values{"state": {"st8"}, "code": {"c"}, "user": {`{"name":{"firstName":"Ada"}}`}}
	req := httptest.NewRequest(http.MethodPost, "https://app.example/api/v1/auth/apple/callback", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "js_signin_state_apple", Value: "st8"})
	rec, u := serve(h.SocialCallback("apple"), req)
	if u.Path != "/auth/apple/callback" || cookieNamed(rec, "js_signin_ticket_apple") == nil {
		t.Fatalf("redirect = %s", u)
	}
	if stub.gotCallback.State != "st8" || stub.gotCallback.Code != "c" || !strings.Contains(stub.gotCallback.User, "Ada") {
		t.Fatalf("callback = %+v", stub.gotCallback)
	}

	// Apple's cancel arrives the same way.
	stub = &stubSocialAuth{redirectURL: "https://app.example/api/v1/auth/apple/callback", abandonIntent: "signup"}
	h = NewAuthHandler(stub, "https://app.example")
	form = url.Values{"state": {"st8"}, "error": {"user_cancelled_authorize"}}
	req = httptest.NewRequest(http.MethodPost, "https://app.example/api/v1/auth/apple/callback", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if _, u = serve(h.SocialCallback("apple"), req); u.Path != "/signup" || u.Query().Get("error") != "denied" || u.Query().Get("provider") != "apple" {
		t.Fatalf("cancel redirect = %s", u)
	}
}

// OpsAPI returns ?token= (or ?login_code=) with the state as ?redirect=; the
// same browser binding applies.
func TestSocialCallbackOpsAPIReadsTokenAndRedirect(t *testing.T) {
	stub := &stubSocialAuth{completeIntent: "login", redirectURL: "https://app.example/api/v1/auth/opsapi/callback"}
	h := NewAuthHandler(stub, "https://app.example")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/opsapi/callback?token=a.b.c&redirect=st8", nil)
	req.AddCookie(&http.Cookie{Name: "js_signin_state_opsapi", Value: "st8"})
	rec, u := serve(h.SocialCallback("opsapi"), req)
	if u.Path != "/auth/opsapi/callback" || stub.gotCallback != (socialauth.Callback{Code: "a.b.c", State: "st8"}) {
		t.Fatalf("redirect = %s, callback = %+v", u, stub.gotCallback)
	}
	if cookieNamed(rec, "js_signin_ticket_opsapi") == nil {
		t.Fatal("no ticket cookie")
	}

	stub = &stubSocialAuth{redirectURL: "https://app.example/api/v1/auth/opsapi/callback"}
	h = NewAuthHandler(stub, "https://app.example")
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/opsapi/callback?token=a.b.c&redirect=attackers", nil)
	req.AddCookie(&http.Cookie{Name: "js_signin_state_opsapi", Value: "st8"})
	if _, u = serve(h.SocialCallback("opsapi"), req); stub.completed || u.Query().Get("error") != "invalid_state" {
		t.Fatalf("another browser's OpsAPI return must be refused: completed=%v redirect=%s", stub.completed, u)
	}
}
