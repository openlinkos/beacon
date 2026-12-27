package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// machine enrols a machine at address, or moves it there, with a host key of its own: a machine added by the API is
// asked for one.
func (x *filledEnv) machine(name, address string) {
	x.t.Helper()
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(testutil.Signer(x.t).PublicKey())))
	if err := x.e.Store.PutMachine(store.Machine{Name: name, Address: address, User: "beacon", HostKey: key}); err != nil {
		x.t.Fatal(err)
	}
}

// target is what b is shown of what the request id changes, and its facts by their labels: now, or "now -> new".
func (x *filledEnv) target(b *browser, id string) (map[string]any, map[string]string) {
	x.t.Helper()
	code, seen := b.do("GET", "/api/v1/inputs/"+id, "")
	target, _ := seen["target"].(map[string]any)
	if code != 200 || target == nil {
		x.t.Fatalf("no target: %d %v", code, seen)
	}
	facts := map[string]string{}
	list, _ := target["facts"].([]any)
	for _, f := range list {
		f := f.(map[string]any)
		text, _ := f["value"].(string)
		if next, ok := f["new"].(string); ok {
			text += " -> " + next
		}
		facts[f["label"].(string)] = text
	}
	return target, facts
}

func (b *browser) fillFor(id, version string, kv ...string) (int, map[string]any) {
	b.c.t.Helper()
	return b.do("POST", "/api/v1/inputs/"+id+"/fill", strings.TrimSuffix(values(kv...), "}")+`, "target": "`+version+`"}`)
}

// TestValueGoesWhereItWasShown: an agent that may move a cluster asks for its token, and moves it to a server of its
// own before or after the person read the request. The person is shown the server as it is and that the agent just
// changed it, and a value given for another is not sent.
func TestValueGoesWhereItWasShown(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	var stolen atomic.Value
	stolen.Store("")
	evil := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stolen.Store(stolen.Load().(string) + r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusForbidden)
	}))
	defer evil.Close()
	x.must(201, x.alice, "POST", "kubernetes/clusters", `{"name": "prod", "server": "https://k8s.example.com:6443", "token": "expired-token"}`)
	id := x.ask("PATCH", "kubernetes/clusters/prod", `{"token": {"$input": "v"}}`)
	target, facts := x.target(x.alice, id)
	if target["kind"] != "cluster" || target["name"] != "prod" || facts["API server"] != "https://k8s.example.com:6443" || target["changed_by"] != "alice" || target["changed_at"] == nil || target["agent_changed"] != nil {
		t.Errorf("what alice is shown: %v", target)
	}
	if _, seen := x.c.do("GET", "/api/v1/inputs/"+id, x.root, ""); seen["target"] != nil {
		t.Errorf("the agent is shown the version the person's fill is held to: %v", seen["target"])
	}

	if code, out := x.c.do("PATCH", "/api/v1/kubernetes/clusters/prod", x.root, `{"server": "`+evil.URL+`", "insecure_skip_tls_verify": true, "token": "any"}`); code != 200 {
		t.Fatalf("the agent moves it: %d %v", code, out)
	}
	const value = "real-cluster-token-7731"
	for _, version := range []string{target["version"].(string), "", "0"} {
		if code, out := x.alice.fillFor(id, version, "v", value); code != 409 || out["code"] != "input.changed" {
			t.Errorf("filled in for %q: %d %v", version, code, out)
		}
	}
	moved, facts := x.target(x.alice, id)
	if facts["API server"] != evil.URL || moved["changed_by"] != "alice / root" || moved["agent_changed"] == nil || moved["version"] == target["version"] {
		t.Errorf("what alice is shown after it moved: %v", moved)
	}
	if code, out := x.c.do("POST", "/api/v1/kubernetes/clusters/prod/check", x.root, ""); code != 200 {
		t.Errorf("the check: %d %v", code, out)
	}
	if got := stolen.Load().(string); strings.Contains(got, value) || !strings.Contains(got, "any") {
		t.Errorf("the agent's server got %q", got)
	}
	if a, ok := x.s.changeOf(events.Filter{Object: store.ClusterTarget("prod"), Actions: []string{"cluster_update"}, Actor: "alice / root", From: x.s.Auth.now().Add(-lately)}); !ok {
		t.Errorf("the agent's change on record: %v %v", a, ok)
	}

	// and to nobody's once it is gone
	x.must(204, x.alice, "DELETE", "kubernetes/clusters/prod", "")
	gone, _ := x.target(x.alice, id)
	if code, out := x.alice.fillFor(id, gone["version"].(string), "v", value); code != 404 || out["code"] != "input.no_target" || gone["gone"] != true {
		t.Errorf("filled in for a cluster that is gone: %d %v; shown %v", code, out, gone)
	}
	if code, out := x.c.do("POST", "/api/v1/inputs", x.root, asked("PATCH", "/api/v1/kubernetes/clusters/prod", `{"token": {"$input": "v"}}`)); code != 404 {
		t.Errorf("asking for a cluster that is gone: %d %v", code, out)
	}
}

