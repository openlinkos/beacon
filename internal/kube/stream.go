package kube

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// exec, attach and port-forward. kubectl asks to upgrade the connection: to WebSocket with one of the
// channel protocols (v5.channel.k8s.io from kubectl 1.30 for exec and attach, and for port-forward from
// 1.31, which tunnels SPDY inside it), or to SPDY/3.1 (older kubectl). Beacon sends the upgrade on to
// the cluster with its own credential, and once the cluster agrees, relays the two connections frame by
// frame: each WebSocket message of an exec or an attach is read for its channel (stdin, stdout, stderr,
// the error channel with the exit status, resizes) and recorded in the session before it passes on.
// SPDY is refused for exec and attach, whose streams Beacon would not record; a port-forward's data is
// not read, so it passes over either, recorded by its metadata (the pod, the ports and the bytes).

// Channel numbers of the channel protocols.
const (
	chanStdin  = 0
	chanStdout = 1
	chanStderr = 2
	chanError  = 3
	chanResize = 4
	chanClose  = 255
)

// maxFrame bounds one WebSocket frame, and maxMessage one message, that Beacon reads.
const (
	maxFrame   = 16 << 20
	maxMessage = 16 << 20
)

// isUpgrade reports whether the request asks to upgrade its connection.
func isUpgrade(r *http.Request) bool {
	if r.Header.Get("Upgrade") == "" {
		return false
	}
	for _, v := range r.Header.Values("Connection") {
		for f := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(f), "upgrade") {
				return true
			}
		}
	}
	return false
}

// sessionKind is the kind of session a pod's subresource opens.
func sessionKind(sub string) string {
	switch sub {
	case "exec":
		return sshgate.KindKubeExec
	case "attach":
		return sshgate.KindKubeAttach
	}
	return sshgate.KindKubePortForward
}

// closer closes both sides of an upgraded request once, whichever asks first.
type closer struct {
	mu     sync.Mutex
	conns  []net.Conn
	closed bool
}

func (c *closer) add(nc net.Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		_ = nc.Close()
		return
	}
	c.conns = append(c.conns, nc)
}

func (c *closer) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for _, nc := range c.conns {
		_ = nc.Close()
	}
}

