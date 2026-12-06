package probe

import (
	"bytes"
	"context"
	"image/jpeg"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The browser check against a real headless Chromium, when one is found: BEACON_TEST_CHROMIUM, a
// headless shell or Chromium that Playwright installed, Google Chrome, or one on the PATH. Skipped
// without one, and with -short.

// findChromium is the path of a Chromium to start, or "".
func findChromium() string {
	if p := os.Getenv("BEACON_TEST_CHROMIUM"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	var candidates []string
	for _, cache := range []string{filepath.Join(home, "Library", "Caches", "ms-playwright"), filepath.Join(home, ".cache", "ms-playwright")} {
		for _, pattern := range []string{
			"chromium_headless_shell-*/chrome-headless-shell-*/chrome-headless-shell",
			"chromium-*/chrome-mac*/*.app/Contents/MacOS/*",
			"chromium-*/chrome-linux*/chrome",
		} {
			found, _ := filepath.Glob(filepath.Join(cache, pattern))
			for i := len(found) - 1; i >= 0; i-- { // the newest build first
				candidates = append(candidates, found[i])
			}
		}
	}
	candidates = append(candidates, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium")
	for _, name := range []string{"chrome-headless-shell", "chromium", "chromium-browser", "google-chrome", "google-chrome-stable"} {
		if p, err := exec.LookPath(name); err == nil {
			candidates = append(candidates, p)
		}
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return c
		}
	}
	return ""
}

// startChromium starts a headless Chromium with DevTools on a free port of the loopback interface and
// returns its http:// address; it is stopped when the test ends.
func startChromium(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("starts a browser")
	}
	bin := findChromium()
	if bin == "" {
		t.Skip("no Chromium found (set BEACON_TEST_CHROMIUM)")
	}
	dir := t.TempDir()
	args := []string{"--headless=new", "--remote-debugging-port=0", "--remote-debugging-address=127.0.0.1",
		"--user-data-dir=" + dir, "--no-first-run", "--no-default-browser-check", "--disable-gpu", "--disable-extensions",
		"--disable-background-networking", "--disable-sync", "--use-mock-keychain", "--password-store=basic", "--mute-audio"}
	if runtime.GOOS == "linux" {
		// Linux runners (Ubuntu 24.04 among them) refuse Chromium the user namespaces its sandbox needs; the
		// browser loads only this test's own pages.
		args = append(args, "--no-sandbox")
	}
	var stderr syncBuffer
	cmd := exec.Command(bin, append(args, "about:blank")...)
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start %s: %v", bin, err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
	})
	deadline := time.Now().Add(90 * time.Second) // a runner's first start of Chromium has taken over 30 seconds
	for time.Now().Before(deadline) {
		select {
		case <-exited: // a browser this machine cannot run: not the check's fault
			t.Skipf("%s exited before it opened DevTools:\n%s", bin, stderr.tail(2000))
		default:
		}
		if b, err := os.ReadFile(filepath.Join(dir, "DevToolsActivePort")); err == nil {
			if port, _, ok := strings.Cut(string(b), "\n"); ok {
				if _, err := strconv.Atoi(port); err == nil {
					t.Logf("%s on port %s", filepath.Base(bin), port)
					return "http://127.0.0.1:" + port
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s did not open DevTools within 90 seconds:\n%s", bin, stderr.tail(2000))
	return ""
}

func TestBrowserWithChromium(t *testing.T) {
	browser := startChromium(t)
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

// syncBuffer keeps what a browser writes to its standard error, for a test to read while it runs.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

// tail is the last n bytes written.
func (s *syncBuffer) tail(n int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.b.Bytes()
	return string(b[max(0, len(b)-n):])
}