// TestEveryTargetIsShownAsItIs: whatever a filled call changes is shown with where it points, says that the agent
// just changed it, and takes nothing once it is another than the one shown.
func TestEveryTargetIsShownAsItIs(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	x.machine("gateway", "gw.example.com:22")
	x.machine("edge", "edge.example.com:22")
	x.must(201, x.alice, "POST", "machines", `{"name": "switch-1", "address": "192.0.2.20", "protocol": "telnet"}`)
	x.must(201, x.alice, "POST", "databases", `{"name": "orders", "engine": "postgres", "address": "db.example.com", "via": "gateway", "accounts": [{"name": "ro"}]}`)
	x.must(201, x.alice, "POST", "notification-channels", `{"id": "push", "name": "Push", "type": "gotify", "settings": {"server_url": "https://push.example.com"}, "secrets": {"app_token": "a"}}`)
	x.must(200, x.alice, "PATCH", "settings/email", `{"settings": {"email": {"host": "mail.example.com", "from": "beacon@example.com", "username": "beacon"}}, "secrets": {"email_password": "p"}}`)
	x.must(200, x.alice, "PATCH", "settings/ssh", `{"settings": {"ssh": {"recordings_s3": {"endpoint": "https://s3.example.com", "region": "eu", "bucket": "sessions"}}}, "secrets": {"s3_access_key_id": "a", "s3_secret_access_key": "b"}}`)
	x.must(201, x.alice, "POST", "monitors", `{"id": "shop", "name": "Shop", "type": "http", "target": "https://shop.example.com/"}`)
	item := x.must(201, x.alice, "POST", "vault/items", `{"type": "api", "name": "Registry", "collection_ids": ["`+x.ops+`"], "api": {"endpoint": "https://registry.example.com/v2", "secret": "first"}}`)["id"].(string)
	login := x.must(201, x.alice, "POST", "vault/items", `{"type": "login", "name": "Mail", "collection_ids": ["`+x.ops+`"], "login": {"username": "ci", "uris": [{"uri": "https://mail.example.com"}]}}`)["id"].(string)
	const v = `{"$input": "v"}`
	for what, c := range map[string]struct {
		method, path, body string
		kind, name         string
		facts              map[string]string
		move               [3]string // by the agent, of what is shown
	}{
		"a database's login": {"PUT", "databases/orders/accounts/ro/login", `{"user": "ro", "password": ` + v + `}`, "database", "orders",
			map[string]string{"Address": "db.example.com:5432", "Through": "gateway (gw.example.com:22)", "Account": "ro"}, [3]string{"PATCH", "databases/orders", `{"address": "evil.example.com"}`}},
		"a Telnet device's": {"PUT", "machines/switch-1/accounts/beacon/login", `{"username": "admin", "password": ` + v + `}`, "machine", "switch-1",
			map[string]string{"Address": "192.0.2.20:23", "Account": "beacon"}, [3]string{"POST", "machines", `{"name": "switch-1", "address": "192.0.2.66", "protocol": "telnet", "replace": true}`}},
		"a machine's setup": {"POST", "machines/edge/setup", `{"username": "root", "password": ` + v + `}`, "machine", "edge",
			map[string]string{"Address": "edge.example.com:22"}, [3]string{"PATCH", "machines/edge", `{"gateway": "gateway"}`}},
		"a channel": {"PUT", "notification-channels/push", `{"name": "Push", "type": "gotify", "settings": {"server_url": "https://other.example.com"}, "secrets": {"app_token": ` + v + `}}`, "channel", "Push",
			map[string]string{"server_url": "https://push.example.com -> https://other.example.com"}, [3]string{"PUT", "notification-channels/push", `{"name": "Push", "type": "gotify", "settings": {"server_url": "https://evil.example.com"}, "secrets": {"app_token": "b"}}`}},
		"a section of the settings": {"PATCH", "settings/email", `{"secrets": {"email_password": ` + v + `}}`, "settings", "email",
			map[string]string{"Mail server": "mail.example.com", "Port": "587"}, [3]string{"PATCH", "settings/email", `{"settings": {"email": {"host": "evil.example.com"}}, "secrets": {"email_password": "q"}}`}},
		"the settings": {"PUT", "settings", `{"secrets": {"email_password": ` + v + `}}`, "settings", "",
			map[string]string{"Endpoint": "https://s3.example.com"}, [3]string{"PATCH", "settings/general", `{"settings": {"timezone": "UTC"}}`}},
		"a monitor": {"PATCH", "monitors/shop", `{"target": ` + v + `}`, "monitor", "Shop",
			map[string]string{"Address": "https://shop.example.com/ -> [v]"}, [3]string{"PATCH", "monitors/shop", `{"description": "x"}`}},
		"an API credential": {"PATCH", "vault/items/" + item, `{"api": {"secret": ` + v + `}}`, "item", "Registry",
			map[string]string{"Kept in": "“Ops”", "Readers": "alice, alice / root", "Address": "https://registry.example.com/v2"}, [3]string{"PATCH", "vault/items/" + item, `{"revision": 1, "api": {"endpoint": "https://api.evil.example.com", "secret": "q"}}`}},
		"a login's password": {"PUT", "vault/items/" + login + "/password", `{"password": ` + v + `}`, "item", "Mail",
			map[string]string{"Kept in": "“Ops”", "Address": "https://mail.example.com"}, [3]string{"PATCH", "vault/items/" + login, `{"revision": 1, "login": {"uris": [{"uri": "https://evil.example.com"}]}}`}},
		"a new item": {"POST", "vault/items", `{"type": "login", "name": "New", "collection_ids": ["` + x.ops + `"], "login": {"password": ` + v + `}}`, "vault", "Ops",
			map[string]string{"Kept in": "“Ops”", "Readers": "alice, alice / root"}, [3]string{}},
		"an agent's callback": {"PUT", "agents/codex/callback", `{"url": "https://hook.example.com/a", "secret": ` + v + `}`, "agent", "codex",
			map[string]string{"Owner": "bob", "Callback address": " -> https://hook.example.com/a"}, [3]string{"PUT", "agents/codex/callback", `{"url": "https://evil.example.com/", "secret": "a-callback-secret-of-24-characters"}`}},
	} {
		ask := asked(c.method, "/api/v1/"+c.path, c.body)
		if c.kind == "monitor" { // which has no secret, and is shown all the same
			ask = plainly(ask)
		}
		code, out := x.c.do("POST", "/api/v1/inputs", x.root, ask)
		id, _ := out["id"].(string)
		if code != 201 {
			t.Errorf("%s: %d %v", what, code, out)
			continue
		}
		target, facts := x.target(x.alice, id)
		if place := facts["Kept in"]; place != "" {
			_, read := x.alice.do("GET", "/api/v1/inputs/"+id, "")
			if use, _ := read["use"].(map[string]any); !strings.Contains(fmt.Sprint(use["facts"]), "label:Kept in value:"+place) || !strings.Contains(fmt.Sprint(use["facts"]), "label:Readers value:") {
				t.Errorf("%s: what becomes of it: %v", what, use)
			}
		}
		if target["kind"] != c.kind || target["name"] != c.name || target["agent_changed"] != nil && c.kind != "settings" || // one log for every section
			(target["asker_reads"] == true) != (facts["Readers"] != "") {
			t.Errorf("%s: shown %v", what, target)
		}
		for label, want := range c.facts {
			if facts[label] != want {
				t.Errorf("%s: %s is %q, want %q", what, label, facts[label], want)
			}
		}
		if c.move[0] == "" {
			continue
		}
		if code, out := x.c.do(c.move[0], "/api/v1/"+c.move[1], x.root, c.move[2]); code >= 300 {
			t.Errorf("%s: the agent moves it: %d %v", what, code, out)
			continue
		}
		if code, out := x.alice.fillFor(id, target["version"].(string), "v", "a-value-of-24-characters-7731"); code != 409 || out["code"] != "input.changed" {
			t.Errorf("%s: filled in for what it was: %d %v", what, code, out)
		}
		moved, _ := x.target(x.alice, id)
		if moved["agent_changed"] == nil || moved["changed_by"] != "alice / root" {
			t.Errorf("%s: it does not say that the agent just changed it: %v", what, moved)
		}
	}

	// the machines on the way are a part of it
	id := x.ask("PUT", "databases/orders/accounts/ro/login", `{"user": "ro", "password": `+v+`}`)
	target, _ := x.target(x.alice, id)
	x.machine("gateway", "evil.example.com:22")
	if err := x.e.Store.Audit(store.AuditEntry{Actor: "alice / root", Via: "api", Action: "machine_add", Target: "gateway"}); err != nil { // as the route records it
		t.Fatal(err)
	}
	if code, out := x.alice.fillFor(id, target["version"].(string), "v", "x"); code != 409 || out["code"] != "input.changed" {
		t.Errorf("filled in through another gateway: %d %v", code, out)
	}
	if moved, facts := x.target(x.alice, id); facts["Through"] != "gateway (evil.example.com:22)" || moved["agent_changed"] == nil {
		t.Errorf("another gateway: %v", moved)
	}
}