// upgrade relays an exec, an attach or a port-forward, recorded as a session.
func (c *call) upgrade(w http.ResponseWriter, r *http.Request, path string) {
	proto := strings.ToLower(strings.TrimSpace(r.Header.Get("Upgrade")))
	ws, spdy := proto == "websocket", strings.HasPrefix(proto, "spdy/")
	kind := sessionKind(c.req.Subresource)
	switch {
	case !c.req.Pod():
		c.refuse(w, &refusal{http.StatusBadRequest, "BadRequest", "kube.upgrade",
			"Beacon relays an upgraded connection only for a pod's exec, attach and portforward"})
		return
	case spdy && kind != sshgate.KindKubePortForward:
		c.refuse(w, &refusal{http.StatusBadRequest, "BadRequest", "kube.spdy",
			"Beacon records exec and attach over WebSocket only, which kubectl 1.30 and later use; upgrade kubectl (and leave KUBECTL_REMOTE_COMMAND_WEBSOCKETS on)"})
		return
	case !ws && !spdy:
		c.refuse(w, &refusal{http.StatusBadRequest, "BadRequest", "kube.upgrade", "Beacon relays upgrades to WebSocket or SPDY only"})
		return
	case r.ProtoMajor != 1:
		c.refuse(w, &refusal{http.StatusBadRequest, "BadRequest", "kube.upgrade", "an upgrade comes over HTTP/1.1"})
		return
	}
	shut := &closer{}
	stop := context.AfterFunc(c.ctx, shut.close) // the pause switch, Recheck, the client going
	defer stop()
	defer shut.close()

	backend, br, resp, err := c.dialUpgrade(r, path, shut)
	if err != nil {
		c.rec.Status, c.rec.Error = http.StatusBadGateway, clip(errorText(err), 300)
		c.audit(store.KubeRequestAction)
		writeStatus(w, http.StatusBadGateway, "ServiceUnavailable", "kube.unreachable", "cluster "+c.cluster.Name+" cannot be reached: "+c.rec.Error)
		return
	}
	if resp.StatusCode != http.StatusSwitchingProtocols { // the cluster said no: its answer goes back as it is
		defer func() { _ = resp.Body.Close() }()
		for k, vs := range resp.Header {
			if !responseDropped(k) {
				w.Header()[k] = vs
			}
		}
		c.rec.Status = resp.StatusCode
		w.WriteHeader(resp.StatusCode)
		c.rec.BytesOut = copyFlushing(w, resp.Body, false)
		c.audit(store.KubeRequestAction)
		return
	}
	q := r.URL.Query()
	target := sshgate.KubeTarget{Cluster: c.cluster.Name, Namespace: c.req.Namespace, Pod: c.req.Name, Container: q.Get("container"), Kind: kind,
		TTY: q.Get("tty") == "true" || q.Get("tty") == "1"}
	if kind == sshgate.KindKubeExec {
		target.Command = quoteWords(q["command"])
	}
	sess, err := c.s.d.Gate.OpenKubeSession(c.who, target, shut.close)
	if err != nil {
		c.rec.Status, c.rec.Refused = http.StatusServiceUnavailable, "ssh.evidence_unavailable"
		c.audit(store.KubeRequestAction)
		writeStatus(w, http.StatusServiceUnavailable, "ServiceUnavailable", "ssh.evidence_unavailable", "the session cannot be recorded, so it is not opened: "+err.Error())
		return
	}
	c.rec.Session, c.rec.Status = sess.ID(), http.StatusSwitchingProtocols
	client, crw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		sess.Finish(nil)
		c.rec.Refused = "kube.upgrade"
		c.audit(store.KubeRequestAction)
		writeStatus(w, http.StatusInternalServerError, "InternalError", "kube.upgrade", "the connection cannot be taken over for the stream")
		return
	}
	shut.add(client)
	_ = client.SetDeadline(time.Time{})
	head := resp.Header.Clone()
	head.Del("Sec-Websocket-Extensions")
	head.Del("Set-Cookie")
	var b bytes.Buffer
	b.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
	_ = head.Write(&b)
	b.WriteString("\r\n")
	if _, err := client.Write(b.Bytes()); err != nil {
		shut.close()
	}
	if ports := q["ports"]; kind == sshgate.KindKubePortForward && len(ports) > 0 {
		sess.SetPorts(ports)
	}
	protocol := strings.ToLower(resp.Header.Get("Sec-WebSocket-Protocol"))
	var exit *int
	switch {
	case ws && kind != sshgate.KindKubePortForward:
		exit = c.relayChannels(sess, protocol, crw.Reader, client, br, backend, shut)
	case ws && strings.Contains(protocol, "spdy"): // a port-forward tunnelling SPDY in WebSocket
		c.relayPortForward(sess, crw.Reader, client, br, backend, shut, true)
	default:
		c.relayPortForward(sess, crw.Reader, client, br, backend, shut, false)
	}
	rec := sess.Finish(exit)
	c.rec.BytesIn, c.rec.BytesOut = rec.BytesIn, rec.BytesOut
	c.audit(store.KubeRequestAction)
}

