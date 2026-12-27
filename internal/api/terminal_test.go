package api

import (
	"bufio"
	"bytes"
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
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// The opcodes the terminal's test writes.
const (
	wsOpText   = 0x1
	wsOpBinary = 0x2
)

// TestMachineTerminal: the browser terminal opens only for a person's console session from Beacon's own
// pages with its CSRF secret, and then runs a recorded shell on the machine.
func TestMachineTerminal(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("interactive shell test uses POSIX sh")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not found")
	}
	e := testutil.New(t)

	ca := testutil.Signer(t)
	targetHostKey := testutil.Signer(t)
	sshdAddr := startTestSSHD(t, ca.PublicKey(), targetHostKey)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: testutil.Signer(t), CA: ca, Dir: t.TempDir(), Keep: time.Hour, Lang: i18n.EN, LocalMachines: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutMachine(store.Machine{
		Name:    "edge-1",
		Address: sshdAddr,
		User:    "beacon",
		HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(targetHostKey.PublicKey()))),
	}); err != nil {
		t.Fatal(err)
	}
	code, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	acc, err := e.Store.Join(code, "alice", "Alice", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	sessID, sess, err := e.Store.CreateAccountSession(acc, time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}

	srv := &Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default()}
	mux := http.NewServeMux()
	srv.Register(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// 1. Unauthenticated request is rejected with 401.
	res, err := http.Get(ts.URL + "/api/v1/machines/edge-1/terminal")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", res.StatusCode)
	}
	if code, out := (client{t, ts}).do("GET", "/api/v1/machines/edge-1/terminal", agentToken(t, e, "admin", "alice", store.PresetOwner, store.AllAccess()), ""); code != 403 || out["code"] != "auth.person_required" {
		t.Errorf("an agent's terminal: %d %v", code, out)
	}

	// 2. Missing CSRF token or cross-origin Origin header is rejected with 403.
	for _, tc := range []struct {
		name   string
		csrf   string
		origin string
	}{
		{"missing csrf", "", ts.URL},
		{"wrong csrf", "bogus", ts.URL},
		{"cross origin", sess.CSRF, "https://evil.example.com"},
	} {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/machines/edge-1/terminal?csrf="+url.QueryEscape(tc.csrf), nil)
		req.AddCookie(&http.Cookie{Name: ConsoleCookie, Value: sessID})
		req.Header.Set("Origin", tc.origin)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s: expected 403, got %d", tc.name, resp.StatusCode)
		}
	}

	// 3. Valid WebSocket upgrade runs an interactive CA-certified shell and records it.
	u, _ := url.Parse(ts.URL)
	conn, err := net.DialTimeout("tcp", u.Host, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	wsKey := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	handshake := "GET /api/v1/machines/edge-1/terminal?csrf=" + url.QueryEscape(sess.CSRF) + "&cols=100&rows=30 HTTP/1.1\r\n" +
		"Host: " + u.Host + "\r\n" +
		"Origin: " + ts.URL + "\r\n" +
		"Cookie: " + ConsoleCookie + "=" + sessID + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Version: 13\r\n" +
		"Sec-WebSocket-Key: " + wsKey + "\r\n\r\n"
	if _, err := conn.Write([]byte(handshake)); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101 Switching Protocols") {
		t.Fatalf("expected 101 Switching Protocols, got %q (%v)", statusLine, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}

	writeMaskedFrame := func(op byte, payload []byte) {
		t.Helper()
		mask := [4]byte{0x12, 0x34, 0x56, 0x78}
		var frame bytes.Buffer
		frame.WriteByte(0x80 | op)
		frame.WriteByte(0x80 | byte(len(payload)))
		frame.Write(mask[:])
		for i, b := range payload {
			frame.WriteByte(b ^ mask[i&3])
		}
		if _, err := conn.Write(frame.Bytes()); err != nil {
			t.Fatal(err)
		}
	}

	readServerFrame := func() (byte, []byte, error) {
		var hdr [2]byte
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return 0, nil, err
		}
		op := hdr[0] & 0x0F
		length := int(hdr[1] & 0x7F)
		switch length {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(br, ext[:]); err != nil {
				return 0, nil, err
			}
			length = int(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(br, ext[:]); err != nil {
				return 0, nil, err
			}
			length = int(binary.BigEndian.Uint64(ext[:]))
		}
		buf := make([]byte, length)
		if length > 0 {
			if _, err := io.ReadFull(br, buf); err != nil {
				return 0, nil, err
			}
		}
		return op, buf, nil
	}

	// Send resize + command + exit.
	writeMaskedFrame(wsOpText, []byte(`{"type":"resize","cols":120,"rows":36}`))
	writeMaskedFrame(wsOpBinary, []byte("echo ws-jump-host-ok\nexit 0\n"))

	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	var gotReady, gotExit bool
	var outText strings.Builder
	for !gotExit {
		op, payload, err := readServerFrame()
		if err != nil {
			t.Fatalf("readServerFrame failed (ready=%v out=%q): %v", gotReady, outText.String(), err)
		}
		switch op {
		case wsOpBinary:
			outText.Write(payload)
		case wsOpText:
			var msg terminalServerMessage
			if json.Unmarshal(payload, &msg) == nil {
				switch msg.Type {
				case "ready":
					gotReady = msg.SessionID != "" && msg.Machine == "edge-1"
				case "exit":
					gotExit = true
				case "error":
					t.Fatalf("terminal server returned error: %s", msg.Error)
				}
			}
		}
	}
	if !gotReady || !strings.Contains(outText.String(), "ws-jump-host-ok") {
		t.Fatalf("missing ready (%v) or output (%q)", gotReady, outText.String())
	}
}

func startTestSSHD(t *testing.T, ca ssh.PublicKey, hostKey ssh.Signer) string {
	t.Helper()
	checker := &ssh.CertChecker{
		IsUserAuthority: func(k ssh.PublicKey) bool {
			return bytes.Equal(k.Marshal(), ca.Marshal())
		},
	}
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(c ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			return checker.Authenticate(c, k)
		},
	}
	cfg.AddHostKey(hostKey)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				defer func() { _ = sc.Close() }()
				go ssh.DiscardRequests(reqs)
				for nch := range chans {
					if nch.ChannelType() != "session" {
						_ = nch.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, chReqs, err := nch.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer func() { _ = ch.Close() }()
						for r := range chReqs {
							switch r.Type {
							case "pty-req", "window-change":
								if r.WantReply {
									_ = r.Reply(true, nil)
								}
							case "exec":
								var p struct{ Command string }
								_ = ssh.Unmarshal(r.Payload, &p)
								if r.WantReply {
									_ = r.Reply(true, nil)
								}
								cmd := exec.Command("sh", "-c", p.Command)
								stdinPipe, err := cmd.StdinPipe()
								if err != nil {
									return
								}
								cmd.Stdout = ch
								cmd.Stderr = ch
								if err := cmd.Start(); err != nil {
									_ = stdinPipe.Close()
									return
								}
								go func() {
									_, _ = io.Copy(stdinPipe, ch)
									_ = stdinPipe.Close()
								}()
								code := 0
								if runErr := cmd.Wait(); runErr != nil {
									code = 1
								}
								_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(code)}))
								return
							default:
								if r.WantReply {
									_ = r.Reply(false, nil)
								}
							}
						}
					}()
				}
			}(nc)
		}
	}()
	return ln.Addr().String()
}
