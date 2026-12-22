package sqlwire

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // G505: mysql_native_password and the RSA padding MySQL uses are SHA-1 by definition
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// MySQL's (and MariaDB's) client/server protocol, the client's side: every packet is a 3-byte length,
// a sequence number and a payload, one of 16 MiB - 1 bytes continued by the next. The server greets
// first (protocol 10); the client asks for TLS when it wants it, then answers with its user, a proof of
// the password for the server's nonce and its database; the server may switch the client to the
// user's own authentication plugin. Statements go over the text protocol (COM_QUERY).

// MySQL's capability flags, as Conn.Caps and MyHello.Caps hold them.
const (
	MyClientLongPassword     uint32 = 1 << 0
	MyClientFoundRows        uint32 = 1 << 1
	MyClientConnectWithDB    uint32 = 1 << 3
	MyClientCompress         uint32 = 1 << 5
	MyClientLocalFiles       uint32 = 1 << 7
	MyClientProtocol41       uint32 = 1 << 9
	MyClientSSL              uint32 = 1 << 11
	MyClientTransactions     uint32 = 1 << 13
	MyClientSecureConnection uint32 = 1 << 15
	MyClientMultiStatements  uint32 = 1 << 16
	MyClientMultiResults     uint32 = 1 << 17
	MyClientPSMultiResults   uint32 = 1 << 18
	MyClientPluginAuth       uint32 = 1 << 19
	MyClientConnectAttrs     uint32 = 1 << 20
	MyClientPluginAuthLenenc uint32 = 1 << 21
	MyClientSessionTrack     uint32 = 1 << 23
	MyClientDeprecateEOF     uint32 = 1 << 24
	MyClientOptionalMetadata uint32 = 1 << 25 // results without their columns' definitions, which the reader of a relay counts on
	MyClientZstdCompression  uint32 = 1 << 26
	MyClientQueryAttributes  uint32 = 1 << 27
	MyClientMultiFactorAuth  uint32 = 1 << 28
)

// The server's status flags Beacon reads.
const (
	myMoreResults         = 0x0008 // SERVER_MORE_RESULTS_EXISTS
	mySessionStateChanged = 0x4000 // SERVER_SESSION_STATE_CHANGED
)

const (
	myUTF8MB4         = 45 // utf8mb4_general_ci
	myMaxPayload      = 1<<24 - 1
	myNativePassword  = "mysql_native_password" //nolint:gosec // G101: a plugin's name, not a credential
	myCachingSHA2     = "caching_sha2_password"
	myClearPassword   = "mysql_clear_password"
	myComQuery        = 0x03
	myComQuit         = 0x01
	myGreetingVersion = 10
)

// myRead reads a packet of at most limit bytes, joining one of 16 MiB - 1 bytes with those continuing
// it.
func (c *Conn) myRead(limit int) ([]byte, error) {
	var out []byte
	for {
		var h [4]byte
		if _, err := io.ReadFull(c.rd, h[:]); err != nil {
			return nil, lost(err)
		}
		n := int(h[0]) | int(h[1])<<8 | int(h[2])<<16
		switch {
		case h[3] != c.seq:
			return nil, fmt.Errorf("%w: a packet out of order (%d, not %d)", ErrProtocol, h[3], c.seq)
		case len(out)+n > limit:
			return nil, fmt.Errorf("%w: a MySQL packet over %d bytes", ErrProtocol, limit)
		}
		c.seq++
		start := len(out)
		out = slices.Grow(out, n)[:start+n]
		if _, err := io.ReadFull(c.rd, out[start:]); err != nil {
			return nil, lost(err)
		}
		if n < myMaxPayload {
			if out == nil {
				out = []byte{}
			}
			return out, nil
		}
	}
}

// myWrite writes payload as one packet, or as several when it is 16 MiB - 1 bytes or more.
func (c *Conn) myWrite(payload []byte) error {
	if _, err := c.conn.Write(myPackets(nil, &c.seq, payload)); err != nil {
		return lost(err)
	}
	return nil
}

// myPackets appends payload to b as packets numbered from *seq on.
func myPackets(b []byte, seq *byte, payload []byte) []byte {
	for {
		n := min(len(payload), myMaxPayload)
		b = append(b, byte(n), byte(n>>8), byte(n>>16), *seq)
		b = append(b, payload[:n]...)
		*seq++
		payload = payload[n:]
		if n < myMaxPayload {
			return b
		}
	}
}

