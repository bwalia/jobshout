package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/database"
	"github.com/jobshout/server/internal/integration"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/service"
)

// notifRig is the notification routes as main mounts them, over a database of
// its own with the real migrations and the real roles.
type notifRig struct {
	t    *testing.T
	pool *pgxpool.Pool
	repo repository.NotificationConfigRepository
	web  chi.Router
	hook string
	hits atomic.Int32
	rbac service.RBACService
	sso  service.SSOService
}

// countingChannel stands in for Slack.
type countingChannel struct{ hits *atomic.Int32 }

func (countingChannel) Name() string { return "slack" }
func (c countingChannel) Test(context.Context) error {
	c.hits.Add(1)
	return nil
}
func (c countingChannel) Send(ctx context.Context, _ integration.NotificationMessage) error {
	return c.Test(ctx)
}

type notifUser struct{ id, org uuid.UUID }

func newNotifRig(t *testing.T) *notifRig {
	t.Parallel()
	dsn := os.Getenv("PLATFORM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PLATFORM_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := "notif_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := root.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	cfg := root.Config()
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = root.Exec(ctx, `DROP DATABASE `+name)
		root.Close()
	})
	if err := database.RunMigrations(ctx, pool, "../../migrations", zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	g := &notifRig{t: t, pool: pool, repo: repository.NewNotificationConfigRepository(pool), web: chi.NewRouter()}
	// Built at runtime: written out, it looks like a real credential to scanners.
	g.hook = "https://" + strings.Join([]string{"hooks.slack.com", "services", "T0", "B0", "secret"}, "/")
	reg := integration.NewRegistry()
	reg.RegisterNotification("slack", func(model.NotificationConfig) integration.NotificationAdapter { return countingChannel{&g.hits} })
	h := NewNotificationHandler(service.NewNotificationService(g.repo, reg, zap.NewNop()))
	roles := repository.NewRBACRepository(pool)
	g.rbac = service.NewRBACService(roles, zap.NewNop())
	g.sso = service.NewSSOService(repository.NewSSORepository(pool), repository.NewUserRepository(pool), roles, nil, zap.NewNop())
	g.web.Route("/notifications", h.Routes(g.rbac))
	g.web.Route("/rbac", NewRBACHandler(g.rbac).Routes(g.rbac))
	g.web.Route("/sso", NewSSOHandler(g.sso, nil).Routes(g.rbac))
	return g
}

func (g *notifRig) exec(sql string, args ...any) {
	g.t.Helper()
	if _, err := g.pool.Exec(context.Background(), sql, args...); err != nil {
		g.t.Fatal(err)
	}
}

func (g *notifRig) org() uuid.UUID {
	id := uuid.New()
	g.exec(`INSERT INTO organizations (id, name, slug) VALUES ($1,$2,$2)`, id, "org-"+id.String())
	if err := repository.NewRBACRepository(g.pool).EnsureSystemRoles(context.Background(), id); err != nil {
		g.t.Fatal(err)
	}
	return id
}

func (g *notifRig) user(org uuid.UUID, roles ...string) notifUser {
	u := notifUser{uuid.New(), org}
	g.exec(`INSERT INTO users (id, org_id, email, full_name, password) VALUES ($1,$2,$3,'T','x')`, u.id, org, u.id.String()+"@example.test")
	for _, r := range roles {
		g.exec(`INSERT INTO user_roles (user_id, role_id, org_id) SELECT $1, id, $2 FROM roles WHERE org_id=$2 AND name=$3`, u.id, org, r)
	}
	return u
}

func (g *notifRig) channel(org uuid.UUID) *model.NotificationConfig {
	g.t.Helper()
	c := &model.NotificationConfig{OrgID: org, Name: "Team", ChannelType: "slack", WebhookURL: g.hook, Enabled: true, Events: []string{"task.failed"}}
	if err := g.repo.Create(context.Background(), c); err != nil {
		g.t.Fatal(err)
	}
	return c
}

