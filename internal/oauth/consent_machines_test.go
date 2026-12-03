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

// TestConsentMachines: on the consent page, only these with nothing ticked is asked again, never taken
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
	asked(bob, f, "only these with nothing ticked", "Tick at least one machine")
	f.Set("machine", "elsewhere")
	asked(bob, f, "a machine that is not enrolled", "Choose machines from the list.")
	if _, ok := st.Agent("bob-client"); ok {
		t.Fatal("a refused consent made an agent")
	}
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

// TestConsentReusedAgentMachines: a reused agent's sign-in reaches a machine for as long as the agent
// does, rather than being refused; and a reused agent that reaches no machine is allowed with none.
func TestConsentReusedAgentMachines(t *testing.T) {
	b := start(t)
	st := b.env.Store
	ctx := context.Background()
	cli := bridge.Actor{Name: "cli:root", Via: "cli"}
	for _, m := range []store.Machine{{Name: "box", Address: "box.example.com:22", User: "beacon"}, {Name: "ca", Address: "ca.example.com:22", User: "beacon", Critical: true}} {
		if err := st.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	soon := time.Now().Add(7 * 24 * time.Hour).UTC().Truncate(time.Second)
	ends := map[string]time.Time{"ca": soon}
	redirect := "http://127.0.0.1:41000/callback"
	_, reg := register(t, b, `{"redirect_uris": ["`+redirect+`"], "client_name": "Fixture", "grant_types": ["authorization_code", "refresh_token"]}`)
	client := reg["client_id"].(string)
	if _, err := b.env.Bridge.CreateAgent(ctx, cli, bridge.AgentInput{Name: "ca-only", Owner: "alice", Preset: "oncall",
		Machines: store.MachineAccess{Access: store.AccessNamed, Machines: []string{"ca"}, MachineUntil: ends}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateAgent("ca-only", func(a *store.Agent) error { a.Client = client; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := b.env.Bridge.CreateAgent(ctx, cli, bridge.AgentInput{Name: "idle", Owner: "alice", Preset: "oncall", Machines: store.NamedAccess()}); err != nil {
		t.Fatal(err)
	}
	verifier := strings.Repeat("v", 50)
	q := authorizeQuery(client, redirect, "s", challenge(verifier), "")
	alice := b.browser()
	alice.signIn("alice")
	allow := func(what string, f url.Values) store.Principal {
		t.Helper()
		code, body, hd := alice.do(http.MethodPost, "/oauth/authorize", f)
		if code != http.StatusSeeOther || !strings.HasPrefix(hd.Get("Location"), redirect) {
			t.Fatalf("%s: %d %q %s", what, code, hd.Get("Location"), body)
		}
		to, _ := url.Parse(hd.Get("Location"))
		_, tok := token(t, b, url.Values{"grant_type": {"authorization_code"}, "code": {to.Query().Get("code")}, "redirect_uri": {redirect}, "client_id": {client}, "code_verifier": {verifier}})
		p, ok := st.Authenticate(tok["access_token"].(string))
		if !ok {
			t.Fatalf("%s: the sign-in does not work", what)
		}
		return p
	}

	_, page, _ := alice.do(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
	form := func() url.Values {
		f := url.Values{}
		for _, m := range hiddenRe.FindAllStringSubmatch(page, -1) {
			f.Set(m[1], html.UnescapeString(m[2]))
		}
		f.Set("decision", "allow")
		f.Set("duration", "1")
		f.Set("preset", "oncall")
		return f
	}

	// the agent made for this client reaches ca for a week: the page offers ca alone, and the sign-in
	// reaches it for that week
	if !strings.Contains(page, `name="machine" value="ca"`) || strings.Contains(page, `name="machine" value="box"`) || strings.Contains(page, `name="machines" value="all"`) {
		t.Fatalf("the consent page for an agent naming ca: %s", page)
	}
	f := form()
	f.Set("agent", "ca-only")
	f.Set("machines", "some")
	f.Set("machine", "ca")
	p := allow("ca, ending within the agent's week", f)
	if !p.Reaches("ca") || p.Reaches("box") || p.Until("ca").After(soon) || p.Until("ca").IsZero() {
		t.Errorf("a sign-in of an agent whose access ends soon: %s", p.String())
	}
	for _, g := range st.Grants("ca-only") {
		if !g.Until("ca").Equal(soon) {
			t.Errorf("the grant's end: %v, the agent's %v", g.Until("ca"), soon)
		}
	}

	// an agent that reaches no machine: allowed with none
	f = form()
	f.Set("agent", "idle")
	f.Set("machines", "none")
	f.Del("machine")
	if p := allow("no machine", f); !p.NoMachines() || p.Has("machines:ssh") {
		t.Errorf("a sign-in with no machine reaches %s", p.String())
	}
}
