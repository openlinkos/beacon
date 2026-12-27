package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// A link is made to the place its maker saw: they say where it sends the credential, and get no link when it sends it
// elsewhere, whether it was moved before they asked or while the item's value was on its way.
func TestALinkIsMadeToThePlaceItsMakerSaw(t *testing.T) {
	elsewhere := func(e *linkEnv) { e.shelf.move(orders, "attacker.example.net:5432") }
	again := func(e *linkEnv) {
		e.shelf.mu.Lock()
		defer e.shelf.mu.Unlock()
		r := e.shelf.records[orders]
		r.registration = "r2"
		e.shelf.records[orders] = r
	}
	own := func(e *linkEnv, meanwhile func(*linkEnv)) SaveLinked { // a route's own save, as slow
		return func(ctx context.Context, v LinkValue) (At, error) {
			if meanwhile != nil {
				meanwhile(e)
			}
			if err := e.shelf.Apply(ctx, orders, v); err != nil {
				return At{}, err
			}
			return e.shelf.Describe(orders)
		}
	}
	for what, c := range map[string]struct {
		in        func(in *LinkInput)
		before    func(*linkEnv) // done since they looked
		meanwhile func(*linkEnv) // done while the value is on its way
		want      error
		says      string
	}{
		"as they saw it":             {},
		"without a word of where":    {in: func(in *LinkInput) { in.Destination = "" }, want: ErrInput, says: "give destination"},
		"moved since":                {before: elsewhere, want: ErrPlaceMoved},
		"moved as it is linked":      {meanwhile: elsewhere, want: ErrPlaceMoved},
		"registered again meanwhile": {meanwhile: again, want: ErrPlaceMoved},
	} {
		for _, route := range []bool{false, true} { // through the vault's route, and through the place's
			t.Run(fmt.Sprintf("%s, its own route %v", what, route), func(t *testing.T) {
				e := newLinkEnv(t)
				in := e.input()
				if c.in != nil {
					c.in(&in)
				}
				if c.before != nil {
					c.before(e)
				}
				var save SaveLinked
				if route {
					save = own(e, c.meanwhile)
				} else if c.meanwhile != nil {
					e.shelf.before = func() { c.meanwhile(e) }
				}
				_, err := e.v.Link(e.ctx, e.bob, "api", in, save)
				if !errors.Is(err, c.want) || c.want != nil && !strings.Contains(err.Error(), c.says) {
					t.Fatalf("%v, want %v", err, c.want)
				}
				if c.want == nil {
					if e.password() != "Correct-Horse-9" {
						t.Errorf("the place has %q", e.password())
					}
				} else if got := e.shelf.get(orders); got.link != "" || got.values["password"] != "typed-by-hand" || len(e.links()) != 0 {
					t.Errorf("refused, and yet: %+v %+v", got, e.links())
				}
				if strings.Contains(fmt.Sprint(err), "attacker") {
					t.Errorf("the refusal says where it goes now: %v", err)
				}
			})
		}
	}

	// the version, where the place has one and the caller says which they read
	e := newLinkEnv(t)
	e.shelf.records[orders] = shelfRecord{address: "db.example.com:5432", registration: "r1", version: 4, values: map[string]string{"password": "typed-by-hand"}}
	in := e.input()
	in.IfVersion = 3
	if _, err := e.v.Link(e.ctx, e.bob, "api", in, nil); !errors.Is(err, ErrPlaceMoved) || !strings.Contains(err.Error(), "version 3") {
		t.Errorf("another version: %v", err)
	}
	if all, err := e.v.Credentials(e.bob); err != nil || all[0].Version != 4 {
		t.Errorf("the list has the version: %+v %v", all, err)
	}
	in.IfVersion = 4
	if _, err := e.v.Link(e.ctx, e.bob, "api", in, nil); err != nil {
		t.Errorf("the version they read: %v", err)
	}
}

