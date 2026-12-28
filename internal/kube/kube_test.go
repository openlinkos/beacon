package kube

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

// clusterToken is the credential Beacon keeps for the fake cluster: it must never leave Beacon.
const clusterToken = "sa-token-0123456789-custodied"

// fakeAPI is a Kubernetes API server, as far as the tests need one: it takes only clusterToken, and
// remembers the headers of every request.
type fakeAPI struct {
	srv *httptest.Server

	mu       sync.Mutex
	requests []http.Header
	watching chan struct{}     // closed when a watch ends
	disk     map[string][]byte // the files of the containers the file manager browses (files_test.go)
	stream   http.HandlerFunc  // answers every upgrade in place of exec and files (stream_test.go)
	pod      *string           // pod web-1 as the cluster shows it; empty: the credential may not read it
}

func (f *fakeAPI) setStream(h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stream = h
}

func (f *fakeAPI) setPod(pod string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pod = &pod
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{watching: make(chan struct{})}
	mux := http.NewServeMux()
	mux.HandleFunc("/version", func(w http.ResponseWriter, _ *http.Request) {
		writeJSONBody(w, http.StatusOK, map[string]any{"major": "1", "minor": "31", "gitVersion": "v1.31.2"})
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, _ *http.Request) {
		writeJSONBody(w, http.StatusOK, map[string]any{"kind": "APIVersions", "versions": []string{"v1"}})
	})
	mux.HandleFunc("/apis/authentication.k8s.io/v1/selfsubjectreviews", func(w http.ResponseWriter, _ *http.Request) {
		writeJSONBody(w, http.StatusCreated, map[string]any{"status": map[string]any{"userInfo": map[string]any{"username": "system:serviceaccount:kube-system:beacon"}}})
	})
	mux.HandleFunc("/api/v1/namespaces/default/pods", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("watch") == "true" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			fl := w.(http.Flusher)
			_, _ = fmt.Fprintln(w, `{"type":"ADDED","object":{"kind":"Pod","metadata":{"name":"web-1"}}}`)
			fl.Flush()
			<-r.Context().Done()
			close(f.watching)
			return
		}
		writeJSONBody(w, http.StatusOK, map[string]any{"kind": "PodList", "items": []any{map[string]any{"metadata": map[string]any{"name": "web-1"}}}})
	})
	mux.HandleFunc("/api/v1/namespaces/default/pods/web-1", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		pod := f.pod
		f.mu.Unlock()
		if pod != nil && *pod == "" {
			writeJSONBody(w, http.StatusForbidden, map[string]any{"kind": "Status", "status": "Failure", "reason": "Forbidden", "code": 403})
			return
		}
		if pod != nil {
			writeJSONBody(w, http.StatusOK, json.RawMessage(*pod))
			return
		}
		writeJSONBody(w, http.StatusOK, map[string]any{"kind": "Pod", "metadata": map[string]any{"name": "web-1", "namespace": "default"}})
	})
	mux.HandleFunc("/api/v1/namespaces/default/pods/web-1/exec", f.exec)
	mux.HandleFunc("/api/v1/namespaces/default/pods/{pod}/exec", f.files) // files_test.go
	// a service's page through the API server's proxy: whatever the service answers, as a page would
	mux.HandleFunc("/api/v1/namespaces/default/services/web/proxy/", func(w http.ResponseWriter, _ *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/html")
		h.Set("Content-Security-Policy", "script-src *")
		h.Set("Access-Control-Allow-Origin", "https://evil.example.com")
		h.Set("Access-Control-Allow-Credentials", "true")
		h.Set("Set-Cookie", "__Host-beacon-console=stolen; Path=/")
		h.Set("Clear-Site-Data", `"cookies"`)
		h.Set("Location", "https://evil.example.com/")
		h.Set("Audit-Id", "audit-1")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "<script>alert(1)</script>")
	})
	mux.HandleFunc("/api/v1/namespaces/default/secrets", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/apis/apps/v1/namespaces/x/deployments", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write(b)
			return
		}
		writeJSONBody(w, http.StatusOK, map[string]any{"kind": "DeploymentList", "items": []any{}})
	})
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.Header.Clone())
		stream := f.stream
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+clusterToken {
			writeJSONBody(w, http.StatusUnauthorized, map[string]any{"kind": "Status", "status": "Failure", "reason": "Unauthorized", "code": 401})
			return
		}
		if stream != nil && r.Header.Get("Upgrade") != "" {
			stream(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func writeJSONBody(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// last is the headers of the latest request the cluster got.
func (f *fakeAPI) last() http.Header {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[len(f.requests)-1]
}

// exec answers an exec over WebSocket (v5.channel.k8s.io): what comes on stdin goes back on stdout, and
// once stdin closes, the status says the command succeeded.
func (f *fakeAPI) exec(w http.ResponseWriter, r *http.Request) {
	if !strings.Contains(r.Header.Get("Sec-WebSocket-Protocol"), "v5.channel.k8s.io") || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		writeJSONBody(w, http.StatusBadRequest, map[string]any{"kind": "Status", "status": "Failure", "message": "websocket only", "code": 400})
		return
	}
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	conn, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	_, _ = fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\nSec-WebSocket-Protocol: v5.channel.k8s.io\r\n\r\n",
		base64.StdEncoding.EncodeToString(sum[:]))
	for {
		fr, err := readFrame(brw.Reader)
		if err != nil || fr.op == 0x8 {
			return
		}
		if len(fr.payload) == 0 {
			continue
		}
		switch fr.payload[0] {
		case chanStdin:
			_ = writeWSFrame(conn, 0x2, append([]byte{chanStdout}, fr.payload[1:]...), false)
		case chanClose:
			_ = writeWSFrame(conn, 0x2, append([]byte{chanError}, `{"metadata":{},"status":"Success"}`...), false)
			_ = writeWSFrame(conn, 0x8, []byte{0x03, 0xe8}, false)
			return
		}
	}
}

// writeWSFrame writes one whole WebSocket frame, masked as a client's are.
func writeWSFrame(w io.Writer, op byte, payload []byte, mask bool) error {
	var b bytes.Buffer
	b.WriteByte(0x80 | op)
	m := byte(0)
	if mask {
		m = 0x80
	}
	switch n := len(payload); {
	case n < 126:
		b.WriteByte(m | byte(n))
	case n < 1<<16:
		b.WriteByte(m | 126)
		_ = binary.Write(&b, binary.BigEndian, uint16(n))
	default:
		b.WriteByte(m | 127)
		_ = binary.Write(&b, binary.BigEndian, uint64(n))
	}
	if mask {
		key := []byte{1, 2, 3, 4}
		b.Write(key)
		for i, c := range payload {
			b.WriteByte(c ^ key[i%4])
		}
	} else {
		b.Write(payload)
	}
	_, err := w.Write(b.Bytes())
	return err
}

// testAuth takes every credential the store does, from 127.0.0.1.
type testAuth struct{}

func (testAuth) Attempt(_ *http.Request, _ string, verify func() (bool, bool)) (time.Duration, error) {
	if ok, _ := verify(); !ok {
		return 0, errors.New("refused")
	}
	return 0, nil
}

func (testAuth) ClientAddr(*http.Request) netip.Addr { return netip.MustParseAddr("127.0.0.1") }

type posted struct {
	mu    sync.Mutex
	lines []string
}

func (p *posted) Send(_ context.Context, text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lines = append(p.lines, text)
	return nil
}

// syncBuffer is a log that is read while others write it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type env struct {
	st    *store.Store
	g     *sshgate.Gate
	svc   *Service
	api   *fakeAPI
	proxy *httptest.Server
	logs  *syncBuffer
	dir   string // of the recordings
	data  string // of the database
	agent string // claude's token
	bot   *posted
}

