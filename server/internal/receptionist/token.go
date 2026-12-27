package receptionist

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	audService = "receptionist-voice"
	audCall    = "receptionist-call"
	audTalk    = "receptionist-talk"
)

var errToken = errors.New("invalid or expired token")

// callClaims limit a token to one call of one business.
type callClaims struct {
	Org      uuid.UUID `json:"org"`
	Business uuid.UUID `json:"biz"`
	Call     uuid.UUID `json:"call"`
	// User is who asked for a ticket. Tokens of phone calls have none.
	User uuid.UUID `json:"user,omitzero"`
	// Guest is the name a customer gave on the business's link.
	Guest string `json:"guest,omitempty"`
	jwt.RegisteredClaims
}

func (c *callClaims) scope() Scope { return Scope{OrgID: c.Org, BusinessID: c.Business} }

func mintCallToken(secret string, s Scope, call uuid.UUID, ttl time.Duration, now time.Time) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, callClaims{
		Org: s.OrgID, Business: s.BusinessID, Call: call,
		RegisteredClaims: jwt.RegisteredClaims{
			Audience: jwt.ClaimStrings{audCall}, IssuedAt: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}).SignedString([]byte(secret))
}

func parseCallToken(secret, raw string) (*callClaims, error) {
	var c callClaims
	if err := parse(secret, raw, audCall, &c); err != nil {
		return nil, err
	}
	if c.Org == uuid.Nil || c.Business == uuid.Nil || c.Call == uuid.Nil {
		return nil, errToken
	}
	return &c, nil
}

// checkServiceToken verifies that a request comes from voice-service. It can
// only start calls; everything after that needs the call's own token.
func checkServiceToken(secret, raw string) error {
	return parse(secret, raw, audService, &jwt.RegisteredClaims{})
}

func parse(secret, raw, aud string, into jwt.Claims) error {
	if len(secret) < minSecret || raw == "" {
		return errToken
	}
	_, err := jwt.ParseWithClaims(raw, into, func(*jwt.Token) (any, error) { return []byte(secret), nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithAudience(aud), jwt.WithExpirationRequired(),
		jwt.WithLeeway(10*time.Second))
	if err != nil {
		return errToken
	}
	return nil
}
