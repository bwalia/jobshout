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
