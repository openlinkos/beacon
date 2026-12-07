// Package wsconn is the small part of RFC 6455 WebSockets Beacon needs: server side, the console's
// browser terminal and the live watch of a session; client side (client.go), the probe's line to a
// browser it drives over the DevTools protocol, and the centre's Socket Mode line to Slack (package
// slack). It has no dependency beyond the standard library.
package wsconn

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6455 WebSocket handshake requires SHA-1
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	guid          = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	maxFrameBytes = 64 << 10
	pingEvery     = 25 * time.Second
	readTimeout   = 75 * time.Second
	writeTimeout  = 15 * time.Second
)

const (
	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xA
)

// ErrClosed is the end of the connection: the peer closed it.
var ErrClosed = errors.New("websocket closed")

// Conn is a WebSocket connection: the server's side of one (Upgrade), or a client's (Dial). A client
// masks what it sends and takes only unmasked frames; a server the other way round.
type Conn struct {
	conn      net.Conn
	br        *bufio.Reader
	writeMu   sync.Mutex
	closeOnce sync.Once

	client      bool          // the client's side: frames sent are masked, frames read must not be
	maxMessage  int           // the most a message may hold (0: maxFrameBytes)
	readTimeout time.Duration // a client's wait for each frame (0: its own deadline); a server's is readTimeout
}

// Problem is why a request is not a WebSocket upgrade, as the API answers it.
type Problem struct {
	Status        int
	Code, Message string
}

func (p *Problem) Error() string { return p.Message }

// SameOrigin reports whether the request's Origin, when it has one, is its own host.
func SameOrigin(r *http.Request) bool {
	orig := strings.TrimSpace(r.Header.Get("Origin"))
	if orig == "" {
		return true
	}
	u, err := url.Parse(orig)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// Upgrade answers an RFC 6455 handshake and takes the connection over. A request that is not one gets
// a *Problem, and nothing is written: the caller answers it.
func Upgrade(w http.ResponseWriter, r *http.Request) (*Conn, error) {
	if !headerTokenContains(r.Header.Get("Connection"), "upgrade") ||
		!strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") ||
		strings.TrimSpace(r.Header.Get("Sec-WebSocket-Version")) != "13" {
		return nil, &Problem{http.StatusBadRequest, "bad_input", "expected RFC 6455 WebSocket upgrade"}
	}
	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	decodedKey, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(decodedKey) != 16 {
		return nil, &Problem{http.StatusBadRequest, "bad_input", "invalid Sec-WebSocket-Key"}
	}
	rc := http.NewResponseController(w)
	conn, brw, err := rc.Hijack()
	if err != nil {
		return nil, &Problem{http.StatusInternalServerError, "internal", "connection hijack unsupported"}
	}
	// Clear http.Server's request/response deadlines so that long sessions are not cut off.
	_ = conn.SetDeadline(time.Time{})
	sum := sha1.Sum([]byte(key + guid)) //nolint:gosec // required by RFC 6455 §4.2.2
	accept := base64.StdEncoding.EncodeToString(sum[:])
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
	if _, err := conn.Write([]byte(resp)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &Conn{conn: conn, br: brw.Reader}, nil
}

func headerTokenContains(val, want string) bool {
	for _, part := range strings.Split(val, ",") {
		if strings.EqualFold(strings.TrimSpace(part), want) {
			return true
		}
	}
	return false
}

// WriteJSON sends v as a text message.
func (c *Conn) WriteJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.writeFrame(opText, b)
}

// WriteBinary sends p as a binary message.
func (c *Conn) WriteBinary(p []byte) error { return c.writeFrame(opBinary, p) }

func (c *Conn) writeFrame(opcode byte, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if !c.client {
		_ = c.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	}
	var hdr [14]byte
	hdr[0] = 0x80 | (opcode & 0x0F)
	n := len(payload)
	hdrLen := 2
	switch {
	case n < 126:
		hdr[1] = byte(n)
	case n <= 65535:
		hdr[1] = 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(n))
		hdrLen = 4
	default:
		hdr[1] = 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(n))
		hdrLen = 10
	}
	if c.client { // RFC 6455 §5.3: a client masks every frame, with a new key each time
		hdr[1] |= 0x80
		key := hdr[hdrLen : hdrLen+4]
		if _, err := rand.Read(key); err != nil {
			return err
		}
		hdrLen += 4
		masked := make([]byte, n)
		for i := range payload {
			masked[i] = payload[i] ^ key[i&3]
		}
		payload = masked
	}
	if _, err := c.conn.Write(hdr[:hdrLen]); err != nil {
		return err
	}
	if n > 0 {
		if _, err := c.conn.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

// Close sends a close frame with code and reason, and closes the connection, once.
func (c *Conn) Close(code uint16, reason string) error {
	var err error
	c.closeOnce.Do(func() {
		payload := make([]byte, 2+len(reason))
		binary.BigEndian.PutUint16(payload[:2], code)
		copy(payload[2:], reason)
		_ = c.writeFrame(opClose, payload)
		err = c.conn.Close()
	})
	return err
}

// PingLoop pings the peer until ctx ends, and cancels when a ping cannot be sent.
func (c *Conn) PingLoop(ctx context.Context, cancel context.CancelFunc) {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := c.writeFrame(opPing, nil); err != nil {
				cancel()
				return
			}
		}
	}
}

