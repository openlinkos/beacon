package bridge_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// adminEnv is Beacon with alice and carol (owners), bob (a user) and the agents of its tests.
type adminEnv struct {
	*testutil.Env
	t   *testing.T
	cli bridge.Actor
	n   int
}

func newAdminEnv(t *testing.T) *adminEnv {
	t.Helper()
	e := &adminEnv{Env: testutil.New(t), t: t}
	t.Cleanup(func() { e.Bridge.WaitCalls() })
	e.cli = accounts(t, e.Env)
	e.join("carol", "owner")
	for _, m := range []string{"edge-1", "edge-2"} {
		if err := e.Store.PutMachine(store.Machine{Name: m, Address: "192.0.2.10:22", User: "ops", HostKey: "ssh-ed25519 AAAA", Added: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

// shown is the state of the agent called name as the consent page shows it now.
func shown(st *store.Store, name string) string {
	a, _ := st.Agent(name)
	return bridge.AgentShown(a)
}

func (e *adminEnv) join(name, role string) {
	e.t.Helper()
	inv, err := e.Bridge.Invite(context.Background(), e.cli, role, "")
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.Bridge.Join(context.Background(), linkCode(e.t, inv), name, "", "correct horse battery"); err != nil {
		e.t.Fatal(err)
	}
}

// agent makes an agent on the host and is it, with a token of its own.
func (e *adminEnv) agent(in bridge.AgentInput) bridge.Actor {
	e.t.Helper()
	in.TTL = 24 * time.Hour
	out, err := e.Bridge.CreateAgent(context.Background(), e.cli, in)
	if err != nil {
		e.t.Fatal(err)
	}
	p, ok := e.Store.Authenticate(out.Secret)
	if !ok {
		e.t.Fatalf("the token of %s does not work", in.Name)
	}
	return bridge.ActorOf(p, "api")
}

// person is someone signed in to the console.
func (e *adminEnv) person(username string) bridge.Actor {
	e.t.Helper()
	p, ok := e.Store.AccountPrincipal(username)
	if !ok {
		e.t.Fatalf("no person %s", username)
	}
	return bridge.ActorOf(p, "console")
}

// next is a name nothing has yet.
func (e *adminEnv) next(prefix string) string {
	e.n++
	return fmt.Sprintf("%s-%d", prefix, e.n)
}

// group makes a user group on the host.
func (e *adminEnv) group(name string, members ...string) {
	e.t.Helper()
	_, err := e.Bridge.CreateUserGroup(context.Background(), e.cli, name, "", members)
	e.must(err)
}

// rule saves an access rule for one subject on the host.
func (e *adminEnv) rule(kind, name string, r store.AccessRule) {
	e.t.Helper()
	r.Name, r.Subjects = e.next("rule"), []store.Subject{{Kind: kind, Name: name}}
	_, _, err := e.Store.SaveAccessRule(r, 0, "test", "cli", nil)
	e.must(err)
}

// everything gives an agent that has all machines the clusters and databases too: all that an owner reaches.
func (e *adminEnv) everything(agent string) {
	e.t.Helper()
	e.rule(store.SubjectAgent, agent, store.AccessRule{Clusters: store.MachineSelector{All: true}, Databases: store.MachineSelector{All: true}})
}

func (e *adminEnv) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

// TestAgentsAdministerByPermission: what a person does with accounts:write, an agent that holds it does too,
// recorded as its own; without the scope, or for a person whose role no longer gives it, it is refused and
// nothing is recorded. What gets hold of someone else's way in takes an agent that administers.
func TestAgentsAdministerByPermission(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	b, st := e.Bridge, e.Store

	owner := e.agent(bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllAccess()})
	custom := e.agent(bridge.AgentInput{Name: "clerk", Owner: "alice", Preset: store.PresetCustom, Scopes: store.PeopleScopes, Machines: store.AllAccess()})
	without := e.agent(bridge.AgentInput{Name: "worker", Owner: "alice", Preset: "operator", Machines: store.AllAccess()})
	fallen := e.agent(bridge.AgentInput{Name: "fallen", Owner: "carol", Preset: store.PresetOwner, Machines: store.AllAccess()})
	role := "operator"
	if _, err := b.UpdateUser(ctx, e.cli, "carol", bridge.UserChange{Role: &role}); err != nil {
		t.Fatal(err)
	}
	e.agent(bridge.AgentInput{Name: "codex", Owner: "bob", Preset: "oncall"})
	e.group("team")

	for _, op := range []struct {
		name     string
		read     bool // answers without a record
		takeOver bool // takes an agent that administers
		want     error
		do       func(who bridge.Actor) error
	}{
		{name: "list people", read: true, do: func(who bridge.Actor) error { _, _, err := b.Users(who); return err }},
		{name: "list reset links", read: true, do: func(who bridge.Actor) error { _, err := b.ResetLinks(who); return err }},
		{name: "read the sign-in log", read: true, do: func(who bridge.Actor) error { _, _, err := b.SignIns(who, store.SignInFilter{Limit: 10}); return err }},
		{name: "read a person's console sessions", read: true, do: func(who bridge.Actor) error { _, err := b.UserSessions(who, "bob"); return err }},
		{name: "list everyone's agents", read: true, do: func(who bridge.Actor) error { _, err := b.Agents(who, ""); return err }},
		{name: "invite a person", do: func(who bridge.Actor) error { _, err := b.Invite(ctx, who, "operator", ""); return err }},
		{name: "withdraw an invitation", do: func(who bridge.Actor) error {
			l, err := b.Invite(ctx, e.cli, "viewer", "")
			e.must(err)
			_, err = b.WithdrawLink(ctx, who, l.ID)
			return err
		}},
		{name: "change a role", do: func(who bridge.Actor) error {
			r := map[bool]string{true: "viewer", false: "oncall"}[roleOf(st, "bob") == "oncall"]
			_, err := b.UpdateUser(ctx, who, "bob", bridge.UserChange{Role: &r})
			return err
		}},
		{name: "disable a person", do: func(who bridge.Actor) error {
			a, _ := st.Account("bob")
			off := !a.Disabled
			_, err := b.UpdateUser(ctx, who, "bob", bridge.UserChange{Disabled: &off})
			on := false
			_, back := b.UpdateUser(ctx, e.cli, "bob", bridge.UserChange{Disabled: &on})
			e.must(back)
			return err
		}},
		{name: "remove a person", do: func(who bridge.Actor) error {
			name := e.next("temp")
			e.join(name, "viewer")
			_, err := b.DeleteUser(ctx, who, name)
			return err
		}},
		{name: "sign a person out", do: func(who bridge.Actor) error { _, err := b.EndUserSessions(ctx, who, "bob"); return err }},
		{name: "reset a password", takeOver: true, do: func(who bridge.Actor) error { _, err := b.ResetLink(ctx, who, "bob"); return err }},
		{name: "reset two-factor sign-in", takeOver: true, read: true, want: store.ErrTwoFactorOff, do: func(who bridge.Actor) error { return b.ResetTwoFactor(ctx, who, "bob") }},
		{name: "change an email address", takeOver: true, do: func(who bridge.Actor) error {
			_, err := b.SetEmail(ctx, who, "bob", e.next("bob")+"@example.com")
			return err
		}},
		{name: "make an agent for someone", do: func(who bridge.Actor) error {
			_, err := b.CreateAgent(ctx, who, bridge.AgentInput{Name: e.next("made"), Owner: "bob", Preset: "oncall", Machines: store.AllAccess(), TTL: time.Hour})
			return err
		}},
		{name: "make a custom agent", do: func(who bridge.Actor) error {
			_, err := b.CreateAgent(ctx, who, bridge.AgentInput{Name: e.next("made"), Owner: "alice", Preset: store.PresetCustom, Scopes: []string{"status:read", "secrets:use"}})
			return err
		}},
		{name: "change someone's agent", do: func(who bridge.Actor) error {
			name := e.next("changed")
			e.agent(bridge.AgentInput{Name: name, Owner: "bob", Preset: "readonly"})
			preset, access := "oncall", store.NamedAccess("edge-1")
			_, err := b.UpdateAgent(ctx, who, name, bridge.AgentUpdate{Preset: &preset, Machines: &access})
			return err
		}},
		{name: "delete someone's agent", do: func(who bridge.Actor) error {
			name := e.next("gone")
			e.agent(bridge.AgentInput{Name: name, Owner: "bob", Preset: "readonly"})
			return b.DeleteAgent(ctx, who, name)
		}},
		{name: "give someone's agent a token", takeOver: true, do: func(who bridge.Actor) error { _, err := b.NewAgentToken(ctx, who, "codex", time.Hour); return err }},
		{name: "give someone's agent a key", takeOver: true, do: func(who bridge.Actor) error {
			line, _ := key(t)
			_, err := b.AddSSHKey(ctx, who, "codex", line, "")
			return err
		}},
		{name: "end an agent's sign-in", do: func(who bridge.Actor) error {
			g, err := st.CreateGrant(store.Grant{Agent: "codex", Client: "client", ClientName: "Client", Preset: "readonly", Expires: time.Now().Add(time.Hour)}, false)
			e.must(err)
			return b.RevokeGrant(ctx, who, g.Grant.ID)
		}},
		{name: "claim a token", do: func(who bridge.Actor) error {
			name := e.next("legacy")
			e.Token(t, name, "status:read", "machines:ssh")
			_, err := b.ClaimToken(ctx, who, name, "bob", "", "")
			return err
		}},
		{name: "make a group", do: func(who bridge.Actor) error {
			_, err := b.CreateUserGroup(ctx, who, e.next("group"), "", []string{"bob"})
			return err
		}},
		{name: "describe a group", do: func(who bridge.Actor) error {
			d := e.next("about")
			_, err := b.UpdateUserGroup(ctx, who, "team", bridge.GroupChange{Description: &d})
			return err
		}},
		{name: "add people to a group", takeOver: true, do: func(who bridge.Actor) error {
			_, err := b.AddGroupMembers(ctx, who, "team", []string{"bob"})
			if err == nil {
				_, back := b.RemoveGroupMember(ctx, e.cli, "team", "bob")
				e.must(back)
			}
			return err
		}},
		{name: "take a person out of a group", do: func(who bridge.Actor) error {
			name := e.next("group")
			e.group(name, "bob")
			_, err := b.RemoveGroupMember(ctx, who, name, "bob")
			return err
		}},
		{name: "delete a group", do: func(who bridge.Actor) error {
			name := e.next("group")
			e.group(name)
			return b.DeleteUserGroup(ctx, who, name)
		}},
		{name: "share a page", read: true, want: bridge.ErrShareNotFound, do: func(who bridge.Actor) error { _, err := b.CreateShareLink(ctx, who, "alert", "none"); return err }},
		{name: "revoke share links", read: true, want: bridge.ErrShareNotFound, do: func(who bridge.Actor) error { return b.RevokeShareLinks(ctx, who, "alert", "none") }},
		{name: "enrol a heartbeat", do: func(who bridge.Actor) error {
			_, err := b.EnrollNode(ctx, who, "heartbeat", e.next("job"), false)
			return err
		}},
	} {
		t.Run(op.name, func(t *testing.T) {
			able := []bridge.Actor{owner, custom}
			refused := []bridge.Actor{without, fallen}
			if op.takeOver {
				able, refused = able[:1], append(refused, custom)
			}
			for _, who := range able {
				before := len(st.AuditLog(1000))
				if err := op.do(who); !errors.Is(err, op.want) || op.want == nil && err != nil {
					t.Errorf("%s: %v", who.Name, err)
				}
				if !op.read && !wrote(st, who, before) {
					t.Errorf("%s: not recorded as its own: %+v", who.Name, st.AuditLog(3))
				}
			}
			for _, who := range refused {
				before := len(st.AuditLog(1000))
				if err := op.do(who); !errors.Is(err, bridge.ErrForbidden) || errors.Is(err, store.ErrPersonOnly) {
					t.Errorf("%s: %v", who.Name, err)
				}
				if wrote(st, who, before) {
					t.Errorf("%s: a refusal was recorded: %+v", who.Name, st.AuditLog(3))
				}
			}
		})
	}
}

func roleOf(st *store.Store, username string) string {
	a, _ := st.Account(username)
	return a.Role
}

// wrote reports whether who, an agent named with its person, has an entry after the first before of the log.
func wrote(st *store.Store, who bridge.Actor, before int) bool {
	log := st.AuditLog(1000)
	return strings.Contains(who.Name, " / ") && slices.ContainsFunc(log[:len(log)-before], func(a store.AuditEntry) bool { return a.Actor == who.Name })
}

// TestAgentsNeverGiveMoreThanTheyHave: the ceiling of what an agent with accounts:write gives, to people, to
// other agents and to itself.
func TestAgentsNeverGiveMoreThanTheyHave(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	b := e.Bridge
	root := e.agent(bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllAccess()})
	all := e.agent(bridge.AgentInput{Name: "clerk", Owner: "alice", Preset: store.PresetCustom, Scopes: store.PeopleScopes, Machines: store.AllAccess()})
	e.everything("root")
	narrow := e.agent(bridge.AgentInput{Name: "narrow", Owner: "alice", Preset: store.PresetCustom,
		Scopes: []string{"status:read", "sessions:read", "accounts:write", "machines:ssh"}, Machines: store.NamedAccess("edge-1")})
	worker := e.agent(bridge.AgentInput{Name: "worker", Owner: "alice", Preset: "operator", Machines: store.AllAccess()})
	e.agent(bridge.AgentInput{Name: "codex", Owner: "bob", Preset: "oncall"})
	e.agent(bridge.AgentInput{Name: "carols", Owner: "carol", Preset: store.PresetOwner, Machines: store.AllAccess()})
	e.agent(bridge.AgentInput{Name: "reader", Owner: "carol", Preset: "readonly"})

	create := func(who bridge.Actor, in bridge.AgentInput) error {
		in.Name = e.next("made")
		_, err := b.CreateAgent(ctx, who, in)
		return err
	}
	update := func(who bridge.Actor, name, preset string, machines *store.MachineAccess, scopes ...string) error {
		_, err := b.UpdateAgent(ctx, who, name, bridge.AgentUpdate{Preset: &preset, Scopes: scopes, Machines: machines})
		return err
	}
	role := func(who bridge.Actor, username, role string) error {
		_, err := b.UpdateUser(ctx, who, username, bridge.UserChange{Role: &role})
		return err
	}
	invite := func(who bridge.Actor, role string) error { _, err := b.Invite(ctx, who, role, ""); return err }
	token := func(who bridge.Actor, name string) error {
		_, err := b.NewAgentToken(ctx, who, name, time.Hour)
		return err
	}
	allMachines, other, own := store.AllAccess(), store.NamedAccess("edge-2"), store.NamedAccess("edge-1")
	name := "Alice"

	audits, chats := len(e.Store.AuditLog(1000)), len(e.Bot.Texts)
	for what, err := range map[string]error{
		// the owner role and the owner preset: only who administers
		"a custom agent invites an owner":      invite(all, "owner"),
		"a custom agent makes bob an owner":    role(all, "bob", "owner"),
		"a custom agent lowers its own person": role(all, "alice", "operator"),
		"a custom agent renames an owner": func() error {
			_, err := b.UpdateUser(ctx, all, "alice", bridge.UserChange{DisplayName: &name})
			return err
		}(),
		"a custom agent makes an administering agent for its person": create(all, bridge.AgentInput{Preset: store.PresetOwner}),
		"a custom agent makes one for another owner":                 create(all, bridge.AgentInput{Owner: "carol", Preset: store.PresetOwner}),
		"a custom agent makes itself administer":                     update(all, "clerk", store.PresetOwner, nil),
		"a custom agent makes another's agent administer":            update(all, "reader", store.PresetOwner, nil),
		"a custom agent takes a token of an administering agent":     token(all, "root"),
		"a custom agent takes a token of another owner's":            token(all, "carols"),
		"a custom agent takes a token of a weaker agent":             token(all, "reader"),
		"a custom agent resets a password":                           func() error { _, err := b.ResetLink(ctx, all, "bob"); return err }(),
		// scopes and machines beyond its own
		"beyond its scopes, for a higher person":           create(narrow, bridge.AgentInput{Owner: "carol", Preset: "operator"}),
		"beyond its scopes, custom":                        create(narrow, bridge.AgentInput{Owner: "carol", Preset: store.PresetCustom, Scopes: []string{"config:write"}}),
		"the vault, which it was not given":                create(narrow, bridge.AgentInput{Preset: store.PresetCustom, Scopes: []string{"secrets:use"}}),
		"the vault, through a preset":                      create(narrow, bridge.AgentInput{Preset: "readonly"}),
		"itself, beyond its scopes":                        update(narrow, "narrow", store.PresetCustom, nil, "status:read", "sessions:read", "accounts:write", "machines:ssh", "config:write"),
		"itself, to a preset with more":                    update(narrow, "narrow", "operator", nil),
		"every machine, when it reaches one":               create(narrow, bridge.AgentInput{Preset: store.PresetCustom, Scopes: []string{"status:read", "machines:ssh"}, Machines: allMachines}),
		"a machine it does not reach":                      create(narrow, bridge.AgentInput{Preset: store.PresetCustom, Scopes: []string{"status:read", "machines:ssh"}, Machines: other}),
		"a machine it does not reach, to itself":           update(narrow, "narrow", store.PresetCustom, &other, "status:read", "sessions:read", "accounts:write", "machines:ssh"),
		"a role that reaches every machine":                invite(narrow, "operator"),
		"someone with a role that reaches every machine":   role(narrow, "bob", "viewer"),
		"an administering agent, its own person's removal": func() error { _, err := b.DeleteUser(ctx, root, "alice"); return err }(),
		// without accounts:write: neither itself, nor its siblings, nor its person
		"a worker changes itself":          update(worker, "worker", "readonly", nil),
		"a worker makes itself administer": update(worker, "worker", store.PresetOwner, nil),
		"a worker changes a sibling":       update(worker, "narrow", "readonly", nil),
		"a worker makes a sibling":         create(worker, bridge.AgentInput{Preset: "readonly"}),
		"a worker deletes a sibling":       b.DeleteAgent(ctx, worker, "narrow"),
		"a worker gives itself a token":    token(worker, "worker"),
		"a worker gives a sibling a token": token(worker, "narrow"),
		"a worker changes its person":      role(worker, "alice", "operator"),
	} {
		if !errors.Is(err, bridge.ErrForbidden) {
			t.Errorf("%s: %v", what, err)
		}
	}
	quiet(t, e.Env, audits, chats)
	// never beyond the new agent's person either
	if err := create(root, bridge.AgentInput{Owner: "bob", Preset: store.PresetOwner}); !errors.Is(err, bridge.ErrBadInput) {
		t.Errorf("an administering agent for bob: %v", err)
	}
	if err := create(root, bridge.AgentInput{Owner: "bob", Preset: store.PresetCustom, Scopes: []string{"accounts:write"}}); !errors.Is(err, bridge.ErrBadInput) {
		t.Errorf("accounts:write for bob's agent: %v", err)
	}

	// within the ceiling
	e.must(create(narrow, bridge.AgentInput{Owner: "carol", Preset: store.PresetCustom, Scopes: []string{"status:read", "machines:ssh"}, Machines: own}))
	e.must(create(all, bridge.AgentInput{Owner: "carol", Preset: "operator", Machines: allMachines}))
	e.must(invite(all, "operator"))
	e.must(role(all, "bob", "operator"))
	e.must(invite(root, "owner"))
	e.must(create(root, bridge.AgentInput{Owner: "carol", Preset: store.PresetOwner, Machines: allMachines}))
	e.must(token(root, "carols"))
	e.must(role(root, "carol", "viewer"))
	if err := role(root, "alice", "viewer"); !errors.Is(err, store.ErrLastOwner) {
		t.Errorf("the last owner is lowered by their agent: %v", err)
	}
	if out, err := b.CreateAgent(ctx, root, bridge.AgentInput{Name: "mine"}); err != nil || out.Agent.Owner != "alice" || out.Agent.Preset != "operator" {
		t.Errorf("an agent makes one without naming whose or what: %+v %v", out.Agent, err)
	}
}

// TestAgentsLinksEndWithThem: an invitation an agent made works only while that agent could still make it.
func TestAgentsLinksEndWithThem(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	root := e.agent(bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllAccess()})
	e.everything("root")
	inv, err := e.Bridge.Invite(ctx, root, "owner", "")
	e.must(err)
	reset, err := e.Bridge.ResetLink(ctx, root, "bob")
	e.must(err)
	preset := "operator"
	if _, err := e.Bridge.UpdateAgent(ctx, e.cli, "root", bridge.AgentUpdate{Preset: &preset}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Bridge.Join(ctx, linkCode(t, inv), "dave", "", "correct horse battery"); err == nil {
		t.Error("an owner joined with the invitation of an agent that administers no more")
	}
	if _, err := e.Store.Reset(linkCode(t, reset), "another fine password"); err == nil {
		t.Error("the reset link of an agent that administers no more works")
	}
}

// TestWhatOnlyAPersonDoes: what is a person's own is refused to an agent and to a token, however much they
// may do, with one text.
func TestWhatOnlyAPersonDoes(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	root := e.agent(bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllAccess()})
	script := tokenActor(t, e.Env, "script", store.AllAccess(), store.PeopleScopes...)
	for _, who := range []bridge.Actor{root, script} {
		for what, err := range map[string]error{
			"change a password": e.Bridge.ChangePassword(ctx, who, "correct horse battery", "another fine password", ""),
			"change a profile":  func() error { _, err := e.Bridge.UpdateProfile(ctx, who, "Alice"); return err }(),
			"allow a client": func() error {
				_, err := e.Bridge.OAuthAgent(ctx, who, "client", "Client", "client", "readonly", store.AllAccess(), time.Now().Add(time.Hour))
				return err
			}(),
			"let a client act as an agent": func() error {
				_, err := e.Bridge.SignInAgent(ctx, who, "client", "Client", "root", shown(e.Store, "root"), time.Now().Add(time.Hour))
				return err
			}(),
		} {
			if !errors.Is(err, bridge.ErrForbidden) || !errors.Is(err, store.ErrPersonOnly) {
				t.Errorf("%s, %s: %v", who.Name, what, err)
			}
		}
	}
}

// TestAgentsFillGroupsWithinTheirReach: joining a group gives what its access rules give, so an agent adds
// people only to a group whose rules it could give itself.
func TestAgentsFillGroupsWithinTheirReach(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	root := e.agent(bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.NamedAccess("edge-1")})
	for group, machine := range map[string]string{"near": "edge-1", "far": "edge-2"} {
		e.group(group)
		if _, _, err := e.Store.SaveAccessRule(store.AccessRule{Name: group, Subjects: []store.Subject{{Kind: store.SubjectGroup, Name: group}},
			Machines: store.MachineSelector{Names: []string{machine}}, Accounts: []string{"ops"}}, 0, "test", "cli", nil); err != nil {
			t.Fatal(err)
		}
	}
	members := []string{"bob"}
	if _, err := e.Bridge.AddGroupMembers(ctx, root, "far", members); !errors.Is(err, bridge.ErrForbidden) {
		t.Errorf("people added to a group that reaches more than the agent: %v", err)
	}
	if _, err := e.Bridge.UpdateUserGroup(ctx, root, "far", bridge.GroupChange{Members: &members}); !errors.Is(err, bridge.ErrForbidden) {
		t.Errorf("the members set of a group that reaches more than the agent: %v", err)
	}
	if g, _ := e.Store.UserGroup("far"); len(g.Members) != 0 {
		t.Errorf("a refused change filled the group: %+v", g)
	}
	if g, err := e.Bridge.AddGroupMembers(ctx, root, "near", members); err != nil || !slices.Equal(g.Members, members) {
		t.Errorf("a group within the agent's reach: %+v %v", g, err)
	}
	empty := []string{}
	if _, err := e.Bridge.UpdateUserGroup(ctx, root, "near", bridge.GroupChange{Members: &empty}); err != nil {
		t.Errorf("a group emptied: %v", err)
	}
}

