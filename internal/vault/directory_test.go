package vault

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/atrest"
)

// shown shows agent the directory, or no longer.
func (e *env) shown(agent string, on bool) {
	e.t.Helper()
	if _, err := e.db.UpdateAgent(agent, func(a *store.Agent) error { a.Directory = on; return nil }); err != nil {
		e.t.Fatal(err)
	}
}

// names are those of the directory p reads with f.
func (e *env) names(p store.Principal, f Filter) []string {
	e.t.Helper()
	list, err := e.v.Directory(p, f)
	if err != nil {
		e.t.Fatal(err)
	}
	out := []string{}
	for _, it := range list {
		out = append(out, it.Name)
	}
	return out
}

// TestDirectoryTellsNoSecret: the directory names an item, its sites and its collections. Nothing else an item holds
// is in it or found by a search of it: no secret, and no username, note, field, attachment's name, path or query. What
// it has are these five fields, so that a field an item gets later is not in it by itself.
func TestDirectoryTellsNoSecret(t *testing.T) {
	e := newEnv(t)
	ops := e.collection("Ops")
	e.shown("duty-agent", true)
	hidden := []string{}
	h := func(v string) *string { hidden = append(hidden, v); return &v }
	uri := func(v string) string { hidden = append(hidden, v); return v }

	login, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeLogin, Name: s("Shop admin"), CollectionIDs: &[]string{ops.ID}, Content: Content{
		Login: &Login{Username: h("quokka@mail.example"), Password: h("Old-Horse-Battery-1"), TOTP: h("JBSWY3DPEHPK3PXP"), URIs: []URI{
			{URI: "https://" + uri("wombat") + ":" + uri("Userinfo-Secret-2") + "@shop.example.com:8443/" + uri("hooks-Path-Token-3") + "?key=" + uri("Query-Token-4") + "#" + uri("Fragment-5")},
			{URI: "shop.example.net/" + uri("bare-path-6")},
			{URI: "https://" + uri("regex-host-7") + `.example.com/.*`, Match: "regex"},
			{URI: "https://exact.example.com/" + uri("exact-path-8"), Match: "exact"}}},
		Notes:  h("Remember-Note-9"),
		Fields: []Field{{Name: *h("Field-Name-10"), Type: FieldHidden, Value: h("Field-Hidden-11")}, {Name: *h("Field-Name-12"), Type: FieldText, Value: h("Field-Text-13")}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.SetPassword(e.ctx, e.alice, "console", login.ID, *h("New-Horse-Battery-14"), 0); err != nil {
		t.Fatal(err)
	}
	e.attach(e.alice, login.ID, *h("attached-15.txt"), []byte(*h("Attached-Content-16")))
	for name, c := range map[string]Content{
		TypeCard:     {Card: &Card{CardholderName: h("Holder-17"), Brand: h("Brand-18"), Number: h("4111111111111111"), Code: h("90210")}},
		TypeIdentity: {Identity: &Identity{FirstName: h("First-19"), Email: h("identity-20@mail.example"), Phone: h("+15550100200")}},
		TypeNote:     {Notes: h("Whole-Note-21")},
		TypeAPI:      {API: &API{Endpoint: s("https://api.example.com/" + uri("endpoint-path-22")), HeaderName: h("X-Header-23"), Secret: h("Api-Secret-24")}},
	} {
		if _, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: name, Name: s("A " + name), Content: c}); err != nil {
			t.Fatal(name, err)
		}
	}
	key, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeSSHKey, Name: s("A key"), GenerateKey: true})
	if err != nil {
		t.Fatal(err)
	}
	hidden = append(hidden, key.Summary.Fingerprint, "PRIVATE KEY")

	before := len(e.db.AuditLog(200))
	list, err := e.v.Directory(e.agent, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(e.db.AuditLog(200)); n != before {
		t.Errorf("reading names is recorded as a list of items is, not at all: %d entries more", n-before)
	}
	raw, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range hidden {
		if v == "" || atrest.Holds(raw, v) || strings.Contains(strings.ToLower(string(raw)), strings.ToLower(v)) {
			t.Errorf("the directory tells %q: %s", v, raw)
		}
		if got := e.names(e.agent, Filter{Search: v}); len(got) != 0 {
			t.Errorf("a search for %q finds %v, and so tells it", v, got)
		}
	}
	if want := []string{"A api", "A card", "A identity", "A key", "A note", "Shop admin"}; !slices.Equal(e.names(e.agent, Filter{}), want) {
		t.Fatalf("the directory: %s", raw)
	}
	if got, want := list[5], (DirectoryEntry{ID: login.ID, Type: TypeLogin, Name: "Shop admin", Addresses: []string{"https://shop.example.com:8443", "shop.example.net", "https://exact.example.com"},
		Collections: []string{"Ops"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("an entry: %+v, not %+v", got, want)
	}
	if got := list[0].Addresses; !slices.Equal(got, []string{"https://api.example.com"}) || list[0].Collections != nil {
		t.Errorf("an API credential in her own vault: %+v", list[0])
	}
	var fields []string
	for f := range reflect.TypeFor[DirectoryEntry]().Fields() {
		fields = append(fields, f.Name)
	}
	if !slices.Equal(fields, []string{"ID", "Type", "Name", "Addresses", "Collections"}) {
		t.Errorf("the directory shows %v: is a new field something that may be told of what was not given?", fields)
	}

	// nothing in it opens anything
	for what, err := range map[string]error{
		"get":    second(e.v.Get(e.agent, login.ID)),
		"reveal": second(e.v.Reveal(e.ctx, e.agent, "api", login.ID, RevealInput{Reason: "look"})),
		"use":    second(e.v.Use(e.ctx, e.agent, "api", login.ID, UseInput{Path: "/"})),
		"lend":   e.v.MayLend(e.agent, []SecretField{{Item: login.ID}}),
		"totp":   second(e.v.ItemTOTP(e.ctx, e.agent, "api", login.ID, "")),
		"clone":  second(e.v.Clone(e.ctx, e.agent, "api", login.ID, CloneInput{})),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s of an item in the directory: %v", what, err)
		}
	}
}

func second[T any](_ T, err error) error { return err }

// TestDirectorySearch: by text in a name, a site or a collection's name, by type, and for a page's address as the
// directory shows an item's sites; and by nothing else.
func TestDirectorySearch(t *testing.T) {
	e := newEnv(t)
	e.shown("duty-agent", true)
	ops := e.collection("Payments")
	add := func(name string, u ...URI) {
		if _, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeLogin, Name: s(name), Content: Content{Login: &Login{Password: s("Some-Password-1"), URIs: u}}}); err != nil {
			t.Fatal(err)
		}
	}
	add("Grafana", URI{URI: "https://grafana.example.com/login"})
	add("Exact", URI{URI: "https://exact.example.org/a/b", Match: "exact"})
	add("Never", URI{URI: "https://never.example.org", Match: "never"})
	add("Regex", URI{URI: `https://regex.example.org/`, Match: "regex"})
	e.login(e.alice, "Database", ops.ID)
	if _, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeNote, Name: s("Runbook"), Content: Content{Notes: s("x")}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		f    Filter
		want []string
	}{
		{Filter{Search: "GRAF"}, []string{"Grafana"}},
		{Filter{Search: "db.example"}, []string{"Database"}},
		{Filter{Search: "payments"}, []string{"Database"}},
		{Filter{Search: "login"}, []string{}}, // a path
		{Filter{Type: TypeNote}, []string{"Runbook"}},
		{Filter{Type: TypeNote, Search: "graf"}, []string{}},
		{Filter{URI: "https://www.example.com/anything"}, []string{"Database", "Grafana"}}, // the same base domain
		{Filter{URI: "https://www.example.com", Search: "data"}, []string{"Database"}},
		{Filter{URI: "https://exact.example.org/other"}, []string{"Exact"}}, // its path is neither shown nor told by a search
		{Filter{URI: "https://never.example.org"}, []string{}},
		{Filter{URI: "https://regex.example.org/"}, []string{}},
		{Filter{URI: "https://example.net"}, []string{}},
	} {
		if got := e.names(e.agent, c.f); !slices.Equal(got, c.want) {
			t.Errorf("%+v: %v, not %v", c.f, got, c.want)
		}
	}
	for _, f := range []Filter{{Folder: "none"}, {Collection: "personal"}, {Nested: true}, {Favourite: true}, {Archived: true}, {Trash: true}, {RPID: "example.com"}, {URI: "a\nb"}} {
		if _, err := e.v.Directory(e.agent, f); !errors.Is(err, ErrInput) {
			t.Errorf("%+v: %v", f, err)
		}
	}
}

