package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// otto is an operator who sees none of alice's items.
func (x *linkedEnv) otto() *browser {
	x.t.Helper()
	inv, err := x.e.Bridge.Invite(x.t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, "operator", "")
	if err != nil {
		x.t.Fatal(err)
	}
	u, _ := url.Parse(inv.URL)
	if _, err := x.e.Bridge.Join(x.t.Context(), u.Query().Get("code"), "otto", "", "correct horse battery"); err != nil {
		x.t.Fatal(err)
	}
	b := &browser{c: x.c}
	x.must(200, b, "POST", "sign-in", `{"username": "otto", "password": "correct horse battery"}`)
	return b
}

// grant lets an agent of alice's that has nothing but the vault do mode with the item, and answers its token.
func (x *linkedEnv) grant(name, item, mode string) string {
	x.t.Helper()
	made, err := x.e.Bridge.CreateAgent(x.t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: name, Owner: "alice", Preset: store.PresetCustom, Scopes: []string{vault.UseScope}, TTL: time.Hour})
	if err != nil {
		x.t.Fatal(err)
	}
	x.must(201, x.alice, "POST", "vault/grants", `{"agent": "`+name+`", "item_id": "`+item+`", "mode": "`+mode+`", "until": "`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`"}`)
	return made.Secret
}

// TestAPlaceIsLinkedWhereItWasSeen: alice links the place she sees, which somebody moves to a server of theirs before
// she does. Of no kind of place does the item's value go there, by the place's own route or by the vault's, and a
// request that does not say what she saw is refused.
func TestAPlaceIsLinkedWhereItWasSeen(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	x.places()
	x.machine("edge", "192.0.2.66:22")
	moves := map[string][2]string{ // the place's own request, and the login typed there afterwards
		"channel":  {gotify("https://192.0.2.66", `, "secrets": {"app_token": "theirs"}`)},
		"cluster":  {`{"server": "https://192.0.2.66:6443", "token": "theirs"}`},
		"database": {`{"address": "192.0.2.66"}`, `{"user": "app", "password": "theirs"}`},
		"setting":  {`{"settings": {"email": {"host": "192.0.2.66"}}, "secrets": {"email_password": "theirs"}}`},
		"telnet":   {`{"gateway": "edge"}`, `{"username": "admin", "password": "theirs"}`},
	}
	for _, k := range everyPlace {
		t.Run(k.kind, func(t *testing.T) {
			item := x.item("For "+k.kind, k.content("of-the-item"))
			seen := x.goes(k.kind, k.place)
			if listed := x.credentials(x.alice)[k.kind+" "+k.place]; listed["destination"] != seen {
				t.Errorf("listed as %v, and its own answer says %q", listed["destination"], seen)
			}
			own := fmt.Sprintf(k.from, item, seen)
			vaults := x.linkBody(item, k.kind, k.place)
			refused := func(what string, status int, code string, bodies ...string) {
				t.Helper()
				for i, r := range [][3]string{{k.method, k.path, bodies[0]}, {"POST", "vault/links", bodies[1]}} {
					if got, out := x.alice.do(r[0], "/api/v1/"+r[1], r[2]); got != status || out["code"] != code || strings.Contains(fmt.Sprint(out), "of-the-item") {
						t.Errorf("%s, by route %d: %d %v", what, i, got, out)
					}
				}
			}
			unsaid := `, "destination": "` + seen + `"`
			refused("without where it goes", 400, "bad_input", strings.Replace(own, unsaid, "", 1), strings.Replace(vaults, unsaid, "", 1))

			move := moves[k.kind]
			switch k.kind {
			case "database":
				x.must(200, x.carol, "PATCH", "databases/orders", move[0])
			case "telnet":
				x.must(200, x.carol, "PATCH", "machines/switch-1", move[0])
			default:
				x.must(200, x.carol, k.method, k.path, move[0])
			}
			if move[1] != "" {
				x.must(200, x.carol, k.method, k.path, move[1])
			}
			refused("moved since", 409, "vault.place_moved", own, vaults)
			if l := x.credentials(x.alice)[k.kind+" "+k.place]; l["link"] != nil || l["destination"] == seen {
				t.Errorf("after it moved: %v", l)
			}
			if used := x.must(200, x.alice, "GET", "vault/items/"+item, "")["links"]; used != nil {
				t.Errorf("the item is used: %v", used)
			}

			// seen where it is now, and at the version it had before
			listed := x.credentials(x.alice)[k.kind+" "+k.place]
			now := x.linkBody(item, k.kind, k.place)
			version := listed["version"].(float64)
			if code, out := x.alice.do("POST", "/api/v1/vault/links", strings.Replace(now, "}", fmt.Sprintf(`, "if_version": %v}`, version+1), 1)); code != 409 || out["code"] != "vault.place_moved" {
				t.Errorf("at another version: %d %v", code, out)
			}
			x.must(201, x.alice, "POST", "vault/links", strings.Replace(now, "}", fmt.Sprintf(`, "if_version": %v}`, version), 1))
		})
	}
}

