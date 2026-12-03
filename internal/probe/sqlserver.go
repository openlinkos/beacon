package probe

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// ---- sqlserver

// Microsoft SQL Server's TDS 7.4, as its own clients speak it: PRELOGIN, which says whether and how
// the connection is encrypted; then, with a username, LOGIN7 with SQL Server authentication (the
// password obfuscated as TDS defines; it travels inside TLS whenever the server can encrypt); then,
// with a query, one SQL batch, whose first value of the first row is compared with the expected one.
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

// TDS packet types, encryption choices and limits.
const (
	tdsBatch    = 0x01
	tdsReply    = 0x04
	tdsLogin7   = 0x10
	tdsPrelogin = 0x12

	tdsEOM = 0x01 // the status bit of a message's last packet

	tdsEncryptOff    = 0x00 // available, but off: LOGIN7 alone is encrypted
	tdsEncryptOn     = 0x01
	tdsEncryptNotSup = 0x02
	tdsEncryptReq    = 0x03

	tdsPacketSize = 4096
	tdsVersion74  = 0x74000004
	tdsMaxChars   = 128 // the longest user name, password or database LOGIN7 carries
)

// tdsLoginFailed are the server's errors for a refused sign-in or a refused permission.
var tdsLoginFailed = []int32{18456, 18452, 18486, 18487, 18488, 229, 230}

// tdsEncryption is how a connection is encrypted, as PRELOGIN settled it.
type tdsEncryption int

const (
	tdsPlain     tdsEncryption = iota // no TLS
	tdsLoginOnly                      // LOGIN7 alone, inside TLS
	tdsFull                           // everything after PRELOGIN
)

