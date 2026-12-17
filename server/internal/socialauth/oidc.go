package socialauth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// endpoints describe an OpenID Connect provider's code flow. Providers that
// speak standard OIDC userinfo (LinkedIn) need nothing more than this.
type endpoints struct {
	AuthURL     string
	TokenURL    string
	UserInfoURL string
	Scopes      []string
	// ExtraAuth is added to the consent URL (e.g. prompt=select_account).
	ExtraAuth url.Values
}

type oidcProvider struct {
	name string
	cfg  Config
	ep   endpoints
	http *http.Client
}

func newOIDC(name string, cfg Config, ep endpoints, httpClient *http.Client) *oidcProvider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &oidcProvider{name: name, cfg: cfg, ep: ep, http: httpClient}
}

func (p *oidcProvider) Name() string { return p.name }

func (p *oidcProvider) RedirectURL() string { return p.cfg.RedirectURL }

func (p *oidcProvider) AuthURL(state string) string {
	q := url.Values{
		"client_id":     {p.cfg.ClientID},
		"redirect_uri":  {p.cfg.RedirectURL},
		"response_type": {"code"},
		"scope":         {strings.Join(p.ep.Scopes, " ")},
		"state":         {state},
	}
	for k, vs := range p.ep.ExtraAuth {
		q[k] = vs
	}
	return p.ep.AuthURL + "?" + q.Encode()
}

func (p *oidcProvider) ProfileFromCallback(ctx context.Context, cb Callback) (Profile, error) {
	token, err := p.exchange(ctx, cb.Code)
	if err != nil {
		return Profile{}, err
	}
	return p.userInfo(ctx, token)
}

// We never keep the provider's access token: JobShout issues its own JWTs, and
// the token is used once, here, to read who signed in.
func (p *oidcProvider) exchange(ctx context.Context, code string) (string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {p.cfg.RedirectURL},
		"client_id":     {p.cfg.ClientID},
		"client_secret": {p.cfg.ClientSecret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.ep.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	body, status, err := p.do(req)
	if err != nil {
		return "", err
	}
	var tj struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		ErrorDesc   string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &tj); err != nil {
		return "", fmt.Errorf("%s: token response: status %d", p.name, status)
	}
	if tj.Error != "" || status >= 400 {
		desc := tj.ErrorDesc
		if desc == "" {
			desc = tj.Error
		}
		if desc == "" {
			desc = fmt.Sprintf("status %d", status)
		}
		return "", fmt.Errorf("%s: token exchange: %s", p.name, desc)
	}
	if tj.AccessToken == "" {
		return "", fmt.Errorf("%s: token exchange: empty access token", p.name)
	}
	return tj.AccessToken, nil
}

func (p *oidcProvider) userInfo(ctx context.Context, accessToken string) (Profile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.ep.UserInfoURL, nil)
	if err != nil {
		return Profile{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	body, status, err := p.do(req)
	if err != nil {
		return Profile{}, err
	}
	if status >= 400 {
		return Profile{}, fmt.Errorf("%s: userinfo: status %d", p.name, status)
	}
	var raw struct {
		Sub           string   `json:"sub"`
		Email         string   `json:"email"`
		Name          string   `json:"name"`
		GivenName     string   `json:"given_name"`
		FamilyName    string   `json:"family_name"`
		Picture       string   `json:"picture"`
		EmailVerified flexBool `json:"email_verified"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return Profile{}, fmt.Errorf("%s: userinfo: %w", p.name, err)
	}
	name := strings.TrimSpace(raw.Name)
	if name == "" {
		name = strings.TrimSpace(strings.TrimSpace(raw.GivenName) + " " + strings.TrimSpace(raw.FamilyName))
	}
	prof := Profile{
		Subject:       strings.TrimSpace(raw.Sub),
		Email:         strings.ToLower(strings.TrimSpace(raw.Email)),
		Name:          name,
		Picture:       strings.TrimSpace(raw.Picture),
		EmailVerified: bool(raw.EmailVerified),
	}
	if prof.Subject == "" {
		return Profile{}, fmt.Errorf("%s: userinfo has no subject", p.name)
	}
	if prof.Email == "" {
		prof.EmailVerified = false
	}
	return prof, nil
}

func (p *oidcProvider) do(req *http.Request) ([]byte, int, error) {
	return doRequest(p.http, req)
}

// doRequest sends req and returns at most 1 MiB of the body and the status.
func doRequest(client *http.Client, req *http.Request) ([]byte, int, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

// flexBool accepts true, "true" and absence. Some providers send
// email_verified as a string; an odd shape must read as unverified, not fail.
type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	switch strings.ToLower(strings.Trim(string(data), `"`)) {
	case "true", "1":
		*b = true
	default:
		*b = false
	}
	return nil
}
