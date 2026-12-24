package probe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"strconv"

	"github.com/openlinkos/beacon/internal/mysqlwire"
)

// ---- mysql

// MySQL's (and MariaDB's) client/server protocol: the server's greeting (the handshake), optionally
// TLS, sign-in with mysql_native_password or caching_sha2_password (whose full authentication sends
// the password over TLS, or encrypted with the server's RSA key as `mysql --get-server-public-key`
// does), then COM_PING or a query over the text protocol.

// myAuthErrors are the server's error codes that mean the credentials or the account were refused.
var myAuthErrors = []uint16{1044, 1045, 1130, 1142, 1227, 1251, 1698, 1862, 3118}

type myConn struct {
	conn net.Conn
	rd   *bufio.Reader
	seq  byte
}

func (c *myConn) read() ([]byte, error) {
	var h [4]byte
	if _, err := io.ReadFull(c.rd, h[:]); err != nil {
		return nil, err
	}
	n := int(h[0]) | int(h[1])<<8 | int(h[2])<<16
	if n > maxServiceMessage {
		return nil, protocolError("a MySQL packet of %d bytes", n)
	}
	c.seq = h[3] + 1
	b := make([]byte, n)
	if _, err := io.ReadFull(c.rd, b); err != nil {
		return nil, err
	}
	return b, nil
}

func (c *myConn) write(b []byte) error {
	_, err := c.conn.Write(mysqlwire.Packets(&c.seq, b))
	return err
}

// command starts a command (its sequence numbers start again) and reads the first packet back.
func (c *myConn) command(b []byte) ([]byte, error) {
	c.seq = 0
	if err := c.write(b); err != nil {
		return nil, err
	}
	pkt, err := c.read()
	if err == nil && len(pkt) == 0 {
		err = protocolError("an empty MySQL packet")
	}
	return pkt, err
}

// myError reads an ERR packet: auth for a refused sign-in, banner otherwise.
func myError(pkt []byte) error {
	if len(pkt) < 3 {
		return protocolError("a short MySQL error")
	}
	code, msg := binary.LittleEndian.Uint16(pkt[1:]), pkt[3:]
	if len(msg) >= 6 && msg[0] == '#' {
		msg = msg[6:]
	}
	reason := ReasonBanner
	if slices.Contains(myAuthErrors, code) {
		reason = ReasonAuth
	}
	return &stepError{reason, &myServerError{code: code, msg: string(msg)}}
}

type myServerError struct {
	code uint16
	msg  string
}

func (e *myServerError) Error() string {
	return "MySQL error " + strconv.Itoa(int(e.code)) + ": " + e.msg
}

func parseGreeting(b []byte) (mysqlwire.Greeting, error) {
	switch {
	case len(b) > 0 && b[0] == 0xff:
		return mysqlwire.Greeting{}, myError(b)
	case len(b) == 0 || b[0] != mysqlwire.GreetingVersion:
		return mysqlwire.Greeting{}, protocolError("not a MySQL handshake")
	}
	g, ok := mysqlwire.ParseGreeting(b)
	if !ok {
		return g, protocolError("a short MySQL handshake")
	}
	return g, nil
}

// myScramble is the answer to the server's nonce that proves the password, for plugin.
func myScramble(plugin, password string, nonce []byte) ([]byte, error) {
	proof, ok := mysqlwire.Scramble(plugin, password, nonce)
	if !ok {
		return nil, authError("authentication plugin %q is not one the probe speaks (%s, %s)", plugin, mysqlwire.NativePassword, mysqlwire.CachingSHA2)
	}
	return proof, nil
}

func (p *Prober) mysql(ctx context.Context, m SQLModule, target string) Result {
	password, err := p.secret("mysql.password_file", m.PasswordFile)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	plain := m.ServiceTLS
	plain.TLS = false // asked for in the protocol, below
	addr := withPort(target, "3306")
	return p.serviceRun(ctx, m.IPConfig, plain, addr, "3306", func(conn net.Conn, r *Result) error {
		c := &myConn{conn: conn, rd: bufio.NewReader(conn)}
		pkt, err := c.read()
		if err != nil {
			return err
		}
		g, err := parseGreeting(pkt)
		var se *myServerError
		if errors.As(err, &se) && se.code == 1130 && m.Username == "" && !m.TLS {
			return nil // it refused the probe's address: a server, and up
		}
		if err != nil {
			return err
		}
		if g.Caps&mysqlwire.ClientProtocol41 == 0 || g.Caps&mysqlwire.ClientSecureConnection == 0 {
			return protocolError("a server older than MySQL 4.1 (%.40q)", g.Version)
		}
		caps := mysqlwire.ClientLongPassword | mysqlwire.ClientProtocol41 | mysqlwire.ClientSecureConnection | mysqlwire.ClientTransactions | mysqlwire.ClientPluginAuth
		if m.Database != "" {
			caps |= mysqlwire.ClientConnectWithDB
		}
		if m.TLS {
			if g.Caps&mysqlwire.ClientSSL == 0 {
				return &stepError{ReasonTLS, errors.New("the server does not offer TLS")}
			}
			caps |= mysqlwire.ClientSSL
		}
		caps &= g.Caps
		head := binary.LittleEndian.AppendUint32(nil, caps)
		head = binary.LittleEndian.AppendUint32(head, mysqlwire.MaxPayload)
		head = append(append(head, 33), make([]byte, 23)...) // utf8_general_ci, then reserved
		if m.TLS {
			if err := c.write(head); err != nil {
				return err
			}
			tc, err := p.startTLS(ctx, conn, addr, m.TLSConfig, r)
			if err != nil {
				return err
			}
			c.conn, c.rd = tc, bufio.NewReader(tc)
		}
		if m.Username == "" {
			return nil // the greeting (and TLS) is as far as the probe goes without a user
		}
		plugin := g.Plugin
		if plugin != mysqlwire.CachingSHA2 {
			plugin = mysqlwire.NativePassword // the server switches the probe to the user's own when it is another
		}
		auth, err := myScramble(plugin, password, g.Nonce)
		if err != nil {
			return err
		}
		resp := append(append(head, m.Username...), 0, byte(len(auth)))
		resp = append(resp, auth...)
		if caps&mysqlwire.ClientConnectWithDB != 0 {
			resp = append(append(resp, m.Database...), 0)
		}
		if caps&mysqlwire.ClientPluginAuth != 0 {
			resp = append(append(resp, plugin...), 0)
		}
		if err := c.write(resp); err != nil {
			return err
		}
		if err := c.signIn(plugin, password, g.Nonce, m.TLS); err != nil {
			return err
		}
		defer func() { c.seq = 0; _ = c.write([]byte{0x01}) }() // COM_QUIT
		if m.Query == "" {
			pkt, err := c.command([]byte{0x0e}) // COM_PING
			switch {
			case err != nil:
				return err
			case pkt[0] == 0xff:
				return myError(pkt)
			case pkt[0] != 0x00:
				return protocolError("not an answer to COM_PING")
			}
			return nil
		}
		value, err := c.query(m.Query)
		if err != nil {
			return err
		}
		return compareExpected(m.Expect, value)
	})
}

