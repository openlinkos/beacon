package kube

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// streamCluster answers exec, attach and port-forward as the Kubernetes API server and the kubelet do
// (k8s.io/apimachinery's wsstream over golang.org/x/net/websocket, which this follows line by line):
// the protocol agreed alone says how a message is read, never its kind; each frame is a message of its
// own, a fragment too; every opcode but a close, a ping and a pong is data; reserved bits are passed
// over; and what is no stream of the client's is ignored.
type streamCluster struct {
	protocol string      // the channel protocol it agrees to
	answer   http.Header // more headers of its answer, over the usual ones
	output   []byte      // frames it sends once the stream is open

	mu    sync.Mutex
	paths []string
	raw   bytes.Buffer // what came, as it came
	stdin bytes.Buffer
	sizes []string
}

func (s *streamCluster) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.paths = append(s.paths, r.URL.Path)
	s.mu.Unlock()
	conn, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	h := http.Header{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}, "Sec-Websocket-Accept": {base64.StdEncoding.EncodeToString(sum[:])},
		"Sec-Websocket-Protocol": {s.protocol}}
	for k, vs := range s.answer {
		h[k] = vs
	}
	_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\n")
	_ = h.Write(conn)
	_, _ = io.WriteString(conn, "\r\n")
	_, _ = conn.Write(s.output)
	br := bufio.NewReader(io.TeeReader(brw.Reader, locked{&s.mu, &s.raw}))
	for s.message(br, conn) {
	}
}

