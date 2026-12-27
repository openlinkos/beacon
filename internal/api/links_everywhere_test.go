package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/vault"
)

// everyKind is a credential of each kind of place: the request that keeps a typed one there, and the content of an item
// that gives it another, for a version of it.
type everyKind struct {
	kind, place, name string
	method, path      string
	typed             string // the body with a typed value
	from              string // and with an item's: %s for its ID, and for where alice sees that the place sends
	content           func(version string) string
}

var everyPlace = []everyKind{
	{"channel", "phones/app_token", "Phones", "PUT", "notification-channels/phones", gotify("https://push.example.com", `, "secrets": {"app_token": "typed-token"}`),
		gotify("https://push.example.com", fromItemTo("app_token", "%s", "%s")), func(v string) string { return apiSecret("push-token-" + v) }},
	{"cluster", "prod", "prod", "PATCH", "kubernetes/clusters/prod", `{"token": "typed-token"}`, `{"vault_item": "%s", "destination": "%s"}`, func(v string) string { return apiSecret("sa-token-" + v) }},
	{"database", "orders/app", "orders / app", "PUT", "databases/orders/accounts/app/login", `{"user": "app", "password": "typed-password"}`, `{"vault_item": "%s", "destination": "%s"}`,
		func(v string) string { return login("app", "db-password-"+v) }},
	{"setting", "email_password", "Mail server password", "PATCH", "settings/email",
		`{"settings": {"email": {"host": "smtp.example.com", "username": "beacon", "from": "beacon@example.com"}}, "secrets": {"email_password": "typed-password"}}`,
		`{"vault_secrets": {"email_password": {"vault_item": "%s", "destination": "%s"}}}`, func(v string) string { return login("beacon", "mail-password-"+v) }},
	{"telnet", "switch-1/admin", "switch-1 / admin", "PUT", "machines/switch-1/accounts/admin/login", `{"username": "admin", "password": "typed-password"}`, `{"vault_item": "%s", "destination": "%s"}`,
		func(v string) string { return login("admin", "device-password-"+v) }},
}

func (x *linkedEnv) places() {
	x.t.Helper()
	x.must(201, x.alice, "POST", "notification-channels", everyPlace[0].typed)
	x.must(201, x.alice, "POST", "kubernetes/clusters", `{"name": "prod", "server": "https://192.0.2.7:6443", "token": "typed-token"}`)
	x.must(201, x.alice, "POST", "databases", `{"name": "orders", "engine": "postgres", "address": "db.example.com", "accounts": [{"name": "app"}]}`)
	x.must(201, x.alice, "POST", "machines", `{"name": "switch-1", "address": "192.0.2.20", "protocol": "telnet", "accounts": [{"name": "admin"}]}`)
	for _, k := range everyPlace[1:] {
		x.must(200, x.alice, k.method, k.path, k.typed)
	}
}

// credentials are what the vault lists of the places b may change, by kind and place.
func (x *linkedEnv) credentials(b *browser) map[string]map[string]any {
	x.t.Helper()
	out := map[string]map[string]any{}
	for _, c := range x.must(200, b, "GET", "vault/credentials", "")["credentials"].([]any) {
		c := c.(map[string]any)
		out[c["kind"].(string)+" "+c["place"].(string)] = c
	}
	return out
}

