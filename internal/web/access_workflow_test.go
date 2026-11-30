package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
)

func TestMachinesSearch(t *testing.T) {
	e := newEnv(t, i18n.EN)
	b := e.owner()
	p := b.get("/console/machines?q=EDGE-1")
	if p.code != http.StatusOK || !strings.Contains(p.body, `href="/console/machines/edge-1"`) || strings.Contains(p.body, `href="/console/machines/edge-2"`) {
		t.Fatal("the filtered fleet must show only the matching machine")
	}
	if !strings.Contains(p.body, `<details class="bc-machine-add">`) || !strings.Contains(p.body, `action="/console/machines/pause"`) {
		t.Error("registration should be folded and the global pause action available")
	}
	p = b.get("/console/machines?q=no-such-machine")
	if p.code != http.StatusOK || !strings.Contains(p.body, "Nothing matches.") {
		t.Error("an empty search should offer a way to clear the filter")
	}
}

func TestPersonalMachineConnection(t *testing.T) {
	e := newEnv(t, i18n.EN)
	owner := e.owner()
	reader := e.invite(owner, "reader", "viewer")
	const one = "/console/machines/edge-1"
	const link = one + "#ssh-connect"
	const command = "ssh -F ~/.ssh/beacon-personal.conf beacon-edge-1"
	if a := reader.get(one); strings.Contains(a.body, `id="ssh-connect"`) {
		t.Error("a viewer with no machine access was invited to connect")
	}
	if a := owner.get("/console/machines"); !strings.Contains(a.body, link) || strings.Contains(a.body, "/console/machines/edge-2#ssh-connect") {
		t.Error("fleet should offer SSH for the reachable machine, while the disconnected NAT machine stays listed")
	}
	if a := owner.get(one); !strings.Contains(a.body, `/console/account#ssh-keys`) {
		t.Error("an account without a key should be directed to register one")
	}
	if _, err := e.b.AddSSHKey(context.Background(), bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}, "", lockPubKey(t), ""); err != nil {
		t.Fatalf("add personal SSH key: %v", err)
	}
	if a := owner.get(one); !strings.Contains(a.body, "ssh.public_address") || strings.Contains(a.body, command) {
		t.Error("without an SSH endpoint, the page should explain what the owner needs to configure")
	}
	e.srv.Bridge = bridge.New(bridge.Deps{Store: e.st, Config: &config.Config{Location: time.UTC}, SSHConfig: func(identity, machine string) string {
		if identity != "user:alice" || machine != "edge-1" {
			t.Errorf("SSH snippet requested for %q and %q", identity, machine)
		}
		return "# ~/.ssh/beacon-personal.conf\nHost beacon-edge-1\n  HostName beacon.example.com"
	}})
	if a := owner.get(one); !strings.Contains(a.body, command) || !strings.Contains(a.body, "HostName beacon.example.com") || !strings.Contains(a.body, "records the session as alice") {
		t.Error("an eligible account should see the command, client setup and audit identity")
	}
	personal, _ := e.st.Session(sessionID)
	personal.Agent, personal.Principal, personal.Via = "alice", "user:alice", "ssh"
	if err := e.st.PutSession(personal); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{one, "/console/sessions?agent=alice"} {
		page := owner.get(path)
		if page.code != http.StatusOK || !strings.Contains(page.body, `<th scope="col">Who</th>`) || !strings.Contains(page.body, `>Person · SSH</span>`) {
			t.Errorf("%s did not present alice as a person in the session table", path)
		}
	}
	if a := owner.post("/console/machines/pause", nil); !strings.Contains(a.header.Get("Location"), "done=paused") {
		t.Fatalf("pause SSH access: %d %s", a.code, a.header.Get("Location"))
	}
	if a := owner.get(one); strings.Contains(a.body, command) || !strings.Contains(a.body, "SSH access is paused") {
		t.Error("during a pause the detail should explain the state and withhold the connection command")
	}
	if a := owner.get("/console/machines"); strings.Contains(a.body, link) {
		t.Error("during a pause the fleet should withhold the connection action")
	}
}
