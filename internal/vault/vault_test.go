package vault

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/pgtest"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

func TestMain(m *testing.M) { quick.Main(m) }

type env struct {
	t     *testing.T
	db    *store.Store
	v     *Service
	dir   string
	dsn   string // the test's database on PostgreSQL, when it runs there
	now   time.Time
	mu    sync.Mutex
	alice store.Principal // owner
	bob   store.Principal // operator
	carol store.Principal // viewer
	agent store.Principal // alice's agent with secrets:use
	ctx   context.Context
	key   []byte
}

func (e *env) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

func person(t *testing.T, db *store.Store, name, role string) store.Principal {
	t.Helper()
	var code string
	var err error
	if role == "owner" {
		code, _, err = db.CreateSetupLink()
	} else {
		code, _, err = db.CreateInvitation(role, "", store.LinkMaker{Name: "alice", Key: "user:alice"})
	}
	if err != nil {
		t.Fatal(err)
	}
	a, err := db.Join(code, name, name, "password-of-"+name)
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := db.CreateAccountSession(a, 800*24*time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	p, ok := db.AccountPrincipal(name)
	if !ok {
		t.Fatal("no principal")
	}
	return p.InConsoleSession(session)
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, now: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), ctx: context.Background(),
		key: bytes.Repeat([]byte{0x42}, 32)}
	if e.dsn = pgtest.Database(t); e.dsn != "" {
		e.dir = t.TempDir()
		e.openStore()
	} else {
		var path string
		e.db, path = quick.Store(t)
		e.db.SetClock(e.clock)
		e.dir = filepath.Dir(path)
	}
	t.Cleanup(func() { _ = e.db.Close() })
	db := e.db
	e.alice = person(t, db, "alice", "owner")
	e.bob = person(t, db, "bob", "operator")
	e.carol = person(t, db, "carol", "viewer")
	if _, err := db.CreateAgent(store.Agent{Name: "duty-agent", Owner: "alice", Preset: store.PresetCustom,
		Scopes: []string{"status:read", UseScope}, CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := db.CreateAgentToken("duty-agent", 400*24*time.Hour, "alice")
	if err != nil {
		t.Fatal(err)
	}
	var ok bool
	if e.agent, ok = db.Authenticate(secret); !ok {
		t.Fatal("agent token")
	}
	e.v = e.open()
	return e
}

// openStore opens the database: SQLite in dir, or the test's own on PostgreSQL.
func (e *env) openStore() {
	e.t.Helper()
	o := store.Options{Path: filepath.Join(e.dir, "beacon.db")}
	if e.dsn != "" {
		o = store.Options{Driver: "postgres", DSN: e.dsn}
	}
	db, err := store.OpenWith(o)
	if err != nil {
		e.t.Fatal(err)
	}
	db.SetClock(e.clock)
	e.db = db
}

func (e *env) open() *Service {
	e.t.Helper()
	v, err := Open(e.key, Deps{Store: e.db, AnchorDir: filepath.Join(e.dir, "anchor"), Now: e.clock})
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func s(v string) *string { return &v }
func b(v bool) *bool     { return &v }

func (e *env) login(p store.Principal, name string, collections ...string) Item {
	e.t.Helper()
	in := ItemInput{Type: TypeLogin, Name: s(name), Content: Content{Login: &Login{Username: s("app"), Password: s("Correct-Horse-9"),
		TOTP: s("JBSWY3DPEHPK3PXP"), URIs: []URI{{URI: "https://db.example.com"}}}, Notes: s("primary database")}}
	if len(collections) > 0 {
		in.CollectionIDs = &collections
	}
	it, err := e.v.CreateItem(e.ctx, p, "console", in)
	if err != nil {
		e.t.Fatal(err)
	}
	return it
}

func (e *env) collection(name string, members ...Member) CollectionView {
	e.t.Helper()
	c, err := e.v.CreateCollection(e.ctx, e.alice, "console", CollectionInput{Name: s(name), Members: &members})
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func want(t *testing.T, err, target error, what string) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("%s: got %v, want %v", what, err, target)
	}
}

func TestPersonalVaultIsPrivate(t *testing.T) {
	e := newEnv(t)
	it := e.login(e.bob, "Bob's mail")
	if it.Owner != "bob" || it.Permission != PermManage || it.Summary.Username != "app" || !it.Summary.HasPassword {
		t.Fatalf("created: %+v", it)
	}
	for _, p := range []store.Principal{e.alice, e.carol, e.agent} {
		list, err := e.v.List(p, Filter{})
		if err != nil && !errors.Is(err, ErrDenied) || len(list) != 0 {
			t.Fatalf("%s sees bob's personal vault: %v %v", p.Name(), list, err)
		}
		_, err = e.v.Get(p, it.ID)
		want(t, err, ErrNotFound, "get by "+p.Name())
	}
	got, err := e.v.Get(e.bob, it.ID)
	if err != nil || got.Login == nil || got.Login.Password != nil || got.Login.TOTP != nil || str(got.Notes) != "primary database" {
		t.Fatalf("detail must have no secrets: %+v %v", got, err)
	}
	r, err := e.v.Reveal(e.ctx, e.bob, "console", it.ID, RevealInput{Field: "password", Purpose: "copy"})
	if err != nil || str(r.Login.Password) != "Correct-Horse-9" || r.TOTP == nil || len(r.TOTP.Code) != 6 {
		t.Fatalf("reveal: %+v %v", r, err)
	}
	// An owner manages collections, never other people's personal vaults.
	_, err = e.v.Reveal(e.ctx, e.alice, "console", it.ID, RevealInput{})
	want(t, err, ErrNotFound, "owner reveal of personal item")
}

func TestRecentSignInAndReprompt(t *testing.T) {
	e := newEnv(t)
	it, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeLogin, Name: s("Bank"), Reprompt: b(true),
		Content: Content{Login: &Login{Password: s("bank-pass-123")}}})
	if err != nil {
		t.Fatal(err)
	}
	plain := e.login(e.bob, "Wiki")
	_, err = e.v.Reveal(e.ctx, e.bob, "console", it.ID, RevealInput{})
	want(t, err, ErrPassword, "reprompt without password")
	_, err = e.v.Reveal(e.ctx, e.bob, "console", it.ID, RevealInput{Password: "nope"})
	want(t, err, ErrPassword, "reprompt with a wrong password")
	if _, err := e.v.Reveal(e.ctx, e.bob, "console", it.ID, RevealInput{Password: "password-of-bob"}); err != nil {
		t.Fatal(err)
	}
	// In the console the vault is open for as long as the person is signed in.
	e.advance(5 * RecentWindow)
	if _, err := e.v.Reveal(e.ctx, e.bob, "console", plain.ID, RevealInput{}); err != nil {
		t.Fatal("a reveal long after sign-in:", err)
	}
	if _, err := e.v.ItemTOTP(e.ctx, e.bob, "console", plain.ID, ""); err != nil {
		t.Fatal("a code long after sign-in:", err)
	}
	until, err := e.v.Verify(e.bob, "password-of-bob")
	if err != nil || !until.After(e.clock()) {
		t.Fatal(until, err)
	}
	// Reprompt asks every time, even just after a re-entered password.
	_, err = e.v.Reveal(e.ctx, e.bob, "console", it.ID, RevealInput{})
	want(t, err, ErrPassword, "reprompt after verify")
	// Wrong passwords are limited.
	for range 5 {
		_, _ = e.v.Verify(e.bob, "wrong")
	}
	_, err = e.v.Verify(e.bob, "password-of-bob")
	want(t, err, ErrRateLimited, "verify after failures")
}

