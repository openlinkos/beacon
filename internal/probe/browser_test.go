package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/testutil/ports"
	"github.com/openlinkos/beacon/internal/wsconn"
)

// fakeBrowser is a DevTools endpoint that answers what a browser check asks, as a Chromium would, for a
// page that answers status with text, or fails with errorText, or never finishes loading.
type fakeBrowser struct {
	status    int
	errorText string
	text      string
	noLoad    bool
	shots     [][]byte      // what each Page.captureScreenshot answers, in turn; the last again
	hold      chan struct{} // when set, no page answers before it is closed

	mu     sync.Mutex
	calls  []string
	params map[string]json.RawMessage
	token  string // the query the WebSocket was asked with
}

func (f *fakeBrowser) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeBrowser) param(method string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out map[string]any
	_ = json.Unmarshal(f.params[method], &out)
	return out
}

func (f *fakeBrowser) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json/version":
			_ = json.NewEncoder(w).Encode(map[string]string{"Browser": "HeadlessChrome/140",
				"webSocketDebuggerUrl": "ws://" + r.Host + "/devtools/browser/b-1"})
			return
		case "/devtools/browser/b-1":
		default:
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		f.token = r.URL.RawQuery
		f.mu.Unlock()
		c, err := wsconn.Upgrade(w, r)
		if err != nil {
			return
		}
		defer func() { _ = c.Close(1000, "") }()
		f.drive(c)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// drive answers one connection's commands.
func (f *fakeBrowser) drive(c *wsconn.Conn) {
	shot := 0
	for {
		_, b, err := c.ReadMessage()
		if err != nil {
			return
		}
		var cmd struct {
			ID        int64           `json:"id"`
			Method    string          `json:"method"`
			SessionID string          `json:"sessionId"`
			Params    json.RawMessage `json:"params"`
		}
		if json.Unmarshal(b, &cmd) != nil {
			return
		}
		f.mu.Lock()
		f.calls = append(f.calls, cmd.Method)
		if f.params == nil {
			f.params = map[string]json.RawMessage{}
		}
		f.params[cmd.Method] = cmd.Params
		f.mu.Unlock()
		event := func(method string, params any) {
			_ = c.WriteJSON(map[string]any{"method": method, "sessionId": "S-1", "params": params})
		}
		answer := func(result any) {
			_ = c.WriteJSON(map[string]any{"id": cmd.ID, "sessionId": cmd.SessionID, "result": result})
		}
		life := func(name, loader string) {
			event("Page.lifecycleEvent", map[string]any{"frameId": "T-1", "loaderId": loader, "name": name, "timestamp": 1})
		}
		switch cmd.Method {
		case "Target.createBrowserContext":
			answer(map[string]any{"browserContextId": "C-1"})
		case "Target.createTarget":
			answer(map[string]any{"targetId": "T-1"})
		case "Target.attachToTarget":
			_ = c.WriteJSON(map[string]any{"method": "Target.attachedToTarget", "params": map[string]any{"sessionId": "S-1"}})
			answer(map[string]any{"sessionId": "S-1"})
		case "Page.navigate":
			if f.hold != nil {
				<-f.hold
			}
			// a subresource's answer first, which is not the document's
			event("Network.responseReceived", map[string]any{"loaderId": "L-1", "frameId": "T-1", "type": "Script",
				"response": map[string]any{"url": "https://cdn.example.com/a.js", "status": 404}})
			if f.status > 0 {
				event("Network.responseReceived", map[string]any{"loaderId": "L-1", "frameId": "T-1", "type": "Document",
					"response": map[string]any{"url": "https://shop.example.com/", "status": f.status}})
			}
			if f.errorText != "" {
				answer(map[string]any{"frameId": "T-1", "loaderId": "L-1", "errorText": f.errorText})
				life("load", "L-err") // Chromium's error page
				continue
			}
			life("init", "L-1")
			answer(map[string]any{"frameId": "T-1", "loaderId": "L-1"})
			if !f.noLoad {
				life("DOMContentLoaded", "L-1")
				life("load", "L-1")
				life("networkIdle", "L-1")
			}
		case "Runtime.evaluate":
			answer(map[string]any{"result": map[string]any{"type": "string", "value": f.text}})
		case "Page.captureScreenshot":
			data := []byte{}
			if len(f.shots) > 0 {
				data = f.shots[min(shot, len(f.shots)-1)]
				shot++
			}
			answer(map[string]any{"data": data}) // encoding/json writes bytes in base64, as the browser does
		default:
			answer(map[string]any{})
		}
	}
}

