package oauth_test

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// TestConsentMachines: on the consent page, selected machines with nothing ticked is asked again, never taken
// for all; a machine must be one in the list; a critical machine is offered as any other, and the
// sign-in reaches it with no end of its own.
func TestConsentMachines(t *testing.T) {
	b := start(t)
	st := b.env.Store
	for _, m := range []store.Machine{{Name: "box", Address: "box.example.com:22", User: "beacon"}, {Name: "ca", Address: "ca.example.com:22", User: "beacon", Critical: true}} {
		if err := st.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	redirect := "http://127.0.0.1:41000/callback"
	_, reg := register(t, b, `{"redirect_uris": ["`+redirect+`"], "client_name": "Fixture", "grant_types": ["authorization_code", "refresh_token"]}`)
	client := reg["client_id"].(string)
	verifier := strings.Repeat("v", 50)
	q := authorizeQuery(client, redirect, "s", challenge(verifier), "")
	form := func(br *browser) (url.Values, string) {
		t.Helper()
		_, page, _ := br.do(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
		f := url.Values{}
		for _, m := range hiddenRe.FindAllStringSubmatch(page, -1) {
			f.Set(m[1], html.UnescapeString(m[2]))
		}
		f.Set("decision", "allow")
		f.Set("duration", "1")
		f.Set("preset", "oncall")
		return f, page
	}
	asked := func(br *browser, f url.Values, what, want string) {
		t.Helper()
		code, body, hd := br.do(http.MethodPost, "/oauth/authorize", f)
		if code != http.StatusBadRequest || hd.Get("Location") != "" || !strings.Contains(body, html.EscapeString(want)) {
			t.Errorf("%s: %d %q", what, code, hd.Get("Location"))
		}
	}

	// bob, on call: the critical machine is offered as any other
	bob := b.browser()
	bob.signIn("bob")
	f, page := form(bob)
	if !strings.Contains(page, `name="machine" value="ca"`) || !strings.Contains(page, `name="machine" value="box"`) {
		t.Errorf("the machines offered: %s", page)
	}
	f.Set("agent", "bob-client")
	f.Set("machines", "some")
	asked(bob, f, "selected machines with nothing ticked", "Tick at least one machine")
	f.Set("machine", "elsewhere")
	asked(bob, f, "a machine that is not enrolled", "Choose machines from the list.")
	if _, ok := st.Agent("bob-client"); ok {
		t.Fatal("a refused consent made an agent")
	}
	f.Set("machine", "box")
	f.Set("agent", "")
	asked(bob, f, "no name", "Use 2 to 40 lower-case letters")
	if _, body, _ := bob.do(http.MethodPost, "/oauth/authorize", f); !strings.Contains(body, `name="machines" value="some" checked`) ||
		!strings.Contains(body, `name="machine" value="box" checked`) || strings.Contains(body, `value="ca" checked`) {
		t.Errorf("a name asked again changes the machines chosen: %s", body)
	}
	f.Set("agent", "bob-client")
	f.Del("machines")
	f.Del("machine")
	asked(bob, f, "no machine choice", "Choose which machines it reaches.")

	f.Set("machines", "some")
	f["machine"] = []string{"box", "ca"}
	code, _, hd := bob.do(http.MethodPost, "/oauth/authorize", f)
	if code != http.StatusSeeOther || !strings.HasPrefix(hd.Get("Location"), redirect) {
		t.Fatalf("allowing box and the critical machine: %d %q", code, hd.Get("Location"))
	}
	to, _ := url.Parse(hd.Get("Location"))
	exchange := url.Values{"grant_type": {"authorization_code"}, "code": {to.Query().Get("code")}, "redirect_uri": {redirect}, "client_id": {client}, "code_verifier": {verifier}}
	_, tok := token(t, b, exchange)
	p, ok := st.Authenticate(tok["access_token"].(string))
	if !ok || !p.Reaches("box") || !p.Reaches("ca") || p.IsAll() || !p.Until("ca").IsZero() {
		t.Fatalf("the sign-in: %+v %v", p, ok)
	}
}

// TestConsentKeepsTheAgent: a client that signs in as an agent of the person's has the role and the machines the
// agent has, each for as long as the agent has it, whatever else the form says, and the agent stays as it was.
func TestConsentKeepsTheAgent(t *testing.T) {
	b := start(t)
	st := b.env.Store
	cli := bridge.Actor{Name: "cli:root", Via: "cli"}
	for _, m := range []store.Machine{{Name: "box", Address: "box.example.com:22", User: "beacon"}, {Name: "ca", Address: "ca.example.com:22", User: "beacon", Critical: true}} {
		if err := st.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	soon := time.Now().Add(7 * 24 * time.Hour).UTC().Truncate(time.Second)
	for name, access := range map[string]store.MachineAccess{
		"ca-only": {Access: store.AccessNamed, Machines: []string{"ca"}, MachineUntil: map[string]time.Time{"ca": soon}},
		"idle":    store.NamedAccess(),
	} {
		if _, err := b.env.Bridge.CreateAgent(context.Background(), cli, bridge.AgentInput{Name: name, Owner: "alice", Preset: "oncall", Machines: access}); err != nil {
			t.Fatal(err)
		}
	}
	c := newClient(t, b, "Fixture", "http://127.0.0.1:41000/callback")
	alice := b.browser()
	alice.signIn("alice")
	page := alice.page(t, c)
	if !strings.Contains(page, "User · ca") || !strings.Contains(page, "User · No machines") {
		t.Errorf("the page does not say what each agent may do: %s", page)
	}
	for _, name := range []string{"ca-only", "idle"} {
		before, _ := st.Agent(name)
		access := c.signIn(alice, url.Values{"as": {name}, "preset": {"operator"}, "machines": {"all"}, "machine": {"box"}})
		p, ok := st.Authenticate(access)
		if !ok || p.Agent != name || p.Preset != "oncall" || p.Reaches("box") || p.Has("machines:write") {
			t.Fatalf("a sign-in as %s: %+v %v", name, p, ok)
		}
		if name == "ca-only" && (!p.Reaches("ca") || !p.Until("ca").Equal(soon)) {
			t.Errorf("it reaches ca until %v, the agent until %v", p.Until("ca"), soon)
		}
		if name == "idle" && (!p.NoMachines() || p.Has("machines:ssh")) {
			t.Errorf("a sign-in as an agent without machines reaches %s", p.String())
		}
		after, _ := st.Agent(name)
		if after.Version != before.Version || after.Preset != before.Preset || after.String() != before.String() {
			t.Errorf("signing in as %s changed it: %+v, before %+v", name, after, before)
		}
	}
}

// TestConsentAuditor: an auditor signs in to no machine, so that none is given to one made on the consent page,
// whatever the form says of machines.
func TestConsentAuditor(t *testing.T) {
	b := start(t)
	c := newClient(t, b, "Fixture", "http://127.0.0.1:41000/callback")
	alice := b.browser()
	alice.signIn("alice")
	access := c.signIn(alice, url.Values{"as": {"+"}, "agent": {"supervisor"}, "preset": {"auditor"}, "machines": {"all"}})
	if p, ok := b.env.Store.Authenticate(access); !ok || p.Agent != "supervisor" || !p.NoMachines() || p.Has("machines:ssh") {
		t.Errorf("the sign-in: %+v %v", p, ok)
	}
	if a, _ := b.env.Store.Agent("supervisor"); a.Preset != "auditor" || a.Access != store.AccessNamed || len(a.Machines) != 0 {
		t.Errorf("the agent: %+v", a)
	}
}
