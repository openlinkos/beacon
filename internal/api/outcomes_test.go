package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/testutil"
)

// The alerts in each state, the history of resolved ones, and one alert with its outcomes.
func TestAlertStatesAndHistory(t *testing.T) {
	t.Parallel()
	e, c := setup(t)
	read := e.Token(t, "reader", "status:read")
	noRead := e.Token(t, "machine", "machines:ssh")
	group := testutil.GroupID()
	if code, _ := c.do(http.MethodGet, "/api/v1/alerts", noRead, ""); code != http.StatusForbidden {
		t.Fatalf("read permission: %d", code)
	}
	if code, out := c.do(http.MethodGet, "/api/v1/alerts?state=sideways", read, ""); code != http.StatusBadRequest || out["code"] != "bad_input" {
		t.Fatalf("a bad state: %d %+v", code, out)
	}
	code, out := c.do(http.MethodGet, "/api/v1/alerts?state=unacknowledged", read, "")
	counts, _ := out["counts"].(map[string]any)
	if code != http.StatusOK || len(out["alerts"].([]any)) != 1 || counts["firing"] != float64(1) || counts["unacknowledged"] != float64(1) {
		t.Fatalf("unacknowledged: %d %+v", code, out)
	}
	if _, out := c.do(http.MethodGet, "/api/v1/alerts?state=silenced", read, ""); len(out["alerts"].([]any)) != 0 {
		t.Errorf("nothing is silenced: %+v", out)
	}
	if err := e.Bridge.HandleWebhook(context.Background(), alertmanager.Webhook{GroupKey: testutil.GroupKey, Status: "resolved",
		CommonLabels: map[string]string{"service": "hub-example-com", "severity": "critical"}}); err != nil {
		t.Fatal(err)
	}
	code, out = c.do(http.MethodGet, "/api/v1/alerts?state=resolved&severity=critical", read, "")
	history, _ := out["history"].(map[string]any)
	if code != http.StatusOK || len(out["alerts"].([]any)) != 1 || history == nil || len(history["outcomes"].([]any)) != 1 {
		t.Fatalf("resolved: %d %+v", code, out)
	}
	code, out = c.do(http.MethodGet, "/api/v1/alerts/"+group, read, "")
	if code != http.StatusOK || out["alert"].(map[string]any)["id"] != group || len(out["outcomes"].([]any)) != 1 ||
		out["evidence"] == nil || out["timeline"] == nil || out["silences"] == nil {
		t.Fatalf("detail: %d %+v", code, out)
	}
}