// TestAgentsGiveRolesWithinTheirReach: someone with a role uses what the access rules give everyone, and an
// owner everything, so an agent gives a role, or gets hold of a person's way in, only when it could give all
// of that itself.
func TestAgentsGiveRolesWithinTheirReach(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	clerk := e.agent(bridge.AgentInput{Name: "clerk", Owner: "alice", Preset: store.PresetCustom, Machines: store.AllMachines(),
		Scopes: []string{"status:read", "sessions:read", "alerts:write", "machines:ssh", "kubernetes:access", "accounts:write"}})
	root := e.agent(bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllMachines()})
	steward := e.agent(bridge.AgentInput{Name: "steward", Owner: "alice", Preset: store.PresetOwner})
	e.rule(store.SubjectAgent, "steward", store.AccessRule{Machines: store.MachineSelector{All: true}, Accounts: []string{"logs"}})
	e.agent(bridge.AgentInput{Name: "big", Owner: "carol", Preset: "operator", Machines: store.AllAccess()})
	invite := func(who bridge.Actor, role string) (bridge.LinkView, error) {
		return e.Bridge.Invite(ctx, who, role, "")
	}
	reset := func(who bridge.Actor, name string) error {
		_, err := e.Bridge.ResetLink(ctx, who, name)
		return err
	}
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, bridge.ErrForbidden) {
			t.Errorf("%s: %v", what, err)
		}
	}

	// every machine, but as one account: neither an owner's sign-in nor a role that uses machines
	refused("one account on every machine resets an owner", reset(steward, "carol"))
	refused("one account on every machine resets bob", reset(steward, "bob"))
	_, err := invite(steward, "oncall")
	refused("one account on every machine invites", err)
	_, err = e.Bridge.NewAgentToken(ctx, steward, "big", time.Hour)
	refused("one account on every machine equips an agent with every account", err)
	_, err = invite(steward, "viewer")
	e.must(err)

	// an owner's sign-in takes everything an owner reaches
	refused("every machine, no cluster, resets an owner", reset(root, "carol"))
	refused("every machine, no cluster, takes an owner's two-factor off", e.Bridge.ResetTwoFactor(ctx, root, "carol"))
	_, err = e.Bridge.SetEmail(ctx, root, "carol", "carol@example.com")
	refused("every machine, no cluster, moves an owner's email", err)
	e.everything("root")
	e.must(reset(root, "carol"))

	// what a rule gives everyone, whoever joins has
	early, err := invite(clerk, "oncall")
	e.must(err)
	e.rule(store.SubjectEveryone, "", store.AccessRule{Clusters: store.MachineSelector{Names: []string{"prod"}}})
	if _, err := e.Bridge.Join(ctx, linkCode(t, early), "mallory", "", "correct horse battery"); err == nil {
		t.Error("the invitation of an agent that uses no cluster gives one")
	}
	_, err = invite(clerk, "oncall")
	refused("an agent that uses no cluster invites someone who will", err)
	role := "operator"
	_, err = e.Bridge.UpdateUser(ctx, clerk, "bob", bridge.UserChange{Role: &role})
	refused("an agent that uses no cluster changes someone who does", err)
	_, err = invite(clerk, "viewer") // who uses no cluster
	e.must(err)
	_, err = invite(root, "oncall")
	e.must(err)
	e.must(reset(e.person("alice"), "carol"))
}

