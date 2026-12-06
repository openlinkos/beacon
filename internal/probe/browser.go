package probe

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ---- browser

// Browser: a page loaded in a real Chromium, as a person's browser loads it, scripts and all, from the
// probe's location. The probe runs no browser and links none: it drives one its operator gives it
// (beacon-probe -browser, BEACON_PROBE_BROWSER), a Chromium on the same host or on another, such as
// browserless, over the DevTools protocol (cdp.go), never one a module names. A probe without one fails
// the check with the reason browser, and so does a browser that cannot be reached or driven, so that a
// broken browser is never taken for a broken site.
//
// Each check opens a browser context of its own (no cookies or cache from the last one, gone when the
// probe disconnects), a page in it of the module's viewport, and loads the target. It fails as the
// browser does: dns, connect, timeout, tls, redirects and proxy for the network errors Chromium names;
// timeout when the page does not finish loading (its load event) in time; http_status when the main
// document's status is not accepted; body when the keyword does not appear in the page's text (after its
// scripts ran, looked for again every second until the time is up), keyword when one that must be absent
// does. The response time is the load time: from asking for the page to its load event.
//
// A check can keep a screenshot of the page (WithScreenshots): a JPEG of the viewport, at most
// MaxScreenshot, as the page stood when the check ended, a failed one's above all. A part of the timeout
// is kept back for it, so that a page that does not load in time is still seen.

// MaxScreenshot is the most a screenshot may hold.
const MaxScreenshot = 1 << 20

// BrowserChecksAtOnce is how many pages a probe has a browser load at once: each costs the browser a
// page and the probe a screenshot's memory at most.
const BrowserChecksAtOnce = 2

// maxPageText bounds the page's text read for the keyword, in characters.
const maxPageText = 1 << 20

// pageTextScript reads the page's rendered text, its first maxPageText characters.
var pageTextScript = `(function(){var b=document.body||document.documentElement;return b?String(b.innerText).slice(0,` +
	strconv.Itoa(maxPageText) + `):""})()`

// Screenshots says which checks of a page keep a screenshot: those that fail, those that pass. Without
// it, none does.
type Screenshots struct {
	Failure, Success bool
}

type screenshotsKey struct{}

// WithScreenshots asks the browser checks made with ctx for screenshots.
func WithScreenshots(ctx context.Context, s Screenshots) context.Context {
	return context.WithValue(ctx, screenshotsKey{}, s)
}

func screenshotsOf(ctx context.Context) Screenshots {
	s, _ := ctx.Value(screenshotsKey{}).(Screenshots)
	return s
}

// BrowserEndpoint checks the address of a browser as an operator gives it: ws:// or wss://, its
// DevTools WebSocket (ws://127.0.0.1:9222/devtools/browser/…, or a service's such as browserless's
// ws://browserless:3000?token=…); or http:// or https://, where the probe asks /json/version for it
// before each check, as a Chromium started with --remote-debugging-port answers (its id changes when it
// restarts). Empty: no browser.
func BrowserEndpoint(addr string) error {
	if addr == "" {
		return nil
	}
	u, err := url.Parse(addr)
	if err != nil {
		return fmt.Errorf("browser %q: %w", RedactBrowser(addr), err)
	}
	switch {
	case u.Scheme != "ws" && u.Scheme != "wss" && u.Scheme != "http" && u.Scheme != "https":
		return fmt.Errorf("browser %q: ws://, wss://, http:// or https://, such as http://127.0.0.1:9222", RedactBrowser(addr))
	case u.Host == "":
		return fmt.Errorf("browser %q: name the host, such as http://127.0.0.1:9222", RedactBrowser(addr))
	}
	return nil
}

// RedactBrowser is a browser's address as a log may show it: without a password or a query, where a
// service's token goes.
func RedactBrowser(addr string) string {
	u, err := url.Parse(addr)
	if err != nil {
		return "(an address that does not parse)"
	}
	if u.RawQuery != "" {
		u.RawQuery = "…"
	}
	return u.Redacted()
}

