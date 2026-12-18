package socialauth

import (
	"net/http"
	"os"
	"strings"
)

// LinkedIn's "Sign In with LinkedIn using OpenID Connect" product.
// https://learn.microsoft.com/linkedin/consumer/integrations/self-serve/sign-in-with-linkedin-v2
var linkedInEndpoints = endpoints{
	AuthURL:     "https://www.linkedin.com/oauth/v2/authorization",
	TokenURL:    "https://www.linkedin.com/oauth/v2/accessToken",
	UserInfoURL: "https://api.linkedin.com/v2/userinfo",
	Scopes:      []string{"openid", "profile", "email"},
}

// NewLinkedIn returns the LinkedIn sign-in provider. httpClient may be nil.
func NewLinkedIn(cfg Config, httpClient *http.Client) Provider {
	return newOIDC(LinkedIn, cfg, linkedInEndpoints, httpClient)
}

// LoadLinkedInConfig reads LinkedIn sign-in settings. It is off unless
// LINKEDIN_LOGIN_ENABLED is true, because the callback URL has to be added to
// the LinkedIn app before the button can work; turning it on is the operator
// saying that is done.
//
// The client defaults to the LinkedIn Poster's (LINKEDIN_CLIENT_ID /
// LINKEDIN_CLIENT_SECRET): one LinkedIn app can carry both products.
// LINKEDIN_LOGIN_CLIENT_ID / _SECRET override it for a separate app.
func LoadLinkedInConfig() Config {
	if !envTrue("LINKEDIN_LOGIN_ENABLED") {
		return Config{}
	}
	c := Config{
		ClientID:     firstEnv("LINKEDIN_LOGIN_CLIENT_ID", "LINKEDIN_CLIENT_ID"),
		ClientSecret: firstEnv("LINKEDIN_LOGIN_CLIENT_SECRET", "LINKEDIN_CLIENT_SECRET"),
		RedirectURL:  strings.TrimSpace(os.Getenv("LINKEDIN_LOGIN_REDIRECT_URL")),
	}
	if c.RedirectURL == "" {
		base := strings.TrimSpace(os.Getenv("FRONTEND_BASE_URL"))
		if base == "" {
			base = "http://localhost:3001"
		}
		// Same host as the web behind the gateway, as for the Poster callback.
		c.RedirectURL = strings.TrimRight(base, "/") + "/api/v1/auth/linkedin/callback"
	}
	return c
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func envTrue(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
