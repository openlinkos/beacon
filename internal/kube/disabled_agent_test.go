package kube

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestEndedAgentOnACluster: kubectl with the token of an agent past its end is refused, whatever the token's
// own end.
func TestEndedAgentOnACluster(t *testing.T) {
	t.Parallel()
	e := setup(t)
	const path = "/k8s/prod/api/v1/namespaces/default/pods"
	end := time.Now().Add(time.Hour)
	if _, err := e.st.UpdateAgent("claude", func(a *store.Agent) error { a.Ends = end; return nil }); err != nil {
		t.Fatal(err)
	}
	if resp, b := e.do(t, "GET", path, e.agent, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("before its end: %d %s", resp.StatusCode, b)
	}
	e.st.SetClock(func() time.Time { return end.Add(time.Second) })
	if resp, b := e.do(t, "GET", path, e.agent, ""); resp.StatusCode != http.StatusUnauthorized || strings.Contains(string(b), "PodList") {
		t.Errorf("after it: %d %s", resp.StatusCode, b)
	}
}

// TestDisabledAgentOnACluster: kubectl with a disabled agent's token is refused, and says why.
func TestDisabledAgentOnACluster(t *testing.T) {
	t.Parallel()
	e := setup(t)
	path := "/k8s/prod/api/v1/namespaces/default/pods"
	if resp, b := e.do(t, "GET", path, e.agent, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("before: %d %s", resp.StatusCode, b)
	}
	set := func(off bool) {
		t.Helper()
		if _, err := e.st.UpdateAgent("claude", func(a *store.Agent) error { a.Disabled = off; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	set(true)
	for _, r := range [][2]string{{"GET", path}, {"POST", path}, {"GET", "/k8s/prod/api/v1/namespaces/default/pods?watch=true"}, {"GET", "/k8s/nowhere/api"}} {
		resp, b := e.do(t, r[0], r[1], e.agent, "")
		if reason, _, code := status(t, b); resp.StatusCode != http.StatusForbidden || reason != "Forbidden" || code != "agent.disabled" || strings.Contains(string(b), "PodList") {
			t.Errorf("%s %s: %d %s", r[0], r[1], resp.StatusCode, b)
		}
	}
	set(false)
	if resp, b := e.do(t, "GET", path, e.agent, ""); resp.StatusCode != http.StatusOK {
		t.Errorf("enabled again: %d %s", resp.StatusCode, b)
	}
}