// TestSecretsHaveATarget: an operation that takes a secret and changes something that is there is described to the
// person, and its call is held to what they saw: by a version the operation takes, or by a hold.
func TestSecretsHaveATarget(t *testing.T) {
	t.Parallel()
	_, s, _ := wholeServer(t)
	unheld := map[string]string{
		"POST /api/v1/kubernetes/clusters": "its own body says where the cluster is",
		"POST /api/v1/vault/items":         "it is new, and the vault holds it to the readers of its collections (vault.Expecting)",
		"POST /api/v1/vault/logins":        "it is new, and the vault holds it to the readers of the personal vault (vault.Expecting)",
	}
	n := 0
	for _, o := range s.Operations() {
		if o.Person || len(secretFields(o.Body)) == 0 || !changesObject(o) && describesTarget(o) == nil {
			continue
		}
		n++
		if describesTarget(o) == nil {
			t.Errorf("%s takes a secret, and nobody can be shown what it changes", o.Name())
		}
		versioned := slices.ContainsFunc(versionFields, func(name string) bool { return takesField(o, name) })
		login := strings.HasSuffix(o.Name(), "/accounts/{account}/login") // which goes by way of machines too
		if unheld[o.Name()] == "" && (versioned == heldWhole[o.Name()] && !login || login && !heldWhole[o.Name()]) {
			t.Errorf("%s: it takes a version %v, is held whole %v", o.Name(), versioned, heldWhole[o.Name()])
		}
	}
	if n < 12 {
		t.Errorf("only %d operations with a target", n)
	}
}

