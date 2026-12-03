package kube

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// TestKubectlSmoke: kubectl itself, when it is installed, reaches the cluster through Beacon with a
// kubeconfig Beacon wrote and the agent's own token. Skipped where there is no kubectl.
func TestKubectlSmoke(t *testing.T) {
	kubectl, err := exec.LookPath("kubectl")
	if err != nil {
		t.Skip("no kubectl")
	}
	e := setup(t)
	b, err := WriteKubeconfig(KubeconfigInput{Cluster: "prod", Server: e.proxy.URL + "/k8s/prod", Token: e.agent})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	out, _ := exec.Command(kubectl, "--kubeconfig", path, "version", "-o", "json").CombinedOutput()
	if !strings.Contains(string(out), "v1.31.2") {
		t.Fatalf("kubectl did not reach the cluster:\n%s", out)
	}
	if got := e.kubeEntries(t, store.KubeRequestAction); len(got) == 0 || !strings.HasPrefix(got[0].Kube.UserAgent, "kubectl") {
		t.Fatalf("the record: %+v", got)
	}
}