// signIn follows the server's answers to the handshake response until it says OK.
func (c *myConn) signIn(plugin, password string, nonce []byte, overTLS bool) error {
	askedKey := false
	for range 6 {
		pkt, err := c.read()
		if err != nil {
			return err
		}
		if len(pkt) == 0 {
			return protocolError("an empty MySQL packet")
		}
		var resp []byte
		switch {
		case pkt[0] == 0x00:
			return nil
		case pkt[0] == 0xff:
			return myError(pkt)
		case pkt[0] == 0xfe: // switch to the user's plugin, with a new nonce
			rest := pkt[1:]
			end := bytes.IndexByte(rest, 0)
			if end < 0 {
				return protocolError("an unreadable authentication switch")
			}
			plugin, nonce = string(rest[:end]), bytes.TrimSuffix(rest[end+1:], []byte{0})
			if plugin == mysqlwire.ClearPassword {
				if !overTLS {
					return authError("the server asks for the password in clear text; the probe sends it only over TLS")
				}
				resp = append([]byte(password), 0)
			} else if resp, err = myScramble(plugin, password, nonce); err != nil {
				return err
			}
		case pkt[0] == 0x01 && plugin == mysqlwire.CachingSHA2 && len(pkt) == 2 && pkt[1] == 3:
			continue // the server knew the password's hash: OK follows
		case pkt[0] == 0x01 && plugin == mysqlwire.CachingSHA2 && len(pkt) == 2 && pkt[1] == 4:
			if overTLS {
				resp = append([]byte(password), 0)
			} else {
				resp, askedKey = []byte{0x02}, true // the server's RSA key, to send the password with
			}
		case pkt[0] == 0x01 && plugin == mysqlwire.CachingSHA2 && askedKey:
			if resp, err = myRSAPassword(pkt[1:], password, nonce); err != nil {
				return err
			}
		default:
			return protocolError("an unexpected answer while signing in (0x%02x)", pkt[0])
		}
		if err := c.write(resp); err != nil {
			return err
		}
	}
	return protocolError("too many exchanges while signing in")
}

// myRSAPassword encrypts the password, mixed with the nonce, to the server's RSA key.
func myRSAPassword(key []byte, password string, nonce []byte) ([]byte, error) {
	out, err := mysqlwire.EncryptPassword(key, password, nonce)
	var bad mysqlwire.KeyError
	if errors.As(err, &bad) {
		return nil, protocolError("%w", err)
	}
	return out, err
}

// query runs a query over the text protocol and returns the first value of the first row (nil for
// none, or NULL), reading the rest of the result to its end.
func (c *myConn) query(q string) (*string, error) {
	pkt, err := c.command(append([]byte{0x03}, q...)) // COM_QUERY
	switch {
	case err != nil:
		return nil, err
	case pkt[0] == 0xff:
		return nil, myError(pkt)
	case pkt[0] == 0x00:
		return nil, nil // a statement without rows
	}
	cols, _, ok := mysqlwire.Lenenc(pkt)
	if !ok || cols == 0 {
		return nil, protocolError("an unreadable result")
	}
	for range cols + 1 { // the columns' definitions, then EOF
		if _, err := c.read(); err != nil {
			return nil, err
		}
	}
	var value *string
	for {
		row, err := c.read()
		switch {
		case err != nil:
			return nil, err
		case len(row) == 0:
			return nil, protocolError("an empty row")
		case row[0] == 0xfe && len(row) < 9:
			return value, nil
		case row[0] == 0xff:
			return nil, myError(row)
		case value == nil && row[0] != 0xfb:
			n, rest, ok := mysqlwire.Lenenc(row)
			if !ok || uint64(len(rest)) < n {
				return nil, protocolError("an unreadable row")
			}
			v := string(rest[:n])
			value = &v
		}
	}
}
