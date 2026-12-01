package probe

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // G505: mysql_native_password and the RSA padding MySQL uses are SHA-1 by definition
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"slices"
	"strconv"
)

// ---- mysql

// MySQL's (and MariaDB's) client/server protocol: the server's greeting (the handshake), optionally
// TLS, sign-in with mysql_native_password or caching_sha2_password (whose full authentication sends
// the password over TLS, or encrypted with the server's RSA key as `mysql --get-server-public-key`
// does), then COM_PING or a query over the text protocol.

const (
	myLongPassword   = 0x1
	myConnectWithDB  = 0x8
	myProtocol41     = 0x200
	mySSL            = 0x800
	myTransactions   = 0x2000
	mySecureConn     = 0x8000
	myPluginAuth     = 0x80000
	myNativePassword = "mysql_native_password" //nolint:gosec // G101: a plugin's name, not a credential
	myCachingSHA2    = "caching_sha2_password"
)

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
	h := []byte{byte(len(b)), byte(len(b) >> 8), byte(len(b) >> 16), c.seq}
	c.seq++
	_, err := c.conn.Write(append(h, b...))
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

type myGreeting struct {
	version string
	caps    uint32
	nonce   []byte
	plugin  string
}

func parseGreeting(b []byte) (myGreeting, error) {
	var g myGreeting
	switch {
	case len(b) > 0 && b[0] == 0xff:
		return g, myError(b)
	case len(b) == 0 || b[0] != 10:
		return g, protocolError("not a MySQL handshake")
	}
	rest := b[1:]
	end := bytes.IndexByte(rest, 0)
	if end < 0 || len(rest) < end+1+4+8+1+2 {
		return g, protocolError("a short MySQL handshake")
	}
	g.version = string(rest[:end])
	rest = rest[end+1+4:] // the version, then the connection id
	g.nonce = append([]byte{}, rest[:8]...)
	g.caps = uint32(binary.LittleEndian.Uint16(rest[9:]))
	rest = rest[11:]
	if len(rest) >= 16 { // character set, status, the upper capabilities, the nonce's length, reserved
		g.caps |= uint32(binary.LittleEndian.Uint16(rest[3:])) << 16
		n := max(13, int(rest[5])-8)
		rest = rest[16:]
		if g.caps&mySecureConn != 0 && len(rest) >= n {
			g.nonce = append(g.nonce, bytes.TrimSuffix(rest[:n], []byte{0})...)
			rest = rest[n:]
		}
		if g.caps&myPluginAuth != 0 {
			if end := bytes.IndexByte(rest, 0); end >= 0 {
				rest = rest[:end]
			}
			g.plugin = string(rest)
		}
	}
	return g, nil
}

