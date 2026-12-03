// Package mail is Beacon's own email: the system mailer an owner sets in Settings › Email, and what
// Beacon writes with it. It speaks SMTP with STARTTLS, implicit TLS or neither (the email notification
// channel sends through the same code), writes each message as plain text with the same in simple HTML
// (multipart/alternative), and keeps what it is to send in a small queue in the database, sealed with
// the master key, retried with growing pauses for a day.
//
// What Beacon sends: invitations and password reset links an owner chooses to send, the link that
// confirms a person's address, a test message, and security notices (a sign-in from a new browser, a
// new password, two-factor sign-in turned off, a passkey added or removed, emergency access to the
// vault, a changed address), each in the person's language and only to an address they confirmed. A
// notice says what happened, when and from where, and what to do if it was not them; it carries no
// secret and no link that signs anyone in. Without a mail server set, Beacon sends nothing and works as
// it always did.
package mail

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/smtp"
	"strconv"
	"time"
)

// Security is how the connection to the mail server is protected.
const (
	StartTLS = "starttls" // upgrade a plain connection with STARTTLS (port 587); the default
	TLS      = "tls"      // TLS from the first byte (port 465)
	None     = "none"     // no TLS: only for a relay on the same host or network
)

// Securities are the choices of Security, the default first.
var Securities = []string{StartTLS, TLS, None}

// Server is a mail server and how to sign in to it. Port 0 is 587; an empty Security is StartTLS; no
// Username signs in as nobody.
type Server struct {
	Host     string
	Port     int
	Security string
	Username string
	Password string
}

// Error is a mail server's refusal, said without anything the server answered: an answer may echo an
// address or a credential.
type Error struct{ Reason string }

func (e *Error) Error() string { return e.Reason }

func fail(reason string) error { return &Error{Reason: reason} }

// rootCAs are the certificate authorities a mail server's certificate is checked against; nil: the
// system's. Tests set it.
var rootCAs *x509.CertPool

// Send delivers msg, a whole message with its headers, from the envelope sender from to each address in
// to. Its errors are *Error, which name the step that failed and nothing the server said.
func Send(ctx context.Context, srv Server, from string, to []string, msg []byte) error {
	if srv.Host == "" {
		return fail("no mail server is set")
	}
	if len(to) == 0 {
		return fail("the message has no recipient")
	}
	port := srv.Port
	if port == 0 {
		port = 587
	}
	addr := net.JoinHostPort(srv.Host, strconv.Itoa(port))
	tlsConfig := &tls.Config{ServerName: srv.Host, MinVersion: tls.VersionTLS12, RootCAs: rootCAs}
	d := net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	var err error
	if srv.Security == TLS {
		conn, err = (&tls.Dialer{NetDialer: &d, Config: tlsConfig}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return fail("timed out connecting to the mail server")
		}
		return fail("cannot connect to the mail server")
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	}
	c, err := smtp.NewClient(conn, srv.Host)
	if err != nil {
		_ = conn.Close()
		return fail("the mail server did not greet")
	}
	defer func() { _ = c.Close() }()
	if srv.Security == StartTLS || srv.Security == "" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return fail("the mail server does not offer STARTTLS")
		}
		if err := c.StartTLS(tlsConfig); err != nil {
			return fail("STARTTLS failed")
		}
	}
	if srv.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", srv.Username, srv.Password, srv.Host)); err != nil {
			return fail("the mail server refused the sign-in")
		}
	}
	if err := c.Mail(from); err != nil {
		return fail("the mail server refused the sender")
	}
	for _, a := range to {
		if err := c.Rcpt(a); err != nil {
			return fail("the mail server refused a recipient")
		}
	}
	w, err := c.Data()
	if err != nil {
		return fail("the mail server refused the message")
	}
	if _, err := w.Write(msg); err != nil {
		return fail("the message could not be written")
	}
	if err := w.Close(); err != nil {
		return fail("the mail server refused the message")
	}
	_ = c.Quit()
	return nil
}