// TestDirectoryIsWhatItsPersonSees: an agent is shown what its own person sees in their lists now, less what it holds
// already: nobody else's own vault, no collection its person is not in or has left, nothing in the trash or their
// archive, nothing opened by emergency access; and nothing at all until its person shows it, or once they do not.
func TestDirectoryIsWhatItsPersonSees(t *testing.T) {
	e := newEnv(t)
	helper := e.bot("helper", "carol", "readonly")
	team, others := e.collection("Team", Member{Kind: MemberPerson, Name: "carol", Permission: PermViewWithoutSecrets}), e.collection("Others")
	shared := e.login(e.alice, "Shared", team.ID, others.ID)
	e.login(e.alice, "Elsewhere", others.ID)
	e.login(e.alice, "Alice's own")
	e.login(e.bob, "Bob's bank")
	mine := e.login(e.carol, "Carol's mail")
	archived, trashed := e.login(e.carol, "Old mail"), e.login(e.carol, "Gone mail")
	if _, err := e.v.UpdateItem(e.ctx, e.carol, "console", archived.ID, ItemInput{Archived: b(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.Trash(e.ctx, e.carol, "console", trashed.ID); err != nil {
		t.Fatal(err)
	}

	// off: as if there were none, for an agent there was before too, and an item is not there whether it is or not
	_, err := e.v.Directory(helper, Filter{})
	var off Refusal
	if !errors.As(err, &off) || !errors.Is(err, ErrDirectoryOff) || !strings.Contains(off.Text, "carol") || !strings.Contains(off.Text, "request_access") {
		t.Fatalf("not shown: %v", err)
	}
	notThere := func(id string) string { return second(e.v.Get(helper, id)).Error() }
	if a, b := notThere(mine.ID), notThere(mine.ID+"x"); a != b || !strings.Contains(a, "with directory for the names of what carol has") {
		t.Errorf("an item it was not given: %q, and none: %q", a, b)
	}
	if id, err := e.v.AskedItem(helper, "Nothing"); err != nil || id != "Nothing" {
		t.Errorf("asking for an item is told nothing: %q %v", id, err)
	}
	if name := e.v.AskedName(helper, GrantInput{ItemID: mine.ID}); name != "" {
		t.Errorf("it is told the name %q", name)
	}
	_, err = e.v.Directory(e.carol, Filter{})
	want(t, err, ErrInput, "a person's directory")

	e.shown("helper", true)
	see := func(what string, names ...string) {
		t.Helper()
		if got := e.names(helper, Filter{}); !slices.Equal(got, names) {
			t.Errorf("%s: %v, not %v", what, got, names)
		}
	}
	see("carol's own and her collection's", "Carol's mail", "Shared")
	if a, b := notThere(mine.ID), notThere(mine.ID+"x"); a != b || !strings.Contains(a, "with directory those to ask for") {
		t.Errorf("an item in the directory: %q, and none: %q", a, b)
	}
	// a collection she is not in is not told of
	if list, _ := e.v.Directory(helper, Filter{Search: "Shared"}); len(list) != 1 || !slices.Equal(list[0].Collections, []string{"Team"}) {
		t.Errorf("its collections: %+v", list)
	}
	if got := e.names(helper, Filter{Search: "Others"}); len(got) != 0 {
		t.Errorf("a search tells of the other collection: %v", got)
	}
	for item, want := range map[string]string{mine.ID: mine.ID, "carol's MAIL": mine.ID, "Shared": shared.ID} {
		if id, err := e.v.AskedItem(helper, item); err != nil || id != want {
			t.Errorf("asking for %q: %q %v", item, id, err)
		}
	}
	for _, item := range []string{"Bob's bank", "Alice's own", "Elsewhere", "Old mail", "Gone mail", archived.ID, "Nothing"} {
		if _, err := e.v.AskedItem(helper, item); !errors.Is(err, ErrNotFound) {
			t.Errorf("asking for %q: %v", item, err)
		}
	}
	again := e.login(e.carol, "Carol's mail")
	if _, err := e.v.AskedItem(helper, "Carol's mail"); !errors.Is(err, ErrInput) {
		t.Errorf("a name two items have: %v", err)
	}
	if id, err := e.v.AskedItem(helper, again.ID); err != nil || id != again.ID {
		t.Errorf("by its id: %q %v", id, err)
	}
	if err := e.v.Purge(e.ctx, e.carol, "console", func() string { _, _ = e.v.Trash(e.ctx, e.carol, "console", again.ID); return again.ID }()); err != nil {
		t.Fatal(err)
	}

	// who is told of a request by email is told its name
	if g, may := e.v.PersonMayGrant("carol", GrantInput{Agent: "helper", ItemID: mine.ID, Mode: ModeUse, Until: e.clock().Add(time.Hour)}); !may || g.Name != "Carol's mail" {
		t.Errorf("carol may give it: %v %+v", may, g)
	}
	if g, may := e.v.PersonMayGrant("alice", GrantInput{Agent: "helper", ItemID: mine.ID, Mode: ModeUse, Until: e.clock().Add(time.Hour)}); may || g.Name != "" {
		t.Errorf("alice may not, and is told nothing: %v %+v", may, g)
	}

	// what it is given is in its list from then on, not here, though it may ask for more of it
	g := e.give(e.carol, "helper", ModeUse, GrantInput{ItemID: mine.ID})
	see("with a grant", "Shared")
	if id, err := e.v.AskedItem(helper, "Carol's mail"); err != nil || id != mine.ID {
		t.Errorf("asking for more of what it holds: %q %v", id, err)
	}
	if err := e.v.RevokeGrant(e.ctx, e.carol, "console", g.ID); err != nil {
		t.Fatal(err)
	}
	see("without it", "Carol's mail", "Shared")

	// bob's vault, open to carol in an emergency, is not hers
	r := e.contact(EmergencyView, 1)
	if _, err := e.v.RequestEmergencyAccess(e.ctx, e.carol, "console", r.ID); err != nil {
		t.Fatal(err)
	}
	e.fresh(e.bob)
	if _, err := e.v.ApproveEmergencyAccess(e.ctx, e.bob, "console", r.ID); err != nil {
		t.Fatal(err)
	}
	if items, err := e.v.EmergencyItems(e.ctx, e.carol, "console", r.ID); err != nil || len(items) != 1 {
		t.Fatalf("carol sees bob's vault: %v %v", items, err)
	}
	see("with an emergency access", "Carol's mail", "Shared")

	// out of the collection, its items are gone at the next request
	cur, err := e.v.Collection(e.alice, team.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.UpdateCollection(e.ctx, e.alice, "console", team.ID, CollectionInput{Revision: cur.Revision, Members: &[]Member{}}); err != nil {
		t.Fatal(err)
	}
	see("out of the collection", "Carol's mail")

	e.shown("helper", false)
	_, err = e.v.Directory(helper, Filter{})
	want(t, err, ErrDirectoryOff, "shown no longer")
	e.shown("helper", true)
	e.advance(time.Minute)
	if _, err := e.db.UpdateAccount("carol", func(a *store.Account) error { a.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if list, err := e.v.Directory(helper, Filter{}); err == nil || len(list) != 0 {
		t.Errorf("of a disabled person: %v %v", list, err)
	}
}
