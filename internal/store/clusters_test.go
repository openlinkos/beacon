package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// TestClusterRules: a rule selects clusters as it selects machines, with the action kube; a critical
// cluster only by name; an agent uses a cluster only when its rules and its owner's both give it.
func TestClusterRules(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "carol", "oncall")
	if _, err := s.CreateAgent(Agent{Name: "bot", Owner: "carol", Preset: "oncall"}); err != nil {
		t.Fatal(err)
	}
	g, err := s.SaveMachineGroup(MachineGroup{Name: "Production"}, "alice", "api")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []Cluster{
		{Name: "prod", Server: "https://k8s.example.com", Credential: CredentialToken, Sealed: []byte("sealed"), Groups: []string{g.ID}},
		{Name: "core", Server: "https://core.example.com", Credential: CredentialToken, Sealed: []byte("sealed"), Critical: true, Labels: map[string]string{"env": "prod"}},
	} {
		if _, _, err := s.AddCluster(c, false, "alice", "api", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	bad := []AccessRule{
		{Name: "kube without clusters", Subjects: []Subject{{Kind: SubjectPerson, Name: "carol"}}, Machines: MachineSelector{All: true}, Actions: []string{ActionKube}},
		{Name: "clusters without kube", Subjects: []Subject{{Kind: SubjectPerson, Name: "carol"}}, Clusters: MachineSelector{All: true}, Actions: []string{ActionShell}},
		{Name: "no group", Subjects: []Subject{{Kind: SubjectPerson, Name: "carol"}}, Clusters: MachineSelector{Groups: []string{"nope"}}, Actions: []string{ActionKube}},
	}
	for _, r := range bad {
		if _, _, err := s.SaveAccessRule(r, 0, "alice", "api", nil); !errors.Is(err, ErrBadRule) {
			t.Errorf("%s: %v", r.Name, err)
		}
	}
	rule := func(name string, sub Subject, sel MachineSelector) {
		t.Helper()
		if _, _, err := s.SaveAccessRule(AccessRule{Name: name, Subjects: []Subject{sub}, Clusters: sel, Actions: []string{ActionKube}}, 0, "alice", "api", nil); err != nil {
			t.Fatal(err)
		}
	}
	prod, _ := s.Cluster("prod")
	core, _ := s.Cluster("core")
	carol, _ := s.AccountPrincipal("carol")
	if carol.UsesCluster(prod) {
		t.Fatal("carol uses prod without a rule")
	}
	rule("carol: production", Subject{Kind: SubjectPerson, Name: "carol"}, MachineSelector{Groups: []string{g.ID}, Labels: []LabelSelector{{Key: "env"}}})
	carol, _ = s.AccountPrincipal("carol")
	if !carol.UsesCluster(prod) || carol.UsesCluster(core) {
		t.Fatalf("carol: prod %t, core (critical, by label) %t", carol.UsesCluster(prod), carol.UsesCluster(core))
	}
	bot, _ := s.AgentPrincipalAnyway("bot")
	if bot.UsesCluster(prod) {
		t.Fatal("the agent uses prod with its owner's rule alone")
	}
	rule("bot: core and prod", Subject{Kind: SubjectAgent, Name: "bot"}, MachineSelector{Names: []string{"prod", "core"}})
	bot, _ = s.AgentPrincipalAnyway("bot")
	if !bot.UsesCluster(prod) || bot.UsesCluster(core) {
		t.Fatalf("the agent: prod %t, core (its owner has no rule naming it) %t", bot.UsesCluster(prod), bot.UsesCluster(core))
	}
	alice, _ := s.AccountPrincipal("alice")
	if !alice.UsesCluster(core) {
		t.Fatal("an owner does not use a critical cluster")
	}
	// the group going takes it from the cluster and the rule
	if _, err := s.DeleteMachineGroup(g.ID, "alice", "api"); err != nil {
		t.Fatal(err)
	}
	if prod, _ = s.Cluster("prod"); len(prod.Groups) != 0 {
		t.Fatalf("the cluster keeps the group: %v", prod.Groups)
	}
	carol, _ = s.AccountPrincipal("carol")
	if carol.UsesCluster(prod) {
		t.Fatal("carol uses prod through a group that is gone")
	}
	for _, r := range s.AccessRules() {
		if strings.HasPrefix(r.Name, "carol") && (len(r.Clusters.Groups) != 0 || !strings.Contains(RuleSummary(r), "clusters label:env=")) {
			t.Fatalf("the rule: %+v %s", r.Clusters, RuleSummary(r))
		}
	}
}

// TestKubeAuditRecord: an audit entry keeps a Kubernetes request's fields, and reads them back.
func TestKubeAuditRecord(t *testing.T) {
	s, _ := openTest(t)
	k := &KubeRequest{Cluster: "prod", Verb: "create", Resource: "deployments", APIGroup: "apps", Namespace: "x", Status: 201, Body: []byte(`{"kind":"Deployment"}`)}
	if err := s.Audit(AuditEntry{Actor: "carol / bot", Via: "kube", Action: KubeRequestAction, Target: ClusterTarget("prod"), Detail: "create deployments.apps in x", Kube: k}); err != nil {
		t.Fatal(err)
	}
	if err := s.Audit(AuditEntry{Actor: "carol", Via: "api", Action: "ack", Target: "g1"}); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.AuditQuery(AuditFilter{Target: ClusterTarget("prod"), Limit: 10})
	if err != nil || len(got) != 1 || got[0].Kube == nil || got[0].Kube.Status != 201 || string(got[0].Kube.Body) != `{"kind":"Deployment"}` {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := s.VerifyAudit(); err != nil {
		t.Fatalf("the chain: %v", err)
	}
}

// TestKubeCredential: a person's credential for kubectl resolves to them for its cluster, is no console
// session, and ends with their sessions.
func TestKubeCredential(t *testing.T) {
	s, _ := openTest(t)
	a := owner(t, s, "alice")
	secret, cs, err := s.CreateKubeCredential(a, "prod", time.Hour, SessionInfo{Method: "console"})
	if err != nil || !IsKubeSecret(secret) || cs.Name != "prod" {
		t.Fatalf("%v %+v", err, cs)
	}
	p, got, ok := s.AuthenticateKube(secret)
	if !ok || p.User != "alice" || got.Name != "prod" || !s.CredentialLive("kube:"+got.ID(), p) {
		t.Fatalf("%+v %+v %v", p, got, ok)
	}
	if _, err := s.ConsoleSessionByID(strings.TrimPrefix(secret, KubePrefix)); err == nil {
		t.Fatal("a credential for kubectl is a console session")
	}
	if _, ok := s.Authenticate(secret); ok {
		t.Fatal("the API takes a credential for kubectl")
	}
	s.DeleteAccountSessions("alice", "")
	if _, _, ok := s.AuthenticateKube(secret); ok || s.CredentialLive("kube:"+got.ID(), p) {
		t.Fatal("the credential outlives the person's sessions")
	}
}