// TestEveryKindOfPlace: whatever kind of place a credential is at, the vault lists it, typed or linked, an item says
// where it is used and what became of its last change there, stays out of the trash while it is, and the sweep brings
// up to date what a change did not reach.
func TestEveryKindOfPlace(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	x.places()
	listed := x.credentials(x.alice)
	if len(listed) != len(everyPlace) {
		t.Errorf("%d credentials are listed: %v", len(listed), listed)
	}
	for _, k := range everyPlace {
		if c := listed[k.kind+" "+k.place]; c["name"] != k.name || c["link"] != nil || c["set_by"] != "alice" || c["set_at"] == nil || c["destination"] == nil {
			t.Errorf("a typed %s: %v", k.kind, c)
		}
	}
	if got := x.credentials(x.carol); len(got) != len(everyPlace) {
		t.Errorf("another owner sees %d", len(got))
	}

	items := map[string]string{}
	for i, k := range everyPlace {
		items[k.kind] = x.item("For "+k.kind, k.content("1"))
		if i%2 == 0 { // from the vault's own route, and from the place's
			x.must(201, x.carol, "POST", "vault/links", x.linkBody(items[k.kind], k.kind, k.place))
		} else {
			x.must(200, x.carol, k.method, k.path, fmt.Sprintf(k.from, items[k.kind], x.goes(k.kind, k.place)))
		}
	}
	linked := func(when, state, reason string) {
		t.Helper()
		listed := x.credentials(x.alice)
		for _, k := range everyPlace {
			l, _ := listed[k.kind+" "+k.place]["link"].(map[string]any)
			of, _ := x.must(200, x.alice, "GET", "vault/items/"+items[k.kind], "")["links"].([]any)
			if l["item_name"] != "For "+k.kind || l["state"] != state || reason != "" && l["reason"] != reason || len(of) != 1 || of[0].(map[string]any)["place"] != k.place || of[0].(map[string]any)["state"] != state {
				t.Errorf("%s, a %s: listed %v, at the item %v", when, k.kind, l, of)
			}
		}
	}
	linked("linked", "current", "")

	for _, k := range everyPlace {
		now := x.change(items[k.kind], k.content("2"))[k.place]
		if item := x.must(200, x.alice, "GET", "vault/items/"+items[k.kind], ""); now["state"] != "current" || now["revision"] != item["revision"] || now["name"] != k.name {
			t.Errorf("whoever changed the item of a %s is told %v", k.kind, now)
		}
		if code, out := x.alice.do("DELETE", "/api/v1/vault/items/"+items[k.kind], ""); code != 409 || out["code"] != "vault.linked" || !strings.Contains(out["error"].(string), k.name) {
			t.Errorf("the item of a %s goes to the trash: %d %v", k.kind, code, out)
		}
	}
	linked("changed", "current", "")

	// carol, who linked them, is away while alice changes the items, and comes back: nobody changes them again
	x.must(200, x.alice, "PATCH", "users/carol", `{"disabled": true}`)
	for _, k := range everyPlace {
		if now := x.change(items[k.kind], k.content("3"))[k.place]; now["state"] != "behind" || now["reason"] != "maker" {
			t.Errorf("without whoever linked it, a %s: %v", k.kind, now)
		}
	}
	linked("without whoever linked them", "behind", "maker")
	x.must(200, x.alice, "PATCH", "users/carol", `{"disabled": false}`)
	if err := x.s.Vault.SweepLinks(t.Context()); err != nil {
		t.Fatal(err)
	}
	linked("swept", "current", "")

	for _, k := range everyPlace {
		for _, l := range x.must(200, x.alice, "GET", "vault/links?kind="+k.kind, "")["links"].([]any) {
			x.must(204, x.alice, "DELETE", "vault/links/"+l.(map[string]any)["id"].(string), "")
		}
		if c := x.credentials(x.alice)[k.kind+" "+k.place]; c == nil || c["link"] != nil {
			t.Errorf("an unlinked %s: %v", k.kind, c)
		}
		x.must(200, x.alice, "DELETE", "vault/items/"+items[k.kind], "")
	}
	for _, said := range []string{x.log.String(), fmt.Sprint(x.must(200, x.alice, "GET", "audit?limit=1000", ""))} {
		for _, secret := range []string{"push-token-", "sa-token-", "db-password-", "mail-password-", "device-password-"} {
			if strings.Contains(said, secret) {
				t.Errorf("a value of the items is in a record: %s", secret)
			}
		}
	}
}