// browserSlot waits, within ctx, for one of the BrowserChecksAtOnce turns, and returns its release.
func (p *Prober) browserSlot(ctx context.Context) (func(), error) {
	p.browserOnce.Do(func() { p.browserSlots = make(chan struct{}, BrowserChecksAtOnce) })
	select {
	case p.browserSlots <- struct{}{}:
		return func() { <-p.browserSlots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *Prober) browser(ctx context.Context, m BrowserModule, target string) Result {
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fail(ReasonConfig, fmt.Errorf("%q is not an http:// or https:// URL", target))
	}
	if p.Browser == "" {
		return fail(ReasonBrowser, errors.New("this probe has no browser: give it the DevTools address of a Chromium with -browser or BEACON_PROBE_BROWSER"))
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(20 * time.Second)
	}
	wsURL, err := p.devtoolsURL(ctx)
	if err != nil {
		return fail(ReasonBrowser, err)
	}
	c, err := dialCDP(ctx, wsURL, p.browserTLS(), deadline.Add(cleanupTime))
	if err != nil {
		return fail(ReasonBrowser, fmt.Errorf("cannot reach the browser at %s: %w", RedactBrowser(p.Browser), err))
	}
	defer c.close()
	pg := &page{c: c, responses: map[string]docResponse{}, lifecycle: map[string]map[string]bool{}}
	c.event = pg.on
	if err := pg.open(ctx, m); err != nil {
		pg.dispose(ctx)
		if ctx.Err() != nil {
			return fail(ReasonBrowser, fmt.Errorf("the browser did not open a page in time: %w", err))
		}
		return fail(ReasonBrowser, fmt.Errorf("the browser did not open a page: %w", err))
	}
	defer pg.dispose(ctx)
	r := pg.load(ctx, m, target, deadline)
	if shots := screenshotsOf(ctx); r.Success && shots.Success || !r.Success && shots.Failure {
		shot, err := pg.screenshot(ctx)
		switch {
		case err != nil:
			r.Detail = strings.TrimPrefix(r.Detail+"; ", "; ") + "no screenshot: " + err.Error()
		default:
			r.Screenshot = shot
		}
	}
	return r
}

// cleanupTime is how long after the check's deadline the probe still waits for the browser to close
// the page.
const cleanupTime = 2 * time.Second

// browserTLS is how a wss:// browser, or an https:// one's /json/version, is checked.
func (p *Prober) browserTLS() *tls.Config {
	return &tls.Config{RootCAs: p.RootCAs, MinVersion: tls.VersionTLS12}
}

// devtoolsURL is the browser's DevTools WebSocket: the address itself, or what an http:// or https://
// one's /json/version names, wss:// for https://, with the address's query (a service's token) when it
// names none of its own.
func (p *Prober) devtoolsURL(ctx context.Context) (string, error) {
	u, err := url.Parse(p.Browser)
	if err != nil {
		return "", fmt.Errorf("browser %q: %w", RedactBrowser(p.Browser), err)
	}
	if u.Scheme == "ws" || u.Scheme == "wss" {
		return p.Browser, nil
	}
	v := *u
	v.Path = strings.TrimSuffix(v.Path, "/") + "/json/version"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.String(), nil)
	if err != nil {
		return "", err
	}
	tr := &http.Transport{TLSClientConfig: p.browserTLS(), DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	resp, err := (&http.Client{Transport: tr}).Do(req) //nolint:bodyclose // drain closes the body
	if err != nil {
		return "", fmt.Errorf("cannot reach the browser at %s: %w", RedactBrowser(p.Browser), unwrapURLError(err))
	}
	body := drain(resp.Body, 64<<10)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the browser at %s answered /json/version with %s", RedactBrowser(p.Browser), resp.Status)
	}
	var version struct {
		WebSocket string `json:"webSocketDebuggerUrl"`
	}
	if err := json.Unmarshal(body, &version); err != nil || version.WebSocket == "" {
		return "", fmt.Errorf("the browser at %s named no DevTools WebSocket in /json/version", RedactBrowser(p.Browser))
	}
	ws, err := url.Parse(version.WebSocket)
	if err != nil || ws.Scheme != "ws" && ws.Scheme != "wss" {
		return "", fmt.Errorf("the browser at %s named %q as its DevTools WebSocket", RedactBrowser(p.Browser), RedactBrowser(version.WebSocket))
	}
	if u.Scheme == "https" && ws.Scheme == "ws" {
		ws.Scheme = "wss"
	}
	if ws.RawQuery == "" {
		ws.RawQuery = u.RawQuery
	}
	return ws.String(), nil
}