func (p *Prober) sqlserver(ctx context.Context, m SQLModule, target string) Result {
	password, err := p.secret("sqlserver.password_file", m.PasswordFile)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	if len(utf16.Encode([]rune(password))) > tdsMaxChars || len(utf16.Encode([]rune(m.Username))) > tdsMaxChars ||
		len(utf16.Encode([]rune(m.Database))) > tdsMaxChars {
		return fail(ReasonConfig, configError("sqlserver: a username, password and database of at most %d characters", tdsMaxChars))
	}
	plain := m.ServiceTLS
	plain.TLS = false // asked for in PRELOGIN, below
	addr := withPort(target, "1433")
	host, _, _ := net.SplitHostPort(addr)
	return p.serviceRun(ctx, m.IPConfig, plain, addr, "1433", func(conn net.Conn, r *Result) error {
		rd := bufio.NewReader(conn)
		c := &tdsConn{w: conn, r: rd, size: tdsPacketSize}
		ask := byte(tdsEncryptOff)
		if m.TLS {
			ask = tdsEncryptOn
		}
		if err := c.send(tdsPrelogin, tdsPreloginBody(ask)); err != nil {
			return err
		}
		answer, err := c.read(tdsReply)
		if err != nil {
			return err
		}
		enc, err := tdsPreloginEncryption(answer)
		if err != nil {
			return err
		}
		mode, err := tdsSettle(ask, enc)
		if err != nil {
			return err
		}
		if m.Username == "" && !m.TLS {
			return nil // a server that answers PRELOGIN is up
		}
		if mode != tdsPlain {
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
			c.w, c.r = tc, tc
		}
		if m.Username == "" {
			return nil // with tls, the handshake is as far as the probe goes without a user
		}
		if err := c.send(tdsLogin7, tdsLogin(m.Username, password, m.Database, host)); err != nil {
			return err
		}
		if mode == tdsLoginOnly {
			c.w, c.r = conn, rd // back to plain TDS once LOGIN7 is sent
		}
		login, err := c.answer(false)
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
		if err := c.send(tdsBatch, tdsBatchBody(q)); err != nil {
			return err
		}
		res, err := c.answer(true)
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

// tdsSettle is the encryption PRELOGIN settles on: the probe's ask and the server's answer.
func tdsSettle(ask, answer byte) (tdsEncryption, error) {
	switch answer {
	case tdsEncryptNotSup:
		if ask == tdsEncryptOn {
			return 0, &stepError{ReasonTLS, errors.New("the server cannot encrypt the connection")}
		}
		return tdsPlain, nil
	case tdsEncryptOff:
		if ask == tdsEncryptOn {
			return 0, &stepError{ReasonTLS, errors.New("the server turned the encryption asked for off")}
		}
		return tdsLoginOnly, nil
	case tdsEncryptOn, tdsEncryptReq:
		return tdsFull, nil
	}
	return 0, protocolError("a PRELOGIN answer with encryption %d", answer)
}

// ---- packets

// tdsConn writes and reads TDS messages: over the connection, or over TLS.
type tdsConn struct {
	w      io.Writer
	r      io.Reader
	size   int  // the packet size, header included
	packet byte // the last packet's number
}

// send writes a message of type typ, in packets of at most c.size bytes.
func (c *tdsConn) send(typ byte, payload []byte) error {
	limit := c.size - 8
	var out []byte
	for first := true; first || len(payload) > 0; first = false {
		n := min(len(payload), limit)
		status := byte(0)
		if n == len(payload) {
			status = tdsEOM
		}
		c.packet++
		out = append(out, typ, status)
		out = binary.BigEndian.AppendUint16(out, uint16(n+8))
		out = append(out, 0, 0, c.packet, 0)
		out = append(out, payload[:n]...)
		payload = payload[n:]
	}
	_, err := c.w.Write(out)
	return err
}

// read reads a whole message, which must be of type want.
func (c *tdsConn) read(want byte) ([]byte, error) {
	msg := &tdsMessage{r: c.r, want: want}
	b, err := io.ReadAll(msg)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// tdsMessage reads the payload of one message, packet after packet, until the packet that ends it:
// at most maxServiceMessage bytes in all.
type tdsMessage struct {
	r    io.Reader
	want byte
	left int  // bytes left in the current packet
	last bool // the current packet ends the message

	total int
}

func (m *tdsMessage) Read(b []byte) (int, error) {
	for m.left == 0 {
		if m.last {
			return 0, io.EOF
		}
		if err := m.next(); err != nil {
			return 0, err
		}
	}
	if len(b) > m.left {
		b = b[:m.left]
	}
	if m.total+len(b) > maxServiceMessage {
		return 0, protocolError("a TDS message longer than %d bytes", maxServiceMessage)
	}
	n, err := m.r.Read(b)
	m.left -= n
	m.total += n
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF // the connection ended inside a packet
	}
	return n, err
}

// next reads a packet's header.
func (m *tdsMessage) next() error {
	var h [8]byte
	if _, err := io.ReadFull(m.r, h[:]); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF // the connection ended before the message did
		}
		return err
	}
	n := int(binary.BigEndian.Uint16(h[2:]))
	if h[0] != m.want || n < 8 || h[1]&^0x1f != 0 {
		return protocolError("not a TDS packet (type 0x%02x, status 0x%02x, length %d)", h[0], h[1], n)
	}
	m.left, m.last = n-8, h[1]&tdsEOM != 0
	return nil
}

// ended reports whether the whole message has been read.
func (m *tdsMessage) ended() bool { return m.last && m.left == 0 }

// ---- PRELOGIN

// tdsPreloginBody is the probe's PRELOGIN: its version (none in particular), the encryption it asks
// for, the default instance and no thread id.
func tdsPreloginBody(encrypt byte) []byte {
	opts := []struct {
		typ  byte
		data []byte
	}{{0x00, make([]byte, 6)}, {0x01, []byte{encrypt}}, {0x02, []byte{0}}, {0x03, make([]byte, 4)}}
	off := len(opts)*5 + 1
	var head, data []byte
	for _, o := range opts {
		head = append(head, o.typ)
		head = binary.BigEndian.AppendUint16(head, uint16(off+len(data)))
		head = binary.BigEndian.AppendUint16(head, uint16(len(o.data)))
		data = append(data, o.data...)
	}
	return append(append(head, 0xff), data...)
}

// tdsPreloginOptions reads the options of a PRELOGIN message.
func tdsPreloginOptions(b []byte) (map[byte][]byte, error) {
	opts := map[byte][]byte{}
	for i := 0; ; i += 5 {
		if i >= len(b) {
			return nil, protocolError("a PRELOGIN message without its terminator")
		}
		if b[i] == 0xff {
			return opts, nil
		}
		if i+5 > len(b) {
			return nil, protocolError("a PRELOGIN message cut short")
		}
		off, n := int(binary.BigEndian.Uint16(b[i+1:])), int(binary.BigEndian.Uint16(b[i+3:]))
		if off+n > len(b) {
			return nil, protocolError("a PRELOGIN option beyond the message")
		}
		opts[b[i]] = b[off : off+n]
	}
}

// tdsPreloginEncryption is the encryption a server's PRELOGIN answer says.
func tdsPreloginEncryption(b []byte) (byte, error) {
	opts, err := tdsPreloginOptions(b)
	if err != nil {
		return 0, err
	}
	enc := opts[0x01]
	if len(enc) != 1 || len(opts[0x00]) != 6 {
		return 0, protocolError("a PRELOGIN answer without the server's version and encryption")
	}
	return enc[0], nil
}

// ---- TLS inside TDS

// tdsHandshake is the connection a TLS handshake runs over: while wrapping, what TLS writes is held
// and sent as one TDS PRELOGIN message when TLS next reads (or the handshake ends), and what it reads
// comes out of PRELOGIN packets; after, TLS records go on the connection as they are.
type tdsHandshake struct {
	net.Conn
	rd       *bufio.Reader // the connection's
	wrapping bool
	out      []byte
	left     int
	c        tdsConn
}

func (h *tdsHandshake) Write(b []byte) (int, error) {
	if !h.wrapping {
		return h.Conn.Write(b)
	}
	if len(h.out)+len(b) > maxServiceMessage {
		return 0, protocolError("a TLS handshake longer than %d bytes", maxServiceMessage)
	}
	h.out = append(h.out, b...)
	return len(b), nil
}

func (h *tdsHandshake) Read(b []byte) (int, error) {
	if !h.wrapping {
		return h.rd.Read(b)
	}
	if err := h.flush(); err != nil {
		return 0, err
	}
	for h.left == 0 {
		var hd [8]byte
		if _, err := io.ReadFull(h.rd, hd[:]); err != nil {
			return 0, err
		}
		n := int(binary.BigEndian.Uint16(hd[2:]))
		if hd[0] != tdsPrelogin || n < 8 {
			return 0, protocolError("not a TDS packet of the TLS handshake (type 0x%02x)", hd[0])
		}
		h.left = n - 8
	}
	if len(b) > h.left {
		b = b[:h.left]
	}
	n, err := h.rd.Read(b)
	h.left -= n
	return n, err
}

// flush sends what TLS wrote, as a PRELOGIN message.
func (h *tdsHandshake) flush() error {
	if len(h.out) == 0 {
		return nil
	}
	out := h.out
	h.out = nil
	return h.c.send(tdsPrelogin, out)
}

// tdsTLS runs the TLS handshake over a TDS connection, as a client or (for tests) a server, and
// leaves TLS writing to the connection directly. TDS 7 carries TLS 1.2 at most: TLS 1.3 is TDS 8's.
func tdsTLS(ctx context.Context, conn net.Conn, rd *bufio.Reader, client bool, cfg *tls.Config) (*tls.Conn, error) {
	h := &tdsHandshake{Conn: conn, rd: rd, wrapping: true, c: tdsConn{w: conn, size: tdsPacketSize}}
	cfg = cfg.Clone()
	cfg.MaxVersion = tls.VersionTLS12
	tc := tls.Server(h, cfg)
	if client {
		tc = tls.Client(h, cfg)
	}
	if err := tc.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	if err := h.flush(); err != nil { // the handshake's last flight
		return nil, err
	}
	h.wrapping = false
	return tc, nil
}

// tdsStartTLS speaks TLS to host over a TDS connection, checking the certificate unless insecure. A
// failed handshake is a tls failure, unless it timed out or what answered was not TDS.
func (p *Prober) tdsStartTLS(ctx context.Context, conn net.Conn, rd *bufio.Reader, host string, insecure bool) (*tls.Conn, error) {
	cfg := &tls.Config{ServerName: host, RootCAs: p.RootCAs, MinVersion: tls.VersionTLS12, InsecureSkipVerify: insecure} //nolint:gosec // G402: only when the module asks, or the server's encryption is not the probe's ask
	tc, err := tdsTLS(ctx, conn, rd, true, cfg)
	if err == nil {
		return tc, nil
	}
	var se *stepError
	if errors.As(err, &se) || classify(ctx, err) == ReasonTimeout {
		return nil, err
	}
	return nil, &stepError{ReasonTLS, err}
}

// ---- LOGIN7

// tdsLogin is a LOGIN7 message for SQL Server authentication: user, password and database, the probe
// as host, application and library, and server as the server's name.
func tdsLogin(user, password, database, server string) []byte {
	const fixed = 94
	b := make([]byte, fixed)
	binary.LittleEndian.PutUint32(b[4:], tdsVersion74)
	binary.LittleEndian.PutUint32(b[8:], tdsPacketSize)
	binary.LittleEndian.PutUint32(b[12:], 0x07000000) // the client's version
	b[24] = 0xe0                                      // the database must open, and the language be set, for the sign-in to succeed
	b[25] = 0x03                                      // ODBC's defaults; the language must be set
	binary.LittleEndian.PutUint32(b[32:], 0x0409)     // LCID: en-US
	// host, user, password, application, server, (extension), library, language, database
	fields := []string{"beacon-probe", user, password, "beacon-probe", server, "", "beacon-probe", "", database}
	off := fixed
	var data []byte
	for i, f := range fields {
		u := ucs2(f)
		if i == 2 {
			tdsObfuscate(u)
		}
		binary.LittleEndian.PutUint16(b[36+4*i:], uint16(off))
		binary.LittleEndian.PutUint16(b[38+4*i:], uint16(len(u)/2))
		data = append(data, u...)
		off += len(u)
	}
	// the client id (72, six bytes) stays zero; SSPI, the file to attach and a new password are empty
	for _, at := range []int{78, 82, 86} {
		binary.LittleEndian.PutUint16(b[at:], uint16(off))
	}
	b = append(b, data...)
	binary.LittleEndian.PutUint32(b, uint32(len(b)))
	return b
}

// tdsObfuscate obfuscates a UCS-2 password as LOGIN7 carries it: each byte's halves swapped, then
// XORed with 0xA5.
func tdsObfuscate(b []byte) {
	for i, c := range b {
		b[i] = (c<<4 | c>>4) ^ 0xa5
	}
}

// ucs2 is s in UTF-16, little-endian, as TDS carries text.
func ucs2(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 0, 2*len(u))
	for _, c := range u {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return b
}

// fromUCS2 is UTF-16LE text as a string.
func fromUCS2(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// tdsBatchBody is an SQL batch: ALL_HEADERS with the transaction descriptor (none), then the text.
func tdsBatchBody(query string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, 22)
	b = binary.LittleEndian.AppendUint32(b, 18)
	b = binary.LittleEndian.AppendUint16(b, 2) // the transaction descriptor
	b = binary.LittleEndian.AppendUint64(b, 0)
	b = binary.LittleEndian.AppendUint32(b, 1) // outstanding requests
	return append(b, ucs2(query)...)
}

// ---- the token stream

// tdsAnswer is what a server's answer said: whether it signed the probe in, its first error, and the
// first value of the first row (nil for none; a NULL is empty), or the type of that value when the
// probe does not read it.
type tdsAnswer struct {
	signedIn bool
	err      error
	value    *string
	unread   string
}

// tdsColumn is what the probe keeps of a column's type.
type tdsColumn struct {
	typ   byte
	scale int  // decimal places, for decimal and numeric
	plp   bool // its values come in chunks (varchar(max) and the like)
}

// tdsTokens reads a message's tokens, little-endian as TDS has them.
type tdsTokens struct{ m *tdsMessage }

// kind reads a token's type: -1 at the message's end.
func (t tdsTokens) kind() (int, error) {
	var b [1]byte
	if _, err := io.ReadFull(t.m, b[:]); err != nil {
		if errors.Is(err, io.EOF) && t.m.ended() {
			return -1, nil
		}
		return 0, err
	}
	return int(b[0]), nil
}

func (t tdsTokens) bytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(t.m, b); err != nil {
		if t.m.ended() {
			return nil, protocolError("a TDS answer that ends inside a token")
		}
		return nil, err
	}
	return b, nil
}