type locked struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l locked) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// message reads one frame and does what the cluster does with it; false ends the connection.
func (s *streamCluster) message(br *bufio.Reader, conn net.Conn) bool {
	var hdr [2]byte
	if _, err := io.ReadFull(br, hdr[:]); err != nil {
		return false
	}
	n := uint64(hdr[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		_, _ = io.ReadFull(br, b[:])
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		_, _ = io.ReadFull(br, b[:])
		n = binary.BigEndian.Uint64(b[:]) &^ (1 << 63)
	}
	if hdr[1]&0x80 == 0 { // a client masks
		return false
	}
	var key [4]byte
	_, _ = io.ReadFull(br, key[:])
	msg := make([]byte, n)
	if _, err := io.ReadFull(br, msg); err != nil {
		return false
	}
	for i := range msg {
		msg[i] ^= key[i%4]
	}
	switch hdr[0] & 0x0f {
	case 0x8:
		return false
	case 0x9, 0xa:
		return true
	}
	if len(msg) == 0 {
		return true
	}
	if s.protocol == "v5.channel.k8s.io" && msg[0] == chanClose {
		if len(msg) == 2 && msg[1] == chanStdin {
			_ = writeWSFrame(conn, 0x2, append([]byte{chanError}, `{"metadata":{},"status":"Success"}`...), false)
		}
		return len(msg) == 2
	}
	ch, data := msg[0], msg[1:]
	if strings.Contains(s.protocol, "base64") {
		ch -= '0'
		dst := make([]byte, len(data))
		n, err := base64.StdEncoding.Decode(dst, data)
		if err != nil {
			return true
		}
		data = dst[:n]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch ch {
	case chanStdin:
		s.stdin.Write(data)
	case chanResize:
		s.sizes = append(s.sizes, string(data))
	}
	return true
}

func (s *streamCluster) got() (stdin string, sizes []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stdin.String(), append([]string(nil), s.sizes...)
}

// dialStream opens a stream of pod web-1 through the proxy: sub is the subresource with its query,
// protocols what the client offers.
func (e *env) dialStream(t *testing.T, sub, protocols string) (*wsClient, *http.Response) {
	t.Helper()
	u, _ := url.Parse(e.proxy.URL)
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_, _ = fmt.Fprintf(conn, "GET /k8s/prod/api/v1/namespaces/default/pods/web-1/%s HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nConnection: Upgrade\r\n"+
		"Upgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Protocol: %s\r\n\r\n",
		sub, u.Host, e.agent, protocols)
	br := bufio.NewReader(conn)
	_ = conn.SetReadDeadline(time.Now().Add(testWait))
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &wsClient{conn: conn, br: br}, resp
}

// ended waits until the latest session is filed, and reads its recording: what of kind ("i", "o",
// "r") it holds.
func (e *env) ended(t *testing.T) (store.SessionRecord, func(kind string) string) {
	t.Helper()
	var r store.SessionRecord
	waitFor(t, func() bool {
		if s := e.st.Sessions(1, nil); len(s) == 1 && !s[0].Ended.IsZero() && s[0].RecordingState == store.EvidenceComplete {
			r = s[0]
			return true
		}
		return false
	})
	cast, err := os.ReadFile(filepath.Join(e.dir, r.Recording+".cast"))
	if err != nil {
		t.Fatal(err)
	}
	return r, func(kind string) string {
		var out strings.Builder
		for line := range strings.Lines(string(cast)) {
			var ev []any
			if json.Unmarshal([]byte(line), &ev) == nil && len(ev) == 3 && ev[1] == kind {
				out.WriteString(ev[2].(string))
			}
		}
		return out.String()
	}
}

// piece is a frame as a client may write one, with what the standard forbids too.
func piece(first byte, payload string, masked bool) []byte {
	var b bytes.Buffer
	_ = writeWSFrame(&b, first&0x0f, []byte(payload), masked)
	b.Bytes()[0] = first
	return b.Bytes()
}

func frames(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

const (
	v5         = "v5.channel.k8s.io"
	v4         = "v4.channel.k8s.io"
	v4b64      = "v4.base64.channel.k8s.io"
	fin   byte = 0x80
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// TestExecInputRecorded: whatever a client sends, what reaches the container's standard input is what
// the recording holds, to the byte. A message passes when it can be read one way only; otherwise the
// stream ends there, with nothing of it sent on.
func TestExecInputRecorded(t *testing.T) {
	t.Parallel()
	const cmd = "rm -rf /srv/unseen\n"
	for _, c := range []struct {
		name     string
		protocol string
		send     []byte
		stdin    string // what the container gets
		ends     string // why the stream ends; empty: it stays open
	}{
		{"binary", v5, piece(fin|2, "\x00"+cmd, true), cmd, ""},
		{"binary, v4", v4, piece(fin|2, "\x00"+cmd, true), cmd, ""},
		{"binary, the first protocol", "channel.k8s.io", piece(fin|2, "\x00"+cmd, true), cmd, ""},
		{"binary, none agreed", "", piece(fin|2, "\x00"+cmd, true), cmd, ""},
		// the official Python client writes a string so
		{"text", v5, piece(fin|1, "\x00"+cmd, true), cmd, ""},
		{"text, v4", v4, piece(fin|1, "\x00"+cmd, true), cmd, ""},
		{"text that looks like base64", v5, piece(fin|1, "0"+b64(cmd), true), "", "no channel"},
		{"base64", v4b64, piece(fin|1, "0"+b64(cmd), true), cmd, ""},
		{"base64, the first protocol", "base64.channel.k8s.io", piece(fin|1, "0"+b64(cmd), true), cmd, ""},
		{"base64 in a binary frame", v4b64, piece(fin|2, "0"+b64(cmd), true), cmd, ""},
		{"base64 over several lines", v4b64, piece(fin|1, "0"+b64(cmd)[:8]+"\r\n"+b64(cmd)[8:], true), cmd, ""},
		{"base64 without its padding", v4b64, piece(fin|1, "0"+strings.TrimRight(b64("ls\n?"), "="), true), "", "not base64"},
		{"base64 of another alphabet", v4b64, piece(fin|1, "0"+base64.URLEncoding.EncodeToString([]byte("ls ~/???>\n")), true), "", "not base64"},
		{"plain text for base64", v4b64, piece(fin|1, "0"+cmd, true), "", "not base64"},
		{"a byte for a digit", v4b64, piece(fin|1, "\x00"+b64(cmd), true), "", "no channel"},

		{"fragments", v5, frames(piece(2, "\x00rm -rf", true), piece(0, " /srv", true), piece(fin, "/unseen\n", true)), cmd, ""},
		{"a fragment that starts as input", v5, frames(piece(2, "\x00echo ", true), piece(fin, "\x00"+cmd, true)), "echo \x00" + cmd, ""},
		{"input behind another channel", v5, frames(piece(2, "\x05x", true), piece(fin, "\x00"+cmd, true)), "", "no channel"},
		{"input behind a size", v5, frames(piece(2, "\x04{}", true), piece(fin, "\x00"+cmd, true)), "", ""},
		{"input behind nothing", v5, frames(piece(2, "", true), piece(fin, "\x00"+cmd, true)), cmd, ""},
		{"a ping between fragments", v5, frames(piece(2, "\x00rm -rf", true), piece(fin|9, "\x00"+cmd, true), piece(fin, " /srv/unseen\n", true)), cmd, ""},
		{"a continuation of nothing", v5, piece(fin, "\x00"+cmd, true), "", "continues nothing"},
		{"a message inside a message", v5, frames(piece(2, "\x00a", true), piece(fin|2, "\x00"+cmd, true)), "", "inside another"},
		{"a message never finished", v5, frames(piece(2, "\x00"+cmd, true), piece(fin|8, "", true)), "", ""},

		{"opcode 3", v5, piece(fin|3, "\x00"+cmd, true), "", "opcode 3"},
		{"opcode 7", v5, piece(fin|7, "\x00"+cmd, true), "", "opcode 7"},
		{"opcode 11", v5, piece(fin|0xb, "\x00"+cmd, true), "", "opcode 11"},
		{"opcode 15", v5, piece(fin|0xf, "\x00"+cmd, true), "", "opcode 15"},
		{"compressed", v5, piece(fin|0x40|2, "\x00"+cmd, true), "", "reserved bit"},
		{"a control frame in fragments", v5, frames(piece(9, "\x00", true), piece(fin, "\x00"+cmd, true)), "", "control frame"},
		{"a control frame too long", v5, piece(fin|9, strings.Repeat("x", 126), true), "", "control frame"},
		{"unmasked", v5, piece(fin|2, "\x00"+cmd, false), "", "masked"},
		{"after a close", v5, frames(piece(fin|8, "\x03\xe8", true), piece(fin|2, "\x00"+cmd, true)), "", "after its close"},

		{"on standard output", v5, piece(fin|2, "\x01"+cmd, true), "", "no channel"},
		{"on the error channel", v5, piece(fin|2, "\x03"+cmd, true), "", "no channel"},
		{"on channel 5", v5, piece(fin|2, "\x05"+cmd, true), "", "no channel"},
		{"a close with more", v5, piece(fin|2, "\xff\x00"+cmd, true), "", "no channel"},
		{"a close where there is none", v4, piece(fin|2, "\xff\x00", true), "", "no channel"},
		{"nothing", v5, frames(piece(fin|2, "", true), piece(fin|2, "\x00", true)), "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := setup(t)
			cl := &streamCluster{protocol: c.protocol}
			e.api.setStream(cl.serve)
			ws, resp := e.dialStream(t, "exec?command=sh&stdin=true&stdout=true&stderr=true", c.protocol)
			if resp.StatusCode != http.StatusSwitchingProtocols {
				t.Fatalf("upgrade: %d", resp.StatusCode)
			}
			_, _ = ws.conn.Write(c.send)
			if c.ends == "" { // it is open: the next message passes
				next := "\x00after\n"
				if strings.Contains(c.protocol, "base64") {
					next = "0" + b64("after\n")
				}
				if c.name != "a message never finished" {
					_, _ = ws.conn.Write(piece(fin|2, next, true))
					waitFor(t, func() bool { in, _ := cl.got(); return strings.HasSuffix(in, "after\n") })
					c.stdin += "after\n"
				}
			} else {
				_, _, _ = ws.read() // Beacon ends it
			}
			_ = ws.conn.Close()
			r, recorded := e.ended(t)
			stdin, sizes := cl.got()
			if stdin != c.stdin {
				t.Errorf("the container got %q, not %q", stdin, c.stdin)
			}
			if in := recorded("i"); in != stdin {
				t.Errorf("the container got %q; the recording has %q", stdin, in)
			}
			if len(sizes) > 0 {
				t.Errorf("the cluster got sizes that are none: %q", sizes)
			}
			if r.BytesIn != int64(len(stdin)) {
				t.Errorf("%d bytes in, on record %d", len(stdin), r.BytesIn)
			}
			waitFor(t, func() bool { return len(e.kubeEntries(t, store.KubeRequestAction)) == 1 })
			if got := e.kubeEntries(t, store.KubeRequestAction)[0].Kube.Error; (got == "") != (c.ends == "") || !strings.Contains(got, c.ends) {
				t.Errorf("the request's record says %q, not %q", got, c.ends)
			}
		})
	}
}

// taken is a recording that takes everything.
type taken struct {
	in, out bytes.Buffer
	sizes   []string
}

func (r *taken) Input(p []byte) bool { r.in.Write(p); return true }
func (r *taken) Output(p []byte, _ bool) bool {
	r.out.Write(p)
	return true
}
func (r *taken) Resize(cols, rows int) bool {
	r.sizes = append(r.sizes, fmt.Sprintf(`{"Width":%d,"Height":%d}`, cols, rows))
	return true
}

// FuzzExecInput: no bytes a client can send reach a container unrecorded, whatever the protocol.
func FuzzExecInput(f *testing.F) {
	for _, seed := range [][]byte{
		piece(fin|1, "\x00ls\n", true), piece(fin|1, "0"+b64("ls\n"), true), piece(fin|0xb, "\x00ls\n", true),
		frames(piece(2, "\x05x", true), piece(fin, "\x00ls\n", true)), frames(piece(2, "\x00l", true), piece(fin|9, "\x00x", true), piece(fin, "s\n", true)),
		frames(piece(fin|2, "\x04{\"Width\":80,\"Height\":24}", true), piece(fin|2, "\xff\x00", true), piece(fin|2, "\x00"+strings.Repeat("x", 300), true)),
		frames(piece(fin|8, "", true), piece(fin|2, "\x00ls\n", true)),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, sent []byte) {
		for name, p := range channelProtocols {
			var rec taken
			var passed bytes.Buffer
			_ = p.relayInput(&rec, bufio.NewReader(bytes.NewReader(sent)), func(op byte, payload []byte) error { return writeFrame(&passed, op, payload, true) })
			cl := &streamCluster{protocol: name}
			client, cluster := net.Pipe()
			go func() { _, _ = io.Copy(io.Discard, client) }()
			for br := bufio.NewReader(&passed); cl.message(br, cluster); {
			}
			_ = cluster.Close()
			_ = client.Close()
			if in, _ := cl.got(); in != rec.in.String() || strings.Join(cl.sizes, "") != strings.Join(rec.sizes, "") {
				t.Errorf("%q: the cluster got %q %q; the recording has %q %q", name, in, cl.sizes, rec.in.String(), rec.sizes)
			}
		}
	})
}

// TestExecSizes: the cluster gets the sizes the recording has, and no other: one it cannot read as a
// size, or that names two, does not pass.
func TestExecSizes(t *testing.T) {
	t.Parallel()
	e := setup(t)
	cl := &streamCluster{protocol: v5}
	e.api.setStream(cl.serve)
	ws, _ := e.dialStream(t, "exec?command=sh&stdin=true&stdout=true&tty=true", v5)
	for _, size := range []string{`{"Width":100,"Height":30}`, `{"Width":0,"Height":0}`, `{"Width":70000,"Height":30}`, `{"Width":-1,"Height":30}`,
		`{"Width":1,"Height":1}{"Width":2,"Height":2}`, `{"Wid`, `th":3,"Height":3}`, "{\"width\":120,\"width\":90,\"height\":40}\n"} {
		ws.send(t, chanResize, size)
	}
	ws.send(t, chanStdin, "x")
	waitFor(t, func() bool { in, _ := cl.got(); return in == "x" })
	_ = ws.conn.Close()
	_, recorded := e.ended(t)
	_, sizes := cl.got()
	if got := strings.Join(sizes, " "); got != `{"Width":100,"Height":30} {"Width":90,"Height":40}` || recorded("r") != "100x3090x40" {
		t.Fatalf("the cluster got %s; the recording has %s", got, recorded("r"))
	}
}

// TestExecOutputRecorded: what a client is shown of a container's output is what the recording holds.
func TestExecOutputRecorded(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		protocol string
		send     []byte
		shown    string
		ends     string
	}{
		{"binary", v5, piece(fin|2, "\x01out\n", false), "out\n", ""},
		{"text", v5, piece(fin|1, "\x02err\n", false), "err\n", ""},
		{"base64", v4b64, piece(fin|1, "1"+b64("out\n"), false), "out\n", ""},
		{"a fragment that starts as output", v5, frames(piece(2, "\x01a", false), piece(fin, "\x01b\n", false)), "a\x01b\n", ""},
		{"output behind another channel", v5, frames(piece(2, "\x05a", false), piece(fin, "\x01hidden\n", false)), "", "no channel"},
		{"opcode 11", v5, piece(fin|0xb, "\x01hidden\n", false), "", "opcode 11"},
		{"masked", v5, piece(fin|2, "\x01hidden\n", true), "", "masked"},
		{"not base64", v4b64, piece(fin|1, "1hidden\n", false), "", "not base64"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := setup(t)
			cl := &streamCluster{protocol: c.protocol, output: c.send}
			e.api.setStream(cl.serve)
			ws, resp := e.dialStream(t, "exec?command=sh&stdin=true&stdout=true&stderr=true", c.protocol)
			if resp.StatusCode != http.StatusSwitchingProtocols {
				t.Fatalf("upgrade: %d", resp.StatusCode)
			}
			shown := ""
			if c.ends == "" {
				_ = ws.conn.SetReadDeadline(time.Now().Add(testWait))
				f, err := readFrame(ws.br)
				if err != nil {
					t.Fatal(err)
				}
				if !f.fin || (f.op == 0x1) != strings.Contains(c.protocol, "base64") {
					t.Errorf("a frame with opcode %d, whole: %v", f.op, f.fin)
				}
				shown = string(f.payload[1:])
				if f.op == 0x1 {
					b, _ := base64.StdEncoding.DecodeString(shown)
					shown = string(b)
				}
			} else if ch, data, err := ws.read(); err == nil {
				t.Errorf("the client got %d %q", ch, data)
			}
			_ = ws.conn.Close()
			_, recorded := e.ended(t)
			if shown != c.shown || recorded("o")+recorded("e") != c.shown {
				t.Errorf("shown %q, recorded %q, sent %q", shown, recorded("o")+recorded("e"), c.shown)
			}
			waitFor(t, func() bool { return len(e.kubeEntries(t, store.KubeRequestAction)) == 1 })
			if got := e.kubeEntries(t, store.KubeRequestAction)[0].Kube.Error; (got == "") != (c.ends == "") || !strings.Contains(got, c.ends) {
				t.Errorf("the request's record says %q, not %q", got, c.ends)
			}
		})
	}
}