func browserModule(t *testing.T, b BrowserModule) *Module {
	t.Helper()
	m := &Module{Prober: "browser", Timeout: Duration(4 * time.Second), Browser: b}
	if err := m.Check(); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestBrowserChecks(t *testing.T) {
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{1}, 2000)...)
	all := WithScreenshots(context.Background(), Screenshots{Failure: true, Success: true})
	failures := WithScreenshots(context.Background(), Screenshots{Failure: true})
	for _, tc := range []struct {
		name    string
		page    *fakeBrowser
		module  BrowserModule
		ctx     context.Context
		ok      bool
		reason  string
		status  int
		shot    bool
		minTime time.Duration
	}{
		{name: "up", page: &fakeBrowser{status: 200, text: "Welcome to the shop"}, module: BrowserModule{Keyword: "shop"}, ctx: all, ok: true, status: 200, shot: true},
		{name: "up, no screenshot asked for", page: &fakeBrowser{status: 200}, ctx: failures, ok: true, status: 200},
		{name: "status", page: &fakeBrowser{status: 503, text: "maintenance"}, ctx: failures, reason: ReasonHTTPStatus, status: 503, shot: true},
		{name: "accepted status", page: &fakeBrowser{status: 404}, module: BrowserModule{ValidStatusCodes: []int{404}}, ctx: failures, ok: true, status: 404},
		{name: "keyword missing", page: &fakeBrowser{status: 200, text: "Loading…"}, module: BrowserModule{Keyword: "Welcome"}, ctx: failures,
			reason: ReasonBody, status: 200, shot: true, minTime: time.Second},
		{name: "keyword that must be absent", page: &fakeBrowser{status: 200, text: "Error 42"}, module: BrowserModule{Keyword: `Error \d+`, KeywordAbsent: true},
			ctx: failures, reason: ReasonKeyword, status: 200, shot: true},
		{name: "dns", page: &fakeBrowser{errorText: "net::ERR_NAME_NOT_RESOLVED"}, ctx: failures, reason: ReasonDNS, shot: true},
		{name: "tls", page: &fakeBrowser{errorText: "net::ERR_CERT_DATE_INVALID"}, ctx: failures, reason: ReasonTLS, shot: true},
		{name: "an error status without a body", page: &fakeBrowser{status: 502, errorText: "net::ERR_HTTP_RESPONSE_CODE_FAILURE"}, ctx: failures,
			reason: ReasonHTTPStatus, status: 502, shot: true},
		{name: "never loads", page: &fakeBrowser{status: 200, noLoad: true}, ctx: failures, reason: ReasonTimeout, status: 200, shot: true, minTime: 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.page
			f.shots = [][]byte{jpeg}
			srv := f.serve(t)
			p := &Prober{Browser: srv.URL}
			start := time.Now()
			r := p.Run(tc.ctx, browserModule(t, tc.module), "https://shop.example.com/")
			if r.Success != tc.ok || r.Reason != tc.reason {
				t.Fatalf("success %v reason %q (%s), want %v %q", r.Success, r.Reason, r.Detail, tc.ok, tc.reason)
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
			if got := r.Screenshot != nil; got != tc.shot || got && !bytes.Equal(r.Screenshot, jpeg) {
				t.Errorf("screenshot %d bytes, want one: %v (%s)", len(r.Screenshot), tc.shot, r.Detail)
			}
			if r.Duration <= 0 || r.Duration > time.Since(start) {
				t.Errorf("duration %v", r.Duration)
			}
			if time.Since(start) < tc.minTime {
				t.Errorf("gave up after %v, before %v", time.Since(start), tc.minTime)
			}
			calls := f.called()
			if !slices.Contains(calls, "Target.disposeBrowserContext") {
				t.Errorf("the page's context was not disposed of: %v", calls)
			}
			if !slices.Contains(calls, "Network.disable") && tc.page.status > 0 {
				t.Errorf("the network's events were left on after the document's answer: %v", calls)
			}
		})
	}
}

