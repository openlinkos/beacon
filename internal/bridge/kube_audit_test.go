package bridge

import (
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// TestKubeAuditProjection: what was done on a Kubernetes cluster keeps its detail, path and body for an
// owner, and for anyone else who does not cover the cluster shows only who did what to which resource.
func TestKubeAuditProjection(t *testing.T) {
	e := newEnv(t)
	k := &store.KubeRequest{Cluster: "prod", Verb: "create", Resource: "secrets", Path: "/api/v1/namespaces/x/secrets", Status: 201,
		Body: []byte(`{"kind":"Secret","data":{"a":"(redacted)"}}`)}
	if err := e.st.Audit(store.AuditEntry{Actor: "carol", Via: "kube", Action: store.KubeRequestAction, Target: store.ClusterTarget("prod"),
		Detail: "create secrets in x -> 201", Kube: k}); err != nil {
		t.Fatal(err)
	}
	viewer := store.Principal{Scopes: []string{"status:read", "sessions:read"}, MachineAccess: store.MachineAccess{Access: store.AccessAll}}
	entries := e.st.AuditLog(1)
	e.b.FilterSessionAudit(viewer, entries)
	if entries[0].Detail != "" || entries[0].Kube == nil || entries[0].Kube.Body != nil || entries[0].Kube.Path != "" || entries[0].Kube.Resource != "secrets" {
		t.Fatalf("the viewer's projection: %+v %+v", entries[0], entries[0].Kube)
	}
	entries = e.st.AuditLog(1)
	e.b.FilterSessionAudit(store.Principal{Scopes: []string{"sessions:read"}, MachineAccess: store.MachineAccess{Access: store.AccessEvery}}, entries)
	if entries[0].Detail == "" || entries[0].Kube.Body == nil {
		t.Fatalf("an owner's: %+v", entries[0])
	}
}