// unwrapURLError is an HTTP client's error without the request's address, which may hold a token.
func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// docResponse is the answer to a document's request in the page's main frame.
type docResponse struct {
	status int
	url    string
}

// page is the page a check drives, and what the browser said of it.
type page struct {
	c         *cdp
	browserID string // the browser context
	target    string // the page's target, and its main frame's id
	session   string

	responses map[string]docResponse     // the main frame's documents, by loader
	lifecycle map[string]map[string]bool // the main frame's lifecycle events, by loader
	loads     int                        // load events of the main frame, whatever their loader
	netOff    bool                       // Network.disable sent
}

// on takes the page's events: the main document's answer, then its lifecycle.
func (pg *page) on(m *cdpMessage) {
	if m.SessionID == "" || m.SessionID != pg.session {
		return
	}
	switch m.Method {
	case "Network.responseReceived":
		var e struct {
			LoaderID string `json:"loaderId"`
			Type     string `json:"type"`
			FrameID  string `json:"frameId"`
			Response struct {
				URL    string `json:"url"`
				Status int    `json:"status"`
			} `json:"response"`
		}
		if json.Unmarshal(m.Params, &e) != nil || e.Type != "Document" || e.FrameID != pg.target {
			return
		}
		pg.responses[e.LoaderID] = docResponse{status: e.Response.Status, url: e.Response.URL}
		if !pg.netOff { // the rest of the page's requests are not the check's business
			pg.netOff = true
			_, _ = pg.c.send(pg.session, "Network.disable", nil)
		}
	case "Page.lifecycleEvent":
		var e struct {
			FrameID  string `json:"frameId"`
			LoaderID string `json:"loaderId"`
			Name     string `json:"name"`
		}
		if json.Unmarshal(m.Params, &e) != nil || e.FrameID != pg.target {
			return
		}
		if pg.lifecycle[e.LoaderID] == nil {
			pg.lifecycle[e.LoaderID] = map[string]bool{}
		}
		pg.lifecycle[e.LoaderID][e.Name] = true
		if e.Name == "load" {
			pg.loads++
		}
	}
}

// open makes the page: a browser context of its own, disposed of when the probe disconnects; a page in
// it; a session on the page, with its events and viewport.
func (pg *page) open(ctx context.Context, m BrowserModule) error {
	var bc struct {
		ID string `json:"browserContextId"`
	}
	if err := pg.c.call(ctx, "", "Target.createBrowserContext", map[string]any{"disposeOnDetach": true}, &bc); err != nil {
		return err
	}
	pg.browserID = bc.ID
	var t struct {
		ID string `json:"targetId"`
	}
	if err := pg.c.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": bc.ID}, &t); err != nil {
		return err
	}
	pg.target = t.ID
	var s struct {
		ID string `json:"sessionId"`
	}
	if err := pg.c.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": t.ID, "flatten": true}, &s); err != nil {
		return err
	}
	pg.session = s.ID
	w, h := m.ViewportWidth, m.ViewportHeight
	if w == 0 {
		w = DefaultViewportWidth
	}
	if h == 0 {
		h = DefaultViewportHeight
	}
	calls := []cdpCall{
		{"Page.enable", nil},
		{"Page.setLifecycleEventsEnabled", map[string]any{"enabled": true}},
		{"Network.enable", nil},
		{"Emulation.setDeviceMetricsOverride", map[string]any{"width": w, "height": h, "deviceScaleFactor": 1, "mobile": false}},
	}
	if m.TLSConfig != nil && m.TLSConfig.InsecureSkipVerify {
		calls = append(calls, cdpCall{"Security.setIgnoreCertificateErrors", map[string]any{"ignore": true}})
	}
	return pg.c.callAll(ctx, pg.session, calls...)
}

