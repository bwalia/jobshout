package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ownedBy says, per kind of thing, whether id $1 belongs to workspace $2.
var ownedBy = map[string]string{
	"agent":     `SELECT 1 FROM agents WHERE id = $1 AND org_id = $2`,
	"project":   `SELECT 1 FROM projects WHERE id = $1 AND org_id = $2`,
	"task":      `SELECT 1 FROM tasks t JOIN projects p ON p.id = t.project_id WHERE t.id = $1 AND p.org_id = $2`,
	"goal":      `SELECT 1 FROM agent_goals WHERE id = $1 AND org_id = $2`,
	"execution": `SELECT 1 FROM agent_executions WHERE id = $1 AND org_id = $2`,
	"workflow":  `SELECT 1 FROM workflows WHERE id = $1 AND org_id = $2`,
	"article":   `SELECT 1 FROM blog_articles WHERE id = $1 AND org_id = $2`,
	"blog run":  `SELECT 1 FROM blog_runs WHERE id = $1 AND org_id = $2`,
	"plugin":    `SELECT 1 FROM plugins WHERE id = $1 AND org_id = $2`,
	"mcp":       `SELECT 1 FROM mcp_servers WHERE id = $1 AND org_id = $2`,
	"policy":    `SELECT 1 FROM agent_policies WHERE id = $1 AND org_id = $2`,
	"budget":    `SELECT 1 FROM org_budgets WHERE id = $1 AND org_id = $2`,
	"provider":  `SELECT 1 FROM llm_provider_configs WHERE id = $1 AND org_id = $2`,
	"user":      `SELECT 1 FROM users WHERE id = $1 AND org_id = $2`,
	"task link": `SELECT 1 FROM integration_task_links l JOIN integrations i ON i.id = l.integration_id WHERE l.id = $1 AND i.org_id = $2`,
	// Rows without a workspace are shared: everyone reads them, nobody edits them.
	"price":        `SELECT 1 FROM pricing_configs WHERE id = $1 AND org_id = $2`,
	"skill":        `SELECT 1 FROM skills WHERE id = $1 AND org_id = $2`,
	"usable skill": `SELECT 1 FROM skills WHERE id = $1 AND (org_id = $2 OR org_id IS NULL)`,
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Ownership keeps requests inside the caller's workspace. Another workspace's
// thing answers 404, exactly like a missing one.
type Ownership struct{ db rowQuerier }

func NewOwnership(db rowQuerier) *Ownership { return &Ownership{db: db} }

// check writes the refusal itself when it returns false.
func (o *Ownership) check(w http.ResponseWriter, r *http.Request, kind, raw string) bool {
	id, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		respondJSONStatus(w, http.StatusBadRequest, "invalid "+kind+" id")
		return false
	}
	org, err := uuid.Parse(GetOrgID(r.Context()))
	if err != nil {
		respondForbidden(w, "invalid org identity")
		return false
	}
	var one int
	switch err := o.db.QueryRow(r.Context(), ownedBy[kind], id, org).Scan(&one); {
	case err == nil:
		return true
	case errors.Is(err, pgx.ErrNoRows):
		respondJSONStatus(w, http.StatusNotFound, strings.TrimPrefix(kind, "usable ")+" not found")
	default:
		respondJSONStatus(w, http.StatusInternalServerError, "failed to check access")
	}
	return false
}

func mustKnow(kind string) {
	if ownedBy[kind] == "" {
		panic("ownership: unknown kind " + kind)
	}
}

// Path guards the routes whose URL parameter names a thing of this kind.
func (o *Ownership) Path(kind, param string) func(http.Handler) http.Handler {
	mustKnow(kind)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if o.check(w, r, kind, chi.URLParam(r, param)) {
				next.ServeHTTP(w, r)
			}
		})
	}
}

// Query guards an optional filter in the query string.
func (o *Ownership) Query(kind, name string) func(http.Handler) http.Handler {
	mustKnow(kind)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if raw := r.URL.Query().Get(name); raw != "" && !o.check(w, r, kind, raw) {
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Body guards the ids a JSON body refers to. Each ref is "path=kind", a path
// being a field or "list.field": "steps.agent_id=agent". Values that are no id
// are left for the handler to refuse.
func (o *Ownership) Body(refs ...string) func(http.Handler) http.Handler {
	paths := make([][]string, len(refs))
	kinds := make([]string, len(refs))
	for i, ref := range refs {
		path, kind, _ := strings.Cut(ref, "=")
		mustKnow(kind)
		paths[i], kinds[i] = strings.Split(path, "."), kind
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, err := io.ReadAll(r.Body)
			_ = r.Body.Close()
			if err != nil {
				respondJSONStatus(w, http.StatusBadRequest, "could not read the request")
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
			for i, path := range paths {
				for _, v := range valuesAt(raw, path) {
					if _, err := uuid.Parse(strings.TrimSpace(v)); err == nil && !o.check(w, r, kinds[i], v) {
						return
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// valuesAt finds the strings at path, reading the body as encoding/json does
// for the handler: field names match in any case, a repeated field counts every
// time, and whatever follows the first value is ignored.
func valuesAt(raw []byte, path []string) (out []string) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	first, err := dec.Token()
	if err != nil {
		return nil
	}
	switch first {
	case json.Delim('['):
		for dec.More() {
			var item json.RawMessage
			if dec.Decode(&item) != nil {
				return out
			}
			out = append(out, valuesAt(item, path)...)
		}
	case json.Delim('{'):
		for len(path) > 0 && dec.More() {
			key, err := dec.Token()
			if err != nil {
				return out
			}
			var v json.RawMessage
			if dec.Decode(&v) != nil {
				return out
			}
			if name, _ := key.(string); strings.EqualFold(name, path[0]) {
				out = append(out, valuesAt(v, path[1:])...)
			}
		}
	default:
		if s, ok := first.(string); ok && len(path) == 0 {
			out = append(out, s)
		}
	}
	return out
}