func (g *notifRig) count(org uuid.UUID) int {
	list, err := g.repo.ListByOrg(context.Background(), org)
	if err != nil {
		g.t.Fatal(err)
	}
	return len(list)
}

func (g *notifRig) call(u notifUser, method, path string, body map[string]any) *httptest.ResponseRecorder {
	return g.do(u, method, "/notifications"+path, body)
}

func (g *notifRig) do(u notifUser, method, path string, body map[string]any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
	ctx := context.WithValue(r.Context(), middleware.ContextKeyOrgID, u.org.String())
	r = r.WithContext(context.WithValue(ctx, middleware.ContextKeyUserID, u.id.String()))
	w := httptest.NewRecorder()
	g.web.ServeHTTP(w, r)
	return w
}

type notifStep struct {
	does, method, path string
	body               map[string]any
	ok                 int
}

// steps is everything that can be done with channels, delete last.
func (g *notifRig) steps(id uuid.UUID) []notifStep {
	one := "/" + id.String()
	return []notifStep{
		{"list", "GET", "", nil, 200},
		{"view", "GET", one, nil, 200},
		{"add", "POST", "", map[string]any{"name": "New", "channel_type": "slack", "webhook_url": g.hook, "events": []string{"task.failed"}}, 201},
		{"test", "POST", one + "/test", nil, 200},
		{"edit", "PUT", one, map[string]any{"name": "Changed"}, 200},
		{"delete", "DELETE", one, nil, 204},
	}
}

// Channels are for people who can manage agents.
func TestPG_NotificationsByRole(t *testing.T) {
	g := newNotifRig(t)
	org, other := g.org(), g.org()
	g.exec(`INSERT INTO roles (org_id, name, description, permissions, is_system) VALUES
		($1,'agent-editor','',ARRAY['agents:update'],FALSE), ($1,'agent-runner','',ARRAY['agents:read','agents:execute','org:read'],FALSE)`, org)
	elsewhere := g.user(other, model.RoleAdmin)
	elsewhere.org = org // an admin, but of another workspace

	for name, c := range map[string]struct {
		who notifUser
		may bool
	}{
		"admin":                      {g.user(org, model.RoleAdmin), true},
		"operator":                   {g.user(org, model.RoleOperator), true},
		"viewer and operator":        {g.user(org, model.RoleViewer, model.RoleOperator), true},
		"custom, may change agents":  {g.user(org, "agent-editor"), true},
		"viewer":                     {g.user(org, model.RoleViewer), false},
		"finance":                    {g.user(org, model.RoleFinance), false},
		"viewer and finance":         {g.user(org, model.RoleViewer, model.RoleFinance), false},
		"custom, may only run":       {g.user(org, "agent-runner"), false},
		"no role":                    {g.user(org), false},
		"admin of another workspace": {elsewhere, false},
	} {
		t.Run(name, func(t *testing.T) {
			ch := g.channel(org)
			before, hits := g.count(org), g.hits.Load()
			for _, s := range g.steps(ch.ID) {
				w := g.call(c.who, s.method, s.path, s.body)
				want := s.ok
				if !c.may {
					want = http.StatusForbidden
				}
				if w.Code != want {
					t.Errorf("%s: %d, want %d: %s", s.does, w.Code, want, w.Body)
				}
				if !c.may && strings.Contains(w.Body.String(), "/secret") {
					t.Errorf("%s: refused, but shows the address", s.does)
				}
			}
			if c.may {
				if g.hits.Load() != hits+1 {
					t.Error("the test message was not sent")
				}
				return
			}
			now, err := g.repo.FindByID(context.Background(), org, ch.ID)
			if err != nil || now == nil || now.Name != "Team" || g.count(org) != before || g.hits.Load() != hits {
				t.Errorf("refused, but something changed: %+v, %d of %d channels, %d messages", now, g.count(org), before, g.hits.Load()-hits)
			}
		})
	}

	// Losing the role takes effect at once, not at the next sign-in.
	u := g.user(org, model.RoleOperator)
	if w := g.call(u, "GET", "", nil); w.Code != 200 {
		t.Fatalf("operator: %d", w.Code)
	}
	g.exec(`DELETE FROM user_roles WHERE user_id=$1`, u.id)
	if w := g.call(u, "GET", "", nil); w.Code != http.StatusForbidden {
		t.Errorf("after losing the role: %d", w.Code)
	}
}

