package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
)

func (g *notifRig) role(org uuid.UUID, name string) uuid.UUID {
	g.t.Helper()
	var id uuid.UUID
	if err := g.pool.QueryRow(context.Background(), `SELECT id FROM roles WHERE org_id=$1 AND name=$2`, org, name).Scan(&id); err != nil {
		g.t.Fatal(name, err)
	}
	return id
}

func (g *notifRig) customRole(org uuid.UUID, name string, perms ...string) uuid.UUID {
	g.exec(`INSERT INTO roles (org_id, name, permissions) VALUES ($1,$2,$3)`, org, name, perms)
	return g.role(org, name)
}

func (g *notifRig) perms(u notifUser) []string {
	p, err := g.rbac.UserPermissions(context.Background(), u.id, u.org)
	if err != nil {
		g.t.Fatal(err)
	}
	slices.Sort(p)
	return p
}

// everything is all roles and grants, to show that a refusal changed nothing.
func (g *notifRig) everything() (s string) {
	if err := g.pool.QueryRow(context.Background(), `SELECT concat(
		(SELECT string_agg(r::text, ';' ORDER BY id) FROM roles r), (SELECT string_agg(u::text, ';' ORDER BY id) FROM user_roles u))`).Scan(&s); err != nil {
		g.t.Fatal(err)
	}
	return s
}

func grant(u notifUser, role uuid.UUID) map[string]any {
	return map[string]any{"user_id": u.id, "role_id": role}
}

func TestPG_ChangingRolesByRole(t *testing.T) {
	g := newNotifRig(t)
	org, other := g.org(), g.org()
	g.user(org, model.RoleAdmin) // the workspace always keeps a manager
	all := model.SystemRolePermissions[model.RoleAdmin]
	var noRoles []string
	for _, p := range all {
		if p != model.PermRolesManage {
			noRoles = append(noRoles, p)
		}
	}
	g.customRole(org, "all but roles", noRoles...)
	g.customRole(org, "all", all...)
	elsewhere := g.user(other, model.RoleAdmin)
	elsewhere.org = org

	for name, c := range map[string]struct {
		who notifUser
		may bool
	}{
		"viewer":                     {g.user(org, model.RoleViewer), false},
		"finance":                    {g.user(org, model.RoleFinance), false},
		"operator":                   {g.user(org, model.RoleOperator), false},
		"viewer, finance, operator":  {g.user(org, model.RoleViewer, model.RoleFinance, model.RoleOperator), false},
		"no role":                    {g.user(org), false},
		"custom without roles":       {g.user(org, "all but roles"), false},
		"admin of another workspace": {elsewhere, false},
		"admin":                      {g.user(org, model.RoleAdmin), true},
		"custom with everything":     {g.user(org, "all"), true},
	} {
		t.Run(name, func(t *testing.T) {
			mate := g.user(org, model.RoleViewer)
			spare := g.customRole(org, "spare for "+name, model.PermAgentsRead)
			before, mine := g.everything(), g.perms(c.who)
			for _, s := range []struct {
				does, method, path string
				body               map[string]any
				ok                 int
			}{
				{"create", "POST", "/roles", map[string]any{"name": "made by " + name, "permissions": []string{model.PermAgentsRead}}, 201},
				{"assign", "POST", "/assignments", grant(mate, g.role(org, model.RoleOperator)), 200},
				{"remove", "DELETE", "/assignments/" + mate.id.String() + "/" + g.role(org, model.RoleViewer).String(), nil, 204},
				{"delete", "DELETE", "/roles/" + spare.String(), nil, 204},
			} {
				want := s.ok
				if !c.may {
					want = http.StatusForbidden
				}
				if w := g.do(c.who, s.method, "/rbac"+s.path, s.body); w.Code != want {
					t.Errorf("%s: %d, want %d: %s", s.does, w.Code, want, w.Body)
				}
			}
			if !c.may && g.everything() != before {
				t.Error("refused, but something changed")
			}
			// Nobody promotes themselves, with whatever role, admins included.
			for _, r := range []string{model.RoleAdmin, model.RoleOperator, "all"} {
				if w := g.do(c.who, "POST", "/rbac/assignments", grant(c.who, g.role(org, r))); w.Code != http.StatusForbidden {
					t.Errorf("gave themselves %s: %d", r, w.Code)
				}
			}
			if !slices.Equal(g.perms(c.who), mine) {
				t.Errorf("now holds %v, had %v", g.perms(c.who), mine)
			}
			if w := g.do(c.who, "GET", "/rbac/me/permissions", nil); w.Code != 200 {
				t.Errorf("own permissions: %d", w.Code)
			}
		})
	}
}