// dispose closes the page and its browser context, within a little time of its own: the check's may
// have run out.
func (pg *page) dispose(ctx context.Context) {
	if pg.browserID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTime)
	defer cancel()
	_ = pg.c.call(ctx, "", "Target.disposeBrowserContext", map[string]any{"browserContextId": pg.browserID}, nil)
	pg.browserID = ""
}

// load loads target and judges it. Time is kept back from the deadline for a screenshot.
func (pg *page) load(ctx context.Context, m BrowserModule, target string, deadline time.Time) Result {
	reserve := min(max(time.Until(deadline)/4, time.Second), 5*time.Second)
	navCtx, cancel := context.WithDeadline(ctx, deadline.Add(-reserve))
	defer cancel()
	start := time.Now()
	var nav struct {
		FrameID   string `json:"frameId"`
		LoaderID  string `json:"loaderId"`
		ErrorText string `json:"errorText"`
	}
	if err := pg.c.call(navCtx, pg.session, "Page.navigate", map[string]any{"url": target}, &nav); err != nil {
		if navCtx.Err() != nil {
			return timed(fail(ReasonTimeout, errors.New("the page did not answer in time")), start)
		}
		return timed(fail(ReasonBrowser, err), start)
	}
	if nav.ErrorText != "" {
		r := pg.navigationFailed(nav.LoaderID, nav.ErrorText, m)
		// Chromium shows its error page: wait a moment for it, so that the screenshot says what it says.
		shown := pg.loads
		wait, stop := context.WithTimeout(navCtx, 2*time.Second)
		_ = pg.c.wait(wait, func() bool { return pg.loads > shown })
		stop()
		return timed(r, start)
	}
	if err := pg.c.wait(navCtx, func() bool { return pg.lifecycle[nav.LoaderID]["load"] }); err != nil {
		if navCtx.Err() != nil {
			r := fail(ReasonTimeout, errors.New("the page did not finish loading in time"))
			if d, ok := pg.responses[nav.LoaderID]; ok {
				r.Samples = append(r.Samples, statusSample(d.status))
			}
			return timed(r, start)
		}
		return timed(fail(ReasonBrowser, err), start)
	}
	loaded := time.Since(start)
	doc, ok := pg.responses[nav.LoaderID]
	if !ok {
		return withDuration(fail(ReasonProtocol, errors.New("the browser loaded the page without its document's answer")), loaded)
	}
	r := Result{Samples: []Sample{statusSample(doc.status)}, Duration: loaded}
	if !statusAccepted(doc.status, m.ValidStatusCodes) {
		r.Reason, r.Detail = ReasonHTTPStatus, fmt.Sprintf("the page answered %d", doc.status)
		return r
	}
	// Let the page's own requests settle (until the network is quiet for half a second, as Chromium
	// says it, and five seconds at most), then read its text, again each second while a keyword that
	// must appear does not, until the time is up.
	idle, stop := context.WithTimeout(navCtx, 5*time.Second)
	_ = pg.c.wait(idle, func() bool { return pg.lifecycle[nav.LoaderID]["networkIdle"] })
	stop()
	if m.keyword == nil {
		r.Success = true
		return r
	}
	for {
		text, err := pg.text(navCtx)
		switch {
		case err != nil && navCtx.Err() != nil:
			r.Reason, r.Detail = ReasonBody, "the keyword did not appear in time"
			return r
		case err != nil:
			r.Reason, r.Detail = ReasonBrowser, "cannot read the page's text: "+err.Error()
			return r
		}
		found := m.keyword.MatchString(text)
		switch {
		case found && !m.KeywordAbsent, !found && m.KeywordAbsent:
			r.Success = true
			return r
		case found:
			r.Reason, r.Detail = ReasonKeyword, "the page's text has the keyword that must be absent"
			return r
		}
		if time.Until(deadline.Add(-reserve)) < time.Second {
			r.Reason, r.Detail = ReasonBody, "the page's text does not have the keyword"
			return r
		}
		select {
		case <-navCtx.Done():
		case <-time.After(time.Second):
		}
	}
}

