package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

// linkedEnv is filledEnv with carol, another owner, and script,
// a token of its own that may change both and has no vault.
type linkedEnv struct {
	*filledEnv
	carol  *browser
	script string
}

func newLinkedEnv(t *testing.T) *linkedEnv {
	t.Helper()
	x := &linkedEnv{filledEnv: newFilledEnv(t)}
	x.carol = x.owner("carol")
	x.script = x.e.Token(t, "script", "status:read", "config:write", "accounts:write")
	return x
}

func (x *linkedEnv) owner(name string) *browser {
	x.t.Helper()
	inv, err := x.e.Bridge.Invite(x.t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, "owner", "")
	if err != nil {
		x.t.Fatal(err)
	}
	u, _ := url.Parse(inv.URL)
	if _, err := x.e.Bridge.Join(x.t.Context(), u.Query().Get("code"), name, "", "correct horse battery"); err != nil {
		x.t.Fatal(err)
	}
	b := &browser{c: x.c}
	x.must(200, b, "POST", "sign-in", `{"username": "`+name+`", "password": "correct horse battery"}`)
	return b
}

// item makes an item of alice's collection.
func (x *linkedEnv) item(name, content string) string {
	x.t.Helper()
	return x.must(201, x.alice, "POST", "vault/items", `{"name": "`+name+`", "collection_ids": ["`+x.ops+`"], `+content+`}`)["id"].(string)
}

func apiSecret(v string) string { return `"type": "api", "api": {"secret": "` + v + `"}` }

func login(user, password string) string {
	return `"type": "login", "login": {"username": "` + user + `", "password": "` + password + `"}`
}

// change changes an item as alice, and answers its links afterwards by their places.
func (x *linkedEnv) change(id, content string) map[string]map[string]any {
	x.t.Helper()
	now := x.must(200, x.alice, "GET", "vault/items/"+id, "")
	_, content, _ = strings.Cut(content, ", ") // without the type
	out := x.must(200, x.alice, "PATCH", "vault/items/"+id, fmt.Sprintf(`{"revision": %v, %s}`, now["revision"], content))
	links := map[string]map[string]any{}
	list, _ := out["links"].([]any)
	for _, l := range list {
		l := l.(map[string]any)
		links[l["place"].(string)] = l
	}
	return links
}

// inbox is a server that notes the credential each request came with.
type inbox struct {
	*httptest.Server
	mu   sync.Mutex
	keys []string
}

func newInbox(t *testing.T) *inbox {
	in := &inbox{}
	in.Server = httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		in.mu.Lock()
		defer in.mu.Unlock()
		in.keys = append(in.keys, r.Header.Get("X-Gotify-Key"))
	}))
	t.Cleanup(in.Close)
	return in
}

func (in *inbox) got() []string {
	in.mu.Lock()
	defer in.mu.Unlock()
	return slices.Clone(in.keys)
}

func gotify(server, more string) string {
	return `{"name": "Phones", "id": "phones", "type": "gotify", "default": true, "settings": {"server_url": "` + server + `"}` + more + `}`
}

func fromItem(name, id string) string {
	return `, "vault_secrets": {"` + name + `": {"vault_item": "` + id + `"}}`
}

// fromItemTo is fromItem for a place there is, which the maker of the link saw send to destination.
func fromItemTo(name, id, destination string) string {
	return `, "vault_secrets": {"` + name + `": {"vault_item": "` + id + `", "destination": "` + destination + `"}}`
}

// goes is where the place sends its credential, as its own GET answers alice.
func (x *linkedEnv) goes(kind, place string) string {
	x.t.Helper()
	of, field, _ := strings.Cut(place, "/")
	out := map[string]any{}
	switch kind {
	case "channel":
		out, _ = x.must(200, x.alice, "GET", "notification-channels/"+of, "")["destinations"].(map[string]any)
	case "cluster":
		out, field = x.must(200, x.alice, "GET", "kubernetes/clusters/"+of, ""), "server"
	case "database":
		out, field = x.must(200, x.alice, "GET", "databases/"+of, ""), "destination"
	case "telnet":
		out, _ = x.must(200, x.alice, "GET", "machines/"+of, "")["machine"].(map[string]any)
		field = "destination"
	case "setting":
		for name, sec := range SettingsSections {
			if slices.Contains(sec.secrets, config.SecretSection(place)) {
				out, _ = x.must(200, x.alice, "GET", "settings/"+name, "")["destinations"].(map[string]any)
			}
		}
		field = place
	}
	to, ok := out[field].(string)
	if !ok {
		x.t.Fatalf("the %s %s does not say where it sends: %v", kind, place, out)
	}
	return to
}

// linkBody links the place to the item from the vault, as alice sees the place now.
func (x *linkedEnv) linkBody(item, kind, place string) string {
	x.t.Helper()
	return fmt.Sprintf(`{"item_id": "%s", "kind": "%s", "place": "%s", "destination": "%s"}`, item, kind, place, x.goes(kind, place))
}

func linkOf(out map[string]any, name string) map[string]any {
	links, _ := out["links"].(map[string]any)
	l, _ := links[name].(map[string]any)
	return l
}

