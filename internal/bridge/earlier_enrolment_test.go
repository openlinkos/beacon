package bridge

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestTimelineOfAnEarlierEnrolment: on the timeline and the audit log, whoever covers a machine, a cluster
// or a database added again under a name used before reads what was done since, not what was done on the
// one before.
func TestTimelineOfAnEarlierEnrolment(t *testing.T) {
	e := newEnv(t)
	now := time.Now().UTC().Truncate(time.Second)
	added := now.Add(-time.Hour)
	if _, err := e.st.RegisterMachine(store.Machine{Name: "edge-1", User: "beacon", Added: added}, nil, "api"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.AddCluster(store.Cluster{Name: "prod", Server: "https://k8s.example.com", Credential: store.CredentialToken, Sealed: []byte("sealed")}, false, "alice", "api", nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.AddDatabase(store.Database{Name: "orders", Engine: store.DatabasePostgres, Address: "db.example.com:5432", Accounts: []store.DatabaseAccount{{Name: "ro"}}}, false, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	cluster, _ := e.st.Cluster("prod")
	database, _ := e.st.Database("orders")
	if _, _, err := e.st.CreateToken("ci", []string{"status:read", "sessions:read"}, 24*time.Hour, "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.SaveAccessRule(store.AccessRule{Name: "ci", Subjects: []store.Subject{{Kind: store.SubjectToken, Name: "ci"}}, Machines: store.MachineSelector{Names: []string{"edge-1"}},
		Clusters: store.MachineSelector{Names: []string{"prod"}}, Databases: store.MachineSelector{Names: []string{"orders"}}}, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	p, ok := e.st.PrincipalWith("token:ci", "")
	if !ok || !p.Covers("edge-1") || p.IsAll() {
		t.Fatalf("the token's reach: %+v", p)
	}
	for target, at := range map[string]time.Time{"edge-1": added, store.ClusterTarget("prod"): cluster.Added, store.DatabaseTarget("orders"): database.Added} {
		for what, at := range map[string]time.Time{"before": at.Add(-time.Minute), "since": at.Add(time.Millisecond)} {
			if err := e.st.RecordCommand(store.CommandRecord{Time: at, Session: "20260101-000000-abcdef-1", Actor: "alice", Via: "api", Kind: "exec", Machine: target, Command: what + " " + target}); err != nil {
				t.Fatal(err)
			}
			action := map[string]string{"edge-1": "add_note", store.ClusterTarget("prod"): store.KubeRequestAction, store.DatabaseTarget("orders"): "database_session"}[target]
			if err := e.st.Audit(store.AuditEntry{Time: at, Actor: "alice", Via: "api", Action: action, Target: target, Detail: what + " " + target}); err != nil {
				t.Fatal(err)
			}
		}
	}
	entries := e.st.AuditLog(100)
	e.b.FilterSessionAudit(p, entries)
	var read []string
	for _, a := range entries {
		if a.Detail != "" && (a.Action == store.KubeRequestAction || a.Action == "database_session") {
			read = append(read, a.Detail)
		}
	}
	slices.Sort(read)
	if want := []string{"since cluster:prod", "since database:orders"}; !slices.Equal(read, want) {
		t.Errorf("the audit log's details: %q, want %q", read, want)
	}
	page, err := e.b.TimelineRecords(context.Background(), p, TimelineQuery{From: now.Add(-3 * time.Hour), To: now.Add(time.Hour), Kinds: []string{"command"}, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	read = nil
	for _, x := range page.Events {
		read = append(read, x.Text)
	}
	slices.Sort(read)
	if want := []string{"since cluster:prod", "since database:orders", "since edge-1"}; !slices.Equal(read, want) {
		t.Errorf("the timeline's commands: %q, want %q", read, want)
	}
}
