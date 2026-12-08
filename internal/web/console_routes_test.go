package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestConsoleRouteScopes: a page beneath one the console's menu shows only to those with a scope says
// so itself, so that whoever opens it directly without the scope reads that it is not theirs, rather
// than a page whose every request is refused.
func TestConsoleRouteScopes(t *testing.T) {
	files, err := filepath.Glob("../../frontend/src/areas/*/index.tsx")
	if err != nil || len(files) == 0 {
		t.Fatalf("no areas in the console: %v", err)
	}
	navItem := regexp.MustCompile(`(?s)\{\s*key: '[^']*',[^{}]*?path: '([^']+)'[^{}]*?\}`)
	navScope := regexp.MustCompile(`scope: '([^']+)'`)
	route := regexp.MustCompile(`\{ path: '([^']+)',(.*?)render:`)
	scoped := map[string]string{} // a menu item's path: its scope
	var routes [][2]string        // a route's path, and what it says before it renders
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range navItem.FindAllStringSubmatch(string(src), -1) {
			if s := navScope.FindStringSubmatch(m[0]); s != nil && m[1] != "/" {
				scoped[m[1]] = s[1]
			}
		}
		for _, m := range route.FindAllStringSubmatch(string(src), -1) {
			routes = append(routes, [2]string{m[1], m[2]})
		}
	}
	if len(scoped) == 0 || len(routes) == 0 {
		t.Fatal("the menu and the routes were not read")
	}
	for _, r := range routes {
		for path, scope := range scoped {
			if (r[0] == path || strings.HasPrefix(r[0], path+"/")) && !strings.Contains(r[1], "scope:") && !strings.Contains(r[1], "public: true") {
				t.Errorf("%s, beneath %s (%s), has no scope", r[0], path, scope)
			}
		}
	}
}
