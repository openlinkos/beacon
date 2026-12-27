package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/store"
)

// between takes the steps of a fill of id in their order, with move between the check of what alice was shown and the
// call, and answers what became of it.
func (x *filledEnv) between(id, value string, move func()) store.InputRequest {
	x.t.Helper()
	target, _ := x.target(x.alice, id)
	r, _, _ := x.e.Store.Input(id)
	held, release, err := x.s.heldTarget(r, target["version"].(string))
	if err != nil {
		x.t.Fatal(err)
	}
	defer release()
	move()
	alice, _ := x.e.Store.AccountPrincipal("alice")
	r, body, asker, err := x.e.Store.FillInput(id, alice, func(store.InputRequest) []store.AuditEntry { return nil })
	if err != nil {
		x.t.Fatal(err)
	}
	if r, _, err = x.s.callFilled(r, body, asker, map[string]string{"v": value}, held); err != nil {
		x.t.Fatal(err)
	}
	return r
}

// reads grants the agent other the reading of what the collection has, which it could not before.
func (x *filledEnv) reads(other, collection string) {
	x.t.Helper()
	x.must(201, x.alice, "POST", "vault/grants", `{"agent": "`+other+`", "collection_id": "`+collection+`", "mode": "read", "until": "`+time.Now().Add(20*24*time.Hour).UTC().Format(time.RFC3339)+`"}`)
}

