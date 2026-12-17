package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/socialauth"
)

// Social sign-in ("Continue with LinkedIn", …) for providers in socialauth.
// The flow mirrors Google's: CSRF state in auth_oauth_states, a one-time
// ticket in auth_oauth_tickets that the web exchanges for JWTs, so tokens
// never ride a redirect URL. Accounts link through user_identities.

// socialStatePrefix marks an auth_oauth_states row as social sign-in state
// for one provider: "social:<provider>:<intent>". Google and the Apple nonce
// share the table; the prefix stops one flow consuming another's row as its
// own.
const socialStatePrefix = "social:"

func encodeSocialIntent(provider, intent string) string {
	return socialStatePrefix + provider + ":" + normalizeGoogleIntent(intent)
}

// decodeSocialIntent returns the intent and whether the row belongs to provider.
func decodeSocialIntent(raw, provider string) (intent string, ok bool) {
	prefix := socialStatePrefix + provider + ":"
	if !strings.HasPrefix(raw, prefix) {
		return "login", false
	}
	return normalizeGoogleIntent(strings.TrimPrefix(raw, prefix)), true
}

func (s *authService) socialProvider(name string) socialauth.Provider {
	if s.mobile.Identities == nil {
		return nil
	}
	return s.mobile.Social[name]
}

// SignInProviders reports which web sign-in buttons to show.
func (s *authService) SignInProviders() map[string]bool {
	out := map[string]bool{"google": s.GoogleEnabled()}
	for _, name := range socialauth.Supported {
		out[name] = s.socialProvider(name) != nil
	}
	return out
}

func (s *authService) SocialEnabled(provider string) bool {
	return s.socialProvider(provider) != nil
}

// SocialRedirectURL is the provider's registered callback, or "" when the
// provider is off. The handler keeps the sign-in's cookies on its origin.
func (s *authService) SocialRedirectURL(provider string) string {
	if p := s.socialProvider(provider); p != nil {
		return p.RedirectURL()
	}
	return ""
}

// StartSocial stores CSRF state and returns the consent URL and the state.
// The handler also puts the state in an HttpOnly cookie and the callback
// requires the two to match, so a callback URL minted in someone else's
// browser cannot sign this browser in (login CSRF).
func (s *authService) StartSocial(ctx context.Context, provider, intent, orgName string) (authURL, state string, err error) {
	p := s.socialProvider(provider)
	if p == nil {
		return "", "", ErrSocialAuthNotConfigured
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("%s oauth state: %w", provider, err)
	}
	state = hex.EncodeToString(buf)
	if err := s.userRepo.PutGoogleOAuthState(ctx, &model.GoogleOAuthState{
		State:     state,
		Intent:    encodeSocialIntent(provider, intent),
		OrgName:   clipString(strings.TrimSpace(orgName), 255),
		ExpiresAt: time.Now().Add(10 * time.Minute),
	}); err != nil {
		return "", "", err
	}
	return p.AuthURL(state), state, nil
}

// AbandonSocial consumes state after the provider returned an error, so it
// cannot be replayed, and tells the UI whether to go back to signup or login.
func (s *authService) AbandonSocial(ctx context.Context, provider, state string) string {
	if strings.TrimSpace(state) == "" {
		return "login"
	}
	st, err := s.userRepo.ConsumeGoogleOAuthState(ctx, state)
	if err != nil || st == nil {
		return "login"
	}
	intent, _ := decodeSocialIntent(st.Intent, provider)
	return intent
}

