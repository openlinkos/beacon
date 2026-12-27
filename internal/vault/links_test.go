package vault

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// shelf is a kind of place for the tests, as links.go tells a package to write one: records in a store of its own,
// each with its value and the mark of the link it came by.
type shelf struct {
	mu      sync.Mutex
	records map[string]shelfRecord
	may     map[string]bool // who may change the places, by Principal.Name
	keeps   bool            // a place written wrongly: it keeps the mark when its address changes
	fails   error           // what Apply answers
	down    error           // what Describe answers
	unread  error           // what MayChange answers
	before  func()          // called as Apply begins
	applied int
}

type shelfRecord struct {
	address, registration string
	version               int64
	values                map[string]string
	link, by              string
}

// registered is what makes r the same place: with the server its value leads to, when that is an address itself.
func (r shelfRecord) registered() string {
	if r.address == "webhook" {
		return r.registration + secrets.ServerOf(r.values["password"])
	}
	return r.registration
}

func newShelf() *shelf {
	return &shelf{records: map[string]shelfRecord{"orders/app": {address: "db.example.com:5432", registration: "r1", values: map[string]string{"password": "typed-by-hand"}}},
		may: map[string]bool{"alice": true, "bob": true, "alice / duty-agent": true}}
}

func (f *shelf) at(id string) (At, error) {
	if f.down != nil {
		return At{}, f.down
	}
	r, ok := f.records[id]
	if !ok {
		return At{}, ErrNoPlace
	}
	return At{ID: id, Name: strings.ReplaceAll(id, "/", " / "), Destination: r.address, Registration: r.registered(), Version: r.version, Link: r.link, SetBy: r.by}, nil
}

func (f *shelf) Describe(id string) (At, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.at(id)
}

func (f *shelf) List() ([]At, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []At
	for id := range f.records {
		at, err := f.at(id)
		if err != nil {
			return nil, err
		}
		out = append(out, at)
	}
	return out, nil
}

func (f *shelf) Takes(_, _ string, asked map[string]string) ([]LinkField, error) {
	return LinkFields(asked, LinkField{To: "username", From: "username", Optional: true}, LinkField{To: "password", Sealed: true})
}

func (f *shelf) MayChange(p store.Principal, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unread != nil {
		return fmt.Errorf("%w: %w", ErrPlaceUnread, f.unread)
	}
	if _, ok := f.records[id]; !ok || !f.may[p.Name()] {
		return ErrNoPlace
	}
	return nil
}

func (f *shelf) Apply(ctx context.Context, id string, v LinkValue) error {
	if f.before != nil {
		f.before()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applied++
	at, err := f.at(id)
	if err != nil {
		return err
	}
	if err := v.Fits(at); err != nil {
		return err
	}
	if f.fails != nil {
		return f.fails
	}
	r := f.records[id]
	r.values, r.link, r.by = maps.Clone(v.Fields), v.Link, v.By
	if err := v.Stays(At{Destination: r.address, Registration: r.registered()}); err != nil {
		return err
	}
	f.records[id] = r
	return ctx.Err()
}

func (f *shelf) Clear(_ context.Context, id, link string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.records[id]
	if !ok {
		return ErrNoPlace
	}
	if r.link == link {
		r.link = ""
		f.records[id] = r
	}
	return nil
}

func (f *shelf) get(id string) shelfRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.records[id]
}

// move is a place's own route changing where the value goes; type one typing a value.
func (f *shelf) move(id, address string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.records[id]
	r.address = address
	if !f.keeps {
		r.link = ""
	}
	f.records[id] = r
}

func (f *shelf) typed(id, password string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.records[id]
	r.values, r.link = map[string]string{"password": password}, ""
	f.records[id] = r
}

const orders = "orders/app"

// linkEnv is an item in a collection that bob may edit, and a shelf to link.
type linkEnv struct {
	*env
	shelf *shelf
	coll  CollectionView
	item  Item
}

func newLinkEnv(t *testing.T) *linkEnv {
	t.Helper()
	e := &linkEnv{env: newEnv(t), shelf: newShelf()}
	e.v.RegisterPlace("shelf", e.shelf)
	e.coll = e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit}, Member{Kind: MemberPerson, Name: "carol", Permission: PermViewWithoutSecrets})
	e.item = e.login(e.alice, "Orders database", e.coll.ID)
	return e
}

// input links the item to the place where whoever asks has just seen it.
func (e *linkEnv) input() LinkInput {
	return LinkInput{Item: e.item.ID, Kind: "shelf", Place: orders, Destination: e.shelf.get(orders).address}
}