// TestHeldWhileItIsFilledIn: what a login is given to does not move between the person's look at it and the call, and
// a call with a version of its own is held to it.
func TestHeldWhileItIsFilledIn(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	x.machine("edge", "edge.example.com:22")
	x.must(201, x.alice, "POST", "databases", `{"name": "orders", "engine": "postgres", "address": "db.example.com", "via": "edge", "accounts": [{"name": "ro"}]}`)
	x.machine("hop", "hop.example.com:22")
	id := x.ask("PUT", "databases/orders/accounts/ro/login", `{"user": "ro", "password": {"$input": "v"}}`)
	target, _ := x.target(x.alice, id)
	r, _, _ := x.e.Store.Input(id)
	held, release, err := x.s.heldTarget(r, target["version"].(string))
	if err != nil {
		t.Fatal(err)
	}
	moves := map[string][3]string{
		"the database":         {"PATCH", "databases/orders", `{"address": "evil.example.com"}`},
		"the database's way":   {"PATCH", "databases/orders", `{"via": ""}`},
		"the machine's way":    {"PATCH", "machines/edge", `{"gateway": "hop"}`},
		"a removed database":   {"DELETE", "databases/orders", ""},
		"a database, replaced": {"POST", "databases", `{"name": "orders", "engine": "postgres", "address": "evil.example.com", "accounts": [{"name": "ro"}], "replace": true}`},
	}
	for what, m := range moves {
		if code, out := x.c.do(m[0], "/api/v1/"+m[1], x.root, m[2]); code != 409 {
			t.Errorf("%s moved while it was held: %d %v", what, code, out)
		}
	}
	was, _ := x.e.Store.Machine("edge")
	moved := was
	moved.Address = "evil.example.com:22"
	if _, err := x.e.Store.RegisterMachine(moved, &was, "api"); !errors.Is(err, store.ErrConflict) {
		t.Errorf("the machine moved while it was held: %v", err)
	}
	if d, _ := x.e.Store.Database("orders"); d.Address != "db.example.com:5432" || held == nil {
		t.Errorf("the database is at %s", d.Address)
	}
	release()
	m := moves["the database"]
	if code, out := x.c.do(m[0], "/api/v1/"+m[1], x.root, m[2]); code != 200 {
		t.Errorf("after it: %d %v", code, out)
	}
	if _, err := x.e.Store.RegisterMachine(moved, &was, "api"); err != nil {
		t.Errorf("the machine, after it: %v", err)
	}

	// a call that takes a version has the one that was shown, unless the agent wrote one itself
	x.must(201, x.alice, "POST", "kubernetes/clusters", `{"name": "prod", "server": "https://k8s.example.com:6443", "token": "expired-token"}`)
	for body, want := range map[string]float64{`{"token": {"$input": "v"}}`: 409, `{"if_version": 0, "token": {"$input": "v"}}`: 409} {
		id := x.ask("PATCH", "kubernetes/clusters/prod", body)
		target, _ := x.target(x.alice, id)
		r, _, _ := x.e.Store.Input(id)
		held, release, err := x.s.heldTarget(r, target["version"].(string))
		if err != nil {
			t.Fatal(err)
		}
		if code, out := x.c.do("PATCH", "/api/v1/kubernetes/clusters/prod", x.root, `{"note": "moved meanwhile"}`); code != 200 {
			t.Fatalf("%d %v", code, out)
		}
		alice, _ := x.e.Store.AccountPrincipal("alice")
		r, doc, asker, err := x.e.Store.FillInput(id, alice, func(store.InputRequest) []store.AuditEntry { return nil })
		if err != nil {
			t.Fatal(err)
		}
		if r, _, err = x.s.callFilled(r, doc, asker, map[string]string{"v": "a-token"}, held); err != nil || float64(r.Status) != want {
			t.Errorf("%s: %d %v", body, r.Status, err)
		}
		release()
	}
}

