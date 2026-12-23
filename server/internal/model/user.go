package model

import (
	"time"

	"github.com/google/uuid"
)

// User represents a user in the system.
type User struct {
	ID        uuid.UUID  `json:"id"`
	Email     string     `json:"email"`
	Password  string     `json:"-"` // Never expose password hash
	FullName  string     `json:"full_name"`
	AvatarURL *string    `json:"avatar_url"`
	// Role is, in the database, only how the account was created (legacy). In
	// replies it is EffectiveRole. Never decide access on it.
	Role      string     `json:"role"`
	OrgID     *uuid.UUID `json:"org_id"`
	GoogleSub *string    `json:"-"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// RegisterRequest is the payload for user registration.
type RegisterRequest struct {
	Email    string      `json:"email" validate:"required,email"`
	Password string      `json:"password" validate:"required,min=8"`
	FullName string      `json:"full_name" validate:"required,min=2"`
	OrgName  string      `json:"org_name" validate:"required,min=2"`
	Device   *DeviceInfo `json:"device,omitempty"`
}

// LoginRequest is the payload for user login.
type LoginRequest struct {
	Email    string      `json:"email" validate:"required,email"`
	Password string      `json:"password" validate:"required"`
	Device   *DeviceInfo `json:"device,omitempty"`
}

// AuthResponse is returned after successful login or registration.
type AuthResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	User         User   `json:"user"`
	// DeviceID is set when the sign-in named a device. Native clients keep it
	// and send it back on their next sign-in.
	DeviceID *uuid.UUID `json:"device_id,omitempty"`
}

// RefreshRequest is the payload for token refresh.
type RefreshRequest struct {
	RefreshToken string `json:"refresh_token" validate:"required"`
}

// UpdateProfileRequest is the payload for updating user profile.
type UpdateProfileRequest struct {
	FullName  *string `json:"full_name"`
	AvatarURL *string `json:"avatar_url"`
}

// GoogleCompleteRequest exchanges a one-time OAuth ticket for JobShout tokens.
type GoogleCompleteRequest struct {
	Ticket string      `json:"ticket" validate:"required"`
	Device *DeviceInfo `json:"device,omitempty"`
}

// GoogleOAuthState is CSRF state for the Google login redirect.
// Intent is "login" or "signup"; a "native_" prefix means the final redirect
// should use the jobshout:// URL scheme for ASWebAuthenticationSession.
type GoogleOAuthState struct {
	State     string
	Intent    string
	OrgName   string
	ExpiresAt time.Time
}

// GoogleOAuthTicket is a one-time code the frontend exchanges for JWTs.
type GoogleOAuthTicket struct {
	Ticket    string
	UserID    uuid.UUID
	ExpiresAt time.Time
}

// RefreshToken represents a stored refresh token.
type RefreshToken struct {
	ID        uuid.UUID `json:"id"`
	UserID    uuid.UUID `json:"user_id"`
	TokenHash string    `json:"-"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
	// DeviceID binds the token to a signed-in install; nil for web sessions.
	DeviceID *uuid.UUID `json:"device_id,omitempty"`
}