func (x *linkedEnv) test(id string) {
	x.t.Helper()
	if out := x.must(200, x.alice, "POST", "notification-channels/"+id+"/test", ""); out["ok"] != true {
		x.t.Fatalf("a test through %s: %v", id, out)
	}
}

// TestChannelTakesItsSecretFromTheVault: one request adds a channel with an item's secret; the item's change brings the
// new one, as a change of the channel; a login gives the user name with the password; and several secrets of one
// channel come from several items beside a typed one.
func TestChannelTakesItsSecretFromTheVault(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	in := newInbox(t)
	token := x.item("Gotify", apiSecret("first-gotify-token"))
	made := x.must(201, x.alice, "POST", "notification-channels", gotify(in.URL, fromItem("app_token", token)))
	l := linkOf(made, "app_token")
	if l["item_id"] != token || l["item_name"] != "Gotify" || l["state"] != "current" || l["name"] != "Phones" || l["destination"] != in.URL || l["pushed_at"] == nil {
		t.Errorf("the link: %v", made)
	}
	x.test("phones")
	links := x.change(token, apiSecret("second-gotify-token"))
	if l := links["phones/app_token"]; l["state"] != "current" || l["revision"] != 2.0 {
		t.Errorf("after the change: %v", links)
	}
	x.test("phones")
	if got := in.got(); !slices.Equal(got, []string{"first-gotify-token", "second-gotify-token"}) {
		t.Errorf("it sent with %q", got)
	}
	now := x.must(200, x.carol, "GET", "notification-channels/phones", "")
	if now["version"].(float64) <= made["version"].(float64) || now["by"] != "alice" {
		t.Errorf("no change of the channel: %v", now)
	}
	// another part of the form is saved beside the link, which stays
	if out := x.must(200, x.carol, "PUT", "notification-channels/phones", gotify(in.URL+"/", `, "disabled": false`)); linkOf(out, "app_token")["state"] != "current" {
		t.Errorf("a save of the rest: %v", out)
	}
	if code, out := x.c.do("GET", "/api/v1/notification-channels/phones", x.script, ""); code != 200 || linkOf(out, "app_token")["item_name"] != nil || linkOf(out, "app_token")["state"] != "current" {
		t.Errorf("who has no vault sees the item: %d %v", code, out)
	}

	mail := x.item("Mail", login("beacon@example.com", "Mail-Pass-1"))
	x.must(201, x.alice, "POST", "notification-channels", `{"name": "Mail", "type": "email", "settings": {"host": "smtp.example.com", "from": "beacon@example.com", "to": "ops@example.com"}`+fromItem("password", mail)+`}`)
	x.change(mail, login("alerts@example.com", "Mail-Pass-2"))
	if out := x.must(200, x.alice, "GET", "notification-channels/mail", ""); out["settings"].(map[string]any)["username"] != "alerts@example.com" {
		t.Errorf("the user name did not come along: %v", out)
	}
	// one the form gives is typed, and stays
	x.must(200, x.alice, "PUT", "notification-channels/mail", `{"name": "Mail", "settings": {"host": "smtp.example.com", "from": "beacon@example.com", "to": "ops@example.com", "username": "own@example.com"}`+fromItemTo("password", mail, "smtp.example.com:587")+`}`)
	x.change(mail, login("other@example.com", "Mail-Pass-3"))
	out := x.must(200, x.alice, "GET", "notification-channels/mail", "")
	if out["settings"].(map[string]any)["username"] != "own@example.com" || linkOf(out, "password")["state"] != "current" {
		t.Errorf("a user name of its own: %v", out)
	}

	bot, app := x.item("Slack bot", apiSecret("xoxb-first-token")), x.item("Slack app", apiSecret("xapp-first-token"))
	out = x.must(201, x.alice, "POST", "notification-channels", `{"name": "Chat", "type": "slack", "settings": {"channel_id": "C012345"}, "secrets": {"webhook_url": "https://hooks.slack.com/services/T/B/x"},
		"vault_secrets": {"bot_token": {"vault_item": "`+bot+`"}, "app_token": {"vault_item": "`+app+`"}}}`)
	if b, a := linkOf(out, "bot_token"), linkOf(out, "app_token"); b["item_id"] != bot || a["item_id"] != app || b["name"] != "Chat / bot token" || linkOf(out, "webhook_url") != nil {
		t.Errorf("three secrets: %v", out)
	}
}