// TestExecProtocolUnknown: an answer of the cluster's whose messages Beacon could not read opens no
// stream: the client gets a refusal in place of the upgrade, and no session starts.
func TestExecProtocolUnknown(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		protocol string
		answer   http.Header
	}{
		{"a protocol of tomorrow", "v6.channel.k8s.io", nil},
		{"a port-forward's", "SPDY/3.1+portforward.k8s.io", nil},
		{"two at once", v5, http.Header{"Sec-Websocket-Protocol": {v5, v4b64}}},
		{"compression", v5, http.Header{"Sec-Websocket-Extensions": {"permessage-deflate"}}},
		{"SPDY", v5, http.Header{"Upgrade": {"SPDY/3.1"}, "Sec-Websocket-Protocol": nil}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := setup(t)
			cl := &streamCluster{protocol: c.protocol, answer: c.answer}
			e.api.setStream(cl.serve)
			_, resp := e.dialStream(t, "exec?command=sh&stdin=true&stdout=true", v5+", "+c.protocol)
			if resp.StatusCode != http.StatusBadGateway || resp.Header.Get("X-Beacon-Code") != "kube.upgrade" {
				t.Fatalf("%d %v", resp.StatusCode, resp.Header)
			}
			if s := e.st.Sessions(1, nil); len(s) != 0 {
				t.Fatalf("a session started: %+v", s)
			}
		})
	}
}

