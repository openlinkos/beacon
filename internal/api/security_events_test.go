package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/secevents"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

// The security events are listed for the machines the caller may use, as command records are: who covers one
// machine reads that machine's, and what was left out of it; an auditor reads every machine's.
func TestSecurityEventsList(t *testing.T) {
	t.Parallel()
	st, _ := quick.Store(t)
	e := testutil.NewWith(t, func(d *bridge.Deps) { d.Store = st })
	e.Store = st
	for _, name := range []string{"web-1", "web-2"} {
		if err := st.PutMachine(store.Machine{Name: name, Address: "192.0.2.10:22", User: "root", Added: time.Now().Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	sec := secevents.New(secevents.Deps{Store: st})
	send := func(machine string, evs ...targets.Event) {
		t.Helper()
		if err := sec.Receive(machine, evs); err != nil {
			t.Fatal(err)
		}
	}
	send("web-1", targets.Event{Kind: "login", Result: "accepted", User: "root", Source: "192.0.2.50", Method: "publickey", Service: "sshd"},
		targets.Event{Kind: "process", Exe: "/usr/bin/mysql", Comm: "mysql", Cmdline: "mysql -uroot -pTopSecret1"}, targets.Event{Kind: "rootkit"})
	send("web-2", targets.Event{Kind: "file", Change: "modified", Path: "/etc/passwd"}, targets.Event{Kind: "rootkit"})
	send("unknown-host", targets.Event{Kind: "file", Change: "modified", Path: "/etc/shadow"})
	again := targets.Event{ID: "boot1-7", At: time.Now(), Kind: "port", Change: "opened", Initial: true, Protocol: "tcp", Address: "0.0.0.0", Port: 443, Process: "nginx"}
	send("web-2", again)
	send("web-2", again)

	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: st}, Log: slog.Default(), Security: sec}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}

	every := e.Token(t, "auditor", "sessions:read", store.AuditScope)
	all := e.Token(t, "operator", "sessions:read")
	one := e.Token(t, "web-1-only", "machines:ssh")
	if _, err := st.UpdateToken("web-1-only", func(tok *store.Token) error { tok.MachineAccess = store.NamedAccess("web-1"); return nil }); err != nil {
		t.Fatal(err)
	}
	none := e.Token(t, "reader", "status:read")

	list := func(token, query string) (events []map[string]any, total int, out map[string]any) {
		t.Helper()
		code, out := c.do("GET", "/api/v1/security-events"+query, token, "")
		if code != http.StatusOK {
			t.Fatalf("GET %s: %d %v", query, code, out)
		}
		for _, v := range out["events"].([]any) {
			events = append(events, v.(map[string]any))
		}
		return events, int(out["total"].(float64)), out
	}
	machines := func(events []map[string]any) map[string]int {
		n := map[string]int{}
		for _, v := range events {
			n[v["machine"].(string)]++
		}
		return n
	}

	if code, out := c.do("GET", "/api/v1/security-events", none, ""); code != http.StatusForbidden || out["code"] != "auth.scope" {
		t.Errorf("without the scope: %d %v", code, out)
	}
	events, total, out := list(every, "")
	if n := machines(events); total != 5 || n["web-1"] != 2 || n["web-2"] != 2 || n["unknown-host"] != 1 {
		t.Errorf("an auditor reads %d events: %v", total, n)
	}
	if twice := out["duplicates"].([]any); len(twice) != 1 || twice[0].(map[string]any)["machine"] != "web-2" || twice[0].(map[string]any)["count"] != float64(1) {
		t.Errorf("duplicates = %v", twice)
	}
	if ports, _, _ := list(every, "?kind=port"); len(ports) != 1 || ports[0]["id"] != "boot1-7" || ports[0]["initial"] != true {
		t.Errorf("the initial port: %v", ports)
	}
	if fields := out["untrusted"].(map[string]any)["fields"].([]any); len(fields) != len(secevents.UntrustedFields) || len(out["dropped"].([]any)) != 2 {
		t.Errorf("untrusted = %v, dropped = %v", fields, out["dropped"])
	}
	events, total, _ = list(all, "")
	if n := machines(events); total != 4 || n["web-1"] != 2 || n["web-2"] != 2 {
		t.Errorf("who covers every machine reads %d events: %v", total, n)
	}
	events, total, out = list(one, "")
	if n := machines(events); total != 2 || n["web-1"] != 2 {
		t.Fatalf("who covers web-1 reads %d events: %v", total, n)
	}
	if dropped := out["dropped"].([]any); len(dropped) != 1 || dropped[0].(map[string]any)["machine"] != "web-1" || dropped[0].(map[string]any)["why"] != "invalid" {
		t.Errorf("who covers web-1 is shown what was left out of %v", dropped)
	}
	if twice := out["duplicates"].([]any); len(twice) != 0 {
		t.Errorf("who covers web-1 is shown what another machine sent twice: %v", twice)
	}
	for _, query := range []string{"?machine=web-2", "?q=passwd", "?kind=file", "?alert=WatchedFileChanged"} {
		if events, total, out := list(one, query); total != 0 || len(events) != 0 || query == "?machine=web-2" && len(out["dropped"].([]any)) != 0 {
			t.Errorf("who covers web-1 reads another machine's with %s: %v", query, events)
		}
	}

	// the filters, and what the events say
	events, total, _ = list(one, "?kind=login")
	if total != 1 || events[0]["source"] != "192.0.2.50" || events[0]["user"] != "root" || events[0]["result"] != "accepted" {
		t.Fatalf("logins: %v", events)
	}
	if alert, _ := events[0]["alert"].(map[string]any); alert["name"] != "UnexpectedLogin" || alert["severity"] != "critical" {
		t.Errorf("the alert it joined: %v", events[0]["alert"])
	}
	if events, _, _ = list(one, "?q=mysql"); len(events) != 1 || events[0]["cmdline"] != "mysql -uroot -p[secret]" {
		t.Errorf("a command line: %v", events)
	}
	if _, total, _ = list(one, "?alert=UnexpectedLogin&limit=1&offset=0"); total != 1 {
		t.Errorf("by alert: %d", total)
	}
	if _, total, _ = list(one, "?from="+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)); total != 0 {
		t.Errorf("from an hour ahead: %d", total)
	}
	for _, query := range []string{"?kind=network", "?alert=Nothing", "?limit=0", "?limit=1001", "?offset=-1", "?from=yesterday"} {
		if code, out := c.do("GET", "/api/v1/security-events"+query, one, ""); code != http.StatusBadRequest || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", query, code, out)
		}
	}
}