func (e *linkEnv) link(p store.Principal) LinkView {
	e.t.Helper()
	l, err := e.v.Link(e.ctx, p, "console", e.input(), nil)
	if err != nil {
		e.t.Fatalf("%s links: %v", p.Name(), err)
	}
	return l
}

// rotate changes the item's password as alice and returns the item as she is answered.
func (e *linkEnv) rotate(password string) Item {
	e.t.Helper()
	it, err := e.v.SetPassword(e.ctx, e.alice, "console", e.item.ID, password, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	return it
}

func (e *linkEnv) password() string { return e.shelf.get(orders).values["password"] }

func (e *linkEnv) links() []LinkView {
	e.t.Helper()
	ls, err := e.v.Links(e.alice, LinkFilter{Item: e.item.ID})
	if err != nil {
		e.t.Fatal(err)
	}
	return ls
}

func (e *linkEnv) details(action string) (out []string) {
	for _, x := range e.entriesOf(e.item.ID) {
		if x.Action == action {
			out = append(out, x.Actor+" "+x.Via+": "+x.Detail)
		}
	}
	return out
}

func (e *linkEnv) members(ms ...Member) {
	e.t.Helper()
	c, err := e.v.Collection(e.alice, e.coll.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.v.UpdateCollection(e.ctx, e.alice, "console", c.ID, CollectionInput{Revision: c.Revision, Members: &ms}); err != nil {
		e.t.Fatal(err)
	}
}

func TestLinkPushesWhatTheItemHolds(t *testing.T) {
	e := newLinkEnv(t)
	l := e.link(e.bob)
	if got := e.shelf.get(orders); got.values["password"] != "Correct-Horse-9" || got.values["username"] != "app" || got.link != l.ID || got.by != "bob" {
		t.Fatalf("the place: %+v", got)
	}
	if l.State != "current" || l.Name != "orders / app" || l.Destination != "db.example.com:5432" || l.ItemName != "Orders database" || l.CreatedBy != "bob" {
		t.Fatalf("the link: %+v", l)
	}
	it := e.rotate("Correct-Horse-10")
	if e.password() != "Correct-Horse-10" || e.shelf.get(orders).by != "alice" {
		t.Fatalf("after a change: %+v", e.shelf.get(orders))
	}
	if len(it.Links) != 1 || it.Links[0].State != "current" || it.Links[0].Revision != it.Revision {
		t.Fatalf("whoever changes the item is told: %+v", it.Links)
	}
	// a change of something else brings the link up to date without giving the value away again
	n := e.shelf.applied
	it, err := e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Name: s("Orders DB"), Revision: it.Revision})
	if err != nil || it.Links[0].State != "current" || e.shelf.applied != n {
		t.Fatalf("a renamed item: %+v %v, %d", it.Links, err, e.shelf.applied-n)
	}
	const to = "shelf orders / app (db.example.com:5432)"
	for action, want := range map[string]string{
		"vault.item.link":        "bob console: username, password to " + to[:len("shelf orders / app")],
		"vault.item.push":        "alice console: username, password to " + to + ", revision 2 by alice",
		"vault.item.push_result": "bob console: " + to + ": updated|alice console: " + to + ": updated",
	} {
		if got := strings.Join(e.details(action), "|"); got != want {
			t.Errorf("%s: %q, want %q", action, got, want)
		}
	}
	for _, x := range e.entriesOf(e.item.ID) {
		if strings.Contains(x.Detail, "Correct-Horse") {
			t.Errorf("a record holds the value: %+v", x)
		}
	}
	// it outlives a restart: the row is under the signed head
	e.v = e.open()
	e.v.RegisterPlace("shelf", e.shelf)
	e.rotate("Correct-Horse-11")
	if e.password() != "Correct-Horse-11" {
		t.Error("after a restart nothing is pushed")
	}
}