// TestSettingTakesItsSecretFromTheVault: the same for the settings, where the new value is in force at once.
func TestSettingTakesItsSecretFromTheVault(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	var mu sync.Mutex
	var told []config.Secrets
	x.s.Settings.OnChange(func(c *config.Config) { mu.Lock(); defer mu.Unlock(); told = append(told, c.Secrets) })
	last := func() config.Secrets { mu.Lock(); defer mu.Unlock(); return told[len(told)-1] }

	mail := x.item("Mail", login("beacon@example.com", "Mail-Pass-1"))
	out := x.must(200, x.alice, "PATCH", "settings/email", `{"settings": {"email": {"host": "smtp.example.com", "from": "beacon@example.com"}}`+fromItem("email_password", mail)+`}`)
	if l := linkOf(out, "email_password"); l["state"] != "current" || l["destination"] != "smtp.example.com:587" || l["name"] == "" {
		t.Errorf("the link: %v", out)
	}
	if c, _ := x.s.Settings.Current(); c.Email.Username != "beacon@example.com" || last().EmailPassword != "Mail-Pass-1" {
		t.Errorf("saved as %q", c.Email.Username)
	}
	version := out["version"].(float64)
	x.change(mail, login("alerts@example.com", "Mail-Pass-2"))
	c, now := x.s.Settings.Current()
	if c.Email.Username != "alerts@example.com" || c.Secrets.EmailPassword != "Mail-Pass-2" || last().EmailPassword != "Mail-Pass-2" || now != int64(version)+1 {
		t.Errorf("the change is not in force: %q, version %d after %v", c.Email.Username, now, version)
	}

	keys := x.item("Recordings", login("KEY-ID-1", "secret-key-one"))
	x.must(200, x.alice, "PATCH", "settings/ssh", `{"settings": {"ssh": {"recordings_s3": {"endpoint": "https://s3.example.com", "bucket": "recordings"}}}`+fromItem("s3_secret_access_key", keys)+`}`)
	x.change(keys, login("KEY-ID-2", "secret-key-two"))
	if s := last(); s.S3AccessKeyID != "KEY-ID-2" || s.S3SecretAccessKey != "secret-key-two" {
		t.Errorf("the two halves of a key came apart: %q", s.S3AccessKeyID)
	}
	if l := linkOf(x.must(200, x.alice, "GET", "settings/ssh", ""), "s3_secret_access_key"); l["item_id"] != keys {
		t.Errorf("the section says nothing of its link: %v", l)
	}
	if l := x.must(200, x.alice, "GET", "settings/email", "")["links"].(map[string]any); len(l) != 1 {
		t.Errorf("another section's links: %v", l)
	}

	// a healing rule's, for one that is new, by its name; who is told of the rule stays who saved it
	rule := x.item("Runner", apiSecret("a-signing-secret-of-24-characters"))
	rules := `{"settings": {"agents": [{"name": "runner", "kind": "webhook", "url": "https://runner.example.com/hook", "severities": ["critical"]}]}`
	out = x.must(200, x.alice, "PATCH", "settings/alerting", rules+`, "secrets": {"agent_secrets": {"runner": {"headers": "X-Team: ops"}}}`+fromItem("agent_secrets/runner", rule)+`}`)
	if l := linkOf(out, "agent_secrets/runner"); l["state"] != "current" || l["destination"] != "https://runner.example.com" {
		t.Errorf("a rule's link: %v", out)
	}
	x.change(rule, apiSecret("another-signing-secret-of-24-characters"))
	if s := last().AgentSecrets["runner"]; s.Secret != "another-signing-secret-of-24-characters" || s.Headers["X-Team"] != "ops" {
		t.Errorf("the rule has %v", s.Headers)
	}
	if c, _ := x.s.Settings.Current(); c.Agents[0].SavedBy != "user:alice" {
		t.Errorf("the rule is %q's", c.Agents[0].SavedBy)
	}
}

// TestLinkedChannelDeliversWithTheVaultClosed: the one that matters most. The vault cannot be verified, the database
// takes no writes, and a critical alert goes out all the same with the copy the channel has.
func TestLinkedChannelDeliversWithTheVaultClosed(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	in := newInbox(t)
	token := x.item("Gotify", apiSecret("the-gotify-token"))
	x.must(201, x.alice, "POST", "notification-channels", gotify(in.URL, fromItem("app_token", token)))
	x.e.Bridge.OnTransition(x.s.Channels.Prepare, x.s.Channels.Wake)

	if err := x.e.Store.Storage().Update(func(tx kv.Tx) error {
		return tx.Put([]byte("team_credentials"), []byte("signed-head"), []byte("no head"))
	}); err != nil {
		t.Fatal(err)
	}
	if code, out := x.alice.do("GET", "/api/v1/vault/items/"+token, ""); code != 503 {
		t.Fatalf("the vault is open: %d %v", code, out)
	}
	testutil.FullDisk(t, x.e.Path)
	labels := map[string]string{"alertname": "ServiceDown", "service": "shop", "severity": "critical"}
	err := x.e.Bridge.HandleWebhook(t.Context(), alertmanager.Webhook{Version: "4", GroupKey: "{}:{service=shop}", Status: "firing", GroupLabels: labels, CommonLabels: labels,
		CommonAnnotations: map[string]string{"summary": "shop is down"}, Alerts: []alertmanager.Alert{{Status: "firing", Fingerprint: "f-shop", Labels: labels, StartsAt: time.Now()}}})
	if err != nil {
		t.Fatal(err)
	}
	x.s.Channels.Deliver(t.Context())
	if got := in.got(); !slices.Equal(got, []string{"the-gotify-token"}) {
		t.Fatalf("the alert went out with %q", got)
	}
	if out := x.must(200, x.alice, "GET", "notification-channels/phones", ""); linkOf(out, "app_token") != nil && linkOf(out, "app_token")["item_name"] != nil {
		t.Errorf("a closed vault names its item: %v", out)
	}
}

