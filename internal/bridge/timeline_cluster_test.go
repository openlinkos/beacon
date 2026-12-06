package bridge

import (
	"context"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// TestTimelineClusterPages: a request to a cluster, and a session in a pod, name the cluster and the
// console's page of what they touched.
func TestTimelineClusterPages(t *testing.T) {
	e := newEnv(t)
	records(t, e)
	page, err := e.b.TimelineTrusted(context.Background(), TimelineQuery{Cluster: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{}
	for _, ev := range page.Events {
		if ev.Cluster != "prod" {
			t.Errorf("%s names cluster %q", ev.Kind, ev.Cluster)
		}
		pages[ev.Kind] = ev.Page
	}
	if !strings.HasSuffix(pages["session"], "/workspace/clusters/prod/pods/default/web-0") || !strings.HasSuffix(pages["kube"], "/workspace/clusters/prod") {
		t.Fatalf("pages: %v", pages)
	}
	for _, tc := range []struct {
		k    *store.KubeRequest
		want string
	}{
		{nil, "/workspace/clusters/prod"},
		{&store.KubeRequest{Resource: "pods", Namespace: "web", Name: "api-1"}, "/workspace/clusters/prod/pods/web/api-1"},
		{&store.KubeRequest{Resource: "pods", Subresource: "log", Namespace: "web", Name: "api-1"}, "/workspace/clusters/prod/pods/web/api-1/logs"},
		{&store.KubeRequest{Resource: "pods", Subresource: "exec", Namespace: "web", Name: "api-1"}, "/workspace/clusters/prod/pods/web/api-1"},
		{&store.KubeRequest{APIGroup: "apps", Resource: "deployments", Subresource: "scale", Namespace: "web", Name: "api"}, "/workspace/clusters/prod/deployments/web/api"},
		{&store.KubeRequest{APIGroup: "apps", Resource: "deployments", Namespace: "web"}, "/workspace/clusters/prod/deployments?namespace=web"},
		{&store.KubeRequest{Resource: "namespaces", Namespace: "web", Name: "web"}, "/workspace/clusters/prod/namespaces/web"},
		{&store.KubeRequest{Resource: "nodes", Name: "node-1"}, "/workspace/clusters/prod/nodes/node-1"},
		{&store.KubeRequest{Resource: "secrets", Namespace: "a b", Name: "x/y"}, "/workspace/clusters/prod/secrets/a%20b/x%2Fy"},
		{&store.KubeRequest{APIGroup: "rbac.authorization.k8s.io", Resource: "roles", Namespace: "web", Name: "r"}, "/workspace/clusters/prod"},
		{&store.KubeRequest{Resource: "", Path: "/version"}, "/workspace/clusters/prod"},
	} {
		if got := e.b.clusterPage("prod", tc.k); got != tc.want {
			t.Errorf("%+v: %s, want %s", tc.k, got, tc.want)
		}
	}
}
