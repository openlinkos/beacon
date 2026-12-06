package wsconn

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// echo is a WebSocket server that sends back each message, and says goodbye after "bye".
func echo(t *testing.T, limit int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("refuse") != "" {
			http.Error(w, "no browser here", http.StatusForbidden)
			return
		}
		c, err := Upgrade(w, r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		c.maxMessage = limit
		defer func() { _ = c.Close(1000, "") }()
		for {
			bin, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			if string(msg) == "bye" {
				return
			}
			if bin {
				err = c.WriteBinary(msg)
			} else {
				err = c.writeFrame(opText, msg)
			}
			if err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func wsURL(srv *httptest.Server) string { return "ws" + strings.TrimPrefix(srv.URL, "http") }

func TestDialRoundTrip(t *testing.T) {
	srv := echo(t, 4<<20)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Dial(ctx, wsURL(srv)+"/devtools/browser/x?token=t", DialOptions{MaxMessage: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(1000, "") }()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	for _, n := range []int{0, 5, 125, 126, 65535, 65536, 3 << 20} { // each length encoding, and a message past 64 KiB
		msg := bytes.Repeat([]byte{'a' + byte(n%26)}, n)
		if err := c.WriteText(msg); err != nil {
			t.Fatal(n, err)
		}
		bin, got, err := c.ReadMessage()
		if err != nil || bin || !bytes.Equal(got, msg) {
			t.Fatalf("%d bytes: binary %v, %d back, %v", n, bin, len(got), err)
		}
	}
	if err := c.WriteText([]byte("bye")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.ReadMessage(); !errors.Is(err, ErrClosed) {
		t.Fatalf("after the server closed: %v", err)
	}
}

func TestDialLimitsAndRefusals(t *testing.T) {
	srv := echo(t, 4<<20)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// a message longer than the client allows ends the connection
	c, err := Dial(ctx, wsURL(srv), DialOptions{MaxMessage: 1024})
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if err := c.WriteText(bytes.Repeat([]byte("x"), 2048)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.ReadMessage(); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("an answer past the limit: %v", err)
	}

	// a server that does not switch says what it answered
	_, err = Dial(ctx, wsURL(srv)+"/?refuse=1", DialOptions{})
	var he *HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusForbidden || !strings.Contains(he.Body, "no browser here") {
		t.Fatalf("refused: %v", err)
	}

	// only ws and wss
	if _, err := Dial(ctx, "http://example.com/", DialOptions{}); err == nil {
		t.Fatal("http:// dialled")
	}

	// a server that never answers the handshake: the context ends it
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			defer func() { _ = c.Close() }()
			time.Sleep(2 * time.Second)
		}
	}()
	short, cancelShort := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancelShort()
	if _, err := Dial(short, "ws://"+ln.Addr().String()+"/", DialOptions{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("silent server: %v", err)
	}
}

// A server's frame that is masked is refused by a client, as RFC 6455 says.
func TestClientRefusesMaskedFrames(t *testing.T) {
	a, b := net.Pipe()
	defer func() { _ = a.Close(); _ = b.Close() }()
	client := &Conn{conn: a, br: bufio.NewReader(a), client: true}
	go func() { _, _ = b.Write([]byte{0x81, 0x81, 1, 2, 3, 4, 'x' ^ 1}) }()
	if _, _, err := client.ReadMessage(); err == nil || !strings.Contains(err.Error(), "masked") {
		t.Fatalf("masked frame: %v", err)
	}
}
