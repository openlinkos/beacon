package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestWorkspaceAssetsAndDeepLinks(t *testing.T) {
	files := fstest.MapFS{
		"static/workspace/index.html":    &fstest.MapFile{Data: []byte("<title>Beacon</title>")},
		"static/workspace/assets/app.js": &fstest.MapFile{Data: []byte("void 0")},
	}
	mux := http.NewServeMux()
	registerWorkspaceFiles(mux, files)
	for _, tc := range []struct {
		path  string
		code  int
		cache string
	}{
		{"/workspace/", 200, "no-cache"},
		{"/workspace/mcp", 200, "no-cache"},
		{"/workspace/api", 200, "no-cache"},
		{"/workspace/alerts/example/episodes/id", 200, "no-cache"},
		{"/workspace/locations", 200, "no-cache"},
		{"/workspace/maintenance", 200, "no-cache"},
		{"/workspace/machines/edge-1/terminal", 200, "no-cache"},
		{"/workspace/settings", 200, "no-cache"},
		{"/workspace/assets/app.js", 200, "immutable"},
		{"/workspace/assets/missing.js", 404, "no-store"},
		{"/workspace/assets/..%2Findex.html", 404, "no-store"},
		{"/workspace/unknown", 200, "no-cache"},
		{"/workspace/machines/edge-1/unknown", 200, "no-cache"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.code || !strings.Contains(rec.Header().Get("Cache-Control"), tc.cache) {
			t.Errorf("%s: code %d, cache %q", tc.path, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
}