func (t tdsTokens) u8() (int, error) {
	b, err := t.bytes(1)
	if err != nil {
		return 0, err
	}
	return int(b[0]), nil
}

func (t tdsTokens) u16() (int, error) {
	b, err := t.bytes(2)
	if err != nil {
		return 0, err
	}
	return int(binary.LittleEndian.Uint16(b)), nil
}

// length reads a four-byte length of what follows, which cannot be longer than a message.
func (t tdsTokens) length() (int, error) {
	b, err := t.bytes(4)
	if err != nil {
		return 0, err
	}
	n := binary.LittleEndian.Uint32(b)
	if n > maxServiceMessage {
		return 0, protocolError("a TDS length of %d bytes", n)
	}
	return int(n), nil
}

func (t tdsTokens) skip(n int) error {
	_, err := t.bytes(n)
	return err
}

// skipLong passes over what a two-byte (or with long, four-byte) length says.
func (t tdsTokens) skipLong(long bool) error {
	n, err := t.u16()
	if long {
		n, err = t.length()
	}
	if err != nil {
		return err
	}
	return t.skip(n)
}

// answer reads the server's answer to LOGIN7 or a batch. With rows it stops at the first row: the
// probe wants its first value and no more, so an error after it goes unseen.
func (c *tdsConn) answer(rows bool) (tdsAnswer, error) {
	var a tdsAnswer
	t := tdsTokens{&tdsMessage{r: c.r, want: tdsReply}}
	var first *tdsColumn
	ncols := 0
	for {
		kind, err := t.kind()
		switch {
		case err != nil:
			return a, err
		case kind < 0:
			return a, nil
		}
		switch kind {
		case 0xad: // LOGINACK
			if err := t.skipLong(false); err != nil {
				return a, err
			}
			a.signedIn = true
		case 0xaa, 0xab: // ERROR, INFO
			n, err := t.u16()
			if err != nil {
				return a, err
			}
			body, err := t.bytes(n)
			if err != nil {
				return a, err
			}
			if kind == 0xaa && a.err == nil {
				a.err = tdsServerError(body)
			}
		case 0xe3: // ENVCHANGE
			n, err := t.u16()
			if err != nil {
				return a, err
			}
			body, err := t.bytes(n)
			if err != nil {
				return a, err
			}
			c.envChange(body)
		case 0xa9, 0xa4, 0xa5, 0xed: // ORDER, TABNAME, COLINFO, SSPI
			if err := t.skipLong(false); err != nil {
				return a, err
			}
		case 0xe4, 0xee: // SESSIONSTATE, FEDAUTHINFO
			if err := t.skipLong(true); err != nil {
				return a, err
			}
		case 0xae: // FEATUREEXTACK
			if err := t.featureAck(); err != nil {
				return a, err
			}
		case 0x79: // RETURNSTATUS
			if err := t.skip(4); err != nil {
				return a, err
			}
		case 0xfd, 0xfe, 0xff: // DONE, DONEPROC, DONEINPROC
			if err := t.skip(12); err != nil {
				return a, err
			}
		case 0x81: // COLMETADATA
			if !rows {
				return a, protocolError("columns in the answer to LOGIN7")
			}
			if first, ncols, err = t.columns(); err != nil {
				return a, err
			}
		case 0xd1, 0xd2: // ROW, NBCROW
			if !rows || first == nil {
				return a, protocolError("a row without its columns")
			}
			return t.firstValue(a, *first, ncols, kind == 0xd2)
		default:
			return a, protocolError("a TDS token 0x%02x the probe does not know", kind)
		}
	}
}

