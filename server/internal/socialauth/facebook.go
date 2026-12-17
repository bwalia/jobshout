package socialauth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Facebook Login (OAuth 2.0 code flow + Graph API /me). Facebook is not an
// OpenID Connect provider for the web flow, so it has its own client:
//   - the token endpoint is a GET on the Graph API;
//   - /me is read with appsecret_proof, so a leaked user token is useless
//     without the app secret (and works when the app requires it);
//   - there is no email_verified claim. Graph returns `email` only for the
//     person's confirmed primary address and omits it otherwise, so an email
//     present is treated as verified. People who signed up by phone have
//     none and are asked to use another way in.
//
// https://developers.facebook.com/docs/facebook-login/guides/advanced/manual-flow

// DefaultFacebookGraphVersion matches the Facebook Page Manager's default.
const DefaultFacebookGraphVersion = "v23.0"

// FacebookConfig is the Meta app used for sign-in.
type FacebookConfig struct {
	Config
	GraphVersion string
}

// LoadFacebookConfig reads Facebook sign-in settings. Off unless
// FACEBOOK_LOGIN_ENABLED is true: the redirect URI must be added under
// Facebook Login → Settings → Valid OAuth Redirect URIs first.
//
// FACEBOOK_LOGIN_APP_ID / _SECRET name the app; they fall back to the Page
// Manager's FACEBOOK_APP_ID / _SECRET, since one Meta app can carry both.
func LoadFacebookConfig() FacebookConfig {
	if !envTrue("FACEBOOK_LOGIN_ENABLED") {
		return FacebookConfig{}
	}
	c := FacebookConfig{
		Config: Config{
			ClientID:     firstEnv("FACEBOOK_LOGIN_APP_ID", "FACEBOOK_APP_ID"),
			ClientSecret: firstEnv("FACEBOOK_LOGIN_APP_SECRET", "FACEBOOK_APP_SECRET"),
			RedirectURL:  strings.TrimSpace(os.Getenv("FACEBOOK_LOGIN_REDIRECT_URL")),
		},
		GraphVersion: firstEnv("FACEBOOK_GRAPH_VERSION"),
	}
	if c.RedirectURL == "" {
		base := strings.TrimSpace(os.Getenv("FRONTEND_BASE_URL"))
		if base == "" {
			base = "http://localhost:3001"
		}
		c.RedirectURL = strings.TrimRight(base, "/") + "/api/v1/auth/facebook/callback"
	}
	if c.GraphVersion == "" {
		c.GraphVersion = DefaultFacebookGraphVersion
	}
	return c
}

type facebookProvider struct {
	cfg      FacebookConfig
	http     *http.Client
	dialog   string // https://www.facebook.com/<v>/dialog/oauth
	graphURL string // https://graph.facebook.com/<v>
}

// NewFacebook returns the Facebook sign-in provider. httpClient may be nil.
func NewFacebook(cfg FacebookConfig, httpClient *http.Client) Provider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	v := cfg.GraphVersion
	if v == "" {
		v = DefaultFacebookGraphVersion
	}
	return &facebookProvider{
		cfg:      cfg,
		http:     httpClient,
		dialog:   "https://www.facebook.com/" + v + "/dialog/oauth",
		graphURL: "https://graph.facebook.com/" + v,
	}
}

func (p *facebookProvider) Name() string        { return Facebook }
func (p *facebookProvider) RedirectURL() string { return p.cfg.RedirectURL }

func (p *facebookProvider) AuthURL(state string) string {
	q := url.Values{
		"client_id":     {p.cfg.ClientID},
		"redirect_uri":  {p.cfg.RedirectURL},
		"response_type": {"code"},
		"scope":         {"public_profile,email"},
		"state":         {state},
	}
	return p.dialog + "?" + q.Encode()
}

func (p *facebookProvider) ProfileFromCallback(ctx context.Context, cb Callback) (Profile, error) {
	token, err := p.exchange(ctx, cb.Code)
	if err != nil {
		return Profile{}, err
	}
	return p.me(ctx, token)
}

func (p *facebookProvider) getJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	body, status, err := doRequest(p.http, req)
	if err != nil {
		return err
	}
	var e struct {
		Error *struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    int    `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	if e.Error != nil {
		return fmt.Errorf("facebook: %s (%s %d)", e.Error.Message, e.Error.Type, e.Error.Code)
	}
	if status >= 400 {
		return fmt.Errorf("facebook: status %d", status)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("facebook: response: %w", err)
	}
	return nil
}

func (p *facebookProvider) exchange(ctx context.Context, code string) (string, error) {
	q := url.Values{
		"client_id":     {p.cfg.ClientID},
		"client_secret": {p.cfg.ClientSecret},
		"redirect_uri":  {p.cfg.RedirectURL},
		"code":          {code},
	}
	var tj struct {
		AccessToken string `json:"access_token"`
	}
	if err := p.getJSON(ctx, p.graphURL+"/oauth/access_token?"+q.Encode(), &tj); err != nil {
		return "", fmt.Errorf("token exchange: %w", err)
	}
	if tj.AccessToken == "" {
		return "", fmt.Errorf("facebook: token exchange: empty access token")
	}
	return tj.AccessToken, nil
}

func (p *facebookProvider) me(ctx context.Context, token string) (Profile, error) {
	mac := hmac.New(sha256.New, []byte(p.cfg.ClientSecret))
	mac.Write([]byte(token))
	q := url.Values{
		"fields":          {"id,name,email,picture.width(256).height(256)"},
		"access_token":    {token},
		"appsecret_proof": {hex.EncodeToString(mac.Sum(nil))},
	}
	var raw struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Email   string `json:"email"`
		Picture struct {
			Data struct {
				URL          string `json:"url"`
				IsSilhouette bool   `json:"is_silhouette"`
			} `json:"data"`
		} `json:"picture"`
	}
	if err := p.getJSON(ctx, p.graphURL+"/me?"+q.Encode(), &raw); err != nil {
		return Profile{}, fmt.Errorf("profile: %w", err)
	}
	prof := Profile{
		Subject: strings.TrimSpace(raw.ID),
		Name:    strings.TrimSpace(raw.Name),
		Email:   strings.ToLower(strings.TrimSpace(raw.Email)),
	}
	if !raw.Picture.Data.IsSilhouette {
		prof.Picture = strings.TrimSpace(raw.Picture.Data.URL)
	}
	if prof.Subject == "" {
		return Profile{}, fmt.Errorf("facebook: profile has no id")
	}
	prof.EmailVerified = prof.Email != ""
	return prof, nil
}
