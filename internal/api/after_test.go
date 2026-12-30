package api

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestAfterOnTheLogs: the operation log, the command records, the file transfers, the sessions and the sign-in
// log read with after give what was recorded since, oldest first, and where to go on from; whoever polls so
// misses nothing, a command that ran long included.
func TestAfterOnTheLogs(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	token := e.Token(t, "poller", "status:read", "sessions:read", "machines:ssh", store.AuditScope)
	start := time.Now().Add(-time.Second).UTC().Format("2006-01-02T15:04:05Z")
	written := 0
	write := func(i int) {
		t.Helper()
		written++
		if err := e.Store.Audit(store.AuditEntry{Actor: "bob", Via: "console", Action: "poll_test", Target: fmt.Sprint("n", i)}); err != nil {
			t.Fatal(err)
		}
		at := time.Now().UTC().Add(-time.Duration(i) * time.Hour)
		if err := e.Store.RecordCommand(store.CommandRecord{Time: at, Actor: "bob", Via: "ssh", Machine: "web", Command: fmt.Sprint("n", i)}); err != nil {
			t.Fatal(err)
		}
		if err := e.Store.RecordTransfer(store.TransferRecord{Time: at, Actor: "bob", Via: "ssh", Machine: "web", Operation: "upload", Path: fmt.Sprint("n", i), Result: "ok"}); err != nil {
			t.Fatal(err)
		}
		if err := e.Store.RecordSignIn(store.SignIn{Username: "bob", Kind: store.SignInConsole, Method: store.MethodPassword, Result: store.SignInSuccess, Detail: fmt.Sprint("n", i)}); err != nil {
			t.Fatal(err)
		}
		s := store.SessionRecord{ID: fmt.Sprintf("%s-abcdef-%d", at.Format("20060102-150405"), written), Agent: "bob", Via: "ssh", Machine: "web", Kind: "shell", Command: fmt.Sprint("n", i), Started: at}
		for range 2 { // as it starts, and as it ends
			if err := e.Store.PutSession(s); err != nil {
				t.Fatal(err)
			}
			s.Ended = time.Now()
		}
	}
	for _, r := range []struct{ path, list, field, narrow string }{
		{"/api/v1/audit", "entries", "target", "&action=poll_test"}, {"/api/v1/commands", "commands", "command", "&machine=web"},
		{"/api/v1/file-transfers", "transfers", "path", "&machine=web"}, {"/api/v1/sessions", "sessions", "command", "&machine=web"},
		{"/api/v1/sign-ins", "sign_ins", "detail", "&username=bob"},
	} {
		after := start
		poll := func() (got []string) {
			t.Helper()
			for range 100 {
				code, out := c.do("GET", r.path+"?limit=2"+r.narrow+"&after="+after, token, "")
				if code != 200 {
					t.Fatalf("%s: %d %v", r.path, code, out)
				}
				for _, x := range out[r.list].([]any) {
					got = append(got, x.(map[string]any)[r.field].(string))
				}
				after = fmt.Sprint(uint64(out["resume"].(float64)))
				if out["more"] != true {
					return got
				}
			}
			t.Fatal("there is always more")
			return nil
		}
		poll()
		for i := range 5 {
			write(i)
		}
		if got := poll(); !slices.Equal(got, []string{"n0", "n1", "n2", "n3", "n4"}) {
			t.Errorf("%s: %q", r.path, got)
		}
		if got := poll(); len(got) != 0 {
			t.Errorf("%s, nothing new: %q", r.path, got)
		}
		write(5)
		if got := poll(); !slices.Equal(got, []string{"n5"}) {
			t.Errorf("%s, one more: %q", r.path, got)
		}
		for _, bad := range []string{"yesterday", "-1", "999999", after + "&offset=1"} {
			if code, out := c.do("GET", r.path+"?after="+bad, token, ""); code != 400 || out["code"] != "bad_input" {
				t.Errorf("%s?after=%s: %d %v", r.path, bad, code, out)
			}
		}
		if code, out := c.do("GET", r.path+"?format=csv&after="+start, token, ""); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: a CSV after a place: %d %v", r.path, code, out)
		}
	}
	if code, out := c.do("POST", "/api/v1/timeline/export", token, `{"after": "`+start+`"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("an export after a place: %d %v", code, out)
	}
}

// TestAfterOnTheSessions: a session comes once after a place, as it was recorded when it started, so after goes
// without a state to wait for; whoever reads the sessions of one machine is told of no other, and goes on all
// the same.
func TestAfterOnTheSessions(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	reader := limited(t, e.Store, "reader", store.NamedAccess("db"), "status:read", "sessions:read")
	at := time.Now().UTC()
	for i, machine := range []string{"db", "web", "db", "web", "web"} {
		m, _ := e.Store.Machine(machine)
		if err := e.Store.PutSession(store.SessionRecord{ID: fmt.Sprintf("%s-abcdef-%d", at.Format("20060102-150405"), i), Agent: "bob", Via: "ssh", Machine: machine,
			MachineRegistration: m.Registration(), Kind: "shell", Command: fmt.Sprint("n", i), Started: at}); err != nil {
			t.Fatal(err)
		}
	}
	first := "/api/v1/sessions?limit=1&after=" + at.Add(-time.Minute).Format(time.RFC3339)
	code, out := c.do("GET", first, reader, "")
	if code != 200 || out["more"] != true || out["resume"] != 1.0 || out["next"] != "" || out["total"] != nil {
		t.Fatalf("the first: %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/sessions?limit=1&after=1", reader, "")
	if ss, _ := out["sessions"].([]any); code != 200 || len(ss) != 1 || ss[0].(map[string]any)["command"] != "n2" || out["more"] != nil || out["resume"] != 5.0 {
		t.Errorf("the next, and nothing of web: %d %v", code, out)
	}
	for _, bad := range []string{"state=live", "state=ended", "before=" + at.Format("20060102-150405") + "-abcdef-1", "offset=0"} {
		if code, out := c.do("GET", first+"&"+bad, reader, ""); code != 400 || out["code"] != "bad_input" {
			t.Errorf("after with %s: %d %v", bad, code, out)
		}
	}
}

// TestAfterOnTheSignIns: whoever may not read the sign-in log learns nothing of it with after either.
func TestAfterOnTheSignIns(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	none := e.Token(t, "none", "status:read")
	for _, after := range []string{"0", "999999", "yesterday", time.Now().UTC().Format(time.RFC3339)} {
		if code, out := c.do("GET", "/api/v1/sign-ins?after="+after, none, ""); code != 403 || out["code"] != "auth.scope" {
			t.Errorf("after=%s: %d %v", after, code, out)
		}
	}
	auditor := e.Token(t, "auditor", store.AuditScope)
	if code, out := c.do("GET", "/api/v1/sign-ins?after=0", auditor, ""); code != 200 || out["resume"] != 0.0 || out["more"] != nil || len(out["sign_ins"].([]any)) != 0 {
		t.Errorf("a log with nothing in it: %d %v", code, out)
	}
}