// envChange takes what an ENVCHANGE says that the probe needs: the packet size the server chose.
func (c *tdsConn) envChange(b []byte) {
	if len(b) < 2 || b[0] != 4 || 2+2*int(b[1]) > len(b) {
		return
	}
	if size, err := strconv.Atoi(fromUCS2(b[2 : 2+2*int(b[1])])); err == nil && size >= 512 && size <= 32767 {
		c.size = size
	}
}

// featureAck passes over a FEATUREEXTACK.
func (t tdsTokens) featureAck() error {
	for {
		id, err := t.u8()
		if err != nil || id == 0xff {
			return err
		}
		if err := t.skipLong(true); err != nil {
			return err
		}
	}
}

// firstValue reads the first value of a ROW or NBCROW (whose null bitmap comes first) into a.
func (t tdsTokens) firstValue(a tdsAnswer, col tdsColumn, ncols int, nbc bool) (tdsAnswer, error) {
	if nbc {
		bitmap, err := t.bytes((ncols + 7) / 8)
		if err != nil {
			return a, err
		}
		if bitmap[0]&1 != 0 {
			a.value = new(string)
			return a, nil
		}
	}
	v, ok, err := t.value(col)
	switch {
	case err != nil:
		return a, err
	case !ok:
		a.unread = tdsTypeName(col.typ)
	default:
		a.value = &v
	}
	return a, nil
}