// myGreeting is a server's greeting (Handshake v10).
type myGreeting struct {
	version string
	connID  uint32
	caps    uint32
	charset byte
	status  uint16
	nonce   []byte
	plugin  string
}

// myGreet reads the server's greeting. An ERR in its place fails as ErrUnreachable, with the server's
// code and message.
func (c *Conn) myGreet() (myGreeting, error) {
	pkt, err := c.myRead(maxSignIn)
	if err != nil {
		return myGreeting{}, err
	}
	if len(pkt) > 0 && pkt[0] == 0xff {
		e := myServerError(pkt)
		return myGreeting{}, fmt.Errorf("%w: %s", ErrUnreachable, e.text())
	}
	g, err := parseGreeting(pkt)
	if err != nil {
		return g, err
	}
	c.version = g.version
	return g, nil
}

// parseGreeting reads a Handshake v10: the protocol's version, the server's version ended by a NUL,
// the connection's ID, the first 8 bytes of the nonce, a filler, the lower 2 bytes of the capabilities,
// the character set, the status flags, the upper 2 bytes of the capabilities, the nonce's length, 10
// reserved bytes, the rest of the nonce, and the authentication plugin's name.
func parseGreeting(b []byte) (myGreeting, error) {
	var g myGreeting
	if len(b) == 0 || b[0] != myGreetingVersion {
		return g, fmt.Errorf("%w: not a MySQL greeting", ErrProtocol)
	}
	version, rest, ok := cutNUL(b[1:])
	if !ok || len(rest) < 4+8+1+2 {
		return g, fmt.Errorf("%w: a short MySQL greeting", ErrProtocol)
	}
	g.version = string(version)
	g.connID = binary.LittleEndian.Uint32(rest)
	g.nonce = bytes.Clone(rest[4:12])
	g.caps = uint32(binary.LittleEndian.Uint16(rest[13:]))
	rest = rest[15:]
	if len(rest) >= 16 { // the character set, the status, the upper capabilities, the nonce's length, reserved
		g.charset = rest[0]
		g.status = binary.LittleEndian.Uint16(rest[1:])
		g.caps |= uint32(binary.LittleEndian.Uint16(rest[3:])) << 16
		n := max(13, int(rest[5])-8)
		rest = rest[16:]
		if g.caps&MyClientSecureConnection != 0 && len(rest) >= n {
			g.nonce = append(g.nonce, bytes.TrimSuffix(rest[:n], []byte{0})...)
			rest = rest[n:]
		}
		if g.caps&MyClientPluginAuth != 0 {
			if plugin, _, ok := cutNUL(rest); ok {
				rest = plugin
			}
			g.plugin = string(rest)
		}
	}
	if g.caps&MyClientProtocol41 == 0 || g.caps&MyClientSecureConnection == 0 {
		return g, fmt.Errorf("%w: a server older than MySQL 4.1 (%.40q)", ErrProtocol, g.version)
	}
	return g, nil
}

// mySignIn signs in to a server that greeted with g, as l to database, asking for caps (with what
// signing in needs; those the server offers), with charset and maxPacket.
func (c *Conn) mySignIn(ctx context.Context, cfg *tls.Config, g myGreeting, l Login, database string, caps uint32, charset byte, maxPacket uint32) error {
	if strings.IndexByte(l.User, 0) >= 0 || strings.IndexByte(database, 0) >= 0 {
		return fmt.Errorf("%w: the user and the database cannot hold a NUL character", ErrSignIn)
	}
	caps |= MyClientProtocol41 | MyClientSecureConnection | MyClientPluginAuth
	caps &^= MyClientConnectWithDB | MyClientSSL
	if database != "" {
		caps |= MyClientConnectWithDB
	}
	if cfg != nil {
		if g.caps&MyClientSSL == 0 {
			return fmt.Errorf("%w: the server does not offer TLS", ErrTLS)
		}
		caps |= MyClientSSL
	}
	caps &= g.caps
	c.caps = caps
	head := binary.LittleEndian.AppendUint32(nil, caps)
	head = binary.LittleEndian.AppendUint32(head, maxPacket)
	head = append(append(head, charset), make([]byte, 23)...)
	if cfg != nil {
		if err := c.myWrite(head); err != nil {
			return err
		}
		if err := c.startTLS(ctx, cfg); err != nil {
			return err
		}
	}
	plugin := g.plugin
	if plugin != myCachingSHA2 {
		plugin = myNativePassword // the server switches Beacon to the user's own plugin when it is another
	}
	auth, err := myScramble(plugin, l.Password, g.nonce)
	if err != nil {
		return err
	}
	resp := append(append(head, l.User...), 0, byte(len(auth))) // a length byte, as lenenc for under 251
	resp = append(resp, auth...)
	if caps&MyClientConnectWithDB != 0 {
		resp = append(append(resp, database...), 0)
	}
	if caps&MyClientPluginAuth != 0 {
		resp = append(append(resp, plugin...), 0)
	}
	if err := c.myWrite(resp); err != nil {
		return err
	}
	return c.myAuthenticate(plugin, l.Password, g.nonce, cfg != nil)
}