func TestBrowserSettingsAndEndpoint(t *testing.T) {
	f := fakeBrowser{status: 200}
	srv := f.serve(t)
	m := browserModule(t, BrowserModule{ViewportWidth: 390, ViewportHeight: 844, TLSConfig: &TLSConfig{InsecureSkipVerify: true}})

	// http:// asks /json/version for the WebSocket, and keeps the address's query (a service's token)
	p := &Prober{Browser: srv.URL + "?token=s3cret"}
	if r := p.Run(context.Background(), m, "https://shop.example.com/"); !r.Success {
		t.Fatalf("%s: %s", r.Reason, r.Detail)
	}
	if f.token != "token=s3cret" {
		t.Errorf("the WebSocket was asked with %q", f.token)
	}
	if v := f.param("Emulation.setDeviceMetricsOverride"); v["width"] != 390.0 || v["height"] != 844.0 {
		t.Errorf("viewport %v", v)
	}
	if v := f.param("Security.setIgnoreCertificateErrors"); v["ignore"] != true {
		t.Errorf("certificate errors: %v", v)
	}
	if v := f.param("Target.createBrowserContext"); v["disposeOnDetach"] != true {
		t.Errorf("a browser context that outlives the probe's connection: %v", v)
	}
	if v := f.param("Page.navigate"); v["url"] != "https://shop.example.com/" {
		t.Errorf("navigated to %v", v)
	}

	// ws:// is the WebSocket itself
	p = &Prober{Browser: "ws" + strings.TrimPrefix(srv.URL, "http") + "/devtools/browser/b-1"}
	if r := p.Run(context.Background(), m, "https://shop.example.com/"); !r.Success {
		t.Fatalf("ws://: %s: %s", r.Reason, r.Detail)
	}

	// no browser, one that is not there, and one that is not a browser: browser, never the site's fault
	closed := ports.Refusing(t)
	for _, addr := range []string{"", "http://" + closed, "ws://" + closed + "/devtools/browser/x", srv.URL + "/elsewhere"} {
		r := (&Prober{Browser: addr}).Run(context.Background(), m, "https://shop.example.com/")
		if r.Success || r.Reason != ReasonBrowser {
			t.Errorf("browser %q: %v %s %s", addr, r.Success, r.Reason, r.Detail)
		}
		if strings.Contains(r.Detail, "s3cret") {
			t.Errorf("the token is in the detail: %s", r.Detail)
		}
	}
	if r := (&Prober{Browser: srv.URL}).Run(context.Background(), m, "ftp://shop.example.com/"); r.Reason != ReasonConfig {
		t.Errorf("an ftp:// target: %s", r.Reason)
	}

	for addr, ok := range map[string]bool{"": true, "http://127.0.0.1:9222": true, "ws://browserless:3000?token=x": true, "wss://chrome.example.com": true,
		"127.0.0.1:9222": false, "ftp://x": false, "http://": false} {
		if err := BrowserEndpoint(addr); (err == nil) != ok {
			t.Errorf("BrowserEndpoint(%q): %v", addr, err)
		}
	}
	if s := RedactBrowser("wss://u:pw@browserless.example.com/?token=s3cret"); strings.Contains(s, "s3cret") || strings.Contains(s, "pw") {
		t.Errorf("redacted: %s", s)
	}
}