// tdsServerError is the error an ERROR token says: auth for a refused sign-in or permission, banner
// otherwise. Its text is the server's; a password is never in it.
func tdsServerError(b []byte) error {
	if len(b) < 8 {
		return protocolError("an ERROR token of %d bytes", len(b))
	}
	number := int32(binary.LittleEndian.Uint32(b))
	msg := ""
	if n := int(binary.LittleEndian.Uint16(b[6:])); 8+2*n <= len(b) {
		msg = fromUCS2(b[8 : 8+2*n])
	}
	if slices.Contains(tdsLoginFailed, number) {
		return authError("error %d: %.200s", number, msg)
	}
	return answerError("error %d: %.200s", number, msg)
}

// columns reads COLMETADATA: the first column's type and how many there are, the rest passed over.
func (t tdsTokens) columns() (*tdsColumn, int, error) {
	n, err := t.u16()
	if err != nil || n == 0xffff || n == 0 {
		return nil, 0, err
	}
	var first *tdsColumn
	for range n {
		if err := t.skip(6); err != nil { // the user type and the flags
			return nil, 0, err
		}
		col, err := t.typeInfo()
		if err != nil {
			return nil, 0, err
		}
		if col.typ == 0x22 || col.typ == 0x23 || col.typ == 0x63 { // image, text and ntext name their table
			parts, err := t.u8()
			if err != nil {
				return nil, 0, err
			}
			for range parts {
				if err := t.text(2); err != nil {
					return nil, 0, err
				}
			}
		}
		if err := t.text(1); err != nil { // the column's name
			return nil, 0, err
		}
		if first == nil {
			first = &col
		}
	}
	return first, n, nil
}