// TestStreamPath: only the plain path of a pod's stream is upgraded. A path that something before the
// cluster could read as another (a port-forward here, whose data is not recorded, an exec there) is not.
func TestStreamPath(t *testing.T) {
	t.Parallel()
	e := setup(t)
	cl := &streamCluster{protocol: v5}
	e.api.setStream(cl.serve)
	for _, sub := range []string{"portforward/%2e%2e/exec", "portforward%2F..%2Fexec", "portforward/exec", "exec/", "%2Fexec", "portforward%3F/exec",
		"portforward%00/exec", "portforward%252F..%252Fexec"} {
		_, resp := e.dialStream(t, sub+"?command=sh&stdin=true&stdout=true", v5)
		if resp.StatusCode != http.StatusBadRequest || resp.Header.Get("X-Beacon-Code") != "kube.upgrade" {
			t.Errorf("%s: %d %v", sub, resp.StatusCode, resp.Header)
		}
	}
	for _, sub := range []string{"portforward/../exec", "portforward/./../exec", "/exec"} { // tidied before it comes here
		if _, resp := e.dialStream(t, sub+"?command=sh&stdin=true&stdout=true", v5); resp.StatusCode != http.StatusTemporaryRedirect {
			t.Errorf("%s: %d %v", sub, resp.StatusCode, resp.Header)
		}
	}
	if len(cl.paths) > 0 {
		t.Errorf("the cluster was asked for %q", cl.paths)
	}
}

