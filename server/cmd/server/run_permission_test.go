package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// routesIn reads main.go's routes: "METHOD /path" to the guards on it, as
// written ("canRun", "runs", or a RequirePermission's permission).
func routesIn(t *testing.T) map[string]string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	guard := func(args []ast.Expr) (s string) {
		for _, a := range args {
			ast.Inspect(a, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && (id.Name == "canRun" || id.Name == "runs" || id.Name == "owns" || id.Name == "ownRun" || strings.HasPrefix(id.Name, "Perm")) {
					s += " " + id.Name
				}
				return true
			})
		}
		return s
	}
	var walk func(body *ast.BlockStmt, path, guards string)
	walk = func(body *ast.BlockStmt, path, guards string) {
		for _, st := range body.List {
			if in, ok := st.(*ast.IfStmt); ok {
				walk(in.Body, path, guards)
				continue
			}
			ex, ok := st.(*ast.ExprStmt)
			if !ok {
				continue
			}
			call, ok := ex.X.(*ast.CallExpr)
			if !ok {
				continue
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			here := guards
			if with, ok := sel.X.(*ast.CallExpr); ok {
				here += guard(with.Args)
			}
			at := path
			if len(call.Args) > 0 {
				if lit, ok := call.Args[0].(*ast.BasicLit); ok {
					p, _ := strconv.Unquote(lit.Value)
					at = strings.TrimSuffix(path+p, "/")
				}
			}
			switch sel.Sel.Name {
			case "Use":
				guards += guard(call.Args)
			case "Route", "Group":
				if fn, ok := call.Args[len(call.Args)-1].(*ast.FuncLit); ok {
					walk(fn.Body, at, here)
				} else {
					out["MOUNT "+at] = here
				}
			case "Get", "Post", "Put", "Patch", "Delete":
				out[strings.ToUpper(sel.Sel.Name)+" "+at] = here
			}
		}
	}
	for _, d := range file.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
			walk(fn.Body, "", "")
		}
	}
	if len(out) < 300 {
		t.Fatalf("found only %d routes: main.go is laid out differently now, so fix this reader", len(out))
	}
	return out
}

// Every route that runs an agent takes the permission to run one.
func TestRunningAnAgentTakesPermission(t *testing.T) {
	routes := routesIn(t)
	const v1 = "/api/v1"
	for route, want := range map[string]string{
		"POST " + v1 + "/agents/{agentID}/execute":       "canRun",
		"POST " + v1 + "/agents/{agentID}/goals":         "canRun",
		"POST " + v1 + "/stream/execute":                 "canRun",
		"POST " + v1 + "/multi-agent/jobs":               "canRun",
		"POST " + v1 + "/tasks/launch":                   "canRun",
		"POST " + v1 + "/tasks/{taskID}/run":             "canRun",
		"POST " + v1 + "/tasks/{taskID}/retry":           "canRun",
		"POST " + v1 + "/tasks/{taskID}/resume":          "canRun",
		"POST " + v1 + "/jobs/{jobID}/retry":             "canRun",
		"POST " + v1 + "/jobs/{jobID}/resume":            "canRun",
		"POST " + v1 + "/jobs/bulk":                      "canRun",
		"POST " + v1 + "/approvals/{approvalID}/decide":  "canRun",
		"POST " + v1 + "/plugins/{pluginID}/execute":     "canRun",
		"POST " + v1 + "/workflows/{workflowID}/execute": "PermWorkflowsExec",
		"MOUNT " + v1 + "/facebook":                      "runs",
	} {
		if got, ok := routes[route]; !ok || !strings.Contains(got, want) {
			t.Errorf("%s: guards %q (found: %v), want %s", route, got, ok, want)
		}
	}
	groups := map[string]int{}
	for _, g := range strings.Fields("blogs research pentest-runs review-runs mail career credit-controller waf-lab seo courses videos marketing-emails linkedin meta-leads secrets-rotation linux-patch ab-testing scheduled-tasks") {
		groups[g] = 0
	}
	for route, got := range routes {
		method, path, _ := strings.Cut(route, " ")
		group, _, _ := strings.Cut(strings.TrimPrefix(path, v1+"/"), "/")
		if _, specialist := groups[group]; !specialist || method == "GET" || strings.Contains(path, "/oauth/callback") {
			continue
		}
		groups[group]++
		if !strings.Contains(got, "runs") {
			t.Errorf("%s has no run permission", route)
		}
	}
	for g, n := range groups {
		if n == 0 {
			t.Errorf("no routes found for %s", g)
		}
	}
}