// TestMovedPlaceGetsNothing: whoever may change a channel or the settings, and not read the item, sends the secret to
// a server of their own, and the item is changed. Nothing of it arrives there.
func TestMovedPlaceGetsNothing(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	ours, theirs := newInbox(t), newInbox(t)
	token := x.item("Gotify", apiSecret("first-gotify-token"))
	x.must(201, x.alice, "POST", "notification-channels", gotify(ours.URL, fromItem("app_token", token)))
	put := func(body string, want int) map[string]any {
		t.Helper()
		code, out := x.c.do("PUT", "/api/v1/notification-channels/phones", x.script, body)
		if code != want {
			t.Fatalf("%s: %d %v", body, code, out)
		}
		return out
	}
	put(gotify(theirs.URL, ""), 400) // the secret it has does not go along
	out := put(gotify(theirs.URL, `, "secrets": {"app_token": "a-token-of-theirs"}`), 200)
	if out["links"] != nil {
		t.Errorf("the link outlives the move: %v", out)
	}
	if links := x.change(token, apiSecret("second-gotify-token")); len(links) != 0 {
		t.Errorf("the item says it is used there: %v", links)
	}
	if err := x.s.Vault.SweepLinks(t.Context()); err != nil {
		t.Fatal(err)
	}
	// a change of only where it is sent and back, with the secret typed once, takes the mark all the same
	put(gotify(ours.URL, `, "secrets": {"app_token": "a-token-of-theirs"}`), 200)
	x.change(token, apiSecret("third-gotify-token"))
	x.test("phones")
	if got := ours.got(); !slices.Equal(got, []string{"a-token-of-theirs"}) || len(theirs.got()) != 0 {
		t.Errorf("ours got %q, theirs %q", got, theirs.got())
	}

	// a push that was on its way as the place moved: its mark, its server and its registration are looked at in the save
	x.must(200, x.alice, "PUT", "notification-channels/phones", gotify(ours.URL, fromItemTo("app_token", token, ours.URL)))
	place := x.s.Channels.LinkPlace()
	at, err := place.Describe("phones/app_token")
	if err != nil || at.Link == "" {
		t.Fatalf("%+v %v", at, err)
	}
	late := vault.LinkValue{Link: at.Link, Destination: at.Destination, Registration: at.Registration, Fields: map[string]string{"app_token": "a-late-token"}, By: "alice"}
	moved := late
	moved.Destination = theirs.URL
	if err := place.Apply(t.Context(), at.ID, moved); !errors.Is(err, vault.ErrPlaceMoved) {
		t.Errorf("a value for another server: %v", err)
	}
	put(gotify(theirs.URL, `, "secrets": {"app_token": "a-token-of-theirs"}`), 200)
	if err := place.Apply(t.Context(), at.ID, late); !errors.Is(err, vault.ErrPlaceTaken) {
		t.Errorf("a push after the move: %v", err)
	}
	x.test("phones")
	if got := theirs.got(); !slices.Equal(got, []string{"a-token-of-theirs"}) {
		t.Errorf("theirs got %q", got)
	}

	// and the settings, as a whole and by their section
	for _, how := range []string{"section", "whole"} {
		mail := x.item("Mail "+how, login("beacon@example.com", "Mail-Pass-1"))
		x.must(200, x.alice, "PATCH", "settings/email", `{"settings": {"email": {"host": "smtp.example.com", "username": "", "from": "beacon@example.com"}}`+fromItemTo("email_password", mail, x.goes("setting", "email_password"))+`}`)
		var code int
		var out map[string]any
		if how == "section" {
			code, out = x.c.do("PATCH", "/api/v1/settings/email", x.script, `{"settings": {"email": {"host": "smtp.other.example.com"}}, "secrets": {"email_password": "Their-Pass-1"}}`)
		} else {
			next := x.s.Settings.View().Settings
			next.Email.Host = "smtp.other.example.com"
			theirs := "Their-Pass-1"
			body, _ := json.Marshal(config.SettingsInput{Settings: &next, Secrets: &config.SecretUpdates{EmailPassword: &theirs}})
			code, out = x.c.do("PUT", "/api/v1/settings", x.script, string(body))
		}
		if code != 200 {
			t.Fatalf("%s: %d %v", how, code, out)
		}
		if links := x.change(mail, login("beacon@example.com", "Mail-Pass-2")); len(links) != 0 {
			t.Errorf("%s: the item is still linked: %v", how, links)
		}
		if c, _ := x.s.Settings.Current(); c.Secrets.EmailPassword != "Their-Pass-1" {
			t.Errorf("%s: the item's password went to another server", how)
		}
	}
}

