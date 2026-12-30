package oauth_test

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// client is a registered client that signs in through the consent page.
type client struct {
	t                 *testing.T
	b                 *beacon
	id, redirect, ask string
	verifier          string
	refresh           string // of the last sign-in
}

func newClient(t *testing.T, b *beacon, name, redirect string) *client {
	t.Helper()
	code, reg := register(t, b, `{"redirect_uris": ["`+redirect+`"], "client_name": "`+name+`", "grant_types": ["authorization_code", "refresh_token"]}`)
	if code != http.StatusCreated {
		t.Fatalf("register: %d %v", code, reg)
	}
	c := &client{t: t, b: b, id: reg["client_id"].(string), redirect: redirect, verifier: strings.Repeat("v", 50)}
	c.ask = "/oauth/authorize?" + authorizeQuery(c.id, redirect, "s", challenge(c.verifier), "").Encode()
	return c
}

// signIn has the person in br allow the client with choices, and returns its access token.
func (c *client) signIn(br *browser, choices url.Values) string {
	c.t.Helper()
	to, _ := br.consent(c.ask, choices)
	code, tok := token(c.t, c.b, url.Values{"grant_type": {"authorization_code"}, "code": {to.Query().Get("code")}, "redirect_uri": {c.redirect}, "client_id": {c.id}, "code_verifier": {c.verifier}})
	if code != http.StatusOK {
		c.t.Fatalf("exchange: %d %v", code, tok)
	}
	c.refresh = tok["refresh_token"].(string)
	return tok["access_token"].(string)
}

// page is the consent page for c.
func (br *browser) page(t *testing.T, c *client) string {
	t.Helper()
	code, page, _ := br.do(http.MethodGet, c.ask, nil)
	if code != http.StatusOK {
		t.Fatalf("authorize: %d %s", code, page)
	}
	return page
}

// answer posts the consent page's form with choices, whatever the page offers.
func (br *browser) answer(t *testing.T, c *client, choices url.Values) (int, string, string) {
	t.Helper()
	form := url.Values{"decision": {"allow"}, "duration": {"1"}}
	for _, m := range hiddenRe.FindAllStringSubmatch(br.page(t, c), -1) {
		form.Set(m[1], html.UnescapeString(m[2]))
	}
	for k, v := range choices {
		form[k] = v
	}
	code, body, hd := br.do(http.MethodPost, "/oauth/authorize", form)
	return code, body, sentTo(body, hd)
}

var host = bridge.Actor{Name: "cli:root", Via: "cli"}

func (b *beacon) agent(in bridge.AgentInput) store.Agent {
	b.t.Helper()
	if _, err := b.env.Bridge.CreateAgent(context.Background(), host, in); err != nil {
		b.t.Fatal(err)
	}
	a, _ := b.env.Store.Agent(in.Name)
	return a
}

func (b *beacon) update(name string, up bridge.AgentUpdate) {
	b.t.Helper()
	if _, err := b.env.Bridge.UpdateAgent(context.Background(), host, name, up); err != nil {
		b.t.Fatal(err)
	}
}

