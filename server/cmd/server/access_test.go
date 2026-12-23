package main

import (
	"os"
	"strings"
	"testing"
)

func routeList(t *testing.T, file string) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		if line = strings.TrimSpace(line); line != "" && line[0] != '#' {
			out[line] = true
		}
	}
	return out
}

// Every write takes a permission and every route with an id stays inside the
// caller's workspace, unless it is listed in testdata as an exception.
func TestEveryRouteIsGuarded(t *testing.T) {
	open, scoped := routeList(t, "routes_open_to_members.txt"), routeList(t, "routes_scoped_by_handler.txt")
	seen := map[string]bool{}
	for route, guards := range routesIn(t) {
		method, path, _ := strings.Cut(route, " ")
		path, ok := strings.CutPrefix(path, "/api/v1")
		if !ok || method == "MOUNT" {
			continue
		}
		route = method + " " + path
		seen[route] = true
		permission := strings.Contains(guards, "Perm") || strings.Contains(guards, "canRun") || strings.Contains(guards, "runs")
		if method != "GET" && permission == open[route] {
			t.Errorf("%s: takes a permission: %v, listed as open to members: %v", route, permission, open[route])
		}
		owned := strings.Contains(guards, "owns")
		if strings.Contains(path, "{") && owned == scoped[route] {
			t.Errorf("%s: guarded by owns: %v, listed as scoped by its handler: %v", route, owned, scoped[route])
		}
	}
	for _, list := range []map[string]bool{open, scoped} {
		for route := range list {
			if !seen[route] {
				t.Errorf("%s is listed but not routed", route)
			}
		}
	}
}

// Handlers ask GetRole who is an admin. Without LiveRole nobody is, and with
// anything between it and authentication that part would run without an answer.
func TestRolesAreLookedUpLive(t *testing.T) {
	raw, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	var code []string
	for _, line := range strings.Split(string(raw), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "//") {
			code = append(code, line)
		}
	}
	mounts := 0
	for i, line := range code {
		if line == "r.Use(requireAuth)" {
			mounts++
			if code[i+1] != "r.Use(middleware.LiveRole(rbacSvc, logger))" {
				t.Errorf("requireAuth is followed by %s", code[i+1])
			}
		}
	}
	if mounts == 0 || mounts != strings.Count(string(raw), "(requireAuth)") {
		t.Errorf("%d mounts of requireAuth checked", mounts)
	}
}