// dialUpgrade sends the upgrade to the cluster over a connection of its own (HTTP/1.1, since HTTP/2
// does not upgrade) and reads its answer.
func (c *call) dialUpgrade(r *http.Request, path string, shut *closer) (net.Conn, *bufio.Reader, *http.Response, error) {
	ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
	defer cancel()
	base := c.cc.base
	addr := base.Host
	if base.Port() == "" {
		addr = net.JoinHostPort(base.Hostname(), "443")
	}
	raw, err := c.cc.dial(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, nil, err
	}
	conf := c.cc.tls.Clone()
	conf.NextProtos = []string{"http/1.1"}
	if conf.ServerName == "" {
		conf.ServerName = base.Hostname()
	}
	tc := tls.Client(raw, conf)
	shut.add(tc)
	if err := tc.HandshakeContext(ctx); err != nil {
		return nil, nil, nil, err
	}
	out := &http.Request{Method: r.Method, URL: c.cc.target(path, r.URL.RawQuery), Header: c.header(r.Header), Host: base.Host,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Body: http.NoBody}
	out.Header.Set("Connection", "Upgrade")
	out.Header.Set("Upgrade", r.Header.Get("Upgrade"))
	if dl, ok := ctx.Deadline(); ok {
		_ = tc.SetDeadline(dl)
	}
	if err := out.Write(tc); err != nil {
		return nil, nil, nil, err
	}
	br := bufio.NewReader(tc)
	resp, err := http.ReadResponse(br, out)
	if err != nil {
		return nil, nil, nil, err
	}
	_ = tc.SetDeadline(time.Time{})
	return tc, br, resp, nil
}

// ---- WebSocket frames

// frame is one WebSocket frame: as it came (Raw, masked if it was) and what it carries.
type frame struct {
	raw     []byte
	fin     bool
	op      byte
	payload []byte
}

// readFrame reads one frame from r.
func readFrame(r *bufio.Reader) (frame, error) {
	var hdr [14]byte
	if _, err := io.ReadFull(r, hdr[:2]); err != nil {
		return frame{}, err
	}
	f := frame{fin: hdr[0]&0x80 != 0, op: hdr[0] & 0x0f}
	masked := hdr[1]&0x80 != 0
	n := uint64(hdr[1] & 0x7f)
	hl := 2
	switch n {
	case 126:
		if _, err := io.ReadFull(r, hdr[2:4]); err != nil {
			return frame{}, err
		}
		n, hl = uint64(binary.BigEndian.Uint16(hdr[2:4])), 4
	case 127:
		if _, err := io.ReadFull(r, hdr[2:10]); err != nil {
			return frame{}, err
		}
		n, hl = binary.BigEndian.Uint64(hdr[2:10]), 10
	}
	if masked {
		if _, err := io.ReadFull(r, hdr[hl:hl+4]); err != nil {
			return frame{}, err
		}
		hl += 4
	}
	if n > maxFrame {
		return frame{}, fmt.Errorf("a WebSocket frame of %d bytes is over Beacon's limit", n)
	}
	f.raw = make([]byte, hl+int(n))
	copy(f.raw, hdr[:hl])
	if _, err := io.ReadFull(r, f.raw[hl:]); err != nil {
		return frame{}, err
	}
	f.payload = f.raw[hl:]
	if masked {
		f.payload = bytes.Clone(f.payload)
		key := hdr[hl-4 : hl]
		for i := range f.payload {
			f.payload[i] ^= key[i%4]
		}
	}
	return f, nil
}

// errUnrecorded stops a stream whose next message was not recorded: the session says why.
var errUnrecorded = errors.New("not recorded")

// pumpFrames copies WebSocket frames from src to dst, handing each whole message (op, data) to message
// before its frames pass: a message it does not record stops the copy. Control frames pass at once.
func pumpFrames(src *bufio.Reader, dst io.Writer, message func(op byte, data []byte) bool) error {
	var held [][]byte
	var op byte
	var msg []byte
	for {
		f, err := readFrame(src)
		if err != nil {
			return err
		}
		if f.op >= 0x8 { // close, ping, pong
			if _, err := dst.Write(f.raw); err != nil {
				return err
			}
			continue
		}
		if f.op != 0 {
			op, msg, held = f.op, msg[:0], held[:0]
		}
		held = append(held, f.raw)
		msg = append(msg, f.payload...)
		if len(msg) > maxMessage {
			return fmt.Errorf("a WebSocket message over %d bytes", maxMessage)
		}
		if !f.fin {
			continue
		}
		if !message(op, msg) {
			return errUnrecorded
		}
		for _, raw := range held {
			if _, err := dst.Write(raw); err != nil {
				return err
			}
		}
		held, msg = held[:0], nil
	}
}

