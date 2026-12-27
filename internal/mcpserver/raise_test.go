package mcpserver

import (
	"log/slog"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestRaiseAlertTool: with alerts:raise alone a supervisor raises an alert, adds a note and ends its alert,
// and acknowledges and silences nothing; reading alone raises none.
func TestRaiseAlertTool(t *testing.T) {
	t.Parallel()
	var sent []router.Postable
	e := testutil.NewWith(t, func(d *bridge.Deps) {
		d.Raise = func(_ string, a router.Postable) (string, error) { sent = append(sent, a); return "group", nil }
	})
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, &api.Auth{Store: e.Store}, slog.Default()))
	defer srv.Close()
	watcher := connect(t, srv.URL, e.Token(t, "watcher", "status:read", "alerts:raise"))
	args := map[string]any{"name": "UnusualCommands", "summary": "codex reads /etc", "run": "watch-1", "reason": "the night's commands"}
	if res, text := call(t, watcher, "raise_alert", args); res.IsError || !strings.Contains(text, `"status":"firing"`) || len(sent) != 1 {
		t.Fatalf("raised: %s, the router got %+v", text, sent)
	}
	if log := e.Store.AuditLog(1); len(log) != 1 || log[0].Action != "raise_alert" || log[0].Run != "watch-1" || log[0].Reason != "the night's commands" {
		t.Errorf("on record: %+v", log)
	}
	if res, text := call(t, watcher, "add_note", map[string]any{"id": testutil.GroupID(), "text": "seen before"}); res.IsError {
		t.Errorf("a note: %s", text)
	}
	if res, text := call(t, watcher, "add_note", map[string]any{"id": testutil.GroupID(), "text": "public: we were breached"}); !res.IsError || !strings.Contains(text, "auth.scope") {
		t.Errorf("a note for the status page: %s", text)
	}
	if res, text := call(t, watcher, "raise_alert", map[string]any{"name": "Down", "summary": "x", "labels": map[string]any{"monitor": "shop"}}); !res.IsError || !strings.Contains(text, "monitor is not given as a label") {
		t.Errorf("as a monitor's: %s", text)
	}
	for tool, args := range map[string]map[string]any{"ack_alert": {"id": testutil.GroupID()}, "silence_alert": {"id": testutil.GroupID(), "duration": "1h", "comment": "quiet"}} {
		if res, text := call(t, watcher, tool, args); !res.IsError || !strings.Contains(text, "alerts:write") {
			t.Errorf("%s with alerts:raise: %s", tool, text)
		}
	}
	args["resolved"] = true
	if res, text := call(t, watcher, "raise_alert", args); res.IsError || !strings.Contains(text, `"status":"resolved"`) {
		t.Errorf("ended: %s", text)
	}
	if res, text := call(t, watcher, "raise_alert", args); !res.IsError || !strings.Contains(text, "alert.not_raised") {
		t.Errorf("ended again: %s", text)
	}
	delete(args, "resolved")
	for i := range 40 {
		res, text := call(t, watcher, "raise_alert", map[string]any{"name": "N" + strconv.Itoa(i), "summary": "x"})
		if res.IsError {
			if i != 29 || !strings.Contains(text, "alerts.rate_limited") { // one was raised above
				t.Errorf("alert %d of this hour: %s", i+2, text)
			}
			break
		}
	}
	if res, text := call(t, connect(t, srv.URL, e.Token(t, "reader", "status:read")), "raise_alert", args); !res.IsError || !strings.Contains(text, "alerts:raise") {
		t.Errorf("a reader raises one: %s", text)
	}
}
