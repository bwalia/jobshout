package socialauth

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/jobshout/server/internal/appleauth"
)

// Sign in with Apple on the web (REST flow with a Services ID).
// https://developer.apple.com/documentation/sign_in_with_apple/sign_in_with_apple_rest_api
//
// Differences from the OIDC providers:
//   - Asking for name and email makes Apple answer with a cross-site form
//     POST to the callback (response_mode=form_post).
//   - The client secret is a short-lived ES256 JWT signed with the team's
//     Sign in with Apple key, not a static string.
//   - The profile comes from the id_token. It is verified like a native
//     identity token (Apple's keys, issuer, audience = Services ID) and must
//     carry nonce = SHA-256(state), which binds it to this sign-in.
//   - Apple sends the person's name only on their first authorization, in
//     the form's `user` field.
const (
	appleAuthorizeURL = "https://appleid.apple.com/auth/authorize"
	appleTokenURL     = "https://appleid.apple.com/auth/token"
	appleAudience     = "https://appleid.apple.com"
)

// AppleConfig is the web Services ID and the key that signs its client secret.
type AppleConfig struct {
	ServicesID  string // the Services ID identifier, e.g. uk.co.jobshout.web
	TeamID      string
	KeyID       string
	PrivateKey  string // the .p8 file's PEM text
	RedirectURL string
}

// Configured reports whether every piece Apple needs is present.
func (c AppleConfig) Configured() bool {
	return c.ServicesID != "" && c.TeamID != "" && c.KeyID != "" && c.PrivateKey != "" && c.RedirectURL != ""
}

// LoadAppleConfig reads web Sign in with Apple settings. Off unless
// APPLE_WEB_SIGNIN_ENABLED is true: the return URL must be registered on the
// Services ID first.
func LoadAppleConfig() AppleConfig {
	if !envTrue("APPLE_WEB_SIGNIN_ENABLED") {
		return AppleConfig{}
	}
	c := AppleConfig{
		ServicesID:  strings.TrimSpace(os.Getenv("APPLE_SERVICES_ID")),
		TeamID:      strings.TrimSpace(os.Getenv("APPLE_TEAM_ID")),
		KeyID:       strings.TrimSpace(os.Getenv("APPLE_KEY_ID")),
		PrivateKey:  strings.TrimSpace(strings.ReplaceAll(os.Getenv("APPLE_PRIVATE_KEY"), `\n`, "\n")),
		RedirectURL: strings.TrimSpace(os.Getenv("APPLE_WEB_REDIRECT_URL")),
	}
	if c.RedirectURL == "" {
		base := strings.TrimSpace(os.Getenv("FRONTEND_BASE_URL"))
		if base == "" {
			base = "http://localhost:3001"
		}
		c.RedirectURL = strings.TrimRight(base, "/") + "/api/v1/auth/apple/callback"
	}
	return c
}

type appleProvider struct {
	cfg      AppleConfig
	key      *ecdsa.PrivateKey
	verifier appleauth.Verifier
	http     *http.Client
	tokenURL string
	now      func() time.Time

	mu        sync.Mutex
	secret    string
	secretExp time.Time
}

// NewApple returns the web Sign in with Apple provider. It fails if the
// private key does not parse, so a bad secret shows at boot, not at sign-in.
// keys and httpClient may be nil.
func NewApple(cfg AppleConfig, keys appleauth.KeySource, httpClient *http.Client) (Provider, error) {
	key, err := parseAppleKey(cfg.PrivateKey)
	if err != nil {
		return nil, err
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &appleProvider{
		cfg:      cfg,
		key:      key,
		verifier: appleauth.NewVerifier(appleauth.Config{ClientIDs: []string{cfg.ServicesID}}, keys),
		http:     httpClient,
		tokenURL: appleTokenURL,
		now:      time.Now,
	}, nil
}

func parseAppleKey(pemText string) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return nil, errors.New("apple: APPLE_PRIVATE_KEY is not PEM (paste the whole .p8 file)")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("apple: APPLE_PRIVATE_KEY: %w", err)
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("apple: APPLE_PRIVATE_KEY is not an EC (P-256) key")
	}
	return ec, nil
}

func (p *appleProvider) Name() string        { return Apple }
func (p *appleProvider) RedirectURL() string { return p.cfg.RedirectURL }

func (p *appleProvider) AuthURL(state string) string {
	q := url.Values{
		"client_id":     {p.cfg.ServicesID},
		"redirect_uri":  {p.cfg.RedirectURL},
		"response_type": {"code"},
		"response_mode": {"form_post"},
		"scope":         {"name email"},
		"state":         {state},
		"nonce":         {appleauth.HashNonce(state)},
	}
	return appleAuthorizeURL + "?" + q.Encode()
}

// clientSecret is cached for a day; Apple accepts up to six months.
func (p *appleProvider) clientSecret() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if p.secret != "" && now.Before(p.secretExp.Add(-time.Hour)) {
		return p.secret, nil
	}
	exp := now.Add(24 * time.Hour)
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.RegisteredClaims{
		Issuer:    p.cfg.TeamID,
		Subject:   p.cfg.ServicesID,
		Audience:  jwt.ClaimStrings{appleAudience},
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(exp),
	})
	tok.Header["kid"] = p.cfg.KeyID
	signed, err := tok.SignedString(p.key)
	if err != nil {
		return "", fmt.Errorf("apple: signing client secret: %w", err)
	}
	p.secret, p.secretExp = signed, exp
	return signed, nil
}

func (p *appleProvider) ProfileFromCallback(ctx context.Context, cb Callback) (Profile, error) {
	secret, err := p.clientSecret()
	if err != nil {
		return Profile{}, err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {cb.Code},
		"redirect_uri":  {p.cfg.RedirectURL},
		"client_id":     {p.cfg.ServicesID},
		"client_secret": {secret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Profile{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	body, status, err := doRequest(p.http, req)
	if err != nil {
		return Profile{}, err
	}
	var tj struct {
		IDToken   string `json:"id_token"`
		Error     string `json:"error"`
		ErrorDesc string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &tj); err != nil {
		return Profile{}, fmt.Errorf("apple: token response: status %d", status)
	}
	if tj.Error != "" || status >= 400 || tj.IDToken == "" {
		desc := tj.ErrorDesc
		if desc == "" {
			desc = tj.Error
		}
		if desc == "" {
			desc = fmt.Sprintf("status %d", status)
		}
		return Profile{}, fmt.Errorf("apple: token exchange: %s", desc)
	}

	id, err := p.verifier.Verify(ctx, tj.IDToken, cb.State)
	if err != nil {
		return Profile{}, fmt.Errorf("apple: id_token: %w", err)
	}
	prof := Profile{
		Subject:       id.Subject,
		Email:         strings.ToLower(strings.TrimSpace(id.Email)),
		EmailVerified: id.EmailVerified,
		Name:          appleUserName(cb.User),
	}
	if prof.Email == "" {
		prof.EmailVerified = false
	}
	return prof, nil
}

// appleUserName reads the name from Apple's first-authorization `user` JSON.
// It is unsigned form data, so it only ever names a new account; it is never
// trusted for identity.
func appleUserName(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var u struct {
		Name struct {
			FirstName string `json:"firstName"`
			LastName  string `json:"lastName"`
		} `json:"name"`
	}
	if json.Unmarshal([]byte(raw), &u) != nil {
		return ""
	}
	return strings.TrimSpace(strings.TrimSpace(u.Name.FirstName) + " " + strings.TrimSpace(u.Name.LastName))
}