// TestAskingForAnItem: an agent asks nobody for the item itself, as if it were a secret, wherever one is taken. Asking
// for another value beside one links nothing until a person fills it in, and then what the agent may link.
func TestAskingForAnItem(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	x.places()
	asking := []struct{ method, path, body string }{
		{"POST", "notification-channels", strings.Replace(gotify("https://push.example.com", `, "vault_secrets": {"app_token": {"vault_item": {"$input": "v"}}}`), `"phones"`, `"more"`, 1)},
		{"POST", "kubernetes/clusters", `{"name": "next", "server": "https://192.0.2.8:6443", "vault_item": {"$input": "v"}}`},
	}
	for _, k := range everyPlace {
		asking = append(asking, struct{ method, path, body string }{k.method, k.path, strings.Replace(k.from, `"%s"`, `{"$input": "v"}`, 1)})
	}
	for _, a := range asking {
		code, out := x.c.do("POST", "/api/v1/inputs", x.root, asked(a.method, "/api/v1/"+a.path, a.body))
		if code != 400 || out["code"] != "input.not_secret_field" || !strings.Contains(fmt.Sprint(out["error"]), "vault_item") {
			t.Errorf("%s %s takes an item for a secret: %d %v", a.method, a.path, code, out)
		}
	}

	item := x.item("Slack bot", apiSecret("xoxb-a-bot-token-of-the-item"))
	id := x.ask("POST", "notification-channels", `{"name": "Ops", "id": "ops", "type": "slack", "settings": {"channel_id": "C0123456789", "actions": "on"},
		"vault_secrets": {"bot_token": {"vault_item": "`+item+`"}}, "secrets": {"app_token": {"$input": "v"}}}`)
	root, _ := x.e.Store.Authenticate(x.root)
	links := func() []vault.LinkView {
		t.Helper()
		out, err := x.s.Vault.Links(root, vault.LinkFilter{})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if _, ok := x.e.Store.Channel("ops"); ok || len(links()) != 0 {
		t.Error("asking has made a channel or a link")
	}
	if code, out := x.alice.fill(id, "v", "xapp-1-typed-by-alice"); code != 200 || out["status"] != 201.0 {
		t.Fatalf("filling it in: %d %v", code, out)
	}
	if got := links(); len(got) != 1 || got[0].Place != "ops/bot_token" || got[0].CreatedBy != "alice / root" || got[0].State != "current" {
		t.Errorf("the link: %+v", got)
	}
	c, _ := x.e.Store.Channel("ops")
	if !slices.Equal(c.SecretFields, []string{"app_token", "bot_token"}) {
		t.Errorf("the channel's secrets: %v", c.SecretFields)
	}
}

// TestAnAgentLinksALogin: an owner's agent with the role Owner does all of it without seeing the password, which a
// person fills in twice: it keeps the item, links a database to it, has it changed, and reads what became of it.
func TestAnAgentLinksALogin(t *testing.T) {
	t.Parallel()
	x := newLinkedEnv(t)
	do := func(want int, method, path, body string) map[string]any {
		t.Helper()
		code, out := x.c.do(method, "/api/v1/"+path, x.root, body)
		if code != want || strings.Contains(fmt.Sprint(out), "typed-by-alice") {
			t.Fatalf("%s %s: %d %v", method, path, code, out)
		}
		return out
	}
	coll := do(201, "POST", "vault/collections", `{"name": "Databases"}`)["id"].(string)
	do(201, "POST", "databases", `{"name": "shop", "engine": "postgres", "address": "db.example.com", "accounts": [{"name": "app"}]}`)
	made := x.ask("POST", "vault/items", `{"type": "login", "name": "Shop database", "collection_ids": ["`+coll+`"], "login": {"username": "app", "password": {"$input": "v"}}}`)
	if code, out := x.alice.fill(made, "v", "typed-by-alice-1"); code != 200 || out["status"] != 201.0 {
		t.Fatalf("the item: %d %v", code, out)
	}
	items := do(200, "GET", "vault/items?q=Shop", "")["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("the agent finds %d items", len(items))
	}
	item := items[0].(map[string]any)["id"].(string)
	out := do(200, "PUT", "databases/shop/accounts/app/login", `{"vault_item": "`+item+`", "destination": "db.example.com:5432"}`)
	if a := out["accounts"].([]any)[0].(map[string]any); a["login_set"] != true || a["link"].(map[string]any)["item_id"] != item {
		t.Errorf("the database: %v", a)
	}
	changed := x.ask("PATCH", "vault/items/"+item, `{"login": {"password": {"$input": "v"}}}`)
	if code, out := x.alice.fill(changed, "v", "typed-by-alice-2"); code != 200 || out["status"] != 200.0 {
		t.Fatalf("the change: %d %v", code, out)
	}
	now := do(200, "GET", "vault/items/"+item, "")
	links := do(200, "GET", "vault/links?item="+item, "")["links"].([]any)
	if l := links[0].(map[string]any); len(links) != 1 || l["state"] != "current" || l["revision"] != now["revision"] || l["place"] != "shop/app" {
		t.Errorf("the link: %v, of revision %v", links, now["revision"])
	}
	list := do(200, "GET", "vault/credentials", "")["credentials"].([]any)
	if c := list[0].(map[string]any); len(list) != 1 || c["link"].(map[string]any)["item_name"] != "Shop database" {
		t.Errorf("the credentials: %v", list)
	}
}
