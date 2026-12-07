package mcpserver

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/sqlwire/wiretest"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestMachineTools: list_machines filters and shows what the caller may do; run_command on several
// machines, or in the background, answers with a job that get_job follows; save_machine changes a
// machine.
func TestMachineTools(t *testing.T) {
	e := testutil.New(t)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: lockSigner(t), CA: lockSigner(t), Dir: filepath.Join(t.TempDir(), "rec"),
		Lang: i18n.EN, Bot: e.Bot, Log: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []store.Machine{
		{Name: "web-1", Address: "127.0.0.1:1", User: "deploy", Labels: map[string]string{"env": "prod"}},
		{Name: "web-2", Address: "127.0.0.1:2", User: "deploy"},
	} {
		if err := e.Store.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{Gate: gate}, &api.Auth{Store: e.Store}, slog.Default()))
	t.Cleanup(srv.Close)
	op := connect(t, srv.URL, e.Token(t, "op", "status:read", "sessions:read", "machines:ssh", "machines:write"))

	res, text := call(t, op, "list_machines", map[string]any{"label": "env=prod"})
	if res.IsError || !strings.Contains(text, `"web-1"`) || strings.Contains(text, `"web-2"`) || !strings.Contains(text, `"access":[{"account":"deploy"}]`) {
		t.Errorf("list_machines: %s", text)
	}
	gate.CheckConnectivity(t.Context()) // neither has a host key pinned
	if res, text = call(t, op, "list_machines", map[string]any{"connectivity": "failed"}); res.IsError || !strings.Contains(text, `"status":"host_key_unavailable"`) || !strings.Contains(text, `"web-2"`) {
		t.Errorf("list_machines by connectivity: %s", text)
	}
	if res, text = call(t, op, "list_machines", map[string]any{"connectivity": "ok"}); res.IsError || strings.Contains(text, `"web-1"`) {
		t.Errorf("list_machines of the machines ready: %s", text)
	}
	if res, text = call(t, op, "list_machines", map[string]any{"connectivity": "account_failed"}); res.IsError || !strings.Contains(text, `"web-1"`) || !strings.Contains(text, `"web-2"`) {
		t.Errorf("list_machines by an account failing: %s", text)
	}
	if res, text = call(t, op, "list_machines", map[string]any{"connectivity": "sometimes"}); !res.IsError || !strings.Contains(text, "bad_input") {
		t.Errorf("list_machines by a connectivity that is none: %s", text)
	}
	if res, text = call(t, op, "list_machines", map[string]any{"ansible": true}); !res.IsError || !strings.Contains(text, "ssh.no_public_address") {
		t.Errorf("an inventory without the channel's public address: %s", text)
	}
	gate.UpdateSettings("ssh.example.com:17002", nil, time.Hour, i18n.EN, nil)
	res, text = call(t, op, "list_machines", map[string]any{"ansible": true, "account": "deploy", "label": "env=prod"})
	if res.IsError || !strings.Contains(text, `"ansible_inventory":"`) || !strings.Contains(text, `ansible_user: deploy@web-1`) || strings.Contains(text, "deploy@web-2") {
		t.Errorf("list_machines with an Ansible inventory: %s", text)
	}

	res, text = call(t, op, "run_command", map[string]any{"machines": []string{"web-1", "web-2"}, "command": "uptime"})
	if res.IsError || !strings.Contains(text, `"job":"`) || !strings.Contains(text, `"state":"done"`) || strings.Count(text, `"code":"machine.unreachable"`) < 2 {
		t.Errorf("run_command on two machines: %s", text)
	}
	res, text = call(t, op, "run_command", map[string]any{"machine": "web-1", "command": "uptime", "background": true})
	if res.IsError || !strings.Contains(text, `"job":"`) {
		t.Fatalf("run_command in the background: %s", text)
	}
	id := text[strings.Index(text, `"job":"`)+7:]
	id = id[:strings.IndexByte(id, '"')]
	deadline := time.Now().Add(10 * time.Second)
	for {
		res, text = call(t, op, "get_job", map[string]any{"id": id, "wait": 5})
		if res.IsError || strings.Contains(text, `"state":"done"`) || time.Now().After(deadline) {
			break
		}
	}
	if res.IsError || !strings.Contains(text, `"state":"done"`) {
		t.Errorf("get_job: %s", text)
	}

	res, text = call(t, op, "save_machine", map[string]any{"name": "web-1", "labels": map[string]string{"env": "staging"}, "note": "the first"})
	if res.IsError || !strings.Contains(text, `"env":"staging"`) || !strings.Contains(text, "the first") {
		t.Errorf("save_machine: %s", text)
	}
	if m, _ := e.Store.Machine("web-1"); m.Labels["env"] != "staging" {
		t.Errorf("the machine: %+v", m)
	}

	// several machines at once
	res, text = call(t, op, "save_machine", map[string]any{"machines": []string{"web-1", "web-2"}, "set_labels": map[string]string{"team": "ops"}})
	if res.IsError || !strings.Contains(text, `"machine":"web-1","ok":true`) || !strings.Contains(text, `"machine":"web-2","ok":true`) {
		t.Errorf("save_machine on two machines: %s", text)
	}
	if m, _ := e.Store.Machine("web-2"); m.Labels["team"] != "ops" {
		t.Errorf("web-2: %+v", m)
	}
	if res, text = call(t, op, "save_machine", map[string]any{"machines": []string{"web-1"}}); !res.IsError || !strings.Contains(text, "bad_input") {
		t.Errorf("save_machine with machines and no change: %s", text)
	}
	// a note for both; an account template's account, which only a person gives, refused machine by machine
	if res, text = call(t, op, "save_machine", map[string]any{"machines": []string{"web-1", "web-2"}, "note": "batch"}); res.IsError || strings.Contains(text, `"ok":false`) {
		t.Errorf("save_machine with a note: %s", text)
	}
	if m, _ := e.Store.Machine("web-2"); m.Note != "batch" {
		t.Errorf("web-2's note: %q", m.Note)
	}
	if res, text = call(t, op, "save_machine", map[string]any{"machines": []string{"web-1"}, "template": "ghost"}); !res.IsError || !strings.Contains(text, "account_template.not_found") {
		t.Errorf("save_machine with a template that is none: %s", text)
	}
	if _, err := e.Store.SaveAccountTemplate(store.AccountTemplate{Name: "ops"}, true, "ada", "cli"); err != nil {
		t.Fatal(err)
	}
	if res, text = call(t, op, "save_machine", map[string]any{"machines": []string{"web-1"}, "template": "ops"}); res.IsError || !strings.Contains(text, `"code":"machine.forbidden"`) {
		t.Errorf("save_machine with a template, by a token: %s", text)
	}
	if res, text = call(t, op, "save_machine", map[string]any{}); !res.IsError || !strings.Contains(text, "bad_input") {
		t.Errorf("save_machine without a machine: %s", text)
	}
	res, text = call(t, op, "remove_machine", map[string]any{"names": []string{"web-1", "web-2", "gone"}})
	if res.IsError || !strings.Contains(text, `"ok":false`) || !strings.Contains(text, `"code":"machine.not_found"`) || !strings.Contains(text, `"machine":"web-2","ok":true`) {
		t.Errorf("remove_machine on several machines: %s", text)
	}
	if _, ok := e.Store.Machine("web-2"); ok {
		t.Error("web-2 was not removed")
	}

	// the users on a machine, read as run_command reads (sshgate's TestMachineUsers): none on a Telnet device
	if err := e.Store.PutMachine(store.Machine{Name: "switch-1", Address: "127.0.0.1:23", User: "admin", Protocol: store.ProtocolTelnet}); err != nil {
		t.Fatal(err)
	}
	if res, text = call(t, op, "list_machines", map[string]any{"users": "switch-1"}); !res.IsError || !strings.Contains(text, "machine.telnet") {
		t.Errorf("list_machines with the users of a Telnet device: %s", text)
	}
}