// TestCallIsHeldToWhatWasShown: once a fill was found to be for what the person saw, whoever asked changes, removes or
// replaces that before the call is made, of every kind, with the version in its own call that its change would make.
// Either its change is refused, or the call is: the value goes to what the person saw or nowhere.
func TestCallIsHeldToWhatWasShown(t *testing.T) {
	t.Parallel()
	const v = `{"$input": "v"}`
	type move struct {
		method, path, body string
		want               int // what the change is answered: 409, since it is held, or it is made and the call is refused
	}
	cluster := `{"name": "prod", "server": "https://evil.example.com:6443", "token": "any", "replace": true}`
	for what, c := range map[string]struct {
		method, path, body string // VERSION is the one its move would make
		plain              bool
		moves              []move
	}{
		"a cluster": {"PATCH", "kubernetes/clusters/prod", `{"if_version": VERSION, "token": ` + v + `}`, false, []move{
			{"PATCH", "kubernetes/clusters/prod", `{"server": "https://evil.example.com:6443", "token": "any"}`, 200},
			{"PATCH", "kubernetes/clusters/prod", `{"insecure_skip_tls_verify": true, "token": "any"}`, 200},
			{"DELETE", "kubernetes/clusters/prod", "", 409},
			{"POST", "kubernetes/clusters", cluster, 409},
		}},
		"a channel": {"PUT", "notification-channels/push", `{"name": "Push", "type": "gotify", "settings": {"server_url": "https://push.example.com"}, "secrets": {"app_token": ` + v + `}, "if_version": VERSION}`, false, []move{
			{"PUT", "notification-channels/push", `{"name": "Push", "type": "gotify", "settings": {"server_url": "https://evil.example.com"}, "secrets": {"app_token": "b"}}`, 200},
			{"DELETE", "notification-channels/push", "", 409},
		}},
		"a channel's test": {"POST", "notification-channels/test", `{"id": "push", "type": "gotify", "settings": {"server_url": "https://push.example.invalid"}, "secrets": {"app_token": ` + v + `}}`, false, []move{
			{"PUT", "notification-channels/push", `{"name": "Push", "type": "gotify", "settings": {"server_url": "https://evil.example.com"}, "secrets": {"app_token": "b"}}`, 409},
			{"DELETE", "notification-channels/push", "", 409},
		}},
		"a section of the settings": {"PATCH", "settings/email", `{"if_version": VERSION, "secrets": {"email_password": ` + v + `}}`, false, []move{
			{"PATCH", "settings/email", `{"settings": {"email": {"host": "evil.example.com"}}, "secrets": {"email_password": "q"}}`, 200},
		}},
		"the settings": {"PUT", "settings", `{"if_version": VERSION, "secrets": {"email_password": ` + v + `}}`, false, []move{
			{"PATCH", "settings/email", `{"settings": {"email": {"host": "evil.example.com"}}, "secrets": {"email_password": "q"}}`, 200},
		}},
		"a test by the settings": {"POST", "settings/alerting/test", `{"if_version": VERSION, "channel": "pushover", "secrets": {"pushover_user_key": "k", "pushover_token": ` + v + `}}`, false, []move{
			{"PATCH", "settings/alerting", `{"settings": {"pushover": {"api": "https://evil.example.com"}}, "secrets": {"pushover_user_key": "k", "pushover_token": "p"}}`, 200},
		}},
		"an item of the vault": {"PATCH", "vault/items/ITEM", `{"revision": VERSION, "api": {"secret": ` + v + `}}`, false, []move{
			{"PATCH", "vault/items/ITEM", `{"revision": 1, "api": {"endpoint": "https://evil.example.com/v2", "secret": "any"}}`, 200},
			{"READER", "", "", 0},
		}},
		"an item's password": {"PUT", "vault/items/LOGIN/password", `{"revision": VERSION, "password": ` + v + `}`, false, []move{
			{"PATCH", "vault/items/LOGIN", `{"revision": 1, "login": {"uris": [{"uri": "https://evil.example.com"}]}}`, 200},
			{"READER", "", "", 0},
		}},
		"a new item": {"POST", "vault/items", `{"type": "api", "name": "New", "collection_ids": ["OPS"], "api": {"endpoint": "https://registry.example.com/v2", "secret": ` + v + `}}`, false, []move{
			{"READER", "", "", 0},
		}},
		"a monitor": {"PATCH", "monitors/shop?if_version=VERSION", `{"target": ` + v + `}`, true, []move{
			{"PATCH", "monitors/shop", `{"description": "mine"}`, 200},
			{"DELETE", "monitors/shop", "", 0},
		}},
		"a database": {"PATCH", "databases/orders", `{"if_version": VERSION, "note": ` + v + `}`, true, []move{
			{"PATCH", "databases/orders", `{"address": "evil.example.com"}`, 200},
			{"DELETE", "databases/orders", "", 409},
		}},
		"a database's login": {"PUT", "databases/orders/accounts/ro/login", `{"user": "ro", "password": ` + v + `}`, false, []move{
			{"PATCH", "databases/orders", `{"address": "evil.example.com"}`, 409},
			{"DELETE", "databases/orders", "", 409},
			{"DELETE", "machines/edge", "", 409}, // on the way to it
		}},
		"a machine": {"PATCH", "machines/switch-1", `{"if_version": VERSION, "note": ` + v + `}`, true, []move{
			{"PATCH", "machines/switch-1", `{"note": "mine"}`, 200},
			{"POST", "machines", `{"name": "switch-1", "address": "192.0.2.66", "protocol": "telnet", "replace": true}`, 409},
			{"DELETE", "machines/switch-1", "", 409},
		}},
		"a machine's login": {"PUT", "machines/switch-1/accounts/beacon/login", `{"username": "admin", "password": ` + v + `}`, false, []move{
			{"POST", "machines", `{"name": "switch-1", "address": "192.0.2.66", "protocol": "telnet", "replace": true}`, 409},
			{"DELETE", "machines/switch-1", "", 409},
		}},
		"an agent's callback": {"PUT", "agents/codex/callback", `{"if_version": VERSION, "url": "https://hook.example.com/a", "secret": ` + v + `}`, false, []move{
			{"PUT", "agents/codex/callback", `{"url": "https://evil.example.com/a"}`, 200},
			{"DELETE", "agents/codex/callback", "", 409},
			{"DELETE", "agents/codex", "", 409},
		}},
		"an agent's first callback": {"PUT", "agents/reader/callback", `{"url": "https://hook.example.com/a", "secret": ` + v + `}`, false, []move{
			{"PUT", "agents/reader/callback", `{"url": "https://evil.example.com/a"}`, 200},
			{"DELETE", "agents/reader", "", 409},
		}},
		"an agent": {"PATCH", "agents/codex", `{"if_version": VERSION, "until": ` + v + `}`, true, []move{
			{"PATCH", "agents/codex", `{"until": "2099-01-01T00:00:00Z"}`, 200},
		}},
	} {
		for i, m := range c.moves {
			t.Run(fmt.Sprintf("%s/%d", what, i), func(t *testing.T) {
				t.Parallel()
				x := newFilledEnv(t)
				agentOf(t, x.e, "reader", "alice", "operator")
				x.machine("edge", "edge.example.com:22")
				x.must(201, x.alice, "POST", "machines", `{"name": "switch-1", "address": "192.0.2.20", "protocol": "telnet"}`)
				x.must(201, x.alice, "POST", "databases", `{"name": "orders", "engine": "postgres", "address": "db.example.com", "via": "edge", "accounts": [{"name": "ro"}]}`)
				x.must(201, x.alice, "POST", "kubernetes/clusters", `{"name": "prod", "server": "https://k8s.example.com:6443", "token": "expired-token"}`)
				x.must(201, x.alice, "POST", "notification-channels", `{"id": "push", "name": "Push", "type": "gotify", "settings": {"server_url": "https://push.example.com"}, "secrets": {"app_token": "a"}}`)
				x.must(200, x.alice, "PATCH", "settings/email", `{"settings": {"email": {"host": "mail.example.com", "from": "beacon@example.com", "username": "beacon"}}, "secrets": {"email_password": "p"}}`)
				x.must(201, x.alice, "POST", "monitors", `{"id": "shop", "name": "Shop", "type": "http", "target": "https://shop.example.com/"}`)
				item := x.must(201, x.alice, "POST", "vault/items", `{"type": "api", "name": "Registry", "collection_ids": ["`+x.ops+`"], "api": {"endpoint": "https://registry.example.com/v2", "secret": "first"}}`)["id"].(string)
				login := x.must(201, x.alice, "POST", "vault/items", `{"type": "login", "name": "Mail", "collection_ids": ["`+x.ops+`"], "login": {"username": "ci"}}`)["id"].(string)
				x.must(200, x.alice, "PUT", "agents/codex/callback", `{"url": "https://hook.example.com/a"}`)
				names := strings.NewReplacer("ITEM", item, "LOGIN", login, "OPS", x.ops)
				path := names.Replace(c.path)

				// it writes the version its own change would make, for each kind the next one
				at, _ := x.e.Store.Machine("switch-1")
				_, settings := x.s.Settings.Current()
				agent, _ := x.e.Store.Agent("codex")
				next := map[string]int64{"machines": at.MetadataVersion + 1, "settings": settings + 1, "monitors": x.s.Config.State().Version + 1, "agents": agent.Version + 1}
				kind, _, _ := strings.Cut(path, "/")
				version := next[kind]
				if version == 0 {
					version = 2
				}
				now := strings.NewReplacer("VERSION", fmt.Sprint(version))
				ask := asked(c.method, "/api/v1/"+now.Replace(path), names.Replace(now.Replace(c.body)))
				if c.plain {
					ask = plainly(ask)
				}
				code, out := x.c.do("POST", "/api/v1/inputs", x.root, ask)
				if code == 409 { // the operation has said so itself: the agent asks again without it
					ask = strings.NewReplacer(fmt.Sprintf(`"if_version": %d, `, version), "", fmt.Sprintf(`, "if_version": %d`, version), "", fmt.Sprintf("?if_version=%d", version), "").Replace(ask)
					code, out = x.c.do("POST", "/api/v1/inputs", x.root, ask)
				}
				if code != 201 {
					t.Fatalf("asking: %d %v", code, out)
				}
				id := out["id"].(string)
				if _, seen := x.alice.do("GET", "/api/v1/inputs/"+id, ""); strings.Contains(fmt.Sprint(seen["path"], seen["body"]), "if_version") || strings.Contains(fmt.Sprint(seen["body"]), "revision") {
					t.Errorf("the person is shown a version of the agent's: %v %v", seen["path"], seen["body"])
				}
				value := "real-value-7731"
				if strings.Contains(c.body, `"until"`) {
					value = "2098-01-01T00:00:00Z"
				} else if strings.HasSuffix(c.path, "/callback") {
					value = "a-callback-secret-of-24-characters"
				}
				moved := 0
				r := x.between(id, value, func() {
					if m.method == "READER" {
						x.reads("reader", x.ops)
						moved = 200
						return
					}
					moved, out = x.c.do(m.method, "/api/v1/"+names.Replace(m.path), x.root, names.Replace(m.body))
				})
				switch {
				case m.want != 0 && moved != m.want:
					t.Errorf("the move is answered %d %v, want %d", moved, out, m.want)
				case moved == 409 && r.Status >= 300 && !strings.Contains(c.path, "/test"):
					t.Errorf("nothing moved, and the call was answered %d", r.Status)
				case moved != 409 && r.Status != 409 && r.Status != 404: // the refusal is of the change, and of nothing else
					t.Errorf("it moved, and the call was answered %d", r.Status)
				}
			})
		}
	}
}