// text passes over text whose length, in characters, is given in one or two bytes.
func (t tdsTokens) text(lengthBytes int) error {
	n, err := t.u8()
	if lengthBytes == 2 {
		n, err = t.u16()
	}
	if err != nil {
		return err
	}
	return t.skip(2 * n)
}

// texts passes over texts in turn, with lengths of so many bytes.
func (t tdsTokens) texts(lengthBytes ...int) error {
	for _, n := range lengthBytes {
		if err := t.text(n); err != nil {
			return err
		}
	}
	return nil
}

// typeInfo reads a column's TYPE_INFO.
func (t tdsTokens) typeInfo() (tdsColumn, error) {
	typ, err := t.u8()
	if err != nil {
		return tdsColumn{}, err
	}
	col := tdsColumn{typ: byte(typ)}
	switch typ {
	case 0x1f, 0x30, 0x32, 0x34, 0x38, 0x3a, 0x3b, 0x3c, 0x3d, 0x3e, 0x7a, 0x7f, 0x28:
		// of a fixed length, and date
	case 0x24, 0x26, 0x68, 0x6d, 0x6e, 0x6f, 0x2f, 0x27, 0x2d, 0x25: // a byte of length
		err = t.skip(1)
	case 0x6a, 0x6c, 0x37, 0x3f: // decimal and numeric: length, precision, scale
		var b []byte
		if b, err = t.bytes(3); err == nil {
			col.scale = int(b[2])
		}
	case 0x29, 0x2a, 0x2b: // time, datetime2, datetimeoffset: the scale
		err = t.skip(1)
	case 0xa5, 0xad, 0xa7, 0xaf, 0xe7, 0xef: // varbinary, binary, varchar, char, nvarchar, nchar
		var size int
		if size, err = t.u16(); err == nil {
			col.plp = size == 0xffff
			if typ != 0xa5 && typ != 0xad {
				err = t.skip(5) // the collation
			}
		}
	case 0x23, 0x63: // text, ntext: length and collation
		err = t.skip(9)
	case 0x22, 0x62: // image, sql_variant: length
		err = t.skip(4)
	case 0xf1: // xml: an optional schema
		var present int
		if present, err = t.u8(); err == nil && present == 1 {
			err = t.texts(1, 1, 2)
		}
		col.plp = true
	case 0xf0: // a CLR type: its length and names
		if err = t.skip(2); err == nil {
			err = t.texts(1, 1, 1, 2)
		}
		col.plp = true
	default:
		return col, protocolError("a column of TDS type 0x%02x the probe does not know", typ)
	}
	return col, err
}

