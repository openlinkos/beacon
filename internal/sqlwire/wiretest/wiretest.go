// Package wiretest is fake database servers for tests: Redis, MongoDB and Microsoft SQL Server, each
// wanting one login, over TLS when given a certificate, and answering a few commands and statements,
// noting what they saw. They speak their protocols from their specifications, with the standard library
// and package scramtest, so that they check Beacon's clients rather than share their code.
package wiretest

import (
	"context"
	"crypto/tls"
	"net"
	"strings"
	"sync"
	"testing"
)

// Server is a fake server listening on Addr. Saw lists what it saw, in order: the logins it was given
// (user only), the commands and statements it ran.
type Server struct {
	Addr string

	mu   sync.Mutex
	seen []string
}

// Saw notes what the server saw.
func (s *Server) note(what string) {
	s.mu.Lock()
	s.seen = append(s.seen, what)
	s.mu.Unlock()
}

// Saw is everything the server saw, a line each.
func (s *Server) Saw() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.seen, "\n")
}

// serve listens on the loopback and serves each connection with serve, over TLS when cfg is given
// (direct is TLS from the start, as Redis and MongoDB speak it; otherwise serve starts it).
func serve(t *testing.T, cfg *tls.Config, direct bool, handle func(*Server, net.Conn)) *Server {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s := &Server{Addr: ln.Addr().String()}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				if cfg != nil && direct {
					tc := tls.Server(c, cfg)
					if tc.HandshakeContext(context.Background()) != nil {
						return
					}
					c = tc
				}
				handle(s, c)
			}()
		}
	}()
	return s
}
