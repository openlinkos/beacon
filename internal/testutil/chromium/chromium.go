// Package chromium starts a headless Chromium for tests and drives a page of it over the DevTools
// protocol, as much as a test needs to act as a person's browser: open a page, set a cookie, run script
// in the page (to press a button, so that the browser itself sends the form with the headers it chooses)
// and wait for what follows. Tests that use it are skipped without a Chromium and with -short. It
// depends on the standard library and wsconn only.
package chromium

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/wsconn"
)

// Find is the path of a Chromium to start, or "": BEACON_TEST_CHROMIUM, a headless shell or Chromium
// that Playwright installed, Google Chrome, or one on the PATH.
func Find() string {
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

// Start starts a headless Chromium with DevTools on a free port of the loopback interface and returns
// its http:// address; it is stopped when the test ends. The test is skipped with -short, without a
// Chromium, and with one this machine cannot run; where BEACON_TEST_CHROMIUM names one, as a CI job that is
// there to run these tests does, it fails instead.
func Start(t testing.TB) string {
	t.Helper()
	if testing.Short() {
		t.Skip("starts a browser")
	}
	without := t.Skipf
	if os.Getenv("BEACON_TEST_CHROMIUM") != "" {
		without = t.Fatalf
	}
	bin := Find()
	if bin == "" {
		without("no Chromium found (set BEACON_TEST_CHROMIUM)")
	}
	dir := t.TempDir()
	args := []string{"--headless=new", "--remote-debugging-port=0", "--remote-debugging-address=127.0.0.1",
		"--user-data-dir=" + dir, "--no-first-run", "--no-default-browser-check", "--disable-gpu", "--disable-extensions",
		"--disable-background-networking", "--disable-sync", "--use-mock-keychain", "--password-store=basic", "--mute-audio"}
	if runtime.GOOS == "linux" {
		// Linux runners (Ubuntu 24.04 among them) refuse Chromium the user namespaces its sandbox needs; the
		// browser loads only the test's own pages.
		args = append(args, "--no-sandbox")
	}
	var stderr syncBuffer
	cmd := exec.Command(bin, append(args, "about:blank")...)
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		without("cannot start %s: %v", bin, err)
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
		case <-exited: // a browser this machine cannot run: not the test's fault
			without("%s exited before it opened DevTools:\n%s", bin, stderr.tail(2000))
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

// Page is one tab of a browser Start started, driven through a DevTools session attached to it.
type Page struct {
	t       testing.TB
	ws      *wsconn.Conn
	session string
	next    atomic.Int64

	mu      sync.Mutex
	waiting map[int64]chan message
	err     error // why reading stopped
}

type message struct {
	ID     int64           `json:"id,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// NewPage opens a blank tab in the browser at addr (Start's address); it is closed when the test ends.
func NewPage(t testing.TB, addr string) *Page {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, addr+"/json/version", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("the browser's /json/version: %v", err)
	}
	var v struct {
		WebSocket string `json:"webSocketDebuggerUrl"`
	}
	err = json.NewDecoder(res.Body).Decode(&v)
	_ = res.Body.Close()
	if err != nil || v.WebSocket == "" {
		t.Fatalf("the browser named no DevTools WebSocket: %v", err)
	}
	ws, err := wsconn.Dial(ctx, v.WebSocket, wsconn.DialOptions{MaxMessage: 16 << 20})
	if err != nil {
		t.Fatalf("the browser's DevTools: %v", err)
	}
	p := &Page{t: t, ws: ws, waiting: map[int64]chan message{}}
	go p.read()
	t.Cleanup(func() { _ = ws.Close(1000, "") })
	var target struct {
		ID string `json:"targetId"`
	}
	p.Call("Target.createTarget", map[string]any{"url": "about:blank"}, &target)
	var attached struct {
		ID string `json:"sessionId"`
	}
	p.Call("Target.attachToTarget", map[string]any{"targetId": target.ID, "flatten": true}, &attached)
	p.session = attached.ID
	return p
}

// read hands each answer to the call waiting for it; events are not needed, and dropped.
func (p *Page) read() {
	for {
		_, b, err := p.ws.ReadMessage()
		var m message
		if err == nil {
			err = json.Unmarshal(b, &m)
		}
		p.mu.Lock()
		if err != nil {
			p.err = err
			for _, ch := range p.waiting {
				close(ch)
			}
			p.waiting = nil
			p.mu.Unlock()
			return
		}
		if ch, ok := p.waiting[m.ID]; ok && m.ID != 0 {
			delete(p.waiting, m.ID)
			ch <- m
		}
		p.mu.Unlock()
	}
}

// Call sends a command to the page's session (to the browser before NewPage has attached it) and reads
// its result into result, when given; the test fails if the browser refuses it.
func (p *Page) Call(method string, params, result any) {
	p.t.Helper()
	if err := p.call(method, params, result); err != nil {
		p.t.Fatalf("%s: %v", method, err)
	}
}

func (p *Page) call(method string, params, result any) error {
	id := p.next.Add(1)
	cmd := map[string]any{"id": id, "method": method, "params": params}
	if p.session != "" {
		cmd["sessionId"] = p.session
	}
	b, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	ch := make(chan message, 1)
	p.mu.Lock()
	if p.waiting == nil {
		err := p.err
		p.mu.Unlock()
		return fmt.Errorf("the browser closed DevTools: %w", err)
	}
	p.waiting[id] = ch
	p.mu.Unlock()
	if err := p.ws.WriteText(b); err != nil {
		return err
	}
	select {
	case m, ok := <-ch:
		switch {
		case !ok:
			return errors.New("the browser closed DevTools")
		case m.Error != nil:
			return fmt.Errorf("%s (%d)", m.Error.Message, m.Error.Code)
		case result != nil:
			return json.Unmarshal(m.Result, result)
		}
		return nil
	case <-time.After(30 * time.Second):
		return errors.New("no answer within 30 seconds")
	}
}

// Navigate loads url in the page and waits until it has loaded.
func (p *Page) Navigate(url string) {
	p.t.Helper()
	var nav struct {
		ErrorText string `json:"errorText"`
	}
	p.Call("Page.navigate", map[string]any{"url": url}, &nav)
	if nav.ErrorText != "" {
		p.t.Fatalf("navigate to %s: %s", url, nav.ErrorText)
	}
	p.WaitFor(`document.readyState === "complete" && location.href !== "about:blank"`, 15*time.Second)
}

// Eval runs expression in the page and reads its value, by value, into result when given; the test fails
// if it throws.
func (p *Page) Eval(expression string, result any) {
	p.t.Helper()
	if err := p.eval(expression, result); err != nil {
		p.t.Fatal(err)
	}
}

func (p *Page) eval(expression string, result any) error {
	var out struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := p.call("Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true}, &out); err != nil {
		return fmt.Errorf("evaluate %s: %w", expression, err)
	}
	if out.Exception != nil {
		return fmt.Errorf("evaluate %s: %s", expression, out.Exception.Text)
	}
	if result != nil && len(out.Result.Value) > 0 {
		return json.Unmarshal(out.Result.Value, result)
	}
	return nil
}

// WaitFor waits until expression is true in the page, through the loads of a navigation (the page may
// be between documents when asked), and reports whether it became so within timeout.
func (p *Page) WaitFor(expression string, timeout time.Duration) bool {
	p.t.Helper()
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		var ok bool
		if p.eval("Boolean("+expression+")", &ok) == nil && ok {
			return true
		}
	}
	return false
}

// Text is the page's address and its text as a person reads it, for a test's failure message.
func (p *Page) Text() string {
	p.t.Helper()
	var s string
	_ = p.eval(`location.href + "\n" + (document.body ? document.body.innerText : "")`, &s)
	return s
}
