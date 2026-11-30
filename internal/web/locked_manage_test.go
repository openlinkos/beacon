package web

// LOCKED acceptance and security tests for managing machines and agents' custom scopes from the
// console. Written before the feature; the implementer must make them pass and must not edit, skip
// or delete them (checked by the coordinator's check-locked.sh).
//
// The console contract these tests pin:
//
//	POST /console/machines                    add a machine (machines:write): name, address, user, critical, note,
//	                                          connector_key, host_key; 201 with a one-time page that shows the CA line
//	POST /console/machines/{name}/edit        note, critical ("on" or absent), user; the host key is kept
//	POST /console/machines/{name}/replace     pin the host key again
//	POST /console/machines/{name}/connector   key: the key a machine behind NAT connects out with
//	POST /console/machines/{name}/remove      confirm: must equal the machine's name
//	POST /console/agents                      preset=custom with repeated scopes=… (owners only, people only)
//	POST /console/agents/{name}/settings      preset=custom with repeated scopes=… (owners only, people only)
//
// A refused form either answers 403 or redirects back with ?error=…; either way nothing changes.

import (
	"html"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// lockSSHServer is an sshd that only offers its host key, enough for Beacon to pin it. It returns the
// address and the key's SHA-256 fingerprint.
func lockSSHServer(t *testing.T) (string, string) {
	t.Helper()
	signer := keySigner(t)
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				_, _, _, _ = ssh.NewServerConn(c, cfg)
				_ = c.Close()
			}()
		}
	}()
	return ln.Addr().String(), ssh.FingerprintSHA256(signer.PublicKey())
}

func lockPubKey(t *testing.T) string {
	t.Helper()
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(keySigner(t).PublicKey())))
}

func lockRefused(a answer) bool {
	return a.code == http.StatusForbidden || a.code == http.StatusNotFound ||
		(a.code == http.StatusSeeOther && strings.Contains(a.header.Get("Location"), "error="))
}

func lockAuditCount(st *store.Store) int { return len(st.AuditLog(100000)) }