// value reads a value of the column's type as text; ok is false when the probe does not read the
// type. A NULL is empty.
func (t tdsTokens) value(col tdsColumn) (v string, ok bool, err error) {
	switch col.typ {
	case 0x30, 0x32, 0x34, 0x38, 0x7f, 0x3b, 0x3e: // tinyint, bit, smallint, int, bigint, real, float
		b, err := t.bytes(tdsFixed[col.typ])
		if err != nil {
			return "", false, err
		}
		return tdsNumber(col.typ, b), true, nil
	case 0x26, 0x68, 0x6d: // intn, bitn, floatn: a byte of length, then the fixed type's value
		n, err := t.u8()
		if err != nil || n == 0 {
			return "", err == nil, err
		}
		typ, known := tdsNullable[[2]int{int(col.typ), n}]
		if !known {
			return "", false, protocolError("a value of %d bytes for TDS type 0x%02x", n, col.typ)
		}
		b, err := t.bytes(n)
		if err != nil {
			return "", false, err
		}
		return tdsNumber(typ, b), true, nil
	case 0x6a, 0x6c: // decimal, numeric
		n, err := t.u8()
		if err != nil || n == 0 {
			return "", err == nil, err
		}
		b, err := t.bytes(n)
		if err != nil {
			return "", false, err
		}
		return tdsDecimal(b, col.scale), true, nil
	case 0xa7, 0xaf, 0xe7, 0xef: // varchar, char, nvarchar, nchar
		b, err := t.chars(col.plp)
		if err != nil {
			return "", false, err
		}
		if col.typ == 0xe7 || col.typ == 0xef {
			return fromUCS2(b), true, nil
		}
		return string(b), true, nil
	}
	return "", false, nil
}