// TestAgentsTakeOverNobodyBeyondThem: a person's way in is theirs with what the rules give them by name or
// through their groups, so an agent without that gets hold of it by no link.
func TestAgentsTakeOverNobodyBeyondThem(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	root := e.agent(bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllMachines()})
	link, err := e.Bridge.ResetLink(ctx, root, "bob")
	e.must(err)
	e.group("cluster-team", "bob")
	e.rule(store.SubjectGroup, "cluster-team", store.AccessRule{Clusters: store.MachineSelector{Names: []string{"prod"}}})
	if _, err := e.Store.Reset(linkCode(t, link), "another fine password"); err == nil {
		t.Error("a reset link made before bob had the cluster works")
	}
	if _, err := e.Bridge.ResetLink(ctx, root, "bob"); !errors.Is(err, bridge.ErrForbidden) {
		t.Errorf("an agent without the cluster resets someone who has it: %v", err)
	}
	name := "Bob"
	if _, err := e.Bridge.UpdateUser(ctx, root, "bob", bridge.UserChange{DisplayName: &name}); err != nil { // no way in
		t.Error(err)
	}
	e.rule(store.SubjectAgent, "root", store.AccessRule{Clusters: store.MachineSelector{Names: []string{"prod"}}})
	_, err = e.Bridge.ResetLink(ctx, root, "bob")
	e.must(err)
}