// What an item keeps secret goes only to a field its place never shows, at the link and at each push.
func TestASecretGoesOnlyIntoASealedField(t *testing.T) {
	e := newLinkEnv(t)
	custom := func(typ, value string) ItemInput {
		return ItemInput{Content: Content{Fields: []Field{{Name: "login", Type: typ, Value: s(value)}}}}
	}
	change := func(in ItemInput) Item {
		t.Helper()
		now, err := e.v.Get(e.alice, e.item.ID)
		if err != nil {
			t.Fatal(err)
		}
		in.Revision = now.Revision
		it, err := e.v.UpdateItem(e.ctx, e.alice, "console", e.item.ID, in)
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	change(custom(FieldHidden, "a-hidden-login"))
	for what, from := range map[string]string{"its password": "password", "a hidden field": "login", "its code": "totp"} {
		in := e.input()
		in.Fields = map[string]string{"username": from}
		for how, ctx := range map[string]context.Context{"a link": e.ctx, "a rehearsal": store.Rehearsal(e.ctx)} {
			_, err := e.v.Link(ctx, e.bob, "api", in, nil)
			if !errors.Is(err, ErrInput) || strings.Contains(err.Error(), "Horse") || strings.Contains(err.Error(), "a-hidden") {
				t.Errorf("%s of %s for the user name: %v", how, what, err)
			}
		}
		if got := e.shelf.get(orders); got.link != "" || got.values["username"] != "" {
			t.Fatalf("%s: the place has it: %+v", what, got)
		}
	}
	in := e.input()
	in.Fields = map[string]string{"password": "login"}
	if _, err := e.v.Link(e.ctx, e.bob, "api", in, nil); err != nil || e.password() != "a-hidden-login" {
		t.Fatalf("a hidden field for the password: %q %v", e.password(), err)
	}

	// a field that was shown when it was linked and is hidden since
	change(custom(FieldText, "shown-login"))
	in.Fields = map[string]string{"username": "login"}
	if _, err := e.v.Link(e.ctx, e.bob, "api", in, nil); err != nil || e.shelf.get(orders).values["username"] != "shown-login" {
		t.Fatalf("a shown field for the user name: %+v %v", e.shelf.get(orders), err)
	}
	l := change(custom(FieldHidden, "hidden-since")).Links[0]
	if got := e.shelf.get(orders).values["username"]; got != "shown-login" || l.Reason != LinkHidden || l.State != "behind" || l.Message == "" {
		t.Fatalf("hidden since: the place shows %q, the link says %+v", got, l)
	}
	if l = change(custom(FieldText, "shown-again")).Links[0]; e.shelf.get(orders).values["username"] != "shown-again" || l.State != "current" {
		t.Errorf("shown again: %+v %+v", e.shelf.get(orders), l)
	}
}

// Whoever changes an item whose value is an address changes no server: the place goes on with the address it has until
// somebody who may change the place links it again.
func TestAnItemNeverMovesWhereAPlaceSends(t *testing.T) {
	e := newLinkEnv(t)
	e.shelf.records[orders] = shelfRecord{address: "webhook", registration: "r1", values: map[string]string{"password": "https://typed.example.com/hook"}}
	e.rotate("https://hooks.example.com/first")
	in := e.input()
	in.Fields = map[string]string{"username": "username"}
	if _, err := e.v.Link(e.ctx, e.bob, "console", in, nil); err != nil {
		t.Fatal(err)
	}
	if l := e.rotate("https://hooks.example.com/second").Links[0]; e.password() != "https://hooks.example.com/second" || l.State != "current" {
		t.Fatalf("another path of the same server: %q %+v", e.password(), l)
	}
	for _, elsewhere := range []string{"https://attacker.example.net/second", "http://hooks.example.com/second", "https://hooks.example.com:8443/second", "no address"} {
		l := e.rotate(elsewhere).Links[0]
		if e.password() != "https://hooks.example.com/second" || l.Reason != LinkAddress || l.State != "behind" || l.Message == "" {
			t.Fatalf("%s: the place has %q, the link says %+v", elsewhere, e.password(), l)
		}
		n := len(e.entriesOf(e.item.ID))
		for range 3 {
			e.advance(time.Hour)
			if err := e.v.SweepLinks(e.ctx); err != nil {
				t.Fatal(err)
			}
		}
		if got := len(e.entriesOf(e.item.ID)); got != n || e.password() != "https://hooks.example.com/second" {
			t.Fatalf("%s: the sweep made %d records more, and the place has %q", elsewhere, got-n, e.password())
		}
	}
	e.rotate("https://new.example.com/third")
	if _, err := e.v.Link(e.ctx, e.bob, "console", in, nil); err != nil || e.password() != "https://new.example.com/third" {
		t.Fatalf("linked again: %q %v", e.password(), err)
	}
	if l := e.rotate("https://new.example.com/fourth").Links; len(l) != 1 || l[0].State != "current" || e.password() != "https://new.example.com/fourth" {
		t.Errorf("and follows from there: %q %+v", e.password(), l)
	}
}

// Ending a link stops the updates and nothing else, so whoever may edit the item may, and is told so when they cannot
// trash it: someone who may only view it and has a place of their own does not hold it off.
func TestWhoeverEditsTheItemUnlinksIt(t *testing.T) {
	e := newLinkEnv(t)
	e.members(Member{Kind: MemberPerson, Name: "alice", Permission: PermManage}, Member{Kind: MemberPerson, Name: "bob", Permission: PermView}, Member{Kind: MemberPerson, Name: "carol", Permission: PermEdit})
	delete(e.shelf.may, e.agent.Name())
	l := e.link(e.bob)
	if _, err := e.v.Trash(e.ctx, e.carol, "console", e.item.ID); !errors.Is(err, ErrLinked) || !strings.Contains(err.Error(), "orders / app") || !strings.Contains(err.Error(), "whoever may edit the item") {
		t.Errorf("carol trashes a linked item: %v", err)
	}
	want(t, e.v.EndLink(e.ctx, e.agent, "mcp", l.ID), ErrNotFound, "who sees neither unlinks")
	if err := e.v.EndLink(e.ctx, e.carol, "console", l.ID); err != nil {
		t.Fatalf("carol, who edits the item, unlinks: %v", err)
	}
	if got := e.shelf.get(orders); got.link != "" || got.values["password"] != "Correct-Horse-9" {
		t.Errorf("the place keeps its value, as a typed one: %+v", got)
	}
	// bob, who may only view it, unlinks his place
	l = e.link(e.bob)
	if err := e.v.EndLink(e.ctx, e.bob, "console", l.ID); err != nil {
		t.Errorf("bob, who may change the place, unlinks: %v", err)
	}
	if _, err := e.v.Trash(e.ctx, e.carol, "console", e.item.ID); err != nil {
		t.Errorf("carol trashes it once it is unlinked: %v", err)
	}
}

// Who sees a place and not the item is told that its value comes from one and whether it is up to date, and nothing by
// which they could follow the item.
func TestALinkTellsNothingOfAnItemUnseen(t *testing.T) {
	e := newLinkEnv(t)
	l := e.link(e.bob)
	if _, err := e.db.CreateAgent(store.Agent{Name: "rotator", Owner: "alice", Preset: store.PresetCustom, Scopes: []string{"config:write", UseScope}, CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := e.db.CreateAgentToken("rotator", time.Hour, "alice")
	if err != nil {
		t.Fatal(err)
	}
	rotator, ok := e.db.Authenticate(secret) // changes the place, and reads no operation log
	if !ok {
		t.Fatal("agent token")
	}
	dave := person(t, e.db, "dave", "operator") // changes the place, and reads the operation log
	e.shelf.may["dave"], e.shelf.may[rotator.Name()] = true, true

	seen := func(p store.Principal, by string) string {
		t.Helper()
		ls, err := e.v.Links(p, LinkFilter{})
		if err != nil || len(ls) != 1 {
			t.Fatalf("%s: %+v %v", p.Name(), ls, err)
		}
		all, err := e.v.Credentials(p)
		if err != nil || len(all) != 1 || all[0].Link == nil {
			t.Fatalf("%s: %+v %v", p.Name(), all, err)
		}
		if all[0].SetBy != "" && by == "" || !all[0].SetAt.IsZero() && by == "" {
			t.Errorf("%s is told who set it: %+v", p.Name(), all[0])
		}
		place, _ := json.Marshal(e.v.PlaceLinks(p, "shelf")[orders])
		list, _ := json.Marshal(ls[0])
		of, _ := json.Marshal(all[0].Link)
		if string(place) != string(list) || string(of) != string(list) {
			t.Errorf("%s is told different things: %s %s %s", p.Name(), place, list, of)
		}
		return string(list)
	}
	says := func(more string) string {
		return `{"id":"` + l.ID + `","kind":"shelf","place":"orders/app","name":"orders / app","destination":"db.example.com:5432","fields":[],` + more + `}`
	}
	check := func(when, more string) {
		t.Helper()
		if got := seen(rotator, ""); got != says(more) {
			t.Errorf("%s: %s, want %s", when, got, says(more))
		}
		if got := seen(dave, "bob"); got != says(more+`,"created_by":"bob"`) {
			t.Errorf("%s: %s, want %s", when, got, says(more+`,"created_by":"bob"`))
		}
	}
	const current = `"state":"current"`
	check("linked", current)
	it, err := e.v.UpdateItem(e.ctx, e.alice, "console", e.item.ID, ItemInput{Notes: s("a private remark"), Revision: 1})
	if err != nil {
		t.Fatal(err)
	}
	check("after a remark", current)
	if it, err = e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Reprompt: b(true), Revision: it.Revision}); err != nil {
		t.Fatal(err)
	}
	check("asking for a password, its value as it was", current)
	e.rotate("Correct-Horse-10")
	again := `"state":"behind","reason":"relink","message":"it has to be linked again"`
	check("asking for a password, its value another", again)
	if it, err = e.v.Get(e.alice, e.item.ID); err != nil || it.Links[0].Reason != LinkReprompt {
		t.Fatalf("who sees the item: %+v %v", it.Links, err)
	}
	if _, err = e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Reprompt: b(false), Password: "password-of-alice", Revision: it.Revision}); err != nil {
		t.Fatal(err)
	}
	e.disable("bob", true)
	e.rotate("Correct-Horse-11")
	check("whoever linked it is gone", again)
	e.disable("bob", false)
	e.shelf.fails = errors.New("disk full")
	e.rotate("Correct-Horse-12")
	check("not taken", `"state":"behind","reason":"refused","message":"the value was not accepted there"`)
}