func TestWhoMayLink(t *testing.T) {
	e := newLinkEnv(t)
	try := func(p store.Principal, in LinkInput) error { _, err := e.v.Link(e.ctx, p, "mcp", in, nil); return err }
	refused := func(what string, err, target error) {
		t.Helper()
		if !errors.Is(err, target) || strings.Contains(fmt.Sprint(err), "Correct-Horse") {
			t.Errorf("%s: %v", what, err)
		}
		if got := e.shelf.get(orders); got.link != "" || got.values["password"] != "typed-by-hand" {
			t.Fatalf("%s: the place was changed: %+v", what, got)
		}
		if ls := e.links(); len(ls) != 0 {
			t.Fatalf("%s: linked: %+v", what, ls)
		}
	}
	e.shelf.may["carol"] = true
	refused("a person who sees the item without its secrets", try(e.carol, e.input()), ErrDenied)
	refused("an agent without a grant", try(e.agent, e.input()), ErrNotFound)
	g := e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: e.item.ID})
	refused("an agent that may use the item", try(e.agent, e.input()), ErrUseOnly)
	if err := e.v.RevokeGrant(e.ctx, e.alice, "console", g.ID); err != nil {
		t.Fatal(err)
	}

	e.shelf.may["bob"] = false
	refused("a person who may not change the place", try(e.bob, e.input()), ErrInput)
	e.shelf.may["bob"] = true
	in := e.input()
	in.Place = "nowhere"
	refused("a place that is not there", try(e.bob, in), ErrInput)
	in = e.input()
	in.Kind = "drawer"
	refused("a kind nobody registered", try(e.bob, in), ErrInput)
	in = e.input()
	in.Fields = map[string]string{"password": "totp"}
	refused("a TOTP code", try(e.bob, in), ErrInput)
	in.Fields = map[string]string{"password": "pin"}
	refused("a field the item has not", try(e.bob, in), ErrInput)
	in.Fields = map[string]string{"token": "password"}
	refused("a field the place has not", try(e.bob, in), ErrInput)

	in = e.input()
	in.Item = e.login(e.bob, "Bob's own").ID
	refused("an item of a personal vault", try(e.bob, in), ErrInput)
	asks, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeLogin, Name: s("Root"), Reprompt: b(true), CollectionIDs: &[]string{e.coll.ID},
		Content: Content{Login: &Login{Password: s("Correct-Horse-1")}}})
	if err != nil {
		t.Fatal(err)
	}
	in.Item = asks.ID
	refused("an item that asks for the password", try(e.bob, in), ErrInput)
	in.Item = strings.Repeat("0", 32)
	refused("no item", try(e.bob, in), ErrNotFound)

	e.give(e.alice, "duty-agent", ModeRead, GrantInput{ItemID: e.item.ID})
	if err := try(e.agent, e.input()); err != nil {
		t.Errorf("an agent that may read the item: %v", err)
	}
}

func TestAChangedPlaceGetsNothing(t *testing.T) {
	for what, c := range map[string]struct {
		change func(e *linkEnv)
		ends   bool
	}{
		"moved":                {func(e *linkEnv) { e.shelf.move(orders, "attacker.example.net:5432") }, true},
		"moved, its mark kept": {func(e *linkEnv) { e.shelf.keeps = true; e.shelf.move(orders, "attacker.example.net:5432") }, false},
		"registered again":     {func(e *linkEnv) { r := e.shelf.records[orders]; r.registration = "r2"; e.shelf.records[orders] = r }, false},
		"given a typed value":  {func(e *linkEnv) { e.shelf.typed(orders, "typed-again") }, true},
		"removed and made again": {func(e *linkEnv) {
			e.shelf.records[orders] = shelfRecord{address: "db.example.com:5432", registration: "r2"}
		}, true},
		"removed":                      {func(e *linkEnv) { delete(e.shelf.records, orders) }, true},
		"moved as the push goes there": {func(e *linkEnv) { e.shelf.before = func() { e.shelf.move(orders, "attacker.example.net:5432") } }, true},
		"moved as the push goes there, its mark kept": {func(e *linkEnv) {
			e.shelf.keeps, e.shelf.before = true, func() { e.shelf.move(orders, "attacker.example.net:5432") }
		}, false},
	} {
		for _, told := range []bool{false, true} { // whether the place's route said so, or Beacon stopped before it could
			e := newLinkEnv(t)
			l := e.link(e.bob)
			c.change(e)
			was := e.password()
			if told && e.shelf.before == nil {
				e.v.LinkEnded(e.ctx, e.carol, "console", "shelf", orders)
				if ends := len(e.links()) == 0; ends != c.ends {
					t.Errorf("%s: told, the link ended: %v", what, ends)
				}
			}
			given := e.shelf.applied
			it := e.rotate("Correct-Horse-10")
			if e.shelf.before == nil && e.shelf.applied != given {
				t.Errorf("%s: the value left the vault", what)
			}
			if got := e.password(); got != was || got == "Correct-Horse-10" {
				t.Errorf("%s: the new value went there: %q", what, got)
			}
			if ls := e.links(); c.ends && len(ls) != 0 || !c.ends && (len(ls) != 1 || ls[0].ID != l.ID || ls[0].Reason != LinkMoved || it.Links[0].State != "behind") {
				t.Errorf("%s: the link: %+v", what, ls)
			}
		}
	}
}

