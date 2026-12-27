package kube

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// TestLabelsStayWithinReach: rules select clusters by label and by group, so whoever changes clusters but may
// not use one does not relabel or move it so that a rule of theirs covers it, an agent that administers
// neither; what a rule does not name, they change.
func TestLabelsStayWithinReach(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, critical := range []bool{false, true} {
		e := setup(t)
		preset := "operator"
		if critical {
			preset = store.PresetOwner
			on := true
			if _, err := e.svc.Update(ctx, host, "prod", ClusterUpdate{Critical: &on}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := e.st.CreateAgent(store.Agent{Name: "ops", Owner: "olivia", Preset: preset, MachineAccess: store.AllMachines()}); err != nil {
			t.Fatal(err)
		}
		secret, _, err := e.st.CreateAgentToken("ops", time.Hour, "test")
		if err != nil {
			t.Fatal(err)
		}
		dev, err := e.st.SaveMachineGroup(store.MachineGroup{Name: "dev"}, "test", "cli")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.st.SaveAccessRule(store.AccessRule{Name: "dev", Subjects: []store.Subject{{Kind: store.SubjectAgent, Name: "ops"}},
			Clusters: store.MachineSelector{Labels: []store.LabelSelector{{Key: "env", Value: "dev"}}, Groups: []string{dev.ID}}}, 0, "test", "cli", nil); err != nil {
			t.Fatal(err)
		}
		p, _ := e.st.Authenticate(secret)
		who := sshgate.Actor{Name: p.Name(), Via: "api", Key: p.Key(), Cred: p.Cred()}
		labels, groups, other, note := map[string]string{"env": "dev"}, []string{dev.ID}, map[string]string{"env": "test"}, "changed"
		for what, in := range map[string]ClusterUpdate{"labels": {Labels: &labels}, "groups": {Groups: &groups}} {
			if _, err := e.svc.Update(ctx, who, "prod", in); !errors.Is(err, ErrForbidden) || !errors.Is(err, store.ErrBeyondReach) {
				t.Errorf("critical %v, %s: %v", critical, what, err)
			}
		}
		if r, _ := e.do(t, "GET", "/k8s/prod/api/v1/namespaces/default/pods", secret, ""); r.StatusCode != http.StatusForbidden {
			t.Errorf("critical %v: the agent uses the cluster it relabelled: %d", critical, r.StatusCode)
		}
		if _, err := e.svc.Update(ctx, who, "prod", ClusterUpdate{Labels: &other, Note: &note}); err != nil {
			t.Errorf("critical %v, a label no rule names: %v", critical, err)
		}
		if _, err := e.svc.Update(ctx, sshgate.Actor{Name: "olivia", Via: "console", Key: "user:olivia"}, "prod", ClusterUpdate{Labels: &labels}); err != nil {
			t.Errorf("critical %v, an owner: %v", critical, err)
		}
		if r, _ := e.do(t, "GET", "/k8s/prod/api/v1/namespaces/default/pods", secret, ""); r.StatusCode != http.StatusOK {
			t.Errorf("critical %v: what an owner gave it: %d", critical, r.StatusCode)
		}
	}
}
