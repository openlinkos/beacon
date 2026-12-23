package store

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// withoutVersion rewrites a record as a Beacon from before it had versions left it.
func withoutVersion(t *testing.T, s *Store, bucket []byte, key string) {
	t.Helper()
	if err := s.db.Update(func(tx kv.Tx) error {
		var m map[string]any
		if err := json.Unmarshal(tx.Get(bucket, []byte(key)), &m); err != nil {
			return err
		}
		delete(m, "version")
		b, _ := json.Marshal(m)
		return tx.Put(bucket, []byte(key), b)
	}); err != nil {
		t.Fatal(err)
	}
}

// TestVersionsMove: a record's version moves with what a save of it would replace, from nought for one
// written before there were versions, and with nothing else.
func TestVersionsMove(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "olivia")
	invite(t, s, "victor", "viewer")
	if _, err := s.CreateUserGroup(UserGroup{Name: "ops", Members: []string{"olivia", "victor"}}, "olivia", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAgent(Agent{Name: "codex", Owner: "olivia", Preset: "readonly", MachineAccess: NamedAccess("web")}); err != nil {
		t.Fatal(err)
	}
	g, err := s.SaveMachineGroup(MachineGroup{Name: "Production", Version: 7}, "olivia", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutChannel(NotificationChannel{ID: "chat", Name: "Chat", Version: 7}, nil, AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	account := func() int64 { a, _ := s.Account("victor"); return a.Version }
	group := func() int64 { g, _ := s.UserGroup("ops"); return g.Version }
	agent := func() int64 { a, _ := s.Agent("codex"); return a.Version }
	machines := func() int64 { g, _ := s.MachineGroup(g.ID); return g.Version }
	channel := func() int64 { c, _ := s.Channel("chat"); return c.Version }
	for name, version := range map[string]func() int64{"account": account, "group": group, "agent": agent, "machine group": machines, "channel": channel} {
		if v := version(); v != 1 {
			t.Errorf("a new %s has version %d, want 1", name, v)
		}
	}
	withoutVersion(t, s, bucketAccounts, "victor")
	withoutVersion(t, s, bucketUserGroups, "ops")
	withoutVersion(t, s, bucketAgents, "codex")
	withoutVersion(t, s, bucketMachineGroups, g.ID)
	withoutVersion(t, s, bucketChannels, "chat")

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	setAccount := func(change func(*Account)) func() {
		return func() {
			_, err := s.UpdateAccount("victor", func(a *Account) error { change(a); return nil })
			must(err)
		}
	}
	email := func(address string) func() {
		return func() { _, _, err := s.SetEmail("victor", address, nil); must(err) }
	}
	setGroup := func(change func(*UserGroup)) func() {
		return func() {
			_, err := s.UpdateUserGroup("ops", "olivia", func(g *UserGroup) error { change(g); return nil }, nil)
			must(err)
		}
	}
	setAgent := func(change func(*Agent)) func() {
		return func() {
			_, err := s.UpdateAgent("codex", func(a *Agent) error { change(a); return nil })
			must(err)
		}
	}
	setMachines := func(name, note string) func() {
		return func() {
			_, err := s.SaveMachineGroup(MachineGroup{ID: g.ID, Name: name, Note: note}, "olivia", "test")
			must(err)
		}
	}
	soon := s.now().Add(time.Hour)
	for _, step := range []struct {
		name    string
		version func() int64
		do      func()
		want    int64
	}{
		{"a role", account, setAccount(func(a *Account) { a.Role = "oncall" }), 1},
		{"the same role", account, setAccount(func(a *Account) { a.Role = "oncall" }), 1},
		{"a version of the caller's own", account, setAccount(func(a *Account) { a.Version = 40 }), 1},
		{"a display name", account, setAccount(func(a *Account) { a.DisplayName = "Victor V" }), 2},
		{"a Feishu ID", account, setAccount(func(a *Account) { a.FeishuOpenID = "ou_1" }), 3},
		{"switched off", account, setAccount(func(a *Account) { a.Disabled = true }), 4},
		{"switched on", account, setAccount(func(a *Account) { a.Disabled = false }), 5},
		{"an address", account, email("victor@example.com"), 6},
		{"the same address", account, email("victor@example.com"), 6},
		{"a language", account, setAccount(func(a *Account) { a.Language = "zh" }), 6},
		{"a sign-in", account, func() { _, err := s.SignIn("victor", "correct horse battery"); must(err) }, 6},
		{"a password", account, func() { must(s.SetPassword("victor", "another horse battery", "")) }, 6},

		{"the same members", group, setGroup(func(g *UserGroup) { g.Members = append(g.Members, "victor") }), 0},
		{"a description", group, setGroup(func(g *UserGroup) { g.Description = "On call" }), 1},
		{"a member less", group, setGroup(func(g *UserGroup) { g.Members = []string{"olivia"} }), 2},
		{"a member more", group, setGroup(func(g *UserGroup) { g.Members = append(g.Members, "victor") }), 3},

		{"the same agent", agent, setAgent(func(*Agent) {}), 0},
		{"a key", agent, func() {
			_, err := s.AddAgentSSHKey("codex", SSHKey{Fingerprint: "SHA256:x", Key: "ssh-ed25519 x"})
			must(err)
		}, 0},
		{"a preset", agent, setAgent(func(a *Agent) { a.Preset = PresetCustom; a.Scopes = []string{"status:read"} }), 1},
		{"a scope", agent, setAgent(func(a *Agent) { a.Scopes = append(a.Scopes, "sessions:read") }), 2},
		{"a machine until later", agent, setAgent(func(a *Agent) {
			a.MachineAccess = NamedAccess("web", "db")
			a.MachineUntil = map[string]time.Time{"db": soon}
		}), 3},
		{"nothing ended yet", agent, func() { _, err := s.TidyMachineAccess(soon.Add(-time.Minute)); must(err) }, 3},
		// a form opened before would name the machine again, with no end this time
		{"a machine whose time ended", agent, func() { _, err := s.TidyMachineAccess(soon); must(err) }, 4},

		{"the same machine group", machines, setMachines("Production", ""), 0},
		{"a machine group's name", machines, setMachines("Live", ""), 1},
		{"a machine group's note", machines, setMachines("Live", "Main"), 2},

		{"a channel", channel, func() { must(s.PutChannel(NotificationChannel{ID: "chat", Name: "Chat 2"}, nil, AuditEntry{})) }, 1},
	} {
		step.do()
		if got := step.version(); got != step.want {
			t.Fatalf("after %s: version %d, want %d", step.name, got, step.want)
		}
	}
}

// TestRemovedPersonLeavesGroups: whoever is removed is out of every group for good: the group's version
// moves, and someone who takes the username later is in none of them.
func TestRemovedPersonLeavesGroups(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "olivia")
	invite(t, s, "victor", "viewer")
	for name, members := range map[string][]string{"ops": {"olivia", "victor"}, "web": {"olivia"}} {
		if _, err := s.CreateUserGroup(UserGroup{Name: name, Members: members}, "olivia", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.DeleteAccount("victor", nil); err != nil {
		t.Fatal(err)
	}
	ops, _ := s.UserGroup("ops")
	web, _ := s.UserGroup("web")
	if ops.Version != 2 || web.Version != 1 || !slices.Equal(ops.Members, []string{"olivia"}) {
		t.Errorf("the groups after victor went: %+v and %+v", ops, web)
	}
	invite(t, s, "victor", "viewer")
	if in := s.UserGroupsOf("victor"); len(in) != 0 {
		t.Errorf("a new victor is in the old one's groups: %v", in)
	}

	// a group an earlier Beacon left the name in
	if err := s.db.Update(func(tx kv.Tx) error {
		return tx.Put(bucketUserGroups, []byte("ops"), []byte(`{"name": "ops", "members": ["olivia", "wanda"]}`))
	}); err != nil {
		t.Fatal(err)
	}
	invite(t, s, "wanda", "viewer")
	if in := s.UserGroupsOf("wanda"); len(in) != 0 {
		t.Errorf("wanda is in a group that named someone before her: %v", in)
	}
}