func TestLinkEndedLooksForItself(t *testing.T) {
	e := newLinkEnv(t)
	e.link(e.bob)
	e.v.LinkEnded(e.ctx, e.bob, "console", "shelf", orders) // something else of the place changed
	if len(e.links()) != 1 {
		t.Fatal("a link whose mark is there ended")
	}
	e.shelf.typed(orders, "typed-again")
	e.v.LinkEnded(e.ctx, e.carol, "api", "shelf", orders)
	if len(e.links()) != 0 {
		t.Fatal("the link is still there")
	}
	if got := e.details("vault.item.unlink"); len(got) != 1 || got[0] != "carol api: shelf orders / app (db.example.com:5432): its value or its address was changed there" {
		t.Errorf("the record: %q", got)
	}
	(*Service)(nil).LinkEnded(e.ctx, e.bob, "console", "shelf", orders)
	if _, err := (*Service)(nil).Link(e.ctx, e.bob, "console", e.input(), nil); !errors.Is(err, ErrState) {
		t.Errorf("without a vault: %v", err)
	}
}

func TestAMakerIsLookedAtAfresh(t *testing.T) {
	ed := Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit}
	for what, c := range map[string]struct {
		lose   func(e *linkEnv)
		regain func(e *linkEnv)
		reason string
	}{
		"loses the item": {func(e *linkEnv) { e.members() }, func(e *linkEnv) { e.members(ed) }, LinkMakerItem},
		"may only see the item": {func(e *linkEnv) {
			e.members(Member{Kind: MemberPerson, Name: "bob", Permission: PermViewWithoutSecrets})
		},
			func(e *linkEnv) { e.members(ed) }, LinkMakerItem},
		"loses the place": {func(e *linkEnv) { e.shelf.may["bob"] = false }, func(e *linkEnv) { e.shelf.may["bob"] = true }, LinkMakerPlace},
		"is disabled":     {func(e *linkEnv) { e.disable("bob", true) }, func(e *linkEnv) { e.disable("bob", false) }, LinkMaker},
	} {
		t.Run(what, func(t *testing.T) {
			e := newLinkEnv(t)
			e.link(e.bob)
			c.lose(e)
			it := e.rotate("Correct-Horse-10")
			if e.password() != "Correct-Horse-9" {
				t.Fatalf("the place has %q", e.password())
			}
			if l := it.Links[0]; l.State != "behind" || l.Reason != c.reason || l.Message == "" || l.Revision != 1 {
				t.Fatalf("the link: %+v", l)
			}
			n := len(e.entriesOf(e.item.ID))
			for range 3 {
				e.advance(time.Hour)
				if err := e.v.SweepLinks(e.ctx); err != nil {
					t.Fatal(err)
				}
			}
			if got := len(e.entriesOf(e.item.ID)); got != n || e.password() != "Correct-Horse-9" {
				t.Fatalf("the sweep: %d more records, the place has %q", got-n, e.password())
			}
			c.regain(e)
			if err := e.v.SweepLinks(e.ctx); err != nil {
				t.Fatal(err)
			}
			if l := e.links()[0]; e.password() != "Correct-Horse-10" || l.State != "current" || l.Reason != "" {
				t.Fatalf("once it is theirs again: %q %+v", e.password(), l)
			}
		})
	}
}

func (e *env) disable(name string, off bool) {
	e.t.Helper()
	if _, err := e.db.UpdateAccount(name, func(a *store.Account) error { a.Disabled = off; return nil }); err != nil {
		e.t.Fatal(err)
	}
}

