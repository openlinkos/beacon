package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// TestSavedJobs: a person saves a command with its machines, with a schedule or none (it is then run by
// hand and has no next run), changes one into the other and runs it; a job with both kinds of schedule, or
// a token's, is refused.
func TestSavedJobs(t *testing.T) {
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e, _, gate := bastionSetup(t)
	mux := http.NewServeMux()
	api := &Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default()}
	api.Console = cookieConsole{api}
	api.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}
	link, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.Join(link, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	alice := signIn(t, e.Store, "alice")

	code, job := c.as(alice, "POST", "/api/v1/job-schedules", `{"name": "Restart nginx", "command": "systemctl restart nginx", "machines": ["web"]}`)
	id, _ := job["id"].(string)
	if code != 201 || id == "" || job["next_run"] != nil || job["cron"] != nil || job["every"] != nil || job["enabled"] != true || job["last_result"] != nil {
		t.Fatalf("a job run by hand: %d %v", code, job)
	}
	if code, out := c.as(alice, "PATCH", "/api/v1/job-schedules/"+id, `{"every": 30, "cron": "0 3 * * *"}`); code != 400 || out["code"] != "bad_input" ||
		!strings.Contains(out["error"].(string), "not both") {
		t.Errorf("two schedules at once: %d %v", code, out)
	}
	if code, out := c.as(alice, "PATCH", "/api/v1/job-schedules/"+id, `{"every": 30}`); code != 200 || out["next_run"] == nil {
		t.Errorf("given a schedule: %d %v", code, out)
	}
	if code, out := c.as(alice, "PATCH", "/api/v1/job-schedules/"+id, `{"every": 0}`); code != 200 || out["next_run"] != nil || out["every"] != nil {
		t.Errorf("run by hand again: %d %v", code, out)
	}
	op := e.Token(t, "op", "status:read", "machines:ssh")
	if code, out := c.do("POST", "/api/v1/job-schedules", op, `{"name": "x", "command": "true", "machines": ["web"]}`); code != 403 {
		t.Errorf("a token's saved job: %d %v", code, out)
	}

	code, run := c.as(alice, "POST", "/api/v1/job-schedules/"+id+"/run", "")
	if code != 202 || run["schedule"] != id || run["via"] != "console" {
		t.Fatalf("run by hand: %d %v", code, run)
	}
	code, out := c.as(alice, "GET", "/api/v1/job-schedules", "")
	jobs, _ := out["schedules"].([]any)
	if code != 200 || len(jobs) != 1 {
		t.Fatalf("the saved jobs: %d %v", code, out)
	}
	got := jobs[0].(map[string]any)
	runs, _ := got["runs"].([]any)
	last, _ := got["last_result"].(map[string]any)
	if len(runs) != 1 || runs[0].(map[string]any)["job"] != run["id"] || last["machines"] != float64(1) || got["next_run"] != nil {
		t.Errorf("its history: %v", got)
	}
	if code, out := c.as(alice, "DELETE", "/api/v1/job-schedules/"+id, ""); code != 204 {
		t.Errorf("removed: %d %v", code, out)
	}
	if code, out := c.as(alice, "GET", "/api/v1/job-schedules/"+id, ""); code != 404 || out["code"] != "schedule.not_found" {
		t.Errorf("once removed: %d %v", code, out)
	}
}
