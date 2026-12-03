// Package mailtest is a mail server for tests, in the manner of net/http/httptest: it listens on the
// loopback, speaks enough SMTP for net/smtp (EHLO, AUTH PLAIN, MAIL, RCPT, DATA, RSET, NOOP, QUIT), and
// keeps what it is given. It offers no STARTTLS: point the mailer at it with security none.
package mailtest

import (
	"bufio"
	"context"
	"encoding/base64"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Message is one message the server took: the envelope, the sign-in it came with and the data.
type Message struct {
	From     string
	To       []string
	Username string
	Password string
	Data     string
}

// Server is a running test mail server.
type Server struct {
	Addr string // host:port
	Host string
	Port int

	ln     net.Listener
	mu     sync.Mutex
	msgs   []Message
	refuse int // the next messages to refuse
	wg     sync.WaitGroup
}

// NewServer starts a server on the loopback, closed when the test ends.
func NewServer(t testing.TB) *Server {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(port)
	s := &Server{Addr: ln.Addr().String(), Host: host, Port: p, ln: ln}
	s.wg.Add(1)
	go s.serve()
	t.Cleanup(s.Close)
	return s
}

// Close stops the server.
func (s *Server) Close() {
	_ = s.ln.Close()
	s.wg.Wait()
}

// Refuse makes the server refuse the next n messages at the end of their data, as a server that is
// unwell does.
func (s *Server) Refuse(n int) {
	s.mu.Lock()
	s.refuse = n
	s.mu.Unlock()
}

// Messages are the messages taken so far.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message(nil), s.msgs...)
}

// Wait waits up to d for at least n messages, and returns those taken by then.
func (s *Server) Wait(n int, d time.Duration) []Message {
	deadline := time.Now().Add(d)
	for {
		got := s.Messages()
		if len(got) >= n || time.Now().After(deadline) {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (s *Server) serve() {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.session(c)
		}()
	}
}

// path is the address of "FROM:<a@b> BODY=8BITMIME" or "TO:<a@b>".
func path(arg string) string {
	_, rest, _ := strings.Cut(arg, ":")
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "<") {
		if end := strings.IndexByte(rest, '>'); end > 0 {
			return rest[1:end]
		}
	}
	addr, _, _ := strings.Cut(rest, " ")
	return addr
}

func (s *Server) session(c net.Conn) {
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	r := bufio.NewReader(c)
	w := bufio.NewWriter(c)
	say := func(line string) {
		_, _ = w.WriteString(line + "\r\n")
		_ = w.Flush()
	}
	say("220 mailtest ready")
	var m Message
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			say("250-mailtest")
			say("250-AUTH PLAIN")
			say("250 8BITMIME")
		case "AUTH":
			mech, initial, _ := strings.Cut(arg, " ")
			if !strings.EqualFold(mech, "PLAIN") {
				say("504 only PLAIN")
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(initial)
			parts := strings.Split(string(raw), "\x00")
			if err != nil || len(parts) != 3 {
				say("501 bad AUTH")
				continue
			}
			m.Username, m.Password = parts[1], parts[2]
			say("235 accepted")
		case "MAIL":
			m.From = path(arg)
			say("250 ok")
		case "RCPT":
			m.To = append(m.To, path(arg))
			say("250 ok")
		case "DATA":
			say("354 go on")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				l = strings.TrimPrefix(l, ".")
				b.WriteString(l)
			}
			m.Data = b.String()
			s.mu.Lock()
			refused := s.refuse > 0
			if refused {
				s.refuse--
			} else {
				s.msgs = append(s.msgs, m)
			}
			s.mu.Unlock()
			if refused {
				say("451 try again later")
			} else {
				say("250 queued")
			}
			m = Message{Username: m.Username, Password: m.Password}
		case "RSET":
			m = Message{Username: m.Username, Password: m.Password}
			say("250 ok")
		case "NOOP":
			say("250 ok")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("502 not implemented")
		}
	}
}
