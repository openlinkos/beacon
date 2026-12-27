package api

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// versioned is a record people change as a whole, from a form that shows what it was when they opened it.
type versioned struct {
	name, method, path string
	list, key, id      string // where it is listed, under which key, and what names it there
	code               string // of the refusal
	theirs, ours       string // two people's saves: theirs takes something away, ours still has it
}

var versionedRecords = []versioned{
	{"a user group", "PATCH", "/api/v1/groups/ops", "/api/v1/groups", "groups", "name", "group.changed",
		`"members": ["alice"]`, `"members": ["alice", "bob"], "description": "On call"`},
	{"an agent", "PATCH", "/api/v1/agents/codex", "/api/v1/agents", "agents", "name", "agent.changed",
		`"machines": ["web"]`, `"machines": ["web", "db"], "preset": "readonly"`},
	{"a person", "PATCH", "/api/v1/users/bob", "/api/v1/users", "users", "username", "user.changed",
		`"role": "viewer"`, `"role": "oncall", "email": "bob@example.com"`},
	{"a person's address", "PATCH", "/api/v1/users/bob", "/api/v1/users", "users", "username", "user.changed",
		`"email": "bob@example.org"`, `"email": "bob@example.net"`},
	{"a channel", "PUT", "/api/v1/notification-channels/ops-chat", "/api/v1/notification-channels", "channels", "id", "channel.changed",
		`"name": "Ops chat", "settings": {"chat_id": "-100123"}, "disabled": true`, `"name": "Ops", "settings": {"chat_id": "-100123"}`},
	{"a machine group", "PATCH", "/api/v1/machine-groups/production", "/api/v1/machine-groups", "groups", "id", "group.changed",
		`"note": "Going away"`, `"note": "Main", "name": "Live"`},
}

func versionsSetup(t *testing.T) (*testutil.Env, client, string) {
	t.Helper()
	e, _, gate := bastionSetup(t)
	people(t, e) // alice (owner), bob (on call) and bob's agent codex
	ch, err := channels.New(channels.Deps{Store: e.Store, Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, SSH: gate, Channels: ch, Auth: &Auth{Store: e.Store}, Log: slog.Default()}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}
	token := e.Token(t, "admin", store.PeopleScopes...)
	for path, body := range map[string]string{
		"/api/v1/groups":                `{"name": "ops", "members": ["alice", "bob"]}`,
		"/api/v1/notification-channels": `{"name": "Ops chat", "type": "telegram", "settings": {"chat_id": "-100123"}, "secrets": {"bot_token": "123:ABC"}}`,
		"/api/v1/machine-groups":        `{"name": "Production"}`,
	} {
		if code, out := c.do("POST", path, token, body); code != 201 || out["version"] != float64(1) {
			t.Fatalf("POST %s: %d %v; a new record has version 1", path, code, out)
		}
	}
	return e, c, token
}

// read is the record as its list has it now, and its version.
func (r versioned) read(t *testing.T, c client, token string) (string, int64) {
	t.Helper()
	_, out := c.do("GET", r.list, token, "")
	list, _ := out[r.key].([]any)
	for _, x := range list {
		m := x.(map[string]any)
		if !strings.HasSuffix(r.path, "/"+m[r.id].(string)) {
			continue
		}
		v, ok := m["version"].(float64)
		if !ok {
			t.Fatalf("%s is read without its version: %v", r.name, m)
		}
		return jsonOf(m), int64(v)
	}
	t.Fatalf("%s is not in %s: %v", r.name, r.list, out)
	return "", 0
}

func (r versioned) save(c client, token, fields string, version int64) (int, map[string]any) {
	return c.do(r.method, r.path, token, fmt.Sprintf(`{%s, "if_version": %d}`, fields, version))
}

// TestStaleSaveIsRefused: two people open the same record, one takes something away, and the other's
// save, which still has it, is refused rather than giving it back.
func TestStaleSaveIsRefused(t *testing.T) {
	t.Parallel()
	for _, r := range versionedRecords {
		t.Run(r.name, func(t *testing.T) {
			e, c, token := versionsSetup(t)
			_, opened := r.read(t, c, token)
			if code, out := r.save(c, token, r.theirs, opened); code != 200 || out["version"] != float64(opened+1) {
				t.Fatalf("the first save: %d %v", code, out)
			}
			theirs, now := r.read(t, c, token)
			audits := len(e.Store.AuditLog(1000))
			if code, out := r.save(c, token, r.ours, opened); code != 409 || out["code"] != r.code {
				t.Errorf("a save of what was read before: %d %v; want 409 %s", code, out, r.code)
			}
			// a form opened on a record from before versions sends 0, and is refused once somebody saved
			if code, out := r.save(c, token, r.ours, 0); code != 409 || out["code"] != r.code {
				t.Errorf("a save of what was read before there were versions: %d %v; want 409 %s", code, out, r.code)
			}
			if got, _ := r.read(t, c, token); got != theirs {
				t.Errorf("the refused save changed it\nfrom %s\nto   %s", theirs, got)
			}
			if n := len(e.Store.AuditLog(1000)); n != audits {
				t.Errorf("the refused save is on the record: %d entries, were %d", n, audits)
			}
			if code, out := r.save(c, token, r.ours, -1); code != 400 || out["code"] != "bad_input" {
				t.Errorf("a version below zero: %d %v", code, out)
			}
			code, out := r.save(c, token, r.ours, now)
			if _, next := r.read(t, c, token); code != 200 || next <= now || out["version"] != float64(next) {
				t.Errorf("a save of what is there now: %d %v; its version was %d and is %d", code, out, now, next)
			}
			// whoever sends no version goes on as before
			if code, out := c.do(r.method, r.path, token, "{"+r.theirs+"}"); code != 200 || out["version"].(float64) <= float64(now+1) {
				t.Errorf("a save without a version: %d %v", code, out)
			}
		})
	}
}