// TestLinkGoesWithItsMaker: whoever made the link has no account, no right to change the place, or their name is
// another's now. The place keeps the secret it had, which works, and the link says why.
func TestLinkGoesWithItsMaker(t *testing.T) {
	t.Parallel()
	for what, c := range map[string]struct {
		lose   func(x *linkedEnv) error
		reason string
	}{
		"is disabled": {func(x *linkedEnv) error {
			_, err := x.e.Store.UpdateAccount("carol", func(a *store.Account) error { a.Disabled = true; return nil })
			return err
		}, vault.LinkMaker},
		"may change it no more": {func(x *linkedEnv) error {
			_, err := x.e.Store.UpdateAccount("carol", func(a *store.Account) error { a.Role = "operator"; return nil })
			return err
		}, vault.LinkMakerPlace},
		"is somebody else": {func(x *linkedEnv) error {
			if _, _, err := x.e.Store.DeleteAccount("carol", func(store.Account, []string) []store.AuditEntry { return nil }); err != nil {
				return err
			}
			x.owner("carol")
			return nil
		}, vault.LinkMaker},
	} {
		t.Run(what, func(t *testing.T) {
			x := newLinkedEnv(t)
			in := newInbox(t)
			coll := x.must(200, x.alice, "GET", "vault/collections/"+x.ops, "")
			x.must(200, x.alice, "PATCH", "vault/collections/"+x.ops, fmt.Sprintf(`{"revision": %v, "members": [{"kind": "person", "name": "alice", "permission": "manage"}, {"kind": "person", "name": "carol", "permission": "edit"}]}`, coll["revision"]))
			token, mail := x.item("Gotify", apiSecret("first-gotify-token")), x.item("Mail", login("beacon@example.com", "Mail-Pass-1"))
			x.must(201, x.carol, "POST", "notification-channels", gotify(in.URL, fromItem("app_token", token)))
			x.must(200, x.carol, "PATCH", "settings/email", `{"settings": {"email": {"host": "smtp.example.com", "from": "beacon@example.com"}}`+fromItem("email_password", mail)+`}`)
			if err := c.lose(x); err != nil {
				t.Fatal(err)
			}
			a := x.change(token, apiSecret("second-gotify-token"))["phones/app_token"]
			b := x.change(mail, login("beacon@example.com", "Mail-Pass-2"))["email_password"]
			for _, l := range []map[string]any{a, b} {
				if l["state"] != "behind" || l["reason"] != c.reason || l["message"] == "" {
					t.Errorf("the link: %v", l)
				}
			}
			x.test("phones")
			if got := in.got(); !slices.Equal(got, []string{"first-gotify-token"}) {
				t.Errorf("the channel sends with %q", got)
			}
			if c, _ := x.s.Settings.Current(); c.Secrets.EmailPassword != "Mail-Pass-1" {
				t.Errorf("the settings have another password")
			}
			if l := linkOf(x.must(200, x.alice, "GET", "notification-channels/phones", ""), "app_token"); l["reason"] != c.reason {
				t.Errorf("the channel says %v", l)
			}
		})
	}
}

