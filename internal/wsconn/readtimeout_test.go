package wsconn

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A client dialled with a read timeout gives up on a server that goes quiet, and keeps waiting while
// the server pings.
func TestClientReadTimeout(t *testing.T) {
	quiet := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r)
		if err != nil {
			return
		}
		defer func() { _ = c.Close(1000, "") }()
		if r.URL.Query().Get("ping") != "" {
			for range 6 {
				time.Sleep(50 * time.Millisecond)
				if c.writeFrame(opPing, nil) != nil {
					return
				}
			}
			_ = c.WriteText([]byte("still here"))
		}
		<-quiet
	}))
	defer srv.Close()
	defer close(quiet)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, err := Dial(ctx, wsURL(srv), DialOptions{ReadTimeout: 150 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, _, err = c.ReadMessage()
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() || time.Since(start) > 2*time.Second {
		t.Fatalf("a quiet server: %v after %s", err, time.Since(start))
	}
	_ = c.Close(1000, "")

	c, err = Dial(ctx, wsURL(srv)+"?ping=1", DialOptions{ReadTimeout: 150 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(1000, "") }()
	if _, msg, err := c.ReadMessage(); err != nil || string(msg) != "still here" {
		t.Fatalf("pings keep the connection: %q %v", msg, err)
	}
}