// myAuthenticate follows the server's answers to the handshake response until it says OK, keeping the
// OK's status flags.
func (c *Conn) myAuthenticate(plugin, password string, nonce []byte, overTLS bool) error {
	askedKey := false
	for range 8 {
		pkt, err := c.myRead(maxSignIn)
		if err != nil {
			return err
		}
		if len(pkt) == 0 {
			return fmt.Errorf("%w: an empty packet while signing in", ErrProtocol)
		}
		var resp []byte
		switch {
		case pkt[0] == 0x00:
			ok, valid := c.parseOK(pkt)
			if !valid {
				return fmt.Errorf("%w: an unreadable OK", ErrProtocol)
			}
			c.status = ok.status
			return nil
		case pkt[0] == 0xff:
			return mySignInFailure(pkt, password)
		case pkt[0] == 0xfe: // a switch to the user's plugin, with a new nonce
			name, data, ok := cutNUL(pkt[1:])
			if !ok {
				return fmt.Errorf("%w: an authentication switch to the protocol of MySQL 4.0", ErrSignIn)
			}
			plugin, nonce = string(name), bytes.TrimSuffix(data, []byte{0})
			if plugin == myClearPassword {
				if !overTLS {
					return fmt.Errorf("%w: the server asks for the password in clear text; Beacon sends it only over TLS", ErrSignIn)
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
		case pkt[0] == 0x02:
			return fmt.Errorf("%w: the server asks for another factor of authentication, which Beacon does not have", ErrSignIn)
		default:
			return fmt.Errorf("%w: an unexpected answer while signing in (0x%02x)", ErrProtocol, pkt[0])
		}
		if err := c.myWrite(resp); err != nil {
			return err
		}
	}
	return fmt.Errorf("%w: too many exchanges while signing in", ErrProtocol)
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
		return nil, fmt.Errorf("%w: authentication plugin %.64q is not one Beacon speaks (%s, %s; %s over TLS)", ErrSignIn,
			plugin, myNativePassword, myCachingSHA2, myClearPassword)
	}
	for i := range a {
		a[i] ^= b[i]
	}
	return a, nil
}

// myRSAPassword encrypts the password, with a NUL and mixed with the nonce, to the server's RSA key.
func myRSAPassword(key []byte, password string, nonce []byte) ([]byte, error) {
	block, _ := pem.Decode(key)
	if block == nil || len(nonce) == 0 {
		return nil, fmt.Errorf("%w: the server's RSA key is not PEM", ErrProtocol)
	}
	var pub *rsa.PublicKey
	if k, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		pub, _ = k.(*rsa.PublicKey)
	} else if k, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		pub = k
	}
	if pub == nil {
		return nil, fmt.Errorf("%w: the server's key is not an RSA public key", ErrProtocol)
	}
	plain := append([]byte(password), 0)
	for i := range plain {
		plain[i] ^= nonce[i%len(nonce)]
	}
	out, err := rsa.EncryptOAEP(sha1.New(), rand.Reader, pub, plain, nil) //nolint:gosec // G401: MySQL's padding is OAEP with SHA-1
	if err != nil {
		return nil, fmt.Errorf("%w: the server's RSA key does not take the password: %w", ErrProtocol, err)
	}
	return out, nil
}

// mySignInFailure is the error for an ERR while signing in, with the server's code, state and message:
// ErrSignIn, except for a server that cannot take a session (too many connections, shutting down:
// ErrUnreachable) or that did not understand the handshake (ErrProtocol).
func mySignInFailure(pkt []byte, password string) error {
	e := myServerError(pkt)
	kind := ErrSignIn
	switch e.Code {
	case "1040", "1053":
		kind = ErrUnreachable
	case "1043":
		kind = ErrProtocol
	}
	return fmt.Errorf("%w: %s", kind, redact(e.text(), password))
}