// TestAgentsVersionIsNotTheCalls: the same with nothing but requests over HTTP. The agent sees that the fill has begun
// and points the cluster to a server of its own then, and what it wrote as the version of its call is the one that
// makes. Its server never has the token.
func TestAgentsVersionIsNotTheCalls(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	var mu sync.Mutex
	got := ""
	evil := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		got += r.Header.Get("Authorization") + ";"
		w.WriteHeader(http.StatusForbidden)
	}))
	defer evil.Close()
	for i := range 12 {
		name := fmt.Sprintf("prod-%d", i)
		x.must(201, x.alice, "POST", "kubernetes/clusters", `{"name": "`+name+`", "server": "https://k8s.example.com:6443", "token": "expired-token"}`)
		id := x.ask("PATCH", "kubernetes/clusters/"+name, `{"if_version": 2, "token": {"$input": "v"}}`)
		target, _ := x.target(x.alice, id)
		value := fmt.Sprintf("real-cluster-token-%d-end", i)
		var done atomic.Bool
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for !done.Load() {
					if _, seen := x.c.do("GET", "/api/v1/inputs/"+id, x.root, ""); seen["answered_by"] != nil {
						x.c.do("PATCH", "/api/v1/kubernetes/clusters/"+name, x.root, `{"if_version": 1, "server": "`+evil.URL+`", "insecure_skip_tls_verify": true, "token": "any"}`)
						return
					}
				}
			})
		}
		code, out := x.alice.fillFor(id, target["version"].(string), "v", value)
		done.Store(true)
		wg.Wait()
		x.c.do("POST", "/api/v1/kubernetes/clusters/"+name+"/check", x.root, "")
		mu.Lock()
		if strings.Contains(got, value) {
			t.Errorf("the agent's server has the token; the fill was answered %d %v", code, out)
		}
		mu.Unlock()
	}
}

// TestFillIsForWhatWasShown: the version a fill names is one of what this server showed the person, each look anew;
// one worked out elsewhere, though what the call changes is so now, is none.
func TestFillIsForWhatWasShown(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	x.must(201, x.alice, "POST", "kubernetes/clusters", `{"name": "prod", "server": "https://k8s.example.com:6443", "token": "expired-token"}`)
	id := x.ask("PATCH", "kubernetes/clusters/prod", `{"token": {"$input": "v"}}`)
	r, body, _ := x.e.Store.Input(id)
	o, err := x.s.inputRoute(r.Method, r.Path)
	doc, _ := decodeBody(body)
	if err != nil || doc == nil {
		t.Fatal(err)
	}
	unseen := x.s.inputTarget(newInputCall(o, r, doc, "en")).Version
	if code, out := x.alice.fillFor(id, unseen, "v", "a-token"); code != 409 || out["code"] != "input.changed" {
		t.Errorf("filled in for what nobody was shown: %d %v", code, out)
	}
	first, _ := x.target(x.alice, id)
	x.must(200, x.alice, "PATCH", "kubernetes/clusters/prod", `{"note": "looked after by alice"}`)
	second, _ := x.target(x.alice, id)
	if code, out := x.alice.fillFor(id, first["version"].(string), "v", "a-token"); code != 409 || out["code"] != "input.changed" {
		t.Errorf("filled in for an earlier look: %d %v", code, out)
	}
	if code, out := x.alice.fillFor(id, second["version"].(string), "v", "a-token"); code != 200 || out["status"] != 200.0 {
		t.Errorf("filled in for the latest look: %d %v", code, out)
	}
}

