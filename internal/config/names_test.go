package config

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// TestNamesInSettings: the settings give rights by name: the vault's admins, people and groups, and who
// reports a healing rule's runs. Whoever is removed has them no more, nor has anyone made later under the
// name, also where an earlier version left it.
func TestNamesInSettings(t *testing.T) {
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key, err := secrets.LoadOrCreateKey(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := OpenManager(st, key, Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	join := func(name, role string) {
		t.Helper()
		var code string
		var err error
		if role == "owner" {
			code, _, err = st.CreateSetupLink()
		} else {
			code, _, err = st.CreateInvitation(role, "", store.LinkMaker{Name: "test", Key: store.LinkCLI})
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Join(code, name, "", "correct horse battery"); err != nil {
			t.Fatal(err)
		}
	}
	agent := func() {
		t.Helper()
		if _, err := st.CreateAgent(store.Agent{Name: "helper", Owner: "alice", Preset: "oncall", CreatedBy: "alice"}); err != nil {
			t.Fatal(err)
		}
	}
	group := func() {
		t.Helper()
		if _, err := st.CreateUserGroup(store.UserGroup{Name: "sre"}, "alice", nil); err != nil {
			t.Fatal(err)
		}
	}
	name := func() {
		t.Helper()
		cfg := m.View().Settings
		cfg.Credentials.Admins = []string{"alice", "bob", "group:sre"}
		cfg.Agents = []Agent{{Name: "wake", Kind: "webhook", URL: "https://agent.example.com/hook", Reporter: "agent:helper"}}
		if _, _, err := m.Update(ctx, "alice", "api", SettingsInput{Settings: &cfg,
			Secrets: &SecretUpdates{AgentSecrets: map[string]AgentSecretUpdate{"wake": {Map: map[string]string{"Authorization": "Bearer x"}}}}}); err != nil {
			t.Fatal(err)
		}
	}
	gone := func(when string) {
		t.Helper()
		c, _ := m.Current()
		if !slices.Equal(c.Credentials.Admins, []string{"alice"}) || len(c.Agents) != 1 || c.Agents[0].Reporter == "agent:helper" || c.Agents[0].Headers["Authorization"] != "Bearer x" {
			t.Errorf("%s: admins %q, healing rules %+v", when, c.Credentials.Admins, c.Agents)
		}
	}
	join("alice", "owner")
	join("bob", "operator")
	agent()
	group()
	name()

	if err := st.DeleteAgent("helper"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteUserGroup("sre", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.DeleteAccount("bob", nil); err != nil {
		t.Fatal(err)
	}
	gone("removed")

	join("bob", "operator")
	agent()
	group()
	name()
	if err := st.Storage().Update(func(tx kv.Tx) error { // as an earlier version left them
		for b, k := range map[string]string{"accounts": "bob", "agents": "helper", "user_groups": "sre"} {
			if err := tx.Delete([]byte(b), []byte(k)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	join("bob", "viewer")
	agent()
	group()
	gone("made again")
}