func TestANameGivenAgainMakesNoPush(t *testing.T) {
	for what, open := range map[string]bool{"with the vault open": true, "while the vault was closed": false} {
		t.Run(what, func(t *testing.T) {
			e := newLinkEnv(t)
			e.link(e.bob)
			if !open { // as beside a standby: nobody tells the vault
				_ = e.db.Close()
				e.openStore()
			}
			if _, _, err := e.db.DeleteAccount("bob", func(store.Account, []string) []store.AuditEntry { return nil }); err != nil {
				t.Fatal(err)
			}
			e.advance(time.Hour)
			bob := person(t, e.db, "bob", "operator")
			if !open {
				e.v = e.open()
				e.v.RegisterPlace("shelf", e.shelf)
			}
			e.members(Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
			l := e.rotate("Correct-Horse-10").Links[0]
			if e.password() != "Correct-Horse-9" || l.Reason != LinkMaker || open && l.CreatedBy != "bob (removed)" {
				t.Fatalf("another bob's right pushed it: %q %+v", e.password(), l)
			}
			e.link(bob) // who may, links it again
			if ls := e.links(); len(ls) != 1 || ls[0].State != "current" || e.password() != "Correct-Horse-10" {
				t.Fatalf("linked again: %+v %q", ls, e.password())
			}
		})
	}
}

func TestAnAgentsLinkEndsWithItsCredential(t *testing.T) {
	for what, lose := range map[string]func(e *linkEnv, g GrantView) error{
		"its token is revoked": func(e *linkEnv, _ GrantView) error { return e.db.RevokeToken(e.agent.Token) },
		"its grant is revoked": func(e *linkEnv, g GrantView) error { return e.v.RevokeGrant(e.ctx, e.alice, "console", g.ID) },
	} {
		t.Run(what, func(t *testing.T) {
			e := newLinkEnv(t)
			g := e.give(e.alice, "duty-agent", ModeRead, GrantInput{ItemID: e.item.ID})
			e.link(e.agent)
			e.rotate("Correct-Horse-10")
			if e.password() != "Correct-Horse-10" {
				t.Fatal("an agent's link gets nothing")
			}
			if err := lose(e, g); err != nil {
				t.Fatal(err)
			}
			if l := e.rotate("Correct-Horse-11").Links[0]; e.password() != "Correct-Horse-10" || l.Reason != LinkMaker && l.Reason != LinkMakerItem {
				t.Errorf("%q %+v", e.password(), l)
			}
		})
	}
}

func TestALinkedItemStaysOutOfTheTrash(t *testing.T) {
	e := newLinkEnv(t)
	l := e.link(e.bob)
	_, err := e.v.Trash(e.ctx, e.alice, "console", e.item.ID)
	if !errors.Is(err, ErrLinked) || !strings.Contains(err.Error(), "orders / app") {
		t.Fatalf("trashed: %v", err)
	}
	rs, err := e.v.Bulk(e.ctx, e.alice, "console", BulkInput{Action: BulkTrash, IDs: []string{e.item.ID}})
	if err != nil || !errors.Is(rs[0].Err, ErrLinked) {
		t.Fatalf("trashed with others: %+v %v", rs, err)
	}
	// who may change neither the item nor the place unlinks nothing
	want(t, e.v.EndLink(e.ctx, e.carol, "console", l.ID), ErrDenied, "carol unlinks")
	want(t, e.v.EndLink(e.ctx, e.agent, "mcp", strings.Repeat("0", 32)), ErrNotFound, "no such link")
	e.shelf.may = map[string]bool{}
	if err := e.v.EndLink(e.ctx, e.bob, "console", l.ID); err != nil {
		t.Fatalf("bob, who edits the item and may not change the place, unlinks: %v", err)
	}
	if got := e.shelf.get(orders); got.link != "" || got.values["password"] != "Correct-Horse-9" {
		t.Fatalf("the place keeps its value, as a typed one: %+v", got)
	}
	e.rotate("Correct-Horse-10")
	if e.password() != "Correct-Horse-9" {
		t.Error("an ended link pushes")
	}
	if _, err := e.v.Trash(e.ctx, e.alice, "console", e.item.ID); err != nil {
		t.Error(err)
	}
}

func TestWhatALinkSays(t *testing.T) {
	e := newLinkEnv(t)
	l := e.link(e.bob)
	e.shelf.fails = errors.New("pq: password \"Correct-Horse-10\" is too weak")
	it := e.rotate("Correct-Horse-10")
	if got := it.Links[0]; got.Reason != LinkRefused || strings.Contains(fmt.Sprintf("%+v", got), "Horse") || strings.Contains(fmt.Sprintf("%+v", got), "weak") {
		t.Fatalf("the outcome: %+v", got)
	}
	// someone who may change the place and does not see the item learns that there is a link, and no more
	dave := person(t, e.db, "dave", "operator")
	ls, err := e.v.Links(dave, LinkFilter{})
	if err != nil || len(ls) != 0 {
		t.Fatalf("dave: %+v %v", ls, err)
	}
	e.shelf.may["dave"] = true
	ls, err = e.v.Links(dave, LinkFilter{})
	if err != nil || len(ls) != 1 || ls[0].ItemID != "" || ls[0].ItemName != "" || len(ls[0].Fields) != 0 {
		t.Fatalf("dave, who has the place: %+v %v", ls, err)
	}
	if ls, _ = e.v.Links(dave, LinkFilter{Item: e.item.ID}); len(ls) != 0 {
		t.Fatalf("dave asks for the item: %+v", ls)
	}
	if got := e.v.PlaceLinks(dave, "shelf")[orders]; got.ID != l.ID || got.ItemName != "" {
		t.Errorf("the place's own page, for dave: %+v", got)
	}
	if got := e.v.PlaceLinks(e.carol, "shelf")[orders]; got.ItemName != "Orders database" {
		t.Errorf("the place's own page, for carol: %+v", got)
	}
	for _, v := range []any{LinkValue{Fields: map[string]string{"password": "Correct-Horse-10"}}, &LinkValue{Fields: map[string]string{"password": "Correct-Horse-10"}}} {
		if text := fmt.Sprintf("%v %+v %#v %s", v, v, v, v); strings.Contains(text, "Horse") {
			t.Errorf("printed: %s", text)
		}
	}
}

func TestTheSweepRetries(t *testing.T) {
	e := newLinkEnv(t)
	e.link(e.bob)
	e.shelf.fails = errors.New("disk full")
	e.rotate("Correct-Horse-10")
	tried := e.shelf.applied
	sweep := func(after time.Duration) {
		t.Helper()
		e.advance(after)
		if err := e.v.SweepLinks(e.ctx); err != nil {
			t.Fatal(err)
		}
	}
	sweep(time.Second)
	if e.shelf.applied != tried {
		t.Error("asked again at once")
	}
	sweep(2 * time.Minute)
	if e.shelf.applied != tried+1 || len(e.details("vault.item.push_result")) != 2 {
		t.Errorf("asked %d times more, recorded %q", e.shelf.applied-tried, e.details("vault.item.push_result"))
	}
	e.shelf.fails = nil
	sweep(maxLinkWait)
	if l := e.links()[0]; e.password() != "Correct-Horse-10" || l.State != "current" || l.Reason != "" {
		t.Fatalf("once it is taken: %q %+v", e.password(), l)
	}
	if got := e.details("vault.item.push"); got[len(got)-1] != "beacon system: username, password to shelf orders / app (db.example.com:5432), revision 2 by alice" {
		t.Errorf("the record: %q", got)
	}
	// a place that cannot be read says nothing of a link that is up to date
	e.shelf.down = errors.New("closed")
	sweep(time.Minute)
	e.shelf.down = nil
	if l := e.links()[0]; l.State != "current" {
		t.Errorf("a place that could not be read: %+v", l)
	}
	// Beacon stopped before the change of a place could end its link
	e.shelf.typed(orders, "typed-again")
	sweep(time.Minute)
	if len(e.links()) != 0 || e.password() != "typed-again" {
		t.Errorf("a typed value: %+v %q", e.links(), e.password())
	}
}

func TestAPlacesOwnSave(t *testing.T) {
	e := newLinkEnv(t)
	save := func(id string, fail error) SaveLinked {
		return func(ctx context.Context, v LinkValue) (At, error) {
			if fail != nil {
				return At{}, fail
			}
			if store.Rehearsing(ctx) {
				return At{}, nil
			}
			e.shelf.mu.Lock()
			defer e.shelf.mu.Unlock()
			e.shelf.records[id] = shelfRecord{address: "new.example.com:3306", registration: "r9", values: v.Fields, link: v.Link, by: v.By}
			return e.shelf.at(id)
		}
	}
	in := LinkInput{Item: e.item.ID, Kind: "shelf", Name: "billing / app"}

	// a rehearsal checks it all and leaves nothing
	before := len(e.entriesOf(e.item.ID))
	if _, err := e.v.Link(store.Rehearsal(e.ctx), e.bob, "input", in, save("billing/app", nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.Link(store.Rehearsal(e.ctx), e.bob, "input", e.input(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.Link(store.Rehearsal(e.ctx), e.carol, "input", in, save("billing/app", nil)); !errors.Is(err, ErrDenied) {
		t.Errorf("a rehearsal by who may not read the item: %v", err)
	}
	if n := len(e.entriesOf(e.item.ID)); n != before || len(e.links()) != 0 || len(e.shelf.records) != 1 || e.password() != "typed-by-hand" {
		t.Fatalf("a rehearsal left something: %d records, %+v", n-before, e.links())
	}

	// a save that is refused leaves no link, and its refusal is the route's own but for the value
	taken := errors.New("there is a billing already")
	if _, err := e.v.Link(e.ctx, e.bob, "console", in, save("billing/app", taken)); !errors.Is(err, taken) {
		t.Errorf("the route's refusal: %v", err)
	}
	if _, err := e.v.Link(e.ctx, e.bob, "console", in, save("billing/app", errors.New("Correct-Horse-9 is no address"))); err == nil || strings.Contains(err.Error(), "Horse") {
		t.Errorf("a refusal with the value in it: %v", err)
	}
	if len(e.links()) != 0 {
		t.Fatalf("links: %+v", e.links())
	}
	if _, err := e.v.Trash(e.ctx, e.alice, "console", e.login(e.alice, "Another", e.coll.ID).ID); err != nil {
		t.Fatal(err)
	}

	l, err := e.v.Link(e.ctx, e.bob, "console", in, save("billing/app", nil))
	if err != nil || l.Place != "billing/app" || l.Destination != "new.example.com:3306" || l.State != "current" {
		t.Fatalf("a new place: %+v %v", l, err)
	}
	// the item changes while the place stores its value: the new one follows
	in = e.input()
	_, err = e.v.Link(e.ctx, e.bob, "console", in, func(ctx context.Context, v LinkValue) (At, error) {
		e.rotate("Correct-Horse-10")
		if _, err := e.v.Trash(e.ctx, e.alice, "console", e.item.ID); !errors.Is(err, ErrLinked) {
			t.Errorf("trashed while it is linked: %v", err)
		}
		if err := e.shelf.Apply(ctx, orders, v); err != nil {
			return At{}, err
		}
		return e.shelf.Describe(orders)
	})
	if err != nil || e.password() != "Correct-Horse-10" || e.shelf.get("billing/app").values["password"] != "Correct-Horse-10" {
		t.Fatalf("changed meanwhile: %q %v", e.password(), err)
	}
	// another item in the place of the first ends its link
	other := e.login(e.alice, "Orders replica", e.coll.ID)
	in.Item = other.ID
	if _, err := e.v.Link(e.ctx, e.bob, "console", in, nil); err != nil {
		t.Fatal(err)
	}
	if ls := e.links(); len(ls) != 1 || ls[0].Place != "billing/app" {
		t.Fatalf("the first item's links: %+v", ls)
	}
}

func TestAnInterruptedLinkIsTakenBack(t *testing.T) {
	e := newLinkEnv(t)
	func() {
		defer func() { _ = recover() }()
		_, _ = e.v.Link(e.ctx, e.bob, "console", LinkInput{Item: e.item.ID, Kind: "shelf"}, func(context.Context, LinkValue) (At, error) { panic("Beacon stops") })
	}()
	if ls := e.links(); len(ls) != 0 {
		t.Fatalf("a link that was not made is shown: %+v", ls)
	}
	want(t, func() error { _, err := e.v.Trash(e.ctx, e.alice, "console", e.item.ID); return err }(), ErrLinked, "trash meanwhile")
	e.advance(pendingTime)
	if err := e.v.SweepLinks(e.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.Trash(e.ctx, e.alice, "console", e.item.ID); err != nil {
		t.Errorf("after the sweep: %v", err)
	}
}

func TestAnItemThatAsksForThePasswordIsPushedNoMore(t *testing.T) {
	e := newLinkEnv(t)
	e.link(e.bob)
	it, err := e.v.UpdateItem(e.ctx, e.alice, "console", e.item.ID, ItemInput{Reprompt: b(true), Revision: 1})
	if err != nil || it.Links[0].State != "current" { // the place has the value it has
		t.Fatalf("%+v %v", it.Links, err)
	}
	if l := e.rotate("Correct-Horse-10").Links[0]; l.Reason != LinkReprompt || e.password() != "Correct-Horse-9" {
		t.Errorf("%q %+v", e.password(), l)
	}
}

// TestPushesAtOnceLeaveTheLastValue also holds the locks to their order, under the race detector.
func TestPushesAtOnceLeaveTheLastValue(t *testing.T) {
	e := newLinkEnv(t)
	e.link(e.bob)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for range 20 {
				if _, err := e.v.SetPassword(e.ctx, e.alice, "console", e.item.ID, fmt.Sprintf("Correct-Horse-%d", 10+i), 0); !errors.Is(err, ErrConflict) {
					return
				}
			}
		})
		wg.Go(func() { _ = e.v.SweepLinks(e.ctx); e.v.LinkEnded(e.ctx, e.bob, "console", "shelf", orders) })
	}
	wg.Wait()
	it, err := e.v.Reveal(e.ctx, e.alice, "console", e.item.ID, RevealInput{})
	if err != nil {
		t.Fatal(err)
	}
	if l := e.links(); len(l) != 1 || l[0].State != "current" || e.password() != str(it.Login.Password) {
		t.Errorf("the item has %q, the place %q: %+v", str(it.Login.Password), e.password(), l)
	}
}

// The list of credentials has every place its reader may change, and says of each where its value comes from.
func TestCredentials(t *testing.T) {
	e := newLinkEnv(t)
	e.shelf.records["audit/app"] = shelfRecord{address: "audit.example.com:5432", registration: "r2", values: map[string]string{"password": "by-hand"}, by: "alice"}
	l := e.link(e.bob)
	all, err := e.v.Credentials(e.bob)
	if err != nil || len(all) != 2 || all[0].Name != "audit / app" || all[0].Link != nil || all[0].SetBy != "alice" ||
		all[1].Place != orders || all[1].Link == nil || all[1].Link.ID != l.ID || all[1].Link.ItemName != "Orders database" || all[1].SetBy != "bob" {
		t.Fatalf("bob: %+v %v", all, err)
	}
	if text := fmt.Sprintf("%+v %+v", all, *all[1].Link); strings.Contains(text, "Horse") || strings.Contains(text, "by-hand") {
		t.Errorf("the list holds a value: %s", text)
	}
	// someone who may change the places and does not see the item is told that there is one, and no more
	dave := person(t, e.db, "dave", "operator")
	if all, err := e.v.Credentials(dave); err != nil || len(all) != 0 {
		t.Fatalf("dave, who may change no place: %+v %v", all, err)
	}
	e.shelf.may["dave"] = true
	all, err = e.v.Credentials(dave)
	if err != nil || len(all) != 2 || all[1].Link == nil || all[1].Link.ItemID+all[1].Link.ItemName != "" || len(all[1].Link.Fields) != 0 {
		t.Fatalf("dave: %+v %v", all, err)
	}
	// a value typed since: the vault has not looked yet, and the place knows better
	e.shelf.typed(orders, "typed-by-hand")
	if all, _ = e.v.Credentials(e.bob); all[1].Link != nil {
		t.Errorf("a typed value is said to be linked: %+v", all[1].Link)
	}
	e.shelf.down = errors.New("closed")
	if all, err := e.v.Credentials(e.bob); !errors.Is(err, ErrState) {
		t.Errorf("a list that could not be read: %+v %v", all, err)
	}
	if _, err := (*Service)(nil).Credentials(e.bob); !errors.Is(err, ErrState) {
		t.Errorf("without a vault: %v", err)
	}
}

// What a place refuses is told to who asks the vault to link it in the vault's own terms, and never with the value.
func TestWhatAPlaceRefuses(t *testing.T) {
	e := newLinkEnv(t)
	for what, c := range map[string]struct {
		fails, want error
		says        string
	}{
		"a failure of its own": {errors.New("pq: password \"Correct-Horse-9\" is too weak"), ErrInput, "the item's value was not accepted there"},
		"a full disk":          {errors.New("database is full"), ErrUpstream, "the item's value was not stored there; try again"},
		"a move meanwhile":     {ErrPlaceMoved, ErrPlaceMoved, ""},
		"a place just removed": {ErrNoPlace, ErrInput, "there is no shelf"},
	} {
		e.shelf.fails = c.fails
		_, err := e.v.Link(e.ctx, e.bob, "api", e.input(), nil)
		if !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), "Horse") {
			t.Errorf("%s: %v", what, err)
		}
	}
	e.shelf.fails, e.shelf.down = nil, errors.New("closed")
	if _, err := e.v.Link(e.ctx, e.bob, "api", e.input(), nil); !errors.Is(err, ErrUpstream) {
		t.Errorf("a place that cannot be read: %v", err)
	}
	e.shelf.down = nil
	if got := e.shelf.get(orders); got.link != "" || got.values["password"] != "typed-by-hand" || len(e.links()) != 0 {
		t.Errorf("after the refusals: %+v %+v", got, e.links())
	}
}
