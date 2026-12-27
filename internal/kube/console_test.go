package kube

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// consoleDoor serves the console's way to cluster prod as the REST API does once it has checked the
// console's session (internal/api's clusterProxy): for the person who resolves now, at /c/prod/PATH.
func (e *env) consoleDoor(t *testing.T, who func() store.Principal) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.svc.ServeConsole(w, r, who(), "prod", strings.TrimPrefix(r.URL.EscapedPath(), "/c/prod"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (e *env) personNow(name string) func() store.Principal {
	return func() store.Principal {
		p, _ := e.st.AccountPrincipal(name)
		return p
	}
}

// apiError reads one of the REST API's errors.
func apiError(t *testing.T, b []byte) string {
	t.Helper()
	var out struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal(b, &out); err != nil || out.Code == "" || out.Error == "" {
		t.Fatalf("not one of the API's errors: %s", b)
	}
	return out.Code
}

func consoleGet(t *testing.T, srv *httptest.Server, method, path, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, srv.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Add(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, b
}

// TestConsoleDoor: the console's requests take kubectl's way through the proxy for the person signed
// in: the same access check, the custodied credential, the same audit entry (via console); Beacon's
// own refusals are the REST API's errors, and of the cluster's answer the console gets the body and
// what describes it, under a policy that runs nothing.
func TestConsoleDoor(t *testing.T) {
	t.Parallel()
	e := setup(t)
	olivia := e.consoleDoor(t, e.personNow("olivia")) // an owner uses every cluster
	resp, b := consoleGet(t, olivia, "GET", "/c/prod/api/v1/namespaces/default/pods", "",
		"Cookie", "__Host-beacon-console=session-id", "X-CSRF-Token", "csrf-secret", "Referer", "https://beacon.example.com/workspace/clusters/prod")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), "PodList") {
		t.Fatalf("olivia's list: %d %s", resp.StatusCode, b)
	}
	h := e.api.last()
	if h.Get("Authorization") != "Bearer "+clusterToken {
		t.Fatalf("the cluster got Authorization %q", h.Get("Authorization"))
	}
	for _, k := range []string{"Cookie", "X-Csrf-Token", "Referer"} {
		if h.Get(k) != "" {
			t.Fatalf("the console's %s reached the cluster", k)
		}
	}
	if resp.Header.Get("Content-Security-Policy") != ConsoleCSP || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("the answer's headers: %v", resp.Header)
	}
	en := e.kubeEntries(t, store.KubeRequestAction)
	if len(en) != 1 || en[0].Actor != "olivia" || en[0].Via != ViaConsole || en[0].Kube.Verb != "list" || en[0].Kube.Status != 200 {
		t.Fatalf("the record: %+v", en)
	}

	// what a service in the cluster answers sets nothing on Beacon's origin
	resp, b = consoleGet(t, olivia, "GET", "/c/prod/api/v1/namespaces/default/services/web/proxy/", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), "<script>") {
		t.Fatalf("the service's page: %d %s", resp.StatusCode, b)
	}
	for _, k := range []string{"Set-Cookie", "Access-Control-Allow-Origin", "Access-Control-Allow-Credentials", "Clear-Site-Data", "Location"} {
		if v := resp.Header.Get(k); v != "" {
			t.Fatalf("the cluster set %s: %q", k, v)
		}
	}
	if resp.Header.Get("Content-Security-Policy") != ConsoleCSP || resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		resp.Header.Get("Audit-Id") != "audit-1" || resp.Header.Get("Content-Type") != "text/html" {
		t.Fatalf("the service's page's headers: %v", resp.Header)
	}
	// kubectl's door passes the cluster's headers as they were, but cookies
	r2, _ := e.do(t, "GET", "/k8s/prod/api/v1/namespaces/default/services/web/proxy/", e.agent, "")
	if r2.Header.Get("Access-Control-Allow-Origin") == "" || r2.Header.Get("Set-Cookie") != "" {
		t.Fatalf("kubectl's door: %v", r2.Header)
	}

	// a write keeps its body, as kubectl's do
	if resp, b := consoleGet(t, olivia, "PATCH", "/c/prod/api/v1/namespaces/default/pods/web-1", `{"metadata":{"labels":{"x":"y"}}}`,
		"Content-Type", "application/merge-patch+json"); resp.StatusCode == http.StatusForbidden {
		t.Fatalf("the patch: %d %s", resp.StatusCode, b)
	}
	if k := e.kubeEntries(t, store.KubeRequestAction)[0]; k.Via != ViaConsole || k.Kube.Verb != "patch" || !strings.Contains(string(k.Kube.Body), `"x":"y"`) {
		t.Fatalf("the patch's record: %+v %s", k, k.Kube.Body)
	}

	// Beacon's refusals: the API's errors, on the record as kubectl's are
	oscar := e.consoleDoor(t, e.personNow("oscar"))
	resp, b = consoleGet(t, oscar, "GET", "/c/prod/api/v1/namespaces/default/pods", "")
	if code := apiError(t, b); resp.StatusCode != http.StatusForbidden || code != "kube.forbidden" || resp.Header.Get("X-Beacon-Code") != "kube.forbidden" {
		t.Fatalf("oscar without a rule: %d %s", resp.StatusCode, b)
	}
	if k := e.kubeEntries(t, store.KubeRequestAction)[0]; k.Actor != "oscar" || k.Via != ViaConsole || k.Kube.Refused != "kube.forbidden" {
		t.Fatalf("the refusal's record: %+v", k)
	}
	e.rule(t, "oscar on prod", store.Subject{Kind: store.SubjectPerson, Name: "oscar"})
	if resp, b := consoleGet(t, oscar, "GET", "/c/prod/api/v1/namespaces/default/pods", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("oscar with a rule: %d %s", resp.StatusCode, b)
	}
	// an agent never comes this way, even with a principal of its own
	claude := e.consoleDoor(t, func() store.Principal { p, _ := e.st.Authenticate(e.agent); return p })
	if resp, b := consoleGet(t, claude, "GET", "/c/prod/api/v1/namespaces/default/pods", ""); resp.StatusCode != http.StatusForbidden || apiError(t, b) != "auth.person_required" {
		t.Fatalf("an agent: %d %s", resp.StatusCode, b)
	}
	// the pause switch, as for kubectl
	if err := e.g.SetPaused(context.Background(), host, true); err != nil {
		t.Fatal(err)
	}
	if resp, b := consoleGet(t, olivia, "GET", "/c/prod/api/v1/namespaces/default/pods", ""); resp.StatusCode != http.StatusForbidden || apiError(t, b) != "kube.paused" {
		t.Fatalf("paused: %d %s", resp.StatusCode, b)
	}
	e.noCredential(t)
}