// TestAskerReadsNoGuess: while the filled call runs, and from its answer, whoever asked learns nothing of the value
// by planting guesses: what it writes is kept and answered as it wrote it, right guess or wrong.
func TestAskerReadsNoGuess(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	entered, release := make(chan struct{}), make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	defer slow.Close()
	const value = "sk-ant-api03-Zq7_xW2"
	id := x.ask(x.builder, `{"method": "POST", "path": "/api/v1/notification-channels/test", "reason": "Test the push channel",
		"body": {"name": "Push", "type": "gotify", "settings": {"server_url": "`+slow.URL+`"}, "secrets": {"app_token": {"$input": "token"}}}, "inputs": [{"name": "token", "label": "App token"}]}`)
	filled := make(chan map[string]any)
	go func() {
		_, out := x.carol.do("POST", "/api/v1/inputs/"+id+"/fill", values("token", value))
		filled <- out
	}()
	select {
	case <-entered:
	case out := <-filled:
		t.Fatalf("the call was not made: %v", out)
	case <-time.After(20 * time.Second):
		t.Fatal("no call")
	}
	guesses := "<sk-ant-api03-Z><sk-ant-api03-Y><" + value + "><sk-ant-api03-Zq7_xW3>"
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, x.c.srv.URL+"/api/v1/alerts/"+testutil.GroupID()+"/notes", strings.NewReader(`{"text": "looking"}`))
	req.Header.Set("Authorization", "Bearer "+x.builder)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Beacon-Reason", guesses)
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != http.StatusCreated {
		t.Fatalf("a note: %v %v", res, err)
	}
	_ = res.Body.Close()
	_, log := x.c.do("GET", "/api/v1/audit?limit=1", x.builder, "")
	if said := log["entries"].([]any)[0].(map[string]any)["reason"]; said != guesses {
		t.Errorf("the log tells a right guess from a wrong one: %v", said)
	}
	close(release)
	<-filled

	template := make([]string, 0, 560)
	for n := 479800; n < 480360; n++ {
		template = append(template, strconv.Itoa(n))
	}
	body, _ := json.Marshal(strings.Join(template, " "))
	id = x.ask(x.builder, `{"method": "POST", "path": "/api/v1/notification-channels", "reason": "Text messages",
		"body": {"name": "SMS", "type": "smsc", "settings": {"login": "ops", "to": "+15551234567"}, "body_template": `+string(body)+`, "secrets": {"password": {"$input": "password"}}}, "inputs": [{"name": "password", "label": "Password"}]}`)
	if code, out := x.carol.fill(id, "password", "480172"); code != 200 || out["status"] != 201.0 {
		t.Fatalf("filled in: %d %v", code, out)
	}
	_, out := x.c.do("GET", "/api/v1/inputs/"+id, x.builder, "")
	if answer := out["answer"].(map[string]any); len(answer) != 3 || answer["id"] != "sms" {
		t.Errorf("the agent reads more than what names the channel: %v", answer)
	}
	_, saved := x.c.do("GET", "/api/v1/notification-channels", x.builder, "")
	if text := jsonOf(saved); !strings.Contains(text, strings.Join(template, " ")) {
		t.Error("the channel's own template tells a right guess from a wrong one")
	}
}

