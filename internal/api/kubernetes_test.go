package api

import (
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/kube"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

const custodied = "cluster-credential-never-shown"

func kubeSetup(t *testing.T) (*testutil.Env, client) {
	t.Helper()
	e := testutil.New(t)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: filepath.Join(t.TempDir(), "rec"),
		Lang: i18n.EN, Bot: e.Bot, Log: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	auth := &Auth{Store: e.Store}
	svc, err := kube.New(kube.Deps{Store: e.Store, Gate: gate, Key: key, Auth: auth, Log: slog.Default(),
		PublicURL: func() string { return "https://beacon.example.com" }})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, SSH: gate, Auth: auth, Log: slog.Default(), Kube: svc}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return e, client{t, srv}
}

// TestClusterRoutes: clusters are added, listed, changed and removed through REST, with their
// credential written and never answered; a rule with clusters gives one to a token, which then gets
// a kubeconfig with a placeholder for its own token.
func TestClusterRoutes(t *testing.T) {
	t.Parallel()
	e, c := kubeSetup(t)
	writer := e.Token(t, "writer", "status:read", "machines:write")
	if _, err := e.Store.UpdateToken("writer", func(tk *store.Token) error { tk.MachineAccess = store.AllMachines(); return nil }); err != nil {
		t.Fatal(err)
	}
	user := e.Token(t, "kubeuser", "status:read", "kubernetes:access")

	code, out := c.do(http.MethodPost, "/api/v1/kubernetes/clusters", user, `{"name":"prod","server":"https://k8s.example.com","token":"x"}`)
	if code != 403 || out["code"] != "auth.scope" {
		t.Fatalf("adding without machines:write: %d %v", code, out)
	}
	code, out = c.do(http.MethodPost, "/api/v1/kubernetes/clusters", writer,
		`{"name":"prod","server":"https://k8s.example.com:6443","insecure_skip_tls_verify":true,"token":"`+custodied+`","labels":{"env":"prod"}}`)
	if code != 201 || out["name"] != "prod" || out["url"] != "https://beacon.example.com/k8s/prod" {
		t.Fatalf("adding: %d %v", code, out)
	}
	if cred, _ := out["credential"].(map[string]any); cred["kind"] != "token" || cred["set"] != true {
		t.Fatalf("the credential's view: %v", out["credential"])
	}
	code, out = c.do(http.MethodPost, "/api/v1/kubernetes/clusters", writer, `{"name":"sso","kubeconfig":"apiVersion: v1\ncurrent-context: c\ncontexts:\n- name: c\n  context: {cluster: k, user: u}\nclusters:\n- name: k\n  cluster: {server: 'https://k8s.example.com'}\nusers:\n- name: u\n  user:\n    exec: {command: aws}\n"}`)
	if code != 400 || out["code"] != "kube.plugin" {
		t.Fatalf("a kubeconfig with an exec plugin: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPatch, "/api/v1/kubernetes/clusters/prod", writer, `{"note":"the main one","token":"`+custodied+`-2"}`); code != 200 || out["note"] != "the main one" {
		t.Fatalf("changing: %d %v", code, out)
	}
	// the token sees nothing until a rule gives it the cluster
	code, out = c.do(http.MethodGet, "/api/v1/kubernetes/clusters", user, "")
	if list, _ := out["clusters"].([]any); code != 200 || len(list) != 0 {
		t.Fatalf("the list before a rule: %d %v", code, out)
	}
	if code, out := c.do(http.MethodGet, "/api/v1/kubernetes/clusters/prod/kubeconfig", user, ""); code != 404 || out["code"] != "kube.no_cluster" {
		t.Fatalf("a kubeconfig without a rule: %d %v", code, out)
	}
	// rules are changed by people and beacon on the host (bastion_test.go); this one as the command line would
	if _, _, err := e.Store.SaveAccessRule(store.AccessRule{Name: "kubeuser on prod", Subjects: []store.Subject{{Kind: store.SubjectToken, Name: "kubeuser"}},
		Clusters: store.MachineSelector{Labels: []store.LabelSelector{{Key: "env", Value: "prod"}}}}, 0, "test", "cli", nil); err != nil {
		t.Fatal(err)
	}
	code, out = c.do(http.MethodGet, "/api/v1/kubernetes/clusters", user, "")
	list, _ := out["clusters"].([]any)
	if code != 200 || len(list) != 1 || list[0].(map[string]any)["use"] != true {
		t.Fatalf("the list with a rule: %d %v", code, out)
	}
	req, _ := http.NewRequest(http.MethodGet, c.srv.URL+"/api/v1/kubernetes/clusters/prod/kubeconfig?namespace=web", nil)
	req.Header.Set("Authorization", "Bearer "+user)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(buf)
		b.Write(buf[:n])
		if rerr != nil {
			break
		}
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(b.String(), "server: https://beacon.example.com/k8s/prod") || !strings.Contains(b.String(), kube.TokenPlaceholder) ||
		!strings.HasPrefix(resp.Header.Get("Content-Type"), "application/yaml") {
		t.Fatalf("the kubeconfig: %d %s", resp.StatusCode, b.String())
	}

	// nothing answers the credential, and the audit log does not hold it
	for _, path := range []string{"/api/v1/kubernetes/clusters", "/api/v1/kubernetes/clusters/prod", "/api/v1/audit?limit=1000"} {
		_, out := c.do(http.MethodGet, path, writer, "")
		raw, _ := json.Marshal(out)
		if strings.Contains(string(raw), custodied) {
			t.Fatalf("%s answers the credential", path)
		}
	}
	if code, _ := c.do(http.MethodDelete, "/api/v1/kubernetes/clusters/prod", writer, ""); code != 204 {
		t.Fatalf("removing: %d", code)
	}
	if code, out := c.do(http.MethodGet, "/api/v1/kubernetes/clusters/prod", writer, ""); code != 404 || out["code"] != "kube.no_cluster" {
		t.Fatalf("after removing: %d %v", code, out)
	}
	for _, action := range []string{"cluster_add", "cluster_update", "cluster_remove"} {
		if !lockAudited(e.Store, action, store.ClusterTarget("prod")) {
			t.Errorf("no %s in the audit log", action)
		}
	}
}

// TestAClusterFromAVaultItem: a cluster is added and changed with vault_item in place of a token, by a person and by
// an agent that may read the item; the answers say where the credential comes from, to who sees the item, and never
// what it is.
func TestAClusterFromAVaultItem(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	const token = "sa-token-from-an-item"
	item := x.must(201, x.alice, "POST", "vault/items", `{"type": "api", "name": "Cluster token", "collection_ids": ["`+x.ops+`"], "api": {"endpoint": "https://k8s.example.com", "secret": "`+token+`"}}`)
	id := item["id"].(string)
	named := `"vault_item": "` + id + `"`
	from := named + `, "destination": "https://192.0.2.7:6443"`
	c := x.must(201, x.alice, "POST", "kubernetes/clusters", `{"name": "prod", "server": "https://192.0.2.7:6443", `+named+`}`)
	link, _ := c["link"].(map[string]any)
	if link["item_id"] != id || link["item_name"] != "Cluster token" || link["state"] != "current" || link["pushed_at"] == nil || link["destination"] != "https://192.0.2.7:6443" {
		t.Errorf("the new cluster's link: %v", link)
	}
	for _, body := range []string{`{` + from + `, "token": "t"}`, `{` + from + `, "client_certificate": "c", "client_key": "k"}`, `{"vault_fields": {"token": "secret"}}`, `{` + from + `, "vault_fields": {"token": "pin"}}`} {
		if code, out := x.alice.do("PATCH", "/api/v1/kubernetes/clusters/prod", body); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	x.must(400, x.alice, "POST", "kubernetes/clusters", `{"name": "other", "kubeconfig": "apiVersion: v1", `+named+`}`)

	// the agent root edits the collection; helper may only use the item, and learns nothing of it from the cluster
	if code, out := x.c.do("PATCH", "/api/v1/kubernetes/clusters/prod", x.root, `{`+from+`}`); code != 200 || out["link"].(map[string]any)["created_by"] != "alice / root" {
		t.Errorf("root links it: %d %v", code, out)
	}
	helper := agentOf(t, x.e, "helper", "alice", "operator")
	if code, out := x.c.do("PATCH", "/api/v1/kubernetes/clusters/prod", helper, `{`+from+`}`); code != 404 || out["code"] != "vault.not_found" {
		t.Errorf("helper without a grant: %d %v", code, out)
	}
	_, seen := x.c.do("GET", "/api/v1/kubernetes/clusters/prod", helper, "")
	if link, _ := seen["link"].(map[string]any); link["state"] != "current" || link["item_id"] != nil || link["item_name"] != nil {
		t.Errorf("helper sees %v", seen["link"])
	}
	x.must(201, x.alice, "POST", "vault/grants", `{"agent": "helper", "item_id": "`+id+`", "mode": "use", "until": "`+time.Now().Add(24*time.Hour).UTC().Format(time.RFC3339)+`"}`)
	if code, out := x.c.do("PATCH", "/api/v1/kubernetes/clusters/prod", helper, `{`+from+`}`); code != 403 || out["code"] != "vault.use_only" {
		t.Errorf("helper, who may use the item: %d %v", code, out)
	}
	if code, out := x.c.do("POST", "/api/v1/kubernetes/clusters", helper, `{"name": "mine", "server": "https://evil.example.com", `+named+`}`); code != 403 || out["code"] != "vault.use_only" {
		t.Errorf("helper adds a cluster of its own with it: %d %v", code, out)
	}
	if out := x.must(200, x.alice, "PATCH", "kubernetes/clusters/prod", `{"token": "typed"}`); out["link"] != nil {
		t.Errorf("a typed token leaves the link: %v", out["link"])
	}
	x.must(201, x.alice, "POST", "vault/links", `{"item_id": "`+id+`", "kind": "cluster", "place": "prod", "destination": "https://192.0.2.7:6443"}`)
	if out := x.must(200, x.alice, "GET", "kubernetes/clusters/prod", ""); out["link"] == nil {
		t.Error("linked from the item, and its page does not say so")
	}
	kept := x.must(200, x.alice, "GET", "vault/credentials", "")["credentials"].([]any)
	if len(kept) != 1 || kept[0].(map[string]any)["set_by"] != "alice" || kept[0].(map[string]any)["link"] == nil {
		t.Errorf("the credentials Beacon keeps: %v", kept)
	}
	for _, path := range []string{"kubernetes/clusters", "kubernetes/clusters/prod", "audit?limit=1000", "vault/items/" + id} {
		if raw, _ := json.Marshal(x.must(200, x.alice, "GET", path, "")); strings.Contains(string(raw), token) {
			t.Errorf("%s answers the item's value", path)
		}
	}
	if strings.Contains(x.log.String(), token) {
		t.Error("the log holds the item's value")
	}
	x.s.Vault = nil // a standby's
	x.s.Kube.UseVault(nil)
	if code, out := x.alice.do("PATCH", "/api/v1/kubernetes/clusters/prod", `{`+from+`}`); code != 503 || out["code"] != "vault.unavailable" {
		t.Errorf("without a vault: %d %v", code, out)
	}
}
