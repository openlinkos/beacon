package sshgate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

const (
	firstPassword  = "Orders-Pass-One-1"
	secondPassword = "Orders-Pass-Two-2"
)

// linkedEnv is the bastion with a vault. alice, an owner, and carol, an operator, have the item with the
// login app; dave, an operator too, may change databases and machines and does not see the item.
type linkedEnv struct {
	*env
	v    *vault.Service
	coll vault.CollectionView
	item vault.Item
	logs *syncBuffer
}

func linked(t *testing.T) *linkedEnv {
	t.Helper()
	e := &linkedEnv{env: telnetPeople(t), logs: &syncBuffer{}}
	log := slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.g.d.Log = log
	e.person(t, "carol", "operator")
	e.person(t, "dave", "operator")
	v, err := vault.Open(bytes.Repeat([]byte{7}, 32), vault.Deps{Store: e.st, AnchorDir: t.TempDir(), Now: e.clock.now, Bot: e.bot, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	e.v = v
	e.g.LinkTelnetLogins(v)
	e.g.LinkDatabaseLogins(v)
	alice := *e.as(t, "alice").As
	if e.coll, err = v.CreateCollection(t.Context(), alice, "console", vault.CollectionInput{Name: str("Databases"),
		Members: &[]vault.Member{{Kind: vault.MemberPerson, Name: "carol", Permission: vault.PermEdit}}}); err != nil {
		t.Fatal(err)
	}
	e.item = e.login(t, "Orders database", "app", firstPassword)
	return e
}

func str(s string) *string { return &s }

func (e *linkedEnv) login(t *testing.T, name, user, password string) vault.Item {
	t.Helper()
	in := vault.ItemInput{Type: vault.TypeLogin, Name: &name, CollectionIDs: &[]string{e.coll.ID}, Content: vault.Content{Login: &vault.Login{Password: &password}}}
	if user != "" {
		in.Login.Username = &user
	}
	it, err := e.v.CreateItem(t.Context(), *e.as(t, "alice").As, "console", in)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// as is name signed in to the console.
func (e *linkedEnv) as(t *testing.T, name string) Actor {
	t.Helper()
	a, ok := e.st.Account(name)
	if !ok {
		t.Fatalf("no account %s", name)
	}
	id, _, err := e.st.CreateAccountSession(a, time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	p, ok := e.st.AccountPrincipal(name)
	if !ok {
		t.Fatalf("%s is nobody", name)
	}
	p = p.InConsoleSession(id)
	return Actor{Name: p.Name(), Via: "console", Key: p.Key(), As: &p}
}

// agent is owner's agent with a token of its own.
func (e *linkedEnv) agent(t *testing.T, name, owner, preset string) Actor {
	t.Helper()
	if _, err := e.st.CreateAgent(store.Agent{Name: name, Owner: owner, Preset: preset, MachineAccess: store.AllAccess()}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := e.st.CreateAgentToken(name, time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	p, ok := e.st.Authenticate(secret)
	if !ok {
		t.Fatal("the token does not work")
	}
	return Actor{Name: p.Name(), Via: "mcp", Key: p.Key(), Cred: p.Cred(), As: &p}
}

func (e *linkedEnv) rotate(t *testing.T, password string) vault.Item {
	t.Helper()
	it, err := e.v.SetPassword(t.Context(), *e.as(t, "alice").As, "console", e.item.ID, password, 0)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// database adds orders at addr with the account app.
func (e *linkedEnv) database(t *testing.T, engine, addr string) {
	t.Helper()
	e.g.d.LocalMachines = true
	if _, err := e.g.AddDatabase(t.Context(), e.as(t, "alice"), DatabaseInput{Name: "orders", Engine: engine, Address: addr,
		Accounts: []store.MachineAccount{{Name: "app"}, {Name: "report"}}}); err != nil {
		t.Fatal(err)
	}
}

// from names the item for a login of the database orders or the device switch-1, as whoever links it sees it now.
func (e *linkedEnv) from(kind, item string, fields map[string]string) vault.FromItem {
	f := vault.FromItem{Item: item, Fields: fields}
	if d, ok := e.st.Database("orders"); ok && kind == PlaceDatabase {
		f.Destination = loginGoes(d.Address, d.Via)
	}
	if m, ok := e.st.Machine("switch-1"); ok && kind == PlaceTelnet {
		f.Destination = loginGoes(m.Address, m.Gateway)
	}
	return f
}

func (e *linkedEnv) link(t *testing.T, who Actor) DatabaseView {
	t.Helper()
	v, err := e.g.SetDatabaseLogin(t.Context(), who, "orders", "app", DatabaseLoginInput{FromItem: e.from(PlaceDatabase, e.item.ID, nil)})
	if err != nil {
		t.Fatalf("%s links: %v", who.Name, err)
	}
	return v
}

func (e *linkedEnv) links(t *testing.T) []vault.LinkView {
	t.Helper()
	ls, err := e.v.Links(*e.as(t, "alice").As, vault.LinkFilter{Item: e.item.ID})
	if err != nil {
		t.Fatal(err)
	}
	return ls
}

// kept is the login Beacon keeps for orders' account app.
func (e *linkedEnv) kept(t *testing.T) (user, password string) {
	t.Helper()
	_, l, _, err := e.st.OpenDatabaseLogin("orders", "app")
	if err != nil {
		t.Fatal(err)
	}
	return l.User, l.Password
}

// signsIn reports whether a statement runs on orders as app.
func (e *linkedEnv) signsIn(t *testing.T) error {
	t.Helper()
	_, err := e.g.RunSQL(t.Context(), e.as(t, "alice"), "orders", SQLInput{Statement: "SELECT 1", Account: "app"})
	return err
}

// nothingSaid checks that no value is in what Beacon keeps, answers, tells or logs.
func (e *linkedEnv) nothingSaid(t *testing.T) {
	t.Helper()
	e.g.echo.flush(context.Background(), true)
	e.noSecrets(t, firstPassword, secondPassword)
	audit, _ := json.Marshal(e.st.AuditLog(1000))
	dbs, _ := e.g.Databases(e.as(t, "alice"))
	machines, _ := e.g.List(e.as(t, "alice"), "")
	links, _ := e.v.Links(*e.as(t, "alice").As, vault.LinkFilter{})
	shown, _ := json.Marshal([]any{dbs, machines, links})
	for what, text := range map[string]string{"the operation log": string(audit), "the chat": e.bot.all(), "an answer": string(shown), "Beacon's log": e.logs.String()} {
		for _, secret := range []string{firstPassword, secondPassword} {
			if strings.Contains(text, secret) {
				t.Errorf("%s holds the password: %s", what, text)
			}
		}
	}
}

// TestALinkedDatabaseLogin: a database's login comes from a vault item, whose user name and password Beacon
// signs in with; the item's next password arrives by itself, and the account says so.
func TestALinkedDatabaseLogin(t *testing.T) {
	t.Parallel()
	e := linked(t)
	first := pgCustodyServer(t, "app", firstPassword)
	e.database(t, store.DatabasePostgres, first.addr)
	carol := e.as(t, "carol")
	v := e.link(t, carol)
	a := v.Accounts[0]
	if !a.LoginSet || a.SetBy != "carol" || a.Link == nil || a.Link.ItemName != "Orders database" || a.Link.State != "current" || a.Link.PushedAt.IsZero() || v.Accounts[1].Link != nil {
		t.Fatalf("the account: %+v %+v", a, a.Link)
	}
	if want := first.addr; a.Link.Destination != want || a.Link.Name != "orders / app" {
		t.Errorf("the link: %+v", a.Link)
	}
	if err := e.signsIn(t); err != nil {
		t.Fatalf("with the item's login: %v", err)
	}
	e.rotate(t, secondPassword)
	if user, password := e.kept(t); user != "app" || password != secondPassword {
		t.Fatalf("after the item changed: %q %q", user, password)
	}
	// dave, who may use the database and does not see the item, learns that it is linked and no more
	d, err := e.g.Database(e.as(t, "dave"), "orders")
	if l := d.Accounts[0].Link; err != nil || l == nil || l.State != "current" || l.ItemID != "" || l.ItemName != "" || d.Accounts[0].SetBy != "alice" {
		t.Errorf("for dave: %+v %v", d.Accounts[0], err)
	}
	var said []string
	for _, x := range e.st.AuditLog(100) {
		if x.Action == "database_login_set" {
			said = append(said, x.Actor+" "+x.Via+" "+x.Target+" "+x.Detail)
		}
	}
	if want := []string{"alice system database:orders account app: updated from its vault item", "carol console database:orders account app: linked to a vault item"}; !slices.Equal(said, want) {
		t.Errorf("the operation log: %q", said)
	}
	e.nothingSaid(t)
}

// TestALinkedDatabaseMoved: dave does not have the item. Whatever he does to a database that is linked to it,
// the login leaves with the change, or stays as it was, and the item's next password arrives nowhere.
func TestALinkedDatabaseMoved(t *testing.T) {
	t.Parallel()
	for what, c := range map[string]struct {
		change func(t *testing.T, e *linkedEnv, dave Actor, theirs string) error
		keeps  bool // the login kept stays, typed or not
	}{
		"to his own server": {func(t *testing.T, e *linkedEnv, dave Actor, theirs string) error {
			_, err := e.g.UpdateDatabase(t.Context(), dave, "orders", DatabaseUpdate{Address: &theirs})
			return err
		}, false},
		"to his own server, and back": {func(t *testing.T, e *linkedEnv, dave Actor, theirs string) error {
			was, _ := e.st.Database("orders")
			if _, err := e.g.UpdateDatabase(t.Context(), dave, "orders", DatabaseUpdate{Address: &theirs}); err != nil {
				return err
			}
			_, err := e.g.UpdateDatabase(t.Context(), dave, "orders", DatabaseUpdate{Address: &was.Address})
			return err
		}, false},
		"to his own server with a login of his": {func(t *testing.T, e *linkedEnv, dave Actor, theirs string) error {
			if _, err := e.g.UpdateDatabase(t.Context(), dave, "orders", DatabaseUpdate{Address: &theirs}); err != nil {
				return err
			}
			_, err := e.g.SetDatabaseLogin(t.Context(), dave, "orders", "app", DatabaseLoginInput{User: str("dave"), Password: str("daves-own-pass")})
			return err
		}, true},
		"to TLS that checks nothing": {func(t *testing.T, e *linkedEnv, dave Actor, _ string) error {
			_, err := e.g.UpdateDatabase(t.Context(), dave, "orders", DatabaseUpdate{TLS: str(store.DatabaseTLSRequire)})
			return err
		}, false},
		"through another machine": {func(t *testing.T, e *linkedEnv, dave Actor, _ string) error {
			_, err := e.g.UpdateDatabase(t.Context(), dave, "orders", DatabaseUpdate{Via: str("box")})
			return err
		}, false},
		"added again in its place": {func(t *testing.T, e *linkedEnv, dave Actor, theirs string) error {
			_, err := e.g.AddDatabase(t.Context(), dave, DatabaseInput{Name: "orders", Engine: store.DatabasePostgres, Address: theirs, Accounts: []store.MachineAccount{{Name: "app"}}, Replace: true})
			return err
		}, false},
		"removed and added": {func(t *testing.T, e *linkedEnv, dave Actor, theirs string) error {
			if err := e.g.RemoveDatabase(t.Context(), dave, "orders"); err != nil {
				return err
			}
			_, err := e.g.AddDatabase(t.Context(), dave, DatabaseInput{Name: "orders", Engine: store.DatabasePostgres, Address: theirs, Accounts: []store.MachineAccount{{Name: "app"}}})
			return err
		}, false},
		"its account taken away and given again": {func(t *testing.T, e *linkedEnv, dave Actor, _ string) error {
			for _, names := range [][]store.MachineAccount{{{Name: "report"}}, {{Name: "app"}, {Name: "report"}}} {
				if _, err := e.g.UpdateDatabase(t.Context(), dave, "orders", DatabaseUpdate{Accounts: &names}); err != nil {
					return err
				}
			}
			return nil
		}, false},
		"given a user name of his": {func(t *testing.T, e *linkedEnv, dave Actor, _ string) error {
			_, err := e.g.SetDatabaseLogin(t.Context(), dave, "orders", "app", DatabaseLoginInput{User: str("dave")})
			return err
		}, true},
		"its login cleared": {func(t *testing.T, e *linkedEnv, dave Actor, _ string) error {
			_, err := e.g.ClearDatabaseLogin(t.Context(), dave, "orders", "app")
			return err
		}, false},
	} {
		for _, told := range []bool{true, false} { // whether the vault heard of the change, or Beacon stopped before it could
			t.Run(fmt.Sprintf("%s, told %v", what, told), func(t *testing.T) {
				t.Parallel()
				e := linked(t)
				e.database(t, store.DatabasePostgres, pgCustodyServer(t, "app", firstPassword).addr)
				e.link(t, e.as(t, "carol"))
				theirs := pgCustodyServer(t, "app", secondPassword)
				if !told {
					e.g.vault.Store(nil)
				}
				if err := c.change(t, e, e.as(t, "dave"), theirs.addr); err != nil {
					t.Fatal(err)
				}
				e.g.vault.Store(e.v)
				if ls := e.links(t); told && len(ls) != 0 {
					t.Errorf("the link is still there: %+v", ls)
				}
				_, before := e.kept(t)
				it := e.rotate(t, secondPassword)
				if err := e.v.SweepLinks(t.Context()); err != nil {
					t.Fatal(err)
				}
				if _, after := e.kept(t); after != before || (after != "") != c.keeps {
					t.Errorf("the login after the item changed: %q, %q before", after, before)
				}
				if ls := e.links(t); len(ls) != 0 || len(it.Links) != 0 {
					t.Errorf("the links: %+v", ls)
				}
				_ = e.signsIn(t)
				if strings.Contains(theirs.all(), secondPassword) || strings.Contains(theirs.all(), firstPassword) || strings.Contains(theirs.all(), "startup user=app") {
					t.Errorf("his server saw %q", theirs.all())
				}
				e.nothingSaid(t)
			})
		}
	}
}

// TestALinkedDatabaseStays: what does not change where the login goes keeps the link.
func TestALinkedDatabaseStays(t *testing.T) {
	t.Parallel()
	e := linked(t)
	e.database(t, store.DatabasePostgres, "db.example.com:5432")
	e.link(t, e.as(t, "carol"))
	dave := e.as(t, "dave")
	if _, err := e.g.UpdateDatabase(t.Context(), dave, "orders", DatabaseUpdate{Note: str("orders and refunds"), Default: str("orders"), Labels: &map[string]string{"env": "prod"},
		Accounts: &[]store.MachineAccount{{Name: "app", Note: "writes"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.SetDatabaseLogin(t.Context(), dave, "orders", "app", DatabaseLoginInput{}); err != nil { // nothing given
		t.Fatal(err)
	}
	if v, err := e.g.Database(dave, "orders"); err != nil || v.Accounts[0].Link == nil || v.Accounts[0].SetBy != "carol" {
		t.Fatalf("%+v %v", v.Accounts, err)
	}
	e.rotate(t, secondPassword)
	if _, password := e.kept(t); password != secondPassword {
		t.Errorf("the login: %q", password)
	}
	// a login with the mark of no link the vault has is not said to be linked
	password := "typed-Pass-3"
	if _, err := e.st.PutDatabaseLogin("orders", "app", store.DatabaseLoginChange{Password: &password, By: "dave", Link: "0123456789abcdef0123456789abcdef"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if v, err := e.g.Database(dave, "orders"); err != nil || !v.Accounts[0].LoginSet || v.Accounts[0].Link != nil {
		t.Errorf("another mark: %+v %v", v.Accounts[0].Link, err)
	}
}

// TestADatabaseMovedAsTheItemChanges: whichever comes first, a server the database is moved to never gets the
// item's login.
func TestADatabaseMovedAsTheItemChanges(t *testing.T) {
	t.Parallel()
	e := linked(t)
	alice, dave, carol := e.as(t, "alice"), e.as(t, "dave"), e.as(t, "carol")
	e.database(t, store.DatabasePostgres, "db.example.com:5432")
	for i := range 12 {
		if _, err := e.g.UpdateDatabase(t.Context(), alice, "orders", DatabaseUpdate{Address: str("db.example.com:5432")}); err != nil {
			t.Fatal(err)
		}
		e.link(t, carol)
		var wg sync.WaitGroup
		wg.Go(func() {
			if _, err := e.v.SetPassword(t.Context(), *alice.As, "console", e.item.ID, fmt.Sprintf("Orders-Pass-%d", i), 0); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if _, err := e.g.UpdateDatabase(t.Context(), dave, "orders", DatabaseUpdate{Address: str("dave.example.net:5432")}); err != nil {
				t.Error(err)
			}
		})
		wg.Wait()
		if d, _ := e.st.Database("orders"); d.Address != "dave.example.net:5432" || len(d.Accounts[0].Sealed) != 0 || d.Accounts[0].Link != "" {
			t.Fatalf("round %d: the moved database keeps a login: %+v", i, d)
		}
		if err := e.v.SweepLinks(t.Context()); err != nil {
			t.Fatal(err)
		}
		if ls := e.links(t); len(ls) != 0 {
			t.Fatalf("round %d: %+v", i, ls)
		}
	}
}

// TestWhoLinkedADatabaseIsLookedAtAfresh: once whoever linked it may not have the item or change the database any
// more, or somebody else has their name, no new password flows; the database keeps the login it has, which still
// signs in, and says why.
func TestWhoLinkedADatabaseIsLookedAtAfresh(t *testing.T) {
	t.Parallel()
	for what, c := range map[string]struct {
		lose   func(t *testing.T, e *linkedEnv)
		reason string
	}{
		"disabled": {func(t *testing.T, e *linkedEnv) {
			if _, err := e.st.UpdateAccount("carol", func(a *store.Account) error { a.Disabled = true; return nil }); err != nil {
				t.Fatal(err)
			}
		}, vault.LinkMaker},
		"may not change databases": {func(t *testing.T, e *linkedEnv) { e.role(t, "carol", "viewer") }, vault.LinkMakerPlace},
		"may not change this one": {func(t *testing.T, e *linkedEnv) {
			critical := true
			if _, err := e.g.UpdateDatabase(t.Context(), e.as(t, "alice"), "orders", DatabaseUpdate{Critical: &critical}); err != nil {
				t.Fatal(err)
			}
		}, vault.LinkMakerPlace},
		"has lost the item": {func(t *testing.T, e *linkedEnv) {
			c, err := e.v.Collection(*e.as(t, "alice").As, e.coll.ID)
			if err == nil {
				_, err = e.v.UpdateCollection(t.Context(), *e.as(t, "alice").As, "console", c.ID, vault.CollectionInput{Revision: c.Revision, Members: &[]vault.Member{}})
			}
			if err != nil {
				t.Fatal(err)
			}
		}, vault.LinkMakerItem},
		"name given to somebody new": {func(t *testing.T, e *linkedEnv) {
			if _, _, err := e.st.DeleteAccount("carol", func(store.Account, []string) []store.AuditEntry { return nil }); err != nil {
				t.Fatal(err)
			}
			e.clock.add(time.Minute)
			e.person(t, "carol", "operator")
			c, err := e.v.Collection(*e.as(t, "alice").As, e.coll.ID)
			if err == nil {
				_, err = e.v.UpdateCollection(t.Context(), *e.as(t, "alice").As, "console", c.ID, vault.CollectionInput{Revision: c.Revision,
					Members: &[]vault.Member{{Kind: vault.MemberPerson, Name: "carol", Permission: vault.PermEdit}}})
			}
			if err != nil {
				t.Fatal(err)
			}
		}, vault.LinkMaker},
	} {
		t.Run(what, func(t *testing.T) {
			e := linked(t)
			e.database(t, store.DatabasePostgres, pgCustodyServer(t, "app", firstPassword).addr)
			e.link(t, e.as(t, "carol"))
			c.lose(t, e)
			it := e.rotate(t, secondPassword)
			if _, password := e.kept(t); password != firstPassword {
				t.Fatalf("the login: %q", password)
			}
			if err := e.signsIn(t); err != nil {
				t.Errorf("the login it has does not sign in: %v", err)
			}
			v, err := e.g.Database(e.as(t, "alice"), "orders")
			if err != nil {
				t.Fatal(err)
			}
			if l := v.Accounts[0].Link; l == nil || l.State != "behind" || l.Reason != c.reason || l.Message == "" || len(it.Links) != 1 || it.Links[0].Reason != c.reason {
				t.Errorf("the account: %+v, the item: %+v", l, it.Links)
			}
			e.nothingSaid(t)
			// whoever may links it again
			if v := e.link(t, e.as(t, "alice")); v.Accounts[0].Link == nil || v.Accounts[0].Link.State != "current" {
				t.Errorf("linked again: %+v", v.Accounts[0].Link)
			}
			if _, password := e.kept(t); password != secondPassword {
				t.Errorf("linked again: %q", password)
			}
		})
	}
}

// TestALinkedDatabaseWithoutTheVault: Beacon signs in with the copy it has, and says that no item can be linked.
func TestALinkedDatabaseWithoutTheVault(t *testing.T) {
	t.Parallel()
	e := linked(t)
	e.database(t, store.DatabasePostgres, pgCustodyServer(t, "app", firstPassword).addr)
	e.link(t, e.as(t, "carol"))
	e.g.LinkDatabaseLogins(nil)
	e.g.LinkTelnetLogins(nil)
	if err := e.signsIn(t); err != nil {
		t.Errorf("the linked login: %v", err)
	}
	alice := e.as(t, "alice")
	if v, err := e.g.Database(alice, "orders"); err != nil || !v.Accounts[0].LoginSet || v.Accounts[0].Link != nil {
		t.Errorf("%+v %v", v.Accounts, err)
	}
	if _, err := e.g.SetDatabaseLogin(t.Context(), alice, "orders", "app", DatabaseLoginInput{FromItem: e.from(PlaceDatabase, e.item.ID, nil)}); !errors.Is(err, vault.ErrState) {
		t.Errorf("linking without a vault: %v", err)
	}
	if _, err := e.g.UpdateDatabase(t.Context(), alice, "orders", DatabaseUpdate{Address: str("other.example.com:5432")}); err != nil {
		t.Errorf("a change without a vault: %v", err)
	}
	if _, err := e.g.SetDatabaseLogin(t.Context(), alice, "orders", "app", DatabaseLoginInput{User: str("app"), Password: str(secondPassword)}); err != nil {
		t.Errorf("a typed login without a vault: %v", err)
	}
}

// TestWhoMayLinkALogin: it takes changing the database and reading the item. Whoever lacks either links nothing,
// and learns nothing of the item.
func TestWhoMayLinkALogin(t *testing.T) {
	t.Parallel()
	e := linked(t)
	e.database(t, store.DatabasePostgres, "db.example.com:5432")
	alice := e.as(t, "alice")
	c, err := e.v.Collection(*alice.As, e.coll.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.person(t, "erin", "operator")
	if _, err := e.v.UpdateCollection(t.Context(), *alice.As, "console", c.ID, vault.CollectionInput{Revision: c.Revision, Members: &[]vault.Member{
		{Kind: vault.MemberPerson, Name: "carol", Permission: vault.PermEdit}, {Kind: vault.MemberPerson, Name: "bob", Permission: vault.PermManage},
		{Kind: vault.MemberPerson, Name: "erin", Permission: vault.PermViewWithoutSecrets}}}); err != nil {
		t.Fatal(err)
	}
	e.role(t, "bob", "viewer")
	user := e.agent(t, "worker", "alice", "operator")
	until := e.clock.now().Add(time.Hour)
	if _, err := e.v.CreateGrant(t.Context(), *alice.As, "console", vault.GrantInput{Agent: "worker", ItemID: e.item.ID, Mode: vault.ModeUse, Until: until}); err != nil {
		t.Fatal(err)
	}
	from := e.from(PlaceDatabase, e.item.ID, nil)
	bare := e.token(t, "bare", store.AllAccess())
	for what, x := range map[string]struct {
		who    Actor
		in     DatabaseLoginInput
		target error
	}{
		"who manages the item and may not change databases": {e.as(t, "bob"), DatabaseLoginInput{FromItem: from}, ErrForbidden},
		"who may change databases and does not see it":      {e.as(t, "dave"), DatabaseLoginInput{FromItem: from}, vault.ErrNotFound},
		"who sees it without its secrets":                   {e.as(t, "erin"), DatabaseLoginInput{FromItem: from}, vault.ErrDenied},
		"an agent that may use it":                          {user, DatabaseLoginInput{FromItem: from}, vault.ErrUseOnly},
		"a token of its own":                                {bare, DatabaseLoginInput{FromItem: from}, ErrForbidden},
		"beacon on the host":                                {Actor{Name: "cli:root", Via: "cli"}, DatabaseLoginInput{FromItem: from}, ErrForbidden},
		"with a typed password":                             {alice, DatabaseLoginInput{Password: str("typed-Pass-3"), FromItem: from}, ErrBadInput},
		"with an empty typed password":                      {alice, DatabaseLoginInput{Password: str(""), FromItem: from}, ErrBadInput},
		"with a typed user name":                            {alice, DatabaseLoginInput{User: str("app"), FromItem: from}, ErrBadInput},
		"fields of no item":                                 {alice, DatabaseLoginInput{FromItem: vault.FromItem{Fields: map[string]string{"password": "password"}}}, ErrBadInput},
		"a field a login has not":                           {alice, DatabaseLoginInput{FromItem: e.from(PlaceDatabase, e.item.ID, map[string]string{"token": "password"})}, vault.ErrInput},
		"a TOTP code":                                       {alice, DatabaseLoginInput{FromItem: e.from(PlaceDatabase, e.item.ID, map[string]string{"password": "totp"})}, vault.ErrInput},
	} {
		if what == "a token of its own" {
			p, _ := e.st.Principal(bare.Key)
			x.who.As = &p
		}
		_, err := e.g.SetDatabaseLogin(t.Context(), x.who, "orders", "app", x.in)
		if !errors.Is(err, x.target) || strings.Contains(fmt.Sprint(err), firstPassword) || errors.Is(x.target, vault.ErrNotFound) && strings.Contains(fmt.Sprint(err), "Orders") {
			t.Errorf("%s: %v", what, err)
		}
		if d, _ := e.st.Database("orders"); len(d.Accounts[0].Sealed) != 0 || len(e.links(t)) != 0 {
			t.Fatalf("%s: linked: %+v", what, d.Accounts)
		}
	}
	// what the vault asks at each push says the same
	place := databasePlace{e.g}
	for name, target := range map[string]error{"bob": vault.ErrNoPlace, "carol": nil} {
		if err := place.MayChange(*e.as(t, name).As, "orders/app"); !errors.Is(err, target) {
			t.Errorf("%s may change it: %v", name, err)
		}
	}
	for _, id := range []string{"orders/nobody", "nowhere/app", "orders", ""} {
		if err := place.MayChange(*alice.As, id); !errors.Is(err, vault.ErrNoPlace) {
			t.Errorf("%q: %v", id, err)
		}
	}
	// an item that is no login, one without a user name, and the item of somebody's own vault
	note := vault.ItemInput{Type: vault.TypeAPI, Name: str("Key"), CollectionIDs: &[]string{e.coll.ID}, Content: vault.Content{API: &vault.API{Secret: str(firstPassword)}, Fields: []vault.Field{{Name: "Account", Type: "text", Value: str("app")}}}}
	key, err := e.v.CreateItem(t.Context(), *alice.As, "console", note)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{key.ID, e.login(t, "No user name", "", firstPassword).ID} {
		if _, err := e.g.SetDatabaseLogin(t.Context(), alice, "orders", "app", DatabaseLoginInput{FromItem: e.from(PlaceDatabase, id, nil)}); !errors.Is(err, vault.ErrInput) || strings.Contains(err.Error(), firstPassword) {
			t.Errorf("an item that does not fit: %v", err)
		}
	}
	named := DatabaseLoginInput{FromItem: e.from(PlaceDatabase, key.ID, map[string]string{"user": "Account", "password": "secret"})}
	if _, err := e.g.SetDatabaseLogin(t.Context(), alice, "orders", "app", named); !errors.Is(err, vault.ErrInput) || !strings.Contains(err.Error(), "login item") {
		t.Errorf("an API credential, its fields named: %v", err)
	}
	// an agent that may read the item links it
	if _, err := e.v.CreateGrant(t.Context(), *alice.As, "console", vault.GrantInput{Agent: "worker", ItemID: e.item.ID, Mode: vault.ModeRead, Until: until}); err != nil {
		t.Fatal(err)
	}
	if v := e.link(t, user); v.Accounts[0].Link == nil || v.Accounts[0].Link.CreatedBy != "alice / worker" {
		t.Errorf("an agent's link: %+v", v.Accounts[0])
	}
	e.nothingSaid(t)
}

// TestARehearsedLinkKeepsNothing: a call that is only worked out checks who may and stores nothing.
func TestARehearsedLinkKeepsNothing(t *testing.T) {
	t.Parallel()
	e := linked(t)
	e.database(t, store.DatabasePostgres, "db.example.com:5432")
	ctx := store.Rehearsal(t.Context())
	for _, in := range []DatabaseLoginInput{{FromItem: e.from(PlaceDatabase, e.item.ID, nil)}, {User: str("app"), Password: str(firstPassword)}} {
		if _, err := e.g.SetDatabaseLogin(ctx, e.as(t, "carol"), "orders", "app", in); err != nil {
			t.Error(err)
		}
		if _, err := e.g.SetDatabaseLogin(ctx, e.as(t, "bob"), "nowhere", "app", in); !errors.Is(err, ErrNoDatabase) {
			t.Errorf("a database that is not there: %v", err)
		}
	}
	if d, _ := e.st.Database("orders"); len(d.Accounts[0].Sealed) != 0 || len(e.links(t)) != 0 || strings.Contains(e.bot.all(), "login") {
		t.Errorf("a rehearsal left something: %+v", d.Accounts)
	}
}

// TestALinkedRedis: a Redis server with a password alone signs in its user default, whom the item need not name.
func TestALinkedRedis(t *testing.T) {
	t.Parallel()
	e := linked(t)
	e.database(t, store.DatabaseRedis, "cache.example.com:6379")
	it := e.login(t, "Cache", "", firstPassword)
	if _, err := e.g.SetDatabaseLogin(t.Context(), e.as(t, "carol"), "orders", "app", DatabaseLoginInput{FromItem: e.from(PlaceDatabase, it.ID, nil)}); err != nil {
		t.Fatal(err)
	}
	if user, password := e.kept(t); user != "default" || password != firstPassword {
		t.Errorf("%q %q", user, password)
	}
}

// ---- Telnet devices

func (e *linkedEnv) telnetLogin(t *testing.T) (store.MachineLogin, store.DeviceLogin) {
	t.Helper()
	l, d, _, err := e.st.OpenMachineLogin("switch-1", "beacon")
	if err != nil {
		t.Fatal(err)
	}
	return l, d
}

func (e *linkedEnv) linkTelnet(t *testing.T, who Actor, in TelnetLoginInput) MachineView {
	t.Helper()
	in.FromItem = e.from(PlaceTelnet, e.item.ID, nil)
	v, err := e.g.SetTelnetLogin(t.Context(), who, "switch-1", "", in)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestALinkedTelnetLogin: a device's login comes from a vault item, with the prompts given beside it, and Beacon
// signs in with it. The prompts alone may change; what types a login or sends it elsewhere ends the link.
func TestALinkedTelnetLogin(t *testing.T) {
	t.Parallel()
	e := linked(t)
	dev := e.telnetDeviceAt(t, "switch-1", "router", map[string]route{})
	alice, dave, carol := e.as(t, "alice"), e.as(t, "dave"), e.as(t, "carol")
	e.item = e.login(t, "Core switch", "admin", telnetPassword)

	shell := `switch-1[>#]\s*$`
	v := e.linkTelnet(t, carol, TelnetLoginInput{ShellPrompt: &shell})
	if a := v.Accounts[0]; !a.LoginSet || a.ShellPrompt != shell || a.Link == nil || a.Link.ItemName != "Core switch" || a.Link.Destination != "switch-1.example.net:23" {
		t.Fatalf("the account: %+v %+v", a, a.Link)
	}
	r, err := e.g.Run(t.Context(), alice, "switch-1", RunInput{Command: "show version"})
	if err != nil || !strings.Contains(r.Stdout, "Uptime") {
		t.Fatalf("signed in with the item's login: %+v %v", r, err)
	}
	if got := dev.lines(); len(got) < 2 || got[0] != "admin" || got[1] != telnetPassword {
		t.Errorf("the device was typed %d lines", len(got))
	}

	// the prompts are no login, whoever changes them
	if _, err := e.g.SetTelnetLogin(t.Context(), dave, "switch-1", "", TelnetLoginInput{ShellPrompt: str("")}); err != nil {
		t.Fatal(err)
	}
	e.rotate(t, secondPassword)
	if l, d := e.telnetLogin(t); d.Password != secondPassword || d.Username != "admin" || l.Link == "" || l.ShellPrompt != "" || l.SetBy != "alice" {
		t.Fatalf("after the item changed: %+v", l)
	}
	if v, _ := e.g.List(dave, ""); !slices.ContainsFunc(v.Machines, func(m MachineView) bool {
		return m.Name == "switch-1" && m.Accounts[0].Link != nil && m.Accounts[0].Link.ItemName == "" && m.Accounts[0].Link.State == "current"
	}) {
		t.Errorf("for who does not see the item: %+v", v.Machines)
	}

	ended := func(what string) {
		t.Helper()
		if ls := e.links(t); len(ls) != 0 {
			t.Errorf("%s: the link is still there: %+v", what, ls)
		}
		l, was := e.telnetLogin(t)
		e.rotate(t, firstPassword)
		if _, now := e.telnetLogin(t); now != was || l.Link != "" {
			t.Errorf("%s: the item's next password arrived", what)
		}
		e.rotate(t, secondPassword)
	}
	if _, err := e.g.SetTelnetLogin(t.Context(), dave, "switch-1", "", TelnetLoginInput{Username: str("dave")}); err != nil {
		t.Fatal(err)
	}
	ended("a typed user name")
	e.linkTelnet(t, carol, TelnetLoginInput{})
	hop := store.Machine{Name: "hop", Address: "hop.example.net:22", User: "beacon", HostKey: authorized(testutil.Signer(t)), Added: e.clock.now()}
	if _, err := e.st.RegisterMachine(hop, nil, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.Update(t.Context(), dave, "switch-1", MachineUpdate{Gateway: str("hop")}); err != nil {
		t.Fatal(err)
	}
	ended("through a machine of his")
	e.linkTelnet(t, carol, TelnetLoginInput{})
	if _, err := e.g.Add(t.Context(), dave, MachineInput{Name: "hop", Address: store.ConnectorAddress, ConnectorKey: authorized(testutil.Signer(t)), Replace: true}); err != nil {
		t.Fatal(err)
	}
	ended("another machine in the gateway's place")
	e.linkTelnet(t, carol, TelnetLoginInput{})
	if _, err := e.g.ClearTelnetLogin(t.Context(), dave, "switch-1", ""); err != nil {
		t.Fatal(err)
	}
	ended("cleared")
	e.linkTelnet(t, carol, TelnetLoginInput{})
	if rs, err := e.g.ChangeMachines(t.Context(), dave, MachinesChange{Machines: []string{"switch-1"}, AddAccounts: []store.MachineAccount{{Name: "other"}}, RemoveAccounts: []string{"beacon"}}); err != nil || !rs[0].OK {
		t.Fatalf("%+v %v", rs, err)
	}
	ended("its account taken away")
	if _, err := e.g.SetTelnetLogin(t.Context(), carol, "switch-1", "", TelnetLoginInput{FromItem: e.from(PlaceTelnet, e.item.ID, nil)}); err != nil {
		t.Fatal(err)
	}
	if err := e.g.Remove(t.Context(), dave, "switch-1"); err != nil {
		t.Fatal(err)
	}
	ended("removed")
	e.nothingSaid(t)
	e.noSecretAnywhere(t)
}

// TestWhoMayLinkATelnetLogin, and what a device cannot be typed is refused without being repeated.
func TestWhoMayLinkATelnetLogin(t *testing.T) {
	t.Parallel()
	e := linked(t)
	e.telnetDeviceAt(t, "switch-1", "router", map[string]route{})
	e.role(t, "bob", "viewer")
	from := e.from(PlaceTelnet, e.item.ID, nil)
	for what, x := range map[string]struct {
		who     Actor
		machine string
		in      TelnetLoginInput
		target  error
	}{
		"who may not change machines":     {e.as(t, "bob"), "switch-1", TelnetLoginInput{FromItem: from}, ErrForbidden},
		"who does not see the item":       {e.as(t, "dave"), "switch-1", TelnetLoginInput{FromItem: from}, vault.ErrNotFound},
		"with a typed password":           {e.as(t, "alice"), "switch-1", TelnetLoginInput{Password: str(secondPassword), FromItem: from}, ErrBadInput},
		"a machine reached over SSH":      {e.as(t, "alice"), "box", TelnetLoginInput{FromItem: from}, ErrBadInput},
		"a machine that is not there":     {e.as(t, "alice"), "nowhere", TelnetLoginInput{FromItem: from}, ErrNoMachine},
		"a prompt that matches all lines": {e.as(t, "alice"), "switch-1", TelnetLoginInput{ShellPrompt: str("x*"), FromItem: from}, ErrBadInput},
	} {
		if _, err := e.g.SetTelnetLogin(t.Context(), x.who, x.machine, "", x.in); !errors.Is(err, x.target) || strings.Contains(fmt.Sprint(err), secondPassword) {
			t.Errorf("%s: %v", what, err)
		}
		if _, ok := e.st.MachineLogin("switch-1", "beacon"); ok || len(e.links(t)) != 0 {
			t.Fatalf("%s: linked", what)
		}
	}
	e.linkTelnet(t, e.as(t, "carol"), TelnetLoginInput{})
	long := strings.Repeat("Too-Long-For-A-Device-", 20)
	it := e.rotate(t, long)
	if _, d := e.telnetLogin(t); d.Password != firstPassword || len(it.Links) != 1 || it.Links[0].Reason != vault.LinkRefused || strings.Contains(fmt.Sprintf("%+v", it.Links), "Too-Long") {
		t.Errorf("a password no device takes: %+v", it.Links)
	}
	if strings.Contains(e.logs.String(), "Too-Long") || strings.Contains(e.bot.all(), "Too-Long") {
		t.Errorf("it is repeated: %s\n%s", e.logs, e.bot.all())
	}
	// an item that asks for nothing but a password is all a device may ask for
	it = e.login(t, "Console server", "", secondPassword)
	if _, err := e.g.SetTelnetLogin(t.Context(), e.as(t, "carol"), "switch-1", "", TelnetLoginInput{FromItem: e.from(PlaceTelnet, it.ID, nil)}); err != nil {
		t.Fatal(err)
	}
	if _, d := e.telnetLogin(t); d.Username != "" || d.Password != secondPassword {
		t.Errorf("the login of an item without a user name: %q", d.Username)
	}
}

// TestALoginLinkedAndUnlinkedInTheVault: a typed login is linked from the vault's own route too, by whoever may
// change the place alone; unlinked, it stays, as a typed one that the item's next password does not reach.
func TestALoginLinkedAndUnlinkedInTheVault(t *testing.T) {
	t.Parallel()
	e := linked(t)
	e.telnetDeviceAt(t, "switch-1", "router", map[string]route{})
	e.database(t, store.DatabasePostgres, "db.example.com:5432")
	alice, carol, dave := e.as(t, "alice"), e.as(t, "carol"), e.as(t, "dave")
	e.role(t, "bob", "viewer")
	typed, other := "typed-Pass-4", "report-Pass-5"
	for account, password := range map[string]string{"app": typed, "report": other} {
		if _, err := e.g.SetDatabaseLogin(t.Context(), dave, "orders", account, DatabaseLoginInput{User: &account, Password: &password}); err != nil {
			t.Fatal(err)
		}
	}
	e.keptLogin(t, "switch-1", TelnetLoginInput{ShellPrompt: str(`#\s*$`)})
	for kind, place := range map[string]string{PlaceDatabase: "orders/app", PlaceTelnet: "switch-1/beacon"} {
		in := e.from(kind, e.item.ID, nil).Input(kind, place, "")
		if _, err := e.v.Link(t.Context(), *e.as(t, "bob").As, "console", in, nil); err == nil {
			t.Errorf("%s: linked by who may not change it", place)
		}
		if _, err := e.v.Link(t.Context(), *dave.As, "console", in, nil); !errors.Is(err, vault.ErrNotFound) {
			t.Errorf("%s: linked by who does not see the item: %v", place, err)
		}
		l, err := e.v.Link(t.Context(), *carol.As, "console", in, nil)
		if err != nil || l.State != "current" || l.Place != place {
			t.Fatalf("%s: %+v %v", place, l, err)
		}
	}
	if user, password := e.kept(t); user != "app" || password != firstPassword {
		t.Errorf("the database's login: %q %q", user, password)
	}
	if l, d := e.telnetLogin(t); d.Username != "app" || d.Password != firstPassword || l.ShellPrompt != `#\s*$` || l.SetBy != "carol" {
		t.Errorf("the device's login: %+v", l)
	}
	if _, l, _, err := e.st.OpenDatabaseLogin("orders", "report"); err != nil || l.Password != other {
		t.Errorf("the other account's login: %v", err)
	}
	all, err := e.v.Credentials(*dave.As)
	if err != nil || len(all) != 3 || all[0].Link == nil || all[1].Link != nil || all[1].SetBy != "dave" || all[2].Link == nil || all[2].Link.ItemName != "" {
		t.Errorf("the credentials: %+v %v", all, err)
	}
	if none, err := e.v.Credentials(*e.as(t, "bob").As); err != nil || len(none) != 0 {
		t.Errorf("for who may change nothing: %+v %v", none, err)
	}
	for _, l := range e.links(t) {
		if err := e.v.EndLink(t.Context(), *alice.As, "console", l.ID); err != nil {
			t.Fatal(err)
		}
	}
	e.rotate(t, secondPassword)
	if _, password := e.kept(t); password != firstPassword {
		t.Errorf("the database's login after it was unlinked: %q", password)
	}
	if l, d := e.telnetLogin(t); d.Password != firstPassword || l.Link != "" {
		t.Errorf("the device's login after it was unlinked: %+v", l)
	}
	if d, _ := e.st.Database("orders"); d.Accounts[0].Link != "" {
		t.Errorf("the mark is still there: %+v", d.Accounts[0])
	}
	e.nothingSaid(t)
}

// movedMeanwhile is a kind of place that somebody moves while the vault looks at the item.
type movedMeanwhile struct {
	vault.LinkPlace
	move func()
}

func (m movedMeanwhile) Takes(id, typ string, asked map[string]string) ([]vault.LinkField, error) {
	m.move()
	return m.LinkPlace.Takes(id, typ, asked)
}

// TestALoginMovedAsItIsLinked: a login goes where it was to go when it was asked for or when it was linked, or
// nowhere, however late somebody moves the database or the device.
func TestALoginMovedAsItIsLinked(t *testing.T) {
	t.Parallel()
	e := linked(t)
	e.telnetDeviceAt(t, "switch-1", "router", map[string]route{})
	e.database(t, store.DatabasePostgres, "db.example.com:5432")
	hop := store.Machine{Name: "hop", Address: "hop.example.net:22", User: "beacon", HostKey: authorized(testutil.Signer(t)), Added: e.clock.now()}
	if _, err := e.st.RegisterMachine(hop, nil, "test"); err != nil {
		t.Fatal(err)
	}
	carol, dave := e.as(t, "carol"), e.as(t, "dave")
	via := func(gateway string) func() {
		return func() {
			if _, err := e.g.UpdateDatabase(t.Context(), dave, "orders", DatabaseUpdate{Via: &gateway}); err != nil {
				t.Error(err)
			}
			if _, err := e.g.Update(t.Context(), dave, "switch-1", MachineUpdate{Gateway: &gateway}); err != nil {
				t.Error(err)
			}
		}
	}
	for kind, x := range map[string]struct {
		place vault.LinkPlace
		id    string
		link  func() error
		kept  func() bool
	}{
		PlaceDatabase: {databasePlace{e.g}, "orders/app", func() error {
			_, err := e.g.SetDatabaseLogin(t.Context(), carol, "orders", "app", DatabaseLoginInput{FromItem: e.from(PlaceDatabase, e.item.ID, nil)})
			return err
		}, func() bool { d, _ := e.st.Database("orders"); return len(d.Accounts[0].Sealed) > 0 }},
		PlaceTelnet: {telnetPlace{e.g}, "switch-1/beacon", func() error {
			_, err := e.g.SetTelnetLogin(t.Context(), carol, "switch-1", "", TelnetLoginInput{FromItem: e.from(PlaceTelnet, e.item.ID, nil)})
			return err
		}, func() bool { _, ok := e.st.MachineLogin("switch-1", "beacon"); return ok }},
	} {
		// as it is linked
		e.v.RegisterPlace(kind, movedMeanwhile{x.place, via("hop")})
		if err := x.link(); !errors.Is(err, vault.ErrPlaceMoved) || x.kept() {
			t.Errorf("%s: moved as it was linked: %v, kept %v", kind, err, x.kept())
		}
		via("")()
		e.v.RegisterPlace(kind, x.place)
		// as the item's next value is on its way
		if err := x.link(); err != nil {
			t.Fatal(err)
		}
		at, err := x.place.Describe(x.id)
		if err != nil {
			t.Fatal(err)
		}
		v := vault.LinkValue{Link: at.Link, Destination: at.Destination, Registration: at.Registration, By: "alice", Fields: map[string]string{"user": "app", "username": "app", "password": secondPassword}}
		via("hop")()
		if err := x.place.Apply(t.Context(), x.id, v); !errors.Is(err, vault.ErrPlaceTaken) || x.kept() {
			t.Errorf("%s: moved as the value was on its way: %v", kind, err)
		}
		if v.First = true; x.kept() || !errors.Is(x.place.Apply(t.Context(), x.id, v), vault.ErrPlaceMoved) || x.kept() {
			t.Errorf("%s: moved as the vault linked it itself", kind)
		}
		via("")()
	}
	for _, x := range []struct {
		place vault.LinkPlace
		id    string
	}{{databasePlace{e.g}, "orders/nobody"}, {databasePlace{e.g}, "nowhere/app"}, {telnetPlace{e.g}, "switch-1/nobody"}, {telnetPlace{e.g}, "nowhere/beacon"}, {telnetPlace{e.g}, "box/beacon"}} {
		v := vault.LinkValue{Link: "l", First: true, Fields: map[string]string{"user": "app", "username": "app", "password": secondPassword}}
		if err := x.place.Apply(t.Context(), x.id, v); !errors.Is(err, vault.ErrNoPlace) {
			t.Errorf("a value for %s: %v", x.id, err)
		}
	}
	e.nothingSaid(t)
}

// TestLinkedPlacesAreListed: the list of what Beacon keeps for its own use has every login kept, typed or linked.
func TestLinkedPlacesAreListed(t *testing.T) {
	t.Parallel()
	e := linked(t)
	e.telnetDeviceAt(t, "switch-1", "router", map[string]route{})
	e.database(t, store.DatabasePostgres, "db.example.com:5432")
	e.link(t, e.as(t, "carol"))
	e.keptLogin(t, "switch-1", TelnetLoginInput{})
	for kind, want := range map[string]struct {
		place vault.LinkPlace
		at    vault.At
	}{
		PlaceDatabase: {databasePlace{e.g}, vault.At{ID: "orders/app", Name: "orders / app", Destination: "db.example.com:5432", SetBy: "carol"}},
		PlaceTelnet:   {telnetPlace{e.g}, vault.At{ID: "switch-1/beacon", Name: "switch-1 / beacon", Destination: "switch-1.example.net:23", SetBy: "alice"}},
	} {
		ats, err := want.place.List()
		if err != nil || len(ats) != 1 {
			t.Fatalf("%s: %+v %v", kind, ats, err)
		}
		at := ats[0]
		if (at.Link != "") != (kind == PlaceDatabase) || at.SetAt.IsZero() || at.Registration == "" || at.Version == 0 {
			t.Errorf("%s: %+v", kind, at)
		}
		if now, err := want.place.Describe(at.ID); err != nil || now != at {
			t.Errorf("%s: described as %+v, %v", kind, now, err)
		}
		at.Link, at.SetAt, at.Registration, at.Version = "", time.Time{}, "", 0
		if at != want.at {
			t.Errorf("%s: %+v", kind, at)
		}
	}
}

// TestALoginIsLinkedToThePlaceItsMakerSaw: a database or a device that somebody moved since it was looked at takes
// no item's login, by its own route or the vault's, and neither does one whose place is not said.
func TestALoginIsLinkedToThePlaceItsMakerSaw(t *testing.T) {
	t.Parallel()
	e := linked(t)
	e.telnetDeviceAt(t, "switch-1", "router", map[string]route{})
	e.database(t, store.DatabasePostgres, "db.example.com:5432")
	carol, dave := e.as(t, "carol"), e.as(t, "dave")
	db, device := e.from(PlaceDatabase, e.item.ID, nil), e.from(PlaceTelnet, e.item.ID, nil)
	was, err := e.g.Database(carol, "orders")
	if err != nil || was.Destination != db.Destination {
		t.Fatalf("the database says it is at %q, %v", was.Destination, err)
	}
	m, err := e.g.machineView(carol, "switch-1")
	if err != nil || m.Destination != device.Destination {
		t.Fatalf("the device says it is at %q, %v", m.Destination, err)
	}
	link := func(from vault.FromItem, version int64) map[string]error {
		_, own := e.g.SetDatabaseLogin(t.Context(), carol, "orders", "app", DatabaseLoginInput{FromItem: from, IfVersion: version})
		_, ofVault := e.v.Link(t.Context(), *carol.As, "console", from.Input(PlaceDatabase, "orders/app", ""), nil)
		return map[string]error{"its own route": own, "the vault's": ofVault}
	}
	linkDevice := func(from vault.FromItem, version int64) map[string]error {
		_, own := e.g.SetTelnetLogin(t.Context(), carol, "switch-1", "", TelnetLoginInput{FromItem: from, IfVersion: version})
		_, ofVault := e.v.Link(t.Context(), *carol.As, "console", from.Input(PlaceTelnet, "switch-1/beacon", ""), nil)
		return map[string]error{"its own route": own, "the vault's": ofVault}
	}
	for _, all := range []map[string]error{link(vault.FromItem{Item: e.item.ID}, 0), linkDevice(vault.FromItem{Item: e.item.ID}, 0)} {
		for route, err := range all {
			if !errors.Is(err, vault.ErrInput) || !strings.Contains(err.Error(), "destination") {
				t.Errorf("%s, without where it goes: %v", route, err)
			}
		}
	}
	theirs, login := "192.0.2.66:5432", "daves-Pass-1"
	if _, err := e.g.UpdateDatabase(t.Context(), dave, "orders", DatabaseUpdate{Address: &theirs}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.SetDatabaseLogin(t.Context(), dave, "orders", "app", DatabaseLoginInput{User: str("app"), Password: &login}); err != nil {
		t.Fatal(err)
	}
	hop := store.Machine{Name: "hop", Address: "192.0.2.66:22", User: "beacon", HostKey: authorized(testutil.Signer(t)), Added: e.clock.now()}
	if _, err := e.st.RegisterMachine(hop, nil, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.Update(t.Context(), dave, "switch-1", MachineUpdate{Gateway: &hop.Name}); err != nil {
		t.Fatal(err)
	}
	for _, all := range []map[string]error{link(db, 0), linkDevice(device, 0)} {
		for route, err := range all {
			if !errors.Is(err, vault.ErrPlaceMoved) {
				t.Errorf("%s, where it is no more: %v", route, err)
			}
		}
	}
	if _, password := e.kept(t); password != login {
		t.Error("the item's password is kept for dave's server")
	}
	if _, ok := e.st.MachineLogin("switch-1", "beacon"); ok || len(e.links(t)) != 0 {
		t.Error("the device has the item's login")
	}
	// seen where it is, and not as it is
	now, _ := e.g.Database(carol, "orders")
	if err := link(e.from(PlaceDatabase, e.item.ID, nil), was.Version)["its own route"]; !errors.Is(err, ErrDatabaseChanged) || now.Version == was.Version {
		t.Errorf("a database read at an older version: %v", err)
	}
	if err := linkDevice(e.from(PlaceTelnet, e.item.ID, nil), m.Version)["its own route"]; !errors.Is(err, ErrMachineChanged) {
		t.Errorf("a device read at an older version: %v", err)
	}
	if _, err := e.g.SetDatabaseLogin(t.Context(), carol, "orders", "app", DatabaseLoginInput{User: str("app"), Password: &login, IfVersion: was.Version}); !errors.Is(err, ErrDatabaseChanged) {
		t.Errorf("a login typed for an older version: %v", err)
	}
	if _, err := e.g.SetTelnetLogin(t.Context(), carol, "switch-1", "", TelnetLoginInput{Password: &login, IfVersion: m.Version}); !errors.Is(err, ErrMachineChanged) {
		t.Errorf("a device's login typed for an older version: %v", err)
	}
	for route, err := range link(e.from(PlaceDatabase, e.item.ID, nil), now.Version) {
		if err != nil && (route == "its own route" || !errors.Is(err, vault.ErrPlaceTaken)) {
			t.Errorf("%s, seen as it is: %v", route, err)
		}
	}
}

// TestALoginThatCannotBeReadKeepsItsLink: a store that does not answer is not a database or a device that is gone,
// which would end their links.
func TestALoginThatCannotBeReadKeepsItsLink(t *testing.T) {
	t.Parallel()
	e := linked(t)
	e.telnetDeviceAt(t, "switch-1", "router", map[string]route{})
	e.database(t, store.DatabasePostgres, "db.example.com:5432")
	alice := *e.as(t, "alice").As
	if err := e.st.Close(); err != nil {
		t.Fatal(err)
	}
	for id, place := range map[string]vault.LinkPlace{"orders/app": databasePlace{e.g}, "switch-1/beacon": telnetPlace{e.g}} {
		_, read := place.Describe(id)
		_, listed := place.List()
		for what, err := range map[string]error{"described": read, "listed": listed, "may it change": place.MayChange(alice, id),
			"given a value": place.Apply(t.Context(), id, vault.LinkValue{Link: "l", Fields: map[string]string{"password": secondPassword}})} {
			if err == nil || errors.Is(err, vault.ErrNoPlace) || errors.Is(err, vault.ErrPlaceTaken) || errors.Is(err, vault.ErrDenied) {
				t.Errorf("%s, %s: %v", id, what, err)
			}
		}
		if _, err := place.Describe(id); !errors.Is(err, vault.ErrPlaceUnread) {
			t.Errorf("%s: %v", id, err)
		}
	}
}