// TestWhatASignInGivesEndsWithIt: a person lets a client in for a time and can end that. The tokens and keys
// that whoever holds the sign-in makes with it, for its agent, for another or with a token it made, end with
// it, expire no later, and as its own agent do no more than the consent allowed. A token's successor does not
// end with the token: that is how a harness rotates it.
func TestWhatASignInGivesEndsWithIt(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	shift := time.Duration(0)
	now := func() time.Time { return time.Now().Add(shift) }
	e.Store.SetClock(now)
	static := e.agent(bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.NamedAccess("edge-1")})
	e.agent(bridge.AgentInput{Name: "helper", Owner: "bob", Preset: "readonly"})
	signIn := func() (bridge.Actor, store.Grant) {
		t.Helper()
		g, err := e.Store.CreateGrant(store.Grant{Agent: "root", Client: "c", ClientName: "C", Preset: store.PresetOwner,
			MachineAccess: store.AllAccess(), Expires: now().Add(2 * time.Hour)}, false)
		if err != nil {
			t.Fatal(err)
		}
		p, ok := e.Store.Authenticate(g.Access)
		if !ok {
			t.Fatal("the sign-in does not work")
		}
		return bridge.ActorOf(p, "api"), g.Grant
	}
	actor := func(secret string) bridge.Actor {
		t.Helper()
		p, ok := e.Store.Authenticate(secret)
		if !ok {
			t.Fatal("the token does not work")
		}
		return bridge.ActorOf(p, "api")
	}
	issue := func(who bridge.Actor, agent string) bridge.AgentCreated {
		t.Helper()
		out, err := e.Bridge.NewAgentToken(ctx, who, agent, 90*24*time.Hour)
		if err != nil {
			t.Fatalf("a token for %s: %v", agent, err)
		}
		return out
	}
	addKey := func(who bridge.Actor, agent string) string {
		t.Helper()
		line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(testutil.Signer(t).PublicKey())))
		k, err := e.Bridge.AddSSHKey(ctx, who, agent, line, "")
		if err != nil {
			t.Fatalf("a key for %s: %v", agent, err)
		}
		return k.Fingerprint
	}
	for _, ending := range []string{"revoked", "expired"} {
		before := len(e.Store.Tokens())
		who, g := signIn()
		own := issue(who, "root")
		second := issue(actor(own.Secret), "root")
		made, err := e.Bridge.CreateAgent(ctx, who, bridge.AgentInput{Name: "made-" + ending, Owner: "carol", Preset: "readonly", TTL: 48 * time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		tokens := map[string]bridge.AgentCreated{"its own": own, "one more": second, "another agent's": issue(who, "helper"), "a new agent's": made}
		keys := map[string]string{"its own": addKey(who, "root"), "one more": addKey(actor(own.Secret), "root"), "another agent's": addKey(who, "helper")}
		check := func(when string, live bool) {
			t.Helper()
			for what, tok := range tokens {
				if _, ok := e.Store.Authenticate(tok.Secret); ok != live {
					t.Errorf("%s: %s token works %v", when, what, ok)
				}
				if tok.Token.Expires.After(g.Expires) {
					t.Errorf("%s token lasts beyond the sign-in: %s", what, tok.Token.Expires)
				}
			}
			for what, fp := range keys {
				if _, ok := e.Store.PrincipalBySSHKey(fp); ok != live {
					t.Errorf("%s: %s key works %v", when, what, ok)
				}
			}
		}
		check("during the sign-in", true)
		p, _ := e.Store.Authenticate(own.Secret)
		if me, err := e.Bridge.Whoami(p, "api"); err != nil || me.Credential != "token" || me.Name != own.Token.Name {
			t.Errorf("who the token is: %+v %v", me, err)
		}
		if r, err := e.Bridge.RenewToken(ctx, p, bridge.ActorOf(p, "api")); err != nil || r.Token.Expires.After(g.Expires) {
			t.Errorf("a renewal goes beyond the sign-in: %+v %v", r.Token, err)
		} else {
			tokens["renewed"] = bridge.AgentCreated{Secret: r.Secret, Token: own.Token}
		}
		opened := actor(own.Secret)
		if ending == "revoked" {
			if err := e.Bridge.RevokeGrant(ctx, e.cli, g.ID); err != nil {
				t.Fatal(err)
			}
		} else {
			shift += 3 * time.Hour
		}
		check(ending, false)
		if n := len(e.Store.Tokens()); n != before {
			t.Errorf("%s: %d tokens listed, %d before the sign-in", ending, n, before)
		}
		q, _ := e.Store.Principal("agent:root")
		if e.Store.CredentialLive(opened.Cred, q) {
			t.Errorf("%s: what the token opened stays open", ending)
		}
		if err := e.Store.RefreshTokens(); err != nil {
			t.Fatal(err)
		}
		check(ending+", after a restart", false)
	}

	// the consent holds the token as it holds the sign-in, whatever its agent is given later
	who, _ := signIn()
	narrow, err := e.Store.CreateGrant(store.Grant{Agent: "root", Client: "c", ClientName: "C", Preset: store.PresetOwner,
		MachineAccess: store.NamedAccess("edge-1"), Expires: now().Add(2 * time.Hour)}, false)
	if err != nil {
		t.Fatal(err)
	}
	wide, held := issue(who, "root"), issue(actor(narrow.Access), "root")
	key := addKey(actor(held.Secret), "root")
	all := store.AllAccess()
	if _, err := e.Bridge.UpdateAgent(ctx, e.cli, "root", bridge.AgentUpdate{Machines: &all}); err != nil {
		t.Fatal(err)
	}
	if p, ok := e.Store.Authenticate(wide.Secret); !ok || !p.Covers("edge-2") {
		t.Errorf("a token of a sign-in for all machines: %v", ok)
	}
	if p, ok := e.Store.Authenticate(held.Secret); !ok || p.Covers("edge-2") {
		t.Errorf("a token goes beyond its sign-in's consent (works %v)", ok)
	}
	if p, ok := e.Store.PrincipalBySSHKey(key); !ok || p.Covers("edge-2") {
		t.Errorf("a key goes beyond its sign-in's consent (works %v)", ok)
	}

	next := issue(static, "root")
	if err := e.Store.RevokeToken(strings.TrimPrefix(static.Cred, "token:")); err != nil {
		t.Fatal(err)
	}
	if p, ok := e.Store.Authenticate(next.Secret); !ok || !p.Administers() {
		t.Error("a token issued with one that was replaced ended with it")
	}
}

// TestEnablingIsACredential: enabling an agent makes the token it has work again, and moving its end on makes it
// work for longer, so either asks for what a new token for it asks for: an agent that reaches one machine gives
// neither to an agent whose access rules reach more, and what was off stays off.
func TestEnablingIsACredential(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	clerk := e.agent(bridge.AgentInput{Name: "clerk", Owner: "alice", Preset: store.PresetCustom,
		Scopes: []string{"status:read", "accounts:write", "machines:ssh"}, Machines: store.NamedAccess("edge-1")})
	root := e.agent(bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllAccess()})
	out, err := e.Bridge.CreateAgent(ctx, e.cli, bridge.AgentInput{Name: "deploy", Owner: "alice", Preset: store.PresetCustom,
		Scopes: []string{"status:read", "machines:ssh"}, Machines: store.NamedAccess("edge-1"), TTL: 24 * time.Hour})
	e.must(err)
	e.rule(store.SubjectAgent, "deploy", store.AccessRule{Name: "deploys", Machines: store.MachineSelector{Names: []string{"edge-2"}}, Accounts: []string{"*"}})
	off, on := true, false
	soon, later := time.Now().Add(10*24*time.Hour), time.Now().Add(20*24*time.Hour)
	for _, change := range []struct {
		name         string
		before, back bridge.AgentUpdate
	}{
		{"enabling", bridge.AgentUpdate{Disabled: &off}, bridge.AgentUpdate{Disabled: &on}},
		{"a later end", bridge.AgentUpdate{Until: &soon}, bridge.AgentUpdate{Until: &later}},
	} {
		t.Run(change.name, func(t *testing.T) {
			if _, err := e.Bridge.UpdateAgent(ctx, clerk, "deploy", change.before); err != nil {
				t.Fatalf("narrowing it: %v", err)
			}
			was, _ := e.Store.Agent("deploy")
			if _, err := e.Bridge.NewAgentToken(ctx, clerk, "deploy", time.Hour); !errors.Is(err, bridge.ErrForbidden) {
				t.Fatalf("a token for it: %v", err)
			}
			if _, err := e.Bridge.UpdateAgent(ctx, clerk, "deploy", change.back); !errors.Is(err, bridge.ErrForbidden) {
				t.Errorf("clerk, which reaches edge-1 alone, gave deploy its access back: %v", err)
			}
			if is, _ := e.Store.Agent("deploy"); is.Disabled != was.Disabled || !is.Ends.Equal(was.Ends) {
				t.Errorf("a refused change changed it: %+v", is)
			}
			if _, works := e.Store.Authenticate(out.Secret); works == was.Disabled {
				t.Errorf("its token works: %v", works)
			}
			if _, err := e.Bridge.UpdateAgent(ctx, root, "deploy", change.back); err != nil {
				t.Errorf("an owner's agent with the owner role: %v", err)
			}
			if p, works := e.Store.Authenticate(out.Secret); !works || !p.Reaches("edge-2") {
				t.Error("its token does not work again")
			}
		})
	}
}
