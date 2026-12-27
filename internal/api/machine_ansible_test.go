package api

import (
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// TestMachinesAsAnsibleInventory: ?format=ansible answers the machines the caller may open a session on as
// an Ansible inventory, through the channel's public address, with the list's filters; account signs in
// as it; without the public address it says so.
func TestMachinesAsAnsibleInventory(t *testing.T) {
	t.Parallel()
	e, c, gate := bastionSetup(t)
	op := e.Token(t, "op", "status:read", "machines:ssh")
	if _, err := e.Store.UpdateToken("op", func(tk *store.Token) error { tk.MachineAccess = store.AllAccess(); return nil }); err != nil {
		t.Fatal(err)
	}
	if code, out := c.do("GET", "/api/v1/machines?format=ansible", op, ""); code != 409 || out["code"] != "ssh.no_public_address" {
		t.Errorf("without the channel's public address: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/machines?format=xml", op, ""); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a format it does not write: %d %v", code, out)
	}
	gate.UpdateSettings("ssh.example.com:17002", nil, time.Hour, i18n.EN, nil)
	code, inv := c.raw("GET", "/api/v1/machines?format=ansible", op)
	if code != 200 || !strings.Contains(inv, "ansible_host: ssh.example.com") || !strings.Contains(inv, "ansible_port: 17002") ||
		!strings.Contains(inv, "ansible_user: web\n") || !strings.Contains(inv, "ansible_user: db\n") || !strings.Contains(inv, "label_env_prod:") {
		t.Fatalf("the inventory: %d\n%s", code, inv)
	}
	if code, inv := c.raw("GET", "/api/v1/machines?format=ansible&account=deploy", op); code != 200 || !strings.Contains(inv, "ansible_user: deploy@web") ||
		strings.Contains(inv, "ansible_user: db") {
		t.Errorf("as deploy: %d\n%s", code, inv)
	}
	if code, inv := c.raw("GET", "/api/v1/machines?format=ansible&label=env=prod", op); code != 200 || strings.Contains(inv, "ansible_user: db") {
		t.Errorf("with a filter: %d\n%s", code, inv)
	}
	if code, out := c.do("GET", "/api/v1/machines?account=deploy", op, ""); code != 200 || len(out["machines"].([]any)) != 1 {
		t.Errorf("the list as deploy: %d %v", code, out)
	}
}