// TestAttachTerminal: for an attach the cluster goes by the container's own terminal, whatever the
// request says. What is typed is left out of the recording only where the container has one, and so
// echoes it: a pod that cannot be read counts as having none.
func TestAttachTerminal(t *testing.T) {
	t.Parallel()
	pod := `{"kind":"Pod","spec":{"containers":[{"name":"app","stdin":true},{"name":"shell","stdin":true,"tty":true}],` +
		`"initContainers":[{"name":"init","tty":true}],"ephemeralContainers":[{"name":"debug","stdin":true,"tty":true},{"name":"probe","stdin":true}]}}`
	for _, c := range []struct {
		name, sub, pod string
		held           bool // the input is in the recording
	}{
		{"no terminal", "attach?container=app&stdin=true&stdout=true&tty=true", pod, true},
		{"a terminal", "attach?container=shell&stdin=true&stdout=true&tty=true", pod, false},
		{"an init container's", "attach?container=init&stdin=true&stdout=true&tty=true", pod, false},
		{"an ephemeral container's", "attach?container=debug&stdin=true&stdout=true&tty=true", pod, false},
		{"an ephemeral container without", "attach?container=probe&stdin=true&stdout=true&tty=true", pod, true},
		{"no such container", "attach?container=gone&stdin=true&stdout=true&tty=true", pod, true},
		{"none named among several", "attach?stdin=true&stdout=true&tty=true", pod, true},
		{"the only one", "attach?stdin=true&stdout=true&tty=true", `{"kind":"Pod","spec":{"containers":[{"name":"shell","tty":true}]}}`, false},
		{"a pod that cannot be read", "attach?container=shell&stdin=true&stdout=true&tty=true", "", true},
		{"not asked for", "attach?container=shell&stdin=true&stdout=true", pod, true},
		{"an exec's own", "exec?command=sh&stdin=true&stdout=true&tty=true", "", false},
		{"an exec's own, as the cluster reads it", "exec?command=sh&stdin=true&stdout=true&tty=yes", "", false},
		{"an exec's own, refused", "exec?command=sh&stdin=true&stdout=true&tty=False&tty=true", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := setup(t)
			cl := &streamCluster{protocol: v5}
			e.api.setStream(cl.serve)
			e.api.setPod(c.pod)
			ws, resp := e.dialStream(t, c.sub, v5)
			if resp.StatusCode != http.StatusSwitchingProtocols {
				t.Fatalf("upgrade: %d", resp.StatusCode)
			}
			ws.send(t, chanStdin, "typed\n")
			waitFor(t, func() bool { in, _ := cl.got(); return in == "typed\n" })
			_ = ws.conn.Close()
			_, recorded := e.ended(t)
			if held := recorded("i") == "typed\n"; held != c.held {
				t.Fatalf("the recording has the input: %v", held)
			}
			e.noCredential(t)
		})
	}
}