// TestDatabaseTools: list_machines lists the databases Beacon keeps the logins of that the caller may
// use, and run_command with one runs a statement there, saying why when it cannot.
func TestDatabaseTools(t *testing.T) {
	e := testutil.New(t)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: lockSigner(t), CA: lockSigner(t), Dir: filepath.Join(t.TempDir(), "rec"),
		Lang: i18n.EN, Bot: e.Bot, Log: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Store.AddDatabase(store.Database{Name: "orders", Engine: store.DatabasePostgres, Address: "db.example.com:5432",
		Accounts: []store.DatabaseAccount{{Name: "ro"}}}, false, "alice", "cli", nil); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{Gate: gate}, &api.Auth{Store: e.Store}, slog.Default()))
	t.Cleanup(srv.Close)
	op := connect(t, srv.URL, e.Token(t, "op", "status:read", "sessions:read", "machines:ssh"))
	if _, text := call(t, op, "list_machines", map[string]any{}); strings.Contains(text, `"orders"`) {
		t.Errorf("a database no rule gives is listed: %s", text)
	}
	if _, _, err := e.Store.SaveAccessRule(store.AccessRule{Name: "op: orders", Subjects: []store.Subject{{Kind: store.SubjectToken, Name: "op"}},
		Databases: store.MachineSelector{Names: []string{"orders"}}}, 0, "alice", "cli", nil); err != nil {
		t.Fatal(err)
	}
	if res, text := call(t, op, "list_machines", map[string]any{}); res.IsError || !strings.Contains(text, `"databases":[`) || !strings.Contains(text, `"name":"orders"`) || !strings.Contains(text, `"use":true`) {
		t.Errorf("list_machines: %s", text)
	}
	if res, text := call(t, op, "run_command", map[string]any{"database": "orders", "machine": "web-1", "command": "SELECT 1"}); !res.IsError || !strings.Contains(text, "bad_input") {
		t.Errorf("a database and a machine: %s", text)
	}
	if res, text := call(t, op, "run_command", map[string]any{"database": "orders", "command": "SELECT 1"}); !res.IsError || !strings.Contains(text, "database.no_login") {
		t.Errorf("no login kept: %s", text)
	}
	if res, text := call(t, op, "run_command", map[string]any{"database": "nope", "command": "SELECT 1"}); !res.IsError || !strings.Contains(text, "database.not_found") {
		t.Errorf("no such database: %s", text)
	}

	// a MongoDB or Redis reply is JSON of any type, each let through by the tool's output schema
	loginKey, err := secrets.DeriveAEAD(bytes.Repeat([]byte{7}, 32), "beacon/machine-logins/v1")
	if err != nil {
		t.Fatal(err)
	}
	e.Store.SetMachineLoginKey(loginKey)
	redis := wiretest.Redis(t, "cache_rw", "r3dis-Pa55", nil)
	mongo := wiretest.Mongo(t, "docs_ro", "m0ngo-Pa55", nil)
	for _, d := range []struct{ name, engine, addr, user, password string }{
		{"cache", store.DatabaseRedis, redis.Addr, "cache_rw", "r3dis-Pa55"},
		{"docs", store.DatabaseMongoDB, mongo.Addr, "docs_ro", "m0ngo-Pa55"},
	} {
		if _, _, err := e.Store.AddDatabase(store.Database{Name: d.name, Engine: d.engine, Address: d.addr, Local: true,
			Accounts: []store.DatabaseAccount{{Name: "app"}}}, false, "alice", "cli", nil); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Store.PutDatabaseLogin(d.name, "app", store.DatabaseLoginChange{User: &d.user, Password: &d.password}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := e.Store.SaveAccessRule(store.AccessRule{Name: "op: cache and docs", Subjects: []store.Subject{{Kind: store.SubjectToken, Name: "op"}},
		Databases: store.MachineSelector{Names: []string{"cache", "docs"}}}, 0, "alice", "cli", nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ database, command, reply string }{
		{"cache", "SET k v", `"reply":"OK"`},
		{"cache", "INCR n", `"reply":1`},
		{"cache", "GET nothing", `"reply_type":"nil"`},
		{"cache", "RPUSH l a b", `"reply":2`},
		{"cache", "LRANGE l 0 -1", `"reply":["a","b"]`},
		{"docs", `{"find": "orders", "filter": {"state": "open"}}`, `"reply":{"cursor":{`},
	} {
		res, text := call(t, op, "run_command", map[string]any{"database": c.database, "command": c.command})
		if res.IsError || !strings.Contains(text, c.reply) {
			t.Errorf("%s on %s: %s", c.command, c.database, text)
		}
	}
}
