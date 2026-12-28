package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestDirectory: an agent that is shown the directory reads the names of the clusters and databases its person uses
// and it does not, as they are now; no address, account or credential, and nothing its person does not use. An agent
// is not shown it until somebody says so, one made before there was a directory included.
func TestDirectory(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "carol", "oncall")
	if _, err := s.CreateAgent(Agent{Name: "bot", Owner: "carol", Preset: "readonly"}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := s.CreateAgentToken("bot", 24*time.Hour, "carol")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"core", "prod"} {
		if _, _, err := s.AddCluster(Cluster{Name: name, Server: "https://hidden-server.example.com", Credential: CredentialToken, Sealed: []byte("sealed-credential")}, false, "alice", "api", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"orders", "payroll"} {
		if _, _, err := s.AddDatabase(Database{Name: name, Engine: DatabasePostgres, Address: "hidden-address.example.com:5432", Local: true, Default: "orders", Accounts: []DatabaseAccount{{Name: "hidden-account"}}}, false, "alice", "api", nil); err != nil {
			t.Fatal(err)
		}
	}
	rule := func(name string, sub Subject) AccessRule {
		t.Helper()
		_, r, err := s.SaveAccessRule(AccessRule{Name: name, Subjects: []Subject{sub}, Clusters: MachineSelector{Names: []string{"prod"}}, Databases: MachineSelector{Names: []string{"orders"}}}, 0, "alice", "api", nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	hers := rule("carol", Subject{Kind: SubjectPerson, Name: "carol"})
	reads := func(what, want string) {
		t.Helper()
		p, ok := s.Authenticate(secret)
		if !ok {
			t.Fatal("the agent's token")
		}
		raw, err := json.Marshal(s.Directory(p))
		if err != nil || string(raw) != want || strings.Contains(string(raw), "hidden") {
			t.Errorf("%s: %s %v, not %s", what, raw, err, want)
		}
	}
	const both = `{"clusters":[{"name":"prod"}],"databases":[{"name":"orders","engine":"postgres"}]}`
	reads("from the start", "{}")
	before, _ := s.Agent("bot")
	after, err := s.UpdateAgent("bot", func(a *Agent) error { a.Directory = true; return nil })
	if err != nil || after.Version != before.Version+1 {
		t.Fatalf("its version: %d after %d, %v", after.Version, before.Version, err)
	}
	reads("shown", both) // a role that uses neither: it may ask for one that does
	if _, err := s.UpdateAgent("bot", func(a *Agent) error { a.Preset = "oncall"; return nil }); err != nil {
		t.Fatal(err)
	}
	reads("with a role that uses them", both)
	its := rule("bot", Subject{Kind: SubjectAgent, Name: "bot"})
	reads("which it has", "{}")
	if _, err := s.DeleteAccessRule(its.ID, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	reads("which it has no longer", both)
	if _, err := s.DeleteAccessRule(hers.ID, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	reads("which its person has no longer", "{}")
	for _, who := range []string{"alice", "carol"} {
		if p, _ := s.AccountPrincipal(who); fmt.Sprint(s.Directory(p)) != fmt.Sprint(Directory{}) {
			t.Errorf("a person has a directory: %+v", s.Directory(p))
		}
	}
	var old Agent
	if err := json.Unmarshal([]byte(`{"name": "old", "owner": "carol", "preset": "oncall", "version": 3}`), &old); err != nil || old.Directory {
		t.Errorf("an agent from before is shown it: %+v %v", old, err)
	}
}