// navigationFailed is the result of a navigation the browser gave up: its network error, or the
// document's status where the browser had one.
func (pg *page) navigationFailed(loader, errorText string, m BrowserModule) Result {
	reason := netReason(errorText)
	r := fail(reason, fmt.Errorf("the browser could not load the page: %s", errorText))
	if d, ok := pg.responses[loader]; ok && d.status > 0 {
		r.Samples = append(r.Samples, statusSample(d.status))
		if !statusAccepted(d.status, m.ValidStatusCodes) {
			r.Reason = ReasonHTTPStatus
			r.Detail = fmt.Sprintf("the page answered %d (%s)", d.status, errorText)
		}
	}
	return r
}

// timed is r with the time since start as its duration.
func timed(r Result, start time.Time) Result { return withDuration(r, time.Since(start)) }

func withDuration(r Result, d time.Duration) Result {
	r.Duration = max(d, time.Nanosecond)
	return r
}

// statusAccepted reports whether code is one of accepted, or a 2xx without them.
func statusAccepted(code int, accepted []int) bool {
	if len(accepted) == 0 {
		return code >= 200 && code <= 299
	}
	return slices.Contains(accepted, code)
}

// netReason is the reason of a network error as Chromium names it (net::ERR_…).
func netReason(errorText string) string {
	e := strings.TrimPrefix(strings.TrimSpace(errorText), "net::")
	switch {
	case e == "ERR_NAME_NOT_RESOLVED", e == "ERR_NAME_RESOLUTION_FAILED", strings.HasPrefix(e, "ERR_DNS_"):
		return ReasonDNS
	case e == "ERR_TIMED_OUT", e == "ERR_CONNECTION_TIMED_OUT":
		return ReasonTimeout
	case strings.HasPrefix(e, "ERR_CERT_"), strings.HasPrefix(e, "ERR_SSL_"), strings.Contains(e, "_TLS_"), e == "ERR_BAD_SSL_CLIENT_AUTH_CERT":
		return ReasonTLS
	case e == "ERR_TOO_MANY_REDIRECTS", e == "ERR_UNSAFE_REDIRECT", e == "ERR_INVALID_REDIRECT":
		return ReasonRedirects
	case strings.HasPrefix(e, "ERR_PROXY_"), strings.HasPrefix(e, "ERR_SOCKS_"), e == "ERR_TUNNEL_CONNECTION_FAILED":
		return ReasonProxy
	case e == "ERR_HTTP_RESPONSE_CODE_FAILURE":
		return ReasonHTTPStatus
	case e == "ERR_INVALID_RESPONSE", e == "ERR_INVALID_HTTP_RESPONSE", e == "ERR_CONTENT_DECODING_FAILED", e == "ERR_RESPONSE_HEADERS_TRUNCATED",
		e == "ERR_ABORTED", strings.HasPrefix(e, "ERR_BLOCKED_BY_"):
		return ReasonProtocol
	}
	return ReasonConnect
}

// text is the page's rendered text, its first maxPageText characters.
func (pg *page) text(ctx context.Context) (string, error) {
	var res struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := pg.c.call(ctx, pg.session, "Runtime.evaluate", map[string]any{"expression": pageTextScript, "returnByValue": true}, &res); err != nil {
		return "", err
	}
	if res.Exception != nil {
		return "", errors.New(res.Exception.Text)
	}
	return res.Result.Value, nil
}

// screenshot is a JPEG of the page's viewport, at most MaxScreenshot: at a lower quality when the first
// is larger.
func (pg *page) screenshot(ctx context.Context) ([]byte, error) {
	for _, q := range []int{70, 35} {
		var res struct {
			Data []byte `json:"data"` // base64, read as bytes
		}
		if err := pg.c.call(ctx, pg.session, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": q}, &res); err != nil {
			return nil, err
		}
		if len(res.Data) <= MaxScreenshot {
			return res.Data, nil
		}
	}
	return nil, fmt.Errorf("larger than %d KiB", MaxScreenshot>>10)
}
