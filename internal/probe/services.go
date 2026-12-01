package probe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
)

// The service probers (Redis, PostgreSQL, MySQL, MongoDB, MQTT and SMTP) speak just enough of each
// protocol to tell a working server from one that is not, with the standard library alone: no driver
// is linked into the probe, which runs where memory is short. Each failure has its reason: dns,
// connect, timeout and tls as for any connection; auth when the server refuses the credentials;
// protocol when what answers does not speak the protocol; banner when the server answers in it, but
// not as expected (an error, a refusal, or a value other than the expected one). The details, which
// may hold what the server said, go to the probe's log only. Every read is bounded, so that a server
// cannot make the probe hold more than a little memory.

// maxServiceMessage bounds one message a service prober reads (a PostgreSQL or MongoDB message, a
// MySQL packet, a line).
const maxServiceMessage = 256 << 10

// checkServices checks the service probers' settings.
func (m *Module) checkServices() error {
	for _, q := range []struct {
		name string
		sql  SQLModule
	}{{"postgres", m.Postgres}, {"mysql", m.MySQL}} {
		if q.sql.Username == "" && (q.sql.PasswordFile != "" || q.sql.Database != "" || q.sql.Query != "" || q.sql.Expect != "") {
			return fmt.Errorf("%s: a password file, a database, a query or an expected value needs a username to sign in with", q.name)
		}
		if strings.ContainsRune(q.sql.Username+q.sql.Database+q.sql.Query, 0) {
			return fmt.Errorf("%s: the username, database and query hold no NUL character", q.name)
		}
		if len(q.sql.Query) > 4096 || len(q.sql.Expect) > 1024 {
			return fmt.Errorf("%s: a query of at most 4096 bytes and an expected value of at most 1024", q.name)
		}
	}
	if m.MQTT.PasswordFile != "" && m.MQTT.Username == "" {
		return errors.New("mqtt: a password file needs a username")
	}
	if len(m.MQTT.Username) > 1024 || len(m.Redis.Username) > 1024 {
		return errors.New("a username of at most 1024 bytes")
	}
	if m.SMTP.StartTLS && m.SMTP.TLS {
		return errors.New("smtp: starttls or tls, not both")
	}
	return nil
}

// withPort is target with port added when it names none.
func withPort(target, port string) string {
	if _, _, err := net.SplitHostPort(target); err == nil {
		return target
	}
	return net.JoinHostPort(strings.Trim(target, "[]"), port)
}

// connect dials addr, with the context's deadline on the connection, and with t.TLS speaks TLS at
// once (noting the certificate's expiry in r).
func (p *Prober) connect(ctx context.Context, ip IPConfig, addr string, t ServiceTLS, r *Result) (net.Conn, error) {
	conn, err := p.dial(ip)(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if !t.TLS {
		return conn, nil
	}
	tc, err := p.startTLS(ctx, conn, addr, t.TLSConfig, r)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return tc, nil
}

// startTLS speaks TLS over conn to addr's host, checking the certificate unless cfg says not to, and
// notes the certificate's expiry in r. A failed handshake is a tls failure, unless it timed out.
func (p *Prober) startTLS(ctx context.Context, conn net.Conn, addr string, cfg *TLSConfig, r *Result) (*tls.Conn, error) {
	host, _, _ := net.SplitHostPort(addr)
	insecure := cfg != nil && cfg.InsecureSkipVerify
	tc := tls.Client(conn, &tls.Config{ServerName: host, RootCAs: p.RootCAs, MinVersion: tls.VersionTLS12, InsecureSkipVerify: insecure}) //nolint:gosec // G402: only when the module asks for it
	if err := tc.HandshakeContext(ctx); err != nil {
		if reason := classify(ctx, err); reason == ReasonTimeout {
			return nil, err
		}
		return nil, &stepError{ReasonTLS, err}
	}
	cs := tc.ConnectionState()
	if exp, ok := certExpiry(&cs); ok {
		r.Samples = append(r.Samples, Sample{Name: "probe_ssl_earliest_cert_expiry", Value: exp})
	}
	return tc, nil
}

// failed is r failed for err: the reason err carries, or the one classify gives.
func failed(ctx context.Context, r Result, err error) Result {
	r.Success, r.Reason, r.Detail = false, classify(ctx, err), err.Error()
	return r
}

// Reasons of the service probers' own failures, as errors.
func authError(format string, args ...any) error {
	return &stepError{ReasonAuth, fmt.Errorf(format, args...)}
}

func protocolError(format string, args ...any) error {
	return &stepError{ReasonProtocol, fmt.Errorf(format, args...)}
}

func answerError(format string, args ...any) error {
	return &stepError{ReasonBanner, fmt.Errorf(format, args...)}
}

func configError(format string, args ...any) error {
	return &stepError{ReasonConfig, fmt.Errorf(format, args...)}
}

// serviceRun runs one service check: connect to target (port when it names none), then talk.
func (p *Prober) serviceRun(ctx context.Context, ip IPConfig, t ServiceTLS, target, port string, talk func(net.Conn, *Result) error) Result {
	var r Result
	addr := withPort(target, port)
	conn, err := p.connect(ctx, ip, addr, t, &r)
	if err != nil {
		return failed(ctx, r, err)
	}
	defer func() { _ = conn.Close() }()
	if err := talk(conn, &r); err != nil {
		return failed(ctx, r, err)
	}
	r.Success = true
	return r
}