// TestConsentOnlyOwnAgents: a person signs a client in only as an agent of their own that has not ended. Another
// person's is not on the page, and asking for it answers as for one that does not exist, with no code.
func TestConsentOnlyOwnAgents(t *testing.T) {
	b := start(t)
	b.agent(bridge.AgentInput{Name: "alices", Owner: "alice", Preset: "owner", Machines: store.AllAccess()})
	b.agent(bridge.AgentInput{Name: "bobs", Owner: "bob", Preset: "readonly"})
	b.env.Store.SetClock(func() time.Time { return time.Now().Add(-2 * time.Hour) })
	b.agent(bridge.AgentInput{Name: "past", Owner: "bob", Preset: "readonly", Until: time.Now().Add(-time.Hour)})
	b.env.Store.SetClock(time.Now)

	c := newClient(t, b, "Alices", "http://127.0.0.1:41000/callback")
	bob := b.browser()
	bob.signIn("bob")
	page := bob.page(t, c)
	if !strings.Contains(page, `name="as" value="bobs"`) || strings.Contains(page, `value="alices"`) || strings.Contains(page, `name="as" value="past"`) {
		t.Errorf("the agents offered to bob: %s", page)
	}
	for as, says := range map[string]string{
		"alices": "You have no agent called alices. Choose another.",
		"nobody": "You have no agent called nobody. Choose another.",
		"past":   "Agent past has ended. Choose another.",
		"":       "Choose which agent it signs in as.",
	} {
		code, body, to := bob.answer(t, c, url.Values{"as": {as}, "agent": {"fresh"}, "preset": {"readonly"}, "machines": {"all"}})
		if code != http.StatusBadRequest || to != "" || !strings.Contains(body, says) {
			t.Errorf("as %q: %d %q %s", as, code, to, body)
		}
	}
	// a new agent under alice's agent's name takes nothing of it
	if code, body, to := bob.answer(t, c, url.Values{"as": {"+"}, "agent": {"alices"}, "preset": {"readonly"}, "machines": {"all"}}); code != http.StatusBadRequest || to != "" || !strings.Contains(body, "That name is taken: choose another.") {
		t.Errorf("a new agent named as alice's: %d %q", code, to)
	}
	if len(b.env.Store.Grants("")) != 0 {
		t.Errorf("sign-ins given: %+v", b.env.Store.Grants(""))
	}
	if a, _ := b.env.Store.Agent("alices"); a.Owner != "alice" || a.Client != "" {
		t.Errorf("alice's agent: %+v", a)
	}
	// nor does the bridge give it, asked past the page
	p, _ := b.env.Store.AccountPrincipal("bob")
	alices, _ := b.env.Store.Agent("alices")
	if _, err := b.env.Bridge.SignInAgent(context.Background(), bridge.ActorOf(p, "console"), c.id, "Alices", "alices", bridge.AgentShown(alices), time.Now().Add(24*time.Hour)); err == nil {
		t.Error("the bridge signs bob's client in as alice's agent")
	}
}

// TestConsentSaysWhatIsWrong: each thing the page refuses about a new agent has words of its own.
func TestConsentSaysWhatIsWrong(t *testing.T) {
	b := start(t)
	c := newClient(t, b, "Fixture", "http://127.0.0.1:41000/callback")
	bob := b.browser()
	bob.signIn("bob")
	for says, change := range map[string]url.Values{
		"Use 2 to 40 lower-case letters": {"agent": {"Not A Name"}},
		"Choose a role from the list.":   {"preset": {"operator"}}, // more than bob's own
		"Choose which machines":          {"machines": {"none"}},
	} {
		form := url.Values{"as": {"+"}, "agent": {"fresh"}, "preset": {"readonly"}, "machines": {"all"}}
		for k, v := range change {
			form[k] = v
		}
		if code, body, to := bob.answer(t, c, form); code != http.StatusBadRequest || to != "" || !strings.Contains(body, says) {
			t.Errorf("%s: %d %q %s", says, code, to, body)
		}
	}
	if len(b.env.Store.Agents("bob")) != 0 {
		t.Error("a refused answer made an agent")
	}
}