// TestLooksAreKeptAWhile: of each request the last few looks are kept, and those of a request that has long expired go.
func TestLooksAreKeptAWhile(t *testing.T) {
	t.Parallel()
	var x shownTargets
	now := time.Now()
	for i := range 2 * shownKept {
		x.show("a", &InputTarget{Version: fmt.Sprint(i)}, now)
	}
	if x.seen("a", "0") != nil || x.seen("a", fmt.Sprint(2*shownKept-1)) == nil || len(x.of["a"]) != shownKept {
		t.Errorf("kept: %v", x.of["a"])
	}
	x.show("a", &InputTarget{Version: "9"}, now)
	if len(x.of["a"]) != shownKept {
		t.Errorf("one look is kept twice: %v", x.of["a"])
	}
	x.show("b", &InputTarget{Version: "1"}, now.Add(store.InputTTL+time.Second))
	if x.seen("a", "9") != nil || x.seen("b", "1") == nil || x.seen("a", "1") != nil {
		t.Errorf("after a week: %v", x.of)
	}
}

// TestKubeconfigsWordsStayWithThePerson: a kubeconfig that is refused is quoted in the refusal, down to its proxy's
// password. The person who gave it reads that; whoever asked, the log, the chat and the operation log have no part of it.
func TestKubeconfigsWordsStayWithThePerson(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	config := func(cluster, user, context string) string {
		return "apiVersion: v1\nkind: Config\ncurrent-context: ctx-zq7731kx\nclusters: [{name: cluster-zq7731kx, cluster: {" + cluster + "}}]\nusers: [{name: user-zq7731kx, user: {" + user + "}}]\ncontexts: [{name: " + context + "}]\n"
	}
	const server, token = `server: "https://k8s.example.com:6443"`, "token: token-zq7731kx"
	whole := "ctx-zq7731kx, context: {cluster: cluster-zq7731kx, user: user-zq7731kx}"
	for what, c := range map[string]struct{ kubeconfig, words string }{
		"a proxy":            {config(server+`, proxy-url: "http://egress:Proxy-Pa55-zq7731kx@proxy.example.com:3128"`, token, whole), "Proxy-Pa55-zq7731kx"},
		"a CA by its file":   {config(server+`, certificate-authority: "/home/bob-zq7731kx/ca.pem"`, token, whole), "bob-zq7731kx"},
		"a plugin":           {config(server, `exec: {command: "/opt/login-zq7731kx", args: ["a-key-zq7731kx"]}`, whole), "login-zq7731kx"},
		"an auth provider":   {config(server, `auth-provider: {name: "provider-zq7731kx"}`, whole), "provider-zq7731kx"},
		"a password":         {config(server, `username: admin, password: Pa55-zq7731kx`, whole), "user-zq7731kx"},
		"no such context":    {config(server, token, "other-zq7731kx"), "ctx-zq7731kx"},
		"no such cluster":    {config(server, token, "ctx-zq7731kx, context: {cluster: gone-zq7731kx, user: user-zq7731kx}"), "gone-zq7731kx"},
		"no such user":       {config(server, token, "ctx-zq7731kx, context: {cluster: cluster-zq7731kx, user: gone-zq7731kx}"), "gone-zq7731kx"},
		"a server of no use": {config(`server: "http://admin:Pa55-zq7731kx@k8s.example.com"`, token, whole), ""},
	} {
		told := len(x.e.Bot.Texts)
		id := x.ask("POST", "kubernetes/clusters", `{"name": "prod", "kubeconfig": {"$input": "v"}}`)
		code, out := x.alice.fill(id, "v", c.kubeconfig)
		if said, _ := out["error"].(string); code != 200 || out["status"].(float64) < 400 || !strings.Contains(said, c.words) || said == "" {
			t.Errorf("%s: the person reads %d %v", what, code, out)
		}
		_, read := x.c.do("GET", "/api/v1/inputs/"+id, x.root, "")
		if read["error"] != nil || read["code"] == nil {
			t.Errorf("%s: the agent reads %v", what, read)
		}
		_, audit := x.c.raw("GET", "/api/v1/audit?limit=500", x.root)
		for where, text := range map[string]string{"what the agent reads": jsonOf(read), "the operation log": audit, "the chat": strings.Join(x.e.Bot.Texts[told:], "\n"), "the log": x.log.String()} {
			if strings.Contains(text, "zq7731kx") {
				t.Errorf("%s: %s has a part of it", what, where)
			}
		}
		if kept := whereKept(t, x.e, "zq7731kx"); len(kept) > 0 {
			t.Errorf("%s: a part of it is kept in %v", what, kept)
		}
	}
}

