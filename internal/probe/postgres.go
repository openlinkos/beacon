package probe

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // G501: PostgreSQL's md5 authentication is MD5 by definition
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
)

// ---- postgres

// PostgreSQL's frontend/backend protocol 3.0: a startup message, authentication (cleartext over TLS
// only, MD5, or SCRAM-SHA-256 without channel binding), then a query over the simple query protocol.

const (
	pgProtocol   = 196608   // 3.0
	pgSSLRequest = 80877103 // asks the server to speak TLS
	pgProbeUser  = "beacon-probe"
)

type pgConn struct {
	conn net.Conn
	rd   *bufio.Reader
}

// send writes a message: its type (none for the startup message), its length and its body.
func (c *pgConn) send(typ byte, body []byte) error {
	var b []byte
	if typ != 0 {
		b = append(b, typ)
	}
	b = binary.BigEndian.AppendUint32(b, uint32(len(body)+4))
	_, err := c.conn.Write(append(b, body...))
	return err
}

// recv reads a message.
func (c *pgConn) recv() (byte, []byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(c.rd, h[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(h[1:])
	if n < 4 || n > maxServiceMessage {
		return 0, nil, protocolError("not a PostgreSQL message (type %q, length %d)", h[0], n)
	}
	body := make([]byte, n-4)
	if _, err := io.ReadFull(c.rd, body); err != nil {
		return 0, nil, err
	}
	return h[0], body, nil
}

// pgError reads an ErrorResponse's SQLSTATE code and message.
func pgError(body []byte) (code, msg string) {
	for len(body) > 1 {
		field := body[0]
		end := bytes.IndexByte(body[1:], 0)
		if end < 0 {
			break
		}
		v := string(body[1 : 1+end])
		switch field {
		case 'C':
			code = v
		case 'M':
			msg = v
		}
		body = body[2+end:]
	}
	return code, msg
}

// pgFailure is the error for an ErrorResponse: auth for an authorisation failure (class 28) or a
// denied privilege, banner otherwise.
func pgFailure(body []byte) error {
	code, msg := pgError(body)
	if strings.HasPrefix(code, "28") || code == "42501" {
		return authError("%s %s", code, msg)
	}
	return answerError("%s %s", code, msg)
}

func (p *Prober) postgres(ctx context.Context, m SQLModule, target string) Result {
	password, err := p.secret("postgres.password_file", m.PasswordFile)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	plain := m.ServiceTLS
	plain.TLS = false // asked for in the protocol, below
	addr := withPort(target, "5432")
	return p.serviceRun(ctx, m.IPConfig, plain, addr, "5432", func(conn net.Conn, r *Result) error {
		if m.TLS {
			if err := pgSSLRequestSend(conn); err != nil {
				return err
			}
			tc, err := p.startTLS(ctx, conn, addr, m.TLSConfig, r)
			if err != nil {
				return err
			}
			conn = tc
		}
		c := &pgConn{conn: conn, rd: bufio.NewReader(conn)}
		user := m.Username
		if user == "" {
			user = pgProbeUser
		}
		startup := binary.BigEndian.AppendUint32(nil, pgProtocol)
		for _, kv := range [][2]string{{"user", user}, {"database", m.Database}, {"application_name", "beacon-probe"}} {
			if kv[1] != "" {
				startup = append(append(append(append(startup, kv[0]...), 0), kv[1]...), 0)
			}
		}
		if err := c.send(0, append(startup, 0)); err != nil {
			return err
		}
		if err := c.authenticate(m.Username != "", user, password, m.PasswordFile != "", m.TLS); err != nil {
			if errors.Is(err, errPGAsked) {
				return nil
			}
			return err
		}
		return c.query(m)
	})
}

// pgSSLRequestSend asks the server to speak TLS and reads its one-byte answer.
func pgSSLRequestSend(conn net.Conn) error {
	req := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, 8), pgSSLRequest)
	if _, err := conn.Write(req); err != nil {
		return err
	}
	var b [1]byte
	if _, err := io.ReadFull(conn, b[:]); err != nil {
		return err
	}
	switch b[0] {
	case 'S':
		return nil
	case 'N':
		return &stepError{ReasonTLS, fmt.Errorf("the server does not offer TLS")}
	}
	return protocolError("not a PostgreSQL answer to the TLS request: %q", b[0])
}

// errPGAsked ends a check without a username: the server answered the startup message as a server
// does, asking how the probe signs in (or letting it in, or refusing its user).
var errPGAsked = errors.New("the server asked the probe to authenticate")