func lockAuditedDetail(st *store.Store, action, target string, parts ...string) bool {
	for _, a := range st.AuditLog(100000) {
		if a.Action != action || a.Target != target || a.Via != "console" {
			continue
		}
		ok := true
		for _, p := range parts {
			if !strings.Contains(a.Detail, p) {
				ok = false
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// ---- Part A: machines

func TestLockConsoleMachineAdd(t *testing.T) {
	e := newEnv(t, i18n.EN)
	addr, fp := lockSSHServer(t)
	op := e.signedIn("operator", "status:read", "machines:write")

	page := op.get("/console/machines")
	if !strings.Contains(page.body, `action="/console/machines"`) {
		t.Fatalf("the machines' page offers an operator no form to add a machine")
	}
	// a token adds no critical machine: an owner, or beacon on the host, marks one
	if a := op.post("/console/machines", url.Values{"name": {"web-0"}, "address": {addr}, "critical": {"on"}}); !lockRefused(a) {
		t.Errorf("a token adds a critical machine: %d %q", a.code, a.header.Get("Location"))
	}
	if _, ok := e.st.Machine("web-0"); ok {
		t.Fatal("a refused critical machine was added")
	}
	a := op.post("/console/machines", url.Values{"name": {"web-1"}, "address": {addr}, "user": {"beacon"}, "note": {"web " + hostile}})
	if a.code != http.StatusCreated {
		t.Fatalf("adding a dialled machine: %d %s", a.code, a.body)
	}
	if !strings.Contains(html.UnescapeString(a.body), e.srv.SSH.CAPublicKey()) {
		t.Error("the one-time page lacks the TrustedUserCAKeys line")
	}
	if strings.Contains(a.body, hostile) {
		t.Error("the note is not escaped")
	}
	m, ok := e.st.Machine("web-1")
	if !ok || m.Address != addr || m.Critical || m.AddedBy != "operator" {
		t.Fatalf("the machine in the store: %+v %v", m, ok)
	}
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(m.HostKey))
	if err != nil || ssh.FingerprintSHA256(pk) != fp {
		t.Errorf("the pinned host key is not the machine's: %v", err)
	}
	if !audited(e.st, "operator", "machine_add") {
		t.Error("adding is not audited as the console's")
	}
	if !e.bot.told("operator", "web-1") {
		t.Errorf("the chat was not told: %v", e.bot.sent)
	}

	// a machine behind NAT
	a = op.post("/console/machines", url.Values{"name": {"nat-1"}, "address": {store.ConnectorAddress}, "connector_key": {lockPubKey(t)}})
	if a.code != http.StatusCreated {
		t.Fatalf("adding a connector machine: %d %s", a.code, a.body)
	}
	if n, ok := e.st.Machine("nat-1"); !ok || n.Address != store.ConnectorAddress || n.ConnectorKey == "" {
		t.Errorf("the connector machine: %+v %v", n, ok)
	}

	// adding one that exists, or with a bad name, changes nothing
	before := lockAuditCount(e.st)
	if a := op.post("/console/machines", url.Values{"name": {"web-1"}, "address": {addr}}); !lockRefused(a) {
		t.Errorf("adding web-1 twice: %d %q", a.code, a.header.Get("Location"))
	}
	if a := op.post("/console/machines", url.Values{"name": {"Bad Name"}, "address": {addr}}); !lockRefused(a) {
		t.Errorf("a bad name: %d %q", a.code, a.header.Get("Location"))
	}
	if lockAuditCount(e.st) != before {
		t.Error("a refused add was audited as a change")
	}
}

// lockMachineWrites are the machine forms, for the checks every one of them must pass.
func lockMachineWrites(addr string) map[string]url.Values {
	return map[string]url.Values{
		"/console/machines":                  {"name": {"web-9"}, "address": {addr}},
		"/console/machines/edge-1/edit":      {"note": {"changed"}, "user": {"ops"}},
		"/console/machines/edge-1/replace":   {},
		"/console/machines/edge-2/connector": {"key": {"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIc2hpaMVmZcVbUQM2LPRdl6obEbBmEd1+GQBUn5R4Re x"}},
		"/console/machines/edge-1/remove":    {"confirm": {"edge-1"}},
	}
}

func lockMachinesUnchanged(t *testing.T, e *env, what string) {
	t.Helper()
	if _, ok := e.st.Machine("web-9"); ok {
		t.Errorf("%s: a machine was added", what)
	}
	m, ok := e.st.Machine("edge-1")
	if !ok || m.Note != "the relay "+hostile || m.User != "beacon" {
		t.Errorf("%s: edge-1 changed: %+v %v", what, m, ok)
	}
	if n, _ := e.st.Machine("edge-2"); n.ConnectorKey != "" {
		t.Errorf("%s: edge-2's key changed", what)
	}
}

func TestLockConsoleMachineForbidden(t *testing.T) {
	e := newEnv(t, i18n.EN)
	addr, _ := lockSSHServer(t)
	audit := lockAuditCount(e.st)

	// without machines:write: no forms, and every post is refused
	for name, scopes := range map[string][]string{
		"viewer": {"status:read"},
		"oncall": {"status:read", "alerts:write", "machines:ssh"},
	} {
		b := e.signedIn(name, scopes...)
		list := b.get("/console/machines")
		one := b.get("/console/machines/edge-1")
		for _, form := range []string{`action="/console/machines"`, `/edit"`, `/replace"`, `/remove"`, `/connector"`} {
			if strings.Contains(list.body, form) || strings.Contains(one.body, form) {
				t.Errorf("%s is offered %s", name, form)
			}
		}
		for path, form := range lockMachineWrites(addr) {
			if a := b.post(path, clone(form)); a.code != http.StatusForbidden {
				t.Errorf("%s posts %s: %d", name, path, a.code)
			}
		}
	}
	// a person on call (an account, not a token) is refused too
	alice := e.owner()
	bob := e.invite(alice, "bob", "oncall")
	for path, form := range lockMachineWrites(addr) {
		if a := bob.post(path, clone(form)); a.code != http.StatusForbidden {
			t.Errorf("bob (on call) posts %s: %d", path, a.code)
		}
	}
	lockMachinesUnchanged(t, e, "without machines:write")

	// with machines:write but without the form's secret, cross-site, or signed out
	op := e.signedIn("operator", "status:read", "machines:write")
	for path, form := range lockMachineWrites(addr) {
		if a := op.do(http.MethodPost, path, clone(form)); a.code != http.StatusForbidden {
			t.Errorf("%s without the secret: %d", path, a.code)
		}
		f := clone(form)
		f.Set("csrf", op.csrf+"x")
		if a := op.do(http.MethodPost, path, f); a.code != http.StatusForbidden {
			t.Errorf("%s with a wrong secret: %d", path, a.code)
		}
		op.headers["Sec-Fetch-Site"] = "cross-site"
		if a := op.post(path, clone(form)); a.code != http.StatusForbidden {
			t.Errorf("%s cross-site: %d", path, a.code)
		}
		delete(op.headers, "Sec-Fetch-Site")
		if a := e.browser().do(http.MethodPost, path, clone(form)); a.code != http.StatusSeeOther || !strings.HasPrefix(a.header.Get("Location"), "/console/sign-in") {
			t.Errorf("%s signed out: %d", path, a.code)
		}
	}
	lockMachinesUnchanged(t, e, "forged forms")
	for _, a := range e.st.AuditLog(100000)[:lockAuditCount(e.st)-audit] {
		if strings.HasPrefix(a.Action, "machine_") {
			t.Errorf("a refused form was audited: %+v", a)
		}
	}
}

func TestLockConsoleMachineEdit(t *testing.T) {
	e := newEnv(t, i18n.EN)
	addr, fp := lockSSHServer(t)
	op := e.signedIn("operator", "status:read", "machines:write")
	if a := op.post("/console/machines", url.Values{"name": {"web-1"}, "address": {addr}, "note": {"first"}}); a.code != http.StatusCreated {
		t.Fatalf("add: %d %s", a.code, a.body)
	}
	before, _ := e.st.Machine("web-1")

	if page := op.get("/console/machines/web-1"); !strings.Contains(page.body, `action="/console/machines/web-1/edit"`) ||
		!strings.Contains(page.body, `action="/console/machines/web-1/replace"`) || !strings.Contains(page.body, `action="/console/machines/web-1/remove"`) {
		t.Fatalf("the machine's page lacks its forms")
	}
	// a token marks no machine critical and changes no account
	if a := op.post("/console/machines/web-1/edit", url.Values{"note": {"second"}, "critical": {"on"}, "user": {"ops"}}); !lockRefused(a) {
		t.Fatalf("a token marks critical and changes the account: %d %q", a.code, a.header.Get("Location"))
	}
	if m, _ := e.st.Machine("web-1"); !store.MachineEqual(m, before) {
		t.Fatalf("a refused edit changed the machine: %+v", m)
	}
	a := op.post("/console/machines/web-1/edit", url.Values{"note": {"second"}, "user": {"beacon"}})
	if a.code != http.StatusSeeOther || strings.Contains(a.header.Get("Location"), "error=") {
		t.Fatalf("edit: %d %q", a.code, a.header.Get("Location"))
	}
	// an owner does both
	if a := e.owner().post("/console/machines/web-1/edit", url.Values{"note": {"second"}, "critical": {"on"}, "user": {"ops"}}); a.code != http.StatusSeeOther || strings.Contains(a.header.Get("Location"), "error=") {
		t.Fatalf("an owner's edit: %d %q", a.code, a.header.Get("Location"))
	}
	after, _ := e.st.Machine("web-1")
	if after.Note != "second" || !after.Critical || after.User != "ops" {
		t.Errorf("after the edit: %+v", after)
	}
	if after.HostKey != before.HostKey || after.Address != before.Address {
		t.Error("an edit changed the host key or the address")
	}
	if !audited(e.st, "operator", "machine_update") || !lockAuditedDetail(e.st, "machine_update", "web-1", "second") {
		t.Errorf("the edit is not audited with what changed: %+v", e.st.AuditLog(5))
	}
	if !e.bot.told("operator", "web-1") {
		t.Errorf("chat: %v", e.bot.sent)
	}
	// an account name that is not one is refused, and nothing changes
	if a := op.post("/console/machines/web-1/edit", url.Values{"note": {"third"}, "user": {"Root; rm -rf"}}); !lockRefused(a) {
		t.Errorf("a bad account: %d %q", a.code, a.header.Get("Location"))
	}
	if m, _ := e.st.Machine("web-1"); m.Note != "second" || m.User != "ops" {
		t.Errorf("a refused edit changed the machine: %+v", m)
	}
	// unknown machine
	if a := op.post("/console/machines/nope/edit", url.Values{"note": {"x"}}); !lockRefused(a) {
		t.Errorf("editing an unknown machine: %d", a.code)
	}

	// pinning again takes the machine's current key: a new server at the same name
	addr2, fp2 := lockSSHServer(t)
	if err := e.st.PutMachine(store.Machine{Name: "web-2", Address: addr2, User: "beacon", HostKey: before.HostKey, Added: e.now}); err != nil {
		t.Fatal(err)
	}
	if a := op.post("/console/machines/web-2/replace", nil); a.code != http.StatusSeeOther || strings.Contains(a.header.Get("Location"), "error=") {
		t.Fatalf("replace: %d %q", a.code, a.header.Get("Location"))
	}
	m2, _ := e.st.Machine("web-2")
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(m2.HostKey))
	if err != nil || ssh.FingerprintSHA256(pk) != fp2 || fp2 == fp {
		t.Errorf("replace did not pin the new key: %v", err)
	}
	found := false
	for _, x := range e.st.AuditLog(100000) {
		if x.Target == "web-2" && x.Via == "console" && strings.HasPrefix(x.Action, "machine_") && strings.Contains(x.Detail, fp2) {
			found = true
		}
	}
	if !found {
		t.Error("pinning again is not audited with the new fingerprint")
	}

	// a connector machine gets a new connect-out key
	if a := op.post("/console/machines/edge-2/connector", url.Values{"key": {lockPubKey(t)}}); a.code != http.StatusSeeOther || strings.Contains(a.header.Get("Location"), "error=") {
		t.Errorf("connector key: %d %q", a.code, a.header.Get("Location"))
	}
	if n, _ := e.st.Machine("edge-2"); n.ConnectorKey == "" {
		t.Error("the connector key was not set")
	}
}

func TestLockConsoleMachineRemove(t *testing.T) {
	e := newEnv(t, i18n.EN)
	op := e.signedIn("operator", "status:read", "machines:write")
	for _, wrong := range []string{"", "edge-2", "EDGE-1", "edge-1 "} {
		if a := op.post("/console/machines/edge-1/remove", url.Values{"confirm": {wrong}}); !lockRefused(a) {
			t.Errorf("confirm %q: %d %q", wrong, a.code, a.header.Get("Location"))
		}
	}
	if _, ok := e.st.Machine("edge-1"); !ok {
		t.Fatal("a wrong confirmation removed the machine")
	}
	for _, a := range e.st.AuditLog(100000) {
		if a.Action == "machine_remove" {
			t.Fatal("a refused removal was audited")
		}
	}
	// edge-1 is critical: a token does not remove it, an owner does
	if a := op.post("/console/machines/edge-1/remove", url.Values{"confirm": {"edge-1"}}); !lockRefused(a) {
		t.Fatalf("a token removes a critical machine: %d %q", a.code, a.header.Get("Location"))
	}
	if _, ok := e.st.Machine("edge-1"); !ok {
		t.Fatal("a refused removal removed the machine")
	}
	if a := e.owner().post("/console/machines/edge-1/remove", url.Values{"confirm": {"edge-1"}}); a.code != http.StatusSeeOther || strings.Contains(a.header.Get("Location"), "error=") {
		t.Fatalf("remove: %d %q", a.code, a.header.Get("Location"))
	}
	if _, ok := e.st.Machine("edge-1"); ok {
		t.Error("the machine outlives its removal")
	}
	if _, ok := e.st.Session(sessionID); !ok {
		t.Error("removing a machine lost its sessions")
	}
	if !audited(e.st, "alice", "machine_remove") || !e.bot.told("alice", "edge-1") {
		t.Error("removal not audited or not echoed")
	}
}

// ---- Part B: agents' custom scopes
