package probe

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"slices"
	"strconv"
	"unicode/utf16"

	"github.com/openlinkos/beacon/internal/tds"
)

// ---- sqlserver

// Microsoft SQL Server's TDS 7.4, as its own clients speak it (package tds): PRELOGIN, which says
// whether and how the connection is encrypted; then, with a username, LOGIN7 with SQL Server
// authentication (the password obfuscated as TDS defines; it travels inside TLS whenever the server can
// encrypt); then, with a query, one SQL batch, whose first value of the first row is compared with the
// expected one.
//
// Encryption is negotiated in PRELOGIN. With tls the probe asks for it and wants the whole connection
// encrypted, the server's certificate checked (unless told not to) and its expiry noted; a server that
// cannot encrypt fails with tls. Without, the probe says encryption is available but off, and does what
// the server answers: no encryption when the server cannot encrypt; LOGIN7 alone encrypted when the
// server has it off too; everything encrypted when the server requires it. In those two cases the
// certificate is not checked: a server without one of its own presents the self-signed certificate it
// makes when it starts, and SQL Server's own clients do not check it either when encryption is off.
// During the TLS handshake the TLS records travel inside TDS PRELOGIN packets; once it is done they go
// on the connection as they are, with the TDS packets inside.
//
// Without a username the probe goes no further than PRELOGIN (and, with tls, the TLS handshake): a
// server that answers it is up. Failures: dns, connect, timeout and tls as for any connection; auth when
// the server refuses the sign-in (errors 18456, 18452, 18486, 18487 and 18488) or a query's permission
// (229, 230); protocol when what answers does not speak TDS; banner for another error of the server (a
// database that cannot be opened, a query that fails) and for a value other than the expected one.

// tdsLoginFailed are the server's errors for a refused sign-in or a refused permission.
var tdsLoginFailed = []int32{18456, 18452, 18486, 18487, 18488, 229, 230}

func (p *Prober) sqlserver(ctx context.Context, m SQLModule, target string) Result {
	password, err := p.secret("sqlserver.password_file", m.PasswordFile)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	if len(utf16.Encode([]rune(password))) > tds.MaxChars || len(utf16.Encode([]rune(m.Username))) > tds.MaxChars ||
		len(utf16.Encode([]rune(m.Database))) > tds.MaxChars {
		return fail(ReasonConfig, configError("sqlserver: a username, password and database of at most %d characters", tds.MaxChars))
	}
	plain := m.ServiceTLS
	plain.TLS = false // asked for in PRELOGIN, below
	addr := withPort(target, "1433")
	host, _, _ := net.SplitHostPort(addr)
	return p.serviceRun(ctx, m.IPConfig, plain, addr, "1433", func(conn net.Conn, r *Result) error {
		rd := bufio.NewReader(conn)
		c := &tds.Conn{W: conn, R: rd, Size: tds.PacketSize, Limit: maxServiceMessage}
		ask := byte(tds.EncryptOff)
		if m.TLS {
			ask = tds.EncryptOn
		}
		if err := c.Send(tds.TypePrelogin, tds.PreloginBody(ask)); err != nil {
			return err
		}
		answer, err := c.Read(tds.TypeReply)
		if err != nil {
			return err
		}
		enc, err := tds.PreloginEncryption(answer)
		if err != nil {
			return err
		}
		mode, err := tds.Settle(ask, enc)
		if err != nil {
			return err
		}
		if m.Username == "" && !m.TLS {
			return nil // a server that answers PRELOGIN is up
		}
		if mode != tds.Plain {
			insecure := !m.TLS || m.TLSConfig != nil && m.TLSConfig.InsecureSkipVerify
			tc, err := p.tdsStartTLS(ctx, conn, rd, host, insecure)
			if err != nil {
				return err
			}
			if m.TLS {
				cs := tc.ConnectionState()
				if exp, ok := certExpiry(&cs); ok {
					r.Samples = append(r.Samples, Sample{Name: "probe_ssl_earliest_cert_expiry", Value: exp})
				}
			}
			c.W, c.R = tc, tc
		}
		if m.Username == "" {
			return nil // with tls, the handshake is as far as the probe goes without a user
		}
		if err := c.Send(tds.TypeLogin7, tds.Login("beacon-probe", m.Username, password, m.Database, host)); err != nil {
			return err
		}
		if mode == tds.LoginOnly {
			c.W, c.R = conn, rd // back to plain TDS once LOGIN7 is sent
		}
		login, err := tdsAnswer(c, false)
		switch {
		case err != nil:
			return err
		case login.err != nil:
			return login.err
		case !login.signedIn:
			return protocolError("the server answered LOGIN7 without signing the probe in")
		}
		q := m.Query
		if q == "" && m.Expect != "" {
			q = "SELECT 1"
		}
		if q == "" {
			return nil // signed in, and no query asked of it
		}
		if err := c.Send(tds.TypeBatch, tds.BatchBody(q)); err != nil {
			return err
		}
		res, err := tdsAnswer(c, true)
		switch {
		case err != nil:
			return err
		case res.err != nil:
			return res.err
		case res.unread != "" && m.Expect != "":
			return protocolError("the query's first column is of type %s, which the probe does not read; select it as text", res.unread)
		case res.unread != "":
			return nil // the query ran and returned a row, which is what was asked
		}
		return compareExpected(m.Expect, res.value)
	})
}