// authenticate answers the server's requests until it is ready for a query. Without login, the first
// authentication request (or an authorisation error) is enough: errPGAsked.
func (c *pgConn) authenticate(login bool, user, password string, hasPassword, overTLS bool) error {
	var sc *scram
	for {
		typ, body, err := c.recv()
		if err != nil {
			return err
		}
		switch typ {
		case 'R':
			if len(body) < 4 {
				return protocolError("a short authentication request")
			}
			if !login {
				return errPGAsked
			}
			code, data := binary.BigEndian.Uint32(body), body[4:]
			if code != 0 && code != 11 && code != 12 && !hasPassword {
				return authError("the server asks for a password; name a password file")
			}
			switch code {
			case 0: // signed in; wait for ReadyForQuery
			case 3:
				if !overTLS {
					return authError("the server asks for the password in clear text; the probe sends it only over TLS")
				}
				err = c.send('p', append([]byte(password), 0))
			case 5:
				if len(data) < 4 {
					return protocolError("an MD5 request without a salt")
				}
				inner := md5.Sum([]byte(password + user))                                   //nolint:gosec // G401: PostgreSQL's md5 authentication
				outer := md5.Sum(append([]byte(hex.EncodeToString(inner[:])), data[:4]...)) //nolint:gosec // G401: as above
				err = c.send('p', append([]byte("md5"+hex.EncodeToString(outer[:])), 0))
			case 10:
				if !bytes.Contains(data, []byte("SCRAM-SHA-256\x00")) {
					return authError("the server offers no SASL mechanism the probe knows (SCRAM-SHA-256)")
				}
				sc = newSCRAM(password)
				first := sc.clientFirst()
				msg := append([]byte("SCRAM-SHA-256\x00"), binary.BigEndian.AppendUint32(nil, uint32(len(first)))...)
				err = c.send('p', append(msg, first...))
			case 11:
				if sc == nil {
					return protocolError("a SASL continuation before SASL began")
				}
				var final string
				if final, err = sc.clientFinal(string(data)); err == nil {
					err = c.send('p', []byte(final))
				}
			case 12:
				if sc == nil {
					return protocolError("a SASL outcome before SASL began")
				}
				err = sc.verify(string(data))
			default:
				return authError("authentication method %d is not one the probe speaks (cleartext, MD5, SCRAM-SHA-256)", code)
			}
			if err != nil {
				return err
			}
		case 'E':
			if code, _ := pgError(body); !login && strings.HasPrefix(code, "28") {
				return errPGAsked // it refused the probe's own user: a server, and up
			}
			return pgFailure(body)
		case 'S', 'K', 'N':
		case 'Z':
			return nil
		default:
			return protocolError("not a PostgreSQL message: %q", typ)
		}
	}
}

// query runs the module's query (SELECT 1) and compares the first value of the first row.
func (c *pgConn) query(m SQLModule) error {
	q := m.Query
	if q == "" {
		q = "SELECT 1"
	}
	if err := c.send('Q', append([]byte(q), 0)); err != nil {
		return err
	}
	var value *string
	var failure error
	for {
		typ, body, err := c.recv()
		if err != nil {
			return err
		}
		switch typ {
		case 'D':
			if value == nil && len(body) >= 6 && binary.BigEndian.Uint16(body) > 0 {
				v := ""
				if n := int32(binary.BigEndian.Uint32(body[2:])); n > 0 && int(n) <= len(body)-6 {
					v = string(body[6 : 6+n])
				}
				value = &v
			}
		case 'E':
			if failure == nil {
				failure = pgFailure(body)
			}
		case 'T', 'C', 'I', 'N', 'S':
		case 'Z':
			_ = c.send('X', nil)
			if failure != nil {
				return failure
			}
			return compareExpected(m.Expect, value)
		default:
			return protocolError("not a PostgreSQL message: %q", typ)
		}
	}
}

// compareExpected wants value (the first of the first row; nil for no row) to be expect, when set.
func compareExpected(expect string, value *string) error {
	switch {
	case expect == "":
		return nil
	case value == nil:
		return answerError("the query returned no row; expected %q", expect)
	case *value != expect:
		return answerError("the query returned %.80q; expected %q", *value, expect)
	}
	return nil
}

// ---- SCRAM-SHA-256 (RFC 5802, RFC 7677), as PostgreSQL speaks it: without channel binding and with
// the user name left out of the messages (the startup message carries it).

type scram struct {
	password, nonce, clientFirstBare, authMessage string
	salted                                        []byte
}

func newSCRAM(password string) *scram {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return &scram{password: password, nonce: base64.RawStdEncoding.EncodeToString(b)}
}

func (s *scram) clientFirst() string {
	s.clientFirstBare = "n=,r=" + s.nonce
	return "n,," + s.clientFirstBare
}

func scramAttrs(msg string) map[byte]string {
	out := map[byte]string{}
	for _, part := range strings.Split(msg, ",") {
		if len(part) >= 2 && part[1] == '=' {
			out[part[0]] = part[2:]
		}
	}
	return out
}

func hmacSHA256(key []byte, msg string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(msg))
	return h.Sum(nil)
}

func (s *scram) clientFinal(serverFirst string) (string, error) {
	a := scramAttrs(serverFirst)
	salt, err := base64.StdEncoding.DecodeString(a['s'])
	iter, ierr := strconv.Atoi(a['i'])
	switch {
	case !strings.HasPrefix(a['r'], s.nonce) || len(a['r']) == len(s.nonce):
		return "", authError("SCRAM: the server's nonce does not extend the probe's")
	case err != nil || len(salt) == 0 || ierr != nil || iter < 1 || iter > 1<<20:
		return "", protocolError("SCRAM: an unreadable salt or iteration count")
	}
	s.salted, err = pbkdf2.Key(sha256.New, s.password, salt, iter, sha256.Size)
	if err != nil {
		return "", err
	}
	withoutProof := "c=biws,r=" + a['r']
	s.authMessage = s.clientFirstBare + "," + serverFirst + "," + withoutProof
	clientKey := hmacSHA256(s.salted, "Client Key")
	stored := sha256.Sum256(clientKey)
	sig := hmacSHA256(stored[:], s.authMessage)
	for i := range clientKey {
		clientKey[i] ^= sig[i]
	}
	return withoutProof + ",p=" + base64.StdEncoding.EncodeToString(clientKey), nil
}

// verify checks the server's signature: the server knew the password too.
func (s *scram) verify(serverFinal string) error {
	a := scramAttrs(serverFinal)
	if e, ok := a['e']; ok {
		return authError("SCRAM: %s", e)
	}
	got, err := base64.StdEncoding.DecodeString(a['v'])
	want := hmacSHA256(hmacSHA256(s.salted, "Server Key"), s.authMessage)
	if err != nil || !hmac.Equal(got, want) {
		return authError("SCRAM: the server's signature does not match")
	}
	return nil
}
