package api

import (
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// A browser monitor's page lists its screenshots, each with the route of its image; the route answers
// the JPEG as an image alone, to a reader of monitors.
func TestMonitorScreenshots(t *testing.T) {
	t.Parallel()
	e, c, _ := setupMonitors(t)
	read := e.Token(t, "reader", "status:read")
	write := e.Token(t, "claude-code", "status:read", "config:write")
	none := e.Token(t, "a-machine-user", "machines:ssh")
	if code, out := c.do("POST", "/api/v1/monitors", write, `{"id": "shop", "name": "Shop", "type": "browser", "target": "https://shop.example.com/",
		"locations": ["edge-1"], "browser": {"keyword": "Welcome", "viewport_width": 390, "viewport_height": 844}}`); code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/monitors", write, `{"id": "nowhere", "type": "browser", "target": "https://shop.example.com/"}`); code != 422 ||
		!strings.Contains(out["error"].(string), "locations") {
		t.Fatalf("a browser monitor checked from nowhere in particular: %d %v", code, out)
	}
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 'j', 'p', 'g'}
	at := time.Now().Add(-time.Minute).UTC().Truncate(time.Millisecond)
	if _, err := e.Store.PutScreenshot(store.Screenshot{Monitor: "shop", Location: "edge-1", Kind: store.ScreenshotFailure, At: at,
		Reason: "http_status", HTTPStatus: 503, Data: jpeg}); err != nil {
		t.Fatal(err)
	}
	code, out := c.do("GET", "/api/v1/monitors/shop", read, "")
	shots, _ := out["screenshots"].([]any)
	if code != 200 || len(shots) != 1 {
		t.Fatalf("detail: %d %v", code, out["screenshots"])
	}
	s := shots[0].(map[string]any)
	if s["location"] != "edge-1" || s["kind"] != "failure" || s["reason"] != "http_status" || s["http_status"] != float64(503) ||
		s["url"] != "/api/v1/monitors/shop/screenshots/edge-1/failure" || s["size"] != float64(len(jpeg)) {
		t.Fatalf("screenshot: %v", s)
	}
	resp, body := c.get("/api/v1/monitors/shop/screenshots/edge-1/failure", read, "")
	h := resp.Header
	if resp.StatusCode != 200 || body != string(jpeg) || h.Get("Content-Type") != "image/jpeg" || h.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(h.Get("Content-Security-Policy"), "default-src 'none'") || h.Get("Last-Modified") == "" {
		t.Fatalf("image: %d %v %q", resp.StatusCode, h, body)
	}
	for path, want := range map[string]string{
		"/api/v1/monitors/shop/screenshots/edge-1/success": "screenshot.not_found",
		"/api/v1/monitors/shop/screenshots/edge-2/failure": "screenshot.not_found",
		"/api/v1/monitors/shop/screenshots/edge-1/latest":  "bad_input",
		"/api/v1/monitors/gone/screenshots/edge-1/failure": "monitor.not_found",
	} {
		if _, out := c.do("GET", path, read, ""); out["code"] != want {
			t.Errorf("%s: %v, want %s", path, out, want)
		}
	}
	if code, out := c.do("GET", "/api/v1/monitors/shop/screenshots/edge-1/failure", none, ""); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("without status:read: %d %v", code, out)
	}
	// another type's page lists none
	if code, out := c.do("POST", "/api/v1/monitors", write, `{"id": "api", "type": "http", "target": "https://api.example.com/"}`); code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	if _, out := c.do("GET", "/api/v1/monitors/api", read, ""); out["screenshots"] != nil {
		t.Errorf("an http monitor's screenshots: %v", out["screenshots"])
	}
}