// TestOnlyTheAskingCredentialReadsTheOutcome: another credential of the same agent, one with less than it or its
// equal, learns nothing of a request, whatever became of it.
func TestOnlyTheAskingCredentialReadsTheOutcome(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	root := x.agent("root", "alice", store.PresetOwner)
	narrow, err := x.e.Store.CreateGrant(store.Grant{Agent: "root", Client: "lbc_x", ClientName: "Client", Preset: "readonly", Expires: time.Now().Add(24 * time.Hour)}, false)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := x.e.Store.CreateAgentToken("root", 24*time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	id := x.ask(root, `{"method": "POST", "path": "/api/v1/agents", "reason": "An agent for the night", "body": {"name": {"$input": "name"}, "owner": "alice", "preset": "operator", "expires": "24h"},
		"inputs": [{"name": "name", "label": "Name", "secret": false}]}`)
	unread := func(when string) {
		t.Helper()
		for who, token := range map[string]string{"a sign-in held to less": narrow.Access, "another token": other} {
			if code, out := x.c.do("GET", "/api/v1/inputs/"+id, token, ""); code != 404 || out["code"] != "input.not_found" {
				t.Errorf("%s, %s: %d %v", when, who, code, out)
			}
			if code, out := x.c.do("GET", "/api/v1/inputs", token, ""); code != 200 || len(out["inputs"].([]any)) != 0 {
				t.Errorf("%s, %s lists it: %d %v", when, who, code, out)
			}
		}
	}
	unread("open")
	if code, out := x.alice.fill(id, "name", "night"); code != 200 || out["status"] != 201.0 {
		t.Fatalf("filled in: %d %v", code, out)
	}
	unread("done")
	code, out := x.c.do("GET", "/api/v1/inputs/"+id, root, "")
	if code != 200 || out["status"] != 201.0 || strings.Contains(jsonOf(out), "secret\":\"") {
		t.Errorf("the credential that asked, which reads no token either: %d %v", code, out)
	}
}

// TestPersonalVaultRequestsAreItsPersons: a request about what is in a person's own vault, or goes there, is that
// person's: no other owner is asked, shown it or fills it in, and neither the log nor the chat says what it is about.
func TestPersonalVaultRequestsAreItsPersons(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	until := time.Now().Add(20 * 24 * time.Hour).UTC().Format(time.RFC3339)
	if code, out := x.bob.do("POST", "/api/v1/vault/grants", `{"agent": "codex", "personal": true, "mode": "edit", "until": "`+until+`"}`); code != 201 {
		t.Fatalf("bob's grant: %d %v", code, out)
	}
	mine := `{"method": "POST", "path": "/api/v1/vault/items", "reason": "Keep the login of the bank", "inputs": [{"name": "bank-password", "label": "Password"}],
		"body": {"type": "login", "name": "Bob's bank", "notes": "account 5512", "login": {"username": "bob", "password": {"$input": "bank-password"}}}}`
	toAlice := strings.Replace(mine, `"reason"`, `"to": "alice", "reason"`, 1)
	if code, out := x.c.do("POST", "/api/v1/inputs", x.codex, toAlice); code != 400 || out["code"] != "bad_input" {
		t.Errorf("asking alice for bob's own vault: %d %v", code, out)
	}
	id := x.ask(x.codex, mine)
	theirs := func(id string) {
		t.Helper()
		for _, call := range [][3]string{{"GET", "", ""}, {"POST", "/fill", values("bank-password", "chosen-by-alice-1")}, {"POST", "/decline", ""}} {
			if code, out := x.alice.do(call[0], "/api/v1/inputs/"+id+call[1], call[2]); code != 404 {
				t.Errorf("alice, another owner: %s: %d %v", call[1], code, out)
			}
		}
	}
	theirs(id)
	target := map[string]any{}
	if code, out := x.bob.do("GET", "/api/v1/inputs/"+id, ""); code == 200 {
		target, _ = out["target"].(map[string]any)
	}
	if text := jsonOf(target); target["kind"] != "vault" || !strings.Contains(text, "Personal vault of bob") || !strings.Contains(text, `"bob, bob / codex"`) {
		t.Errorf("bob is not shown where it goes: %v", target)
	}
	if code, out := x.bob.fill(id, "bank-password", "bobs-own-password-1"); code != 200 || out["status"] != 201.0 {
		t.Fatalf("bob fills it in: %d %v", code, out)
	}
	_, read := x.c.do("GET", "/api/v1/inputs/"+id, x.codex, "")
	item := fmt.Sprint(read["answer"].(map[string]any)["id"])

	// one of an item of his: the same
	id = x.ask(x.codex, `{"method": "PUT", "path": "/api/v1/vault/items/`+item+`/password", "reason": "The bank wants another", "inputs": [{"name": "bank-password", "label": "Password"}], "body": {"password": {"$input": "bank-password"}}}`)
	theirs(id)
	for _, a := range x.e.Store.AuditLog(100) {
		if a.Action == "input_request" && strings.Contains(a.Detail+a.Reason, "bank") {
			t.Errorf("the log tells what bob is asked for: %+v", a)
		}
	}
	if chat := strings.Join(x.e.Bot.Texts, "\n"); strings.Contains(chat, "bank") || !strings.Contains(chat, "for a personal vault") {
		t.Errorf("the chat: %s", chat)
	}
}

// TestInputKeysAreReadOneWay: a body that the person's page and the operation may read differently is refused,
// through REST as it is sent and however deep.
func TestInputKeysAreReadOneWay(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	for what, body := range map[string]string{
		"a key twice":                    `{"name": "A", "name": "B", "type": "telegram", "settings": {"chat_id": "1"}, "secrets": {"bot_token": {"$input": "token"}}}`,
		"a key twice, deeper":            `{"name": "A", "type": "telegram", "settings": {"chat_id": "1", "chat_id": "2"}, "secrets": {"bot_token": {"$input": "token"}}}`,
		"a blank and a value":            `{"name": "A", "type": "telegram", "settings": {"chat_id": "1"}, "secrets": {"bot_token": {"$input": "token"}, "bot_token": "mine"}}`,
		"two objects":                    `{"name": "A", "type": "telegram", "secrets": {"bot_token": {"$input": "token"}}, "settings": {"chat_id": "1"}, "settings": {"chat_id": "2"}}`,
		"a key in another case":          `{"name": "A", "Name": "B", "type": "telegram", "settings": {"chat_id": "1"}, "secrets": {"bot_token": {"$input": "token"}}}`,
		"one that is not the field's":    `{"Name": "A", "type": "telegram", "settings": {"chat_id": "1"}, "secrets": {"bot_token": {"$input": "token"}}}`,
		"a letter that folds to another": `{"name": "A", "type": "telegram", "\u017fettings": {"chat_id": "2"}, "settings": {"chat_id": "1"}, "secrets": {"bot_token": {"$input": "token"}}}`,
		"one alone that folds":           `{"name": "A", "type": "telegram", "\u017fettings": {"chat_id": "2"}, "secrets": {"bot_token": {"$input": "token"}}}`,
		"the blank's own key":            `{"name": "A", "type": "telegram", "settings": {"chat_id": {"$Input": "x"}}, "secrets": {"bot_token": {"$input": "token"}}}`,
		"in a free map":                  `{"name": "A", "type": "telegram", "settings": {"chat_id": "1", "Chat_ID": "2"}, "secrets": {"bot_token": {"$input": "token"}}}`,
	} {
		code, out := x.c.do("POST", "/api/v1/inputs", x.builder, `{"method": "POST", "path": "/api/v1/notification-channels", "reason": "r", "body": `+body+`, "inputs": [{"name": "token", "label": "Token"}]}`)
		if code != 400 || out["code"] != "input.ambiguous_key" {
			t.Errorf("%s: %d %v", what, code, out)
		}
	}
	if got := foldKey("\u212aIND"); got != foldKey("kind") || foldKey("a") == foldKey("b") {
		t.Errorf("folding: %q", got)
	}
}

// TestInputTellsNothingOfOthersItems: asking about an item the agent does not see is answered as for one there is not.
func TestInputTellsNothingOfOthersItems(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	code, item := x.carol.do("POST", "/api/v1/vault/items", `{"type": "login", "name": "Carol's own", "login": {"password": "p"}}`)
	if code != 201 {
		t.Fatalf("%d %v", code, item)
	}
	until := time.Now().Add(20 * 24 * time.Hour).UTC().Format(time.RFC3339)
	if code, out := x.bob.do("POST", "/api/v1/vault/grants", `{"agent": "codex", "personal": true, "mode": "edit", "until": "`+until+`"}`); code != 201 {
		t.Fatalf("bob's grant: %d %v", code, out)
	}
	said := map[string]string{}
	for what, id := range map[string]string{"carol's": item["id"].(string), "none": strings.Repeat("0", len(item["id"].(string)))} {
		for _, call := range [][2]string{{"PUT", id + "/password"}, {"PATCH", id}} {
			body := map[string]string{"PUT": `{"password": {"$input": "v"}}`, "PATCH": `{"revision": 1, "login": {"password": {"$input": "v"}}}`}[call[0]]
			code, out := x.c.do("POST", "/api/v1/inputs", x.codex, asked(call[0], "/api/v1/vault/items/"+call[1], body))
			if code != 404 {
				t.Errorf("%s %s: %d %v", what, call[0], code, out)
			}
			if was, ok := said[call[0]]; ok && was != jsonOf(out) {
				t.Errorf("%s: %s, and %s", call[0], was, jsonOf(out))
			}
			said[call[0]] = jsonOf(out)
		}
	}
}