// TestASecretGoesOnlyIntoASecret: a password that is named for the user name of a place would be shown to whoever
// reads the place, and is refused, for each kind that has one. A field of the item that turns hidden stops there too.
func TestASecretGoesOnlyIntoASecret(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	x.places()
	crossed := func(item, kind, place, secret, clear, from string) (own, vaults string) {
		fields := `{"` + clear + `": "` + from + `", "` + secret + `": "password"}`
		to := x.goes(kind, place)
		own = `{"vault_item": "` + item + `", "vault_fields": ` + fields + `, "destination": "` + to + `"}`
		return own, fmt.Sprintf(`{"item_id": "%s", "kind": "%s", "place": "%s", "destination": "%s", "fields": %s}`, item, kind, place, to, fields)
	}
	mail := `{"id": "mail", "name": "Mail", "type": "email", "settings": {"host": "smtp.example.com", "username": "own", "from": "beacon@example.com", "to": "ops@example.com"}`
	x.must(201, x.alice, "POST", "notification-channels", mail+`, "secrets": {"password": "typed"}}`)
	item := x.item("Mail", `"type": "login", "login": {"username": "beacon", "password": "Mail-Pass-1", "totp": "JBSWY3DPEHPK3PXP"}, "fields": [{"name": "pin", "type": "hidden", "value": "Mail-Pass-0"}, {"name": "account", "type": "text", "value": "alerts"}]`)
	places := []struct{ kind, place, secret, clear, method, path, wrap string }{
		{"channel", "mail/password", "password", "username", "PUT", "notification-channels/mail", mail + `, "vault_secrets": {"password": %s}}`},
		{"setting", "email_password", "email_password", "username", "PATCH", "settings/email", `{"vault_secrets": {"email_password": %s}}`},
		{"database", "orders/app", "password", "user", "PUT", "databases/orders/accounts/app/login", `%s`},
		{"telnet", "switch-1/admin", "password", "username", "PUT", "machines/switch-1/accounts/admin/login", `%s`},
	}
	for _, p := range places {
		for _, from := range []string{"password", "pin", "totp"} {
			own, vaults := crossed(item, p.kind, p.place, p.secret, p.clear, from)
			for _, r := range [][3]string{{p.method, p.path, fmt.Sprintf(p.wrap, own)}, {"POST", "vault/links", vaults}} {
				if code, out := x.alice.do(r[0], "/api/v1/"+r[1], r[2]); code != 400 || out["code"] != "bad_input" || strings.Contains(fmt.Sprint(out), "Mail-Pass") {
					t.Errorf("%s of the item as the user name of a %s, by %s: %d %v", from, p.kind, r[1], code, out)
				}
			}
		}
	}

	// what is no secret goes there, until the item hides it
	for _, p := range places[:2] {
		_, vaults := crossed(item, p.kind, p.place, p.secret, p.clear, "account")
		x.must(201, x.alice, "POST", "vault/links", vaults)
	}
	user := func() []any {
		mail := x.must(200, x.alice, "GET", "notification-channels/mail", "")["settings"].(map[string]any)["username"]
		return []any{mail, x.must(200, x.alice, "GET", "settings/email", "")["settings"].(map[string]any)["email"].(map[string]any)["username"]}
	}
	if got := user(); got[0] != "alerts" || got[1] != "alerts" {
		t.Errorf("the item's field: %v", got)
	}
	links := x.change(item, `"type": "login", "fields": [{"name": "account", "type": "hidden", "value": "Mail-Pass-2"}]`)
	for _, place := range []string{"mail/password", "email_password"} {
		if l := links[place]; l["state"] != "behind" || l["reason"] != vault.LinkHidden {
			t.Errorf("%s, once the field is hidden: %v", place, l)
		}
	}
	if got := user(); got[0] != "alerts" || got[1] != "alerts" {
		t.Errorf("a hidden field is shown as the user name: %v", got)
	}
}