// TestConsoleExec: an exec from the console's terminal is the same recorded session as kubectl's, its
// via the console's.
func TestConsoleExec(t *testing.T) {
	t.Parallel()
	e := setup(t)
	srv := e.consoleDoor(t, e.personNow("olivia"))
	u, _ := url.Parse(srv.URL)
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	path := "/c/prod/api/v1/namespaces/default/pods/web-1/exec?command=sh&container=app&stdin=true&stdout=true&stderr=true&tty=true"
	_, _ = fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nOrigin: http://%s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n"+
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Protocol: v5.channel.k8s.io, v4.channel.k8s.io\r\n"+
		"Sec-WebSocket-Extensions: permessage-deflate\r\n\r\n", path, u.Host, u.Host)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("Sec-WebSocket-Protocol") != "v5.channel.k8s.io" {
		t.Fatalf("upgrade: %d %v", resp.StatusCode, resp.Header)
	}
	c := &wsClient{conn: conn, br: br}
	c.send(t, chanResize, `{"Width":120,"Height":40}`)
	c.send(t, chanStdin, "typed in the browser\r")
	if ch, data, err := c.read(); err != nil || ch != chanStdout || data != "typed in the browser\r" {
		t.Fatalf("stdout: %d %q %v", ch, data, err)
	}
	live := e.st.Sessions(10, func(r store.SessionRecord) bool { return r.Ended.IsZero() })
	if len(live) != 1 || live[0].Kind != sshgate.KindKubeExec || live[0].Via != ViaConsole || live[0].Agent != "olivia" || live[0].Cluster != "prod" {
		t.Fatalf("the session: %+v", live)
	}
	c.send(t, chanClose, string([]byte{chanStdin}))
	if ch, data, err := c.read(); err != nil || ch != chanError || !strings.Contains(data, "Success") {
		t.Fatalf("status: %d %q %v", ch, data, err)
	}
	waitFor(t, func() bool { r, _ := e.st.Session(live[0].ID); return !r.Ended.IsZero() })
	r, _ := e.st.Session(live[0].ID)
	cast, err := os.ReadFile(filepath.Join(e.dir, r.Recording+".cast"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cast), `"r","120x40"`) || strings.Contains(string(cast), `,"i",`) {
		t.Fatalf("the recording lacks the size, or holds what was typed:\n%s", cast)
	}
	waitFor(t, func() bool { return len(e.kubeEntries(t, store.KubeRequestAction)) == 1 })
	if k := e.kubeEntries(t, store.KubeRequestAction)[0]; k.Via != ViaConsole || k.Kube.Session != r.ID || k.Kube.Status != http.StatusSwitchingProtocols {
		t.Fatalf("the exec's request record: %+v %+v", k, k.Kube)
	}
	e.noCredential(t)
}