// TestLinkedSecretIsRefused: what a link is not made for, and that nothing is saved then.
func TestLinkedSecretIsRefused(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	token := x.item("Gotify", apiSecret("a-gotify-token"))
	own := x.must(201, x.alice, "POST", "vault/items", `{"name": "Mine", `+apiSecret("a-token-of-mine")+`}`)["id"].(string)
	asks := x.must(201, x.alice, "POST", "vault/items", `{"name": "Asks", "reprompt": true, "collection_ids": ["`+x.ops+`"], `+apiSecret("a-token-that-asks")+`}`)["id"].(string)
	_, before := x.s.Settings.Current()
	gotifyWith := func(more string) string { return gotify("https://push.example.com", more) }
	telegram := `{"name": "Ops", "type": "telegram", "settings": {"chat_id": "1", "actions": "on", "api_url": "https://telegram.example.com"}`
	for what, r := range map[string]struct {
		method, path, body string
		code               string
	}{
		"typed and linked":            {"POST", "notification-channels", gotifyWith(`, "secrets": {"app_token": "typed-token"}` + fromItem("app_token", token)), "bad_input"},
		"cleared and linked":          {"POST", "notification-channels", gotifyWith(`, "secrets": {"app_token": ""}` + fromItem("app_token", token)), "bad_input"},
		"a setting":                   {"POST", "notification-channels", gotifyWith(fromItem("server_url", token)), "bad_input"},
		"no item":                     {"POST", "notification-channels", gotifyWith(`, "vault_secrets": {"app_token": {}}`), "bad_input"},
		"an item there is not":        {"POST", "notification-channels", gotifyWith(fromItem("app_token", "none")), "vault.not_found"},
		"of a personal vault":         {"POST", "notification-channels", gotifyWith(fromItem("app_token", own)), "bad_input"},
		"that asks each time":         {"POST", "notification-channels", gotifyWith(fromItem("app_token", asks)), "bad_input"},
		"a field the item has not":    {"POST", "notification-channels", gotifyWith(`, "vault_secrets": {"app_token": {"vault_item": "` + token + `", "vault_fields": {"app_token": "none"}}}`), "bad_input"},
		"who presses the buttons":     {"POST", "notification-channels", telegram + fromItem("bot_token", token) + `}`, "bad_input"},
		"a test":                      {"POST", "notification-channels/test", gotifyWith(fromItem("app_token", token)), "bad_input"},
		"a setting typed and linked":  {"PATCH", "settings/vault", `{"secrets": {"hibp_api_key": "typed-key"}` + fromItem("hibp_api_key", token) + `}`, "bad_input"},
		"cleared and linked setting":  {"PATCH", "settings/vault", `{"secrets": {"hibp_api_key": null}` + fromItem("hibp_api_key", token) + `}`, "bad_input"},
		"another section's":           {"PATCH", "settings/vault", `{` + fromItem("email_password", token)[2:] + `}`, "settings.not_in_section"},
		"Beacon's own token":          {"PATCH", "settings/general", `{` + fromItem("rules_token", token)[2:] + `}`, "settings.not_in_section"},
		"who acts on alerts":          {"PATCH", "settings/alerting", `{` + fromItem("feishu_encrypt_key", token)[2:] + `}`, "bad_input"},
		"half a key":                  {"PATCH", "settings/ssh", `{` + fromItem("s3_access_key_id", token)[2:] + `}`, "bad_input"},
		"a rule there is not":         {"PATCH", "settings/alerting", `{` + fromItem("agent_secrets/none", token)[2:] + `}`, "bad_input"},
		"a value the settings refuse": {"PATCH", "settings/alerting", `{` + fromItemTo("bark_url", token, "Bark")[2:] + `}`, "settings.invalid"},
	} {
		if status, out := x.alice.do(r.method, "/api/v1/"+r.path, r.body); status < 400 || out["code"] != r.code || strings.Contains(fmt.Sprint(out), "a-gotify-token") {
			t.Errorf("%s: %d %v", what, status, out)
		}
	}
	if _, now := x.s.Settings.Current(); now != before || len(x.s.Channels.List()) != 0 {
		t.Errorf("a refused change was saved: version %d after %d, %d channels", now, before, len(x.s.Channels.List()))
	}
	if links, err := x.s.Vault.Links(x.principal("alice"), vault.LinkFilter{}); err != nil || len(links) != 0 {
		t.Errorf("a refused change left links: %v %v", links, err)
	}
}

func (x *linkedEnv) principal(name string) store.Principal {
	x.t.Helper()
	a, _ := x.e.Store.Account(name)
	session, _, err := x.e.Store.CreateAccountSession(a, time.Hour, store.SessionInfo{})
	p, ok := x.e.Store.AccountPrincipal(name)
	if err != nil || !ok {
		x.t.Fatal(name, err)
	}
	return p.InConsoleSession(session)
}

// TestUseIsNotEnoughToLink: whoever says where a value goes receives it, so an agent that may only use the item, and
// may change every channel and setting, links nothing.
func TestUseIsNotEnoughToLink(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	token := x.item("Gotify", apiSecret("a-gotify-token"))
	made, err := x.e.Bridge.CreateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: "helper", Owner: "alice", Preset: store.PresetCustom,
		Scopes: []string{"status:read", "config:write", "accounts:write", vault.UseScope}, TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	helper := made.Secret
	grant := func(mode string) {
		t.Helper()
		x.must(201, x.alice, "POST", "vault/grants", `{"agent": "helper", "item_id": "`+token+`", "mode": "`+mode+`", "until": "`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`"}`)
	}
	add := func() (int, map[string]any) {
		return x.c.do("POST", "/api/v1/notification-channels", helper, gotify("https://push.example.com", fromItem("app_token", token)))
	}
	grant(vault.ModeUse)
	if code, out := add(); code != 403 || out["code"] != "vault.use_only" {
		t.Errorf("a channel: %d %v", code, out)
	}
	if code, out := x.c.do("PATCH", "/api/v1/settings/alerting", helper, `{`+fromItemTo("pushover_token", token, "https://api.pushover.net")[2:]+`}`); code != 403 || out["code"] != "vault.use_only" {
		t.Errorf("a setting: %d %v", code, out)
	}
	if c, _ := x.s.Settings.Current(); len(x.s.Channels.List()) != 0 || c.Secrets.PushoverToken != "" {
		t.Error("it was saved all the same")
	}
	grant(vault.ModeRead)
	if code, out := add(); code != 201 || linkOf(out, "app_token")["created_by"] != "alice / helper" {
		t.Errorf("one that may read it: %d %v", code, out)
	}
	// a token of its own has no vault at all
	if code, out := x.c.do("POST", "/api/v1/notification-channels", x.script, strings.Replace(gotify("https://push.example.com", fromItem("app_token", token)), "phones", "more", 1)); code != 403 || out["code"] != "vault.denied" {
		t.Errorf("a token of its own: %d %v", code, out)
	}
}