// emptyFrames is an endless run of empty continuation frames, not the last of their message, which
// looks at the memory in use before it ends.
type emptyFrames struct {
	left int
	heap uint64
}

func (e *emptyFrames) Read(p []byte) (int, error) {
	if e.left <= 0 {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		e.heap = m.HeapAlloc
		return 0, io.EOF
	}
	n := min(len(p), e.left) &^ 1
	clear(p[:n])
	e.left -= n
	return n, nil
}

// TestEmptyFrames: frames that carry nothing take no memory, however many come.
func TestEmptyFrames(t *testing.T) { // not beside others: it reads what memory the whole process has taken
	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	flood := &emptyFrames{left: 20 << 20}
	m := messages{r: bufio.NewReader(io.MultiReader(bytes.NewReader([]byte{0x02, 0x00}), flood)), control: func(byte, []byte) error { return nil }}
	msg, err := m.next()
	if err == nil {
		t.Fatalf("a message of %d bytes", len(msg))
	}
	if grown := int64(flood.heap) - int64(before.HeapAlloc); grown > 4<<20 {
		t.Fatalf("%d MiB of empty frames hold %d MiB", 20, grown>>20)
	}
	runtime.KeepAlive(m)
}

// TestPortForwardTunnel: a port-forward in WebSocket passes as it comes, frame for frame, none held
// back until its message ends.
func TestPortForwardTunnel(t *testing.T) {
	t.Parallel()
	e := setup(t)
	cl := &streamCluster{protocol: "SPDY/3.1+portforward.k8s.io"}
	e.api.setStream(cl.serve)
	ws, resp := e.dialStream(t, "portforward?ports=80", "SPDY/3.1+portforward.k8s.io")
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade: %d", resp.StatusCode)
	}
	sent := frames(piece(2, "\x80\x03\x00\x01", true), piece(0, "syn", true))
	_, _ = ws.conn.Write(sent)
	waitFor(t, func() bool {
		cl.mu.Lock()
		defer cl.mu.Unlock()
		return bytes.Equal(cl.raw.Bytes(), sent)
	})
	_ = ws.conn.Close()
	waitFor(t, func() bool { s := e.st.Sessions(1, nil); return len(s) == 1 && !s[0].Ended.IsZero() })
	if r := e.st.Sessions(1, nil)[0]; r.Kind != sshgate.KindKubePortForward || r.BytesIn != int64(len(sent)) {
		t.Fatalf("the session: %+v", r)
	}
}