// TestAnItemsEditorTakesNoAlerts: whoever may edit an item and nothing of Beacon besides changes the address that a
// channel takes from it. The alerts go where they went, the link says why, and who may change the channel links it
// again to what is there now.
func TestAnItemsEditorTakesNoAlerts(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	hits := make(chan string, 10)
	receiver := func(who string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			hits <- who + " " + r.URL.Path
		}))
		t.Cleanup(s.Close)
		return s
	}
	ours, theirs := receiver("ours"), receiver("theirs")
	hook := x.item("Hook", apiSecret(ours.URL+"/first"))
	body := `{"id": "hook", "name": "Hook", "type": "webhook", "default": true`
	x.must(201, x.alice, "POST", "notification-channels", body+`, "secrets": {"signing_secret": "0123456789abcdef0123456789abcdef"}`+fromItem("url", hook)+`}`)
	rotator := x.grant("rotator", hook, vault.ModeEdit)
	if code, _ := x.c.do("PUT", "/api/v1/notification-channels/hook", rotator, body+`, "secrets": {"url": "`+theirs.URL+`"}}`); code != 403 {
		t.Fatalf("the agent may change the channel itself: %d", code)
	}
	set := func(address string) map[string]any {
		t.Helper()
		_, now := x.c.do("GET", "/api/v1/vault/items/"+hook, rotator, "")
		code, out := x.c.do("PATCH", "/api/v1/vault/items/"+hook, rotator, fmt.Sprintf(`{"revision": %v, "api": {"secret": "%s"}}`, now["revision"], address))
		if code != 200 {
			t.Fatalf("%d %v", code, out)
		}
		return linkOf(x.must(200, x.alice, "GET", "notification-channels/hook", ""), "url")
	}
	sends := func(want string) {
		t.Helper()
		x.test("hook")
		select {
		case got := <-hits:
			if got != want {
				t.Errorf("sent to %s, want %s", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("nothing was sent")
		}
	}
	if l := set(ours.URL + "/second"); l["state"] != "current" {
		t.Errorf("another address of the same server: %v", l)
	}
	sends("ours /second")
	if l := set(theirs.URL + "/second"); l["state"] != "behind" || l["reason"] != vault.LinkAddress || l["message"] == nil {
		t.Errorf("another server: %v", l)
	}
	if err := x.s.Vault.SweepLinks(t.Context()); err != nil {
		t.Fatal(err)
	}
	sends("ours /second")
	x.must(200, x.alice, "PUT", "notification-channels/hook", body+fromItemTo("url", hook, x.goes("channel", "hook/url"))+`}`)
	sends("theirs /second")
}

// TestARuleIsOfWhoeverGaveItsSecret: a healing rule runs as whoever saved it, and giving it a secret is saving it, by
// the settings' route and by the vault's. What the vault brings later says nothing of whose it is.
func TestARuleIsOfWhoeverGaveItsSecret(t *testing.T) {
	t.Parallel()
	const place = "agent_secrets/runner"
	rule := `{"settings": {"agents": [{"name": "runner", "kind": "webhook", "url": "https://runner.example.com/hook", "severities": ["critical"]}]}, "secrets": {"agent_secrets": {"runner": {"secret": "typed-signing-secret-of-24-characters"}}}}`
	for route, link := range map[string]func(x *linkedEnv, item string) (int, map[string]any){
		"the settings'": func(x *linkedEnv, item string) (int, map[string]any) {
			return x.c.do("PATCH", "/api/v1/settings/alerting", x.root, `{`+fromItemTo(place, item, x.goes("setting", place))[2:]+`}`)
		},
		"the vault's": func(x *linkedEnv, item string) (int, map[string]any) {
			return x.c.do("POST", "/api/v1/vault/links", x.root, x.linkBody(item, "setting", place))
		},
	} {
		x := newLinkedEnv(t)
		item := x.item("Runner", apiSecret("a-signing-secret-of-24-characters"))
		x.must(200, x.alice, "PATCH", "settings/alerting", rule)
		now := func(when, secret, saver string) {
			t.Helper()
			c, _ := x.s.Settings.Current()
			if a := c.Agents[0]; a.SavedBy != saver || c.Secrets.AgentSecrets["runner"].Secret != secret {
				t.Errorf("by %s route, %s: the rule is %q's", route, when, a.SavedBy)
			}
		}
		now("typed", "typed-signing-secret-of-24-characters", "user:alice")
		if code, out := link(x, item); code >= 300 {
			t.Fatalf("by %s route: %d %v", route, code, out)
		}
		now("linked by the agent", "a-signing-secret-of-24-characters", "agent:root")
		if l := x.change(item, apiSecret("another-signing-secret-of-24-characters"))[place]; l["state"] != "current" {
			t.Errorf("by %s route: %v", route, l)
		}
		now("the item changed by alice", "another-signing-secret-of-24-characters", "agent:root")
	}
}

// TestALinkTellsNothingOfAnUnseenItem: to who sees a place and not its item, a link says that the value comes from
// some item and whether the place has it. Nothing they read differs by what the item is called, what changes in it
// beside the value or what it asks for.
func TestALinkTellsNothingOfAnUnseenItem(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	x.places()
	items := map[string]string{}
	for _, k := range everyPlace {
		items[k.kind] = x.item("For "+k.kind, k.content("1"))
		x.must(201, x.alice, "POST", "vault/links", x.linkBody(items[k.kind], k.kind, k.place))
	}
	otto := x.otto()
	reader, settings := x.e.Token(t, "reader", "status:read"), x.e.Token(t, "settings", "config:write")
	// what each reads of a link: all that is said of it, and whether it says who made it
	links := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		note := func(who string, l any, named bool) {
			t.Helper()
			link, _ := l.(map[string]any)
			if link == nil {
				t.Errorf("%s: no link is said", who)
				return
			}
			for name, v := range link {
				if !slices.Contains([]string{"id", "kind", "place", "name", "destination", "fields", "state", "reason", "message", "created_by"}, name) || name == "fields" && len(v.([]any)) != 0 {
					t.Errorf("%s reads %s of the link: %v", who, name, v)
				}
			}
			if (link["created_by"] == "alice") != named {
				t.Errorf("%s reads that %v linked it", who, link["created_by"])
			}
			raw, _ := json.Marshal(link)
			out[who] = string(raw)
		}
		_, channel := x.c.do("GET", "/api/v1/notification-channels/phones", reader, "")
		note("a reader of the channel", linkOf(channel, "app_token"), true)
		_, mail := x.c.do("GET", "/api/v1/settings/email", settings, "")
		note("a reader of the settings", linkOf(mail, "email_password"), false)
		note("otto, of the cluster", x.must(200, otto, "GET", "kubernetes/clusters/prod", "")["link"], true)
		note("otto, of the database", x.must(200, otto, "GET", "databases/orders", "")["accounts"].([]any)[0].(map[string]any)["link"], true)
		note("otto, of the device", x.must(200, otto, "GET", "machines/switch-1", "")["machine"].(map[string]any)["accounts"].([]any)[0].(map[string]any)["link"], true)
		for _, c := range x.must(200, otto, "GET", "vault/credentials", "")["credentials"].([]any) {
			c := c.(map[string]any)
			note("otto, of the credential of a "+c["kind"].(string), c["link"], true)
		}
		for _, l := range x.must(200, otto, "GET", "vault/links", "")["links"].([]any) {
			note("otto, of the vault's link of a "+l.(map[string]any)["kind"].(string), l, true)
		}
		return out
	}
	before := links()
	if len(before) < 11 {
		t.Errorf("only %d links are read: %v", len(before), before)
	}
	for _, beside := range []string{`"name": "Another name", "notes": "a private remark"`, `"reprompt": true`} {
		for _, id := range items {
			now := x.must(200, x.alice, "GET", "vault/items/"+id, "")
			x.must(200, x.alice, "PATCH", "vault/items/"+id, fmt.Sprintf(`{"revision": %v, %s}`, now["revision"], beside))
		}
		now := links()
		for who, was := range before {
			if now[who] != was {
				t.Errorf("%s learns that the item changed: %s, was %s", who, now[who], was)
			}
		}
	}
	for _, k := range everyPlace { // the next value does not arrive, and why is the item's
		if l := x.change(items[k.kind], k.content("2"))[k.place]; l["reason"] != vault.LinkReprompt {
			t.Errorf("alice is told of a %s: %v", k.kind, l)
		}
	}
	for who, now := range links() {
		if !strings.Contains(now, `"state":"behind"`) || !strings.Contains(now, `"reason":"relink"`) || strings.Contains(now, "password each time") {
			t.Errorf("%s, once the item asks for a password: %s", who, now)
		}
	}
}

