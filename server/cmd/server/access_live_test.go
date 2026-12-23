package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/secretbox"
)

// These tests attack a running server through its real routes. Start one on a
// throwaway database, then:
//
//	ACCESS_TEST_API_URL=http://localhost:PORT/api/v1 \
//	ACCESS_TEST_DATABASE_URL=postgres://... go test ./cmd/server -run TestLive
//
// ACCESS_TEST_SECRETS_KEY is that server's SECRETS_ENCRYPTION_KEY, for the MCP
// credentials test. ACCESS_TEST_SERVER_LOG=file, the server's output, also checks it for secrets.

type liveRig struct {
	t    *testing.T
	api  string
	pool *pgxpool.Pool
}

type member struct{ token, id, org, email string }

const livePassword = "testpass1234"

func newLiveRig(t *testing.T) *liveRig {
	api, dsn := os.Getenv("ACCESS_TEST_API_URL"), os.Getenv("ACCESS_TEST_DATABASE_URL")
	if api == "" || dsn == "" {
		t.Skip("ACCESS_TEST_API_URL and ACCESS_TEST_DATABASE_URL not set")
	}
	t.Parallel()
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &liveRig{t: t, api: api, pool: pool}
}

func (g *liveRig) call(token, method, path string, body any) (int, map[string]any, string) {
	g.t.Helper()
	var in io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		in = strings.NewReader(b)
	default:
		raw, _ := json.Marshal(b)
		in = bytes.NewReader(raw)
	}
	r, err := http.NewRequest(method, g.api+path, in)
	if err != nil {
		g.t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w, err := http.DefaultClient.Do(r)
	if err != nil {
		g.t.Fatal(err)
	}
	defer w.Body.Close()
	raw, _ := io.ReadAll(w.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return w.StatusCode, out, string(raw)
}

func (g *liveRig) scan(sql string, args ...any) (s string) {
	g.t.Helper()
	if err := g.pool.QueryRow(context.Background(), sql, args...).Scan(&s); err != nil {
		g.t.Fatalf("%s: %v", sql, err)
	}
	return s
}

// founder registers a workspace and is its admin.
func (g *liveRig) founder() member {
	g.t.Helper()
	m := member{email: "access-" + uuid.NewString() + "@example.test"}
	code, out, raw := g.call("", "POST", "/auth/register", map[string]any{
		"email": m.email, "password": livePassword, "full_name": "Founder", "org_name": "Org " + uuid.NewString()})
	if code/100 != 2 {
		g.t.Fatalf("register: %d %s", code, raw)
	}
	m.token = out["access_token"].(string)
	m.id = g.scan(`SELECT id::text FROM users WHERE email=$1`, m.email)
	m.org = g.scan(`SELECT org_id::text FROM users WHERE email=$1`, m.email)
	return m
}

// join adds a member who holds the named roles, and signs them in.
func (g *liveRig) join(boss member, roles ...string) member {
	g.t.Helper()
	m := member{org: boss.org, email: "access-" + uuid.NewString() + "@example.test"}
	// Everyone's legacy role field says admin, which must not matter anywhere.
	account := "admin"
	m.id = g.scan(`INSERT INTO users (id, email, password, full_name, role, org_id)
		SELECT gen_random_uuid(), $1, password, 'Member', $3, org_id FROM users WHERE id=$2 RETURNING id::text`, m.email, boss.id, account)
	for _, role := range roles {
		g.scan(`INSERT INTO user_roles (user_id, role_id, org_id) SELECT $1, id, org_id FROM roles WHERE org_id=$2 AND name=$3 RETURNING id::text`, m.id, m.org, role)
	}
	code, out, raw := g.call("", "POST", "/auth/login", map[string]any{"email": m.email, "password": livePassword})
	if code != 200 {
		g.t.Fatalf("login: %d %s", code, raw)
	}
	m.token = out["access_token"].(string)
	return m
}

type obj = map[string]any

// things makes one of everything in the member's workspace.
func (g *liveRig) things(m member) map[string]string {
	g.t.Helper()
	ids := map[string]string{"user": m.id}
	n := uuid.NewString()[:8]
	add := func(name, path string, body obj) {
		g.t.Helper()
		code, out, raw := g.call(m.token, "POST", path, body)
		id, _ := out["id"].(string)
		if code/100 != 2 || id == "" {
			g.t.Fatalf("make %s: %d %s", name, code, raw)
		}
		ids[name] = id
	}
	add("agent", "/agents", obj{"name": "Agent " + n, "role": "Helper"})
	add("project", "/projects", obj{"name": "Project " + n})
	add("task", "/tasks", obj{"project_id": ids["project"], "title": "Task " + n})
	add("skill", "/skills", obj{"slug": "skill-" + n, "name": "Skill " + n})
	add("mcp", "/mcp-servers", obj{"name": "MCP " + n, "url": "http://127.0.0.1:9/mcp"})
	add("plugin", "/plugins", obj{"name": "Plugin " + n, "workflow_def": obj{"nodes": []any{}}})
	add("policy", "/governance/policies", obj{"agent_id": ids["agent"]})
	add("budget", "/governance/budgets", obj{"period": "monthly"})
	// Straight to the table: POST /pricing itself fails (SQLSTATE 42P08).
	ids["price"] = g.scan(`INSERT INTO pricing_configs (org_id, provider, model, input_price_per_m_token, output_price_per_m_token) VALUES ($1,'ollama',$2,1,1) RETURNING id::text`, m.org, "m-"+n)
	add("provider", "/llm-providers", obj{"name": "Provider " + n, "provider_type": "ollama", "base_url": "http://127.0.0.1:9", "default_model": "m"})
	add("workflow", "/workflows", obj{"name": "Workflow " + n, "steps": []obj{{"name": "one", "agent_id": ids["agent"], "input_template": "x"}}})
	add("session", "/sessions", obj{"name": "Session " + n})
	add("sprint", "/sprints", obj{"name": "Sprint " + n})
	add("file", "/agents/"+ids["agent"]+"/knowledge", obj{"filename": "a.txt", "content": "secret " + n})
	add("schedule", "/scheduled-tasks", obj{"name": "Schedule " + n, "task_type": "agent", "agent_id": ids["agent"], "schedule_type": "interval", "interval_seconds": 864000})
	ids["execution"] = g.scan(`INSERT INTO agent_executions (id, agent_id, org_id, input_prompt, status) VALUES (gen_random_uuid(),$1,$2,'secret','completed') RETURNING id::text`, ids["agent"], m.org)
	ids["goal"] = g.scan(`INSERT INTO agent_goals (id, agent_id, org_id, goal_text, status) VALUES (gen_random_uuid(),$1,$2,'secret','completed') RETURNING id::text`, ids["agent"], m.org)
	return ids
}

// everything is the workspace's rows, to show that a refusal changed nothing.
func (g *liveRig) everything(org string) string {
	var parts []string
	for _, table := range []string{"agents", "projects", "mcp_servers", "plugins", "agent_policies", "org_budgets", "pricing_configs",
		"llm_provider_configs", "workflows", "sessions", "sprints", "scheduled_tasks", "agent_executions", "agent_goals"} {
		parts = append(parts, table+g.scan(`SELECT COALESCE(string_agg(x::text, ';' ORDER BY x.id), '') FROM `+table+` x WHERE x.org_id=$1`, org))
	}
	parts = append(parts,
		g.scan(`SELECT COALESCE(string_agg(t::text, ';' ORDER BY t.id), '') FROM tasks t JOIN projects p ON p.id=t.project_id WHERE p.org_id=$1`, org),
		g.scan(`SELECT COALESCE(string_agg(c::text, ';' ORDER BY c.id), '') FROM task_comments c JOIN tasks t ON t.id=c.task_id JOIN projects p ON p.id=t.project_id WHERE p.org_id=$1`, org),
		g.scan(`SELECT COALESCE(string_agg(s::text, ';' ORDER BY s.id), '') FROM skills s WHERE s.org_id=$1`, org),
		g.scan(`SELECT COALESCE(string_agg(s::text, ';' ORDER BY s.skill_id), '') FROM agent_skills s JOIN agents a ON a.id=s.agent_id WHERE a.org_id=$1`, org),
		g.scan(`SELECT COALESCE(string_agg(k::text, ';' ORDER BY k.id), '') FROM knowledge_files k JOIN agents a ON a.id=k.agent_id WHERE a.org_id=$1`, org))
	return strings.Join(parts, "\n")
}

func fill(s string, ids map[string]string) string {
	for k, v := range ids {
		s = strings.ReplaceAll(s, "{"+k+"}", v)
	}
	return s
}

// An admin of one workspace gets nothing of another's: reading, changing,
// deleting, or pointing at it from their own things.
func TestLiveWorkspacesAreSeparate(t *testing.T) {
	g := newLiveRig(t)
	victim, thief := g.founder(), g.founder()
	theirs, own := g.things(victim), g.things(thief)
	before := g.everything(victim.org)
	refused := func(method, path string, body any) {
		t.Helper()
		if code, _, raw := g.call(thief.token, method, path, body); code != 404 {
			t.Errorf("%s %s %v: %d, want 404: %.200s", method, path, body, code, raw)
		}
	}
	for _, s := range []string{
		"GET /agents/{agent}", "DELETE /agents/{agent}", "GET /agents/{agent}/export", "GET /agents/{agent}/usage", "GET /agents/{agent}/cost/models",
		"GET /agents/{agent}/executions", "GET /agents/{agent}/goals", "GET /agents/{agent}/skills", "DELETE /agents/{agent}/skills/{skill}",
		"GET /agents/{agent}/knowledge", "GET /agents/{agent}/knowledge/{file}", "DELETE /agents/{agent}/knowledge/{file}", "DELETE /agents/{agent}/knowledge/external/k",
		"GET /metrics/agents/{agent}", "GET /analytics/agents/{agent}",
		"GET /goals/{goal}", "GET /executions/{execution}", "GET /executions/{execution}/langchain-traces", "GET /executions/{execution}/langgraph-snapshots",
		"GET /projects/{project}", "DELETE /projects/{project}", "GET /projects/{project}/tasks", "GET /tasks?project_id={project}",
		"GET /tasks/{task}", "DELETE /tasks/{task}", "GET /tasks/{task}/comments", "GET /tasks/{task}/history", "GET /tasks/{task}/runs",
		"GET /skills/{skill}", "DELETE /skills/{skill}", "GET /mcp-servers/{mcp}", "DELETE /mcp-servers/{mcp}", "GET /mcp-servers/{mcp}/tools",
		"GET /plugins/{plugin}", "DELETE /plugins/{plugin}", "GET /plugins/{plugin}/executions",
		"DELETE /governance/policies/{policy}", "DELETE /governance/budgets/{budget}", "DELETE /pricing/{price}",
		"GET /workflows/{workflow}", "DELETE /workflows/{workflow}", "GET /workflows/{workflow}/runs", "GET /workflows/{workflow}/stream/x",
		"GET /llm-providers/{provider}", "DELETE /llm-providers/{provider}", "GET /sessions/{session}", "DELETE /sessions/{session}",
		"GET /sprints/{sprint}", "DELETE /sprints/{sprint}", "GET /scheduled-tasks/{schedule}", "DELETE /scheduled-tasks/{schedule}",
	} {
		method, path, _ := strings.Cut(fill(s, theirs), " ")
		refused(method, path, nil)
	}
	for s, body := range map[string]obj{
		"PUT /agents/{agent}": {"name": "Stolen"}, "PATCH /agents/{agent}/status": {"status": "paused"}, "POST /agents/{agent}/clone": {"name": "Stolen"},
		"POST /agents/{agent}/execute": {"prompt": "hi"}, "POST /agents/{agent}/goals": {"goal_text": "do something for me"}, "POST /agents/{agent}/estimate": {"prompt": "hi"},
		"POST /agents/{agent}/skills": {"skill_id": own["skill"]}, "POST /agents/{agent}/knowledge": {"filename": "x", "content": "x"},
		"PUT /agents/{agent}/knowledge/{file}": {"content": "x"}, "PUT /agents/{agent}/knowledge/external/k": {"content": "x", "version": 1},
		"PUT /projects/{project}": {"name": "Stolen"},
		"PUT /tasks/{task}":       {"title": "Stolen"}, "PATCH /tasks/{task}/transition": {"status": "done"}, "PUT /tasks/{task}/position": {"status": "done", "position": 1},
		"POST /tasks/{task}/comments": {"body": "x"}, "POST /tasks/{task}/run": {"prompt": "x"}, "POST /tasks/{task}/pause": {}, "POST /tasks/{task}/stop": {}, "POST /tasks/{task}/cancel": {},
		"PUT /skills/{skill}": {"name": "Stolen"}, "PUT /mcp-servers/{mcp}": {"name": "Stolen"}, "PUT /plugins/{plugin}": {"name": "Stolen"}, "POST /plugins/{plugin}/execute": {"input": obj{}},
		"PUT /workflows/{workflow}": {"name": "Stolen"}, "POST /workflows/{workflow}/execute": {}, "PUT /llm-providers/{provider}": {"name": "Stolen"},
		"PUT /sessions/{session}": {"name": "Stolen"}, "PUT /sprints/{sprint}": {"name": "Stolen"}, "PUT /scheduled-tasks/{schedule}": {"name": "Stolen"},
		"POST /scheduled-tasks/{schedule}/run": {},
	} {
		method, path, _ := strings.Cut(fill(s, theirs), " ")
		refused(method, path, body)
	}
	// Their things, named in the body of a request about the thief's own.
	a, pr := theirs["agent"], own["project"]
	for _, c := range []struct {
		does string
		body any
	}{
		{"POST /agents", obj{"name": "Mine", "role": "Helper", "manager_id": a}},
		{"PUT /agents/{agent}", obj{"manager_id": a}},
		{"PUT /agents/{agent}", `{"MANAGER_ID":"` + a + `"}`},
		{"PUT /agents/{agent}", `{"manager_id":"` + own["agent"] + `","manager_id":"` + a + `"}`},
		{"POST /agents/{agent}/skills", obj{"skill_id": theirs["skill"]}},
		{"PUT /organizations/" + thief.org + "/chart", obj{"agents": []obj{{"agent_id": own["agent"], "manager_id": a}}}},
		{"PUT /organizations/" + thief.org + "/chart", obj{"agents": []obj{{"agent_id": a}}}},
		{"POST /tasks", obj{"project_id": theirs["project"], "title": "Planted"}},
		{"POST /tasks", obj{"project_id": pr, "title": "Mine", "parent_id": theirs["task"]}},
		{"POST /tasks", obj{"project_id": pr, "title": "Mine", "assigned_agent_id": a}},
		{"POST /tasks", obj{"project_id": pr, "title": "Mine", "assigned_user_id": theirs["user"]}},
		{"PUT /tasks/{task}", obj{"assigned_agent_id": a}},
		{"PUT /tasks/{task}", obj{"assigned_user_id": theirs["user"]}},
		{"POST /workflows", obj{"name": "Mine", "steps": []obj{{"name": "s", "agent_id": a, "input_template": "x"}}}},
		{"PUT /workflows/{workflow}", obj{"steps": []obj{{"name": "s", "agent_id": a, "input_template": "x"}}}},
		{"POST /governance/policies", obj{"agent_id": a}},
		{"POST /sessions", obj{"name": "Mine", "provider_config_id": theirs["provider"]}},
		{"POST /sessions/{session}/copy-context", obj{"source_session_id": theirs["session"]}},
		{"POST /scheduled-tasks", obj{"name": "Mine", "task_type": "agent", "agent_id": a, "schedule_type": "interval", "interval_seconds": 9999}},
		{"POST /stream/execute", obj{"prompt": "x", "agent_id": a, "engine": "langchain"}},
		{"POST /sprints/{sprint}/agents", obj{"agent_id": a}},
		{"POST /seo/runs", obj{"agent_id": own["agent"], "task_id": theirs["task"]}},
		{"POST /waf-lab/runs", obj{"agent_id": own["agent"], "task_id": theirs["task"]}},
		{"POST /pentest-runs", obj{"agent_id": own["agent"], "task_id": theirs["task"]}},
		{"POST /courses/runs", obj{"agent_id": a}},
	} {
		method, path, _ := strings.Cut(fill(c.does, own), " ")
		refused(method, path, c.body)
	}
	if g.everything(victim.org) != before {
		t.Error("the other workspace changed")
	}
	// Usage totals, with and without naming their agent.
	g.scan(`INSERT INTO usage_rollups (org_id, agent_id, model_provider, model_name, period_type, period_start, exec_count)
		VALUES ($1,$2,'ollama','secret-model','daily',date_trunc('day', now()),7) RETURNING id::text`, victim.org, a)
	for _, q := range []string{"", "?agent_id=" + a} {
		if _, _, raw := g.call(thief.token, "GET", "/analytics/usage"+q, nil); strings.TrimSpace(raw) != "[]" {
			t.Errorf("their usage is visible%s: %.200s", q, raw)
		}
	}
	if _, _, raw := g.call(victim.token, "GET", "/analytics/usage", nil); !strings.Contains(raw, "secret-model") {
		t.Errorf("own usage is missing: %.200s", raw)
	}
	// Shared rows are readable and not editable, by anyone.
	shared := g.scan(`INSERT INTO skills (id, slug, name, kind, config_json, version, status) VALUES (gen_random_uuid(), $1, 'Shared', 'tool', '{}', '1', 'published') RETURNING id::text`, "shared-"+uuid.NewString())
	if code, _, raw := g.call(thief.token, "GET", "/skills/"+shared, nil); code != 200 {
		t.Errorf("read a shared skill: %d %s", code, raw)
	}
	if code, _, raw := g.call(thief.token, "POST", "/agents/"+own["agent"]+"/skills", obj{"skill_id": shared}); code != 204 {
		t.Errorf("use a shared skill: %d %s", code, raw)
	}
	refused("PUT", "/skills/"+shared, obj{"name": "Stolen"})
	refused("DELETE", "/skills/"+shared, nil)
}

// Each role may do exactly what its permissions say, and a refusal changes
// nothing.
func TestLiveRoles(t *testing.T) {
	g := newLiveRig(t)
	boss := g.founder()
	custom := map[string][]string{
		"editor":  {model.PermAgentsRead, model.PermAgentsUpdate},
		"cleaner": {model.PermProjectsRead, model.PermProjectsDelete},
	}
	for name, perms := range custom {
		g.scan(`INSERT INTO roles (org_id, name, permissions) VALUES ($1,$2,$3) RETURNING id::text`, boss.org, name, perms)
	}
	actions := []struct {
		does  string
		body  obj
		needs string
	}{
		{"POST /agents", obj{"name": "New agent", "role": "Helper"}, model.PermAgentsCreate},
		{"PUT /agents/{agent}", obj{"name": "Renamed"}, model.PermAgentsUpdate},
		{"PATCH /agents/{agent}/status", obj{"status": "paused"}, model.PermAgentsUpdate},
		{"POST /agents/{agent}/clone", obj{"name": "Copy"}, model.PermAgentsCreate},
		{"POST /agents/{agent}/knowledge", obj{"filename": "b.txt", "content": "b"}, model.PermAgentsUpdate},
		{"PUT /agents/{agent}/knowledge/{file}", obj{"content": "c"}, model.PermAgentsUpdate},
		{"DELETE /agents/{agent}/knowledge/{file}", nil, model.PermAgentsUpdate},
		{"POST /agents/{agent}/skills", obj{"skill_id": "{skill}"}, model.PermAgentsUpdate},
		{"DELETE /agents/{agent}/skills/{skill}", nil, model.PermAgentsUpdate},
		{"POST /agents/{agent}/goals", obj{"goal_text": ""}, model.PermAgentsExecute}, // refused as empty once allowed
		{"POST /agents/scores/refresh", nil, model.PermAgentsUpdate},
		{"PUT /organizations/{org}/chart", obj{"agents": []obj{{"agent_id": "{agent}"}}}, model.PermAgentsUpdate},
		{"PUT /organizations/{org}", obj{"name": "Renamed"}, model.PermOrgManage},
		{"POST /projects", obj{"name": "New project"}, model.PermProjectsCreate},
		{"PUT /projects/{project}", obj{"name": "Renamed"}, model.PermProjectsUpdate},
		{"POST /tasks", obj{"project_id": "{project}", "title": "New task"}, model.PermTasksCreate},
		{"PUT /tasks/{task}", obj{"title": "Renamed"}, model.PermTasksUpdate},
		{"PATCH /tasks/{task}/transition", obj{"status": "todo"}, model.PermTasksUpdate},
		{"PUT /tasks/{task}/position", obj{"status": "todo", "position": 1}, model.PermTasksUpdate},
		{"POST /tasks/{task}/comments", obj{"body": "Hello"}, model.PermTasksUpdate},
		{"POST /workflows", obj{"name": "New workflow", "steps": []obj{{"name": "s", "agent_id": "{agent}", "input_template": "x"}}}, model.PermWorkflowsCreate},
		{"PUT /workflows/{workflow}", obj{"name": "Renamed"}, model.PermWorkflowsUpdate},
		{"DELETE /workflows/{workflow}", nil, model.PermWorkflowsDelete},
		{"POST /skills", obj{"slug": "new-{n}", "name": "New skill"}, model.PermAgentsUpdate},
		{"PUT /skills/{skill}", obj{"name": "Renamed"}, model.PermAgentsUpdate},
		{"DELETE /skills/{skill}", nil, model.PermAgentsDelete},
		{"POST /mcp-servers", obj{"name": "New", "url": "http://127.0.0.1:9/x"}, model.PermAgentsUpdate},
		{"PUT /mcp-servers/{mcp}", obj{"name": "Renamed"}, model.PermAgentsUpdate},
		{"DELETE /mcp-servers/{mcp}", nil, model.PermAgentsDelete},
		{"POST /plugins", obj{"name": "New plugin {n}", "workflow_def": obj{"nodes": []any{}}}, model.PermAgentsUpdate},
		{"PUT /plugins/{plugin}", obj{"name": "Renamed {n}"}, model.PermAgentsUpdate},
		{"DELETE /plugins/{plugin}", nil, model.PermAgentsDelete},
		{"POST /governance/policies", obj{"agent_id": "{agent}"}, model.PermPoliciesManage},
		{"DELETE /governance/policies/{policy}", nil, model.PermPoliciesManage},
		{"POST /governance/budgets", obj{"period": "monthly"}, model.PermBudgetsManage},
		{"DELETE /governance/budgets/{budget}", nil, model.PermBudgetsManage},
		{"POST /pricing", obj{"provider": "ollama", "model": "new-{n}"}, model.PermBudgetsManage},
		{"DELETE /pricing/{price}", nil, model.PermBudgetsManage},
		{"POST /llm-providers", obj{"name": "New {n}", "provider_type": "ollama", "default_model": "m"}, model.PermOrgManage},
		{"PUT /llm-providers/{provider}", obj{"name": "Renamed {n}"}, model.PermOrgManage},
		{"DELETE /llm-providers/{provider}", nil, model.PermOrgManage},
		{"POST /sessions", obj{"name": "New session"}, model.PermAgentsExecute},
		{"PUT /sessions/{session}", obj{"name": "Renamed"}, model.PermAgentsExecute},
		{"DELETE /sessions/{session}", nil, model.PermAgentsExecute},
		{"POST /sprints", obj{"name": "New sprint"}, model.PermProjectsCreate},
		{"PUT /sprints/{sprint}", obj{"name": "Renamed"}, model.PermProjectsUpdate},
		{"POST /sprints/{sprint}/agents", obj{"agent_id": "{agent}"}, model.PermProjectsUpdate},
		{"DELETE /sprints/{sprint}", nil, model.PermProjectsDelete},
		{"DELETE /scheduled-tasks/{schedule}", nil, model.PermAgentsExecute},
		{"DELETE /agents/{agent}", nil, model.PermAgentsDelete},
		{"DELETE /projects/{project}", nil, model.PermProjectsDelete},
	}
	for name, roles := range map[string][]string{
		"admin": {"admin"}, "operator": {"operator"}, "finance": {"finance"}, "viewer": {"viewer"}, "no role": nil,
		"custom editor": {"editor"}, "custom cleaner": {"cleaner"}, "viewer and finance": {"viewer", "finance"},
	} {
		t.Run(name, func(t *testing.T) {
			g := &liveRig{t: t, api: g.api, pool: g.pool}
			who, ids := g.join(boss, roles...), g.things(boss)
			ids["org"], ids["n"] = boss.org, uuid.NewString()[:8]
			var holds []string
			for _, r := range roles {
				holds = append(append(holds, model.SystemRolePermissions[r]...), custom[r]...)
			}
			for _, a := range actions {
				method, path, _ := strings.Cut(fill(a.does, ids), " ")
				var body any
				if a.body != nil {
					raw, _ := json.Marshal(a.body)
					body = fill(string(raw), ids)
				}
				may := slices.Contains(holds, a.needs)
				rows := func() string {
					if may {
						return ""
					}
					return g.mine(ids)
				}
				before := rows()
				code, _, raw := g.call(who.token, method, path, body)
				want := "2xx"
				ok := code/100 == 2 || (a.does == "POST /agents/{agent}/goals" && code == 400) || (a.does == "POST /pricing" && code == 500)
				if !may {
					want, ok = "403", code == 403
				}
				if !ok {
					t.Errorf("%s: %d, want %s: %.200s", a.does, code, want, raw)
				}
				if rows() != before {
					t.Errorf("%s: refused, but something changed", a.does)
				}
			}
			// Deleting a task: admins any, operators their own, others none.
			code, _, raw := g.call(who.token, "DELETE", "/tasks/"+g.things(boss)["task"], nil)
			if want := map[bool]int{true: 0, false: 403}[slices.Contains(holds, model.PermTasksDelete)]; want != 0 && code != want {
				t.Errorf("delete someone's task: %d, want %d: %s", code, want, raw)
			}
			for _, path := range []string{"/agents", "/projects", "/tasks", "/rbac/me/permissions"} {
				if code, _, raw := g.call(who.token, "GET", path, nil); code != 200 {
					t.Errorf("read %s: %d %s", path, code, raw)
				}
			}
		})
	}
}

// No member of any role gets an MCP server's credential back: not from reading
// or changing it, nor from errors; and changing its address does not send it
// somewhere new.
func TestLiveMCPCredentialsStayHidden(t *testing.T) {
	g := newLiveRig(t)
	key := strings.Join([]string{"mcp", "live", strings.ReplaceAll(uuid.NewString(), "-", "")}, "-")
	// This server repeats what it was sent, in an error.
	var got atomic.Value
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Header.Get("Authorization"))
		w.WriteHeader(401)
		io.WriteString(w, "refused "+r.Header.Get("Authorization")+" at "+r.URL.String())
	}))
	defer echo.Close()
	boss, stranger := g.founder(), g.founder()
	g.scan(`INSERT INTO roles (org_id, name, permissions) VALUES ($1,'editor',$2) RETURNING id::text`, boss.org, []string{model.PermAgentsRead, model.PermAgentsUpdate})
	g.scan(`INSERT INTO roles (org_id, name, permissions) VALUES ($1,'cleaner',$2) RETURNING id::text`, boss.org, []string{model.PermProjectsRead})
	address := echo.URL + "/s/" + key + "/mcp?api_key=" + key
	make := func(t *testing.T) string {
		code, out, raw := g.call(boss.token, "POST", "/mcp-servers", obj{"name": "Echo", "url": address, "auth_header": "Bearer " + key})
		if code != 201 || strings.Contains(raw, key) || out["has_auth_header"] != true {
			t.Fatalf("create: %d %s", code, raw)
		}
		return out["id"].(string)
	}
	box, err := secretbox.New(os.Getenv("ACCESS_TEST_SECRETS_KEY"))
	if err != nil || !box.Enabled() {
		t.Fatal("ACCESS_TEST_SECRETS_KEY not set")
	}
	// What is saved, decrypted; in the database itself it is never readable.
	stored := func(id string) string {
		var out []string
		for _, column := range []string{"url", "COALESCE(auth_header,'none')"} {
			raw := g.scan(`SELECT `+column+` FROM mcp_servers WHERE id=$1`, id)
			if strings.Contains(raw, key) || (raw != "none" && !secretbox.IsSealed(raw)) {
				t.Errorf("%s is not encrypted in the database", column)
			}
			plain, err := box.Open(raw)
			if err != nil {
				t.Errorf("%s: %v", column, err)
			}
			out = append(out, plain)
		}
		return strings.Join(out, " ")
	}
	for name, roles := range map[string][]string{"admin": {"admin"}, "operator": {"operator"}, "finance": {"finance"}, "viewer": {"viewer"},
		"no role": nil, "custom editor": {"editor"}, "custom cleaner": {"cleaner"}, "viewer and finance": {"viewer", "finance"}, "another workspace": nil} {
		t.Run(name, func(t *testing.T) {
			g := &liveRig{t: t, api: g.api, pool: g.pool}
			id := make(t)
			who := stranger
			reads, edits := 404, 404
			if name != "another workspace" {
				who = g.join(boss, roles...)
				reads, edits = 403, 403
				if slices.ContainsFunc(roles, func(r string) bool { return r != "finance" && r != "cleaner" }) {
					reads = 200
				}
				if slices.Contains([]string{"admin", "operator", "custom editor"}, name) {
					edits = 200
				}
			}
			ask := func(want int, method, path string, body any) string {
				t.Helper()
				code, _, raw := g.call(who.token, method, path, body)
				if code != want {
					t.Errorf("%s %s %v: %d, want %d: %.200s", method, path, body, code, want, raw)
				}
				if strings.Contains(raw, key) || strings.Contains(raw, secretbox.Prefix) || strings.Contains(raw, `"auth_header"`) {
					t.Errorf("%s %s shows the credential: %s", method, path, raw)
				}
				return raw
			}
			one := "/mcp-servers/" + id
			if name == "another workspace" {
				if raw := ask(200, "GET", "/mcp-servers", nil); strings.TrimSpace(raw) != "[]" {
					t.Errorf("sees another workspace's servers: %s", raw)
				}
			} else {
				ask(reads, "GET", "/mcp-servers", nil)
			}
			ask(reads, "GET", one, nil)
			tools := reads
			if reads == 200 {
				tools = 502 // the echo server's refusal
			}
			ask(tools, "GET", one+"/tools", nil)
			before := stored(id)
			ask(edits, "PUT", one, obj{"name": "Renamed", "url": echo.URL + "/…"}) // as the API shows it
			if stored(id) != before {
				t.Error("renaming changed the address or the credential")
			}
			moved := edits
			if edits == 200 {
				moved = 400
			}
			ask(moved, "PUT", one, obj{"url": "http://127.0.0.1:9/mine"})
			if stored(id) != before {
				t.Error("the credential could be sent to a new address")
			}
			if edits != 200 {
				ask(edits, "PUT", one, obj{"auth_header": ""})
				if stored(id) != before {
					t.Error("refused, but something changed")
				}
				return
			}
			if got.Load() != "Bearer "+key {
				t.Errorf("the server itself must still get the credential, got %v", got.Load())
			}
			ask(200, "PUT", one, obj{"url": "http://127.0.0.1:9/mine", "auth_header": "Bearer new-" + key})
			if s := stored(id); s != "http://127.0.0.1:9/mine Bearer new-"+key {
				t.Errorf("new address and credential not saved: %s", s)
			}
			ask(502, "GET", one+"/tools", nil)
			ask(200, "PUT", one, obj{"auth_header": ""})
			if s := stored(id); s != "http://127.0.0.1:9/mine none" {
				t.Errorf("credential not removed: %s", s)
			}
		})
	}
	// The server's own log, when the test knows where it is.
	if path := os.Getenv("ACCESS_TEST_SERVER_LOG"); path != "" {
		log, err := os.ReadFile(path)
		if err != nil || !bytes.Contains(log, []byte("mcp tools registered")) {
			t.Errorf("that is not the server's log (%v)", err)
		}
		if bytes.Contains(log, []byte(key)) {
			t.Error("the credential is in the server's log")
		}
	}
}

