package store

import (
	"testing"
	"time"
)

// TestAgentEnds: from its end on, no credential of an agent works, whatever the credential's own end, and none
// is given; before it, what the agent's credentials resolve to says when it comes.
func TestAgentEnds(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	end := now.Add(48 * time.Hour)
	if _, err := s.CreateAgent(Agent{Name: "late", Owner: "alice", Preset: "operator", Ends: *now}); err == nil {
		t.Error("an agent that has ended already was made")
	}
	if _, err := s.CreateAgent(Agent{Name: "codex", Owner: "alice", Preset: "operator", MachineAccess: AllAccess(), Ends: end}); err != nil {
		t.Fatal(err)
	}
	secret, tok, err := s.CreateAgentToken("codex", 90*24*time.Hour, "alice")
	if err != nil || !tok.Expires.Equal(end) {
		t.Fatalf("a token that outlasts its agent: %+v %v", tok, err)
	}
	in, err := s.CreateGrant(Grant{Agent: "codex", Client: "c", MachineAccess: AllAccess(), Expires: now.Add(30 * 24 * time.Hour)}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddAgentSSHKey("codex", SSHKey{Key: "ssh-ed25519 AAAA1", Fingerprint: "SHA256:k"}); err != nil {
		t.Fatal(err)
	}
	works := func() map[string]Principal {
		out := map[string]Principal{}
		for what, ask := range map[string]func() (Principal, bool){
			"token":  func() (Principal, bool) { return s.Authenticate(secret) },
			"access": func() (Principal, bool) { return s.Authenticate(in.Access) },
			"key":    func() (Principal, bool) { return s.PrincipalBySSHKey("SHA256:k") },
			"grant":  func() (Principal, bool) { return s.PrincipalWith("agent:codex", "grant:"+in.Grant.ID) },
			"agent":  func() (Principal, bool) { return s.Principal("agent:codex") },
		} {
			if p, ok := ask(); ok {
				out[what] = p
			}
		}
		return out
	}
	live := works()
	if len(live) != 5 {
		t.Fatalf("before its end: %+v", live)
	}
	for what, p := range live {
		if p.Expires.After(end) || p.Expires.IsZero() {
			t.Errorf("the %s ends at %v, the agent at %v", what, p.Expires, end)
		}
	}
	*now = end
	// the access token has run out by now: the refresh token gives none
	if _, err := s.RefreshGrant(in.Refresh, "c"); err == nil {
		t.Error("the sign-in of an agent that ended is refreshed")
	}
	if left := works(); len(left) != 0 {
		t.Errorf("after its end: %+v", left)
	}
	if _, _, err := s.CreateAgentToken("codex", 24*time.Hour, "alice"); err == nil {
		t.Error("an agent that ended was given a token")
	}
	if _, err := s.UpdateAgent("codex", func(a *Agent) error { a.Ends = now.Add(-time.Hour); return nil }); err == nil {
		t.Error("the end was moved to another time past")
	}
}

// TestAgentEndMoves: when a person moves an agent's end, the live tokens that end with it move with it, sooner
// or later; those with an end of their own stay, as do all of them when another agent moves it. What ended does
// not come back, and a token from a sign-in never outlasts that.
func TestAgentEndMoves(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	day := 24 * time.Hour
	end := now.Add(10 * day)
	if _, err := s.CreateAgent(Agent{Name: "codex", Owner: "alice", Preset: "operator", Ends: end}); err != nil {
		t.Fatal(err)
	}
	in, err := s.CreateGrant(Grant{Agent: "codex", Client: "c", MachineAccess: AllAccess(), Expires: now.Add(15 * day)}, true)
	if err != nil {
		t.Fatal(err)
	}
	with, _, _ := s.CreateAgentToken("codex", 30*day, "alice")
	own, _, _ := s.CreateAgentToken("codex", 3*day, "alice")
	minted, _, err := s.createAgentToken("codex", 30*day, "alice / codex", "grant:"+in.Grant.ID, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ends := func(secret string) time.Time {
		tok, ok := s.VerifyToken(secret)
		if !ok {
			return time.Time{}
		}
		return tok.Expires
	}
	move := func(to time.Time, tokens bool) Agent {
		t.Helper()
		a, err := s.updateAgent("codex", tokens, func(a *Agent) error { a.Ends = to; return nil }, nil)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	before, _ := s.Agent("codex")
	later := now.Add(20 * day)
	if a := move(later, true); a.Version != before.Version+1 {
		t.Errorf("the version did not move with the end: %d after %d", a.Version, before.Version)
	}
	if !ends(with).Equal(later) || !ends(own).Equal(now.Add(3*day)) || !ends(minted).Equal(in.Grant.Expires) {
		t.Errorf("moved later: %v, own %v, from the sign-in %v", ends(with), ends(own), ends(minted))
	}
	if err := s.RefreshTokens(); err != nil || !ends(with).Equal(later) {
		t.Errorf("as stored: %v %v", ends(with), err)
	}
	sooner := now.Add(5 * day)
	move(sooner, true)
	if !ends(with).Equal(sooner) {
		t.Errorf("moved sooner: %v", ends(with))
	}
	move(later, false) // as an agent that changes it does
	if !ends(with).Equal(sooner) {
		t.Errorf("moved by an agent: %v", ends(with))
	}
	move(sooner, false)
	move(time.Time{}, true)
	if !ends(with).Equal(sooner) {
		t.Errorf("once the agent has no end: %v", ends(with))
	}
	move(sooner, true)
	*now = sooner.Add(time.Hour)
	move(now.Add(10*day), true)
	if got := ends(with); !got.IsZero() {
		t.Errorf("a token that ended came back until %v", got)
	}
}

// TestRenewalStaysWithinTheAgent: a token that renews itself lasts no longer than its agent.
func TestRenewalStaysWithinTheAgent(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	end := now.Add(100 * 24 * time.Hour)
	if _, err := s.CreateAgent(Agent{Name: "codex", Owner: "alice", Preset: "operator", Ends: end}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateAgentToken("codex", 90*24*time.Hour, "alice"); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(80 * 24 * time.Hour)
	if _, tok, err := s.RenewToken("codex"); err != nil || !tok.Expires.Equal(end) {
		t.Errorf("renewed until %v, the agent ends at %v: %v", tok.Expires, end, err)
	}
}

// TestMigrateSignInCeilings: a sign-in from when the consent named a preset and machines follows its agent from
// then on only where that took nothing from it; one allowed less stays within that whatever becomes of the agent.
// It is done once.
func TestMigrateSignInCeilings(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	for _, a := range []Agent{
		{Name: "every", Owner: "alice", Preset: "operator", MachineAccess: AllAccess()},
		{Name: "one", Owner: "alice", Preset: "oncall", MachineAccess: NamedAccess("edge-1")},
		{Name: "steward", Owner: "alice", Preset: "owner", MachineAccess: AllAccess()},
		{Name: "dba", Owner: "alice", Preset: "operator", MachineAccess: NamedAccess("edge-1")},
	} {
		if _, err := s.CreateAgent(a); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.SaveAccessRule(AccessRule{Name: "databases", Subjects: []Subject{{Kind: SubjectAgent, Name: "dba"}}, Databases: MachineSelector{All: true}}, 0, "test", "cli", nil); err != nil {
		t.Fatal(err)
	}
	give := func(agent, preset string, access MachineAccess) string {
		t.Helper()
		in, err := s.CreateGrant(Grant{Agent: agent, Client: "c", ClientName: "C", Preset: preset, MachineAccess: access, Expires: now.Add(30 * 24 * time.Hour)}, true)
		if err != nil {
			t.Fatal(err)
		}
		return in.Grant.ID
	}
	type want struct{ preset, access bool } // whether the ceiling is gone
	wants := map[string]want{
		give("every", "operator", AllAccess()):            {true, true},
		give("every", "readonly", AllAccess()):            {false, true},
		give("every", "operator", NamedAccess("edge-1")):  {true, false},
		give("one", "operator", NamedAccess("edge-1")):    {true, true},
		give("one", "readonly", NamedAccess("edge-1")):    {false, true},
		give("steward", "operator", AllAccess()):          {false, true},
		give("steward", "owner", AllAccess()):             {true, true},
		give("dba", "operator", NamedAccess("edge-1")):    {true, false}, // it reached no database through this
		give("one", "oncall", NamedAccess("edge-1", "x")): {true, true},
	}
	scopes := map[string]int{}
	for id := range wants {
		g, _ := s.Grant(id)
		p, ok := s.PrincipalWith("agent:"+g.Agent, "grant:"+id)
		if !ok {
			t.Fatal(id)
		}
		scopes[id] = len(p.Scopes)
	}
	n, err := s.MigrateSignInCeilings()
	if err != nil || n != len(wants)-2 { // two have a preset that binds and all machines: nothing of theirs goes
		t.Fatalf("%d moved: %v", n, err)
	}
	for id, w := range wants {
		g, _ := s.Grant(id)
		if (g.Preset == "") != w.preset || g.IsAll() != w.access {
			t.Errorf("a sign-in as %s is %q %s now, want its ceilings gone: %+v", g.Agent, g.Preset, g.String(), w)
		}
		if p, ok := s.PrincipalWith("agent:"+g.Agent, "grant:"+id); !ok || len(p.Scopes) != scopes[id] || g.Preset != "" && g.Preset != "owner" && p.Administers() {
			t.Errorf("the move changed what a sign-in as %s may do: %+v", g.Agent, p)
		}
	}
	late := give("every", "operator", AllAccess())
	if n, err := s.MigrateSignInCeilings(); err != nil || n != 0 {
		t.Errorf("done again: %d %v", n, err)
	}
	if g, _ := s.Grant(late); g.Preset != "operator" {
		t.Errorf("a later sign-in was moved: %+v", g)
	}
}

// TestMigrationKeepsCeilingsThatBindLater: a sign-in held to the machines its consent named keeps that ceiling
// while any rule on record could take the agent beyond it: one that begins later, is switched off, has ended or
// lasts longer, or that selects by a group, a label or a database. So the move never gives it more, then or
// later; one whose agent has nothing beyond it follows the agent.
func TestMigrationKeepsCeilingsThatBindLater(t *testing.T) {
	const day = 24 * time.Hour
	names := func(n ...string) MachineSelector { return MachineSelector{Names: n} }
	for _, x := range []struct {
		name string
		rule func(now time.Time) AccessRule
		goes bool
	}{
		{"begins later", func(now time.Time) AccessRule {
			return AccessRule{Machines: names("edge-2"), ValidFrom: now.Add(7 * day)}
		}, false},
		{"switched off", func(time.Time) AccessRule { return AccessRule{Machines: names("edge-2"), Disabled: true} }, false},
		{"every machine later", func(now time.Time) AccessRule {
			return AccessRule{Machines: MachineSelector{All: true}, ValidFrom: now.Add(7 * day)}
		}, false},
		{"a label", func(time.Time) AccessRule {
			return AccessRule{Machines: MachineSelector{Labels: []LabelSelector{{Key: "zone", Value: "a"}}}}
		}, false},
		{"databases later", func(now time.Time) AccessRule {
			return AccessRule{Databases: MachineSelector{All: true}, ValidFrom: now.Add(7 * day)}
		}, false},
		{"the same machine later", func(now time.Time) AccessRule {
			return AccessRule{Machines: names("edge-1"), ValidFrom: now.Add(7 * day)}
		}, true},
		{"nothing more", nil, true},
	} {
		t.Run(x.name, func(t *testing.T) {
			s, now := openTest(t)
			owner(t, s, "alice")
			for _, m := range []string{"edge-1", "edge-2"} {
				if err := s.PutMachine(Machine{Name: m, Address: "192.0.2.10:22", User: "ops", HostKey: "ssh-ed25519 AAAA", Labels: map[string]string{"zone": m}, Added: *now}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.CreateAgent(Agent{Name: "codex", Owner: "alice", Preset: "operator", MachineAccess: NamedAccess("edge-1")}); err != nil {
				t.Fatal(err)
			}
			if x.rule != nil {
				r := x.rule(*now)
				r.Name, r.Subjects = "more", []Subject{{Kind: SubjectAgent, Name: "codex"}}
				if _, _, err := s.SaveAccessRule(r, 0, "test", "cli", nil); err != nil {
					t.Fatal(err)
				}
			}
			in, err := s.CreateGrant(Grant{Agent: "codex", Client: "c", ClientName: "C", MachineAccess: NamedAccess("edge-1"), Expires: now.Add(30 * day)}, true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.MigrateSignInCeilings(); err != nil {
				t.Fatal(err)
			}
			if g, _ := s.Grant(in.Grant.ID); g.IsAll() != x.goes {
				t.Errorf("its ceiling is %s now", g.String())
			}
			*now = now.Add(8 * day)
			if p, ok := s.PrincipalWith("agent:codex", "grant:"+in.Grant.ID); !ok || p.Reaches("edge-2") || !p.Reaches("edge-1") {
				t.Errorf("a sign-in consented to for edge-1 alone reaches edge-2 after the move, or no longer edge-1: %v", ok)
			}
		})
	}
}
