// Package tds speaks Microsoft SQL Server's Tabular Data Stream, version 7.4, as its own clients speak
// it, with the standard library alone: packets and the messages they carry, PRELOGIN and the encryption
// it settles, TLS inside TDS, LOGIN7 with SQL Server authentication, SQL batches, and the tokens of the
// server's answers with the values of every common type. The probe (SQL Server monitors) and Beacon
// (SQL Server databases it keeps the logins of) share it.
//
// Every read is bounded: a message longer than the limit its reader is given, or bytes that are not TDS,
// are an error that wraps ErrProtocol, never a panic.
package tds

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"unicode/utf16"
)

// Packet types, encryption choices and limits.
const (
	TypeBatch       = 0x01
	TypeRPC         = 0x03
	TypeReply       = 0x04
	TypeAttention   = 0x06
	TypeBulk        = 0x07
	TypeTransaction = 0x0e
	TypeLogin7      = 0x10
	TypeSSPI        = 0x11
	TypePrelogin    = 0x12

	StatusEOM = 0x01 // the status bit of a message's last packet

	EncryptOff    = 0x00 // available, but off: LOGIN7 alone is encrypted
	EncryptOn     = 0x01
	EncryptNotSup = 0x02
	EncryptReq    = 0x03

	PacketSize = 4096
	Version74  = 0x74000004
	MaxChars   = 128 // the longest user name, password or database LOGIN7 carries
)

// The kinds of failure.
var (
	// ErrProtocol is what answers not speaking TDS as expected.
	ErrProtocol = errors.New("not TDS as expected")
	// ErrEncryption is a server whose encryption is not what was asked for.
	ErrEncryption = errors.New("the encryption asked for is not the server's")
)

func protocolError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrProtocol, fmt.Sprintf(format, args...))
}

// Encryption is how a connection is encrypted, as PRELOGIN settled it.
type Encryption int

// How a connection can be encrypted.
const (
	Plain     Encryption = iota // no TLS
	LoginOnly                   // LOGIN7 alone, inside TLS
	Full                        // everything after PRELOGIN
)

// Settle is the encryption PRELOGIN settles on: the client's ask and the server's answer.
func Settle(ask, answer byte) (Encryption, error) {
	switch answer {
	case EncryptNotSup:
		if ask == EncryptOn || ask == EncryptReq {
			return 0, fmt.Errorf("%w: the server cannot encrypt the connection", ErrEncryption)
		}
		return Plain, nil
	case EncryptOff:
		if ask == EncryptOn || ask == EncryptReq {
			return 0, fmt.Errorf("%w: the server turned the encryption asked for off", ErrEncryption)
		}
		return LoginOnly, nil
	case EncryptOn, EncryptReq:
		return Full, nil
	}
	return 0, protocolError("a PRELOGIN answer with encryption %d", answer)
}

// ---- packets

// Conn writes and reads TDS messages: over the connection, or over TLS. Size is the packet size,
// header included; Limit how long a message Read reads may be.
type Conn struct {
	W      io.Writer
	R      io.Reader
	Size   int
	Limit  int
	packet byte // the last packet's number
}

// Send writes a message of type typ, in packets of at most c.Size bytes, each in a write of its own: over
// TLS, a record of its own (with Handshake's configuration), as SQL Server's own clients send them and
// as SQL Server reads them.
func (c *Conn) Send(typ byte, payload []byte) error {
	limit := c.Size - 8
	out := make([]byte, 0, min(len(payload), limit)+8)
	for first := true; first || len(payload) > 0; first = false {
		n := min(len(payload), limit)
		status := byte(0)
		if n == len(payload) {
			status = StatusEOM
		}
		c.packet++
		out = append(out[:0], typ, status)
		out = binary.BigEndian.AppendUint16(out, uint16(n+8))
		out = append(out, 0, 0, c.packet, 0)
		out = append(out, payload[:n]...)
		payload = payload[n:]
		if _, err := c.W.Write(out); err != nil {
			return err
		}
	}
	return nil
}