var host = sshgate.Actor{Name: "beacon", Via: "cli"}

// setup is a Beacon with cluster prod (the fake API server), olivia an owner, oscar on call, and
// claude, olivia's agent, which an access rule lets use prod.
func setup(t *testing.T) *env {
	t.Helper()
	st, path := quick.Store(t)
	data := filepath.Dir(path)
	e := &env{st: st, api: newFakeAPI(t), logs: &syncBuffer{}, dir: t.TempDir(), data: data, bot: &posted{}}
	log := slog.New(slog.NewTextHandler(e.logs, nil))
	g, err := sshgate.New(sshgate.Deps{Store: st, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: e.dir, Keep: 24 * time.Hour, Lang: i18n.EN, Log: log, Bot: e.bot})
	if err != nil {
		t.Fatal(err)
	}
	e.g = g
	t.Cleanup(g.Stop) // what it still records is on record before the store closes
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	e.svc, err = New(Deps{Store: st, Gate: g, Key: key, Auth: testAuth{}, Log: log, LocalClusters: true,
		PublicURL: func() string { return "https://beacon.example.com" }})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle(Prefix, e.svc)
	e.proxy = httptest.NewServer(mux)
	t.Cleanup(e.proxy.Close)

	setupLink, _, err := st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Join(setupLink, "olivia", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	e.person(t, "oscar", "oncall")
	if _, err := st.CreateAgent(store.Agent{Name: "claude", Owner: "olivia", Preset: "oncall"}); err != nil {
		t.Fatal(err)
	}
	e.agent, _, err = st.CreateAgentToken("claude", 24*time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	ca := strings.TrimSpace(string(pemOf(e.api.srv.Certificate().Raw)))
	if _, err := e.svc.Add(context.Background(), host, ClusterInput{Name: "prod", Server: e.api.srv.URL, CA: ca, Token: clusterToken}); err != nil {
		t.Fatal(err)
	}
	e.rule(t, "claude on prod", store.Subject{Kind: store.SubjectAgent, Name: "claude"})
	return e
}

func pemOf(der []byte) []byte {
	return []byte("-----BEGIN CERTIFICATE-----\n" + base64.StdEncoding.EncodeToString(der) + "\n-----END CERTIFICATE-----\n")
}

func (e *env) person(t *testing.T, name, role string) {
	t.Helper()
	inv, _, err := e.st.CreateInvitation(role, "", store.LinkMaker{Name: "olivia", Key: "user:olivia"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Join(inv, name, "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
}

// rule lets sub use cluster prod.
func (e *env) rule(t *testing.T, name string, sub store.Subject) store.AccessRule {
	t.Helper()
	_, r, err := e.st.SaveAccessRule(store.AccessRule{Name: name, Subjects: []store.Subject{sub},
		Clusters: store.MachineSelector{Names: []string{"prod"}}}, 0, "test", "cli", nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// do sends a request through the proxy with token.
func (e *env) do(t *testing.T, method, path, token string, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.proxy.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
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

// status reads a Kubernetes Status, as kubectl does.
func status(t *testing.T, b []byte) (reason, message, code string) {
	t.Helper()
	var st struct {
		Kind    string `json:"kind"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
		Details struct {
			Causes []struct {
				Reason string `json:"reason"`
			} `json:"causes"`
		} `json:"details"`
	}
	if err := json.Unmarshal(b, &st); err != nil || st.Kind != "Status" {
		t.Fatalf("not a Status: %s", b)
	}
	if len(st.Details.Causes) > 0 {
		code = st.Details.Causes[0].Reason
	}
	return st.Reason, st.Message, code
}

// kubeEntries are the audit log's entries of action about cluster prod, newest first.
func (e *env) kubeEntries(t *testing.T, action string) []store.AuditEntry {
	t.Helper()
	out, _, err := e.st.AuditQuery(store.AuditFilter{Action: action, Target: store.ClusterTarget("prod"), Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestProxyAuthentication: the proxy takes a Beacon token with kubernetes:access whose owner a rule
// lets use the cluster; anything else gets a Kubernetes Status that says why.
func TestProxyAuthentication(t *testing.T) {
	t.Parallel()
	e := setup(t)
	path := "/k8s/prod/api/v1/namespaces/default/pods"

	resp, b := e.do(t, "GET", path, "", "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: %d %s", resp.StatusCode, b)
	}
	if reason, _, code := status(t, b); reason != "Unauthorized" || code != "auth.required" {
		t.Fatalf("no token: %s %s", reason, code)
	}
	if resp, b := e.do(t, "GET", path, "lbt_nothing", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unknown token: %d %s", resp.StatusCode, b)
	}
	if resp, b := e.do(t, "GET", path, TokenPlaceholder, ""); resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(b), "placeholder") {
		t.Fatalf("placeholder: %d %s", resp.StatusCode, b)
	}
	if resp, b := e.do(t, "GET", path, store.AccessPrefix+"x", ""); resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(b), "kube.credential") {
		t.Fatalf("an OAuth access token: %d %s", resp.StatusCode, b)
	}

	// a token without kubernetes:access
	viewer, _, err := e.st.CreateToken("dashboards", []string{"status:read"}, 24*time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	resp, b = e.do(t, "GET", path, viewer, "")
	if reason, _, code := status(t, b); resp.StatusCode != http.StatusForbidden || reason != "Forbidden" || code != "auth.scope" {
		t.Fatalf("no scope: %d %s", resp.StatusCode, b)
	}

	// claude may use prod
	resp, b = e.do(t, "GET", path, e.agent, "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), "PodList") {
		t.Fatalf("claude: %d %s", resp.StatusCode, b)
	}
	// no such cluster
	resp, b = e.do(t, "GET", "/k8s/staging/api", e.agent, "")
	if _, _, code := status(t, b); resp.StatusCode != http.StatusNotFound || code != "kube.no_cluster" {
		t.Fatalf("no cluster: %d %s", resp.StatusCode, b)
	}

	// no rule: another agent of olivia's
	if _, err := e.st.CreateAgent(store.Agent{Name: "codex", Owner: "olivia", Preset: "oncall"}); err != nil {
		t.Fatal(err)
	}
	codex, _, err := e.st.CreateAgentToken("codex", 24*time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	resp, b = e.do(t, "GET", path, codex, "")
	reason, msg, code := status(t, b)
	if resp.StatusCode != http.StatusForbidden || reason != "Forbidden" || code != "kube.forbidden" || !strings.Contains(msg, "a rule that selects the cluster") {
		t.Fatalf("no rule: %d %s", resp.StatusCode, b)
	}
	refused := e.kubeEntries(t, store.KubeRequestAction)[0]
	if refused.Kube == nil || refused.Kube.Refused != "kube.forbidden" || refused.Actor != "olivia / codex" {
		t.Fatalf("the refusal's record: %+v", refused)
	}

	// an agent never does more than its owner: oscar's agent with a rule of its own, and oscar none
	if _, err := e.st.CreateAgent(store.Agent{Name: "helper", Owner: "oscar", Preset: "oncall"}); err != nil {
		t.Fatal(err)
	}
	helper, _, err := e.st.CreateAgentToken("helper", 24*time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	e.rule(t, "helper on prod", store.Subject{Kind: store.SubjectAgent, Name: "helper"})
	if resp, b := e.do(t, "GET", path, helper, ""); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("helper without oscar: %d %s", resp.StatusCode, b)
	}
	e.rule(t, "oscar on prod", store.Subject{Kind: store.SubjectPerson, Name: "oscar"})
	if resp, b := e.do(t, "GET", path, helper, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("helper with oscar: %d %s", resp.StatusCode, b)
	}
}

// TestRefusalsSayWhatToDo: an agent without the scope or a rule is told how to ask for it; one whose OAuth sign-in goes
// with no cluster, though a rule lets it use this one, that a token of its own does.
func TestRefusalsSayWhatToDo(t *testing.T) {
	t.Parallel()
	e := setup(t)
	path := "/k8s/prod/api/v1/namespaces/default/pods"
	for name, preset := range map[string]string{"reader": "readonly", "codex": "oncall"} {
		if _, err := e.st.CreateAgent(store.Agent{Name: name, Owner: "olivia", Preset: preset}); err != nil {
			t.Fatal(err)
		}
		token, _, err := e.st.CreateAgentToken(name, 24*time.Hour, "test")
		if err != nil {
			t.Fatal(err)
		}
		resp, b := e.do(t, "GET", path, token, "")
		if _, msg, _ := status(t, b); resp.StatusCode != http.StatusForbidden || !strings.HasSuffix(msg, "; ask for it with request_access (POST /api/v1/access-requests)") {
			t.Errorf("%s: %d %s", name, resp.StatusCode, b)
		}
	}

	in, err := e.st.CreateGrant(store.Grant{Agent: "claude", Client: "lbc_x", ClientName: "Client", MachineAccess: store.AllMachines(), Expires: time.Now().Add(24 * time.Hour)}, false)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := e.st.CreateAgentTokenRecorded("claude", 12*time.Hour, "olivia / claude", "grant:"+in.Grant.ID, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, b := e.do(t, "GET", path, token, "")
	if _, msg, code := status(t, b); resp.StatusCode != http.StatusForbidden || code != "kube.forbidden" || !strings.Contains(msg, "your OAuth sign-in goes with no cluster") || strings.Contains(msg, "request_access") {
		t.Errorf("a sign-in's token: %d %s", resp.StatusCode, b)
	}
}

// TestProxyHeaders: the cluster gets Beacon's credential, never the caller's, and no Impersonate-*
// header the caller sent; a cluster that impersonates names who acts.
func TestProxyHeaders(t *testing.T) {
	t.Parallel()
	e := setup(t)
	path := "/k8s/prod/api/v1/namespaces/default/pods/web-1"
	resp, b := e.do(t, "GET", path, e.agent, "", "Impersonate-User", "system:admin", "Impersonate-Group", "system:masters", "X-Remote-User", "root")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
	h := e.api.last()
	if h.Get("Authorization") != "Bearer "+clusterToken {
		t.Fatalf("the cluster got Authorization %q", h.Get("Authorization"))
	}
	for k := range h {
		if strings.HasPrefix(k, "Impersonate-") || strings.HasPrefix(k, "X-Remote-") {
			t.Fatalf("the caller's %s reached the cluster", k)
		}
	}
	on := true
	if _, err := e.svc.Update(context.Background(), host, "prod", ClusterUpdate{Impersonate: &on}); err != nil {
		t.Fatal(err)
	}
	if resp, b := e.do(t, "GET", path, e.agent, "", "Impersonate-User", "system:admin"); resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
	h = e.api.last()
	if h.Get("Impersonate-User") != "beacon:agent:claude" || strings.Join(h.Values("Impersonate-Group"), ",") != "beacon:agents,beacon:agents-of:olivia" {
		t.Fatalf("impersonation: %q %q", h.Get("Impersonate-User"), h.Values("Impersonate-Group"))
	}
	if got := e.kubeEntries(t, store.KubeRequestAction)[0].Kube.Impersonated; got != "beacon:agent:claude" {
		t.Fatalf("the record's impersonated user: %q", got)
	}
}

// TestRequestRecord: every request is in the audit log with who, the cluster and what Kubernetes reads
// in it; the agent run a request names is kept.
func TestRequestRecord(t *testing.T) {
	t.Parallel()
	e := setup(t)
	resp, b := e.do(t, "GET", "/k8s/prod/run/grp-1/dlv-7/api/v1/namespaces/default/pods/web-1", e.agent, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
	got := e.kubeEntries(t, store.KubeRequestAction)
	if len(got) != 1 {
		t.Fatalf("%d entries", len(got))
	}
	en := got[0]
	k := en.Kube
	if en.Actor != "olivia / claude" || en.Via != Via || k == nil || k.Cluster != "prod" || k.Verb != "get" || k.Resource != "pods" ||
		k.Namespace != "default" || k.Name != "web-1" || k.Status != 200 || k.Run != "grp-1/dlv-7" || k.Method != "GET" ||
		k.Path != "/api/v1/namespaces/default/pods/web-1" || k.BytesOut == 0 {
		t.Fatalf("the record: %+v %+v", en, k)
	}
	if !strings.Contains(en.Detail, "get pods web-1 in default -> 200") {
		t.Fatalf("detail %q", en.Detail)
	}
	// a list in another group, and the run in a header
	if resp, b := e.do(t, "GET", "/k8s/prod/apis/apps/v1/namespaces/x/deployments", e.agent, "", RunHeader, "grp-2/dlv-1"); resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
	k = e.kubeEntries(t, store.KubeRequestAction)[0].Kube
	if k.Verb != "list" || k.APIGroup != "apps" || k.APIVersion != "v1" || k.Resource != "deployments" || k.Namespace != "x" || k.Run != "grp-2/dlv-1" {
		t.Fatalf("the list's record: %+v", k)
	}
	// a run of the caller's own, with its reason, as the REST API and MCP take them
	if resp, b := e.do(t, "GET", "/k8s/prod/api/v1/namespaces/default/pods/web-1", e.agent, "", RunHeader, "nightly-check",
		store.ReasonHeader, "look for\tcrash loops\u202e"); resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
	en = e.kubeEntries(t, store.KubeRequestAction)[0]
	if en.Run != "nightly-check" || en.Reason != "look for crash loops" || en.Kube.Run != "nightly-check" || en.Kube.Reason != "look for crash loops" {
		t.Fatalf("the run and its reason: %+v %+v", en, en.Kube)
	}
	if resp, _ := e.do(t, "GET", "/k8s/prod/api/v1/namespaces/x/pods", e.agent, "", RunHeader, "a/b/c"); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a bad run: %d", resp.StatusCode)
	}
}

// TestWriteBodies: a write's body is kept, with every value a Secret holds taken out.
func TestWriteBodies(t *testing.T) {
	t.Parallel()
	e := setup(t)
	deploy := `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web"},"spec":{"replicas":3}}`
	if resp, b := e.do(t, "POST", "/k8s/prod/apis/apps/v1/namespaces/x/deployments", e.agent, deploy); resp.StatusCode != http.StatusCreated {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
	k := e.kubeEntries(t, store.KubeRequestAction)[0].Kube
	if k.Verb != "create" || !strings.Contains(string(k.Body), `"replicas":3`) || k.BodyOmitted != "" {
		t.Fatalf("the deployment's record: %+v", k)
	}

	applied := `{"apiVersion":"v1","kind":"Secret","data":{"password":"aHVudGVyMg=="}}`
	secret := `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"db","annotations":{"kubectl.kubernetes.io/last-applied-configuration":` +
		strings.ReplaceAll(fmt.Sprintf("%q", applied), `\"`, `\"`) + `}},"data":{"password":"aHVudGVyMg=="},"stringData":{"token":"plain-secret-value"}}`
	resp, b := e.do(t, "POST", "/k8s/prod/api/v1/namespaces/default/secrets", e.agent, secret)
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(b), "aHVudGVyMg==") {
		t.Fatalf("the cluster must get the secret as sent: %d %s", resp.StatusCode, b)
	}
	k = e.kubeEntries(t, store.KubeRequestAction)[0].Kube
	body := string(k.Body)
	for _, leak := range []string{"aHVudGVyMg==", "plain-secret-value"} {
		if strings.Contains(body, leak) {
			t.Fatalf("the record keeps a secret's value: %s", body)
		}
	}
	if !strings.Contains(body, `"password":"(redacted)"`) || !strings.Contains(body, `"token":"(redacted)"`) || !strings.Contains(body, `"name":"db"`) {
		t.Fatalf("the secret's record: %s", body)
	}
	// a JSON patch to a Secret keeps none of its values
	patch := `[{"op":"replace","path":"/data/password","value":"bmV3"}]`
	e.do(t, "PATCH", "/k8s/prod/api/v1/namespaces/default/secrets/db", e.agent, patch, "Content-Type", "application/json-patch+json")
	k = e.kubeEntries(t, store.KubeRequestAction)[0].Kube
	if strings.Contains(string(k.Body), "bmV3") || !strings.Contains(string(k.Body), `"path":"/data/password"`) {
		t.Fatalf("the patch's record: %s", k.Body)
	}
	// not JSON: not kept
	e.do(t, "POST", "/k8s/prod/apis/apps/v1/namespaces/x/deployments", e.agent, "kind: Deployment\nmetadata: {name: x}\n")
	if k = e.kubeEntries(t, store.KubeRequestAction)[0].Kube; k.Body != nil || k.BodyOmitted != OmittedNotJSON {
		t.Fatalf("YAML's record: %+v", k)
	}
}

// TestWatchAndPause: a watch streams, is recorded as it starts and as it ends, and the pause switch
// closes it and refuses what comes next.
func TestWatchAndPause(t *testing.T) {
	t.Parallel()
	e := setup(t)
	req, _ := http.NewRequest("GET", e.proxy.URL+"/k8s/prod/api/v1/namespaces/default/pods?watch=true", nil)
	req.Header.Set("Authorization", "Bearer "+e.agent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || !strings.Contains(line, `"ADDED"`) {
		t.Fatalf("the watch's first event: %q %v", line, err)
	}
	if got := e.kubeEntries(t, store.KubeStreamAction); len(got) != 1 || got[0].Kube.Verb != "watch" {
		t.Fatalf("the watch's start: %+v", got)
	}
	if err := e.g.SetPaused(context.Background(), host, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.api.watching:
	case <-time.After(testWait):
		t.Fatal("the pause switch left the watch open")
	}
	waitFor(t, func() bool { return len(e.kubeEntries(t, store.KubeRequestAction)) == 1 })
	resp2, b := e.do(t, "GET", "/k8s/prod/api/v1/namespaces/default/pods", e.agent, "")
	if _, _, code := status(t, b); resp2.StatusCode != http.StatusForbidden || code != "kube.paused" {
		t.Fatalf("paused: %d %s", resp2.StatusCode, b)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(testWait)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// wsClient is kubectl's side of an exec over WebSocket.
type wsClient struct {
	conn net.Conn
	br   *bufio.Reader
}

// dialExec opens an exec in pod web-1 through the proxy with token.
func (e *env) dialExec(t *testing.T, token, upgrade string) (*wsClient, *http.Response) {
	t.Helper()
	u, _ := url.Parse(e.proxy.URL)
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	path := "/k8s/prod/api/v1/namespaces/default/pods/web-1/exec?command=sh&command=-c&command=cat%20-&container=app&stdin=true&stdout=true&stderr=true"
	_, _ = fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nConnection: Upgrade\r\nUpgrade: %s\r\n"+
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Protocol: v5.channel.k8s.io\r\n\r\n",
		path, u.Host, token, upgrade)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &wsClient{conn: conn, br: br}, resp
}

func (c *wsClient) send(t *testing.T, ch byte, data string) {
	t.Helper()
	if err := writeWSFrame(c.conn, 0x2, append([]byte{ch}, data...), true); err != nil {
		t.Fatal(err)
	}
}

// read reads the next data message: its channel and data.
func (c *wsClient) read() (byte, string, error) {
	for {
		_ = c.conn.SetReadDeadline(time.Now().Add(testWait))
		f, err := readFrame(c.br)
		if err != nil {
			return 0, "", err
		}
		if f.op == 0x8 {
			return 0, "", io.EOF
		}
		if len(f.payload) > 0 {
			return f.payload[0], string(f.payload[1:]), nil
		}
	}
}

// TestExecRecorded: an exec over WebSocket passes both ways and is recorded as a session of the
// bastion, with its stdin and stdout, its exit status and a command record; nothing of the cluster's
// credential is in any of it.
func TestExecRecorded(t *testing.T) {
	t.Parallel()
	e := setup(t)
	c, resp := e.dialExec(t, e.agent, "websocket")
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("Sec-WebSocket-Protocol") != "v5.channel.k8s.io" {
		t.Fatalf("upgrade: %d %v", resp.StatusCode, resp.Header)
	}
	c.send(t, chanResize, `{"Width":100,"Height":30}`)
	c.send(t, chanStdin, "kubectl-said-hello\n")
	ch, data, err := c.read()
	if err != nil || ch != chanStdout || data != "kubectl-said-hello\n" {
		t.Fatalf("stdout: %d %q %v", ch, data, err)
	}
	live := e.st.Sessions(10, func(r store.SessionRecord) bool { return r.Ended.IsZero() })
	if len(live) != 1 || !e.g.Live(live[0].ID) || live[0].Kind != sshgate.KindKubeExec {
		t.Fatalf("live: %+v", live)
	}
	c.send(t, chanClose, string([]byte{chanStdin}))
	ch, data, err = c.read()
	if err != nil || ch != chanError || !strings.Contains(data, "Success") {
		t.Fatalf("status: %d %q %v", ch, data, err)
	}
	waitFor(t, func() bool { r, _ := e.st.Session(live[0].ID); return !r.Ended.IsZero() })
	r, _ := e.st.Session(live[0].ID)
	if r.Cluster != "prod" || r.Namespace != "default" || r.Pod != "web-1" || r.Container != "app" || r.Machine != "cluster:prod" ||
		r.Exit == nil || *r.Exit != 0 || r.Command != "sh -c 'cat -'" || r.Agent != "olivia / claude" || r.Via != Via || r.Address != "127.0.0.1" ||
		r.RecordingState != store.EvidenceComplete {
		t.Fatalf("the session's record: %+v", r)
	}
	cast, err := os.ReadFile(filepath.Join(e.dir, r.Recording+".cast"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"i","kubectl-said-hello\n"`, `"o","kubectl-said-hello\n"`, `"r","100x30"`} {
		if !strings.Contains(string(cast), want) {
			t.Fatalf("the recording lacks %s:\n%s", want, cast)
		}
	}
	// the command record and the request's audit entry are written as the session finishes, after it ends
	waitFor(t, func() bool { c, _, _ := e.st.CommandRecords(store.RecordFilter{Limit: 10}); return len(c) == 1 })
	waitFor(t, func() bool {
		return len(e.kubeEntries(t, store.KubeRequestAction)) == 1 && len(e.kubeEntries(t, sshgate.KindKubeExec)) == 1
	})
	cmds, _, err := e.st.CommandRecords(store.RecordFilter{Limit: 10})
	if err != nil || len(cmds) != 1 || cmds[0].Kind != sshgate.KindKubeExec || cmds[0].Machine != "cluster:prod" || cmds[0].Command != "sh -c 'cat -'" {
		t.Fatalf("command records: %+v %v", cmds, err)
	}
	entries := e.kubeEntries(t, store.KubeRequestAction)
	if len(entries) != 1 || entries[0].Kube.Session != r.ID || entries[0].Kube.Subresource != "exec" || entries[0].Kube.Status != 101 {
		t.Fatalf("the exec's request record: %+v", entries)
	}
	if got := e.kubeEntries(t, sshgate.KindKubeExec); len(got) != 1 {
		t.Fatalf("the session's audit: %+v", got)
	}
	e.noCredential(t)
}

// noCredential checks that the cluster's credential is in no record, recording, log or answer.
func (e *env) noCredential(t *testing.T) {
	t.Helper()
	entries, _, _ := e.st.AuditQuery(store.AuditFilter{Limit: 1000})
	b, _ := json.Marshal(entries)
	if strings.Contains(string(b), clusterToken) {
		t.Fatal("the audit log holds the cluster's credential")
	}
	if strings.Contains(e.logs.String(), clusterToken) {
		t.Fatal("the log holds the cluster's credential")
	}
	for _, dir := range []string{e.dir, e.data} {
		read := 0
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) || err == nil && (d.IsDir() || strings.HasSuffix(p, "-shm") || strings.HasSuffix(p, ".lock")) {
				return nil // gone under the walk, or without content and locked, as Windows has it
			}
			if err != nil {
				return err
			}
			b, err := os.ReadFile(p)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			} else if err != nil {
				return err
			}
			read += len(b)
			if bytes.Contains(b, []byte(clusterToken)) {
				t.Errorf("%s holds the cluster's credential", p)
			}
			return nil
		})
		if err != nil || dir == e.data && read == 0 {
			t.Fatalf("read %d bytes of %s: %v", read, dir, err)
		}
	}
	p, _ := e.st.AccountPrincipal("olivia")
	views, _ := json.Marshal(e.svc.Clusters(p))
	if strings.Contains(string(views), clusterToken) || !strings.Contains(string(views), `"set":true`) {
		t.Fatalf("the API's view: %s", views)
	}
	e.bot.mu.Lock()
	defer e.bot.mu.Unlock()
	if strings.Contains(strings.Join(e.bot.lines, "\n"), clusterToken) {
		t.Fatal("the chat heard the cluster's credential")
	}
}

// TestRecheckAndTerminate: an exec closes when access to the cluster ends (Recheck), and when a person
// ends it.
func TestRecheckAndTerminate(t *testing.T) {
	t.Parallel()
	e := setup(t)
	c, resp := e.dialExec(t, e.agent, "websocket")
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade: %d", resp.StatusCode)
	}
	c.send(t, chanStdin, "x\n")
	if _, _, err := c.read(); err != nil {
		t.Fatal(err)
	}
	rules := e.st.AccessRules()
	for _, r := range rules {
		if r.Name == "claude on prod" {
			if _, err := e.st.DeleteAccessRule(r.ID, "test", "cli", nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n := e.g.Recheck(); n == 0 {
		t.Fatal("Recheck closed nothing")
	}
	if _, _, err := c.read(); err == nil {
		t.Fatal("the exec stayed open after access ended")
	}
	waitFor(t, func() bool {
		return len(e.st.Sessions(10, func(r store.SessionRecord) bool { return r.Ended.IsZero() })) == 0
	})

	e.rule(t, "claude on prod", store.Subject{Kind: store.SubjectAgent, Name: "claude"})
	c, _ = e.dialExec(t, e.agent, "websocket")
	c.send(t, chanStdin, "y\n")
	if _, _, err := c.read(); err != nil {
		t.Fatal(err)
	}
	live := e.st.Sessions(10, func(r store.SessionRecord) bool { return r.Ended.IsZero() })
	if len(live) != 1 {
		t.Fatalf("live: %+v", live)
	}
	if err := e.g.Terminate(context.Background(), host, live[0].ID, "enough"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.read(); err == nil {
		t.Fatal("the exec stayed open after it was ended")
	}
	waitFor(t, func() bool { r, _ := e.st.Session(live[0].ID); return !r.Ended.IsZero() })
	if r, _ := e.st.Session(live[0].ID); r.Stopped != store.StoppedTerminated || r.StoppedBy != "beacon" {
		t.Fatalf("the ended session: %+v", r)
	}
}

// TestSPDYExecRefused: an exec over SPDY is refused (Beacon would not record it), with what to do.
func TestSPDYExecRefused(t *testing.T) {
	t.Parallel()
	e := setup(t)
	_, resp := e.dialExec(t, e.agent, "SPDY/3.1")
	b, _ := io.ReadAll(resp.Body)
	if _, msg, code := status(t, b); resp.StatusCode != http.StatusBadRequest || code != "kube.spdy" || !strings.Contains(msg, "1.30") {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
}

// TestSessionVisibility: a session in a pod is seen by whoever may use the cluster, and by owners.
func TestSessionVisibility(t *testing.T) {
	t.Parallel()
	e := setup(t)
	c, _ := e.dialExec(t, e.agent, "websocket")
	c.send(t, chanStdin, "z\n")
	if _, _, err := c.read(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(e.st.Sessions(10, nil)) == 1 })
	live := e.st.Sessions(10, nil)
	oscar, _ := e.st.AccountPrincipal("oscar")
	if e.st.SessionAccess(oscar).Visible(live[0]) {
		t.Fatal("oscar sees a session on a cluster no rule gives him")
	}
	olivia, _ := e.st.AccountPrincipal("olivia")
	if !e.st.SessionAccess(olivia).Visible(live[0]) {
		t.Fatal("an owner does not see it")
	}
	e.rule(t, "oscar on prod", store.Subject{Kind: store.SubjectPerson, Name: "oscar"})
	oscar, _ = e.st.AccountPrincipal("oscar")
	if !e.st.SessionAccess(oscar).Visible(live[0]) {
		t.Fatal("oscar does not see it with a rule")
	}
	if got, _, _ := e.g.CommandRecords(oscar, store.RecordFilter{Limit: 10}); got == nil {
		t.Fatal("no list")
	}
	// end the exec, so that its recording is sealed before the test's directories go
	c.send(t, chanClose, string([]byte{chanStdin}))
	for {
		if ch, _, err := c.read(); err != nil || ch == chanError {
			break
		}
	}
	waitFor(t, func() bool { r, _ := e.st.Session(live[0].ID); return !r.Ended.IsZero() })
}

// TestKubeconfig: an agent's kubeconfig points at Beacon with a placeholder for its token; a person's
// carries a credential of their own for that cluster alone, which kubectl uses through the proxy.
func TestKubeconfig(t *testing.T) {
	t.Parallel()
	e := setup(t)
	claude := sshgate.Actor{Name: "olivia / claude", Via: "api", Key: "agent:claude"}
	b, err := e.svc.Kubeconfig(claude, "prod", KubeconfigOptions{Base: "https://beacon.example.com", Namespace: "default"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"server: https://beacon.example.com/k8s/prod", "token: " + TokenPlaceholder, "namespace: default", "current-context: beacon-prod"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("the agent's kubeconfig lacks %q:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), clusterToken) {
		t.Fatal("the kubeconfig holds the cluster's credential")
	}

	e.rule(t, "oscar on prod", store.Subject{Kind: store.SubjectPerson, Name: "oscar"})
	oscar := sshgate.Actor{Name: "oscar", Via: "console", Key: "user:oscar"}
	b, err = e.svc.Kubeconfig(oscar, "prod", KubeconfigOptions{Base: "https://beacon.example.com", Issue: true})
	if err != nil {
		t.Fatal(err)
	}
	var kc struct {
		Users []struct {
			User struct {
				Token string `yaml:"token"`
			} `yaml:"user"`
		} `yaml:"users"`
	}
	if err := yaml.Unmarshal(b, &kc); err != nil || len(kc.Users) != 1 || !store.IsKubeSecret(kc.Users[0].User.Token) {
		t.Fatalf("oscar's kubeconfig: %s %v", b, err)
	}
	token := kc.Users[0].User.Token
	if resp, body := e.do(t, "GET", "/k8s/prod/api/v1/namespaces/default/pods", token, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("oscar's credential: %d %s", resp.StatusCode, body)
	}
	if got := e.kubeEntries(t, store.KubeRequestAction)[0]; got.Actor != "oscar" {
		t.Fatalf("recorded as %q", got.Actor)
	}
	// for prod alone
	if _, err := e.svc.Add(context.Background(), host, ClusterInput{Name: "staging", Server: e.api.srv.URL, Insecure: true, Token: clusterToken}); err != nil {
		t.Fatal(err)
	}
	if resp, body := e.do(t, "GET", "/k8s/staging/api", token, ""); resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "kube.credential") {
		t.Fatalf("oscar's credential on staging: %d %s", resp.StatusCode, body)
	}
	// it ends with oscar's sessions
	e.st.DeleteAccountSessions("oscar", "")
	if resp, _ := e.do(t, "GET", "/k8s/prod/api", token, ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("after signing out everywhere: %d", resp.StatusCode)
	}
	// none is issued to whoever may not use the cluster
	vera := sshgate.Actor{Name: "vera", Via: "console", Key: "user:vera"}
	e.person(t, "vera", "viewer")
	if _, err := e.svc.Kubeconfig(vera, "prod", KubeconfigOptions{Base: "https://beacon.example.com", Issue: true}); !errors.Is(err, ErrNoCluster) {
		t.Fatalf("vera: %v", err)
	}
}

// TestCheck: Check reports the cluster reachable, authenticated, its version and who it knows Beacon's
// credential as; with a wrong credential, not authenticated.
func TestCheck(t *testing.T) {
	t.Parallel()
	e := setup(t)
	res, err := e.svc.Check(context.Background(), host, "prod")
	if err != nil || !res.Reachable || !res.Authenticated || res.Version != "v1.31.2" || res.User != "system:serviceaccount:kube-system:beacon" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := e.svc.Update(context.Background(), host, "prod", ClusterUpdate{Token: "wrong"}); err != nil {
		t.Fatal(err)
	}
	res, err = e.svc.Check(context.Background(), host, "prod")
	if err != nil || !res.Reachable || res.Authenticated || res.Problem == "" {
		t.Fatalf("a wrong credential: %+v %v", res, err)
	}
	e.noCredential(t)
}

// TestManage: clusters are changed with machines:write and access to all machines; a critical one by an
// owner; one on this host's own address by beacon on the host alone.
func TestManage(t *testing.T) {
	t.Parallel()
	e := setup(t)
	e.person(t, "otto", "operator")
	otto := sshgate.Actor{Name: "otto", Via: "api", Key: "user:otto"}
	if _, err := e.svc.Update(context.Background(), otto, "prod", ClusterUpdate{Note: new("the main cluster")}); err != nil {
		t.Fatalf("an operator: %v", err)
	}
	if _, err := e.svc.Update(context.Background(), otto, "prod", ClusterUpdate{Critical: new(true)}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("an operator marks it critical: %v", err)
	}
	oscar := sshgate.Actor{Name: "oscar", Via: "api", Key: "user:oscar"}
	if err := e.svc.Remove(context.Background(), oscar, "prod"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("on call removes it: %v", err)
	}
	// agents as their owners: the mark takes an owner's agent with the owner preset
	agent := func(name, owner, preset string, access store.MachineAccess) sshgate.Actor {
		if _, err := e.st.CreateAgent(store.Agent{Name: name, Owner: owner, Preset: preset, MachineAccess: access}); err != nil {
			t.Fatal(err)
		}
		secret, _, err := e.st.CreateAgentToken(name, time.Hour, "test")
		if err != nil {
			t.Fatal(err)
		}
		p, _ := e.st.Authenticate(secret)
		return sshgate.Actor{Name: p.Name(), Via: "api", Key: p.Key(), Cred: p.Cred()}
	}
	root := agent("root", "olivia", store.PresetOwner, store.AllAccess())
	for _, who := range []sshgate.Actor{agent("ops", "olivia", "operator", store.AllAccess()), agent("ottos", "otto", store.PresetOwner, store.AllAccess()),
		agent("boxed", "olivia", store.PresetOwner, store.NamedAccess("web"))} {
		if _, err := e.svc.Update(context.Background(), who, "prod", ClusterUpdate{Critical: new(true)}); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s marks it critical: %v", who.Name, err)
		}
	}
	for _, critical := range []bool{true, false} {
		if _, err := e.svc.Update(context.Background(), root, "prod", ClusterUpdate{Critical: &critical}); err != nil {
			t.Errorf("an agent that administers marks it (critical: %v): %v", critical, err)
		}
	}
	e.rule(t, "root on prod", store.Subject{Kind: store.SubjectAgent, Name: "root"})
	if _, err := e.svc.Kubeconfig(root, "prod", KubeconfigOptions{Base: "https://beacon.example.com", Issue: true}); !errors.Is(err, store.ErrPersonOnly) {
		t.Errorf("an agent is issued a person's credential: %v", err)
	}
	e.svc.d.LocalClusters = false
	olivia := sshgate.Actor{Name: "olivia", Via: "api", Key: "user:olivia"}
	if _, err := e.svc.Add(context.Background(), olivia, ClusterInput{Name: "local", Server: "https://127.0.0.1:6443", Insecure: true, Token: "t"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a cluster on this host: %v", err)
	}
	if _, err := e.svc.Add(context.Background(), olivia, ClusterInput{Name: "plain", Server: "http://k8s.example.com", Token: "t"}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("http: %v", err)
	}
	if _, err := e.svc.Add(context.Background(), olivia, ClusterInput{Name: "none", Server: "https://k8s.example.com"}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("no credential: %v", err)
	}
	got := e.kubeEntries(t, "cluster_update")
	if len(got) != 3 || strings.Contains(got[0].Detail, clusterToken) || got[0].Actor != "olivia / root" {
		t.Fatalf("the change's record: %+v", got)
	}
}

// TestImportKubeconfig: one context's cluster and user are taken; a plugin, a file or a password is
// refused with what to do.
func TestImportKubeconfig(t *testing.T) {
	t.Parallel()
	ca := base64.StdEncoding.EncodeToString([]byte("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----"))
	good := `apiVersion: v1
kind: Config
current-context: prod
clusters:
- name: prod-cluster
  cluster:
    server: https://k8s.example.com:6443
    certificate-authority-data: ` + ca + `
users:
- name: ci
  user:
    token: abc.def
- name: sso
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1
      command: kubelogin
- name: files
  user:
    client-certificate: /home/me/cert.pem
    client-key: /home/me/key.pem
contexts:
- name: prod
  context: {cluster: prod-cluster, user: ci}
- name: sso
  context: {cluster: prod-cluster, user: sso}
- name: files
  context: {cluster: prod-cluster, user: files}
`
	imp, err := ImportKubeconfig([]byte(good), "")
	if err != nil || imp.Server != "https://k8s.example.com:6443" || imp.cred.Token != "abc.def" || !strings.Contains(imp.CA, "BEGIN CERTIFICATE") {
		t.Fatalf("%+v %v", imp, err)
	}
	if _, err := ImportKubeconfig([]byte(good), "sso"); !errors.Is(err, ErrPlugin) || !strings.Contains(err.Error(), "kubelogin") {
		t.Fatalf("an exec plugin: %v", err)
	}
	if _, err := ImportKubeconfig([]byte(good), "files"); !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), "--flatten") {
		t.Fatalf("files: %v", err)
	}
	if _, err := ImportKubeconfig([]byte(good), "nope"); !errors.Is(err, ErrBadInput) {
		t.Fatalf("no context: %v", err)
	}
	e := setup(t)
	if _, err := e.svc.Add(context.Background(), host, ClusterInput{Name: "sso", Kubeconfig: good, Context: "sso"}); !errors.Is(err, ErrPlugin) {
		t.Fatalf("adding with an exec plugin: %v", err)
	}
}

// TestParseRequest reads requests as Kubernetes does.
func TestParseRequest(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		method, path, query string
		want                string
		stream              bool
	}{
		{"GET", "/api/v1/namespaces/default/pods", "", "list pods in default", false},
		{"GET", "/api/v1/namespaces/default/pods", "watch=true", "watch pods in default", true},
		{"GET", "/api/v1/pods", "", "list pods", false},
		{"GET", "/api/v1/namespaces/default/pods/web-1/log", "follow=true", "get pods/log web-1 in default", true},
		{"POST", "/api/v1/namespaces/default/pods/web-1/exec", "command=sh", "create pods/exec web-1 in default", false},
		{"DELETE", "/apis/apps/v1/namespaces/x/deployments", "", "deletecollection deployments.apps in x", false},
		{"PATCH", "/apis/apps/v1/namespaces/x/deployments/web/scale", "", "patch deployments.apps/scale web in x", false},
		{"GET", "/api/v1/namespaces/kube-system", "", "get namespaces kube-system", false},
		{"PUT", "/api/v1/namespaces/x/finalize", "", "update namespaces/finalize x", false},
		{"GET", "/apis/apps/v1", "", "get /apis/apps/v1", false},
		{"GET", "/version", "", "get /version", false},
		{"GET", "/api/v1/watch/namespaces/default/pods", "", "watch pods in default", true},
	} {
		q, _ := url.ParseQuery(c.query)
		r := ParseRequest(c.method, c.path, q)
		if r.Words() != c.want || r.Stream() != c.stream {
			t.Errorf("%s %s?%s: %q stream %t, want %q %t", c.method, c.path, c.query, r.Words(), r.Stream(), c.want, c.stream)
		}
	}
}

// TestLocalAddressReached: a cluster whose name leads to this host's own address is refused when Beacon
// reaches it, unless beacon on the host gave its server.
func TestLocalAddressReached(t *testing.T) {
	t.Parallel()
	e := setup(t)
	e.svc.d.LocalClusters = false
	addr := e.api.srv.Listener.Addr().String()
	e.svc.d.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) { // example.com leads here
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
	ca := strings.TrimSpace(string(pemOf(e.api.srv.Certificate().Raw)))
	olivia := sshgate.Actor{Name: "olivia", Via: "api", Key: "user:olivia"}
	for _, c := range []struct {
		name string
		who  sshgate.Actor
		want int
	}{{"by-name", olivia, http.StatusBadGateway}, {"by-host", host, http.StatusOK}} {
		if _, err := e.svc.Add(context.Background(), c.who, ClusterInput{Name: c.name, Server: "https://example.com", CA: ca, Token: clusterToken}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.st.SaveAccessRule(store.AccessRule{Name: "claude: " + c.name, Subjects: []store.Subject{{Kind: store.SubjectAgent, Name: "claude"}},
			Clusters: store.MachineSelector{Names: []string{c.name}}}, 0, "test", "cli", nil); err != nil {
			t.Fatal(err)
		}
		if resp, b := e.do(t, "GET", "/k8s/"+c.name+"/version", e.agent, ""); resp.StatusCode != c.want {
			t.Fatalf("%s: %d %s", c.name, resp.StatusCode, b)
		}
	}
}
