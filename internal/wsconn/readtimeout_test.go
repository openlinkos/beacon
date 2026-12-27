package wsconn

import (
	"bufio"
	"errors"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"
)

// A client dialled with a read timeout gives up on a server that goes quiet, and keeps waiting while
// the server pings.
func TestClientReadTimeout(t *testing.T) {
	const patience = 40 * time.Second
	for _, tc := range []struct {
		name  string
		pings int
		msg   string
		after time.Duration
	}{
		{"a quiet server", 0, "", patience},
		{"one that pings", 6, "still here", 6 * (patience - time.Second)},
		{"one that goes quiet", 2, "", 2*(patience-time.Second) + patience},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := net.Pipe()
				defer func() { _ = a.Close(); _ = b.Close() }()
				client, server := &Conn{conn: a, br: bufio.NewReader(a), client: true, readTimeout: patience}, &Conn{conn: b}
				go func() { _, _ = io.Copy(io.Discard, b) }() // the pongs
				go func() {
					for range tc.pings {
						time.Sleep(patience - time.Second)
						if err := server.writeFrame(opPing, nil); err != nil {
							t.Error(err)
						}
					}
					if tc.msg != "" {
						_ = server.WriteText([]byte(tc.msg))
					}
				}()
				start := time.Now()
				_, msg, err := client.ReadMessage()
				var ne net.Error
				if string(msg) != tc.msg || tc.msg != "" && err != nil || tc.msg == "" && (!errors.As(err, &ne) || !ne.Timeout()) || time.Since(start) != tc.after {
					t.Fatalf("%q, %v after %s, not %s", msg, err, time.Since(start), tc.after)
				}
			})
		})
	}
}

// The timeout is the one it was dialled with.
func TestDialReadTimeout(t *testing.T) {
	c, err := Dial(t.Context(), wsURL(echo(t, 1024)), DialOptions{ReadTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(1000, "") }()
	var ne net.Error
	if _, _, err := c.ReadMessage(); !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("a quiet server: %v", err)
	}
}