// TestSavesAtOnce: of saves made from the same reading at the same moment, one is kept and the others are
// told.
func TestSavesAtOnce(t *testing.T) {
	t.Parallel()
	for _, r := range versionedRecords {
		t.Run(r.name, func(t *testing.T) {
			_, c, token := versionsSetup(t)
			_, opened := r.read(t, c, token)
			var wg sync.WaitGroup
			codes := make([]int, 12)
			for i := range codes {
				fields := r.theirs
				if i%2 == 1 {
					fields = r.ours
				}
				wg.Go(func() { codes[i], _ = r.save(c, token, fields, opened) })
			}
			wg.Wait()
			kept := 0
			for _, code := range codes {
				switch code {
				case 200:
					kept++
				case 409:
				default:
					t.Errorf("a save at once with others: %d", code)
				}
			}
			if _, now := r.read(t, c, token); kept != 1 || now != opened+1 {
				t.Errorf("%d of %d saves were kept, and the version went from %d to %d; want one", kept, len(codes), opened, now)
			}
		})
	}
}

// TestSaveInBetween: what somebody else saves after a save has looked at the version, and before it writes,
// is not undone either.
func TestSaveInBetween(t *testing.T) {
	t.Parallel()
	between := func() {} // what happens in the middle of the next save, once
	once := func() { do := between; between = func() {}; do() }
	e := testutil.NewWith(t, func(d *bridge.Deps) {
		d.Recheck = func() int { once(); return 0 } // between a person's role and their address
		d.Now = func() time.Time { once(); return time.Now() }
	})
	ch, err := channels.New(channels.Deps{Store: e.Store, Key: make([]byte, 32), Monitors: func() []monitor.Monitor { once(); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Channels: ch, Auth: &Auth{Store: e.Store}, Log: slog.Default()}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}
	people(t, e)
	token := e.Token(t, "admin", store.PeopleScopes...)
	if err := e.Store.PutChannel(store.NotificationChannel{ID: "chat", Name: "Chat", Type: "discord", Disabled: true}, nil, store.AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		if err != nil {
			t.Error(err)
		}
	}
	for _, r := range []struct {
		method, path, body, code string
		between                  func()
		kept                     func() bool // what they saved in between is still there
	}{
		{"PATCH", "/api/v1/users/bob", `{"email": "bob@example.net", "if_version": 1}`, "user.changed",
			func() { _, _, err := e.Store.SetEmail("bob", "bob@example.org", nil); must(err) },
			func() bool { a, _ := e.Store.Account("bob"); return a.Email == "bob@example.org" }},
		{"PATCH", "/api/v1/agents/codex", `{"machine_access": "all", "if_version": 1}`, "agent.changed",
			func() {
				_, err := e.Store.UpdateAgent("codex", func(a *store.Agent) error { a.MachineAccess = store.NamedAccess("web"); return nil })
				must(err)
			},
			func() bool { a, _ := e.Store.Agent("codex"); return !a.IsAll() }},
		{"PUT", "/api/v1/notification-channels/chat", `{"name": "Chat", "disabled": true, "secrets": {"webhook_url": "http://127.0.0.1:9/x"}, "if_version": 1}`, "channel.changed",
			func() {
				must(e.Store.PutChannel(store.NotificationChannel{ID: "chat", Name: "Theirs", Type: "discord", Disabled: true}, nil, store.AuditEntry{}))
			},
			func() bool { c, _ := e.Store.Channel("chat"); return c.Name == "Theirs" }},
	} {
		happened := false
		between = func() { happened = true; r.between() }
		code, out := c.do(r.method, r.path, token, r.body)
		if !happened {
			t.Fatalf("%s: nothing happened in between", r.path)
		}
		if code != 409 || out["code"] != r.code || !r.kept() {
			t.Errorf("%s: %d %v, and what they saved is there: %t; want 409 %s", r.path, code, out, r.kept(), r.code)
		}
	}
}