func TestCollectionPermissions(t *testing.T) {
	e := newEnv(t)
	c := e.collection("Production", Member{Kind: MemberPerson, Name: "bob", Permission: PermViewWithoutSecrets})
	it := e.login(e.alice, "Database", c.ID)
	api, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeAPI, Name: s("Status API"), CollectionIDs: &[]string{c.ID},
		Content: Content{API: &API{Endpoint: s("https://api.example.com/v1"), Secret: s("sk-live-0123456789")}}})
	if err != nil {
		t.Fatal(err)
	}
	setPerm := func(perm string) {
		t.Helper()
		cur, err := e.v.Collection(e.alice, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.v.UpdateCollection(e.ctx, e.alice, "console", c.ID, CollectionInput{Revision: cur.Revision,
			Members: &[]Member{{Kind: MemberPerson, Name: "bob", Permission: perm}}}); err != nil {
			t.Fatal(err)
		}
	}

	// view without secrets: sees the item, never a secret, cannot change it.
	got, err := e.v.Get(e.bob, it.ID)
	if err != nil || got.Permission != PermViewWithoutSecrets || got.Summary.HasTOTP || got.Login.Password != nil {
		t.Fatalf("view without secrets: %+v %v", got, err)
	}
	_, err = e.v.Reveal(e.ctx, e.bob, "console", it.ID, RevealInput{})
	want(t, err, ErrDenied, "reveal without secrets")
	_, err = e.v.ItemTOTP(e.ctx, e.bob, "console", it.ID, "")
	want(t, err, ErrDenied, "totp without secrets")
	_, err = e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{Name: s("x"), Revision: got.Revision})
	want(t, err, ErrDenied, "edit without secrets")
	// ... but may file it in a folder of their own and mark it a favourite.
	f, err := e.v.CreateFolder(e.ctx, e.bob, "console", "Work")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{FolderID: &f.ID, Favourite: b(true)}); err != nil || got.FolderID != f.ID || !got.Favourite {
		t.Fatalf("folder and favourite: %+v %v", got, err)
	}
	if list, _ := e.v.List(e.alice, Filter{Favourite: true}); len(list) != 0 {
		t.Fatal("favourites are per person")
	}
	// The collections list and the collection permission.
	cs, err := e.v.Collections(e.bob)
	if err != nil || len(cs) != 1 || cs[0].Permission != PermViewWithoutSecrets || cs[0].Items != 2 {
		t.Fatalf("collections: %+v %v", cs, err)
	}
	if cs, _ := e.v.Collections(e.carol); len(cs) != 0 {
		t.Fatal("carol is in no collection")
	}
	_, err = e.v.Get(e.carol, it.ID)
	want(t, err, ErrNotFound, "non-member get")
	_, err = e.v.CreateCollection(e.ctx, e.bob, "console", CollectionInput{Name: s("Mine")})
	want(t, err, ErrDenied, "only owners create collections")

	// view: reveals, still cannot change.
	setPerm(PermView)
	if r, err := e.v.Reveal(e.ctx, e.bob, "console", it.ID, RevealInput{}); err != nil || str(r.Login.Password) != "Correct-Horse-9" {
		t.Fatalf("view reveal: %v", err)
	}
	_, err = e.v.Trash(e.ctx, e.bob, "console", it.ID)
	want(t, err, ErrDenied, "trash with view")
	_, err = e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeNote, Name: s("n"), CollectionIDs: &[]string{c.ID}})
	want(t, err, ErrDenied, "create in a collection with view")

	// edit: changes, trashes and restores; cannot purge, grant or manage members.
	setPerm(PermEdit)
	cur, _ := e.v.Get(e.bob, it.ID)
	upd, err := e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{Revision: cur.Revision, Content: Content{Login: &Login{Password: s("New-Pass-77")}}})
	if err != nil || upd.Revision != cur.Revision+1 || upd.PasswordChangedAt.IsZero() {
		t.Fatalf("edit: %+v %v", upd, err)
	}
	_, err = e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{Revision: cur.Revision, Name: s("stale")})
	want(t, err, ErrConflict, "stale revision")
	r, _ := e.v.Reveal(e.ctx, e.bob, "console", it.ID, RevealInput{})
	if str(r.Login.Username) != "app" || len(r.PasswordHistory) != 1 || r.PasswordHistory[0].Password != "Correct-Horse-9" {
		t.Fatalf("history and merge: %+v", r.Content)
	}
	if _, err := e.v.Trash(e.ctx, e.bob, "console", it.ID); err != nil {
		t.Fatal(err)
	}
	err = e.v.Purge(e.ctx, e.bob, "console", it.ID)
	want(t, err, ErrDenied, "purge with edit")
	_, err = e.v.UpdateCollection(e.ctx, e.bob, "console", c.ID, CollectionInput{Revision: 1, Name: s("x")})
	want(t, err, ErrDenied, "rename with edit")
	if _, err := e.v.Restore(e.ctx, e.bob, "console", it.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.Use(e.ctx, e.bob, "console", api.ID, UseInput{}); errors.Is(err, ErrDenied) || errors.Is(err, ErrNotFound) {
		t.Fatalf("use with edit: %v", err)
	}

	// manage: purge and members.
	setPerm(PermManage)
	if _, err := e.v.Trash(e.ctx, e.bob, "console", it.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.v.Purge(e.ctx, e.bob, "console", it.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.Get(e.alice, it.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("purged item remains")
	}
	cur2, _ := e.v.Collection(e.bob, c.ID)
	if _, err := e.v.UpdateCollection(e.ctx, e.bob, "console", c.ID, CollectionInput{Revision: cur2.Revision,
		Members: &[]Member{{Kind: MemberPerson, Name: "bob", Permission: PermManage}, {Kind: MemberPerson, Name: "carol", Permission: PermView}}}); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.UpdateCollection(e.ctx, e.bob, "console", c.ID, CollectionInput{Revision: cur2.Revision + 1,
		Members: &[]Member{{Kind: MemberGroup, Name: "sre", Permission: PermView}}})
	want(t, err, ErrInput, "groups without a group provider")
	err = e.v.DeleteCollection(e.ctx, e.bob, "console", c.ID)
	want(t, err, ErrNotEmpty, "delete a collection items depend on")
}

type fakeGroups map[string][]string

func (g fakeGroups) GroupsOf(user string) []string { return g[user] }
func (g fakeGroups) GroupExists(name string) bool {
	for _, gs := range g {
		for _, x := range gs {
			if x == name {
				return true
			}
		}
	}
	return false
}

func TestGroupMembers(t *testing.T) {
	e := newEnv(t)
	e.v.d.Groups = fakeGroups{"carol": {"sre"}}
	c := e.collection("SRE", Member{Kind: MemberGroup, Name: "sre", Permission: PermView})
	it := e.login(e.alice, "Pager", c.ID)
	got, err := e.v.Get(e.carol, it.ID)
	if err != nil || got.Permission != PermView {
		t.Fatalf("group member: %+v %v", got, err)
	}
	if _, err := e.v.Get(e.bob, it.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("bob is not in the group")
	}
}

func TestMovingItems(t *testing.T) {
	e := newEnv(t)
	a := e.collection("A", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	bc := e.collection("B", Member{Kind: MemberPerson, Name: "bob", Permission: PermView})
	mine := e.login(e.bob, "Mine")
	// a personal item may be shared into a collection one may edit, not one one may only view
	_, err := e.v.UpdateItem(e.ctx, e.bob, "console", mine.ID, ItemInput{Revision: mine.Revision, CollectionIDs: &[]string{bc.ID}})
	want(t, err, ErrDenied, "share into a view collection")
	shared, err := e.v.UpdateItem(e.ctx, e.bob, "console", mine.ID, ItemInput{Revision: mine.Revision, CollectionIDs: &[]string{a.ID}})
	if err != nil || shared.Owner != "" || len(shared.CollectionIDs) != 1 {
		t.Fatalf("share: %+v %v", shared, err)
	}
	_, err = e.v.UpdateItem(e.ctx, e.bob, "console", mine.ID, ItemInput{Revision: shared.Revision, CollectionIDs: &[]string{}})
	want(t, err, ErrInput, "back to personal")
	if got, _ := e.v.Get(e.alice, mine.ID); got.Permission != PermManage {
		t.Fatal("owners manage shared items")
	}
}

func TestAgentGrants(t *testing.T) {
	e := newEnv(t)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-live-0123456789" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + `"}`))
	}))
	defer upstream.Close()
	e.v.http = upstream.Client()
	e.v.UpdateSettings([]string{strings.TrimPrefix(upstream.URL, "https://")}, false, "", nil)

	c := e.collection("Ops")
	api, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeAPI, Name: s("Upstream"), CollectionIDs: &[]string{c.ID},
		Content: Content{API: &API{Endpoint: s(upstream.URL + "/v1"), Secret: s("sk-live-0123456789")}}})
	if err != nil {
		t.Fatal(err)
	}
	db := e.login(e.alice, "Database", c.ID)

	if list, _ := e.v.List(e.agent, Filter{}); len(list) != 0 {
		t.Fatal("an agent sees nothing without a grant")
	}
	_, err = e.v.Use(e.ctx, e.agent, "mcp", api.ID, UseInput{})
	want(t, err, ErrNotFound, "use without grant")
	// The agent is told how to get a grant, in the same words whether the item exists or not.
	_, none := e.v.Reveal(e.ctx, e.agent, "mcp", strings.Repeat("0", 32), RevealInput{Reason: "debug"})
	if !strings.Contains(err.Error(), "list_secrets") || none == nil || none.Error() != err.Error() {
		t.Fatalf("an ungranted item and none: %v / %v", err, none)
	}

	until := e.clock().Add(24 * time.Hour)
	// A name nobody has is said back, also one that no agent could have.
	for name, says := range map[string]string{
		"duty-agnet": `there is no agent called "duty-agnet"`, "Duty Agent": `there is no agent called "Duty Agent"`, "": "name an agent",
	} {
		_, err := e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: name, ItemID: api.ID, Mode: ModeUse, Until: until})
		want(t, err, ErrInput, "a grant to no agent")
		if err.Error() != says {
			t.Errorf("a grant to %q: %v", name, err)
		}
	}
	g, err := e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "duty-agent", ItemID: api.ID, Mode: ModeUse, Until: until})
	if err != nil {
		t.Fatal(err)
	}
	list, _ := e.v.List(e.agent, Filter{})
	if len(list) != 1 || list[0].ID != api.ID || list[0].Grant == nil || list[0].Grant.Mode != ModeUse || list[0].Permission != PermViewWithoutSecrets {
		t.Fatalf("agent list: %+v", list)
	}
	res, err := e.v.Use(e.ctx, e.agent, "mcp", api.ID, UseInput{Path: "/status"})
	if err != nil || res.Status != 200 || !strings.Contains(res.Body, "/v1/status") {
		t.Fatalf("use: %+v %v", res, err)
	}
	_, err = e.v.Use(e.ctx, e.agent, "mcp", api.ID, UseInput{Path: "/../admin"})
	want(t, err, ErrInput, "path escape")
	_, err = e.v.Reveal(e.ctx, e.agent, "mcp", api.ID, RevealInput{Reason: "debug"})
	want(t, err, ErrUseOnly, "read with a use grant")
	if !strings.Contains(err.Error(), "use_secret (POST /api/v1/vault/items/"+api.ID+"/use)") || !strings.Contains(err.Error(), "needs a read grant") {
		t.Fatalf("the agent is told what its grant allows and what a read needs: %v", err)
	}

	// a read grant on the whole collection
	if _, err := e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "duty-agent", CollectionID: c.ID, Mode: ModeRead, Until: until}); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.Reveal(e.ctx, e.agent, "mcp", db.ID, RevealInput{})
	want(t, err, ErrInput, "read without a reason")
	r, err := e.v.Reveal(e.ctx, e.agent, "mcp", db.ID, RevealInput{Reason: "rotate the replica"})
	if err != nil || str(r.Login.Password) != "Correct-Horse-9" || r.TOTP == nil {
		t.Fatalf("agent read: %+v %v", r, err)
	}
	_, err = e.v.Use(e.ctx, e.agent, "mcp", db.ID, UseInput{})
	want(t, err, ErrInput, "use a login")
	// reading is not changing (agents_test.go has the grants that do)
	_, err = e.v.UpdateItem(e.ctx, e.agent, "mcp", db.ID, ItemInput{Name: s("x")})
	want(t, err, ErrDenied, "agent edit")
	_, err = e.v.CreateItem(e.ctx, e.agent, "mcp", ItemInput{Type: TypeNote, Name: s("x")})
	want(t, err, ErrDenied, "agent create")
	if cs, err := e.v.Collections(e.agent); err != nil || len(cs) != 1 || cs[0].ID != c.ID || cs[0].Permission != PermView {
		t.Fatalf("agent collections: %+v %v", cs, err)
	}

	// trash hides the item from the agent; restore brings it back
	if _, err := e.v.Trash(e.ctx, e.alice, "console", db.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.Reveal(e.ctx, e.agent, "mcp", db.ID, RevealInput{Reason: "x"})
	want(t, err, ErrNotFound, "read a trashed item")
	if _, err := e.v.Restore(e.ctx, e.alice, "console", db.ID); err != nil {
		t.Fatal(err)
	}

	// a grant needs manage and a recent sign-in, and the agent's owner's own access
	_, err = e.v.CreateGrant(e.ctx, e.bob, "console", GrantInput{Agent: "duty-agent", ItemID: db.ID, Until: until})
	want(t, err, ErrNotFound, "grant by a non-member")
	bobs := e.login(e.bob, "Bob's own")
	_, err = e.v.CreateGrant(e.ctx, e.bob, "console", GrantInput{Agent: "duty-agent", ItemID: bobs.ID, Until: until})
	want(t, err, ErrInput, "grant beyond the agent owner's access")
	_, err = e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "duty-agent", ItemID: db.ID, Until: e.clock().Add(400 * 24 * time.Hour)})
	want(t, err, ErrInput, "grant too long")

	// grants end at their time
	gs, _ := e.v.Grants(e.alice, GrantFilter{Agent: "duty-agent"})
	if len(gs) != 2 {
		t.Fatalf("grants: %+v", gs)
	}
	e.advance(25 * time.Hour)
	_, err = e.v.Use(e.ctx, e.agent, "mcp", api.ID, UseInput{})
	want(t, err, ErrNotFound, "use after expiry")
	_, err = e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "duty-agent", ItemID: api.ID, Until: e.clock().Add(time.Hour)})
	want(t, err, ErrReauth, "grant long after sign-in")
	if _, err := e.v.Verify(e.alice, "password-of-alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "duty-agent", ItemID: api.ID, Until: e.clock().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := e.v.RevokeGrant(e.ctx, e.alice, "console", g.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the replaced grant is gone: %v", err)
	}

	// the owner demoted: the agent keeps secrets:use but loses what only its owner's role reached
	if _, err := e.db.UpdateAccount("bob", func(a *store.Account) error { a.Role = "owner"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.UpdateAccount("alice", func(a *store.Account) error { a.Role = "operator"; return nil }); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.Use(e.ctx, e.agent, "mcp", api.ID, UseInput{})
	want(t, err, ErrNotFound, "use after the owner's demotion: an operator does not manage the collection, so neither does the agent")
}

func TestTrashSweepAndHistory(t *testing.T) {
	e := newEnv(t)
	it := e.login(e.bob, "Old")
	keep := e.login(e.bob, "Keep")
	if _, err := e.v.Trash(e.ctx, e.bob, "console", it.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := e.v.List(e.bob, Filter{Trash: true}); len(list) != 1 || list[0].DeletedAt.IsZero() {
		t.Fatalf("trash: %+v", list)
	}
	if list, _ := e.v.List(e.bob, Filter{}); len(list) != 1 || list[0].ID != keep.ID {
		t.Fatalf("vault without trash: %+v", list)
	}
	e.advance(TrashKeep + time.Hour)
	res, err := e.v.Sweep(e.ctx)
	if err != nil || res.Items != 1 {
		t.Fatal(res, err)
	}
	if _, err := e.v.Get(e.bob, it.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("swept")
	}
	hist, err := e.v.History(e.bob, keep.ID, 10)
	if err != nil || len(hist) == 0 || hist[len(hist)-1].Action != "vault.item.create" {
		t.Fatalf("history: %+v %v", hist, err)
	}
}

func TestReopenKeepsTheHeadAndRefusesRollback(t *testing.T) {
	e := newEnv(t)
	c := e.collection("Ops")
	it := e.login(e.alice, "DB", c.ID)
	// snapshot the row, change it, then put the old row back behind the head's back
	var old []byte
	_ = e.db.Storage().View(func(tx kvTx) error { old = append([]byte(nil), tx.Get(bucket, []byte(it.ID))...); return nil })
	if _, err := e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Revision: it.Revision, Name: s("DB2")}); err != nil {
		t.Fatal(err)
	}
	_ = e.db.Storage().Update(func(tx kvTx) error { return tx.Put(bucket, []byte(it.ID), old) })
	v2 := e.open()
	if _, err := v2.Get(e.alice, it.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a rolled-back row must not verify: %v", err)
	}
}

type kvTx = kv.Tx

// TestReadingBesideAChange: whoever reads finds a head its anchor does not have yet, and brings the anchor up to it,
// at the moment the change does.
func TestReadingBesideAChange(t *testing.T) {
	e := newEnv(t)
	it := e.login(e.alice, "Database", e.collection("Ops").ID)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				if list, err := e.v.List(e.alice, Filter{}); err != nil || len(list) != 1 {
					t.Errorf("a list beside a change: %d items, %v", len(list), err)
					return
				}
			}
		})
	}
	for i := range 150 {
		if _, err := e.v.SetPassword(e.ctx, e.alice, "console", it.ID, "Correct-Horse-1"+itoa(i), 0); err != nil {
			t.Errorf("change %d: %v", i, err)
			break
		}
	}
	close(stop)
	wg.Wait()
}
