package wsconn

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6455 WebSocket handshake requires SHA-1
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DialOptions are how Dial connects. MaxMessage is the most a message from the server may hold (0:
// 64 KiB): a longer one ends the connection. TLS is the configuration of a wss:// connection (nil: the
// system's roots); its ServerName is the URL's host unless set. Header is sent with the handshake; Dial
// adds no Origin of its own, as a client outside a browser has none.
type DialOptions struct {
	MaxMessage int
	TLS        *tls.Config
	Header     http.Header
	// ReadTimeout, when set, is the longest a read waits for each frame from the server, pings and
	// pongs as well as messages, as a server's reads do; 0: a read waits as long as the deadline set
	// with SetDeadline allows.
	ReadTimeout time.Duration
	// NetDial connects (nil: a net.Dialer).
	NetDial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// HandshakeError is a server's answer other than switching to a WebSocket: its status, and the start of
// what it said.
type HandshakeError struct {
	Status int
	Body   string
}

func (e *HandshakeError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("the server answered %d, not a WebSocket", e.Status)
	}
	return fmt.Sprintf("the server answered %d, not a WebSocket: %s", e.Status, e.Body)
}

// Dial opens a WebSocket to rawURL (ws:// or wss://) as RFC 6455 has a client do, within ctx. The
// connection has no deadline: set one with SetDeadline, or close it.
func Dial(ctx context.Context, rawURL string, o DialOptions) (*Conn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	port := "80"
	switch u.Scheme {
	case "ws":
	case "wss":
		port = "443"
	default:
		return nil, fmt.Errorf("%q is not a ws:// or wss:// address", u.Redacted())
	}
	if u.Host == "" {
		return nil, fmt.Errorf("%q names no host", u.Redacted())
	}
	addr := u.Host
	if u.Port() == "" {
		addr = net.JoinHostPort(u.Hostname(), port)
	}
	dial := o.NetDial
	if dial == nil {
		var d net.Dialer
		dial = d.DialContext
	}
	nc, err := dial(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = nc.SetDeadline(time.Now()) }) // the handshake ends with ctx
	c, err := upgrade(ctx, nc, u, o)
	if !stop() && err == nil { // ctx ended as the handshake did
		err = ctx.Err()
	}
	if err != nil {
		_ = nc.Close()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w (%v)", ctx.Err(), err) //nolint:errorlint // the context's error is the one to test for
		}
		return nil, err
	}
	_ = c.conn.SetDeadline(time.Time{})
	c.client, c.maxMessage, c.readTimeout = true, o.MaxMessage, o.ReadTimeout
	return c, nil
}

// upgrade speaks TLS on nc for a wss:// address, then the handshake.
func upgrade(ctx context.Context, nc net.Conn, u *url.URL, o DialOptions) (*Conn, error) {
	if u.Scheme == "wss" {
		conf := &tls.Config{MinVersion: tls.VersionTLS12}
		if o.TLS != nil {
			conf = o.TLS.Clone()
		}
		if conf.ServerName == "" {
			conf.ServerName = u.Hostname()
		}
		tc := tls.Client(nc, conf)
		if err := tc.HandshakeContext(ctx); err != nil {
			return nil, err
		}
		nc = tc
	}
	return handshake(nc, u, o.Header)
}

// handshake asks the server on nc to switch to a WebSocket and checks its answer.
func handshake(nc net.Conn, u *url.URL, header http.Header) (*Conn, error) {
	var k [16]byte
	if _, err := rand.Read(k[:]); err != nil {
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(k[:])
	req := &http.Request{Method: http.MethodGet, URL: &url.URL{Scheme: "http", Host: u.Host, Path: u.Path, RawPath: u.RawPath, RawQuery: u.RawQuery},
		Host: u.Host, Header: http.Header{}, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1}
	for name, values := range header {
		req.Header[name] = append([]string(nil), values...)
	}
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Sec-WebSocket-Key", key)
	req.Header.Set("Sec-WebSocket-Version", "13")
	if err := req.Write(nc); err != nil {
		return nil, err
	}
	br := bufio.NewReader(nc)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		_ = resp.Body.Close()
		return nil, &HandshakeError{Status: resp.StatusCode, Body: strings.TrimSpace(strings.ToValidUTF8(string(b), ""))}
	}
	sum := sha1.Sum([]byte(key + guid)) //nolint:gosec // required by RFC 6455 §4.2.2
	switch {
	case !strings.EqualFold(strings.TrimSpace(resp.Header.Get("Upgrade")), "websocket"),
		!headerTokenContains(resp.Header.Get("Connection"), "upgrade"):
		return nil, errors.New("the server switched to something other than a WebSocket")
	case resp.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(sum[:]):
		return nil, errors.New("the server's Sec-WebSocket-Accept does not answer the key")
	}
	return &Conn{conn: nc, br: br}, nil
}

// WriteText sends p as a text message.
func (c *Conn) WriteText(p []byte) error { return c.writeFrame(opText, p) }

// SetDeadline sets the connection's read and write deadline: a client's own, since a client's reads
// and writes keep no timeout of their own. The zero time removes it.
func (c *Conn) SetDeadline(t time.Time) error { return c.conn.SetDeadline(t) }
