package llm

import "context"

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
