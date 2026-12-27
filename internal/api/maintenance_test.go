package api

import (
	"fmt"
	"testing"
	"time"
)

// Manual and recurring maintenance make no silences; the list says whether each is active and when it
// next runs.
func TestMaintenanceStrategies(t *testing.T) {
	t.Parallel()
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
	if code, out := c.do("POST", "/api/v1/maintenance", write, `{"services": ["x"], "title": "Bad", "schedule": {"strategy": "interval", "start_time": "03:00", "minutes": 5}}`); code != 400 {
		t.Errorf("an interval without its days: %d %v", code, out)
	}
	// from noon of a day to come, when no 03:00 window is open: one that is starts with the schedule, not at 03:00
	from := time.Now().UTC().Truncate(24 * time.Hour).Add(36 * time.Hour)
	code, out = c.do("POST", "/api/v1/maintenance", write, `{"services": ["hub-example-com"], "title": "Backups",
		"starts_at": "`+from.Format(time.RFC3339)+`",
		"schedule": {"strategy": "interval", "interval_days": 3, "start_time": "03:00", "minutes": 30, "timezone": "Europe/Berlin"}}`)
	if code != 201 || out["schedule"].(map[string]any)["interval_days"] != float64(3) {
		t.Fatalf("every 3 days: %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/maintenance", write, "")
	all, _ := out["maintenance"].([]any)
	byTitle := map[string]map[string]any{}
	for _, x := range all {
		byTitle[x.(map[string]any)["title"].(string)] = x.(map[string]any)
	}
	weekly, interval := byTitle["Weekly patching"], byTitle["Backups"]
	if code != 200 || len(all) != 2 || weekly["active"] != true || weekly["next_start"] == nil {
		t.Fatalf("list: %d %v", code, out)
	}
	berlin, _ := time.LoadLocation("Europe/Berlin")
	next, _ := time.Parse(time.RFC3339, fmt.Sprint(interval["next_start"]))
	if interval["active"] != false || next.In(berlin).Format("15:04") != "03:00" || !next.After(from) {
		t.Errorf("every 3 days at 03:00 in Berlin, from tomorrow: %v", interval)
	}
	list := []any{weekly}
	if e.Bridge.InMaintenance("hub-example-com", time.Now()) {
		t.Error("maintenance a token planned is an agent's: announced, quieting nothing")
	}
	id := list[0].(map[string]any)["id"].(string)
	// changed whole, at the version last seen
	change := `{"services": ["hub-example-com", "x"], "title": "Patching", "if_version": %d,
		"schedule": {"strategy": "monthly", "days_of_month": [-1], "start_time": "02:00", "minutes": 30}}`
	code, out = c.do("PUT", "/api/v1/maintenance/"+id, write, fmt.Sprintf(change, 1))
	if code != 200 || out["title"] != "Patching" || out["version"] != float64(2) || out["schedule"].(map[string]any)["strategy"] != "monthly" || out["updated_by"] != "operator" {
		t.Errorf("change: %d %v", code, out)
	}
	if code, out := c.do("PUT", "/api/v1/maintenance/"+id, write, fmt.Sprintf(change, 1)); code != 409 || out["code"] != "maintenance.changed" {
		t.Errorf("a lost update: %d %v", code, out)
	}
	if code, out := c.do("PUT", "/api/v1/maintenance/"+id, write, `{"services": [], "title": "Patching"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("no monitors: %d %v", code, out)
	}
	if code, out := c.do("PUT", "/api/v1/maintenance/m-nope", write, fmt.Sprintf(change, 0)); code != 404 || out["code"] != "maintenance.not_found" {
		t.Errorf("unknown: %d %v", code, out)
	}
	if code, _ := c.do("PUT", "/api/v1/maintenance/"+id, e.Token(t, "reader", "status:read"), fmt.Sprintf(change, 0)); code != 403 {
		t.Errorf("without the scope: %d", code)
	}
	if code, _ := c.do("DELETE", "/api/v1/maintenance/"+id, write, ""); code != 200 {
		t.Errorf("end: %d", code)
	}
	if e.Bridge.InMaintenance("hub-example-com", time.Now()) {
		t.Error("ended maintenance quiets nothing")
	}
	if code, out := c.do("PUT", "/api/v1/maintenance/"+id, write, fmt.Sprintf(change, 0)); code != 409 || out["code"] != "maintenance.ended" {
		t.Errorf("changing one that ended: %d %v", code, out)
	}
}
