// Package socialauth is the platform's "Continue with …" sign-in for
// providers other than Google (which predates it and lives in googleauth).
//
// A provider turns an OAuth authorization code into a verified Profile. The
// rest — CSRF state, account linking via user_identities, the one-time ticket
// the web exchanges for JWTs — is provider-agnostic and lives in the auth
// service, so adding a provider means a constructor and config loader here,
// an entry in Supported, its routes in main.go and its label on the web.
//
// This is platform login only. It is not org-scoped SSO, and it is not the
// LinkedIn Poster / Meta integrations, which hold posting tokens per org.
package socialauth

import (
	"context"
)

// Provider names. They key routes (/auth/<name>/…), user_identities.provider
// and the web's provider labels, so never rename one.
const (
	LinkedIn = "linkedin"
)

// Supported lists every provider the server has code for, configured or not.
// Each needs its four routes in cmd/server/main.go (status, start, callback,
// complete), registered whether configured or not so an unconfigured one
// answers "not_configured" rather than 404.
var Supported = []string{LinkedIn}

// Profile is what a provider vouches for. Subject is the provider's stable id
// for the person; the email may change under it.
type Profile struct {
	Subject       string
	Email         string
	Name          string
	Picture       string
	EmailVerified bool
}

// Provider runs the authorization-code flow against one identity provider.
type Provider interface {
	Name() string
	AuthURL(state string) string
	// RedirectURL is the callback registered with the provider. Its origin is
	// where the sign-in's browser-binding cookies live.
	RedirectURL() string
	// ProfileFromCode exchanges the code and returns the person's profile.
	// EmailVerified reports whether the provider vouches for Email; the caller
	// decides when that matters (linking and sign-up by email).
	ProfileFromCode(ctx context.Context, code string) (Profile, error)
}

// Config is one provider's OAuth client. Empty ClientID disables it.
type Config struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
}

// Configured reports whether an operator has supplied a usable client.
func (c Config) Configured() bool {
	return c.ClientID != "" && c.ClientSecret != "" && c.RedirectURL != ""
}
