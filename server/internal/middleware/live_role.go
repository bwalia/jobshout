package middleware

import (
	"context"
	"net/http"
	"sync"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/model"
)

// RoleSource says what role a user holds in an org now.
type RoleSource interface {
	EffectiveRole(ctx context.Context, userID, orgID uuid.UUID) (string, error)
}

// LiveRole makes GetRole answer from the roles the user holds now, not from the
// token or the account's legacy role field, so that taking a role away works at
// once. The lookup runs when a handler first asks, at most once per request. If
// it fails the caller is a viewer for this request, the least anyone can be.
//
// Put it after authentication. API keys keep the role "service".
func LiveRole(roles RoleSource, logger *zap.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			if IsAPIKey(ctx) {
				next.ServeHTTP(w, r)
				return
			}
			live := sync.OnceValue(func() string {
				userID, err := uuid.Parse(GetUserID(ctx))
				if err != nil {
					return model.RoleViewer
				}
				orgID, err := uuid.Parse(GetOrgID(ctx))
				if err != nil {
					return model.RoleViewer
				}
				role, err := roles.EffectiveRole(ctx, userID, orgID)
				if err != nil {
					logger.Error("could not look up the caller's role; treating them as a viewer",
						zap.String("user_id", userID.String()), zap.Error(err))
					return model.RoleViewer
				}
				return role
			})
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, contextKeyLiveRole, live)))
		})
	}
}