// Read reads a whole message, which must be of type want and at most c.Limit bytes.
func (c *Conn) Read(want byte) ([]byte, error) {
	return io.ReadAll(c.Message(want))
}

// Message is a reader of the next message, of type want and at most c.Limit bytes.
func (c *Conn) Message(want byte) *Message {
	return &Message{r: c.R, want: want, limit: c.Limit}
}

// Message reads the payload of one message, packet after packet, until the packet that ends it: at
// most limit bytes in all (none: any number). It reports the end of the message as io.EOF.
type Message struct {
	r     io.Reader
	want  byte
	left  int  // bytes left in the current packet
	last  bool // the current packet ends the message
	limit int
	total int
	// Packets counts the packets read.
	Packets int
}

// NewMessage reads a message of type want (0: any) from r, at most limit bytes (0: any number).
func NewMessage(r io.Reader, want byte, limit int) *Message {
	return &Message{r: r, want: want, limit: limit}
}

func (m *Message) Read(b []byte) (int, error) {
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
	if m.limit > 0 && m.total+len(b) > m.limit {
		return 0, protocolError("a TDS message longer than %d bytes", m.limit)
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
func (m *Message) next() error {
	var h [8]byte
	if _, err := io.ReadFull(m.r, h[:]); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF // the connection ended before the message did
		}
		return err
	}
	n := int(binary.BigEndian.Uint16(h[2:]))
	if m.want != 0 && h[0] != m.want || n < 8 || h[1]&^0x1f != 0 {
		return protocolError("not a TDS packet (type 0x%02x, status 0x%02x, length %d)", h[0], h[1], n)
	}
	if m.want == 0 {
		m.want = h[0]
	}
	m.left, m.last = n-8, h[1]&StatusEOM != 0
	m.Packets++
	return nil
}

// Start reads the message's first packet's header, when nothing has been read: its type is known after.
func (m *Message) Start() error {
	if m.Packets > 0 {
		return nil
	}
	return m.next()
}

// Type is the message's type, once its first packet has been read.
func (m *Message) Type() byte { return m.want }

// Ended reports whether the whole message has been read.
func (m *Message) Ended() bool { return m.last && m.left == 0 }

// ---- PRELOGIN

// PreloginBody is a PRELOGIN: a version (none in particular), the encryption asked for (or, from a
// server, answered), the default instance and no thread id; MARS, unsaid, is off.
func PreloginBody(encrypt byte) []byte {
	return []byte{
		0x00, 0, 21, 0, 6, // the version: 6 bytes at 21
		0x01, 0, 27, 0, 1, // the encryption: 1 byte at 27
		0x02, 0, 28, 0, 1, // the instance: 1 byte at 28
		0x03, 0, 29, 0, 4, // the thread id: 4 bytes at 29
		0xff,
		0, 0, 0, 0, 0, 0, // no version in particular
		encrypt,
		0,          // the default instance
		0, 0, 0, 0, // no thread id
	}
}