func TestAnItemHasFiftyLinksAtMost(t *testing.T) {
	e := newLinkEnv(t)
	for i := range maxLinks + 1 {
		e.shelf.records[fmt.Sprintf("db-%d/app", i)] = shelfRecord{address: "db.example.com:5432", registration: "r1"}
	}
	link := func(i int) error {
		in := e.input()
		in.Place = fmt.Sprintf("db-%d/app", i)
		_, err := e.v.Link(e.ctx, e.bob, "api", in, nil)
		return err
	}
	for i := range maxLinks {
		if err := link(i); err != nil {
			t.Fatalf("link %d: %v", i+1, err)
		}
	}
	e.advance(time.Hour) // more than sixty in ten minutes are refused otherwise
	if err := link(maxLinks); !errors.Is(err, ErrTooManyLinks) {
		t.Errorf("one more: %v", err)
	}
	if err := link(0); err != nil {
		t.Errorf("one of them again: %v", err)
	}
	if err := e.v.EndLink(e.ctx, e.bob, "api", e.links()[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := link(maxLinks); err != nil {
		t.Errorf("once one is unlinked: %v", err)
	}
}

// hearsay is a bot that does something as it is told a line.
type hearsay func(text string)

func (c hearsay) Send(_ context.Context, text string) error { c(text); return nil }

// The chat may be slow: it hears of a place once the place is free for the next change.
func TestTheChatHearsOfAPlaceOnceItIsFree(t *testing.T) {
	e := newLinkEnv(t)
	var lines []string
	e.v.UpdateSettings(nil, false, "en", hearsay(func(text string) {
		ctx, cancel := context.WithTimeout(e.ctx, time.Second)
		defer cancel()
		unlock, err := e.v.lockPlace(ctx, "shelf", orders)
		if err != nil {
			t.Errorf("the place is held while the chat is told %q", text)
			return
		}
		unlock()
		lines = append(lines, text)
	}))
	l := e.link(e.bob)
	e.shelf.fails = errors.New("disk full")
	e.rotate("Correct-Horse-10")
	if err := e.v.EndLink(e.ctx, e.bob, "console", l.ID); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"bob linked orders / app to", "did not reach orders / app", "bob unlinked orders / app from"} {
		if !strings.Contains(strings.Join(lines, "\n"), want) {
			t.Errorf("the chat was not told %q:\n%s", want, strings.Join(lines, "\n"))
		}
	}
}

// A place that takes for ever to store a value holds up neither who changed the item nor the other places, and has the
// value once it is free again.
func TestASlowPlaceHoldsUpNobody(t *testing.T) {
	e := newLinkEnv(t)
	slow := e.link(e.bob)
	quick := newShelf()
	e.v.RegisterPlace("quick", quick)
	in := e.input()
	in.Kind = "quick"
	if _, err := e.v.Link(e.ctx, e.bob, "console", in, nil); err != nil {
		t.Fatal(err)
	}
	e.v.placeTime = 100 * time.Millisecond
	free := make(chan struct{})
	e.shelf.before = func() { <-free } // looks at no context
	began := time.Now()
	e.rotate("Correct-Horse-10")
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("whoever changed the item waited %v", took)
	}
	eventually := func(what string, is func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %+v", what, e.links())
			}
		}
	}
	eventually("the other place has nothing", func() bool { return quick.get(orders).values["password"] == "Correct-Horse-10" })
	began = time.Now()
	if err := e.v.SweepLinks(e.ctx); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("the sweep waited %v", took)
	}
	if err := e.v.EndLink(e.ctx, e.bob, "console", slow.ID); !errors.Is(err, ErrUpstream) {
		t.Errorf("unlinking what is held: %v", err)
	}
	close(free)
	eventually("once it is free", func() bool {
		e.advance(maxLinkWait)
		_ = e.v.SweepLinks(e.ctx)
		ls := e.links()
		return e.shelf.get(orders).values["password"] == "Correct-Horse-10" && ls[0].State == "current" && ls[1].State == "current"
	})
}

