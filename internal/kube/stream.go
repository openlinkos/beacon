package kube

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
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
// the cluster with its own credential, and once the cluster agrees, relays the two connections: each
// message of an exec or an attach is read for its channel (stdin, stdout, stderr, the error channel with
// the exit status, resizes) and recorded in the session before it passes on. SPDY is refused for exec
// and attach, whose streams Beacon would not record; a port-forward's data is not read, so it passes
// over either, recorded by its metadata (the pod, the ports and the bytes).
//
// Nothing of an exec or an attach reaches the other side but what was recorded. What passes is a new
// frame, whole, made from what Beacon read, never the frames that came: a cluster may read those
// otherwise. The API server (k8s.io/apimachinery's wsstream over golang.org/x/net/websocket) goes by the
// protocol agreed and never by a frame's kind, takes each fragment for a message of its own and an
// opcode it does not know for data. What can be read in more ways than one ends the stream.

// Channel numbers of the channel protocols.
const (
	chanStdin  = 0
	chanStdout = 1
	chanStderr = 2
	chanError  = 3
	chanResize = 4
	chanClose  = 255
)

// maxFrame bounds one WebSocket frame, and maxMessage one message, that Beacon reads and holds.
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
	case !plainStreamPath(c.req):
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

	// What is typed into a terminal is not recorded, since the terminal echoes what of it may be seen.
	// An exec has the terminal it asks for; for an attach the cluster goes by the container.
	terminal := asksTerminal(r.URL.Query())
	if terminal && kind == sshgate.KindKubeAttach {
		terminal = c.containerTerminal(r)
	}
	backend, br, resp, err := c.dialUpgrade(r, path, shut)
	if err != nil {
		c.rec.Status, c.rec.Error = http.StatusBadGateway, clip(errorText(err), 300)
		c.audit(store.KubeRequestAction)
		c.door.answer(w, http.StatusBadGateway, "ServiceUnavailable", "kube.unreachable", "cluster "+c.cluster.Name+" cannot be reached: "+c.rec.Error)
		return
	}
	if resp.StatusCode != http.StatusSwitchingProtocols { // the cluster said no: its answer goes back as it is
		defer func() { _ = resp.Body.Close() }()
		c.passHeader(w, resp.Header)
		c.rec.Status = resp.StatusCode
		w.WriteHeader(resp.StatusCode)
		c.rec.BytesOut = copyFlushing(w, resp.Body, false)
		c.audit(store.KubeRequestAction)
		return
	}
	var protocol channelProtocol
	if kind != sshgate.KindKubePortForward {
		if protocol, err = agreed(resp.Header); err != nil {
			c.refuse(w, &refusal{http.StatusBadGateway, "ServiceUnavailable", "kube.upgrade", "cluster " + c.cluster.Name + " " + err.Error()})
			return
		}
	}
	q := r.URL.Query()
	target := sshgate.KubeTarget{Cluster: c.cluster.Name, Namespace: c.req.Namespace, Pod: c.req.Name, Container: q.Get("container"), Kind: kind,
		TTY: terminal}
	if kind == sshgate.KindKubeExec {
		target.Command = quoteWords(q["command"])
	}
	sess, err := c.s.d.Gate.OpenKubeSession(c.who, target, shut.close)
	if err != nil {
		c.rec.Status, c.rec.Refused = http.StatusServiceUnavailable, "ssh.evidence_unavailable"
		c.audit(store.KubeRequestAction)
		c.door.answer(w, http.StatusServiceUnavailable, "ServiceUnavailable", "ssh.evidence_unavailable", "the session cannot be recorded, so it is not opened: "+err.Error())
		return
	}
	c.rec.Session, c.rec.Status = sess.ID(), http.StatusSwitchingProtocols
	client, crw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		sess.Finish(nil)
		c.rec.Refused = "kube.upgrade"
		c.audit(store.KubeRequestAction)
		c.door.answer(w, http.StatusInternalServerError, "InternalError", "kube.upgrade", "the connection cannot be taken over for the stream")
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
	var exit *int
	if kind == sshgate.KindKubePortForward {
		c.relayPortForward(sess, crw.Reader, client, br, backend, shut)
	} else {
		exit = c.relayChannels(sess, protocol, crw.Reader, client, br, backend, shut)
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

// plainStreamPath reports whether r is to a pod's exec, attach or portforward by its plain path and
// nothing more: a path with more in it (.../portforward/../exec) may be one stream to Beacon and, once
// something on the way has tidied it, another to the cluster.
func plainStreamPath(r Request) bool {
	return r.Pod() && dnsLabel.MatchString(r.Namespace) && dnsSubdomain.MatchString(r.Name) &&
		r.Path == "/api/v1/namespaces/"+r.Namespace+"/pods/"+r.Name+"/"+r.Subresource
}

// asksTerminal reports whether an exec or an attach asks for a terminal, as the API server reads its
// query: any value but 0 and false does.
func asksTerminal(q url.Values) bool {
	v := q["tty"]
	return len(v) > 0 && v[0] != "0" && !strings.EqualFold(v[0], "false")
}

// containerTerminal reports whether the container an attach names has a terminal, which it has from its
// start on or never: the pod says so. A pod that cannot be read, or that has no such container, counts
// as one without.
func (c *call) containerTerminal(r *http.Request) bool {
	ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer cancel()
	req := (&http.Request{Method: http.MethodGet, URL: c.cc.target("/api/v1/namespaces/"+c.req.Namespace+"/pods/"+c.req.Name, ""),
		Header: c.header(http.Header{"Accept": {"application/json"}, "User-Agent": r.Header["User-Agent"]})}).WithContext(ctx)
	resp, err := c.cc.transport.RoundTrip(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	type container struct {
		Name string `json:"name"`
		TTY  bool   `json:"tty"`
	}
	var pod struct {
		Spec struct {
			Containers          []container `json:"containers"`
			InitContainers      []container `json:"initContainers"`
			EphemeralContainers []container `json:"ephemeralContainers"`
		} `json:"spec"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, maxMessage)).Decode(&pod) != nil {
		return false
	}
	name := r.URL.Query().Get("container")
	if name == "" { // the cluster takes the pod's only container, and asks for a name otherwise
		return len(pod.Spec.Containers) == 1 && pod.Spec.Containers[0].TTY
	}
	for _, of := range [][]container{pod.Spec.Containers, pod.Spec.InitContainers, pod.Spec.EphemeralContainers} {
		for _, k := range of {
			if k.Name == name {
				return k.TTY
			}
		}
	}
	return false
}

// ---- WebSocket frames

// Opcodes of RFC 6455, and the most a control frame carries.
const (
	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xa

	maxControl = 125
)

// violation is what one side sent that Beacon does not relay, in words: the stream ends there.
type violation string

func (v violation) Error() string { return string(v) }

// errUnrecorded stops a stream whose next message was not recorded: the session says why.
var errUnrecorded = errors.New("not recorded")

// frame is one WebSocket frame, unmasked.
type frame struct {
	fin     bool
	op      byte
	masked  bool
	payload []byte
}

// readFrame reads one frame from r.
func readFrame(r *bufio.Reader) (frame, error) {
	var hdr [8]byte
	if _, err := io.ReadFull(r, hdr[:2]); err != nil {
		return frame{}, err
	}
	if hdr[0]&0x70 != 0 { // an extension's, which Beacon never agrees to: compressed data, for one
		return frame{}, violation("a frame with a reserved bit set")
	}
	f := frame{fin: hdr[0]&0x80 != 0, op: hdr[0] & 0x0f, masked: hdr[1]&0x80 != 0}
	n := uint64(hdr[1] & 0x7f)
	switch n {
	case 126:
		if _, err := io.ReadFull(r, hdr[:2]); err != nil {
			return frame{}, err
		}
		n = uint64(binary.BigEndian.Uint16(hdr[:2]))
	case 127:
		if _, err := io.ReadFull(r, hdr[:8]); err != nil {
			return frame{}, err
		}
		n = binary.BigEndian.Uint64(hdr[:8])
	}
	if n > maxFrame {
		return frame{}, violation(fmt.Sprintf("a frame of %d bytes, over the limit of %d", n, maxFrame))
	}
	var key [4]byte
	if f.masked {
		if _, err := io.ReadFull(r, key[:]); err != nil {
			return frame{}, err
		}
	}
	f.payload = make([]byte, n)
	if _, err := io.ReadFull(r, f.payload); err != nil {
		return frame{}, err
	}
	if f.masked {
		for i := range f.payload {
			f.payload[i] ^= key[i%4]
		}
	}
	return f, nil
}

// writeFrame writes one whole frame, masked as a client's are or not, as a server's.
func writeFrame(w io.Writer, op byte, payload []byte, mask bool) error {
	b := make([]byte, 0, 14+len(payload))
	b = append(b, 0x80|op)
	switch n := len(payload); {
	case n < 126:
		b = append(b, byte(n))
	case n < 1<<16:
		b = binary.BigEndian.AppendUint16(append(b, 126), uint16(n))
	default:
		b = binary.BigEndian.AppendUint64(append(b, 127), uint64(n))
	}
	if !mask {
		_, err := w.Write(append(b, payload...))
		return err
	}
	b[1] |= 0x80
	var key [4]byte
	_, _ = rand.Read(key[:])
	b = append(b, key[:]...)
	at := len(b)
	b = append(b, payload...)
	for i := range payload {
		b[at+i] ^= key[i%4]
	}
	_, err := w.Write(b)
	return err
}

// messages reads the messages one side of a WebSocket sends, whole, and holds that side to the
// standard: what it forbids, another reader may take for something else.
type messages struct {
	r       *bufio.Reader
	masked  bool                                // a client's frames are masked, a server's are not
	control func(op byte, payload []byte) error // takes each close, ping and pong as it comes
	closed  bool
}

// next reads the next message.
func (m *messages) next() ([]byte, error) {
	var msg []byte
	started := false
	for {
		f, err := readFrame(m.r)
		switch {
		case err != nil:
			return nil, err
		case f.masked != m.masked:
			return nil, violation("a frame masked as the other side's are")
		case f.op > opBinary && f.op < opClose || f.op > opPong:
			return nil, violation(fmt.Sprintf("a frame with opcode %d", f.op))
		case f.op >= opClose:
			if !f.fin || len(f.payload) > maxControl {
				return nil, violation("a control frame in fragments or over 125 bytes")
			}
			m.closed = m.closed || f.op == opClose
			if err := m.control(f.op, f.payload); err != nil {
				return nil, err
			}
			continue
		case m.closed:
			return nil, violation("a message after its close")
		case f.op == opContinuation && !started:
			return nil, violation("a fragment that continues nothing")
		case f.op != opContinuation && started:
			return nil, violation("a message inside another")
		case len(msg)+len(f.payload) > maxMessage:
			return nil, violation(fmt.Sprintf("a message over %d bytes", maxMessage))
		}
		if !started && f.fin {
			return f.payload, nil
		}
		started = true
		msg = append(msg, f.payload...)
		if f.fin {
			return msg, nil
		}
	}
}

// ---- the channel protocols

// channelProtocol is how a channel protocol writes a message: the channel as a byte before the data, in
// a binary frame, or in base64 (text) the channel as a digit before the data in base64. The protocol
// alone says so, as in the cluster, not the kind of the frame a message came in: the official Python
// client sends a string in a text frame under the binary ones.
type channelProtocol struct {
	base64 bool
	closes bool // channel 255 says that the stream named after it has ended (v5)
}

// channelProtocols are the protocols Beacon reads, by name; without one agreed a cluster speaks the
// first.
var channelProtocols = map[string]channelProtocol{
	"":                         {},
	"channel.k8s.io":           {},
	"v2.channel.k8s.io":        {},
	"v3.channel.k8s.io":        {},
	"v4.channel.k8s.io":        {},
	"v5.channel.k8s.io":        {closes: true},
	"base64.channel.k8s.io":    {base64: true},
	"v4.base64.channel.k8s.io": {base64: true},
}

// agreed reads the cluster's answer to an exec's or an attach's upgrade: the channel protocol it chose,
// or why Beacon cannot read what follows.
func agreed(answer http.Header) (channelProtocol, error) {
	names := answer.Values("Sec-WebSocket-Protocol")
	name := ""
	if len(names) > 0 {
		name = names[0]
	}
	p, known := channelProtocols[name]
	switch {
	case !strings.EqualFold(answer.Get("Upgrade"), "websocket"):
		return p, fmt.Errorf("answered with an upgrade to %q, not to WebSocket", clip(answer.Get("Upgrade"), 100))
	case len(answer.Values("Sec-WebSocket-Extensions")) > 0:
		return p, errors.New("answered with a WebSocket extension Beacon did not ask for")
	case !known || len(names) > 1:
		return p, fmt.Errorf("answered with a protocol Beacon cannot record: %s", clip(strings.Join(names, ", "), 100))
	}
	return p, nil
}

// open reads a message, which is not empty: its channel and its data.
func (p channelProtocol) open(msg []byte) (byte, []byte, error) {
	if !p.base64 {
		return msg[0], msg[1:], nil
	}
	data, err := base64.StdEncoding.DecodeString(string(msg[1:]))
	if err != nil {
		return 0, nil, violation("a message that is not base64, which the protocol asks for")
	}
	return msg[0] - '0', data, nil
}

// seal writes data on a channel as a message, in the kind of frame the protocol uses.
func (p channelProtocol) seal(ch byte, data []byte) (op byte, msg []byte) {
	if p.base64 {
		return opText, base64.StdEncoding.AppendEncode([]byte{'0' + ch}, data)
	}
	return opBinary, append([]byte{ch}, data...)
}

// recording is what an exec's or an attach's messages are recorded in: each reports whether what it
// took may pass.
type recording interface {
	Input(p []byte) bool
	Output(p []byte, stderr bool) bool
	Resize(cols, rows int) bool
}

// relayInput relays the client's messages, read from r, to the cluster until the client ends or sends
// what does not pass: each is recorded in rec, and send gets what was recorded.
func (p channelProtocol) relayInput(rec recording, r *bufio.Reader, send func(op byte, payload []byte) error) error {
	from := &messages{r: r, masked: true, control: send}
	for {
		msg, err := from.next()
		if err != nil {
			return err
		}
		if len(msg) == 0 { // says nothing, and keeps the connection from idling
			if err := send(opBinary, nil); err != nil {
				return err
			}
			continue
		}
		ch, data, err := p.open(msg)
		switch {
		case err != nil:
			return err
		case ch == chanStdin:
			if len(data) > 0 && !rec.Input(data) {
				return errUnrecorded
			}
		case ch == chanResize:
			var size struct{ Width, Height uint16 }
			if json.Unmarshal(data, &size) != nil || size.Width == 0 || size.Height == 0 {
				continue // no size: the cluster could not read it either, or would pass over it
			}
			if !rec.Resize(int(size.Width), int(size.Height)) {
				return errUnrecorded
			}
			data = fmt.Appendf(nil, `{"Width":%d,"Height":%d}`, size.Width, size.Height)
		case p.ends(ch, data):
		default:
			return violation(fmt.Sprintf("a message on channel %d, no channel of a client's", ch))
		}
		if err := send(p.seal(ch, data)); err != nil {
			return err
		}
	}
}

// relayOutput relays the cluster's messages to the client in the same way, and sets exit to the status
// the error channel gives.
func (p channelProtocol) relayOutput(rec recording, r *bufio.Reader, send func(op byte, payload []byte) error, exit **int) error {
	from := &messages{r: r, control: send}
	for {
		msg, err := from.next()
		if err != nil {
			return err
		}
		if len(msg) == 0 {
			continue
		}
		ch, data, err := p.open(msg)
		switch {
		case err != nil:
			return err
		case len(data) == 0 && ch <= chanError && ch != chanStdin: // the cluster's first message, which says that it is ready
		case ch == chanStdout || ch == chanStderr:
			if !rec.Output(data, ch == chanStderr) {
				return errUnrecorded
			}
		case ch == chanError:
			status, text := exitOf(data)
			if status != nil {
				*exit = status
			}
			if text != "" && !rec.Output([]byte(text+"\n"), true) {
				return errUnrecorded
			}
		case p.ends(ch, data):
		default:
			return violation(fmt.Sprintf("a message on channel %d, no channel of a cluster's", ch))
		}
		if err := send(p.seal(ch, data)); err != nil {
			return err
		}
	}
}

// ends reports whether a message says that a stream has ended (v5): 255, and the stream's channel alone.
func (p channelProtocol) ends(ch byte, data []byte) bool {
	return p.closes && ch == chanClose && len(data) == 1 && data[0] <= chanResize
}

// relayChannels relays an exec or an attach, recording each message before it passes, and returns the
// exit status the cluster reported on the error channel, if any. A side that sends what Beacon does not
// relay ends the stream: the request's record says so, and the client's close.
func (c *call) relayChannels(sess *sshgate.KubeSession, p channelProtocol, cr *bufio.Reader, client net.Conn, br *bufio.Reader,
	backend net.Conn, shut *closer) *int {
	var mu sync.Mutex // one frame to the client at a time, from the cluster or about what the client sent
	var refused string
	toClient := func(op byte, payload []byte) error {
		mu.Lock()
		defer mu.Unlock()
		return writeFrame(client, op, payload, false)
	}
	toCluster := func(op byte, payload []byte) error { return writeFrame(backend, op, payload, true) }
	end := func(side string, err error) {
		var v violation
		if errors.As(err, &v) {
			_ = client.SetWriteDeadline(time.Now().Add(time.Second)) // also for one that reads nothing
			mu.Lock()
			if refused == "" {
				refused = "the " + side + " sent " + v.Error()
				_ = writeFrame(client, opClose, append([]byte{0x03, 0xea}, clip(refused, maxControl-5)...), false) // 1002, a protocol error
			}
			mu.Unlock()
		}
		shut.close()
	}
	var exit *int
	var wg sync.WaitGroup
	wg.Go(func() { end("client", p.relayInput(sess, cr, toCluster)) })
	end("cluster", p.relayOutput(sess, br, toClient, &exit))
	wg.Wait()
	c.rec.Error = refused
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
	shut *closer) {
	var in, out atomic.Int64
	var wg sync.WaitGroup
	wg.Go(func() {
		_, _ = io.Copy(counter{backend, &in}, cr)
		shut.close()
	})
	_, _ = io.Copy(counter{client, &out}, br)
	shut.close()
	wg.Wait()
	sess.Traffic(in.Load(), out.Load())
}
