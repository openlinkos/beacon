package probe

import (
	"bytes"
	"context"
	"image/jpeg"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/testutil/chromium"
)

// The browser check against a real headless Chromium, when one is found (chromium.Find); skipped without
// one, and with -short.

func TestBrowserWithChromium(t *testing.T) {
	browser := chromium.Start(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/":
			// the keyword appears only once the page's script has run, a while after it loaded
			_, _ = w.Write([]byte(`<!doctype html><title>Shop</title><body style="background:#fff">
<h1 id="h">Loading…</h1>
<script>setTimeout(function(){document.getElementById('h').textContent='Welcome to the shop'},700)</script>`))
		case "/static":
			_, _ = w.Write([]byte(`<!doctype html><body><p>Out of stock</p>`))
		case "/down":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`<!doctype html><body style="background:#c00;color:#fff"><h1>Service unavailable</h1>`))
		case "/empty-error":
			w.WriteHeader(http.StatusBadGateway)
		case "/slow":
			_, _ = w.Write([]byte(`<!doctype html><body><h1>Half a page</h1>`))
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(20 * time.Second):
			}
		case "/redirect":
			http.Redirect(w, r, "/", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := ln.Addr().String()
	_ = ln.Close()

	p := &Prober{Browser: browser}
	ctx := WithScreenshots(context.Background(), Screenshots{Failure: true, Success: true})
	for _, tc := range []struct {
		name, path string
		module     BrowserModule
		timeout    time.Duration
		ok         bool
		reason     string
		status     int
	}{
		{name: "rendered by its script", path: "/", module: BrowserModule{Keyword: "Welcome to the shop", ViewportWidth: 800, ViewportHeight: 600},
			ok: true, status: 200},
		{name: "after a redirect", path: "/redirect", module: BrowserModule{Keyword: "Welcome"}, ok: true, status: 200},
		{name: "keyword that must be absent", path: "/static", module: BrowserModule{Keyword: "Out of stock", KeywordAbsent: true}, reason: ReasonKeyword, status: 200},
		{name: "a keyword that never appears", path: "/", module: BrowserModule{Keyword: "Sold out"}, timeout: 6 * time.Second, reason: ReasonBody, status: 200},
		{name: "503", path: "/down", reason: ReasonHTTPStatus, status: 503},
		{name: "502 without a body", path: "/empty-error", reason: ReasonHTTPStatus, status: 502},
		{name: "never finishes", path: "/slow", timeout: 5 * time.Second, reason: ReasonTimeout, status: 200},
		{name: "refused", path: "http://" + closed + "/", reason: ReasonConnect},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := tc.path
			if strings.HasPrefix(target, "/") {
				target = site.URL + target
			}
			m := &Module{Prober: "browser", Timeout: Duration(15 * time.Second), Browser: tc.module}
			if tc.timeout > 0 {
				m.Timeout = Duration(tc.timeout)
			}
			if err := m.Check(); err != nil {
				t.Fatal(err)
			}
			r := p.Run(ctx, m, target)
			if r.Success != tc.ok || r.Reason != tc.reason {
				t.Fatalf("success %v reason %q (%s)", r.Success, r.Reason, r.Detail)
			}
			status := 0
			for _, s := range r.Samples {
				if s.Name == "probe_http_status_code" {
					status = int(s.Value)
				}
			}
			if status != tc.status {
				t.Errorf("status %d, want %d", status, tc.status)
			}
			if len(r.Screenshot) == 0 {
				t.Fatalf("no screenshot: %s", r.Detail)
			}
			img, err := jpeg.Decode(bytes.NewReader(r.Screenshot))
			if err != nil {
				t.Fatalf("the screenshot is not a JPEG: %v", err)
			}
			w, h := tc.module.ViewportWidth, tc.module.ViewportHeight
			if w == 0 {
				w, h = DefaultViewportWidth, DefaultViewportHeight
			}
			if b := img.Bounds(); b.Dx() != w || b.Dy() != h {
				t.Errorf("screenshot %dx%d, want the viewport %dx%d", b.Dx(), b.Dy(), w, h)
			}
			t.Logf("%s in %v, screenshot %d bytes", r.Reason, r.Duration.Round(time.Millisecond), len(r.Screenshot))
		})
	}
}
