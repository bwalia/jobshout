package llm

import (
	"context"
	"errors"
)

type keySourceKey struct{}

// WithKeySource tags calls made under ctx with whose API key pays for them:
// "platform" (JobShout's) or "customer" (the org's own). Usage records carry
// it, so only platform usage counts toward subscription limits.
func WithKeySource(ctx context.Context, source string) context.Context {
	return context.WithValue(ctx, keySourceKey{}, source)
}

// KeySourceFrom returns the key source set by WithKeySource, or "".
func KeySourceFrom(ctx context.Context) string {
	s, _ := ctx.Value(keySourceKey{}).(string)
	return s
}

// noFallbackError marks a failure no fallback may answer for: a call made on
// a customer's own key, or one the org was refused. Re-running it on the
// server's providers would spend JobShout's keys on a call that must not.
type noFallbackError struct{ error }

func (e noFallbackError) Unwrap() error { return e.error }

// NoFallback marks err so no fallback (Ollama, another provider) retries it.
func NoFallback(err error) error {
	if err == nil || IsNoFallback(err) {
		return err
	}
	return noFallbackError{err}
}

// IsNoFallback reports whether err was marked with NoFallback.
func IsNoFallback(err error) bool {
	var nf noFallbackError
	return errors.As(err, &nf)
}
