package api

import (
	"testing"
	"time"
)

// Manual and recurring maintenance make no silences; the list says whether each is active and when it
// next runs.
func TestMaintenanceStrategies(t *testing.T) {
	e, c := setup(t)
	write := e.Token(t, "operator", "status:read", "maintenance:write")
	madeBefore := len(e.AM.Created)
	code, out := c.do("POST", "/api/v1/maintenance", write, `{"services": ["hub-example-com"], "title": "Weekly patching",
		"schedule": {"strategy": "weekly", "weekdays": [0,1,2,3,4,5,6], "start_time": "00:00", "minutes": 1440, "timezone": "UTC"}}`)
	if code != 201 || out["schedule"].(map[string]any)["strategy"] != "weekly" || out["silences"] != nil {
		t.Fatalf("weekly: %d %v", code, out)
	}
	if len(e.AM.Created) != madeBefore {
		t.Error("recurring maintenance makes no silences")
	}
	if code, out := c.do("POST", "/api/v1/maintenance", write, `{"services": ["x"], "title": "Bad", "schedule": {"strategy": "cron", "cron": "nonsense", "minutes": 5}}`); code != 400 {
		t.Errorf("a bad cron: %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/maintenance", write, "")
	list, _ := out["maintenance"].([]any)
	if code != 200 || len(list) != 1 || list[0].(map[string]any)["active"] != true || list[0].(map[string]any)["next_start"] == nil {
		t.Fatalf("list: %d %v", code, out)
	}
	if e.Bridge.InMaintenance("hub-example-com", time.Now()) {
		t.Error("maintenance a token planned is an agent's: announced, quieting nothing")
	}
	id := list[0].(map[string]any)["id"].(string)
	if code, _ := c.do("DELETE", "/api/v1/maintenance/"+id, write, ""); code != 200 {
		t.Errorf("end: %d", code)
	}
	if e.Bridge.InMaintenance("hub-example-com", time.Now()) {
		t.Error("ended maintenance quiets nothing")
	}
}