// mine is the rows of these things only: the roles run side by side.
func (g *liveRig) mine(ids map[string]string) string {
	var out []string
	for name, table := range map[string]string{"agent": "agents", "project": "projects", "task": "tasks", "skill": "skills", "mcp": "mcp_servers",
		"plugin": "plugins", "policy": "agent_policies", "budget": "org_budgets", "price": "pricing_configs", "provider": "llm_provider_configs",
		"workflow": "workflows", "session": "sessions", "sprint": "sprints", "file": "knowledge_files", "schedule": "scheduled_tasks"} {
		out = append(out, g.scan(`SELECT COALESCE((SELECT x::text FROM `+table+` x WHERE id=$1), 'gone')`, ids[name]))
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

// Taking the admin role away works on the session that is already open.
func TestLiveARemovedAdminLosesItAtOnce(t *testing.T) {
	g := newLiveRig(t)
	boss := g.founder()
	gone := g.join(boss, model.RoleAdmin, model.RoleViewer)
	expect := func(when string, usage, rename int, role string) {
		t.Helper()
		if code, _, raw := g.call(gone.token, "GET", "/usage/summary?scope=org", nil); code != usage {
			t.Errorf("%s: everyone's usage: %d %s", when, code, raw)
		}
		if code, _, raw := g.call(gone.token, "PUT", "/organizations/"+boss.org, obj{"name": "By them"}); code != rename {
			t.Errorf("%s: rename: %d %s", when, code, raw)
		}
		if _, me, _ := g.call(gone.token, "GET", "/auth/me", nil); me["role"] != role {
			t.Errorf("%s: the profile says %v", when, me["role"])
		}
	}
	expect("as an admin", 200, 200, "admin")
	adminRole := g.scan(`SELECT id::text FROM roles WHERE org_id=$1 AND name='admin'`, boss.org)
	if code, _, raw := g.call(boss.token, "DELETE", "/rbac/assignments/"+gone.id+"/"+adminRole, nil); code/100 != 2 {
		t.Fatalf("%d %s", code, raw)
	}
	expect("after losing it", 403, 403, "viewer")
}