// Someone who manages roles but is no admin cannot hand out, make, or take away
// what they do not hold: not directly, and not through a second person.
func TestPG_RoleManagersStayWithinTheirOwnPermissions(t *testing.T) {
	g := newNotifRig(t)
	org := g.org()
	g.customRole(org, "people", model.PermRolesManage, model.PermAgentsRead)
	helper := g.customRole(org, "helper", model.PermAgentsRead)
	admin, who, friend := g.user(org, model.RoleAdmin), g.user(org, "people"), g.user(org)
	adminRole, before := g.role(org, model.RoleAdmin), g.everything()
	for does, w := range map[string]*httptest.ResponseRecorder{
		"make a stronger role":       g.do(who, "POST", "/rbac/roles", map[string]any{"name": "strong", "permissions": []string{model.PermAgentsRead, model.PermOrgManage}}),
		"make a friend admin":        g.do(who, "POST", "/rbac/assignments", grant(friend, adminRole)),
		"give themselves a role":     g.do(who, "POST", "/rbac/assignments", grant(who, helper)),
		"take admin from the admin":  g.do(who, "DELETE", "/rbac/assignments/"+admin.id.String()+"/"+adminRole.String(), nil),
		"set up sign-in (no permit)": g.do(who, "POST", "/sso/configs", ssoSettings("https://idp.example")),
	} {
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", does, w.Code, w.Body)
		}
	}
	for does, body := range map[string]map[string]any{
		"unknown permission": {"name": "odd", "permissions": []string{"everything:*"}},
		"built-in name":      {"name": model.RoleAdmin, "permissions": []string{model.PermAgentsRead}},
	} {
		if w := g.do(who, "POST", "/rbac/roles", body); w.Code != 400 {
			t.Errorf("%s: %d %s", does, w.Code, w.Body)
		}
	}
	if g.everything() != before {
		t.Error("refused, but something changed")
	}
	if w := g.do(who, "POST", "/rbac/assignments", grant(friend, helper)); w.Code != 200 {
		t.Errorf("a role within their own: %d %s", w.Code, w.Body)
	}
	// Chat and Telegram call the service: the same rules hold there.
	ctx := context.Background()
	viewer := g.user(org, model.RoleViewer)
	for name, c := range map[string]struct {
		by, to notifUser
		role   uuid.UUID
		want   error
	}{
		"viewer":          {viewer, friend, helper, service.ErrNotRoleManager},
		"viewer to self":  {viewer, viewer, adminRole, service.ErrNotRoleManager},
		"admin to self":   {admin, admin, helper, service.ErrOwnRole},
		"above their own": {who, friend, adminRole, service.ErrBeyondOwn},
	} {
		if err := g.rbac.AssignRole(ctx, org, c.by.id, model.AssignRoleRequest{UserID: c.to.id, RoleID: c.role}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPG_RolesStayInTheirWorkspace(t *testing.T) {
	g := newNotifRig(t)
	mine, theirs := g.org(), g.org()
	admin, mate := g.user(mine, model.RoleAdmin), g.user(mine, model.RoleViewer)
	them := g.user(theirs, model.RoleAdmin)
	theirRole := g.customRole(theirs, "theirs", model.PermAgentsRead)
	before := g.everything()
	for does, w := range map[string]*httptest.ResponseRecorder{
		"their role to my member": g.do(admin, "POST", "/rbac/assignments", grant(mate, theirRole)),
		"my role to their member": g.do(admin, "POST", "/rbac/assignments", grant(them, g.role(mine, model.RoleViewer))),
		"their role to them":      g.do(admin, "POST", "/rbac/assignments", grant(them, theirRole)),
		"delete their role":       g.do(admin, "DELETE", "/rbac/roles/"+theirRole.String(), nil),
		"remove their admin":      g.do(admin, "DELETE", "/rbac/assignments/"+them.id.String()+"/"+g.role(theirs, model.RoleAdmin).String(), nil),
		"remove them, my role":    g.do(admin, "DELETE", "/rbac/assignments/"+them.id.String()+"/"+g.role(mine, model.RoleAdmin).String(), nil),
	} {
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d %s", does, w.Code, w.Body)
		}
	}
	if g.everything() != before {
		t.Error("another workspace's roles changed")
	}
	if w := g.do(admin, "GET", "/rbac/users/"+them.id.String()+"/roles", nil); strings.TrimSpace(w.Body.String()) != "[]" {
		t.Errorf("their roles are visible: %s", w.Body)
	}
	// A grant of another workspace's role, left from before, gives nothing.
	g.exec(`INSERT INTO user_roles (user_id, role_id, org_id) VALUES ($1,$2,$3)`, mate.id, g.role(theirs, model.RoleAdmin), mine)
	if slices.Contains(g.perms(mate), model.PermRolesManage) {
		t.Error("another workspace's admin role counts here")
	}
}

// Since nobody can give themselves a role, the last manager must not be lost.
func TestPG_AWorkspaceKeepsARoleManager(t *testing.T) {
	g := newNotifRig(t)
	org := g.org()
	a, b, adminRole := g.user(org, model.RoleAdmin), g.user(org, model.RoleAdmin), g.role(org, model.RoleAdmin)
	take := func(by, from notifUser) int {
		return g.do(by, "DELETE", "/rbac/assignments/"+from.id.String()+"/"+adminRole.String(), nil).Code
	}
	// Both remove the other at the same moment: one of them must stay.
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, f := range []func() int{func() int { return take(a, b) }, func() int { return take(b, a) }} {
		wg.Add(1)
		go func() { defer wg.Done(); codes[i] = f() }()
	}
	wg.Wait()
	left := a
	if len(g.perms(a)) == 0 {
		left = b
	}
	if len(g.perms(a))+len(g.perms(b)) != len(g.perms(left)) || len(g.perms(left)) == 0 {
		t.Fatalf("%v: a %d, b %d permissions", codes, len(g.perms(a)), len(g.perms(b)))
	}
	if code := take(left, left); code != http.StatusConflict {
		t.Errorf("the last one removed themselves: %d", code)
	}
}

func ssoSettings(issuer string) map[string]any {
	return map[string]any{"provider": "okta", "client_id": "c", "client_secret": "s", "issuer_url": issuer, "redirect_url": "https://app.example/cb", "default_role": "admin"}
}

// Sign-in settings are another way to become admin: whoever runs the identity
// server decides who is signing in.
func TestPG_SignInSettings(t *testing.T) {
	g := newNotifRig(t)
	org, other := g.org(), g.org()
	g.customRole(org, "sso only", model.PermSSOManage)
	admin, victim := g.user(org, model.RoleAdmin), g.user(other, model.RoleAdmin)

	email := ""
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "t", "email": email, "name": "N"})
	}))
	defer idp.Close()

	for name, u := range map[string]notifUser{
		"viewer": g.user(org, model.RoleViewer), "finance": g.user(org, model.RoleFinance), "operator": g.user(org, model.RoleOperator),
		"nobody": g.user(org), "sso only": g.user(org, "sso only"),
	} {
		if w := g.do(u, "POST", "/sso/configs", ssoSettings(idp.URL)); w.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
		if w := g.do(u, "GET", "/sso/configs", nil); (w.Code == 200) != (name == "sso only") {
			t.Errorf("%s reads: %d", name, w.Code)
		}
	}
	w := g.do(admin, "POST", "/sso/configs", ssoSettings(idp.URL))
	var cfg model.SSOConfig
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if w.Code != 201 {
		t.Fatalf("admin: %d %s", w.Code, w.Body)
	}

	ctx := context.Background()
	email = victim.id.String() + "@example.test"
	if u, err := g.sso.ExchangeCode(ctx, org, "okta", "code"); err == nil {
		t.Errorf("signed in as %s of another workspace", u.Email)
	}
	email = admin.id.String() + "@example.test"
	if u, err := g.sso.ExchangeCode(ctx, org, "okta", "code"); err != nil || u.ID != admin.id {
		t.Errorf("own member: %v", err)
	}
	if w := g.do(victim, "DELETE", "/sso/configs/"+cfg.ID.String(), nil); w.Code != 204 {
		t.Errorf("%d", w.Code)
	}
	if list, _ := g.sso.ListConfigs(ctx, org); len(list) != 1 {
		t.Error("another workspace's admin deleted the settings")
	}
}

