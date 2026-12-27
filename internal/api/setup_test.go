package api

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// steps are the setup a reader gets: the ids in their order, and those done.
func steps(t *testing.T, do func() (int, map[string]any)) (ids, done []string, all map[string]map[string]any) {
	t.Helper()
	code, out := do()
	if code != 200 {
		t.Fatalf("the setup: %d %v", code, out)
	}
	all = map[string]map[string]any{}
	for _, s := range out["steps"].([]any) {
		s := s.(map[string]any)
		id := s["id"].(string)
		ids, all[id] = append(ids, id), s
		if s["done"] == true {
			done = append(done, id)
		}
	}
	if left := out["left"]; left != float64(len(ids)-len(done)) {
		t.Errorf("left: %v of %v", left, ids)
	}
	return ids, done, all
}

// TestSetup: a person and an agent read one list of what Beacon needs, each step done once Beacon holds what
// it asks for, and each reader only the steps they may take.
func TestSetup(t *testing.T) {
	t.Parallel()
	e, s, c := wholeServer(t)
	receiver := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(receiver.Close)
	alice := browser{c: c}
	if code, out := alice.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`); code != 200 {
		t.Fatalf("signing in: %d %v", code, out)
	}
	hers := func() (int, map[string]any) { return alice.do("GET", "/api/v1/setup", "") }
	by := func(token string) func() (int, map[string]any) {
		return func() (int, map[string]any) { return c.do("GET", "/api/v1/setup", token, "") }
	}
	everything := []string{"agent", "address", "location", "monitor", "channel", "machine", "secret", "email", "status-page"}
	has := func(when string, want ...string) {
		t.Helper()
		if ids, done, _ := steps(t, hers); !slices.Equal(ids, everything) || !slices.Equal(done, want) {
			t.Errorf("%s: %v, done %v, want %v", when, ids, done, want)
		}
	}
	made := func(method, path, body string) map[string]any {
		t.Helper()
		code, out := alice.do(method, path, body)
		if code/100 != 2 {
			t.Fatalf("%s %s: %d %v", method, path, code, out)
		}
		return out
	}

	// bob's codex has the machines of its preset; the public address is given at the start.
	has("at first", "agent", "address")
	made("PATCH", "/api/v1/settings/general", `{"settings": {"public_url": "http://localhost:17001"}}`)
	has("with an address of this host's own", "agent")
	made("PATCH", "/api/v1/settings/general", `{"settings": {"public_url": "https://beacon.example.com"}}`)

	root := agentOf(t, e, "root", "alice", store.PresetOwner)
	if ids, done, _ := steps(t, by(root)); !slices.Equal(ids, everything) || !slices.Equal(done, []string{"agent", "address"}) {
		t.Errorf("an agent that administers: %v, done %v", ids, done)
	}
	for name, want := range map[string][]string{"readonly": {}, "oncall": {}, "operator": {"machine"}} {
		if ids, _, _ := steps(t, by(agentOf(t, e, "a-"+name, "alice", name))); !slices.Equal(ids, want) {
			t.Errorf("a %s agent's steps: %v", name, ids)
		}
	}
	if ids, _, _ := steps(t, by(e.Token(t, "reader", "status:read"))); len(ids) != 0 {
		t.Errorf("a token that reads: %v", ids)
	}
	if code, out := c.do("GET", "/api/v1/setup", "", ""); code != 401 {
		t.Errorf("nobody: %d %v", code, out)
	}

	made("PUT", "/api/v1/config/locations/edge-1", `{"name": "Frankfurt", "region": "overseas"}`)
	made("POST", "/api/v1/monitors", `{"name": "Web", "type": "http", "target": "https://example.com/"}`)
	if err := e.Store.PutMachine(store.Machine{Name: "web", Address: "192.0.2.10"}); err != nil {
		t.Fatal(err)
	}
	made("PUT", "/api/v1/config/status_pages/public", `{"title": "Example Status", "components": [{"name": "web", "title": "Web", "services": ["web"]}]}`)
	made("POST", "/api/v1/vault/items", `{"type": "note", "name": "Router at home"}`)
	has("with things", "agent", "address", "location", "monitor", "machine", "secret", "status-page")

	// What is in the trash is not kept.
	item := made("POST", "/api/v1/vault/items", `{"type": "note", "name": "Old"}`)
	_, listed := alice.do("GET", "/api/v1/vault/items", "")
	for _, it := range listed["items"].([]any) {
		made("DELETE", "/api/v1/vault/items/"+it.(map[string]any)["id"].(string), "")
	}
	if _, _, all := steps(t, hers); all["secret"]["done"] != false {
		t.Errorf("only things in the trash: %v", all["secret"])
	}
	made("POST", "/api/v1/vault/items/"+item["id"].(string)+"/restore", "")
	if _, _, all := steps(t, hers); all["secret"]["done"] != true {
		t.Errorf("one restored: %v", all["secret"])
	}

	// Critical alerts reach someone once a test arrived by a channel they go to, sent by the channel or by its form
	// before it was saved, whatever the channel's kind.
	_, _, all := steps(t, hers)
	if how := all["channel"]["how"].(map[string]any); all["channel"]["title"] != "Add a notification channel" || how["person"] != true || how["page"] != "/notifications?add=1" {
		t.Errorf("no channel: %v", all["channel"])
	}
	id := made("POST", "/api/v1/notification-channels", `{"name": "Ops", "type": "webhook", "secrets": {"url": "`+receiver.URL+`", "signing_secret": "a-signing-secret-of-32-characters"}}`)["id"].(string)
	_, _, all = steps(t, hers)
	if all["channel"]["title"] != "Test a notification channel" || all["channel"]["done"] != false {
		t.Errorf("a channel nobody tried: %v", all["channel"])
	}
	made("POST", "/api/v1/notification-channels/"+id+"/test", "")
	if _, _, all = steps(t, hers); all["channel"]["done"] != false || all["channel"]["title"] != "Send critical alerts to a channel" ||
		all["channel"]["how"].(map[string]any)["page"] != "/notifications/"+id {
		t.Errorf("a channel that delivered a test, and that no alert goes to: %v", all["channel"])
	}
	take := func(limits string) {
		made("PUT", "/api/v1/notification-channels/"+id, `{"name": "Ops", "type": "webhook", "default": true`+limits+`}`)
	}
	take(`, "severities": ["warning"]`)
	if _, _, all = steps(t, hers); all["channel"]["done"] != false {
		t.Errorf("a channel for warnings alone: %v", all["channel"])
	}
	take("")
	if _, _, all = steps(t, hers); all["channel"]["done"] != true || all["channel"]["title"] != "Critical alerts reach someone" {
		t.Errorf("a channel that delivered a test and takes critical alerts: %v", all["channel"])
	}

	// Another channel's test, one that failed, and one of a channel that is gone say nothing of those there are.
	broken := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(broken.Close)
	other := made("POST", "/api/v1/notification-channels", `{"name": "Day", "type": "webhook", "secrets": {"url": "`+broken.URL+`", "signing_secret": "a-signing-secret-of-32-characters"}}`)["id"].(string)
	if code, out := alice.do("POST", "/api/v1/notification-channels/"+other+"/test", ""); code/100 == 2 && out["ok"] == true {
		t.Fatalf("a test nobody took: %d %v", code, out)
	}
	made("DELETE", "/api/v1/notification-channels/"+id, "")
	if _, _, all = steps(t, hers); all["channel"]["done"] != false {
		t.Errorf("the test of a channel that is gone: %v", all["channel"])
	}
	form := `{"name": "Night", "type": "webhook", "secrets": {"url": "` + receiver.URL + `", "signing_secret": "a-signing-secret-of-32-characters"}}`
	made("POST", "/api/v1/notification-channels/test", form)
	if _, _, all = steps(t, hers); all["channel"]["done"] != false {
		t.Errorf("a form nobody saved: %v", all["channel"])
	}
	made("POST", "/api/v1/notification-channels", strings.Replace(form, "{", `{"default": true, `, 1))
	if _, _, all = steps(t, hers); all["channel"]["done"] != true {
		t.Errorf("a channel whose form was tried: %v", all["channel"])
	}

	// One of the notification rules' own counts as the others do: the rule for critical alerts sends by it.
	made("DELETE", "/api/v1/notification-channels/night", "")
	made("DELETE", "/api/v1/notification-channels/"+other, "")
	made("PATCH", "/api/v1/settings/alerting", `{"secrets": {"feishu_webhook_url": "`+receiver.URL+`"}}`)
	if _, _, all = steps(t, hers); all["channel"]["done"] != false || all["channel"]["how"].(map[string]any)["page"] != "/notifications/feishu_bot" {
		t.Errorf("a group bot nobody tried: %v", all["channel"])
	}
	if err := e.Store.Audit(store.AuditEntry{Time: time.Now(), Actor: "alice", Via: "console", Action: "channel_test", Target: "feishu_group_bot", Detail: "ok"}); err != nil {
		t.Fatal(err)
	}
	if _, _, all = steps(t, hers); all["channel"]["done"] != true {
		t.Errorf("a group bot that delivered a test: %v", all["channel"])
	}
	made("PATCH", "/api/v1/settings/alerting", `{"settings": {"escalation": {"critical": {"channel": "none"}}}}`)
	if _, _, all = steps(t, hers); all["channel"]["done"] != false || all["channel"]["how"].(map[string]any)["page"] != "/notification-rules" {
		t.Errorf("a group bot no critical alert goes to: %v", all["channel"])
	}

	// Each step's operations are the API's.
	for id, st := range all {
		for _, o := range st["how"].(map[string]any)["operations"].([]any) {
			o := o.(map[string]any)
			if op, err := s.Operation(o["method"].(string), o["path"].(string)); err != nil || op.Person {
				t.Errorf("%s: %v: %v", id, o, err)
			}
		}
	}

	// The titles are in the reader's language.
	made("PUT", "/api/v1/me/preferences", `{"language": "zh"}`)
	alice.headers = map[string]string{"Accept-Language": "zh"}
	if _, _, all := steps(t, by(root)); all["agent"]["title"] == "Connect an agent" {
		t.Errorf("in Chinese: %v", all["agent"])
	}
}

// TestSetupIsNew: Beacon is being set up until it has something to look after and its first account is a week
// old; an older one that lacks things does without them by choice.
func TestSetupIsNew(t *testing.T) {
	t.Parallel()
	e, s, _ := wholeServer(t)
	later := func(d time.Duration) bool { return s.stillNew(time.Now().Add(d)) }
	if !later(0) || !later(30*24*time.Hour) {
		t.Error("with nothing in it Beacon is new, however old")
	}
	if err := e.Store.PutMachine(store.Machine{Name: "web", Address: "192.0.2.10"}); err != nil {
		t.Fatal(err)
	}
	if !later(6*24*time.Hour) || later(8*24*time.Hour) {
		t.Error("with a machine it is new for a week")
	}
}

func TestReachable(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]bool{"https://beacon.example.com": true, "https://192.0.2.4:8443": true, "http://10.0.0.4": true, "": false, "beacon": false, "http://localhost:17001": false,
		"http://LOCALHOST.": false, "http://beacon.localhost": false, "http://127.0.0.1:17001": false, "http://127.8.9.1": false, "http://[::1]:17001": false, "http://[::ffff:127.0.0.1]": false, "http://0.0.0.0": false} {
		if got := reachable(address); got != want {
			t.Errorf("%q: %v", address, got)
		}
	}
}

// TestSetupTellsNothingOfOthersVaults: the step about the vault is done for whoever sees an item there. What is
// in somebody's personal vault, or in a collection the reader is not in, is told to nobody else.
func TestSetupTellsNothingOfOthersVaults(t *testing.T) {
	t.Parallel()
	x := newInputsEnv(t)
	done := func(c *browser) bool {
		t.Helper()
		_, _, all := steps(t, func() (int, map[string]any) { return c.do("GET", "/api/v1/setup", "") })
		return all["secret"]["done"] == true
	}
	add := func(c *browser, path, body string) map[string]any {
		t.Helper()
		code, out := c.do("POST", path, body)
		if code != 201 {
			t.Fatalf("%s: %d %v", path, code, out)
		}
		return out
	}
	add(x.alice, "/api/v1/vault/items", `{"type": "note", "name": "Mine", "notes": "x"}`)
	if !done(x.alice) || done(x.bob) || done(x.carol) {
		t.Errorf("an item in alice's personal vault: alice %v, bob %v, carol %v", done(x.alice), done(x.bob), done(x.carol))
	}
	ops := add(x.carol, "/api/v1/vault/collections", `{"name": "Ops", "members": [{"kind": "person", "name": "carol", "permission": "manage"}]}`)["id"].(string)
	add(x.carol, "/api/v1/vault/items", `{"type": "note", "name": "Shared", "notes": "x", "collection_ids": ["`+ops+`"]}`)
	if done(x.bob) || !done(x.carol) {
		t.Errorf("an item in a collection of carol's: bob %v, carol %v", done(x.bob), done(x.carol))
	}
}
