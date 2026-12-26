package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/config"
	"github.com/jobshout/server/internal/googleauth"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/service"
)

// boot replays the roles migration, as every start of the server does.
func (g *notifRig) boot() {
	g.t.Helper()
	sql, err := os.ReadFile("../../migrations/000032_seed_system_roles.up.sql")
	if err != nil {
		g.t.Fatal(err)
	}
	g.exec(string(sql))
}

// founder is a user whose account was created as an admin.
func (g *notifRig) founder(org uuid.UUID, roles ...string) notifUser {
	u := g.user(org, roles...)
	g.exec(`UPDATE users SET role='admin' WHERE id=$1`, u.id)
	return u
}

func (g *notifRig) legacy(u notifUser) (role string) {
	if err := g.pool.QueryRow(context.Background(), `SELECT role FROM users WHERE id=$1`, u.id).Scan(&role); err != nil {
		g.t.Fatal(err)
	}
	return role
}

func (g *notifRig) effective(u notifUser) string {
	role, err := g.rbac.EffectiveRole(context.Background(), u.id, u.org)
	if err != nil {
		g.t.Fatal(err)
	}
	return role
}

func (g *notifRig) removeRole(by, from notifUser, role string) int {
	return g.do(by, "DELETE", "/rbac/assignments/"+from.id.String()+"/"+g.role(from.org, role).String(), nil).Code
}

func TestPG_ARemovedAdminStaysRemoved(t *testing.T) {
	g := newNotifRig(t)
	org := g.org()
	boss, gone := g.founder(org, model.RoleAdmin), g.founder(org, model.RoleAdmin, model.RoleViewer)
	if code := g.removeRole(boss, gone, model.RoleAdmin); code/100 != 2 {
		t.Fatal(code)
	}
	if got := g.legacy(gone); got != "member" {
		t.Errorf("the legacy field still says %q: an older version would give the role back", got)
	}
	// Also for someone removed by a version that left the field alone.
	g.exec(`UPDATE users SET role='admin' WHERE id=$1`, gone.id)
	g.boot()
	g.boot()
	if got := g.effective(gone); got != model.RoleViewer {
		t.Errorf("after a restart they are %s again", got)
	}
	if g.effective(boss) != model.RoleAdmin || g.legacy(boss) != "admin" {
		t.Error("the other admin changed")
	}
}

func TestPG_RemovingAnotherRoleKeepsAnAdmin(t *testing.T) {
	g := newNotifRig(t)
	org := g.org()
	boss, both := g.founder(org, model.RoleAdmin), g.founder(org, model.RoleAdmin, model.RoleFinance)
	if code := g.removeRole(boss, both, model.RoleFinance); code/100 != 2 {
		t.Fatal(code)
	}
	if g.effective(both) != model.RoleAdmin || g.legacy(both) != "admin" {
		t.Errorf("now %s, legacy %s", g.effective(both), g.legacy(both))
	}
	// A refused removal changes nothing, the legacy field included.
	if code := g.removeRole(boss, both, model.RoleAdmin); code/100 != 2 {
		t.Fatal(code)
	}
	if code := g.removeRole(boss, boss, model.RoleAdmin); code != http.StatusConflict {
		t.Fatal(code)
	}
	if g.effective(boss) != model.RoleAdmin || g.legacy(boss) != "admin" {
		t.Error("the last admin changed")
	}
}

// The migration still does what it is for: a workspace from before roles, or
// one whose registration could not seed them.
func TestPG_BootGivesAWorkspaceWithoutManagersItsAdmins(t *testing.T) {
	g := newNotifRig(t)
	org := uuid.New() // no roles at all
	g.exec(`INSERT INTO organizations (id, name, slug) VALUES ($1,$2,$2)`, org, "old-"+org.String())
	a, b, plain := g.founder(org), g.founder(org), g.user(org)
	healthy := g.org()
	g.user(healthy, model.RoleAdmin)
	stale := g.founder(healthy)
	g.boot()
	if g.effective(a) != model.RoleAdmin || g.effective(b) != model.RoleAdmin || g.effective(plain) != model.RoleMember {
		t.Errorf("%s, %s, %s", g.effective(a), g.effective(b), g.effective(plain))
	}
	if got := g.effective(stale); got != model.RoleMember {
		t.Errorf("a stale legacy admin of a workspace that has one became %s", got)
	}
}

// Everything that answers "who am I" follows the roles held now: the profile,
// new tokens, and requests made with a token from before.
func TestPG_SignInFollowsTheRolesHeldNow(t *testing.T) {
	g := newNotifRig(t)
	ctx := context.Background()
	jwt := service.NewJWTService(&config.Config{JWTSecret: uuid.NewString(), JWTExpiryMinutes: 15, JWTRefreshExpiryDays: 1})
	auth := service.NewAuthService(repository.NewUserRepository(g.pool), repository.NewTokenRepository(g.pool),
		repository.NewOrganizationRepository(g.pool), nil, repository.NewRBACRepository(g.pool), jwt, nil, googleauth.Config{}, service.MobileAuth{}, zap.NewNop())
	email := uuid.NewString() + "@example.test"
	in, err := auth.Register(ctx, model.RegisterRequest{Email: email, Password: "testpass1234", FullName: "F", OrgName: "O " + email})
	if err != nil {
		t.Fatal(err)
	}
	me := notifUser{in.User.ID, *in.User.OrgID}
	seen := func(token string) (role string) {
		h := middleware.RequireAuth(jwt)(middleware.LiveRole(g.rbac, zap.NewNop())(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			role = middleware.GetRole(r.Context())
		})))
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		h.ServeHTTP(httptest.NewRecorder(), r)
		return role
	}
	check := func(when, want string) {
		t.Helper()
		who, err := auth.GetMe(ctx, me.id)
		if err != nil {
			t.Fatal(err)
		}
		again, err := auth.Login(ctx, model.LoginRequest{Email: email, Password: "testpass1234"})
		if err != nil {
			t.Fatal(err)
		}
		claims, err := jwt.ParseAccessToken(again.AccessToken)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{seen(in.AccessToken), who.Role, again.User.Role, claims.Role}
		if !slices.Equal(got, []string{want, want, want, want}) {
			t.Errorf("%s: old token, profile, sign-in, new token = %v, want %s", when, got, want)
		}
	}
	check("after registering", model.RoleAdmin)
	boss := g.user(me.org, model.RoleAdmin)
	if code := g.removeRole(boss, me, model.RoleAdmin); code/100 != 2 {
		t.Fatal(code)
	}
	g.exec(`UPDATE users SET role='admin' WHERE id=$1`, me.id) // must not matter
	check("after losing it", model.RoleMember)
}
