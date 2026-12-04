// Package modelerr turns any failure of a model call — an access denial, a
// plan limit, a provider's rate limit or exhausted quota, an outage — into a
// short code and a plain message a customer may see. The raw provider error
// is logged on the server and never returned.
package modelerr

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/jobshout/server/internal/entitlement"
	"github.com/jobshout/server/internal/imagegen"
	"github.com/jobshout/server/internal/llm"
)

// Codes. The access-denial reasons (SUBSCRIPTION_REQUIRED, OWN_KEY_MISSING,
// ...) pass through unchanged.
const (
	PlanLimitReached      = entitlement.ReasonPlanLimitReached
	ProviderQuotaExceeded = "PROVIDER_QUOTA_EXCEEDED"
	RateLimited           = "RATE_LIMITED"
	ModelUnavailable      = "MODEL_UNAVAILABLE"
	ContentBlocked        = "CONTENT_BLOCKED"
	ModelError            = "MODEL_ERROR"
)

// Error is a model failure as the customer sees it.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Provider and Model are the model that failed, when known.
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	// OwnKey is true when the call ran on the org's own key: a quota is then
	// their provider account's, not their JobShout plan's.
	OwnKey bool `json:"own_key,omitempty"`
	// RetryAfterSeconds is how long to wait before trying again, if known.
	RetryAfterSeconds int `json:"retry_after_seconds,omitempty"`
	// ResetAt, Limit and Used describe a plan limit.
	ResetAt *time.Time `json:"reset_at,omitempty"`
	Limit   int        `json:"limit,omitempty"`
	Used    int        `json:"used,omitempty"`
	// SuggestAlternatives says another model may work now.
	SuggestAlternatives bool `json:"suggest_alternatives"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Normalize classifies err for provider/model. It never copies provider text
// into the message.
func Normalize(err error, provider, model string) *Error {
	if err == nil {
		return nil
	}
	var done *Error
	if errors.As(err, &done) {
		return done
	}
	out := &Error{Provider: provider, Model: model, OwnKey: llm.IsCustomerKey(err)}

	if d, ok := entitlement.AsDenied(err); ok {
		out.Code, out.Message = d.Decision.Reason, d.Decision.Message
		if d.Provider != "" {
			out.Provider, out.Model = d.Provider, d.Model
		}
		out.ResetAt, out.Limit, out.Used = d.Decision.ResetAt, d.Decision.Limit, d.Decision.Used
		out.OwnKey = d.Decision.Reason == entitlement.ReasonOwnKeyMissing || d.Decision.Reason == entitlement.ReasonOwnKeyInvalid
		out.SuggestAlternatives = true
		if out.Message == "" {
			out.Message = "You don't have access to this model yet."
		}
		return out
	}

	var pe *llm.ProviderError
	if errors.As(err, &pe) {
		if out.Provider == "" {
			out.Provider = pe.Provider
		}
		out.RetryAfterSeconds = int(pe.RetryAfter.Round(time.Second) / time.Second)
		switch {
		case pe.QuotaExhausted():
			return quota(out)
		case errors.Is(pe, llm.ErrProviderRateLimited):
			return rateLimited(out)
		case errors.Is(pe, llm.ErrProviderAuth):
			if out.OwnKey {
				out.Code = entitlement.ReasonOwnKeyInvalid
				out.Message = "Your API key for this provider was turned down. Check it in Models & keys."
			} else {
				out.Code, out.Message = ModelUnavailable, "This model isn't available right now."
			}
			out.SuggestAlternatives = true
			return out
		case errors.Is(pe, llm.ErrProviderNotConfigured), errors.Is(pe, llm.ErrProviderUnavailable),
			errors.Is(pe, llm.ErrProviderTimeout):
			out.Code, out.Message = ModelUnavailable, "This model isn't available right now."
			out.SuggestAlternatives = true
			return out
		}
	}

	var ie *imagegen.ProviderError
	if errors.As(err, &ie) {
		if out.Provider == "" {
			out.Provider = ie.Provider
		}
		switch ie.Kind {
		case imagegen.FailureModerated:
			out.Code = ContentBlocked
			out.Message = "The image service declined this prompt. Try rewording it."
			return out
		case imagegen.FailureRateLimited:
			if llm.IsQuotaMessage(ie.Msg) {
				return quota(out)
			}
			return rateLimited(out)
		}
	}

	// Unclassified errors (plain text from older paths): read the wording.
	s := strings.ToLower(err.Error())
	switch {
	case llm.IsQuotaMessage(s) || strings.Contains(s, "status 402") || strings.Contains(s, "returned 402"):
		return quota(out)
	case strings.Contains(s, "429") || strings.Contains(s, "rate limit") || strings.Contains(s, "too many requests"):
		return rateLimited(out)
	case entitlement.IsAuthError(err) && out.OwnKey:
		out.Code = entitlement.ReasonOwnKeyInvalid
		out.Message = "Your API key for this provider was turned down. Check it in Models & keys."
		out.SuggestAlternatives = true
		return out
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(s, "timeout") ||
		strings.Contains(s, "status 5") || strings.Contains(s, "returned 5") || strings.Contains(s, "unavailable"):
		out.Code, out.Message = ModelUnavailable, "This model isn't available right now."
		out.SuggestAlternatives = true
		return out
	}
	out.Code, out.Message = ModelError, "Something went wrong with this model. Please try again."
	out.SuggestAlternatives = true
	return out
}

func quota(out *Error) *Error {
	out.Code = ProviderQuotaExceeded
	if out.OwnKey {
		out.Message = "Your account with this provider has run out of credit. Add credit with the provider, or pick another model."
	} else {
		out.Message = "This model has reached its usage limit for now. Pick another model or try later."
	}
	out.SuggestAlternatives = true
	return out
}

func rateLimited(out *Error) *Error {
	out.Code = RateLimited
	out.Message = "This model is busy right now. Try again in a moment, or pick another model."
	out.SuggestAlternatives = true
	return out
}

// Log writes the full failure for the server log (never the key: errors
// carry none) with its normalized code.
func Log(logger *zap.Logger, msg string, err error, n *Error) {
	if logger == nil || err == nil || n == nil {
		return
	}
	logger.Warn(msg, zap.String("code", n.Code), zap.String("provider", n.Provider),
		zap.String("model", n.Model), zap.Bool("own_key", n.OwnKey), zap.Error(err))
}
