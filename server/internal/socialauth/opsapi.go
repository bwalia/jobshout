package socialauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// "Login with OpsAPI": OpsAPI (bwalia/opsapi) as the identity provider,
// through its hosted sign-in page (lapis/lib/hosted-signin.lua there). It is
// not OAuth. The browser goes to
//
//	<OpsAPI>/auth/signin?frontend_url=<web origin>&from=<state>
//
// and comes back to a fixed path on the web, which forwards it to the API
// (next.config redirects):
//
//	<web origin>/auth/callback?token=<OpsAPI JWT>&redirect=<state>
//
// After a Google sign-in there, a token too long for a URL comes as
// ?login_code= instead, which POST /auth/saml/exchange redeems once. GET
// /auth/me says whose token it is; the token is not kept.
//
// Anyone can register an OpsAPI account under any address, so the email
// decides a JobShout account only when /auth/me says email_verified (an
// emailed code or Google proved it). An OpsAPI too old to say reads as
// unverified.

// OpsAPIConfig turns on "Login with OpsAPI". OpsAPI must trust FrontendURL
// (its PASSWORD_RESET_ALLOWED_ORIGINS), or its page refuses the sign-in.
type OpsAPIConfig struct {
	URL         string // OpsAPI's base URL
	FrontendURL string // the web's origin: OpsAPI hands the token back only to it
}

// Configured reports whether an operator has turned it on.
func (c OpsAPIConfig) Configured() bool { return c.URL != "" && c.FrontendURL != "" }

// LoadOpsAPIConfig reads OPSAPI_LOGIN_URL (empty = off) and the web origin
// from FRONTEND_BASE_URL.
func LoadOpsAPIConfig() OpsAPIConfig {
	base := origin(os.Getenv("OPSAPI_LOGIN_URL"))
	if base == "" {
		return OpsAPIConfig{}
	}
	front := strings.TrimSpace(os.Getenv("FRONTEND_BASE_URL"))
	if front == "" {
		front = "http://localhost:3001"
	}
	return OpsAPIConfig{URL: base, FrontendURL: origin(front)}
}

// origin is scheme://host of an absolute http(s) URL, else "". OpsAPI takes
// a bare origin as frontend_url.
func origin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

type opsapiProvider struct {
	cfg  OpsAPIConfig
	http *http.Client
}

// NewOpsAPI returns the OpsAPI sign-in provider. httpClient may be nil.
func NewOpsAPI(cfg OpsAPIConfig, httpClient *http.Client) Provider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &opsapiProvider{cfg: cfg, http: httpClient}
}

func (p *opsapiProvider) Name() string { return OpsAPI }

// RedirectURL is where the web forwards OpsAPI's return, so the sign-in's
// cookies live on the web origin.
func (p *opsapiProvider) RedirectURL() string {
	return p.cfg.FrontendURL + "/api/v1/auth/" + OpsAPI + "/callback"
}

func (p *opsapiProvider) AuthURL(state string) string {
	q := url.Values{"frontend_url": {p.cfg.FrontendURL}, "from": {state}}
	return p.cfg.URL + "/auth/signin?" + q.Encode()
}

// loginCode is OpsAPI's stand-in for a long token (helper/login-handoff.lua
// there): 64 hex digits. A JWT always has dots, so the two never meet.
var loginCode = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (p *opsapiProvider) ProfileFromCallback(ctx context.Context, cb Callback) (Profile, error) {
	token := strings.TrimSpace(cb.Code)
	if token == "" {
		return Profile{}, errors.New("opsapi: no token")
	}
	if loginCode.MatchString(token) {
		var err error
		if token, err = p.redeem(ctx, token); err != nil {
			return Profile{}, err
		}
	}
	return p.me(ctx, token)
}

func (p *opsapiProvider) redeem(ctx context.Context, code string) (string, error) {
	body, _ := json.Marshal(map[string]string{"code": code})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.URL+"/auth/saml/exchange", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	b, status, err := doRequest(p.http, req)
	if err != nil {
		return "", fmt.Errorf("opsapi: login code: %w", err)
	}
	var out struct {
		Token string `json:"token"`
	}
	if status != http.StatusOK || json.Unmarshal(b, &out) != nil || out.Token == "" {
		return "", fmt.Errorf("opsapi: login code: status %d", status)
	}
	return out.Token, nil
}

func (p *opsapiProvider) me(ctx context.Context, token string) (Profile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.cfg.URL+"/auth/me", nil)
	if err != nil {
		return Profile{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	b, status, err := doRequest(p.http, req)
	if err != nil {
		return Profile{}, fmt.Errorf("opsapi: /auth/me: %w", err)
	}
	if status != http.StatusOK {
		// 401 is also a deactivated account.
		return Profile{}, fmt.Errorf("opsapi: /auth/me: status %d", status)
	}
	var raw struct {
		User struct {
			UUID          string   `json:"uuid"`
			Email         string   `json:"email"`
			EmailVerified flexBool `json:"email_verified"`
			FirstName     string   `json:"first_name"`
			LastName      string   `json:"last_name"`
		} `json:"user"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return Profile{}, fmt.Errorf("opsapi: /auth/me: %w", err)
	}
	u := raw.User
	prof := Profile{
		Subject:       strings.TrimSpace(u.UUID),
		Email:         strings.ToLower(strings.TrimSpace(u.Email)),
		Name:          strings.TrimSpace(strings.TrimSpace(u.FirstName) + " " + strings.TrimSpace(u.LastName)),
		EmailVerified: bool(u.EmailVerified),
	}
	if prof.Subject == "" {
		return Profile{}, errors.New("opsapi: /auth/me has no user uuid")
	}
	if prof.Email == "" {
		prof.EmailVerified = false
	}
	return prof, nil
}
