package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestMachineGatewayRoutes: the machines' views say which machine each goes through and what goes
// through each; the gateway is changed with PATCH, kept in the history and restored with it; a gateway
// in use is not removed (machine.gateway_in_use), and a gateway that cannot be one is bad input.
func TestMachineGatewayRoutes(t *testing.T) {
	t.Parallel()
	e, c, _ := lockSetup(t)
	hk := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(testutil.Signer(t).PublicKey())))
	if err := e.Store.PutMachine(store.Machine{Name: "db-1", Address: "10.0.0.12:22", Gateway: "edge-1", User: "beacon", HostKey: hk, Added: time.Now()}); err != nil {
		t.Fatal(err)
	}
	writer := e.Token(t, "writer", "status:read", "machines:write")
	reader := e.Token(t, "reader", "status:read")

	code, out := c.do(http.MethodGet, "/api/v1/machines/edge-1", reader, "")
	if m, _ := out["machine"].(map[string]any); code != 200 || fmt.Sprint(m["gateway_for"]) != "[db-1]" {
		t.Fatalf("the gateway's view: %d %v", code, out)
	}
	code, out = c.do(http.MethodGet, "/api/v1/machines/db-1", reader, "")
	if m, _ := out["machine"].(map[string]any); code != 200 || m["gateway"] != "edge-1" || m["address"] != "10.0.0.12:22" {
		t.Fatalf("the view of a machine behind it: %d %v", code, out)
	}
	if code, out := c.do(http.MethodDelete, "/api/v1/machines/edge-1", writer, ""); code != 409 || out["code"] != "machine.gateway_in_use" ||
		!strings.Contains(fmt.Sprint(out["error"]), "edge-1 is the gateway of db-1") {
		t.Fatalf("removing a gateway in use: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPatch, "/api/v1/machines/db-1", writer, `{"gateway":"nope"}`); code != 400 || out["code"] != "bad_input" {
		t.Fatalf("a gateway that is no machine: %d %v", code, out)
	}

	before, _ := e.Store.Machine("db-1")
	code, out = c.do(http.MethodPatch, "/api/v1/machines/db-1", writer, fmt.Sprintf(`{"gateway":"","if_version":%d}`, before.MetadataVersion))
	if code != 200 || out["gateway"] != nil {
		t.Fatalf("dropping the gateway: %d %v", code, out)
	}
	if !lockAudited(e.Store, "machine_update", "db-1", "gateway edge-1 -> none") {
		t.Error("the change of gateway is missing from the audit")
	}
	if chat := strings.Join(e.Bot.Texts, "\n"); !strings.Contains(chat, "changed machine db-1: 10.0.0.12:22, no gateway") {
		t.Errorf("the chat: %s", chat)
	}
	code, out = c.do(http.MethodGet, "/api/v1/machines/db-1/history", reader, "")
	revs, _ := out["revisions"].([]any)
	if code != 200 || len(revs) != 2 {
		t.Fatalf("the history: %d %v", code, out)
	}
	if md := revs[1].(map[string]any)["metadata"].(map[string]any); md["gateway"] != "edge-1" {
		t.Errorf("the first version does not name the gateway: %v", md)
	}
	after, _ := e.Store.Machine("db-1")
	body := fmt.Sprintf(`{"version":%d,"if_version":%d}`, before.MetadataVersion, after.MetadataVersion)
	if code, out := c.do(http.MethodPost, "/api/v1/machines/db-1/restore", writer, body); code != 200 || out["gateway"] != "edge-1" {
		t.Fatalf("restoring the route: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPatch, "/api/v1/machines/db-1", writer, `{"gateway":""}`); code != 200 {
		t.Fatalf("dropping the gateway again: %d %v", code, out)
	}
	if code, out := c.do(http.MethodDelete, "/api/v1/machines/edge-1", writer, ""); code != 204 {
		t.Fatalf("removing a gateway no machine goes through: %d %v", code, out)
	}
}