// Knowing a channel's id must not let another workspace's admin near it.
func TestPG_NotificationsStayInTheirWorkspace(t *testing.T) {
	g := newNotifRig(t)
	mine, theirs := g.org(), g.org()
	ch := g.channel(mine)
	for _, role := range []string{model.RoleAdmin, model.RoleOperator} {
		u := g.user(theirs, role)
		for _, s := range g.steps(ch.ID) {
			if s.does == "add" {
				continue
			}
			w := g.call(u, s.method, s.path, s.body)
			want := http.StatusNotFound
			if s.does == "list" {
				want = http.StatusOK // their own list, empty
			}
			if w.Code != want || strings.Contains(w.Body.String(), "/secret") || strings.Contains(w.Body.String(), ch.ID.String()) {
				t.Errorf("%s of another workspace, %s: %d %s", role, s.does, w.Code, w.Body)
			}
		}
		// A workspace named in the body is ignored: it lands in their own.
		w := g.call(u, "POST", "", map[string]any{"org_id": mine.String(), "name": "Planted", "channel_type": "slack", "webhook_url": g.hook, "events": []string{"task.failed"}})
		var made model.NotificationConfig
		_ = json.Unmarshal(w.Body.Bytes(), &made)
		if w.Code != 201 || made.OrgID != theirs {
			t.Errorf("%s added to %s: %d", role, made.OrgID, w.Code)
		}
		g.exec(`DELETE FROM notification_configs WHERE org_id=$1`, theirs)
	}
	got, err := g.repo.FindByID(context.Background(), mine, ch.ID)
	if err != nil || got == nil || got.Name != "Team" || got.WebhookURL != g.hook || g.count(mine) != 1 || g.hits.Load() != 0 {
		t.Fatalf("changed or used from another workspace: %+v, %v, %d messages", got, err, g.hits.Load())
	}
	// The repository refuses by itself, whatever a caller passes in.
	stolen := *ch
	stolen.OrgID = theirs
	if err := g.repo.Update(context.Background(), &stolen); err == nil {
		t.Error("the repository let another workspace update it")
	}
}

// Only Slack's and Teams' own addresses can be saved, by adding or by editing.
func TestPG_NotificationsRefuseOtherAddresses(t *testing.T) {
	g := newNotifRig(t)
	org := g.org()
	admin, ch := g.user(org, model.RoleAdmin), g.channel(org)
	for _, bad := range []string{"http://127.0.0.1:8080/x", "http://169.254.169.254/latest/meta-data", "https://jobshout-api.int.svc/x", "https://hooks.slack.com.evil.example/services/x", "https://x.webhook.office.com/webhookb2/x"} {
		if w := g.call(admin, "POST", "", map[string]any{"name": "Bad", "channel_type": "slack", "webhook_url": bad, "events": []string{"task.failed"}}); w.Code != 400 {
			t.Errorf("add %s: %d %s", bad, w.Code, w.Body)
		}
		if w := g.call(admin, "PUT", "/"+ch.ID.String(), map[string]any{"webhook_url": bad}); w.Code != 400 {
			t.Errorf("edit to %s: %d %s", bad, w.Code, w.Body)
		}
	}
	// One saved before the rule can still be switched off.
	g.exec(`UPDATE notification_configs SET webhook_url='http://10.0.0.1/x' WHERE id=$1`, ch.ID)
	if w := g.call(admin, "PUT", "/"+ch.ID.String(), map[string]any{"enabled": false}); w.Code != 200 || g.count(org) != 1 {
		t.Errorf("switch off an old one: %d %s", w.Code, w.Body)
	}
}