// PreloginOptions reads the options of a PRELOGIN message.
func PreloginOptions(b []byte) (map[byte][]byte, error) {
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

// PreloginEncryption is the encryption a server's PRELOGIN answer says.
func PreloginEncryption(b []byte) (byte, error) {
	opts, err := PreloginOptions(b)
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

// handshake is the connection a TLS handshake runs over: while wrapping, what TLS writes is held and
// sent as one TDS PRELOGIN message when TLS next reads (or the handshake ends), and what it reads comes
// out of PRELOGIN packets; after, TLS records go on the connection as they are.
type handshake struct {
	net.Conn
	rd       *bufio.Reader // the connection's
	wrapping bool
	out      []byte
	left     int
	c        Conn
}

// maxHandshake bounds a TLS handshake's flight.
const maxHandshake = 256 << 10

func (h *handshake) Write(b []byte) (int, error) {
	if !h.wrapping {
		return h.Conn.Write(b)
	}
	if len(h.out)+len(b) > maxHandshake {
		return 0, protocolError("a TLS handshake longer than %d bytes", maxHandshake)
	}
	h.out = append(h.out, b...)
	return len(b), nil
}

func (h *handshake) Read(b []byte) (int, error) {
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
		if hd[0] != TypePrelogin && hd[0] != TypeReply || n < 8 { // some servers answer in REPLY packets, as go-mssqldb has seen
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
func (h *handshake) flush() error {
	if len(h.out) == 0 {
		return nil
	}
	out := h.out
	h.out = nil
	return h.c.Send(TypePrelogin, out)
}

// Handshake runs the TLS handshake over a TDS connection, as a client or (for tests) a server, and
// leaves TLS writing to the connection directly. TDS 7 carries TLS 1.2 at most: TLS 1.3 is TDS 8's.
// Each write after it is a record of its own, however large (up to TLS's 16 KiB): SQL Server reads a TDS
// packet from one record, and Go's sizing of records by how much was sent splits a packet across
// several, which SQL Server drops the connection over (as go-mssqldb found; it turns the sizing off too).
func Handshake(ctx context.Context, conn net.Conn, rd *bufio.Reader, client bool, cfg *tls.Config) (*tls.Conn, error) {
	h := &handshake{Conn: conn, rd: rd, wrapping: true, c: Conn{W: conn, Size: PacketSize}}
	cfg = cfg.Clone()
	cfg.MaxVersion = tls.VersionTLS12
	cfg.DynamicRecordSizingDisabled = true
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

// ---- LOGIN7

// Login7 is a LOGIN7 message for SQL Server authentication: the client's TDS version, packet size,
// version, process and connection ids, option flags, time zone and locale, and its names: host, user,
// password, application, server, library, language and database. Bytes writes it; ParseLogin7 reads
// one a client sent, without its password.
type Login7 struct {
	TDSVersion, PacketSize, ClientVersion, PID, ConnectionID uint32
	Option1, Option2, TypeFlags, Option3                     byte
	TimeZone                                                 int32
	LCID                                                     uint32
	Host, User, Password, App, Server, Library, Language     string
	Database                                                 string
	ClientID                                                 [6]byte
}

// Login is LOGIN7 for user with password into database, as client (its host, application and library
// name) to server: TDS 7.4, the packet size of PacketSize, en-US, and the options the database must
// open with, as ODBC's.
func Login(client, user, password, database, server string) []byte {
	b := make([]byte, loginFixed)
	binary.LittleEndian.PutUint32(b[4:], Version74)
	binary.LittleEndian.PutUint32(b[8:], PacketSize)
	binary.LittleEndian.PutUint32(b[12:], 0x07000000) // the client's version
	b[24] = 0xe0                                      // the database must open, and the language be set, for the sign-in to succeed
	b[25] = 0x03                                      // ODBC's defaults; the language must be set
	binary.LittleEndian.PutUint32(b[32:], 0x0409)     // LCID: en-US
	return loginFields(b, client, user, password, client, server, "", client, "", database)
}

// Bytes is the message, as Login's: the password obfuscated as TDS defines; the client ID kept; SSPI,
// the file to attach and a new password empty; no extension asked for.
func (l Login7) Bytes() []byte {
	b := make([]byte, loginFixed)
	binary.LittleEndian.PutUint32(b[4:], l.TDSVersion)
	binary.LittleEndian.PutUint32(b[8:], l.PacketSize)
	binary.LittleEndian.PutUint32(b[12:], l.ClientVersion)
	binary.LittleEndian.PutUint32(b[16:], l.PID)
	binary.LittleEndian.PutUint32(b[20:], l.ConnectionID)
	b[24], b[25], b[26], b[27] = l.Option1, l.Option2&^0x80, l.TypeFlags, l.Option3&^0x11 // no integrated security, extension or new password
	binary.LittleEndian.PutUint32(b[28:], uint32(l.TimeZone))
	binary.LittleEndian.PutUint32(b[32:], l.LCID)
	copy(b[72:78], l.ClientID[:])
	return loginFields(b, l.Host, l.User, l.Password, l.App, l.Server, "", l.Library, l.Language, l.Database)
}

// loginFixed is the length of LOGIN7's fixed part.
const loginFixed = 94

// loginFields completes LOGIN7's fixed part b with its fields, in their order: host, user, password
// (obfuscated), application, server, (extension), library, language, database. SSPI, the file to
// attach and a new password are empty.
func loginFields(b []byte, fields ...string) []byte {
	off := loginFixed
	var data []byte
	for i, f := range fields {
		u := UCS2(f)
		if i == 2 {
			obfuscate(u)
		}
		binary.LittleEndian.PutUint16(b[36+4*i:], uint16(off))
		binary.LittleEndian.PutUint16(b[38+4*i:], uint16(len(u)/2))
		data = append(data, u...)
		off += len(u)
	}
	for _, at := range []int{78, 82, 86} {
		binary.LittleEndian.PutUint16(b[at:], uint16(off))
	}
	b = append(b, data...)
	binary.LittleEndian.PutUint32(b, uint32(len(b)))
	return b
}

// obfuscate obfuscates a UCS-2 password as LOGIN7 carries it: each byte's halves swapped, then XORed
// with 0xA5.
func obfuscate(b []byte) {
	for i, c := range b {
		b[i] = (c<<4 | c>>4) ^ 0xa5
	}
}

// ParseLogin7 reads a client's LOGIN7, its password passed over and never kept. SSPI says the client
// asks to sign in with Windows authentication (integrated security), which carries no user.
func ParseLogin7(b []byte) (l Login7, sspi bool, err error) {
	if len(b) < loginFixed || int(binary.LittleEndian.Uint32(b)) != len(b) {
		return Login7{}, false, protocolError("not a LOGIN7 message")
	}
	l = Login7{TDSVersion: binary.LittleEndian.Uint32(b[4:]), PacketSize: binary.LittleEndian.Uint32(b[8:]),
		ClientVersion: binary.LittleEndian.Uint32(b[12:]), PID: binary.LittleEndian.Uint32(b[16:]), ConnectionID: binary.LittleEndian.Uint32(b[20:]),
		Option1: b[24], Option2: b[25], TypeFlags: b[26], Option3: b[27], TimeZone: int32(binary.LittleEndian.Uint32(b[28:])),
		LCID: binary.LittleEndian.Uint32(b[32:])}
	copy(l.ClientID[:], b[72:78])
	field := func(i int) (string, error) {
		off, n := int(binary.LittleEndian.Uint16(b[36+4*i:])), int(binary.LittleEndian.Uint16(b[38+4*i:]))
		if off+2*n > len(b) || n > MaxChars && i != 5 {
			return "", protocolError("a LOGIN7 field beyond the message")
		}
		return FromUCS2(b[off : off+2*n]), nil
	}
	out := []*string{&l.Host, &l.User, nil, &l.App, &l.Server, nil, &l.Library, &l.Language, &l.Database}
	for i, p := range out {
		if p == nil {
			continue
		}
		if *p, err = field(i); err != nil {
			return Login7{}, false, err
		}
	}
	sspi = l.Option2&0x80 != 0 || binary.LittleEndian.Uint16(b[80:]) > 0
	return l, sspi, nil
}

// UCS2 is s in UTF-16, little-endian, as TDS carries text.
func UCS2(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 0, 2*len(u))
	for _, c := range u {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return b
}

// FromUCS2 is UTF-16LE text as a string.
func FromUCS2(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// BatchBody is an SQL batch: ALL_HEADERS with the transaction descriptor (none), then the text.
func BatchBody(query string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, 22)
	b = binary.LittleEndian.AppendUint32(b, 18)
	b = binary.LittleEndian.AppendUint16(b, 2) // the transaction descriptor
	b = binary.LittleEndian.AppendUint64(b, 0)
	b = binary.LittleEndian.AppendUint32(b, 1) // outstanding requests
	return append(b, UCS2(query)...)
}
