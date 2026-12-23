package middleware

import (
	"net/http"

	"github.com/jobshout/server/internal/model"
)

// RequireRunPermission guards a specialist agent's routes: anything but reading
// (starting, steering, or acting on its results) takes agents:execute, the
// permission its chat tools take. Put it on the whole group, so that a route
// added later is covered.
func RequireRunPermission(rbacSvc RBACService) func(http.Handler) http.Handler {
	need := RequirePermission(rbacSvc, model.PermAgentsExecute)
	return func(next http.Handler) http.Handler {
		guarded := need(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				next.ServeHTTP(w, r)
				return
			}
			guarded.ServeHTTP(w, r)
		})
	}
}