func (s *authService) CompleteSocial(ctx context.Context, provider string, cb socialauth.Callback) (ticket, intent string, err error) {
	p := s.socialProvider(provider)
	if p == nil {
		return "", "login", ErrSocialAuthNotConfigured
	}
	st, err := s.userRepo.ConsumeGoogleOAuthState(ctx, cb.State)
	if err != nil {
		return "", "login", err
	}
	if st == nil {
		return "", "login", ErrInvalidSocialState
	}
	intent, ok := decodeSocialIntent(st.Intent, provider)
	if !ok {
		return "", intent, ErrInvalidSocialState
	}

	profile, err := p.ProfileFromCallback(ctx, cb)
	if err != nil {
		s.logger.Warn("social sign-in: profile exchange failed",
			zap.String("provider", provider), zap.Error(err))
		return "", intent, fmt.Errorf("%s sign-in failed", provider)
	}

	user, err := s.userFromSocialProfile(ctx, provider, profile, st.OrgName)
	if err != nil {
		var known authError
		if !errors.As(err, &known) {
			// The redirect only says "failed"; this is where the cause is kept.
			s.logger.Warn("social sign-in: account lookup failed",
				zap.String("provider", provider), zap.Error(err))
		}
		return "", intent, err
	}

	tbuf := make([]byte, 32)
	if _, err := rand.Read(tbuf); err != nil {
		return "", intent, fmt.Errorf("%s oauth ticket: %w", provider, err)
	}
	ticket = hex.EncodeToString(tbuf)
	if err := s.userRepo.PutGoogleOAuthTicket(ctx, &model.GoogleOAuthTicket{
		Ticket:    ticket,
		UserID:    user.ID,
		ExpiresAt: time.Now().Add(2 * time.Minute),
	}); err != nil {
		return "", intent, err
	}
	return ticket, intent, nil
}

// ExchangeSignInTicket swaps a one-time ticket from any redirect sign-in for
// JWTs. Tickets carry only a user id, so the provider does not matter here.
func (s *authService) ExchangeSignInTicket(ctx context.Context, ticket string, device *model.DeviceInfo) (*model.AuthResponse, error) {
	resp, err := s.ExchangeGoogleTicket(ctx, ticket, device)
	if errors.Is(err, ErrInvalidGoogleTicket) {
		return nil, ErrInvalidSignInTicket
	}
	return resp, err
}

// userFromSocialProfile finds or creates the user a provider vouched for:
// the linked subject; else an existing user with the same (verified) email,
// which is then linked; else a new owner with their own organization.
func (s *authService) userFromSocialProfile(ctx context.Context, provider string, p socialauth.Profile, orgName string) (*model.User, error) {
	avatar := optionalClipped(p.Picture, 500)

	userID, err := s.mobile.Identities.FindUserID(ctx, provider, p.Subject)
	if err != nil {
		return nil, err
	}
	if userID != uuid.Nil {
		user, err := s.userRepo.FindByID(ctx, userID)
		if err != nil {
			return nil, fmt.Errorf("finding user: %w", err)
		}
		if user == nil {
			return nil, ErrUserNotFound
		}
		s.fillMissingAvatar(ctx, user, avatar)
		return user, nil
	}

	// Past here the email decides the account, so the provider must vouch for
	// it. A user already linked by subject (above) is not held to this: their
	// LinkedIn address may be mid-change.
	if p.Email == "" || !p.EmailVerified {
		return nil, ErrSocialEmailNotVerified
	}

	user, err := s.userRepo.FindByEmailFold(ctx, p.Email)
	if err != nil {
		return nil, fmt.Errorf("finding user by email: %w", err)
	}
	if user == nil {
		user, err = s.registerExternalUser(ctx, p.Email, p.Name, orgName, avatar, nil)
		if err != nil {
			return nil, err
		}
	} else {
		s.fillMissingAvatar(ctx, user, avatar)
	}
	if err := s.mobile.Identities.Link(ctx, provider, p.Subject, user.ID, p.Email); err != nil {
		return nil, err
	}
	// Link leaves an existing link alone. If a concurrent sign-in linked this
	// subject first, sign in as that user: the subject is the identity.
	linked, err := s.mobile.Identities.FindUserID(ctx, provider, p.Subject)
	if err != nil {
		return nil, err
	}
	if linked != uuid.Nil && linked != user.ID {
		other, err := s.userRepo.FindByID(ctx, linked)
		if err != nil {
			return nil, fmt.Errorf("finding user: %w", err)
		}
		if other == nil {
			return nil, ErrUserNotFound
		}
		return other, nil
	}
	return user, nil
}

// fillMissingAvatar adopts the provider's picture only when the user has none:
// a photo someone chose in JobShout is never replaced by a sign-in.
func (s *authService) fillMissingAvatar(ctx context.Context, user *model.User, avatar *string) {
	if avatar == nil || (user.AvatarURL != nil && *user.AvatarURL != "") {
		return
	}
	user.AvatarURL = avatar
	if err := s.userRepo.UpdateProfile(ctx, user); err != nil {
		s.logger.Warn("social sign-in: failed to set avatar",
			zap.String("user_id", user.ID.String()), zap.Error(err))
	}
}