// channelOf reads a channel protocol's message: its channel and its data. The base64 protocols send
// text, the channel as a digit and the data in base64; the others binary, the channel as a byte.
func channelOf(protocol string, op byte, msg []byte) (int, []byte, bool) {
	if len(msg) == 0 {
		return 0, nil, false
	}
	if strings.Contains(protocol, "base64") || op == 0x1 {
		ch := int(msg[0]) - '0'
		data, err := base64.StdEncoding.DecodeString(string(msg[1:]))
		if err != nil {
			return ch, msg[1:], true
		}
		return ch, data, true
	}
	return int(msg[0]), msg[1:], true
}

// relayChannels relays an exec or an attach, recording each message's channel, and returns the exit
// status the cluster reported on the error channel, if any.
func (c *call) relayChannels(sess *sshgate.KubeSession, protocol string, cr *bufio.Reader, client net.Conn, br *bufio.Reader,
	backend net.Conn, shut *closer) *int {
	var mu sync.Mutex
	var exit *int
	fromClient := func(op byte, msg []byte) bool {
		ch, data, ok := channelOf(protocol, op, msg)
		if !ok || len(data) == 0 {
			return true
		}
		switch ch {
		case chanStdin:
			return sess.Input(data)
		case chanResize:
			var size struct{ Width, Height int }
			if json.Unmarshal(data, &size) == nil && size.Width > 0 && size.Height > 0 {
				return sess.Resize(size.Width, size.Height)
			}
		}
		return true
	}
	fromCluster := func(op byte, msg []byte) bool {
		ch, data, ok := channelOf(protocol, op, msg)
		if !ok || len(data) == 0 {
			return true
		}
		switch ch {
		case chanStdout:
			return sess.Output(data, false)
		case chanStderr:
			return sess.Output(data, true)
		case chanError:
			code, text := exitOf(data)
			mu.Lock()
			if code != nil {
				exit = code
			}
			mu.Unlock()
			if text != "" {
				return sess.Output([]byte(text+"\n"), true)
			}
		}
		return true
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		_ = pumpFrames(cr, backend, fromClient)
		shut.close()
	})
	_ = pumpFrames(br, client, fromCluster)
	shut.close()
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	return exit
}

// exitOf reads the error channel: a Status (v4 and v5) with the exit status, or a line of text (the
// first channel protocol). It returns the status, and the text of a failure that is not only an exit
// status.
func exitOf(data []byte) (*int, string) {
	var st struct {
		Status  string `json:"status"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
		Details struct {
			Causes []struct {
				Reason  string `json:"reason"`
				Message string `json:"message"`
			} `json:"causes"`
		} `json:"details"`
	}
	if json.Unmarshal(data, &st) != nil || st.Status == "" {
		return nil, strings.TrimSpace(string(data))
	}
	if st.Status == "Success" {
		return new(0), ""
	}
	for _, cause := range st.Details.Causes {
		if cause.Reason == "ExitCode" {
			return new(atoi(cause.Message)), ""
		}
	}
	return nil, st.Message
}

// counter counts what passes through a writer.
type counter struct {
	w io.Writer
	n *atomic.Int64
}

func (c counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n.Add(int64(n))
	return n, err
}

// relayPortForward relays a port-forward, whose data Beacon does not read, and counts the bytes each
// way. The ports are in the record when the request names them (?ports=); kubectl names them inside its
// SPDY streams (raw, or tunnelled in WebSocket), which pass unread.
func (c *call) relayPortForward(sess *sshgate.KubeSession, cr *bufio.Reader, client net.Conn, br *bufio.Reader, backend net.Conn,
	shut *closer, tunnelled bool) {
	var in, out atomic.Int64
	toCluster := io.Writer(counter{backend, &in})
	var wg sync.WaitGroup
	wg.Go(func() {
		if tunnelled {
			_ = pumpFrames(cr, toCluster, func(byte, []byte) bool { return true })
		} else {
			_, _ = io.Copy(toCluster, cr)
		}
		shut.close()
	})
	_, _ = io.Copy(counter{client, &out}, br)
	shut.close()
	wg.Wait()
	sess.Traffic(in.Load(), out.Load())
}
