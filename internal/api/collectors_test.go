package api

import (
	"context"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/collectors"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// noBinaries stands where beacon-probe would come from: the machines of these tests are not reached.
type noBinaries struct{}

func (noBinaries) Get(context.Context, string) (*sshgate.CollectorBinary, error) {
	return nil, sshgate.ErrCollectorBinary
}

func TestCollectionConfiguration(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	op := e.Token(t, "op", "status:read", "machines:ssh", "machines:write")
	reader := e.Token(t, "reader", "status:read")
	g, err := e.Store.SaveMachineGroup(store.MachineGroup{Name: "edge"}, "alice", "test")
	if err != nil {
		t.Fatal(err)
	}
	web, _ := e.Store.Machine("web")
	web.Groups = []string{g.ID}
	if err := e.Store.PutMachine(web); err != nil {
		t.Fatal(err)
	}
	every := func(out map[string]any, part string) any {
		t.Helper()
		switch part {
		case "override":
			o, _ := out["override"].(map[string]any)
			if o == nil {
				return nil
			}
			return o["interval_seconds"]
		case "from":
			f, _ := out["in_force"].(map[string]any)
			return f["scope"]
		}
		f, _ := out["in_force"].(map[string]any)
		co, _ := f["collection"].(map[string]any)
		return co["interval_seconds"]
	}

	// the built-in default, for whoever reads machines
	code, out := c.do("GET", "/api/v1/collection", reader, "")
	if code != 200 || out["scope"] != "default" || every(out, "override") != 15.0 || every(out, "") != 15.0 {
		t.Fatalf("the default: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/machines/web/collection", reader, ""); code != 200 || out["override"] != nil || every(out, "") != 15.0 || every(out, "from") != "default" {
		t.Errorf("a machine without its own: %d %v", code, out)
	}
	if code, out := c.do("PUT", "/api/v1/collection", reader, `{"interval_seconds":30}`); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("a reader setting it: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/machines/web/collection", reader, ""); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("a reader removing one: %d %v", code, out)
	}

	// default, group, machine: the narrowest wins
	if code, out := c.do("PUT", "/api/v1/collection", op, `{"interval_seconds":30,"plugins":{"systemd":true}}`); code != 200 || every(out, "override") != 30.0 {
		t.Fatalf("setting the default: %d %v", code, out)
	}
	if code, out := c.do("PUT", "/api/v1/machine-groups/"+g.ID+"/collection", op, `{"interval_seconds":10,"processes":[{"name":"nginx","comm":"nginx"}]}`); code != 200 || every(out, "") != 10.0 {
		t.Fatalf("setting a group's: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/machines/web/collection", op, ""); code != 200 || every(out, "") != 10.0 || every(out, "from") != "group" || out["override"] != nil {
		t.Errorf("a machine in the group: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/machines/db/collection", op, ""); code != 200 || every(out, "") != 30.0 || every(out, "from") != "default" {
		t.Errorf("a machine outside it: %d %v", code, out)
	}
	if code, out := c.do("PUT", "/api/v1/machines/web/collection", op, `{"interval_seconds":5,"security":{"logins":true,"files":["/etc/passwd"]}}`); code != 200 ||
		every(out, "override") != 5.0 || every(out, "from") != "machine" {
		t.Fatalf("setting a machine's: %d %v", code, out)
	}
	// the machine shows its interval with its collector
	_, list := c.do("GET", "/api/v1/machines", op, "")
	for _, m := range list["machines"].([]any) {
		m := m.(map[string]any)
		col, _ := m["collector"].(map[string]any)
		want := map[string]float64{"web": 5, "db": 30}[m["name"].(string)]
		if col == nil || col["state"] != "none" || col["interval_seconds"] != want || col["cpu"] != nil || col["last_seen"] != nil {
			t.Errorf("%s's collector in the list: %v", m["name"], col)
		}
	}

	// what is not a configuration is refused, and what is not there is not found
	for body, why := range map[string]string{
		`{"interval_seconds":4}`:                                          "an interval under 5 s",
		`{"interval_seconds":301}`:                                        "an interval over 300 s",
		`{"interval_seconds":15,"plugins":{"gpu":true}}`:                  "an unknown plugin",
		`{"interval_seconds":15,"processes":[{"name":"a b","comm":"x"}]}`: "a process name with a space",
		`{"interval_seconds":15,"security":{"files":["etc/passwd"]}}`:     "a relative path",
		`{"interval_seconds":15,"every":5}`:                               "an unknown field",
	} {
		if code, out := c.do("PUT", "/api/v1/machines/web/collection", op, body); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", why, code, out)
		}
	}
	if code, out := c.do("PUT", "/api/v1/machines/nobody/collection", op, `{"interval_seconds":15}`); code != 404 || out["code"] != "machine.not_found" {
		t.Errorf("a machine that is not there: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/machine-groups/nogroup/collection", op, ""); code != 404 {
		t.Errorf("a group that is not there: %d %v", code, out)
	}

	// history, and the way back
	code, out = c.do("GET", "/api/v1/machines/web/collection/history", reader, "")
	changes, _ := out["changes"].([]any)
	if code != 200 || len(changes) != 1 || changes[0].(map[string]any)["actor"] != "op" || changes[0].(map[string]any)["before"] != nil {
		t.Fatalf("the machine's history: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/machines/web/collection", op, ""); code != 200 || out["override"] != nil || every(out, "") != 10.0 {
		t.Errorf("removing the machine's: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/collection", op, ""); code != 200 || every(out, "override") != 15.0 {
		t.Errorf("resetting the default: %d %v", code, out)
	}
	if _, out := c.do("GET", "/api/v1/collection/history?limit=1", op, ""); len(out["changes"].([]any)) != 1 {
		t.Errorf("the default's history, one: %v", out)
	}
	for _, action := range []string{"collection_set", "collection_remove"} {
		if entries, _, _ := e.Store.AuditQuery(store.AuditFilter{Action: action, Limit: 10}); len(entries) == 0 || entries[0].Actor != "op" {
			t.Errorf("audit %s: %+v", action, entries)
		}
	}

	// what is collected is no part of who reaches a machine: a critical machine's is set as any other's, which
	// the default and its groups set anyway
	if code, out := c.do("PUT", "/api/v1/machines/db/collection", op, `{"interval_seconds":15}`); code != 200 || every(out, "from") != "machine" {
		t.Errorf("a critical machine's: %d %v", code, out)
	}
	// a token that reaches only some machines sets none
	if _, err := e.Store.UpdateToken("op", func(tk *store.Token) error {
		tk.MachineAccess = store.MachineAccess{Machines: []string{"web"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if code, out := c.do("PUT", "/api/v1/machines/web/collection", op, `{"interval_seconds":15}`); code != 403 || out["code"] != "machine.forbidden" {
		t.Errorf("a token that reaches one machine: %d %v", code, out)
	}
}

func TestCollectorRoutes(t *testing.T) {
	t.Parallel()
	e, c, gate := bastionSetup(t)
	op := e.Token(t, "op", "status:read", "machines:ssh", "machines:write")
	shell := e.Token(t, "shell", "status:read", "machines:ssh")

	// no address for machines: nothing starts
	gate.SetCollectors(sshgate.CollectorDeps{PublicURL: func() string { return "" }, Binaries: noBinaries{},
		Said: func(string) (collectors.Said, bool) { return collectors.Said{}, false }})
	if code, out := c.do("POST", "/api/v1/machines/web/collector", op, ""); code != 409 || out["code"] != "collector.no_address" {
		t.Fatalf("without Beacon's address: %d %v", code, out)
	}
	gate.SetCollectors(sshgate.CollectorDeps{PublicURL: func() string { return "https://beacon.example.com" }, Binaries: noBinaries{},
		Said: func(string) (collectors.Said, bool) { return collectors.Said{}, false }})

	if code, out := c.do("POST", "/api/v1/machines/web/collector", shell, ""); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("without machines:write: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/machines/nobody/collector", op, ""); code != 404 || out["code"] != "machine.not_found" {
		t.Errorf("a machine that is not there: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/machines/collectors", op, `{"action":"upgrade","machines":["web"]}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("an unknown action: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/machines/web/collector?forget=perhaps", op, ""); code != 400 || out["code"] != "bad_input" {
		t.Errorf("forget that is no boolean: %d %v", code, out)
	}

	// a job of its own, answered as it starts; the machine here is not reached, and says so as its outcome
	code, job := c.do("POST", "/api/v1/machines/web/collector?account=deploy", op, "")
	col, _ := job["collector"].(map[string]any)
	if code != 202 || job["id"] == nil || col == nil || col["action"] != "install" || col["gateway"] != "https://beacon.example.com" {
		t.Fatalf("the job as it starts: %d %v", code, job)
	}
	wait := func(id string) map[string]any {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if _, j := c.do("GET", "/api/v1/jobs/"+id, op, ""); j["state"] != "running" {
				return j
			}
		}
		t.Fatalf("job %s did not end", id)
		return nil
	}
	done := wait(job["id"].(string))
	results, _ := done["results"].([]any)
	if done["state"] != "done" || len(results) != 1 {
		t.Fatalf("the job: %v", done)
	}
	if r := results[0].(map[string]any); r["machine"] != "web" || r["state"] == "ok" || r["code"] != "machine.unreachable" {
		t.Errorf("web's outcome: %v", r)
	}
	if _, ok := e.Store.MachineCollector("web"); ok {
		t.Error("a machine that was not reached has a collector on record")
	}
	for _, tk := range e.Store.Tokens() {
		if tk.Has("host:write") {
			t.Errorf("a token was made for a machine that was not reached: %s", tk.Name)
		}
	}

	// several machines, and a removal that leaves the machines alone
	code, job = c.do("POST", "/api/v1/machines/collectors", op, `{"action":"install","machines":["web","db"]}`)
	if code != 202 {
		t.Fatalf("several machines: %d %v", code, job)
	}
	if done := wait(job["id"].(string)); len(done["results"].([]any)) != 2 {
		t.Errorf("the job of two machines: %v", done)
	}
	if err := e.Store.UpdateMachineCollector("web", func(mc *store.MachineCollector) bool {
		mc.Installed, mc.Token, mc.Version = time.Now().UTC(), "host-web", "0.3.0"
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Store.CreateSubjectToken("host-web", "web", []string{"host:write"}, time.Hour, "test"); err != nil {
		t.Fatal(err)
	}
	collector := func() map[string]any {
		t.Helper()
		_, d := c.do("GET", "/api/v1/machines/web", op, "")
		m, _ := d["machine"].(map[string]any)
		col, _ := m["collector"].(map[string]any)
		if col == nil {
			t.Fatalf("web has no collector in its view: %v", d)
		}
		return col
	}
	if col := collector(); col["state"] != "installing" || col["version"] != "0.3.0" || col["installed"] == nil {
		t.Errorf("web's collector, just installed: %v", col)
	}
	code, job = c.do("DELETE", "/api/v1/machines/web/collector?forget=true", op, "")
	if code != 202 {
		t.Fatalf("forgetting: %d %v", code, job)
	}
	done = wait(job["id"].(string))
	if r := done["results"].([]any)[0].(map[string]any); r["state"] != "ok" {
		t.Errorf("forgetting web's collector: %v", r)
	}
	if _, ok := e.Store.TokenNamed("host-web"); ok {
		t.Error("the token outlived the collector")
	}
	if col := collector(); col["state"] != "none" {
		t.Errorf("web's collector after it was forgotten: %v", col)
	}
}
