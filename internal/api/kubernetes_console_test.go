package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/kube"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// fakeCluster is an API server that takes only custodied and keeps what it was sent.
type fakeCluster struct {
	srv *httptest.Server

	mu   sync.Mutex
	got  []*http.Request
	seen []string // the raw queries
}

func newFakeCluster(t *testing.T) *fakeCluster {
	t.Helper()
	f := &fakeCluster{}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.got = append(f.got, r.Clone(context.Background()))
		f.seen = append(f.seen, r.URL.RawQuery)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+custodied {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"kind":"Status","code":401}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/exec") { // no WebSocket here: the cluster's refusal goes back as it is
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"kind":"Status","status":"Failure","code":400}`)
			return
		}
		_, _ = io.WriteString(w, `{"kind":"PodList","items":[]}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCluster) last() (*http.Request, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.got) == 0 {
		return nil, ""
	}
	return f.got[len(f.got)-1], f.seen[len(f.seen)-1]
}

// TestClusterProxyRoute: the console reaches a cluster through the API with its session alone, from
// Beacon's own pages and with the session's CSRF secret on every request, reads included; the request
// then takes kubectl's way through the proxy and is on the record as the console's.
func TestClusterProxyRoute(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: filepath.Join(t.TempDir(), "rec"),
		Lang: i18n.EN, Bot: e.Bot, Log: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	auth := &Auth{Store: e.Store}
	svc, err := kube.New(kube.Deps{Store: e.Store, Gate: gate, Key: key, Auth: auth, Log: slog.Default(), LocalClusters: true})
	if err != nil {
		t.Fatal(err)
	}
	cluster := newFakeCluster(t)
	ca := "-----BEGIN CERTIFICATE-----\n" + base64.StdEncoding.EncodeToString(cluster.srv.Certificate().Raw) + "\n-----END CERTIFICATE-----\n"
	if _, err := svc.Add(context.Background(), sshgate.Actor{Name: "beacon", Via: "cli"},
		kube.ClusterInput{Name: "prod", Server: cluster.srv.URL, CA: ca, Token: custodied}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, SSH: gate, Auth: auth, Log: slog.Default(), Kube: svc}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	link, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	owner, err := e.Store.Join(link, "olivia", "", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	sid, sess, err := e.Store.CreateAccountSession(owner, time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	pods := "/api/v1/kubernetes/clusters/prod/proxy/api/v1/namespaces/default/pods"
	send := func(method, path string, header ...string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, nil)
		for i := 0; i+1 < len(header); i += 2 {
			if header[i] == "Cookie" {
				req.AddCookie(&http.Cookie{Name: ConsoleCookie, Value: header[i+1]})
				continue
			}
			req.Header.Set(header[i], header[i+1])
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	for _, tc := range []struct {
		name   string
		header []string
		status int
		code   string
	}{
		{"no session", nil, 401, "auth.required"},
		{"a bearer token", []string{"Authorization", "Bearer " + e.Token(t, "ops", "kubernetes:access")}, 403, "auth.person_required"},
		{"a bearer token beside the session", []string{"Cookie", sid, CSRFHeader, sess.CSRF, "Authorization", "Bearer x"}, 401, "auth.invalid"},
		{"no CSRF secret on a read", []string{"Cookie", sid}, 403, "auth.csrf"},
		{"a wrong CSRF secret", []string{"Cookie", sid, CSRFHeader, "bogus"}, 403, "auth.csrf"},
		{"from another site", []string{"Cookie", sid, CSRFHeader, sess.CSRF, "Sec-Fetch-Site", "cross-site"}, 403, "auth.cross_origin"},
		{"from another origin", []string{"Cookie", sid, CSRFHeader, sess.CSRF, "Origin", "https://evil.example.com"}, 403, "auth.cross_origin"},
	} {
		if status, out := send(http.MethodGet, pods, tc.header...); status != tc.status || out["code"] != tc.code {
			t.Errorf("%s: %d %v", tc.name, status, out)
		}
	}
	if r, _ := cluster.last(); r != nil {
		t.Fatalf("a refused request reached the cluster: %s", r.URL)
	}

	status, out := send(http.MethodGet, pods+"?limit=10", "Cookie", sid, CSRFHeader, sess.CSRF, "Sec-Fetch-Site", "same-origin")
	if status != 200 || out["kind"] != "PodList" {
		t.Fatalf("the console's list: %d %v", status, out)
	}
	r, query := cluster.last()
	if r.URL.Path != "/api/v1/namespaces/default/pods" || query != "limit=10" || r.Header.Get("Cookie") != "" || r.Header.Get(CSRFHeader) != "" {
		t.Fatalf("the cluster got %s?%s %v", r.URL.Path, query, r.Header)
	}
	if status, out := send(http.MethodOptions, pods, "Cookie", sid, CSRFHeader, sess.CSRF); status != http.StatusMethodNotAllowed {
		t.Fatalf("OPTIONS: %d %v", status, out)
	}

	// an exec's WebSocket gives the secret in the query, which neither the cluster nor the record sees
	exec := "/api/v1/kubernetes/clusters/prod/proxy/api/v1/namespaces/default/pods/web-1/exec?command=sh&stdin=true&tty=true&csrf="
	if status, out := send(http.MethodGet, exec+"bogus", "Cookie", sid, "Connection", "Upgrade", "Upgrade", "websocket"); status != 403 || out["code"] != "auth.csrf" {
		t.Fatalf("an exec with a wrong secret: %d %v", status, out)
	}
	if status, _ := send(http.MethodGet, exec+sess.CSRF, "Cookie", sid, "Connection", "Upgrade", "Upgrade", "websocket",
		"Sec-WebSocket-Version", "13", "Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==", "Sec-WebSocket-Protocol", "v5.channel.k8s.io"); status != http.StatusBadRequest {
		t.Fatalf("the cluster's refusal of the exec: %d", status)
	}
	r, query = cluster.last()
	if !strings.HasSuffix(r.URL.Path, "/exec") || strings.Contains(query, "csrf") || strings.Contains(query, sess.CSRF) || !strings.Contains(query, "command=sh") {
		t.Fatalf("the cluster got %s?%s", r.URL.Path, query)
	}
	var records []store.AuditEntry
	for _, a := range e.Store.AuditLog(1000) {
		if a.Action == store.KubeRequestAction {
			records = append(records, a)
		}
	}
	if len(records) != 2 {
		t.Fatalf("%d requests on the record", len(records))
	}
	raw, _ := json.Marshal(records)
	if strings.Contains(string(raw), sess.CSRF) || strings.Contains(string(raw), custodied) {
		t.Fatalf("the record holds a secret: %s", raw)
	}
	for _, a := range records {
		if a.Actor != "olivia" || a.Via != kube.ViaConsole || a.Kube == nil || a.Kube.Cluster != "prod" {
			t.Fatalf("the record: %+v", a)
		}
	}
}

// TestPodFilesRoute: a pod's file manager takes a credential with kubernetes:access and a rule that gives
// the cluster, runs its command through the proxy (here, a cluster that refuses the exec, whose refusal
// comes back with a code of its own), and is on the record as the proxy's requests are.
func TestPodFilesRoute(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: filepath.Join(t.TempDir(), "rec"),
		Lang: i18n.EN, Bot: e.Bot, Log: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	auth := &Auth{Store: e.Store}
	svc, err := kube.New(kube.Deps{Store: e.Store, Gate: gate, Key: key, Auth: auth, Log: slog.Default(), LocalClusters: true})
	if err != nil {
		t.Fatal(err)
	}
	cluster := newFakeCluster(t)
	ca := "-----BEGIN CERTIFICATE-----\n" + base64.StdEncoding.EncodeToString(cluster.srv.Certificate().Raw) + "\n-----END CERTIFICATE-----\n"
	if _, err := svc.Add(context.Background(), sshgate.Actor{Name: "beacon", Via: "cli"},
		kube.ClusterInput{Name: "prod", Server: cluster.srv.URL, CA: ca, Token: custodied}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, SSH: gate, Auth: auth, Log: slog.Default(), Kube: svc}).Register(mux)
	c := client{t, httptest.NewServer(mux)}
	t.Cleanup(c.srv.Close)
	user := e.Token(t, "kubeuser", "kubernetes:access")
	reader := e.Token(t, "reader", "status:read")
	files := "/api/v1/kubernetes/clusters/prod/pods/default/web-1/files"

	if code, out := c.do(http.MethodGet, files, reader, ""); code != 403 || out["code"] != "auth.scope" {
		t.Fatalf("without kubernetes:access: %d %v", code, out)
	}
	if code, out := c.do(http.MethodGet, files+"?container=app", user, ""); code != 403 || out["code"] != "kube.forbidden" {
		t.Fatalf("without a rule: %d %v", code, out)
	}
	if _, _, err := e.Store.SaveAccessRule(store.AccessRule{Name: "kubeuser on prod", Subjects: []store.Subject{{Kind: store.SubjectToken, Name: "kubeuser"}},
		Clusters: store.MachineSelector{Names: []string{"prod"}}}, 0, "test", "cli", nil); err != nil {
		t.Fatal(err)
	}
	if code, out := c.do(http.MethodGet, files+"/content?path=relative", user, ""); code != 400 || out["code"] != "bad_input" {
		t.Fatalf("a relative path: %d %v", code, out)
	}
	if code, out := c.do(http.MethodGet, files+"?container=app&path=/etc", user, ""); code != 400 || out["code"] != "kube.exec_refused" {
		t.Fatalf("the cluster's refusal: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPut, files+"/content?container=app&path=/tmp/x", user, "hello"); code != 400 || out["code"] != "kube.exec_refused" {
		t.Fatalf("an upload the cluster refuses: %d %v", code, out)
	}
	r, query := cluster.last()
	if r.Header.Get("Authorization") != "Bearer "+custodied || !strings.HasSuffix(r.URL.Path, "/pods/web-1/exec") ||
		!strings.Contains(query, "container=app") || !strings.Contains(query, "stdin=true") || !strings.Contains(query, "%2Ftmp%2Fx") {
		t.Fatalf("the cluster got %s?%s", r.URL.Path, query)
	}
	var records []store.AuditEntry
	for _, a := range e.Store.AuditLog(1000) {
		if a.Action == store.KubeRequestAction {
			records = append(records, a)
		}
	}
	if len(records) != 3 || records[0].Actor != "kubeuser" || records[0].Kube.Status != 400 || records[0].Kube.Subresource != "exec" {
		t.Fatalf("the record: %+v", records)
	}
}
