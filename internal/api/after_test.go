package api

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestAfterOnTheLogs: the operation log and the command records read with after give what was recorded since,
// oldest first, and where to go on from; whoever polls so misses nothing, a command that ran long included.
func TestAfterOnTheLogs(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	token := e.Token(t, "poller", "status:read", "sessions:read", "machines:ssh")
	start := time.Now().Add(-time.Second).UTC().Format("2006-01-02T15:04:05Z")
	write := func(i int) {
		t.Helper()
		if err := e.Store.Audit(store.AuditEntry{Actor: "bob", Via: "console", Action: "poll_test", Target: fmt.Sprint("n", i)}); err != nil {
			t.Fatal(err)
		}
		if err := e.Store.RecordCommand(store.CommandRecord{Time: time.Now().Add(-time.Duration(i) * time.Hour), Actor: "bob", Via: "ssh", Machine: "web", Command: fmt.Sprint("n", i)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []struct{ path, list, field, narrow string }{
		{"/api/v1/audit", "entries", "target", "&action=poll_test"}, {"/api/v1/commands", "commands", "command", "&machine=web"},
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
	}
	if code, _ := c.do("GET", "/api/v1/audit?format=csv&after="+start, token, ""); code != 400 {
		t.Errorf("a CSV after a place: %d", code)
	}
	if code, out := c.do("POST", "/api/v1/timeline/export", token, `{"after": "`+start+`"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("an export after a place: %d %v", code, out)
	}
}
