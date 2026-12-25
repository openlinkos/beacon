package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// signedIn is a person's console session in a test: the cookie and the CSRF secret.
type signedIn struct{ id, csrf string }

func signIn(t *testing.T, st *store.Store, name string) signedIn {
	t.Helper()
	a, _ := st.Account(name)
	id, cs, err := st.CreateAccountSession(a, time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	return signedIn{id, cs.CSRF}
}

// as sends a request as a person signed in to the console.
func (c client) as(who signedIn, method, path, body string) (int, map[string]any) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.srv.URL+path, strings.NewReader(body))
	req.AddCookie(&http.Cookie{Name: ConsoleCookie, Value: who.id})
	req.Header.Set("X-CSRF-Token", who.csrf)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.srv.Client().Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return resp.StatusCode, out
}

// testWS is a WebSocket client for these tests.
type testWS struct {
	t    *testing.T
	conn net.Conn
	br   *bufio.Reader
}

// openWS opens path as who over a WebSocket, from the server's own origin, and returns the status line
// of the answer.
func openWS(t *testing.T, srv *httptest.Server, path string, who signedIn) (*testWS, string) {
	t.Helper()
	u, _ := url.Parse(srv.URL)
	conn, err := net.DialTimeout("tcp", u.Host, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	_, _ = conn.Write([]byte("GET " + path + " HTTP/1.1\r\nHost: " + u.Host + "\r\nOrigin: " + srv.URL + "\r\nCookie: " + ConsoleCookie + "=" + who.id +
		"\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + key + "\r\n\r\n"))
	ws := &testWS{t: t, conn: conn, br: bufio.NewReader(conn)}
	status, err := ws.br.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	for {
		line, err := ws.br.ReadString('\n')
		if err != nil || line == "\r\n" {
			break
		}
	}
	return ws, status
}

func (ws *testWS) send(op byte, payload []byte) {
	ws.t.Helper()
	mask := [4]byte{0x12, 0x34, 0x56, 0x78}
	var f bytes.Buffer
	f.WriteByte(0x80 | op)
	f.WriteByte(0x80 | byte(len(payload)))
	f.Write(mask[:])
	for i, b := range payload {
		f.WriteByte(b ^ mask[i&3])
	}
	if _, err := ws.conn.Write(f.Bytes()); err != nil {
		ws.t.Fatal(err)
	}
}

// next is the server's next text message, decoded; false when the connection closed.
func (ws *testWS) next() (map[string]any, bool) {
	ws.t.Helper()
	_ = ws.conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		var hdr [2]byte
		if _, err := io.ReadFull(ws.br, hdr[:]); err != nil {
			return nil, false
		}
		n := int(hdr[1] & 0x7f)
		switch n {
		case 126:
			var ext [2]byte
			_, _ = io.ReadFull(ws.br, ext[:])
			n = int(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			_, _ = io.ReadFull(ws.br, ext[:])
			n = int(binary.BigEndian.Uint64(ext[:]))
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(ws.br, buf); err != nil {
			return nil, false
		}
		switch hdr[0] & 0x0f {
		case wsOpText:
			var m map[string]any
			_ = json.Unmarshal(buf, &m)
			return m, true
		case 0x8: // close
			return nil, false
		}
	}
}

// until reads messages until one of type typ whose data has part, and reports whether it came.
func (ws *testWS) until(typ, part string) bool {
	ws.t.Helper()
	for {
		m, ok := ws.next()
		if !ok {
			return false
		}
		if m["type"] == typ && strings.Contains(asString(m["data"]), part) {
			return true
		}
	}
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

// TestSessionShares: alice shares her live terminal session through the API. Whoever may not end it, a
// person or an agent, cannot share it; an agent that may shares it, and only people join. bob, shared with to
// type, finds it among the sessions shared with him and joins it over the WebSocket from the console, and what
// he types reaches the machine; a link needs its code; alice sees who is in it, removes bob and ends the link;
// the audit log has it all.
func TestSessionShares(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test machine runs commands with sh")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not found")
	}
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := testutil.New(t)
	ca, hostKey := testutil.Signer(t), testutil.Signer(t)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: testutil.Signer(t), CA: ca, Dir: t.TempDir(), Keep: time.Hour, Lang: i18n.EN,
		Bot: e.Bot, LocalMachines: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutMachine(store.Machine{Name: "edge-1", Address: startTestSSHD(t, ca.PublicKey(), hostKey), User: "beacon",
		HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostKey.PublicKey())))}); err != nil {
		t.Fatal(err)
	}
	setup, _, _ := e.Store.CreateSetupLink()
	if _, err := e.Store.Join(setup, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	for name, role := range map[string]string{"bob": "oncall", "carol": "viewer"} {
		inv, _, _ := e.Store.CreateInvitation(role, "", store.LinkMaker{Name: "alice", Key: "user:alice"})
		if _, err := e.Store.Join(inv, name, "", "correct horse battery"); err != nil {
			t.Fatal(err)
		}
	}
	alice, bob, carol := signIn(t, e.Store, "alice"), signIn(t, e.Store, "bob"), signIn(t, e.Store, "carol")
	agent := e.Token(t, "agent", "status:read", "sessions:read", "machines:ssh", "machines:write")
	mux := http.NewServeMux()
	api := &Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default()}
	api.Console = cookieConsole{api}
	api.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}

	// alice's terminal
	var outMu sync.Mutex
	var out strings.Builder
	output := func() string { outMu.Lock(); defer outMu.Unlock(); return out.String() }
	typed := make(chan sshgate.ShellEvent, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = gate.InteractiveShell(context.Background(), sshgate.Actor{Name: "alice", Via: "console", Key: "user:alice"}, "edge-1", sshgate.ShellIO{
			Output: func(p []byte) error { outMu.Lock(); defer outMu.Unlock(); out.Write(p); return nil }, Events: typed})
	}()
	t.Cleanup(func() {
		close(typed)
		<-done
	})
	var id string
	deadline := time.Now().Add(10 * time.Second)
	for id == "" && time.Now().Before(deadline) {
		if live, _ := gate.Sessions(sshgate.SessionFilter{State: "live"}); len(live) == 1 {
			id = live[0].ID
		}
		time.Sleep(20 * time.Millisecond)
	}
	if id == "" {
		t.Fatal("no live session")
	}
	shares := "/api/v1/sessions/" + id + "/shares"

	// who may share
	if code, got := c.do("POST", shares, agent, `{"person":"bob","mode":"type","minutes":30}`); code != 403 || got["code"] != "session.share_forbidden" {
		t.Errorf("a token of its own sharing: %d %v", code, got)
	}
	helper := agentToken(t, e, "helper", "alice", "oncall", store.AllAccess())
	if code, got := c.do("POST", shares, helper, `{"person":"bob","mode":"type","minutes":30}`); code != 403 || got["code"] != "session.share_forbidden" {
		t.Errorf("an agent that may not end it sharing: %d %v", code, got)
	}
	admin := agentToken(t, e, "admin", "alice", "operator", store.AllAccess())
	if code, got := c.do("POST", shares, admin, `{"person":"carol","mode":"watch","minutes":10}`); code != 201 {
		t.Errorf("an agent that may end it sharing: %d %v", code, got)
	} else if code, got := c.do("DELETE", shares+"/"+asString(got["id"]), admin, ""); code != 200 {
		t.Errorf("an agent ending a share: %d %v", code, got)
	}
	if code, got := c.as(bob, "POST", shares, `{"person":"carol","mode":"watch","minutes":30}`); code != 403 || got["code"] != "session.share_forbidden" {
		t.Errorf("bob sharing alice's session: %d %v", code, got)
	}
	if code, got := c.as(alice, "POST", shares, `{"person":"bob","mode":"type","minutes":5}`); code != 400 || got["code"] != "bad_input" {
		t.Errorf("five minutes: %d %v", code, got)
	}
	code, toBob := c.as(alice, "POST", shares, `{"person":"bob","mode":"type","minutes":30}`)
	if code != 201 || toBob["url"] != "/workspace/sessions/"+id+"/join/"+asString(toBob["id"]) || toBob["code"] != nil {
		t.Fatalf("a share with bob: %d %v", code, toBob)
	}
	code, link := c.as(alice, "POST", shares, `{"link":true,"mode":"watch","minutes":10}`)
	if code != 201 || asString(link["code"]) == "" || !strings.HasSuffix(asString(link["url"]), "?code="+asString(link["code"])) {
		t.Fatalf("a link: %d %v", code, link)
	}

	// bob finds it, and joins
	if code, got := c.do("GET", "/api/v1/shared-sessions", agent, ""); code != 403 || got["code"] != "auth.person_required" {
		t.Errorf("an agent's shared sessions: %d %v", code, got)
	}
	code, mine := c.as(bob, "GET", "/api/v1/shared-sessions", "")
	if list, _ := mine["shares"].([]any); code != 200 || len(list) != 1 || list[0].(map[string]any)["id"] != toBob["id"] {
		t.Errorf("shared with bob: %d %v", code, mine)
	}
	join := shares + "/" + asString(toBob["id"]) + "/join?csrf="
	if code, got := c.do("GET", join+"x", admin, ""); code != 403 || got["code"] != "auth.person_required" {
		t.Errorf("an agent joining: %d %v", code, got)
	}
	if _, status := openWS(t, srv, join+"wrong", bob); !strings.Contains(status, "403") {
		t.Errorf("joining without the CSRF secret: %q", status)
	}
	ws, status := openWS(t, srv, join+url.QueryEscape(bob.csrf), bob)
	if !strings.Contains(status, "101") {
		t.Fatalf("bob joining: %q", status)
	}
	header, ok := ws.next()
	you, _ := header["you"].(map[string]any)
	if !ok || header["type"] != "header" || you["mode"] != "type" || you["name"] != "bob" {
		t.Fatalf("bob's header: %v", header)
	}
	ws.send(wsOpBinary, []byte("echo fr''om-bob\n"))
	if !ws.until("o", "from-bob") {
		t.Fatal("bob did not see what he typed run")
	}
	for wait := time.Now().Add(10 * time.Second); !strings.Contains(output(), "from-bob"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(wait) {
			t.Fatalf("alice's terminal: %q", output())
		}
	}

	// a link takes its code
	wrong, _ := openWS(t, srv, shares+"/"+asString(link["id"])+"/join?code=nope&csrf="+url.QueryEscape(carol.csrf), carol)
	if m, ok := wrong.next(); !ok || m["type"] != "error" || m["code"] != "session.share_not_found" {
		t.Errorf("a link with the wrong code: %v", m)
	}

	// alice sees who is in it, removes bob and ends the link
	code, list := c.as(alice, "GET", shares, "")
	if s, _ := list["shares"].([]any); code != 200 || len(s) != 2 || s[1].(map[string]any)["code"] != nil {
		t.Errorf("the shares: %d %v", code, list)
	}
	if p, _ := list["participants"].([]any); len(p) != 1 || p[0].(map[string]any)["name"] != "bob" {
		t.Errorf("the participants: %v", list["participants"])
	}
	if code, got := c.as(bob, "GET", shares, ""); code != 403 || got["code"] != "session.share_forbidden" {
		t.Errorf("bob listing the shares: %d %v", code, got)
	}
	if code, got := c.as(alice, "DELETE", "/api/v1/sessions/"+id+"/participants/bob", ""); code != 200 || got["removed"] != "bob" {
		t.Errorf("removing bob: %d %v", code, got)
	}
	if !ws.until("n", "alice removed you from the session") || !ws.until("end", "") {
		t.Error("bob was not told he was removed, or his place did not end")
	}
	if code, got := c.as(alice, "DELETE", "/api/v1/sessions/"+id+"/participants/bob", ""); code != 404 || got["code"] != "session.participant_not_found" {
		t.Errorf("removing bob again: %d %v", code, got)
	}
	if code, _ := c.as(alice, "DELETE", shares+"/"+asString(link["id"]), ""); code != 200 {
		t.Errorf("ending the link: %d", code)
	}
	if code, got := c.as(alice, "DELETE", shares+"/"+asString(link["id"]), ""); code != 404 || got["code"] != "session.share_not_found" {
		t.Errorf("ending it again: %d %v", code, got)
	}

	entries, _, _ := e.Store.AuditQuery(store.AuditFilter{Limit: 100})
	seen := map[string]bool{}
	for _, a := range entries {
		seen[a.Action] = true
	}
	for _, want := range []string{"ssh_share", "ssh_share_join", "ssh_share_remove", "ssh_share_end"} {
		if !seen[want] {
			t.Errorf("the audit log has no %s", want)
		}
	}
}