// TestRehearsalLinksNothing: the check of a request for a person's value runs the route with the item's value, so that
// it says what is wrong, and leaves neither a link nor a record.
func TestRehearsalLinksNothing(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	token := x.item("Gotify", apiSecret("a-gotify-token"))
	p, _ := x.e.Store.Authenticate(x.root)
	for _, r := range []struct {
		method, path, body string
		want               int
	}{
		{"POST", "notification-channels", gotify("https://push.example.com", fromItem("app_token", token)), 201},
		{"PATCH", "settings/vault", `{` + fromItemTo("hibp_api_key", token, "https://haveibeenpwned.com")[2:] + `}`, 200},
		{"PATCH", "settings/alerting", `{` + fromItemTo("bark_url", token, "Bark")[2:] + `}`, 422},
		{"POST", "notification-channels", gotify("https://push.example.com", fromItem("app_token", "none")), 404},
	} {
		before := kept(t, x.e)
		a, err := x.s.Call(store.Rehearsal(t.Context()), Call{Method: r.method, Path: "/api/v1/" + r.path, Body: []byte(r.body), As: &p, Via: store.ViaInput})
		if err != nil || a.Status != r.want || strings.Contains(string(a.Body), "a-gotify-token") {
			t.Errorf("%s: %d %s %v", r.path, a.Status, a.Body, err)
		}
		if kept(t, x.e) != before {
			t.Errorf("a rehearsal of %s left something", r.path)
		}
	}
	if links, err := x.s.Vault.Links(p, vault.LinkFilter{}); err != nil || len(links) != 0 {
		t.Errorf("links: %v %v", links, err)
	}
}

