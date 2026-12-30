package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestAuditTellsNoJobsCommand: what a job ran, the name and the place of a file it sent and what a saved
// job runs reach through the audit log, its search, its CSV and the export of the alert it was done for only
// whoever may read the job itself (GET /jobs/{id}, /job-schedules/{id}); everyone who reads the log sees
// that it was done, by whom and when.
func TestAuditTellsNoJobsCommand(t *testing.T) {
	t.Parallel()
	e, _, gate := bastionSetup(t)
	people(t, e) // alice is an owner, bob is on call
	if _, err := e.Store.DeleteAccessRule(store.EveryoneRuleID, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	rule := store.AccessRule{Name: "bob: web", Subjects: []store.Subject{{Kind: store.SubjectPerson, Name: "bob"}}, Machines: store.MachineSelector{Names: []string{"web"}}}
	if _, _, err := e.Store.SaveAccessRule(rule, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"web", "db"} { // enrolled before the jobs
		m, _ := e.Store.Machine(name)
		m.Added = time.Now().Add(-time.Hour)
		if err := e.Store.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	e.Bridge.SetJobs(gate.MayReadJobs)
	mux := http.NewServeMux()
	s := &Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default()}
	s.Console = cookieConsole{s}
	s.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	alice, bob := signIn(t, e.Store, "alice"), signIn(t, e.Store, "bob")

	asPerson := func(who signedIn) func(*http.Request) {
		return func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: ConsoleCookie, Value: who.id})
			r.Header.Set(CSRFHeader, who.csrf)
		}
	}
	run := testutil.GroupID() + "/d1" // all of it is done for the alert testutil fires
	made := func(path, body string) string {
		t.Helper()
		req, _ := http.NewRequest("POST", srv.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(store.RunHeader, run)
		asPerson(alice)(req)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode >= 300 || out.ID == "" {
			t.Fatalf("%s: %d %v", path, resp.StatusCode, err)
		}
		return out.ID
	}
	jobs := map[string]string{ // the word each has in its command, and its id
		"wombat":    made("/api/v1/jobs", `{"command": "echo wombat", "machines": ["web"]}`),
		"quokka":    made("/api/v1/jobs", `{"command": "echo quokka", "machines": ["db"]}`),
		"bandicoot": made("/api/v1/job-schedules", `{"name": "Tidy", "command": "echo bandicoot", "machines": ["web"]}`),
	}
	for _, a := range []store.AuditEntry{
		{Actor: "alice", Via: "api", Action: "job_send_file", Target: jobs["quokka"], Detail: "numbat.conf (12 bytes) to /etc/numbat.conf on 1 machines"},
		{Actor: "alice", Via: "api", Action: "job_start", Target: "20250101-000000-aaaaaa", Detail: "1 machines: echo potoroo"}, // no longer kept
		{Actor: "alice", Via: "api", Action: "job_schedule_remove", Target: "schedule:js-gone", Detail: `"Old": by hand on web as alice: echo dunnart`},
	} {
		a.Run = run
		if err := e.Store.Audit(a); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.Store.CheckpointAudit(); err != nil {
		t.Fatal(err)
	}

	status := e.Token(t, "status", "status:read")
	sessions := e.Token(t, "sessions", "status:read", "sessions:read")
	none := e.Token(t, "none", "status:read", "sessions:read")
	if _, err := e.Store.UpdateToken("none", func(tok *store.Token) error { tok.MachineAccess = store.NamedAccess(); return nil }); err != nil {
		t.Fatal(err)
	}
	readers := map[string]struct {
		req  func(*http.Request)
		sees []string
	}{
		"status:read":                     {func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+status) }, nil},
		"sessions:read, of no machine":    {func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+none) }, nil},
		"sessions:read, of every machine": {func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+sessions) }, []string{"wombat", "quokka", "numbat", "potoroo"}},
		"bob, on web":                     {asPerson(bob), []string{"wombat"}},
		"alice, an owner who made them":   {asPerson(alice), []string{"wombat", "quokka", "bandicoot", "numbat", "potoroo", "dunnart"}},
	}
	for who, r := range readers {
		get := func(method, path string) (int, []byte) {
			t.Helper()
			req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			r.req(req)
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			b, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, b
		}
		for word, id := range jobs { // the log agrees with the job's own route
			path := "/api/v1/jobs/" + id
			if word == "bandicoot" {
				path = "/api/v1/job-schedules/" + id
			}
			code, b := get("GET", path)
			if may := code == 200 && strings.Contains(string(b), word); may != slices.Contains(r.sees, word) {
				t.Errorf("%s: GET %s: %d", who, path, code)
			}
		}
		for _, path := range []string{"/api/v1/audit?limit=200", "/api/v1/audit?format=csv"} {
			code, b := get("GET", path)
			if code != 200 || !strings.Contains(string(b), "job_send_file") {
				t.Errorf("%s: GET %s: %d, or it lacks the entry", who, path, code)
			}
			for _, word := range []string{"wombat", "quokka", "bandicoot", "numbat", "potoroo", "dunnart"} {
				if got := strings.Contains(string(b), word); got != slices.Contains(r.sees, word) {
					t.Errorf("%s: GET %s tells %q: %t", who, path, word, got)
				}
			}
		}
		for _, word := range []string{"wombat", "quokka", "bandicoot", "numbat", "potoroo", "dunnart"} {
			for _, more := range []string{"", "&format=csv"} {
				_, b := get("GET", "/api/v1/audit?q="+word+more)
				found := strings.Contains(string(b), "job_")
				if found != slices.Contains(r.sees, word) {
					t.Errorf("%s: a search for %q%s finds the entry: %t", who, word, more, found)
				}
			}
		}
		code, b := get("POST", "/api/v1/alerts/"+testutil.GroupID()+"/export")
		if code != 200 {
			t.Fatalf("%s: export: %d", who, code)
		}
		files := unzip(t, b)
		if strings.Count(string(files["audit/entries.json"]), `"job_`) < 5 {
			t.Errorf("%s: the export lacks the entries: %s", who, files["audit/entries.json"])
		}
		for name, b := range files {
			for _, word := range []string{"wombat", "quokka", "bandicoot", "numbat", "potoroo", "dunnart"} {
				if !slices.Contains(r.sees, word) && strings.Contains(string(b), word) {
					t.Errorf("%s: the export's %s tells %q", who, name, word)
				}
			}
			if name == "audit/entries.json" && !json.Valid(b) {
				t.Errorf("%s: %s is no JSON", who, name)
			}
		}
	}
}