// myScramble is the answer to the server's nonce that proves the password, for plugin.
func myScramble(plugin, password string, nonce []byte) ([]byte, error) {
	if password == "" {
		return nil, nil
	}
	var a, b []byte
	switch plugin {
	case myNativePassword:
		s1 := sha1.Sum([]byte(password))                      //nolint:gosec // G401: the protocol's
		s2 := sha1.Sum(s1[:])                                 //nolint:gosec // G401: the protocol's
		s3 := sha1.Sum(append(slices.Clone(nonce), s2[:]...)) //nolint:gosec // G401: the protocol's
		a, b = s1[:], s3[:]
	case myCachingSHA2:
		m1 := sha256.Sum256([]byte(password))
		m2 := sha256.Sum256(m1[:])
		m3 := sha256.Sum256(append(m2[:], nonce...))
		a, b = m1[:], m3[:]
	default:
		return nil, authError("authentication plugin %q is not one the probe speaks (%s, %s)", plugin, myNativePassword, myCachingSHA2)
	}
	for i := range a {
		a[i] ^= b[i]
	}
	return a, nil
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
		if g.caps&myProtocol41 == 0 || g.caps&mySecureConn == 0 {
			return protocolError("a server older than MySQL 4.1 (%.40q)", g.version)
		}
		caps := uint32(myLongPassword | myProtocol41 | mySecureConn | myTransactions | myPluginAuth)
		if m.Database != "" {
			caps |= myConnectWithDB
		}
		if m.TLS {
			if g.caps&mySSL == 0 {
				return &stepError{ReasonTLS, errors.New("the server does not offer TLS")}
			}
			caps |= mySSL
		}
		caps &= g.caps
		head := binary.LittleEndian.AppendUint32(nil, caps)
		head = binary.LittleEndian.AppendUint32(head, 1<<24-1)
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
		plugin := g.plugin
		if plugin != myCachingSHA2 {
			plugin = myNativePassword // the server switches the probe to the user's own when it is another
		}
		auth, err := myScramble(plugin, password, g.nonce)
		if err != nil {
			return err
		}
		resp := append(append(head, m.Username...), 0, byte(len(auth)))
		resp = append(resp, auth...)
		if caps&myConnectWithDB != 0 {
			resp = append(append(resp, m.Database...), 0)
		}
		if caps&myPluginAuth != 0 {
			resp = append(append(resp, plugin...), 0)
		}
		if err := c.write(resp); err != nil {
			return err
		}
		if err := c.signIn(plugin, password, g.nonce, m.TLS); err != nil {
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
			if plugin == "mysql_clear_password" {
				if !overTLS {
					return authError("the server asks for the password in clear text; the probe sends it only over TLS")
				}
				resp = append([]byte(password), 0)
			} else if resp, err = myScramble(plugin, password, nonce); err != nil {
				return err
			}
		case pkt[0] == 0x01 && plugin == myCachingSHA2 && len(pkt) == 2 && pkt[1] == 3:
			continue // the server knew the password's hash: OK follows
		case pkt[0] == 0x01 && plugin == myCachingSHA2 && len(pkt) == 2 && pkt[1] == 4:
			if overTLS {
				resp = append([]byte(password), 0)
			} else {
				resp, askedKey = []byte{0x02}, true // the server's RSA key, to send the password with
			}
		case pkt[0] == 0x01 && plugin == myCachingSHA2 && askedKey:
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

// myRSAPassword encrypts the password, with a NUL and mixed with the nonce, to the server's RSA key.
func myRSAPassword(key []byte, password string, nonce []byte) ([]byte, error) {
	block, _ := pem.Decode(key)
	if block == nil || len(nonce) == 0 {
		return nil, protocolError("the server's RSA key is not PEM")
	}
	var pub *rsa.PublicKey
	if k, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		pub, _ = k.(*rsa.PublicKey)
	} else if k, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		pub = k
	}
	if pub == nil {
		return nil, protocolError("the server's key is not an RSA public key")
	}
	plain := append([]byte(password), 0)
	for i := range plain {
		plain[i] ^= nonce[i%len(nonce)]
	}
	return rsa.EncryptOAEP(sha1.New(), rand.Reader, pub, plain, nil) //nolint:gosec // G401: MySQL's padding is OAEP with SHA-1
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
	cols, _, ok := lenenc(pkt)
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
			n, used, ok := lenenc(row)
			if !ok || uint64(len(row)-used) < n {
				return nil, protocolError("an unreadable row")
			}
			v := string(row[used : used+int(n)])
			value = &v
		}
	}
}

// lenenc reads a length-encoded integer: its value and how many bytes it took.
func lenenc(b []byte) (uint64, int, bool) {
	if len(b) == 0 {
		return 0, 0, false
	}
	size := map[byte]int{0xfc: 2, 0xfd: 3, 0xfe: 8}[b[0]]
	switch {
	case b[0] < 0xfb:
		return uint64(b[0]), 1, true
	case size == 0 || len(b) < 1+size:
		return 0, 0, false
	}
	var v uint64
	for i := size; i >= 1; i-- {
		v = v<<8 | uint64(b[i])
	}
	return v, 1 + size, true
}