// TestSignInFollowsItsAgent: what a client may do is read from its agent on every request, with the very same
// access token: an agent narrowed is narrowed at once, one given more has more, and one that ended does nothing.
// A token made through the sign-in follows as well, and ends with it.
func TestSignInFollowsItsAgent(t *testing.T) {
	b := start(t)
	st := b.env.Store
	for _, name := range []string{"box", "web"} {
		if err := st.PutMachine(store.Machine{Name: name, Address: name + ".example.com:22", User: "beacon"}); err != nil {
			t.Fatal(err)
		}
	}
	c := newClient(t, b, "Fixture", "http://127.0.0.1:41000/callback")
	alice := b.browser()
	alice.signIn("alice")
	access := c.signIn(alice, url.Values{"agent": {"fixture"}, "preset": {"oncall"}, "machines": {"some"}, "machine": {"box"}})
	now := func(what string) store.Principal {
		t.Helper()
		p, ok := st.Authenticate(access)
		if !ok || p.Agent != "fixture" {
			t.Fatalf("%s: the access token: %+v %v", what, p, ok)
		}
		return p
	}
	if p := now("at first"); !p.Reaches("box") || p.Reaches("web") || !p.Has("alerts:write") {
		t.Fatalf("at first: %+v", p)
	}
	minted, _, err := st.CreateAgentTokenRecorded("fixture", 24*time.Hour, "alice / fixture", now("minting").Cred(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	web, every, none := store.NamedAccess("web"), store.AllAccess(), store.NamedAccess()
	readonly, operator := "readonly", "operator"
	b.update("fixture", bridge.AgentUpdate{Machines: &web})
	for _, secret := range []string{access, minted} {
		if p, ok := st.Authenticate(secret); !ok || p.Reaches("box") || !p.Reaches("web") {
			t.Errorf("moved to another machine: %+v %v", p, ok)
		}
	}
	b.update("fixture", bridge.AgentUpdate{Preset: &operator, Machines: &every})
	if p := now("given more"); !p.Reaches("box") || !p.Reaches("web") || !p.Has("machines:write") || p.Administers() {
		t.Errorf("given more: %+v", p)
	}
	b.update("fixture", bridge.AgentUpdate{Preset: &readonly, Machines: &none})
	for _, secret := range []string{access, minted} {
		if p, ok := st.Authenticate(secret); !ok || p.Has("alerts:write") || p.Has("machines:write") || p.Has("machines:ssh") || p.Reaches("web") {
			t.Errorf("narrowed: %+v %v", p, ok)
		}
	}
	// the refresh gives no more either
	code, tok := token(t, b, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {c.refresh}, "client_id": {c.id}})
	if code != http.StatusOK {
		t.Fatalf("refresh: %d %v", code, tok)
	}
	access = tok["access_token"].(string)
	if p := now("refreshed"); p.Has("alerts:write") || p.Has("machines:ssh") {
		t.Errorf("refreshed: %+v", p)
	}

	end := time.Now().Add(time.Hour)
	b.update("fixture", bridge.AgentUpdate{Until: &end})
	st.SetClock(func() time.Time { return end })
	for what, secret := range map[string]string{"access token": access, "minted token": minted} {
		if p, ok := st.Authenticate(secret); ok {
			t.Errorf("the %s of an agent that ended works: %+v", what, p)
		}
	}
	st.SetClock(time.Now)
	if err := b.env.Bridge.RevokeGrant(context.Background(), host, st.Grants("fixture")[0].ID); err != nil {
		t.Fatal(err)
	}
	if p, ok := st.Authenticate(minted); ok {
		t.Errorf("a token made through the sign-in outlives it: %+v", p)
	}
}

// TestSignInCoversWhatThePageSaid: the consent page says what an agent has, and a sign-in allowed for all
// machines, clusters and databases administers as its agent. One allowed when the page said all machines takes no
// cluster, though the agent is given all later, until the client signs in again.
func TestSignInCoversWhatThePageSaid(t *testing.T) {
	b := start(t)
	st := b.env.Store
	alice := b.browser()
	alice.signIn("alice")
	if _, _, err := st.AddCluster(store.Cluster{Name: "prod", Server: "https://k8s.example.com", Credential: store.CredentialToken, Sealed: []byte("sealed")}, false, "alice", "api", nil, nil); err != nil {
		t.Fatal(err)
	}
	prod, _ := st.Cluster("prod")
	b.agent(bridge.AgentInput{Name: "fixture", Owner: "alice", Preset: "owner", Machines: store.AllMachines()})
	c := newClient(t, b, "Fixture", "http://127.0.0.1:41000/callback")
	allowed := func(says string, clusters bool) {
		t.Helper()
		if page := alice.page(t, c); !strings.Contains(page, says) {
			t.Errorf("the page does not say %q", says)
		}
		p, ok := st.Authenticate(c.signIn(alice, url.Values{"as": {"fixture"}, "confirm_password": {"correct horse battery"}}))
		if !ok || p.UsesCluster(prod) != clusters || p.IsEverything() != clusters || (st.Reach(p).GivesRole(store.RoleAuditor) == nil) != clusters {
			t.Errorf("a sign-in told %q: %s, uses the cluster %v", says, p.Summary(), p.UsesCluster(prod))
		}
	}
	allowed("Owner · All machines<", false)
	every := store.AllAccess()
	b.update("fixture", bridge.AgentUpdate{Machines: &every})
	v, err := b.env.Bridge.Agent(host, "fixture")
	if err != nil || !v.Everything || len(v.Grants) != 1 || v.Grants[0].Everything || !v.Grants[0].Limited {
		t.Errorf("the page of an agent given all after its sign-in: %+v %v", v, err)
	}
	allowed("Owner · All machines, clusters and databases<", true)
	if v, _ := b.env.Bridge.Agent(host, "fixture"); len(v.Grants) != 2 || !v.Grants[0].Everything || v.Grants[0].Limited || v.Grants[1].Everything {
		t.Errorf("after signing in again: %+v", v.Grants)
	}
}

// TestSignInOfADemotedPerson: a sign-in stays within what its person may do, though its agent asks for more.
func TestSignInOfADemotedPerson(t *testing.T) {
	b := start(t)
	c := newClient(t, b, "Fixture", "http://127.0.0.1:41000/callback")
	b.agent(bridge.AgentInput{Name: "fixture", Owner: "bob", Preset: "oncall", Machines: store.AllAccess()})
	if err := b.env.Store.PutMachine(store.Machine{Name: "box", Address: "box.example.com:22", User: "beacon"}); err != nil {
		t.Fatal(err)
	}
	bob := b.browser()
	bob.signIn("bob")
	access := c.signIn(bob, url.Values{"as": {"fixture"}})
	if p, ok := b.env.Store.Authenticate(access); !ok || !p.Has("alerts:write") {
		t.Fatalf("bob's agent: %+v %v", p, ok)
	}
	if _, err := b.env.Bridge.UpdateUser(context.Background(), host, "bob", bridge.UserChange{Role: ptr("viewer")}); err != nil {
		t.Fatal(err)
	}
	if p, ok := b.env.Store.Authenticate(access); !ok || p.Has("alerts:write") {
		t.Errorf("once bob is a viewer: %+v %v", p, ok)
	}
}

// TestConsentChoosesTheWaitingAgent: an agent made in the console for a client on the person's computer is the
// one the consent page has chosen when the client signs in, under whatever name, and signing in makes no other.
func TestConsentChoosesTheWaitingAgent(t *testing.T) {
	b := start(t)
	alice := b.browser()
	alice.signIn("alice")
	local := newClient(t, b, "Claude Code", "http://127.0.0.1:41000/callback")
	if page := alice.page(t, local); chosen(page) != "+" || !strings.Contains(page, `name="agent" value="claude-code"`) {
		t.Errorf("without an agent: %q", chosen(page))
	}
	b.agent(bridge.AgentInput{Name: "releases", Owner: "alice", Preset: "readonly"})
	if page := alice.page(t, local); chosen(page) != "releases" {
		t.Errorf("the agent just made is not chosen: %q", chosen(page))
	}
	b.agent(bridge.AgentInput{Name: "claude-code", Owner: "alice", Preset: "operator", Machines: store.AllAccess()})
	b.agent(bridge.AgentInput{Name: "bobs", Owner: "bob", Preset: "readonly"})
	if page := alice.page(t, local); chosen(page) != "claude-code" {
		t.Errorf("the agent named after the client is not chosen: %q", chosen(page))
	}
	if page := alice.page(t, newClient(t, b, "Claude Code", "https://chat.example.com/callback")); chosen(page) != "+" {
		t.Errorf("a website of the same name gets %q", chosen(page))
	}
	local.signIn(alice, nil)
	if n := len(b.env.Store.Agents("alice")); n != 2 {
		t.Errorf("signing in made another agent: %d", n)
	}
	if a, _ := b.env.Store.Agent("claude-code"); a.Client != local.id {
		t.Errorf("the agent does not know its client: %+v", a)
	}
	// it is in use now: another client of the same name is not taken for it
	if page := alice.page(t, newClient(t, b, "Claude Code", "http://127.0.0.1:42000/callback")); chosen(page) != "releases" {
		t.Errorf("another client gets %q", chosen(page))
	}
	if page := alice.page(t, local); chosen(page) != "claude-code" {
		t.Errorf("the same client again gets %q", chosen(page))
	}
}

// TestConsentChoosesTheAgentNamed: a program on the person's computer says which of their agents it is (beacon login
// -agent), and the page has that one chosen, though another client signed in as it, and keeps the name through the form.
// It chooses nobody else's agent, none with the role owner, none that is disabled, and nothing for a website.
func TestConsentChoosesTheAgentNamed(t *testing.T) {
	b := start(t)
	alice := b.browser()
	alice.signIn("alice")
	for name, preset := range map[string]string{"claude": "operator", "off": "readonly", "boss": store.PresetOwner} {
		b.agent(bridge.AgentInput{Name: name, Owner: "alice", Preset: preset, Machines: store.AllAccess()})
	}
	b.agent(bridge.AgentInput{Name: "bobs", Owner: "bob", Preset: "readonly"})
	b.update("off", bridge.AgentUpdate{Disabled: new(true)})
	newClient(t, b, "Claude Code", "http://127.0.0.1:41000/callback").signIn(alice, url.Values{"as": {"claude"}})
	asks := func(redirect, agent string) *client {
		c := newClient(t, b, "beacon on laptop", redirect)
		c.ask += "&login_hint=" + url.QueryEscape(agent)
		return c
	}
	const local = "http://127.0.0.1:42000/callback"
	if page := alice.page(t, asks(local, "claude")); chosen(page) != "claude" || !strings.Contains(page, `name="login_hint" value="claude"`) {
		t.Errorf("the agent named is not chosen: %q", chosen(page))
	}
	if got := chosen(alice.page(t, asks(local, "boss"))); got != "" {
		t.Errorf("an agent with the role owner is chosen: %q", got)
	}
	for _, name := range []string{"bobs", "off", "nobody"} {
		if got := chosen(alice.page(t, asks(local, name))); got == name {
			t.Errorf("named %q, chosen %q", name, got)
		}
	}
	if got := chosen(alice.page(t, asks("https://chat.example.com/callback", "claude"))); got != "+" {
		t.Errorf("a website gets %q", got)
	}
}

// TestConsentListsAgentsInFewWords: an agent is a line of the page, with its role and its reach. Several machines are
// counted, and named over the count. More than five agents scroll, so the chosen one comes first; and the page says
// once who is signed in.
func TestConsentListsAgentsInFewWords(t *testing.T) {
	b := start(t)
	var three []string
	for _, name := range []string{"box", "db", "web"} {
		if err := b.env.Store.PutMachine(store.Machine{Name: name, Address: name + ".example.com:22", User: "beacon"}); err != nil {
			t.Fatal(err)
		}
		three = append(three, name)
	}
	for _, name := range []string{"a1", "a2", "a3", "a4"} {
		b.agent(bridge.AgentInput{Name: name, Owner: "alice", Preset: "operator", Machines: store.NamedAccess(three...), Until: time.Now().Add(90 * 24 * time.Hour)})
	}
	b.agent(bridge.AgentInput{Name: "z5", Owner: "alice", Preset: "readonly", Machines: store.NamedAccess("box")})
	c := newClient(t, b, "Client", "https://client.example.com/callback")
	c.ask += "&login_hint=z5"
	alice := b.browser()
	alice.signIn("alice")
	first := func(page string) string {
		m := regexp.MustCompile(`name="as" value="([^"]*)"`).FindStringSubmatch(page)
		return m[1]
	}
	page := alice.page(t, c)
	until := time.Now().Add(90 * 24 * time.Hour).UTC().Format("2006-01-02")
	if !strings.Contains(page, `<span class="ol-hint" title="box, db, web">Operator · 3 machines · until `+until+`</span>`) || !strings.Contains(page, `<span class="ol-hint">Read only · box</span>`) {
		t.Errorf("the agents: %s", page)
	}
	if !strings.Contains(page, ">Signed in as Alice (alice)<") {
		t.Errorf("who is signed in: %s", page)
	}
	c.signIn(alice, url.Values{"as": {"z5"}})
	if page := alice.page(t, c); chosen(page) != "z5" || first(page) != "a1" {
		t.Errorf("five agents: %q chosen, %q first", chosen(page), first(page))
	}
	b.agent(bridge.AgentInput{Name: "a6", Owner: "alice", Preset: "readonly"})
	if page := alice.page(t, c); chosen(page) != "z5" || first(page) != "z5" {
		t.Errorf("six agents: %q chosen, %q first", chosen(page), first(page))
	}
	same := "alice"
	if _, err := b.env.Bridge.UpdateUser(context.Background(), host, "alice", bridge.UserChange{DisplayName: &same}); err != nil {
		t.Fatal(err)
	}
	if page := alice.page(t, c); !strings.Contains(page, ">Signed in as alice<") {
		t.Errorf("an account whose names are the same: %s", page)
	}
}

// TestConsentIsForTheAgentAsShown: a person allows the agent they read about on the page. One that got another role,
// other scopes, a wider reach or a later end while they read, was disabled and enabled, or was made again under its
// name, is given no client: the page comes back with what the agent may do now, and nothing chosen.
func TestConsentIsForTheAgentAsShown(t *testing.T) {
	operator, custom, later, disabled := "operator", store.PresetCustom, time.Now().Add(90*24*time.Hour), true
	all := store.AllAccess()
	scopes := []string{"status:read", "alerts:write"}
	remake := func(b *beacon) {
		if err := b.env.Bridge.DeleteAgent(context.Background(), host, "helper"); err != nil {
			b.t.Fatal(err)
		}
		b.agent(bridge.AgentInput{Name: "helper", Owner: "alice", Preset: "readonly", Machines: store.NamedAccess("box")})
	}
	update := func(up bridge.AgentUpdate) func(*beacon) { return func(b *beacon) { b.update("helper", up) } }
	for what, c := range map[string]struct {
		change func(*beacon)
		says   string // of the agent, on the page that comes back
	}{
		"its role":     {update(bridge.AgentUpdate{Preset: &operator}), "Operator"},
		"its scopes":   {update(bridge.AgentUpdate{Preset: &custom, Scopes: scopes}), "Custom"},
		"its machines": {update(bridge.AgentUpdate{Machines: &all}), "All machines"},
		"its end":      {update(bridge.AgentUpdate{Until: &later}), "until "},
		"disabled, and enabled": {func(b *beacon) {
			b.update("helper", bridge.AgentUpdate{Disabled: &disabled})
			b.update("helper", bridge.AgentUpdate{Disabled: new(bool)})
		}, "box"},
		"another of its name": {remake, "box"},
	} {
		b := start(t)
		if err := b.env.Store.PutMachine(store.Machine{Name: "box", Address: "box.example.com:22", User: "beacon"}); err != nil {
			t.Fatal(err)
		}
		b.agent(bridge.AgentInput{Name: "helper", Owner: "alice", Preset: "readonly", Machines: store.NamedAccess("box")})
		c2 := newClient(t, b, "Helper", "http://127.0.0.1:41000/callback")
		alice := b.browser()
		alice.signIn("alice")
		form := url.Values{"decision": {"allow"}, "duration": {"1"}, "as": {"helper"}}
		for _, m := range hiddenRe.FindAllStringSubmatch(alice.page(t, c2), -1) {
			form.Set(m[1], html.UnescapeString(m[2]))
		}
		form.Set("as", "helper")
		c.change(b)
		code, page, hd := alice.do(http.MethodPost, "/oauth/authorize", form)
		if code != http.StatusConflict || sentTo(page, hd) != "" || !strings.Contains(page, "Agent helper changed meanwhile.") || !strings.Contains(page, c.says) || chosen(page) != "" {
			t.Errorf("%s: %d %s", what, code, page)
		}
		if a, _ := b.env.Store.Agent("helper"); len(b.env.Store.Grants("")) != 0 || a.Client != "" {
			t.Errorf("%s: the client has a sign-in", what)
		}
		// the page that came back allows it as it is now
		for _, m := range hiddenRe.FindAllStringSubmatch(page, -1) {
			form.Set(m[1], html.UnescapeString(m[2]))
		}
		form.Set("as", "helper")
		if code, page, hd := alice.do(http.MethodPost, "/oauth/authorize", form); code != http.StatusOK || !strings.Contains(sentTo(page, hd), "code=") {
			t.Errorf("%s, once it was read: %d %s", what, code, page)
		}
	}
}

// TestConsentTellsOfAnOwnersRoleFirst: an agent given the owner role while its person reads is not signed in for the
// password alone, which an old session is asked for: that it changed is said before.
func TestConsentTellsOfAnOwnersRoleFirst(t *testing.T) {
	b := start(t)
	b.agent(bridge.AgentInput{Name: "helper", Owner: "alice", Preset: "readonly", Machines: store.AllAccess()})
	c := newClient(t, b, "Helper", "http://127.0.0.1:41000/callback")
	alice := b.browser()
	alice.signIn("alice")
	b.env.Store.SetClock(func() time.Time { return time.Now().Add(time.Hour) }) // the sign-in is no longer recent
	form := url.Values{}
	for _, m := range hiddenRe.FindAllStringSubmatch(alice.page(t, c), -1) {
		form.Set(m[1], html.UnescapeString(m[2]))
	}
	for k, v := range map[string]string{"decision": "allow", "duration": "1", "as": "helper"} {
		form.Set(k, v)
	}
	owner := store.PresetOwner
	b.update("helper", bridge.AgentUpdate{Preset: &owner})
	if code, page, _ := alice.do(http.MethodPost, "/oauth/authorize", form); code != http.StatusConflict || !strings.Contains(page, "Agent helper changed meanwhile.") || chosen(page) != "" {
		t.Errorf("an agent that became an owner's: %d %s", code, page)
	}
}

// TestConsentNamesTheAgent: the page to choose an agent on has the name each signs in with, and its display name beside
// it, as text.
func TestConsentNamesTheAgent(t *testing.T) {
	b := start(t)
	b.agent(bridge.AgentInput{Name: "bobs", DisplayName: "Night <b>watch</b>", Owner: "bob", Preset: "readonly"})
	b.agent(bridge.AgentInput{Name: "plain", Owner: "bob", Preset: "readonly"})
	bob := b.browser()
	bob.signIn("bob")
	page := bob.page(t, newClient(t, b, "Desk", "http://127.0.0.1:41000/callback"))
	for _, want := range []string{`<span class="ol-mono">bobs</span> Night &lt;b&gt;watch&lt;/b&gt; <span class="ol-hint">`, `<span class="ol-mono">plain</span> <span class="ol-hint">`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page has no %q: %s", want, page)
		}
	}
}
