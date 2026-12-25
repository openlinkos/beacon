package api

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestConnectTokens: a person makes a connection token through REST, with a recent sign-in, and signs in
// to the SSH channel with it; lists and revokes theirs, also as one of their sessions. Agents and tokens
// are refused with auth.person_required.
func TestConnectTokens(t *testing.T) {
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := testutil.New(t)
	var shift time.Duration
	e.Store.SetClock(func() time.Time { return time.Now().Add(shift) })
	hostKey := testutil.Signer(t)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: t.TempDir(), Keep: time.Hour, Lang: i18n.EN, Bot: e.Bot})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutMachine(store.Machine{Name: "edge-1", Address: "192.0.2.10:22", User: "beacon",
		HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostKey.PublicKey())))}); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() { _ = gate.Serve(context.Background(), ln) }()
	setup, _, _ := e.Store.CreateSetupLink()
	if _, err := e.Store.Join(setup, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	alice := signIn(t, e.Store, "alice")
	agent := e.Token(t, "agent", "status:read", "machines:ssh")
	mux := http.NewServeMux()
	api := &Server{Bridge: e.Bridge, SSH: gate, SSHAddress: "ssh.example.com:17002", Auth: &Auth{Store: e.Store}, Log: slog.Default()}
	api.Console = cookieConsole{api}
	api.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}

	for _, r := range [][2]string{{"GET", ""}, {"POST", `{"machine":"edge-1"}`}, {"DELETE", ""}} {
		path := "/api/v1/connection-tokens"
		if r[0] == "DELETE" {
			path += "/0123456789abcdef"
		}
		if code, out := c.do(r[0], path, agent, r[1]); code != 403 || out["code"] != "auth.person_required" || !strings.Contains(asString(out["error"]), store.ErrPersonOnly.Error()) {
			t.Errorf("an agent's %s: %d %v", r[0], code, out)
		}
	}
	shift = 15 * time.Minute
	if code, out := c.as(alice, "POST", "/api/v1/connection-tokens", `{"machine":"edge-1"}`); code != 403 || out["code"] != "auth.recent_sign_in" {
		t.Errorf("without a recent sign-in: %d %v", code, out)
	}
	shift = 0
	if code, out := c.as(alice, "POST", "/api/v1/connection-tokens", `{"machine":"edge-1","minutes":1}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a minute: %d %v", code, out)
	}
	if code, out := c.as(alice, "POST", "/api/v1/connection-tokens", `{"machine":"nowhere"}`); code != 404 || out["code"] != "machine.not_found" {
		t.Errorf("no such machine: %d %v", code, out)
	}
	code, made := c.as(alice, "POST", "/api/v1/connection-tokens", `{"machine":"edge-1","minutes":30,"uses":3}`)
	tok, _ := made["token"].(map[string]any)
	commands, _ := made["commands"].(map[string]any)
	password := asString(made["password"])
	if code != 201 || !strings.HasPrefix(password, store.ConnectPrefix) || tok["user"] != "beacon@edge-1" || tok["uses"] != float64(3) ||
		asString(commands["ssh"]) != "ssh -p 17002 -o PubkeyAuthentication=no beacon@edge-1@ssh.example.com" || made["port"] != float64(17002) {
		t.Fatalf("made: %d %v", code, made)
	}
	id := asString(tok["id"])

	// it signs in to the channel as beacon@edge-1
	cl, err := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{User: "beacon@edge-1", Auth: []ssh.AuthMethod{ssh.Password(password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("signing in with the token: %v", err)
	}
	_ = cl.Close()

	code, list := c.as(alice, "GET", "/api/v1/connection-tokens", "")
	tokens, _ := list["tokens"].([]any)
	if code != 200 || len(tokens) != 1 || tokens[0].(map[string]any)["id"] != id || tokens[0].(map[string]any)["used"] != float64(1) ||
		tokens[0].(map[string]any)["password"] != nil {
		t.Fatalf("list: %d %v", code, list)
	}
	// among her sessions, and ended there as a revocation
	code, sessions := c.as(alice, "GET", "/api/v1/me/sessions", "")
	found := false
	for _, x := range sessions["sessions"].([]any) {
		if s := x.(map[string]any); s["id"] == id && s["kind"] == store.SessionConnect && s["name"] == "beacon@edge-1" {
			found = s["machine"] == "edge-1" && s["account"] == "beacon" && s["uses"] == float64(3) && s["used"] == float64(1) &&
				s["first_use"] != nil && s["last_seen"] != nil
		} else if s["kind"] != store.SessionConnect && (s["uses"] != nil || s["used"] != nil) {
			t.Errorf("a console session with a token's sign-ins: %v", s)
		}
	}
	if code != 200 || !found {
		t.Errorf("sessions: %d %v", code, sessions)
	}
	if code, out := c.as(alice, "DELETE", "/api/v1/connection-tokens/0123456789abcdef", ""); code != 404 || out["code"] != "connection_token.not_found" {
		t.Errorf("revoking an unknown token: %d %v", code, out)
	}
	if code, out := c.as(alice, "DELETE", "/api/v1/me/sessions/"+id, ""); code != 200 {
		t.Fatalf("ending it as a session: %d %v", code, out)
	}
	if code, list := c.as(alice, "GET", "/api/v1/connection-tokens", ""); code != 200 || len(list["tokens"].([]any)) != 0 {
		t.Errorf("after revoking: %d %v", code, list)
	}
	revoked := false
	for _, a := range e.Store.AuditLog(50) {
		if strings.Contains(a.Detail, password) {
			t.Fatalf("the secret is in the audit log: %+v", a)
		}
		revoked = revoked || a.Action == "connection_token_revoke" && a.Actor == "alice" && a.Via == "console" && a.Target == "edge-1"
	}
	if !revoked {
		t.Errorf("the revocation was not audited: %+v", e.Store.AuditLog(10))
	}

	// a token through DELETE
	_, made = c.as(alice, "POST", "/api/v1/connection-tokens", `{"machine":"edge-1"}`)
	id = asString(made["token"].(map[string]any)["id"])
	if code, out := c.as(alice, "DELETE", "/api/v1/connection-tokens/"+id, ""); code != 200 || out["id"] != id {
		t.Errorf("revoking: %d %v", code, out)
	}

	// on the machine's timeline: made, used, revoked
	page, err := e.Bridge.TimelineTrusted(context.Background(), bridge.TimelineQuery{From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Minute),
		Machines: []string{"edge-1"}})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, ev := range page.Events {
		if strings.HasPrefix(ev.Type, "connection_token_") && ev.Kind == bridge.KindConfig && ev.Machine == "edge-1" && ev.By == "alice" {
			seen[ev.Type]++
		}
	}
	if seen["connection_token_create"] != 2 || seen["connection_token_use"] != 1 || seen["connection_token_revoke"] != 2 {
		t.Errorf("timeline: %v", seen)
	}

	// without the channel
	off := &Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default()}
	off.Console = cookieConsole{off}
	mux = http.NewServeMux()
	off.Register(mux)
	srv2 := httptest.NewServer(mux)
	t.Cleanup(srv2.Close)
	if code, out := (client{t, srv2}).as(alice, "POST", "/api/v1/connection-tokens", `{"machine":"edge-1"}`); code != 503 || out["code"] != "ssh.disabled" {
		t.Errorf("without the channel: %d %v", code, out)
	}
}