// ReadMessage reads the next text or binary message, answering pings on the way. It returns ErrClosed
// when the peer closes, and an error when the peer goes quiet for longer than the read timeout (on a
// server's side, or a client's dialled with DialOptions.ReadTimeout; another client sets its own
// deadline with SetDeadline).
func (c *Conn) ReadMessage() (isBinary bool, data []byte, err error) {
	var msg []byte
	var msgOp byte
	for {
		switch {
		case !c.client:
			_ = c.conn.SetReadDeadline(time.Now().Add(readTimeout))
		case c.readTimeout > 0:
			_ = c.conn.SetReadDeadline(time.Now().Add(c.readTimeout))
		}
		fin, op, payload, err := c.readFrame()
		if err != nil {
			return false, nil, err
		}
		switch op {
		case opPing:
			_ = c.writeFrame(opPong, payload)
			continue
		case opPong:
			continue
		case opClose:
			return false, nil, ErrClosed
		case opText, opBinary:
			msgOp = op
			if fin { // the whole message in one frame, as most are: no copy
				return op == opBinary, payload, nil
			}
			msg = append(msg[:0], payload...)
		case opContinuation:
			if len(msg)+len(payload) > c.limit() {
				_ = c.Close(1009, "message too large")
				return false, nil, errors.New("message too large")
			}
			msg = append(msg, payload...)
		default:
			return false, nil, errors.New("unknown opcode")
		}
		if fin {
			return msgOp == opBinary, msg, nil
		}
	}
}

// limit is the most a message may hold.
func (c *Conn) limit() int {
	if c.maxMessage > 0 {
		return c.maxMessage
	}
	return maxFrameBytes
}

func (c *Conn) readFrame() (fin bool, opcode byte, payload []byte, err error) {
	var b [2]byte
	if _, err = io.ReadFull(c.br, b[:]); err != nil {
		return false, 0, nil, err
	}
	fin = (b[0] & 0x80) != 0
	opcode = b[0] & 0x0F
	masked := b[1]&0x80 != 0
	switch { // RFC 6455 §5.1: every client-to-server frame is masked, and no server-to-client one
	case !c.client && !masked:
		return false, 0, nil, errors.New("unmasked client frame")
	case c.client && masked:
		return false, 0, nil, errors.New("masked server frame")
	}
	length := uint64(b[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err = io.ReadFull(c.br, ext[:]); err != nil {
			return false, 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err = io.ReadFull(c.br, ext[:]); err != nil {
			return false, 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	if length > uint64(c.limit()) {
		_ = c.Close(1009, "frame too large")
		return false, 0, nil, errors.New("frame exceeds limit")
	}
	var mask [4]byte
	if masked {
		if _, err = io.ReadFull(c.br, mask[:]); err != nil {
			return false, 0, nil, err
		}
	}
	payload = make([]byte, length)
	if length > 0 {
		if _, err = io.ReadFull(c.br, payload); err != nil {
			return false, 0, nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= mask[i&3]
			}
		}
	}
	return fin, opcode, payload, nil
}
