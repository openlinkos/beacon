package mcpserver

import (
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// run_job names the jobs of the agent's owner and runs one with the agent's own rights, on its own machines:
// never the owner's beyond them.
func TestRunJob(t *testing.T) {
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	var gate *sshgate.Gate
	e := testutil.NewWith(t, func(d *bridge.Deps) {
		var err error
		gate, err = sshgate.New(sshgate.Deps{Store: d.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: filepath.Join(t.TempDir(), "rec"), Lang: i18n.EN, Log: slog.Default()})
		if err != nil {
			t.Fatal(err)
		}
		d.Jobs = api.AlertJobs(gate)
	})
	for _, m := range []string{"web", "db"} {
		if err := e.Store.PutMachine(store.Machine{Name: m, Address: "127.0.0.1:1", User: "deploy"}); err != nil {
			t.Fatal(err)
		}
	}
	link, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.Join(link, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	alice := sshgate.Actor{Name: "alice", Via: "console", Key: "user:alice"}
	if _, err := gate.SaveSchedule(t.Context(), alice, store.JobSchedule{Name: "Restart", Command: "true", Machines: []string{"web", "db"}, Enabled: true}, 0); err != nil {
		t.Fatal(err)
	}
	agent := func(name, preset string) string {
		t.Helper()
		if _, err := e.Store.CreateAgent(store.Agent{Name: name, Owner: "alice", Preset: preset, MachineAccess: store.MachineAccess{Access: store.AccessNamed, Machines: []string{"web"}}}); err != nil {
			t.Fatal(err)
		}
		secret, _, err := e.Store.CreateAgentToken(name, time.Hour, "alice")
		if err != nil {
			t.Fatal(err)
		}
		return secret
	}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{Gate: gate}, &api.Auth{Store: e.Store}, slog.Default()))
	t.Cleanup(srv.Close)
	cs := connect(t, srv.URL, agent("codex", "operator"))

	if res, text := call(t, cs, "run_job", nil); res.IsError || !strings.Contains(text, `"name":"Restart"`) || !strings.Contains(text, `"command":"true"`) {
		t.Errorf("its owner's jobs: %s", text)
	}
	if res, text := call(t, cs, "run_job", map[string]any{"job": "Else"}); !res.IsError || !strings.Contains(text, "schedule.not_found") {
		t.Errorf("no such job: %s", text)
	}
	if res, text := call(t, cs, "run_job", map[string]any{"job": "Restart", "machines": []string{"db"}}); !res.IsError || !strings.Contains(text, "may not reach") {
		t.Errorf("on a machine only its owner may use: %s", text)
	}
	res, text := call(t, cs, "run_job", map[string]any{"job": "Restart", "alert_id": testutil.GroupID(), "wait": 20, "run": "x/1", "reason": "disk full"})
	if res.IsError || !strings.Contains(text, `"state":"done"`) || !strings.Contains(text, `"machine":"web"`) || strings.Contains(text, `"machine":"db","state":"ok"`) {
		t.Fatalf("for an alert: %s", text)
	}
	g, _ := e.Store.Group(testutil.GroupID())
	if len(g.Agents) != 1 || g.Agents[0].By != "alice / codex" || g.Agents[0].JobName != "Restart" {
		t.Errorf("on the alert: %+v", g.Agents)
	}
	if as := e.Store.AuditLog(5); !slices.ContainsFunc(as, func(a store.AuditEntry) bool {
		return a.Action == "job_start" && a.Run == "x/1" && a.Reason == "disk full"
	}) {
		t.Errorf("on record: %+v", as)
	}

	reader := connect(t, srv.URL, agent("viewer", "readonly"))
	if res, text := call(t, reader, "run_job", map[string]any{"job": "Restart"}); !res.IsError {
		t.Errorf("an agent that may not run commands: %s", text)
	}
}