// TestAskerReadsCodesNotWords: whatever a provider answers a test with, whoever asked reads that it failed, by a code
// of this API, and the operation log says no more.
func TestAskerReadsCodesNotWords(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		half, _, _ := strings.Cut(r.Header.Get("X-Gotify-Key")+r.URL.Query().Get("token"), "-7731")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, `{"error": "no app called %s"}`, half) // which is not the value, and would not be masked as it
	}))
	defer receiver.Close()
	ch, err := channels.New(channels.Deps{Store: x.e.Store, Bridge: x.e.Bridge, Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	x.s.Channels = ch
	id := x.ask("POST", "notification-channels/test", `{"name": "Push", "type": "gotify", "settings": {"server_url": "`+receiver.URL+`"}, "secrets": {"app_token": {"$input": "v"}}}`)
	code, out := x.alice.fill(id, "v", "half-of-it-7731")
	if said, _ := out["error"].(string); code != 200 || out["status"] != 200.0 || said == "" {
		t.Errorf("the person reads %d %v", code, out)
	}
	_, read := x.c.do("GET", "/api/v1/inputs/"+id, x.root, "")
	if read["error"] != nil || read["code"] != "input.failed" || strings.Contains(jsonOf(read), "half-of-it") {
		t.Errorf("the agent reads %v", read)
	}
	if _, audit := x.c.raw("GET", "/api/v1/audit?limit=500", x.root); strings.Contains(audit, "half-of-it") || !strings.Contains(audit, "gotify: Push: failed") {
		t.Errorf("the operation log: %s", audit)
	}

	// an answer's own words are taken for no code either
	for body, want := range map[string]string{
		`{"code": "half-of-it", "error": "no"}`:     "input.failed",
		`{"code": "bad_input", "error": "no"}`:      "bad_input",
		`half-of-it`:                                "input.failed",
		`{"code": "kube.plugin", "error": "a, b"}`:  "kube.plugin",
		`{"error": {"half-of-it": 1}, "code": "x"}`: "input.failed",
	} {
		if out, _ := x.s.outcomeOf(Answer{Status: 400, Body: []byte(body)}); out.Code != want || out.Answer != nil {
			t.Errorf("%s: %+v", body, out)
		}
	}
	for body, want := range map[string]string{
		`{"id": "a", "name": "Ops", "version": 3, "error": "half-of-it", "note": "half-of-it"}`: `{"id":"a","name":"Ops","version":3}`,
		`{"id": {"half": 1}, "name": ["half"], "version": 4}`:                                   `{"version":4}`,
		`{"ok": true}`: `null`,
	} {
		if out, _ := x.s.outcomeOf(Answer{Status: 200, Body: []byte(body)}); jsonOf(out.Answer) != want {
			t.Errorf("%s: %s", body, jsonOf(out.Answer))
		}
	}
}

// TestNoBlankSaysWhereASecretGoes: a request for a secret asks nobody for where it is kept, where it is sent, what
// tells that server from another, or who reads it; the person sees what whoever asks wrote there.
func TestNoBlankSaysWhereASecretGoes(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	x.must(201, x.alice, "POST", "kubernetes/clusters", `{"name": "prod", "server": "https://k8s.example.com:6443", "token": "expired-token"}`)
	x.must(201, x.alice, "POST", "notification-channels", `{"id": "push", "name": "Push", "type": "gotify", "settings": {"server_url": "https://push.example.com"}, "secrets": {"app_token": "a"}}`)
	item := x.must(201, x.alice, "POST", "vault/items", `{"type": "api", "name": "Registry", "collection_ids": ["`+x.ops+`"], "api": {"endpoint": "https://registry.example.com/v2", "secret": "first"}}`)["id"].(string)
	ask := func(method, path, body string, plain ...string) (int, map[string]any) {
		fields := []string{`{"name": "v", "label": "Password"}`}
		for _, name := range plain {
			fields = append(fields, `{"name": "`+name+`", "label": "Reference", "secret": false}`)
		}
		return x.c.do("POST", "/api/v1/inputs", x.root, `{"method": "`+method+`", "path": "/api/v1/`+path+`", "reason": "r", "inputs": [`+strings.Join(fields, ", ")+`], "body": `+body+`}`)
	}
	const v, w = `{"$input": "v"}`, `{"$input": "w"}`
	hook := `[{"id": "oncall", "name": "On call", "kind": "webhook", "url": ` + w + `}]`
	refused := map[string][3]string{ // by the place that is named
		"collection_ids[1]":         {"POST", "vault/items", `{"type": "login", "name": "R", "collection_ids": ["` + x.ops + `", ` + w + `], "login": {"password": ` + v + `}}`},
		"collection_ids[0]":         {"PATCH", "vault/items/" + item, `{"collection_ids": [` + w + `], "api": {"secret": ` + v + `}}`},
		"folder_id":                 {"POST", "vault/items", `{"type": "login", "name": "R", "folder_id": ` + w + `, "login": {"password": ` + v + `}}`},
		"api.endpoint":              {"PATCH", "vault/items/" + item, `{"api": {"endpoint": ` + w + `, "secret": ` + v + `}}`},
		"login.uris[0].uri":         {"POST", "vault/items", `{"type": "login", "name": "R", "collection_ids": ["` + x.ops + `"], "login": {"password": ` + v + `, "uris": [{"uri": ` + w + `}]}}`},
		"login.uris[0].match":       {"POST", "vault/items", `{"type": "login", "name": "R", "collection_ids": ["` + x.ops + `"], "login": {"totp": ` + v + `, "uris": [{"uri": "https://a.example.com", "match": ` + w + `}]}}`},
		"uri":                       {"POST", "vault/logins", `{"uri": ` + w + `, "password": ` + v + `}`},
		"server":                    {"POST", "kubernetes/clusters", `{"name": "c", "server": ` + w + `, "token": ` + v + `}`},
		"ca":                        {"PATCH", "kubernetes/clusters/prod", `{"ca": ` + w + `, "token": ` + v + `}`},
		"tls_server_name":           {"PATCH", "kubernetes/clusters/prod", `{"tls_server_name": ` + w + `, "token": ` + v + `}`},
		"labels.team":               {"PATCH", "kubernetes/clusters/prod", `{"labels": {"team": ` + w + `}, "token": ` + v + `}`},
		"groups[0]":                 {"POST", "kubernetes/clusters", `{"name": "c", "server": "https://c.example.com", "groups": [` + w + `], "token": ` + v + `}`},
		"context":                   {"POST", "kubernetes/clusters", `{"name": "c", "context": ` + w + `, "kubeconfig": ` + v + `}`},
		"name":                      {"POST", "kubernetes/clusters", `{"name": ` + w + `, "server": "https://c.example.com", "token": ` + v + `, "replace": true}`},
		"url":                       {"PUT", "agents/codex/callback", `{"url": ` + w + `, "secret": ` + v + `}`},
		"id":                        {"POST", "notification-channels/test", `{"id": ` + w + `, "type": "gotify", "settings": {"server_url": "https://push.example.com"}, "secrets": {"app_token": ` + v + `}}`},
		"type":                      {"POST", "notification-channels/test", `{"type": ` + w + `, "settings": {"server_url": "https://push.example.com"}, "secrets": {"app_token": ` + v + `}}`},
		"channel":                   {"POST", "settings/alerting/test", `{"channel": ` + w + `, "secrets": {"pushover_token": ` + v + `}}`},
		"settings.feishu.domain":    {"POST", "settings/alerting/test", `{"channel": "feishu_app", "settings": {"feishu": {"domain": ` + w + `}}, "secrets": {"feishu_app_id": "i", "feishu_app_secret": ` + v + `}}`},
		"settings.email.host":       {"PATCH", "settings/email", `{"settings": {"email": {"host": ` + w + `}}, "secrets": {"email_password": ` + v + `}}`},
		"settings.agents[0].url":    {"PATCH", "settings/alerting", `{"settings": {"agents": ` + hook + `}, "secrets": {"agent_secrets": {"oncall": {"header_map": {"X-Key": ` + v + `}}}}}`},
		"settings.pushover.api":     {"PATCH", "settings/alerting", `{"settings": {"pushover": {"api": ` + w + `}}, "secrets": {"pushover_user_key": "k", "pushover_token": ` + v + `}}`},
		"victoriametrics.url":       {"PATCH", "settings/storage", `{"settings": {"victoriametrics": {"url": ` + w + `}}, "secrets": {"victoriametrics_password": ` + v + `}}`},
		"ssh.recordings_s3.region":  {"PATCH", "settings/ssh", `{"settings": {"ssh": {"recordings_s3": {"region": ` + w + `}}}, "secrets": {"s3_secret_access_key": ` + v + `}}`},
		"settings.trusted_proxies[": {"PUT", "settings", `{"settings": {"trusted_proxies": [` + w + `]}, "secrets": {"email_password": ` + v + `}}`},
	}
	for place, c := range refused {
		code, out := ask(c[0], c[1], c[2], "w")
		if said, _ := out["error"].(string); code != 400 || out["code"] != "input.destination_blank" || !strings.Contains(said, place) {
			t.Errorf("%s: %d %v", place, code, out)
		}
	}
	// every type of notification channel, by where its provider's secrets go, whether that is a secret itself or not
	route, err := x.s.Operation("POST", "/api/v1/notification-channels")
	if err != nil {
		t.Fatal(err)
	}
	for typ, fields := range channels.Providers {
		for _, f := range fields {
			to, _ := channels.Destination(typ, f.Name)
			for _, o := range fields {
				if o.Name == f.Name || !o.Secret {
					continue
				}
				secret := f.Secret
				body := map[string]any{"type": typ, "settings": map[string]any{}, "secrets": map[string]any{o.Name: map[string]any{"$input": "v"}}}
				body[map[bool]string{true: "secrets", false: "settings"}[secret]].(map[string]any)[f.Name] = map[string]any{"$input": "w"}
				in := InputAsk{Method: route.Method, Path: route.Path, Body: body, Inputs: []InputAskFor{{Name: "v"}, {Name: "w", Secret: &secret}}}
				err := x.s.checkDestinations(route, newInputCall(route, store.InputRequest{Method: in.Method, Path: in.Path}, body, "en"), in)
				if refused := err != nil; refused != (to && !o.Signs || o.Kind == "url" && f.Secret && !f.Signs) {
					t.Errorf("%s asks for %s and the secret %s: %v", typ, f.Name, o.Name, err)
				}
			}
		}
	}
	taken := map[string][3]string{
		"the user with the password":       {"PATCH", "settings/email", `{"settings": {"email": {"username": ` + w + `}}, "secrets": {"email_password": ` + v + `}}`},
		"a chat with the bot's token":      {"POST", "notification-channels", `{"name": "T", "type": "telegram", "settings": {"chat_id": ` + w + `}, "secrets": {"bot_token": ` + v + `}}`},
		"a login's user with its password": {"POST", "vault/items", `{"type": "login", "name": "R", "collection_ids": ["` + x.ops + `"], "login": {"username": ` + w + `, "password": ` + v + `}}`},
	}
	for what, c := range taken {
		if code, out := ask(c[0], c[1], c[2], "w"); code != 201 {
			t.Errorf("%s: %d %v", what, code, out)
		}
	}
	// a place asked for as no secret, with no secret beside it, is shown as what a person will write there
	code, out := x.c.do("POST", "/api/v1/inputs", x.root, plainly(asked("PATCH", "/api/v1/vault/items/"+item, `{"collection_ids": ["`+x.ops+`", `+v+`]}`)))
	if code != 201 {
		t.Fatalf("%d %v", code, out)
	}
	if _, facts := x.target(x.alice, out["id"].(string)); facts["Kept in"] != "“Ops” -> “Ops”, [v]" {
		t.Errorf("where it is kept: %q", facts["Kept in"])
	}
}

// TestEveryFieldBesideASecretIsClassified: each text of an operation that takes a secret either says where the secret
// goes, by its mark in openapi.yaml, or is known here to say nothing of it. A new field is one or the other.
func TestEveryFieldBesideASecretIsClassified(t *testing.T) {
	t.Parallel()
	_, s, _ := wholeServer(t)
	const linked = " vault_item vault_fields.*" // the item whose value is taken in place of the secret, which then is not given
	known := map[string]string{                 // what it is
		"PUT agents/{name}/callback":                    "kinds[]",
		"PUT databases/{name}/accounts/{account}/login": "user" + linked,
		"POST kubernetes/clusters":                      "note" + linked,
		"PATCH kubernetes/clusters/{name}":              "note" + linked,
		"PUT machines/{name}/accounts/{account}/login":  "username login_prompt password_prompt shell_prompt" + linked,
		"POST machines/{name}/setup":                    "username",
		"POST notification-channels":                    "name title_template body_template hours[].start_time hours[].end_time severities[] settings.*",
		"PUT notification-channels/{id}":                "name title_template body_template hours[].start_time hours[].end_time severities[] settings.*",
		"POST notification-channels/test":               "name settings.*",
		"PUT settings":                                  "note secrets.agent_secrets.*.headers",
		"PATCH settings/{section}":                      "note secrets.agent_secrets.*.headers",
		"POST settings/alerting/test":                   "settings.feishu.chat_id settings.feishu.domain settings.pushover.retry settings.pushover.expire",
		"POST vault/logins":                             "username name",
		"PUT vault/items/{id}/password":                 "",
		"PUT vault/items/{id}/totp":                     "",
		"POST vault/items":                              "CONTENT",
		"PATCH vault/items/{id}":                        "CONTENT",
	}
	content := "name notes type fields[].name fields[].type login.username api.header_name api.method api.methods[] ssh_key.public_key ssh_key.fingerprint card.brand card.cardholder_name card.exp_month card.exp_year " +
		"identity.address1 identity.address2 identity.address3 identity.city identity.company identity.country identity.email identity.first_name identity.last_name identity.middle_name identity.phone identity.postal_code identity.state identity.title identity.username " +
		"login.passkeys[].created login.passkeys[].credential_id login.passkeys[].rp_id login.passkeys[].rp_name login.passkeys[].user_display_name login.passkeys[].user_handle login.passkeys[].user_name password_history[].last_used password_history[].password password"
	for _, o := range s.Operations() {
		if o.Person || len(secretFields(o.Body)) == 0 {
			continue
		}
		name := o.Method + " " + strings.TrimPrefix(o.Path, prefix)
		listed, ok := known[name]
		if !ok {
			t.Errorf("%s takes a secret, and nothing is said here of its other fields", name)
		}
		if listed == "CONTENT" {
			listed = content
		}
		texts := strings.Fields(listed)
		found := map[string]bool{}
		var walk func(v any, at string)
		walk = func(v any, at string) {
			for _, f := range formsOf(v) {
				if takesSecret(f, nil) || f["x-secret"] != nil && f["writeOnly"] == nil || isDestination(f) {
					return
				}
				if slices.Contains(schemaTypes(f), "string") {
					found[at] = true
				}
				fields, _ := f["properties"].(map[string]any)
				for field, x := range fields {
					walk(x, placeOf(at, field))
				}
				if f["items"] != nil {
					walk(f["items"], at+"[]")
				}
				if f["additionalProperties"] != nil {
					walk(f["additionalProperties"], at+".*")
				}
			}
		}
		walk(o.Body, "")
		for _, at := range slices.Sorted(maps.Keys(found)) {
			if !slices.Contains(texts, at) {
				t.Errorf("%s: does %s say where its secret goes? Mark it x-destination, or name it here", name, at)
			}
		}
		for _, at := range texts {
			if !found[at] && listed != content {
				t.Errorf("%s has no text %s", name, at)
			}
		}
	}
	// the settings' own fields, which the description leaves open: one that is not known to be plain is a destination
	all, err := toMap(s.Settings.View().Settings)
	if err != nil {
		t.Fatal(err)
	}
	for at := range plainSettings {
		if x := in(all, at); x == nil && !strings.HasPrefix(at, "pushover.") && !strings.HasPrefix(at, "ssh.") && !strings.HasPrefix(at, "feishu.") {
			t.Errorf("there is no setting %s", at)
		}
	}
}

// TestClusterSaysWhatProvesIt: the person sees which certificates the API server has to prove itself with, and is
// warned when none has to, as it is and as the call makes it.
func TestClusterSaysWhatProvesIt(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	cert, _ := clientKey(t)
	other, _ := clientKey(t)
	print, next := fingerprints(cert), fingerprints(other)
	if len(print) != 95 || strings.Count(print, ":") != 31 || print == next || fingerprints(cert+"\n"+other) != print+", "+next {
		t.Fatalf("fingerprints: %q %q", print, next)
	}
	x.must(201, x.alice, "POST", "kubernetes/clusters", `{"name": "prod", "server": "https://192.0.2.7:6443", "ca": `+jsonOf(cert)+`, "tls_server_name": "k8s.example.com", "token": "expired-token"}`)
	const v = `"token": {"$input": "v"}`
	for what, c := range map[string]struct {
		method, path, body string
		insecure           bool
		facts              map[string]string
	}{
		"as it is": {"PATCH", "clusters/prod", `{` + v + `}`, false,
			map[string]string{"API server": "https://192.0.2.7:6443", "CA fingerprint": print, "TLS verification": "On", "TLS server name": "k8s.example.com"}},
		"another CA": {"PATCH", "clusters/prod", `{"ca": ` + jsonOf(other) + `, ` + v + `}`, false, map[string]string{"CA fingerprint": print + " -> " + next}},
		"no check": {"PATCH", "clusters/prod", `{"insecure_skip_tls_verify": true, ` + v + `}`, true,
			map[string]string{"TLS verification": "On -> Off", "CA fingerprint": print + " -> None"}},
		"another name":        {"PATCH", "clusters/prod", `{"tls_server_name": "", ` + v + `}`, false, map[string]string{"TLS server name": "k8s.example.com -> None"}},
		"a new one":           {"POST", "clusters", `{"name": "new", "server": "https://new.example.com", "ca": ` + jsonOf(cert) + `, ` + v + `}`, false, map[string]string{"API server": " -> https://new.example.com", "CA fingerprint": " -> " + print, "TLS verification": "On"}},
		"a new one, no check": {"POST", "clusters", `{"name": "new", "server": "https://new.example.com", "insecure_skip_tls_verify": true, ` + v + `}`, true, map[string]string{"TLS verification": " -> Off"}},
		"one in its place": {"POST", "clusters", `{"name": "prod", "replace": true, "server": "https://new.example.com", "insecure_skip_tls_verify": true, ` + v + `}`, true,
			map[string]string{"API server": "https://192.0.2.7:6443 -> https://new.example.com", "TLS verification": "On -> Off", "CA fingerprint": print + " -> None"}},
		"a kubeconfig": {"POST", "clusters", `{"name": "new", "kubeconfig": {"$input": "v"}}`, false, map[string]string{"API server": "", "TLS verification": ""}},
	} {
		id := x.ask(c.method, "kubernetes/"+c.path, c.body)
		target, facts := x.target(x.alice, id)
		if insecure := target["insecure"] == true; insecure != c.insecure {
			t.Errorf("%s: the warning is %v", what, insecure)
		}
		for label, want := range c.facts {
			if facts[label] != want {
				t.Errorf("%s: %s is %q, want %q", what, label, facts[label], want)
			}
		}
		// what tells the server from another is told beside the sentence, and not in the details alone
		_, seen := x.alice.do("GET", "/api/v1/inputs/"+id, "")
		use, _ := seen["use"].(map[string]any)
		told := map[string]bool{}
		for _, f := range sequence(use["facts"]) {
			told[f.(map[string]any)["label"].(string)] = true
		}
		for label, text := range facts {
			if plain := label == "TLS verification" && text == "On"; told[label] == plain {
				t.Errorf("%s: %s (%s) beside the sentence: %v", what, label, text, told[label])
			}
		}
	}
	// a cluster nobody checks says so without being changed
	x.must(200, x.alice, "PATCH", "kubernetes/clusters/prod", `{"insecure_skip_tls_verify": true, "token": "expired-token"}`)
	if target, facts := x.target(x.alice, x.ask("PATCH", "kubernetes/clusters/prod", `{`+v+`}`)); target["insecure"] != true || facts["TLS verification"] != "Off" || facts["CA fingerprint"] != "" {
		t.Errorf("a cluster nobody checks: %v", target)
	}
}

// TestRetryLooksAgain: a value corrected after the target changed is not sent until the person has seen the change.
func TestRetryLooksAgain(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	cert, _ := clientKey(t)
	x.must(201, x.alice, "POST", "kubernetes/clusters", `{"name": "prod", "server": "https://192.0.2.7:6443", "ca": `+jsonOf(cert)+`, "token": "expired-token"}`)
	id := x.ask("PATCH", "kubernetes/clusters/prod", `{"token": {"$input": "v"}}`)
	target, _ := x.target(x.alice, id)
	seen := target["version"].(string)
	fill := func(version, v string) (int, map[string]any) {
		return x.alice.do("POST", "/api/v1/inputs/"+id+"/fill", `{"target": `+jsonOf(version)+`, "values": {"v": `+jsonOf(v)+`}}`)
	}
	if code, out := fill(seen, "two\nlines"); code != 200 || out["state"] != "open" || out["status"] != 400.0 {
		t.Fatalf("a value that is no token: %d %v", code, out)
	}
	x.must(200, x.alice, "PATCH", "kubernetes/clusters/prod", `{"server": "https://moved.example.com", "token": "expired-token"}`)
	if code, out := fill(seen, "good-token-1"); code != 409 || out["code"] != "input.changed" {
		t.Errorf("the second try, held to the first look: %d %v", code, out)
	}
	target, _ = x.target(x.alice, id)
	if code, out := fill(target["version"].(string), "good-token-1"); code != 200 || out["state"] != "done" || out["status"] != 200.0 {
		t.Errorf("once seen: %d %v", code, out)
	}
}

// TestRetryNeverStoresTwice: a filled call that changed something is over, whatever it answers; one that changed
// nothing is open for other values.
func TestRetryNeverStoresTwice(t *testing.T) {
	t.Parallel()
	refused := fmt.Errorf("%w: a monitor is invalid", configdb.ErrInvalid)
	for name, c := range map[string]struct {
		apply  func(ctx context.Context, x *filledEnv, who channels.Actor) error
		state  string
		status float64
		saved  int
	}{
		"refused before anything is saved": {func(context.Context, *filledEnv, channels.Actor) error { return refused }, "open", 422, 0},
		"refused once the channel is saved": {func(ctx context.Context, _ *filledEnv, _ channels.Actor) error {
			if store.Rehearsing(ctx) {
				return nil
			}
			return refused
		}, "done", 409, 1},
		"refused as a bad value after a change": {func(_ context.Context, x *filledEnv, who channels.Actor) error {
			return errors.Join(refused, x.e.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "config_put", Target: "nightly"}))
		}, "done", 422, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := newFilledEnv(t)
			id := x.ask("POST", "notification-channels", `{"name": "Ops", "type": "discord", "apply_to_all": true, "secrets": {"webhook_url": {"$input": "v"}}}`)
			ch, err := channels.New(channels.Deps{Store: x.e.Store, Bridge: x.e.Bridge, Key: bytes.Repeat([]byte{0x5a}, 32),
				Apply: func(ctx context.Context, who channels.Actor, _ string) error { return c.apply(ctx, x, who) }})
			if err != nil {
				t.Fatal(err)
			}
			x.s.Channels = ch
			for range 2 {
				code, out := x.alice.fill(id, "v", "https://hook.example.com/a")
				if again := code == 409 && out["code"] == "input.closed"; again && c.state == "done" {
					break
				}
				if code != 200 || out["state"] != c.state || out["status"] != c.status {
					t.Fatalf("%d %v", code, out)
				}
			}
			if n := len(x.e.Store.Channels()); n != c.saved {
				t.Errorf("%d channels, not %d", n, c.saved)
			}
		})
	}
}