func TestPG_RunningAgentsByRole(t *testing.T) {
	g := newNotifRig(t)
	org := g.org()
	g.customRole(org, "runner", model.PermAgentsExecute)
	g.customRole(org, "editor", model.PermAgentsCreate, model.PermAgentsRead, model.PermAgentsUpdate)
	elsewhere := g.user(g.org(), model.RoleAdmin)
	elsewhere.org = org
	g.web.Route("/seo", func(r chi.Router) {
		r.Use(middleware.RequireRunPermission(g.rbac))
		for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
			r.MethodFunc(m, "/runs", func(http.ResponseWriter, *http.Request) {})
		}
	})
	for name, c := range map[string]struct {
		who notifUser
		may bool
	}{
		"admin": {g.user(org, model.RoleAdmin), true}, "operator": {g.user(org, model.RoleOperator), true}, "runner": {g.user(org, "runner"), true},
		"viewer": {g.user(org, model.RoleViewer), false}, "finance": {g.user(org, model.RoleFinance), false}, "editor": {g.user(org, "editor"), false},
		"nobody": {g.user(org), false}, "admin of another workspace": {elsewhere, false},
	} {
		for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
			if code := g.do(c.who, m, "/seo/runs", nil).Code; (code == 200) != (c.may || m == "GET") {
				t.Errorf("%s %s: %d", name, m, code)
			}
		}
	}
}
