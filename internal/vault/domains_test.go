package vault

import (
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestGlobalEquivalents keeps the global groups sound: names that stay, base domains only, no repeats.
func TestGlobalEquivalents(t *testing.T) {
	ids := map[string]bool{}
	for _, g := range globalEquivalents {
		if g.ID == "" || ids[g.ID] || len(g.Domains) < 2 {
			t.Errorf("group %q", g.ID)
		}
		ids[g.ID] = true
		seen := map[string]bool{}
		for _, d := range g.Domains {
			if baseDomain(d) != d || seen[d] {
				t.Errorf("group %s: %q is not a base domain, or is there twice", g.ID, d)
			}
			seen[d] = true
		}
	}
	if len(globalEquivalents) < 30 {
		t.Errorf("only %d global groups", len(globalEquivalents))
	}
}

func TestEquivalentMatching(t *testing.T) {
	r := prefsRow{Custom: [][]string{{"example.com", "example.net"}}}
	cases := []struct {
		uri, match, page string
		want, same       bool
	}{
		// the default match uses the groups: the global ones and the person's own
		{"https://accounts.google.com", "", "https://www.youtube.com/watch", true, false},
		{"https://youtube.com", "domain", "https://mail.google.com/", true, false},
		{"https://www.amazon.co.uk", "", "https://www.amazon.de/", true, false},
		{"https://example.com", "", "https://login.example.net/", true, false},
		{"https://example.com", "", "https://example.org/", false, false},
		// the others never do
		{"https://google.com", "host", "https://youtube.com/", false, false},
		{"https://google.com/", "starts_with", "https://youtube.com/", false, false},
		{"https://google.com/", "exact", "https://youtube.com/", false, false},
		{`^https://google\.com/`, "regex", "https://youtube.com/", false, false},
		{"https://google.com", "never", "https://youtube.com/", false, false},
		// the page's own host
		{"https://example.com", "", "https://example.com/sign-in", true, true},
		{"https://example.com", "", "https://www.example.com/sign-in", true, false},
		{"https://example.com", "", "https://example.com:8443/", true, false},
		{"https://example.com/app", "starts_with", "https://example.com/app/login", true, true},
		{"https://example.com/login", "exact", "https://example.com/login", true, true},
		{"login.example.com", "host", "https://login.example.com/", true, true},
		{`^https://example\.com/`, "regex", "https://example.com/x", true, false},
	}
	for _, c := range cases {
		p, ok := parsePage(c.page)
		if !ok {
			t.Fatal(c.page)
		}
		p.equivalent = r.equivalents(p.domain)
		uris := []URI{{URI: c.uri, Match: c.match}}
		if got := matchesAny(uris, p); got != c.want {
			t.Errorf("%q (%s) against %q = %v, want %v", c.uri, c.match, c.page, got, c.want)
		}
		if got := sameHost(uris, p); got != c.same {
			t.Errorf("%q (%s) on %q's own host = %v, want %v", c.uri, c.match, c.page, got, c.same)
		}
	}
	// an excluded global group matches no more
	excluded := prefsRow{Excluded: []string{"google"}}
	p, _ := parsePage("https://youtube.com/")
	p.equivalent = excluded.equivalents(p.domain)
	if matchesAny([]URI{{URI: "https://google.com"}}, p) {
		t.Error("an excluded group still matches")
	}
}

func TestPreferences(t *testing.T) {
	e := newEnv(t)
	google := e.login(e.bob, "Google")
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", google.ID, ItemInput{Revision: google.Revision,
		Content: Content{Login: &Login{URIs: []URI{{URI: "https://accounts.google.com"}, {URI: "https://db.example.com", Match: "host"}}}}}); err != nil {
		t.Fatal(err)
	}
	shop := e.login(e.bob, "Shop")
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", shop.ID, ItemInput{Revision: shop.Revision,
		Content: Content{Login: &Login{URIs: []URI{{URI: "https://shop.example.org"}}}}}); err != nil {
		t.Fatal(err)
	}
	page := func(p store.Principal, uri string) []string {
		t.Helper()
		list, err := e.v.List(p, Filter{URI: uri})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, it := range list {
			names = append(names, it.Name)
		}
		return names
	}
	if got := page(e.bob, "https://www.youtube.com/"); !slices.Equal(got, []string{"Google"}) {
		t.Fatalf("a global group: %v", got)
	}
	list, _ := e.v.List(e.bob, Filter{URI: "https://db.example.com/login"})
	if len(list) != 1 || !list[0].SameHost {
		t.Fatalf("logins on the page's own host: %+v", list)
	}
	if list, _ := e.v.List(e.bob, Filter{URI: "https://youtube.com/"}); len(list) != 1 || list[0].SameHost {
		t.Fatalf("an equivalent domain is never the page's own host: %+v", list)
	}

	// the defaults
	pr, err := e.v.Preferences(e.bob)
	if err != nil || pr.LockTimeout != DefaultLockTimeout || len(pr.Equivalent) != 0 || len(pr.Excluded) != 0 || len(pr.Global) != len(globalEquivalents) {
		t.Fatalf("the defaults: %+v %v", pr, err)
	}

	// excluding a global group, adding one of bob's own, normalised
	pr, err = e.v.SetPreferences(e.ctx, e.bob, "console", PreferencesInput{
		Excluded:   &[]string{"google", "google"},
		Equivalent: &[][]string{{"https://Shop.Example.org/path", "example.net", "www.example.net"}, {}},
	})
	if err != nil || !slices.Equal(pr.Excluded, []string{"google"}) || len(pr.Equivalent) != 1 || !slices.Equal(pr.Equivalent[0], []string{"example.org", "example.net"}) {
		t.Fatalf("set: %+v %v", pr, err)
	}
	if i := slices.IndexFunc(pr.Global, func(g EquivalentGroup) bool { return g.ID == "google" }); i < 0 || !pr.Global[i].Excluded {
		t.Fatalf("the global group is not marked: %+v", pr.Global)
	}
	if got := page(e.bob, "https://www.youtube.com/"); len(got) != 0 {
		t.Fatalf("an excluded group: %v", got)
	}
	if got := page(e.bob, "https://login.example.net/"); !slices.Equal(got, []string{"Shop"}) {
		t.Fatalf("bob's own group: %v", got)
	}
	// they are bob's own: carol's matching is Beacon's
	shared := e.collection("Shared", Member{Kind: MemberPerson, Name: "bob", Permission: PermManage}, Member{Kind: MemberPerson, Name: "carol", Permission: PermView})
	if _, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeLogin, Name: s("Video"), CollectionIDs: &[]string{shared.ID},
		Content: Content{Login: &Login{URIs: []URI{{URI: "https://youtube.com"}}}}}); err != nil {
		t.Fatal(err)
	}
	if got := page(e.carol, "https://google.com/"); !slices.Equal(got, []string{"Video"}) {
		t.Fatalf("carol's matching: %v", got)
	}
	if got := page(e.bob, "https://google.com/"); !slices.Equal(got, []string{"Google"}) {
		t.Fatalf("bob excluded the group: %v", got)
	}
	if !hasAction(e.actions("bob"), "vault.preferences groups of equivalent domains of their own: 1; global equivalent domains excluded: google") {
		t.Errorf("the record: %v", e.actions("bob"))
	}

	// what is left out stays; refused input changes nothing
	if pr, err = e.v.SetPreferences(e.ctx, e.bob, "console", PreferencesInput{LockTimeout: s("1h")}); err != nil || pr.LockTimeout != "1h" || len(pr.Equivalent) != 1 {
		t.Fatalf("the timeout: %+v %v", pr, err)
	}
	for what, in := range map[string]PreferencesInput{
		"never":               {LockTimeout: s("never")},
		"an unknown timeout":  {LockTimeout: s("2h")},
		"an unknown group":    {Excluded: &[]string{"nobody"}},
		"a name of one label": {Equivalent: &[][]string{{"localhost", "example.com"}}},
		"one site alone":      {Equivalent: &[][]string{{"example.com", "www.example.com"}}},
		"a bad domain":        {Equivalent: &[][]string{{"exa mple.com", "example.org"}}},
		"too many domains":    {Equivalent: &[][]string{make([]string, 51)}},
		"too many groups":     {Equivalent: func() *[][]string { g := make([][]string, 101); return &g }()},
	} {
		_, err := e.v.SetPreferences(e.ctx, e.bob, "console", in)
		want(t, err, ErrInput, what)
	}
	_, err = e.v.SetPreferences(e.ctx, e.agent, "api", PreferencesInput{LockTimeout: s("1h")})
	want(t, err, ErrDenied, "an agent")
	_, err = e.v.Preferences(e.agent)
	want(t, err, ErrDenied, "an agent's preferences")

	// an account made again under the same name starts afresh
	if _, _, err := e.db.DeleteAccount("bob", func(store.Account, []string) []store.AuditEntry { return nil }); err != nil {
		t.Fatal(err)
	}
	e.advance(time.Minute)
	bob2 := person(t, e.db, "bob", "operator")
	if pr, err := e.v.Preferences(bob2); err != nil || pr.LockTimeout != DefaultLockTimeout || len(pr.Excluded) != 0 || len(pr.Equivalent) != 0 {
		t.Fatalf("a new bob: %+v %v", pr, err)
	}
}