// tdsStartTLS speaks TLS to host over a TDS connection, checking the certificate unless insecure. A
// failed handshake is a tls failure, unless it timed out or what answered was not TDS.
func (p *Prober) tdsStartTLS(ctx context.Context, conn net.Conn, rd *bufio.Reader, host string, insecure bool) (*tls.Conn, error) {
	cfg := &tls.Config{ServerName: host, RootCAs: p.RootCAs, MinVersion: tls.VersionTLS12, InsecureSkipVerify: insecure} //nolint:gosec // G402: only when the module asks, or the server's encryption is not the probe's ask
	tc, err := tds.Handshake(ctx, conn, rd, true, cfg)
	if err == nil {
		return tc, nil
	}
	if errors.Is(err, tds.ErrProtocol) || classify(ctx, err) == ReasonTimeout {
		return nil, err
	}
	return nil, &stepError{ReasonTLS, err}
}

// tdsResult is what a server's answer said: whether it signed the probe in, its first error, and the
// first value of the first row (nil for none; a NULL is empty), or the type of that value when the
// probe does not read it.
type tdsResult struct {
	signedIn bool
	err      error
	value    *string
	unread   string
}

// tdsAnswer reads the server's answer to LOGIN7 or a batch. With rows it stops at the first row: the
// probe wants its first value and no more, so an error after it goes unseen.
func tdsAnswer(c *tds.Conn, rows bool) (tdsResult, error) {
	var a tdsResult
	t := tds.NewTokens(c.Message(tds.TypeReply))
	t.Limit = maxServiceMessage
	var cols []tds.Column
	for {
		kind, err := t.Kind()
		switch {
		case err != nil:
			return a, err
		case kind < 0:
			return a, nil
		}
		if skipped, err := t.SkipToken(kind); skipped {
			if err != nil {
				return a, err
			}
			continue
		}
		switch kind {
		case tds.TokenLoginAck:
			if err := t.SkipLong(false); err != nil {
				return a, err
			}
			a.signedIn = true
		case tds.TokenError, tds.TokenInfo:
			e, err := t.Message()
			if err != nil {
				return a, err
			}
			if kind == tds.TokenError && a.err == nil {
				if slices.Contains(tdsLoginFailed, e.Number) {
					a.err = authError("error %d: %.200s", e.Number, e.Message)
				} else {
					a.err = answerError("error %d: %.200s", e.Number, e.Message)
				}
			}
		case tds.TokenEnvChange:
			typ, v, err := t.EnvChange()
			if err != nil {
				return a, err
			}
			if size, err := strconv.Atoi(v); typ == 4 && err == nil && size >= 512 && size <= 32767 {
				c.Size = size // the packet size the server chose
			}
		case tds.TokenDone, tds.TokenDoneProc, tds.TokenDoneInProc:
			if _, _, err := t.Done(); err != nil {
				return a, err
			}
		case tds.TokenColMetadata:
			if !rows {
				return a, protocolError("columns in the answer to LOGIN7")
			}
			if cols, err = t.Columns(); err != nil {
				return a, err
			}
		case tds.TokenRow, tds.TokenNBCRow:
			if !rows || len(cols) == 0 {
				return a, protocolError("a row without its columns")
			}
			return tdsFirstValue(t, a, cols, kind == tds.TokenNBCRow)
		default:
			return a, protocolError("a TDS token 0x%02x the probe does not know", kind)
		}
	}
}

// tdsFirstValue reads the first value of a ROW or NBCROW (whose null bitmap comes first) into a.
func tdsFirstValue(t *tds.Tokens, a tdsResult, cols []tds.Column, nbc bool) (tdsResult, error) {
	if nbc {
		bitmap, err := t.Bytes((len(cols) + 7) / 8)
		if err != nil {
			return a, err
		}
		if bitmap[0]&1 != 0 {
			a.value = new(string)
			return a, nil
		}
	}
	v, ok, err := t.Value(cols[0])
	switch {
	case err != nil:
		return a, err
	case !ok:
		a.unread = tds.TypeName(cols[0].Type)
	default:
		a.value = &v
	}
	return a, nil
}
