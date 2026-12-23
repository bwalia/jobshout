package middleware

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/database"
)

type onlyMine struct{ id uuid.UUID }

type oneRow bool

func (r oneRow) Scan(...any) error {
	if r {
		return nil
	}
	return pgx.ErrNoRows
}

func (m onlyMine) QueryRow(_ context.Context, _ string, args ...any) pgx.Row {
	return oneRow(args[0] == m.id)
}

func TestOwnershipOfIDsInTheBody(t *testing.T) {
	mine, theirs := uuid.New(), uuid.New()
	o := NewOwnership(onlyMine{mine})
	reached := ""
	h := o.Body("agent_id=agent", "steps.agent_id=agent")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		reached = string(b)
	}))
	bad := theirs.String()
	for body, want := range map[string]int{
		`{"agent_id":"` + mine.String() + `"}`: 200,
		`{"agent_id":null,"steps":null}`:       200,
		`{"agent_id":""}`:                      200,
		`{"agent_id":"nonsense"}`:              200, // the handler refuses it
		`not json`:                             200,
		``:                                     200,
		`{"metadata":{"agent_id":"` + bad + `"}}`:                                     200, // free text, not a reference
		`{"agent_id":"` + bad + `"}`:                                                  404,
		`{"AGENT_ID":"` + bad + `"}`:                                                  404,
		`{"\u0061gent_id":"` + bad + `"}`:                                             404,
		`{"agent_id":" ` + bad + ` "}`:                                                404,
		`{"agent_id":"{` + bad + `}"}`:                                                404,
		`{"agent_id":"urn:uuid:` + bad + `"}`:                                         404,
		`{"agent_id":"` + strings.ReplaceAll(bad, "-", "") + `"}`:                     404,
		`{"agent_id":"` + mine.String() + `","agent_id":"` + bad + `"}`:               404,
		`{"agent_id":"` + bad + `","agent_id":"` + mine.String() + `"}`:               404,
		`{"agent_id":"` + bad + `"} trailing`:                                         404,
		`{"steps":[{"agent_id":"` + mine.String() + `"},{"Agent_Id":"` + bad + `"}]}`: 404,
		`{"steps":[],"Steps":[{"agent_id":"` + bad + `"}]}`:                           404,
	} {
		reached = "-"
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r = r.WithContext(context.WithValue(r.Context(), ContextKeyOrgID, uuid.NewString()))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: %d, want %d", body, w.Code, want)
		}
		if want == 200 && reached != body {
			t.Errorf("handler read %q, want %q", reached, body)
		}
		if want != 200 && reached != "-" {
			t.Errorf("%s reached the handler", body)
		}
	}
}

func TestOwnershipOfThePathAndQuery(t *testing.T) {
	mine := uuid.New()
	o := NewOwnership(onlyMine{mine})
	web := chi.NewRouter()
	ok := func(http.ResponseWriter, *http.Request) {}
	web.With(o.Query("project", "project_id")).Get("/tasks", ok)
	web.Route("/agents/{agentID}", func(r chi.Router) {
		r.Use(o.Path("agent", "agentID"))
		r.Get("/deep/{x}", ok)
	})
	for path, want := range map[string]int{
		"/tasks": 200, "/tasks?project_id=" + mine.String(): 200, "/tasks?project_id=" + uuid.NewString(): 404, "/tasks?project_id=x": 400,
		"/agents/" + mine.String() + "/deep/1": 200, "/agents/" + uuid.NewString() + "/deep/1": 404, "/agents/x/deep/1": 400,
	} {
		for org, want := range map[string]int{uuid.NewString(): want, "": min(want, 200)} {
			r := httptest.NewRequest("GET", path, nil)
			w := httptest.NewRecorder()
			web.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ContextKeyOrgID, org)))
			if org != "" && w.Code != want {
				t.Errorf("%s: %d, want %d", path, w.Code, want)
			}
			if org == "" && path != "/tasks" && w.Code == 200 {
				t.Errorf("%s: let through without a workspace", path)
			}
		}
	}
}

// Every query runs against the real tables, and a stranger's id is not owned.
func TestPG_OwnershipQueriesMatchTheSchema(t *testing.T) {
	dsn := os.Getenv("PLATFORM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PLATFORM_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	name := "owns_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := root.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	cfg := root.Config()
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { pool.Close(); _, _ = root.Exec(ctx, `DROP DATABASE `+name) }()
	if err := database.RunMigrations(ctx, pool, "../../migrations", zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for kind, sql := range ownedBy {
		kinds = append(kinds, kind)
		var one int
		if err := pool.QueryRow(ctx, sql, uuid.New(), uuid.New()).Scan(&one); err != pgx.ErrNoRows {
			t.Errorf("%s: %v", kind, err)
		}
	}
	if !slices.Contains(kinds, "agent") {
		t.Fatal("no kinds")
	}
}