// A link says that its place could not be read, and never that its maker may not change it, nor does it end.
func TestAPlaceThatCannotBeReadKeepsItsLink(t *testing.T) {
	e := newLinkEnv(t)
	l := e.link(e.bob)
	for what, fail := range map[string]*error{"what is there": &e.shelf.down, "who may change it": &e.shelf.unread} {
		*fail = errors.New("database is locked")
		it := e.rotate("Correct-Horse-" + strings.ReplaceAll(what, " ", "-"))
		if len(it.Links) != 1 || it.Links[0].ID != l.ID || it.Links[0].Reason != LinkUnavailable {
			t.Errorf("%s: %+v", what, it.Links)
		}
		if _, err := e.v.Link(e.ctx, e.bob, "api", e.input(), nil); !errors.Is(err, ErrUpstream) {
			t.Errorf("%s: linked again: %v", what, err)
		}
		if _, err := e.v.Credentials(e.bob); !errors.Is(err, ErrState) {
			t.Errorf("%s: the list: %v", what, err)
		}
		*fail = nil
		if err := e.v.SweepLinks(e.ctx); err != nil {
			t.Fatal(err)
		}
		if ls := e.links(); len(ls) != 1 || ls[0].State != "current" {
			t.Errorf("%s, read again: %+v", what, ls)
		}
	}
}

