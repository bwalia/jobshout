package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/agentmodule"
	"github.com/jobshout/server/internal/database"
	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
)

func marketplacePG(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("USAGE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("USAGE_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	db := "mkt_test_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = db
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+db+" WITH (FORCE)")
		admin.Close(ctx)
	})
	if err := database.RunMigrations(ctx, pool, "../../migrations", zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	return pool
}

type fakeCloner struct{ from []uuid.UUID }

func (f *fakeCloner) Clone(_ context.Context, orgID, _, id uuid.UUID, _ string) (*model.Agent, error) {
	f.from = append(f.from, id)
	return &model.Agent{ID: uuid.New(), OrgID: orgID}, nil
}

// The marketplace lists community agents whose optional columns are NULL
// (they used to be skipped silently) and the registered built-in agents as
// templates; a template adds a copy when that keeps its tools, else it
// points at the org's own agent.
func TestMarketplacePG(t *testing.T) {
	pool := marketplacePG(t)
	ctx := context.Background()
	agentmodule.Reset()
	t.Cleanup(agentmodule.Reset)
	desc := "Writes researched articles."
	agentmodule.Register(agentmodule.Module{Builtin: model.BuiltinArticleWriter, Seed: func(uuid.UUID) *model.Agent {
		return &model.Agent{Name: "Article Writer", Role: "Content Writer", Description: &desc}
	}})
	agentmodule.Register(agentmodule.Module{Builtin: "linux_patch", Seed: func(uuid.UUID) *model.Agent {
		return &model.Agent{Name: "Linux Patch Agent", Role: "Patch Engineer",
			Metadata: map[string]any{model.MetadataKeyCategory: model.CategoryAdminInfra}}
	}})

	org := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, 'Org', $2)`, org, "org-"+org.String()[:8]); err != nil {
		t.Fatal(err)
	}
	writer, patch := uuid.New(), uuid.New()
	for id, b := range map[uuid.UUID]string{writer: model.BuiltinArticleWriter, patch: "linux_patch"} {
		if _, err := pool.Exec(ctx, `INSERT INTO agents (id, org_id, name, role, metadata) VALUES ($1, $2, 'x', 'x', jsonb_build_object('builtin', $3::text))`, id, org, b); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO marketplace_agents (name) VALUES ('Community Helper')`); err != nil {
		t.Fatal(err)
	}

	cloner := &fakeCloner{}
	h := NewMarketplaceHandler(pool, cloner, zap.NewNop())
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			c := context.WithValue(req.Context(), middleware.ContextKeyOrgID, org.String())
			c = context.WithValue(c, middleware.ContextKeyUserID, uuid.NewString())
			next.ServeHTTP(w, req.WithContext(c))
		})
	})
	r.Get("/marketplace", h.List)
	r.Post("/marketplace/{agentID}/import", h.Import)
	do := func(method, path string) (int, []byte) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec.Code, rec.Body.Bytes()
	}

	code, body := do("GET", "/marketplace")
	if code != 200 {
		t.Fatalf("list: %d %s", code, body)
	}
	var rows []marketplaceAgentRow
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatal(err)
	}
	byName := map[string]marketplaceAgentRow{}
	for _, row := range rows {
		byName[row.Name] = row
	}
	if _, ok := byName["Community Helper"]; !ok || len(rows) != 3 {
		t.Fatalf("want the community agent and two templates, got %+v", rows)
	}
	aw, lp := byName["Article Writer"], byName["Linux Patch Agent"]
	if aw.ID != "builtin:"+model.BuiltinArticleWriter || !aw.Clonable || aw.AgentID != writer.String() || aw.Description != desc {
		t.Fatalf("article writer template: %+v", aw)
	}
	if lp.Clonable || lp.AgentID != patch.String() || lp.Category != model.CategoryAdminInfra {
		t.Fatalf("linux patch template: %+v", lp)
	}

	code, body = do("POST", "/marketplace/builtin:linux_patch/import")
	if code != 200 || !strings.Contains(string(body), patch.String()) || !strings.Contains(string(body), `"existing":true`) {
		t.Fatalf("non-clonable template should point at the org's agent: %d %s", code, body)
	}
	code, body = do("POST", "/marketplace/builtin:"+model.BuiltinArticleWriter+"/import")
	if code != 201 || len(cloner.from) != 1 || cloner.from[0] != writer {
		t.Fatalf("clonable template should copy the org's agent: %d %s %v", code, body, cloner.from)
	}
	if code, _ = do("POST", "/marketplace/not-a-uuid/import"); code != 404 {
		t.Fatalf("bad id: %d", code)
	}
}
