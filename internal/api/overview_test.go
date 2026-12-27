package api

import (
	"net/http"
	"testing"
)

func TestOverviewRoute(t *testing.T) {
	t.Parallel()
	e, c, _ := setupMonitors(t)
	read := e.Token(t, "reader", "status:read")
	if code, out := c.do("GET", "/api/v1/overview", "", ""); code != http.StatusUnauthorized || out["code"] != "auth.required" {
		t.Errorf("without a credential: %d %v", code, out)
	}
	for query, buckets := range map[string]int{"": 48, "?days=1": 48, "?days=7": 56, "?days=30": 60} {
		code, out := c.do("GET", "/api/v1/overview"+query, read, "")
		if code != http.StatusOK {
			t.Fatalf("%q: %d %v", query, code, out)
		}
		uptime := out["figures"].(map[string]any)["uptime"].(map[string]any)
		if got := uptime["series"].([]any); len(got) != buckets || got[0] != nil || uptime["value"] != nil {
			t.Errorf("%q: %v", query, uptime)
		}
		// no SSH channel here: no machines, sessions or people
		for _, part := range []string{"machines", "people", "online"} {
			if _, ok := out[part]; ok {
				t.Errorf("%q: %s without an SSH channel", query, part)
			}
		}
		for _, part := range []string{"monitors", "changes"} {
			if l, ok := out[part].([]any); !ok || len(l) != 0 {
				t.Errorf("%q: %s: %v", query, part, out[part])
			}
		}
		// the caller's own token expires within the hour
		if l, _ := out["attention"].([]any); len(l) != 1 || l[0].(map[string]any)["id"] != "reader" || l[0].(map[string]any)["days"] != 0.0 {
			t.Errorf("%q: attention: %v", query, out["attention"])
		}
	}
	for _, days := range []string{"0", "2", "-1", "31", "1.5", "week", "7d"} {
		if code, out := c.do("GET", "/api/v1/overview?days="+days, read, ""); code != http.StatusBadRequest || out["code"] != "bad_input" || out["error"] != "days is 1, 7 or 30" {
			t.Errorf("days=%s: %d %v", days, code, out)
		}
	}
}
