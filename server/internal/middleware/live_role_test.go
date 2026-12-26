package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/service"
)

type roleSource struct {
	role  string
	err   error
	calls int
}

func (s *roleSource) EffectiveRole(context.Context, uuid.UUID, uuid.UUID) (string, error) {
	s.calls++
	return s.role, s.err
}

type tokenSaying struct {
	service.JWTService
	claims service.Claims
}

func (j tokenSaying) ParseAccessToken(string) (*service.Claims, error) { return &j.claims, nil }

// A token says "admin" for as long as it lives. What counts is what the person
// holds now.
func TestTheTokensRoleIsNeverTrusted(t *testing.T) {
	jwt := tokenSaying{claims: service.Claims{UserID: uuid.NewString(), OrgID: uuid.NewString(), Role: "admin"}}
	ask := func(chain func(http.Handler) http.Handler, times int) (role string) {
		h := RequireAuth(jwt)(chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			for range times {
				role = GetRole(r.Context())
			}
		})))
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer x")
		h.ServeHTTP(httptest.NewRecorder(), r)
		return role
	}
	if got := ask(func(h http.Handler) http.Handler { return h }, 1); got != "" {
		t.Errorf("without LiveRole the token's role got through: %q", got)
	}
	for name, c := range map[string]struct {
		src  roleSource
		want string
	}{
		"revoked":       {roleSource{role: "viewer"}, "viewer"},
		"still admin":   {roleSource{role: "admin"}, "admin"},
		"lookup failed": {roleSource{role: "admin", err: errors.New("down")}, "viewer"},
	} {
		if got := ask(LiveRole(&c.src, zap.NewNop()), 3); got != c.want || c.src.calls != 1 {
			t.Errorf("%s: %q after %d lookups, want %q after 1", name, got, c.src.calls, c.want)
		}
	}
	src := &roleSource{role: "admin"}
	if ask(LiveRole(src, zap.NewNop()), 0); src.calls != 0 {
		t.Error("looked up a role nobody asked for")
	}
	jwt.claims.OrgID = ""
	if got := ask(LiveRole(src, zap.NewNop()), 1); got != "viewer" {
		t.Errorf("no workspace: %q", got)
	}
}

func TestLiveRoleLeavesAPIKeysAlone(t *testing.T) {
	ctx := context.WithValue(context.Background(), ContextKeyPrincipal, "api_key")
	ctx = context.WithValue(ctx, ContextKeyRole, RoleService)
	src := &roleSource{role: "admin"}
	var got string
	LiveRole(src, zap.NewNop())(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = GetRole(r.Context()) })).
		ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil).WithContext(ctx))
	if got != RoleService || src.calls != 0 {
		t.Errorf("%q after %d lookups", got, src.calls)
	}
}