// TestLinkedValueIsNowhereElse: through links, pushes that arrive and pushes that are refused, the value is in no
// answer, no record, no log line and no message.
func TestLinkedValueIsNowhereElse(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	written := journal(t, x.e)
	const first, second, broken = "https://api.day.app/First-Device-Key", "https://api.day.app/Second-Device-Key", "gopher-Third-Device-Key"
	bark := x.item("Bark", apiSecret(first))
	var answers []string
	say := func(out map[string]any) { b, _ := json.Marshal(out); answers = append(answers, string(b)) }
	say(x.must(201, x.alice, "POST", "notification-channels", `{"name": "Phone", "type": "bark"`+fromItem("device_url", bark)+`}`))
	say(x.must(200, x.alice, "PATCH", "settings/alerting", `{`+fromItemTo("bark_url", bark, "Bark")[2:]+`}`))
	x.change(bark, apiSecret(second))
	links := x.change(bark, apiSecret(broken)) // no address: neither place takes it
	for _, place := range []string{"phone/device_url", "bark_url"} {
		if l := links[place]; l["state"] != "behind" || l["reason"] != vault.LinkAddress && l["reason"] != vault.LinkRefused {
			t.Errorf("%s took what is no address: %v", place, l)
		}
		say(links[place])
	}
	say(x.must(200, x.alice, "GET", "notification-channels/phone", ""))
	say(x.must(200, x.alice, "GET", "settings/alerting", ""))
	code, out := x.alice.do("POST", "/api/v1/notification-channels", `{"name": "Another", "type": "bark"`+fromItem("device_url", bark)+`}`)
	if code != 400 {
		t.Errorf("a channel with it: %d %v", code, out)
	}
	say(out)
	if c, _ := x.s.Settings.Current(); c.Secrets.BarkURL != second {
		t.Error("the last value that was good is gone")
	}
	texts := written()
	texts["the answers"], texts["the log"], texts["the chat"] = strings.Join(answers, "\n"), x.log.String(), strings.Join(x.e.Bot.Texts, "\n")
	for _, value := range []string{"First-Device-Key", "Second-Device-Key", "Third-Device-Key"} {
		if found := whereSaid(value, texts); len(found) > 0 {
			t.Errorf("%s is in %v", value, found)
		}
	}
	// what is on record is who, which and where
	entries, err := x.e.Store.AuditWhere(events.Filter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var pushes []string
	for _, e := range entries {
		if e.Via == "vault" {
			pushes = append(pushes, e.Actor+" "+e.Action+" "+e.Target+": "+e.Detail)
		}
	}
	if !slices.Contains(pushes, "alice channel_change phone: bark: Phone: device_url from the vault") || !slices.Contains(pushes, "alice settings.update system: secrets(bark_url): from the vault") {
		t.Errorf("the record of the pushes: %q", pushes)
	}
}

// TestEndedLinkLeavesTheSecret: a link that is ended, or whose secret is typed, takes nothing out of service.
func TestEndedLinkLeavesTheSecret(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	in := newInbox(t)
	token, key := x.item("Gotify", apiSecret("first-gotify-token")), x.item("Breaches", apiSecret("first-breach-key"))
	made := x.must(201, x.alice, "POST", "notification-channels", gotify(in.URL, fromItem("app_token", token)))
	out := x.must(200, x.alice, "PATCH", "settings/vault", `{`+fromItemTo("hibp_api_key", key, "https://haveibeenpwned.com")[2:]+`}`)
	for _, l := range []map[string]any{linkOf(made, "app_token"), linkOf(out, "hibp_api_key")} {
		if err := x.s.Vault.EndLink(context.Background(), x.principal("alice"), "console", l["id"].(string)); err != nil {
			t.Fatal(err)
		}
	}
	if got := append(x.s.Channels.Linked("phones"), x.s.Settings.Linked()...); len(got) != 0 {
		t.Errorf("marks that are left: %v", got)
	}
	x.change(token, apiSecret("second-gotify-token"))
	x.change(key, apiSecret("second-breach-key"))
	x.test("phones")
	if c, _ := x.s.Settings.Current(); c.Secrets.HIBPAPIKey != "first-breach-key" || !slices.Equal(in.got(), []string{"first-gotify-token"}) {
		t.Errorf("after the end of the link: %q", in.got())
	}

	x.must(200, x.alice, "PATCH", "settings/vault", `{`+fromItemTo("hibp_api_key", key, "https://haveibeenpwned.com")[2:]+`}`)
	if out := x.must(200, x.alice, "PATCH", "settings/vault", `{"secrets": {"hibp_api_key": "a-typed-key"}}`); out["links"] != nil {
		t.Errorf("typed over a link: %v", out)
	}
	x.must(200, x.alice, "PUT", "notification-channels/phones", gotify(in.URL, fromItemTo("app_token", token, in.URL)))
	if code, out := x.alice.do("DELETE", "/api/v1/notification-channels/phones", ""); code >= 300 {
		t.Fatalf("removing it: %d %v", code, out)
	}
	if links := x.change(token, apiSecret("third-gotify-token")); len(links) != 0 {
		t.Errorf("a channel that is gone: %v", links)
	}
}

// TestLinkFromTheItem: a link made at the item, which has the vault ask the place who may change it, for one whose
// secret was typed; and who may, as the routes of the channels and of the settings have it.
func TestLinkFromTheItem(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	in := newInbox(t)
	token := x.item("Gotify", apiSecret("the-gotify-token"))
	x.must(201, x.alice, "POST", "notification-channels", gotify(in.URL, `, "secrets": {"app_token": "a-typed-token"}`))
	x.must(200, x.alice, "PATCH", "settings/general", `{"secrets": {"healthchecks_bridge_url": "https://hc-ping.example.com/a"}}`)
	ping := x.item("Ping", apiSecret("https://hc-ping.example.com/b"))
	for _, l := range []vault.LinkInput{{Item: token, Kind: "channel", Place: "phones/app_token", Destination: in.URL}, {Item: ping, Kind: "setting", Place: "healthchecks_bridge_url", Destination: "healthchecks.io"}} {
		if v, err := x.s.Vault.Link(t.Context(), x.principal("alice"), "console", l, nil); err != nil || v.State != "current" {
			t.Fatalf("%+v: %+v %v", l, v, err)
		}
	}
	x.test("phones")
	if c, _ := x.s.Settings.Current(); !slices.Equal(in.got(), []string{"the-gotify-token"}) || c.Secrets.HealthchecksBridgeURL != "https://hc-ping.example.com/b" {
		t.Errorf("the places have %q and another ping address", in.got())
	}

	who := func(token string) store.Principal { p, _ := x.e.Store.Authenticate(token); return p }
	agent := func(name string, scopes ...string) store.Principal {
		t.Helper()
		out, err := x.e.Bridge.CreateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: name, Owner: "alice", Preset: store.PresetCustom, Scopes: scopes, TTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		return who(out.Secret)
	}
	channel, settings := x.s.Channels.LinkPlace(), SettingPlace(x.s.Settings)
	for what, c := range map[string]struct {
		p                       store.Principal
		channel, alerting, mail error
	}{
		"an owner":                    {x.principal("alice"), nil, nil, nil},
		"who reads":                   {x.principal("bob"), vault.ErrDenied, vault.ErrNoPlace, vault.ErrNoPlace},
		"an agent of the monitoring":  {agent("monitoring", "status:read", "config:write", "accounts:write"), nil, nil, vault.ErrDenied},
		"one that changes monitors":   {agent("monitors", "status:read", "config:write"), nil, vault.ErrDenied, vault.ErrDenied},
		"one that sees machines":      {agent("machines", "machines:ssh"), vault.ErrNoPlace, vault.ErrNoPlace, vault.ErrNoPlace},
		"an agent of the owner role":  {who(x.root), nil, nil, nil},
		"a token of its own, as ever": {who(x.script), nil, nil, nil},
	} {
		if err := channel.MayChange(c.p, "phones/app_token"); !errors.Is(err, c.channel) {
			t.Errorf("%s, a channel: %v", what, err)
		}
		if err := settings.MayChange(c.p, "pushover_token"); !errors.Is(err, c.alerting) {
			t.Errorf("%s, what alerts are sent with: %v", what, err)
		}
		if err := settings.MayChange(c.p, "email_password"); !errors.Is(err, c.mail) {
			t.Errorf("%s, the mail server: %v", what, err)
		}
	}
	for _, id := range []string{"rules_token", "feishu_encrypt_key", "s3_access_key_id", "agent_secrets/none", "agent_secrets", ""} {
		if err := settings.MayChange(x.principal("alice"), id); !errors.Is(err, vault.ErrNoPlace) {
			t.Errorf("%q is a place: %v", id, err)
		}
	}
}