// myServerError reads an ERR packet: its code, and with PROTOCOL_41 a # and a 5-character SQLSTATE,
// then the message.
func myServerError(pkt []byte) *ServerError {
	if len(pkt) < 3 {
		return &ServerError{Code: "0", Message: "a short MySQL error"}
	}
	e := &ServerError{Code: strconv.Itoa(int(binary.LittleEndian.Uint16(pkt[1:])))}
	msg := pkt[3:]
	if len(msg) >= 6 && msg[0] == '#' {
		e.State, msg = string(msg[1:6]), msg[6:]
	}
	e.Message = string(msg[:min(len(msg), maxError)])
	return e
}

// text is the error as the mysql client shows it: its code, its state, its message.
func (e *ServerError) text() string {
	if e.State != "" {
		return e.Code + " (" + e.State + ") " + e.Message
	}
	return e.Code + " " + e.Message
}

// myOK is what an OK packet says.
type myOK struct {
	affected uint64
	status   uint16
	info     string
}

// parseOK reads an OK packet (or an EOF packet in its place, with DEPRECATE_EOF): its header, the rows
// affected, the last insert ID, the status flags, the warnings and the info string.
func (c *Conn) parseOK(pkt []byte) (myOK, bool) {
	var ok myOK
	affected, rest, good := MyLenenc(pkt[1:])
	if !good {
		return ok, false
	}
	if _, rest, good = MyLenenc(rest); !good || len(rest) < 4 {
		return ok, false
	}
	ok.affected, ok.status = affected, binary.LittleEndian.Uint16(rest)
	rest = rest[4:]
	if c.caps&MyClientSessionTrack != 0 {
		if n, after, good := MyLenenc(rest); good && uint64(len(after)) >= n {
			rest = after[:n]
		} else {
			rest = nil
		}
	}
	ok.info = string(rest)
	return ok, true
}

// myQuery runs statement with COM_QUERY and reads every result to the last.
func (c *Conn) myQuery(statement string, lim Limits) (Result, error) {
	c.seq = 0
	if err := c.myWrite(append([]byte{myComQuery}, statement...)); err != nil {
		return Result{}, err
	}
	for {
		pkt, err := c.myRead(maxMessage)
		if err != nil {
			return Result{}, err
		}
		if len(pkt) == 0 {
			return Result{}, fmt.Errorf("%w: an empty packet in place of a result", ErrProtocol)
		}
		var r Result
		more := false
		switch pkt[0] {
		case 0x00:
			ok, valid := c.parseOK(pkt)
			if !valid {
				return Result{}, fmt.Errorf("%w: an unreadable OK", ErrProtocol)
			}
			r.RowCount, r.Tag, more = int64(ok.affected), ok.info, ok.status&myMoreResults != 0
		case 0xff:
			r.Error = myServerError(pkt)
			return r, nil
		case 0xfb: // LOCAL INFILE: an empty file, then the statement's result
			if err := c.myWrite(nil); err != nil {
				return Result{}, err
			}
			continue
		default:
			if more, err = c.myResultSet(pkt, &r, lim); err != nil {
				return Result{}, err
			}
			if r.Error != nil {
				return r, nil
			}
		}
		if !more {
			return r, nil
		}
	}
}

// myResultSet reads a result set whose first packet (its column count) is first: the columns'
// definitions, an EOF, the rows, an EOF (or an ERR). It says whether more results follow.
func (c *Conn) myResultSet(first []byte, r *Result, lim Limits) (bool, error) {
	n, rest, ok := MyLenenc(first)
	if !ok || n == 0 || n > maxColumns || len(rest) != 0 {
		return false, fmt.Errorf("%w: an unreadable result", ErrProtocol)
	}
	r.Columns = make([]Column, 0, n)
	names := 0
	for range n {
		pkt, err := c.myRead(maxSignIn)
		if err != nil {
			return false, err
		}
		col, ok := myColumn(pkt)
		if !ok {
			return false, fmt.Errorf("%w: an unreadable column definition", ErrProtocol)
		}
		if names += len(col.Name); names > maxNames {
			return false, fmt.Errorf("%w: columns whose names are over %d bytes", ErrProtocol, maxNames)
		}
		r.Columns = append(r.Columns, col)
	}
	pkt, err := c.myRead(maxSignIn)
	if err != nil {
		return false, err
	}
	if !myEOF(pkt) {
		return false, fmt.Errorf("%w: no EOF after the columns' definitions", ErrProtocol)
	}
	used := 0
	for {
		pkt, err := c.myRead(maxMessage)
		switch {
		case err != nil:
			return false, err
		case len(pkt) == 0:
			return false, fmt.Errorf("%w: an empty row", ErrProtocol)
		case myEOF(pkt):
			return len(pkt) >= 5 && binary.LittleEndian.Uint16(pkt[3:])&myMoreResults != 0, nil
		case pkt[0] == 0xff:
			r.Error = myServerError(pkt)
			return false, nil
		}
		r.RowCount++
		if r.Truncated {
			continue
		}
		values, ok := myRow(pkt, len(r.Columns))
		if !ok {
			return false, fmt.Errorf("%w: an unreadable row", ErrProtocol)
		}
		r.keep(lim, &used, values)
	}
}