// A screenshot larger than the probe keeps is taken again at a lower quality, and dropped when that
// is too large too: the check's result stands either way.
func TestBrowserScreenshotSize(t *testing.T) {
	small := bytes.Repeat([]byte{2}, 1000)
	large := bytes.Repeat([]byte{3}, MaxScreenshot+1)
	ctx := WithScreenshots(context.Background(), Screenshots{Failure: true})
	m := browserModule(t, BrowserModule{})

	f := fakeBrowser{status: 500, shots: [][]byte{large, small}}
	r := (&Prober{Browser: f.serve(t).URL}).Run(ctx, m, "https://shop.example.com/")
	if r.Reason != ReasonHTTPStatus || !bytes.Equal(r.Screenshot, small) {
		t.Fatalf("%s, %d bytes", r.Reason, len(r.Screenshot))
	}
	g := fakeBrowser{status: 500, shots: [][]byte{large}}
	r = (&Prober{Browser: g.serve(t).URL}).Run(ctx, m, "https://shop.example.com/")
	if r.Reason != ReasonHTTPStatus || r.Screenshot != nil || !strings.Contains(r.Detail, "no screenshot") {
		t.Fatalf("%s, %d bytes, %s", r.Reason, len(r.Screenshot), r.Detail)
	}
}

// At most BrowserChecksAtOnce pages load at once, and the wait for a turn is not counted in a check's
// time or against its timeout.
func TestBrowserTurns(t *testing.T) {
	f := fakeBrowser{status: 200, hold: make(chan struct{})}
	p := &Prober{Browser: f.serve(t).URL}
	run := func(timeout time.Duration) <-chan Result {
		m := browserModule(t, BrowserModule{})
		m.Timeout = Duration(timeout)
		done := make(chan Result, 1)
		go func() { done <- p.Run(context.Background(), m, "https://shop.example.com/") }()
		return done
	}
	pages := func(method string) int {
		n := 0
		for _, c := range f.called() {
			if c == method {
				n++
			}
		}
		return n
	}
	var first []<-chan Result
	for range BrowserChecksAtOnce {
		first = append(first, run(time.Minute))
	}
	for deadline := time.Now().Add(30 * time.Second); pages("Page.navigate") < BrowserChecksAtOnce; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d pages were opened: %v", BrowserChecksAtOnce, f.called())
		}
	}
	// A page has its check's timeout less a second for the screenshot: after this wait, one that counted
	// against the timeout would have left it nothing.
	const timeout, wait = 2 * time.Second, 1100 * time.Millisecond
	next := run(timeout)
	time.Sleep(wait)
	if n := pages("Target.createBrowserContext"); n != BrowserChecksAtOnce {
		t.Errorf("%d pages at once", n)
	}
	close(f.hold)
	for _, done := range append(first, next) {
		if r := <-done; !r.Success {
			t.Errorf("%s (%s) after %v", r.Reason, r.Detail, r.Duration)
		} else if done == next && r.Duration >= wait {
			t.Errorf("the wait for a turn is in its time: %v", r.Duration)
		}
	}
}

func TestBrowserModules(t *testing.T) {
	ms, err := ParseModules([]byte(`modules:
  shop:
    prober: browser
    timeout: 30s
    browser:
      valid_status_codes: [200, 301]
      keyword: "Welcome|Bienvenue"
      viewport_width: 390
      viewport_height: 844
`))
	if err != nil {
		t.Fatal(err)
	}
	if m := ms.Modules["shop"]; m.Protocol() != 6 || m.Browser.keyword == nil {
		t.Fatalf("protocol %d", m.Protocol())
	}
	for _, bad := range []BrowserModule{{Keyword: "("}, {KeywordAbsent: true}, {ViewportWidth: 100}, {ViewportHeight: 5000},
		{ValidStatusCodes: []int{42}}, {TLSConfig: &TLSConfig{CAFile: "ca.pem"}}} {
		m := Module{Prober: "browser", Browser: bad}
		if err := m.Check(); err == nil {
			t.Errorf("%+v passed", bad)
		}
	}
	if got := netReason("net::ERR_CONNECTION_REFUSED"); got != ReasonConnect {
		t.Errorf("connection refused: %s", got)
	}
	if got := netReason("net::ERR_PROXY_CONNECTION_FAILED"); got != ReasonProxy {
		t.Errorf("proxy: %s", got)
	}
}