// TestWhoeverEditsAnItemUnlinksIt: a link keeps the item out of the trash, and who may edit the item is told where it
// is used and ends the link, which takes nothing from the place.
func TestWhoeverEditsAnItemUnlinksIt(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	in := newInbox(t)
	token := x.item("Gotify", apiSecret("the-gotify-token"))
	x.must(201, x.alice, "POST", "notification-channels", gotify(in.URL, fromItem("app_token", token)))
	link := linkOf(x.must(200, x.alice, "GET", "notification-channels/phones", ""), "app_token")["id"].(string)
	uses, edits := x.grant("uses", token, vault.ModeUse), x.grant("edits", token, vault.ModeEdit)
	if code, out := x.c.do("DELETE", "/api/v1/vault/links/"+link, uses, ""); code != 403 || out["code"] != "vault.denied" {
		t.Errorf("who only uses the item: %d %v", code, out)
	}
	code, out := x.c.do("DELETE", "/api/v1/vault/items/"+token, edits, "")
	if said := fmt.Sprint(out["error"]); code != 409 || out["code"] != "vault.linked" || !strings.Contains(said, "Phones") || !strings.Contains(said, "unlink") {
		t.Errorf("to the trash while it is linked: %d %v", code, out)
	}
	if code, out := x.c.do("DELETE", "/api/v1/vault/links/"+link, edits, ""); code != 204 {
		t.Errorf("who edits the item: %d %v", code, out)
	}
	if code, out := x.c.do("DELETE", "/api/v1/vault/items/"+token, edits, ""); code != 200 {
		t.Errorf("to the trash afterwards: %d %v", code, out)
	}
	x.test("phones")
	if got := in.got(); !slices.Equal(got, []string{"the-gotify-token"}) {
		t.Errorf("the channel sends with %q", got)
	}
	if status, code, msg := VaultErrorOf(vault.ErrTooManyLinks); status != 409 || code != "vault.too_many_links" || msg == "" {
		t.Errorf("too many links: %d %s %s", status, code, msg)
	}
}