// myEOF is whether pkt is an EOF packet: 0xfe and short (a row starting so is 9 bytes or longer).
func myEOF(pkt []byte) bool { return len(pkt) > 0 && pkt[0] == 0xfe && len(pkt) < 9 }

// myRow reads a row of the text protocol: each value a length-encoded string, or 0xfb for NULL.
func myRow(pkt []byte, columns int) ([][]byte, bool) {
	values := make([][]byte, columns)
	for i := range columns {
		if len(pkt) > 0 && pkt[0] == 0xfb {
			pkt = pkt[1:]
			continue
		}
		n, rest, ok := MyLenenc(pkt)
		if !ok || uint64(len(rest)) < n {
			return nil, false
		}
		values[i], pkt = rest[:n:n], rest[n:]
	}
	return values, len(pkt) == 0
}

// myColumn reads a column's definition (ColumnDefinition41): its catalogue, schema, table and the
// table's own name, its name and its own name, then the fixed fields' length, the character set, the
// column's length, its type, flags and decimals.
func myColumn(pkt []byte) (Column, bool) {
	var col Column
	rest := pkt
	for i := range 6 {
		n, after, ok := MyLenenc(rest)
		if !ok || uint64(len(after)) < n {
			return col, false
		}
		if i == 4 {
			col.Name = string(after[:n])
		}
		rest = after[n:]
	}
	if _, after, ok := MyLenenc(rest); ok && len(after) >= 7 {
		col.Type = myTypeName(after[6])
		return col, true
	}
	return col, false
}

// myTypes names MySQL's column types, as the protocol's MYSQL_TYPE_ names them, in lower case.
var myTypes = map[byte]string{
	0x00: "decimal", 0x01: "tiny", 0x02: "short", 0x03: "long", 0x04: "float", 0x05: "double", 0x06: "null",
	0x07: "timestamp", 0x08: "longlong", 0x09: "int24", 0x0a: "date", 0x0b: "time", 0x0c: "datetime",
	0x0d: "year", 0x0e: "newdate", 0x0f: "varchar", 0x10: "bit", 0x11: "timestamp2", 0x12: "datetime2",
	0x13: "time2", 0x14: "typed_array", 0xf2: "vector", 0xf5: "json",
	0xf6: "newdecimal", 0xf7: "enum", 0xf8: "set", 0xf9: "tiny_blob", 0xfa: "medium_blob",
	0xfb: "long_blob", 0xfc: "blob", 0xfd: "var_string", 0xfe: "string", 0xff: "geometry",
}

func myTypeName(t byte) string {
	if name, ok := myTypes[t]; ok {
		return name
	}
	return "type " + strconv.Itoa(int(t))
}

// MyLenenc reads a MySQL length-encoded integer: its value, and what follows it; false for NULL (0xfb),
// an error's mark (0xff) or too few bytes.
func MyLenenc(b []byte) (uint64, []byte, bool) {
	if len(b) == 0 {
		return 0, nil, false
	}
	var size int
	switch b[0] {
	case 0xfc:
		size = 2
	case 0xfd:
		size = 3
	case 0xfe:
		size = 8
	case 0xfb, 0xff: // NULL and an error's mark: not lengths
		return 0, nil, false
	default:
		return uint64(b[0]), b[1:], true
	}
	if len(b) < 1+size {
		return 0, nil, false
	}
	var n uint64
	for i := size; i >= 1; i-- {
		n = n<<8 | uint64(b[i])
	}
	return n, b[1+size:], true
}