// chars reads a character value: two bytes of length (0xffff for NULL), or with plp in chunks.
func (t tdsTokens) chars(plp bool) ([]byte, error) {
	if !plp {
		n, err := t.u16()
		if err != nil || n == 0xffff {
			return nil, err
		}
		return t.bytes(n)
	}
	head, err := t.bytes(8)
	if err != nil || binary.LittleEndian.Uint64(head) == math.MaxUint64 { // NULL
		return nil, err
	}
	var out []byte
	for {
		n, err := t.length()
		if err != nil || n == 0 {
			return out, err
		}
		b, err := t.bytes(n)
		if err != nil {
			return nil, err
		}
		out = append(out, b...)
	}
}

// tdsFixed are the lengths of the fixed-length numbers the probe reads.
var tdsFixed = map[byte]int{0x30: 1, 0x32: 1, 0x34: 2, 0x38: 4, 0x7f: 8, 0x3b: 4, 0x3e: 8}

// tdsNullable are the fixed-length types of intn, bitn and floatn values by their length.
var tdsNullable = map[[2]int]byte{{0x26, 1}: 0x30, {0x26, 2}: 0x34, {0x26, 4}: 0x38, {0x26, 8}: 0x7f, {0x68, 1}: 0x32,
	{0x6d, 4}: 0x3b, {0x6d, 8}: 0x3e}

// tdsNumber is a fixed-length number of the type as text.
func tdsNumber(typ byte, b []byte) string {
	switch typ {
	case 0x30, 0x32:
		return strconv.Itoa(int(b[0]))
	case 0x34:
		return strconv.Itoa(int(int16(binary.LittleEndian.Uint16(b))))
	case 0x38:
		return strconv.Itoa(int(int32(binary.LittleEndian.Uint32(b))))
	case 0x7f:
		return strconv.FormatInt(int64(binary.LittleEndian.Uint64(b)), 10)
	case 0x3b:
		return strconv.FormatFloat(float64(math.Float32frombits(binary.LittleEndian.Uint32(b))), 'g', -1, 32)
	}
	return strconv.FormatFloat(math.Float64frombits(binary.LittleEndian.Uint64(b)), 'g', -1, 64)
}

// tdsDecimal is a decimal's value as text: a sign byte (1 for positive), then the digits as a
// little-endian integer, scale of them after the point.
func tdsDecimal(b []byte, scale int) string {
	mag := slices.Clone(b[1:])
	slices.Reverse(mag)
	s := new(big.Int).SetBytes(mag).String()
	if scale > 0 {
		if len(s) <= scale {
			s = strings.Repeat("0", scale+1-len(s)) + s
		}
		s = s[:len(s)-scale] + "." + s[len(s)-scale:]
	}
	if b[0] == 0 {
		s = "-" + s
	}
	return s
}

// tdsTypeName names a type the probe does not read, for the failure.
func tdsTypeName(typ byte) string {
	names := map[byte]string{0x24: "uniqueidentifier", 0x28: "date", 0x29: "time", 0x2a: "datetime2", 0x2b: "datetimeoffset",
		0x3a: "smalldatetime", 0x3d: "datetime", 0x6f: "datetime", 0x3c: "money", 0x7a: "smallmoney", 0x6e: "money",
		0xa5: "varbinary", 0xad: "binary", 0x22: "image", 0x23: "text", 0x63: "ntext", 0xf1: "xml", 0xf0: "a CLR type",
		0x62: "sql_variant", 0x1f: "null", 0x2f: "char", 0x27: "varchar", 0x2d: "binary", 0x25: "varbinary", 0x37: "decimal",
		0x3f: "numeric"}
	if n, ok := names[typ]; ok {
		return n
	}
	return fmt.Sprintf("0x%02x", typ)
}