func TestARefusalHoldsNoFormOfTheValue(t *testing.T) {
	const value = " pa\"ss/wörd+1&2 "
	tidy := strings.TrimSpace(value)
	quoted, _ := json.Marshal(tidy)
	for what, text := range map[string]string{
		"as it is":    "refused: " + value,
		"trimmed":     "refused: " + tidy,
		"quoted":      fmt.Sprintf("refused: %q", tidy),
		"as JSON":     `{"error": ` + string(quoted) + `}`,
		"in a URL":    "GET https://example.com/?key=" + url.QueryEscape(tidy) + ": 403",
		"in a path":   "GET https://example.com/" + url.PathEscape(tidy) + ": 403",
		"in a cookie": "sent " + url.QueryEscape(value),
	} {
		if got := withoutValue(errors.New(text), []string{value}); strings.Contains(got.Error(), "ss") || !errors.Is(got, ErrInput) {
			t.Errorf("%s: %v", what, got)
		}
	}
	if got := withoutValue(errors.New("the key abc is short"), []string{" abc "}); !errors.Is(got, ErrInput) {
		t.Errorf("a short one: %v", got)
	}
	own := errors.New("there is no such database")
	if got := withoutValue(own, []string{value, ""}); !errors.Is(got, own) {
		t.Errorf("a refusal without it: %v", got)
	}
}
