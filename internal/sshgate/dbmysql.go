package sshgate

import (
	"encoding/binary"
	"regexp"

	"github.com/openlinkos/beacon/internal/store"
)

// MySQL's client/server protocol (MariaDB's too), as far as the inspector reads it (dbinspect.go).
// Every packet is a 3-byte length, a sequence number and a payload. The server speaks first, with its
// greeting (protocol 10) and what it can do; the client answers with what it will do, its user, its
// authentication data (never kept) and its database. A client that sets CLIENT_SSL there starts TLS
// next; one that agrees on compression wraps everything after in compressed packets: neither is read
// further. After signing in, every packet numbered 0 is a command: COM_QUERY and COM_STMT_PREPARE carry
// a statement, COM_INIT_DB a change of database, COM_CHANGE_USER a change of user (its authentication
// data again skipped). The rest of signing in, a statement's parameters (COM_STMT_EXECUTE and
// COM_STMT_SEND_LONG_DATA) and a file sent for LOAD DATA LOCAL INFILE are passed over unread: the
// packets of the authentication and of the file are numbered from 1.

// Capability flags of the client and the server.
const (
	myConnectWithDB    = 1 << 3
	myCompress         = 1 << 5
	myProtocol41       = 1 << 9
	mySSL              = 1 << 11
	mySecureConnection = 1 << 15
	myPluginAuthLenenc = 1 << 21
	myZstdCompression  = 1 << 26
	myQueryAttributes  = 1 << 27
)

// Commands the inspector reads.
const (
	myInitDB      = 0x02
	myQuery       = 0x03
	myChangeUser  = 0x11
	myStmtPrepare = 0x16
)

// What a MySQL reader waits for.
const (
	myGreeting = iota // the server's greeting
	myLogin           // the client's answer to it
	myCommands        // commands, after signing in
)

// Parts of a packet a MySQL reader reads.
const (
	myHeader  = iota // its length and sequence number
	myCommand        // a command's first byte, which says what it is
	myPayload        // the whole payload
)

type mysql struct {
	r       dbReading
	stage   int
	srv     unit // the server's greeting
	in      unit // the client's packet being read
	part    int
	length  int    // the payload's length of the packet being read
	skip    int64  // bytes of a packet passed over still to come
	srvCaps uint32 // what the server can do
	caps    uint32 // what the client and the server agreed on
}

func newMySQL() *mysql {
	m := &mysql{r: dbReading{server: true}}
	m.srv.want(4)
	m.in.want(4)
	return m
}

func (m *mysql) state() *dbReading { return &m.r }

// le24 is a packet's 3-byte length.
func le24(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }

// server reads the server's greeting; after it, nothing the inspector needs.
func (m *mysql) server(b []byte) {
	for len(b) > 0 && m.stage == myGreeting && !m.r.done {
		var complete bool
		if b, complete = m.srv.fill(b); !complete {
			return
		}
		if m.srv.need == 4 {
			n := le24(m.srv.buf)
			if m.srv.buf[3] != 0 || n == 0 || n > 64<<10 {
				m.r.stop(store.UnrecordedUnknown)
				return
			}
			m.srv.need = 4 + n
			continue
		}
		m.greeting(m.srv.buf[4:])
	}
}

// greeting reads the server's Handshake v10 for what it can do: the protocol's version, the server's
// version ended by a NUL, a thread ID, 8 bytes of a challenge, a filler, the lower 2 bytes of the
// capability flags, then, when there is more, a character set, the status and the upper 2 bytes.
func (m *mysql) greeting(b []byte) {
	switch b[0] {
	case 10:
	case 0xff: // an error: the server refused the connection, and nothing follows
		m.r.stop("")
		return
	default:
		m.r.stop(store.UnrecordedUnknown)
		return
	}
	_, rest, ok := cutNUL(b[1:])
	if !ok || len(rest) < 4+8+1+2 {
		m.r.stop(store.UnrecordedUnknown)
		return
	}
	m.srvCaps = uint32(binary.LittleEndian.Uint16(rest[13:15]))
	if len(rest) >= 15+1+2+2 {
		m.srvCaps |= uint32(binary.LittleEndian.Uint16(rest[18:20])) << 16
	}
	m.stage, m.r.server = myLogin, false
}

func (m *mysql) client(b []byte) {
	for len(b) > 0 && !m.r.done {
		if m.stage == myGreeting { // a client waits for the server's greeting
			m.r.stop(store.UnrecordedUnknown)
			return
		}
		if m.skip > 0 {
			k := min(m.skip, int64(len(b)))
			m.skip -= k
			b = b[k:]
			continue
		}
		var complete bool
		if b, complete = m.in.fill(b); !complete {
			return
		}
		switch m.part {
		case myHeader:
			m.header()
		case myCommand:
			m.command()
		case myPayload:
			m.payload(m.in.buf[4:])
			m.part = myHeader
			m.in.want(4)
		}
	}
}

// header reads a packet's length and sequence number, and decides what of it to read.
func (m *mysql) header() {
	m.length = le24(m.in.buf)
	seq := m.in.buf[3]
	switch {
	case m.stage == myLogin:
		switch {
		case seq != 1 || m.length < 4:
			m.r.stop(store.UnrecordedUnknown)
		case m.length > maxDBMessage:
			m.r.stop(store.UnrecordedTooLarge)
		default:
			m.part, m.in.need = myPayload, 4+m.length
		}
	case seq != 0: // a packet of authentication or of a file: not a command
		m.skip = int64(m.length)
		m.in.want(4)
	case m.length == 0:
		m.r.stop(store.UnrecordedUnknown)
	default:
		m.part, m.in.need = myCommand, 5
	}
}

// command reads a command's first byte: a command with a statement, a database or a user is read
// whole; another is passed over; one the inspector does not know stops it.
func (m *mysql) command() {
	switch c := m.in.buf[4]; {
	case c == myQuery || c == myStmtPrepare || c == myInitDB || c == myChangeUser:
		if m.length > maxDBMessage {
			m.r.stop(store.UnrecordedTooLarge)
			return
		}
		m.part, m.in.need = myPayload, 4+m.length
		if m.length == 1 {
			m.payload(m.in.buf[4:])
			m.part = myHeader
			m.in.want(4)
		}
	case c >= 0x01 && c <= 0x21 || c == 0xfa: // the protocol's other commands, and MariaDB's bulk execute
		m.skip = int64(m.length - 1)
		m.part = myHeader
		m.in.want(4)
	default:
		m.r.stop(store.UnrecordedUnknown)
	}
}

// payload reads a whole packet: the client's answer to the greeting, or a command.
func (m *mysql) payload(b []byte) {
	if m.stage == myLogin {
		m.login(b)
		return
	}
	switch b[0] {
	case myQuery:
		q := b[1:]
		if m.caps&myQueryAttributes != 0 {
			var ok bool
			if q, ok = skipQueryAttributes(q); !ok {
				m.r.stop(store.UnrecordedUnknown)
				return
			}
		}
		m.r.statement(q, false)
		if db := useDatabase.FindSubmatch(q); db != nil { // the statements after it go to that database
			m.r.database = string(db[1]) + string(db[2])
		}
	case myStmtPrepare:
		m.r.statement(b[1:], true)
	case myInitDB:
		m.r.database = string(b[1:])
	case myChangeUser:
		m.changeUser(b[1:])
	}
}

// useDatabase finds a statement that is USE and nothing else, and the database it names.
var useDatabase = regexp.MustCompile("(?is)^\\s*use\\s+(?:`([^`]{1,64})`|([^\\s;`]{1,64}))\\s*;?\\s*$")

// login reads the client's HandshakeResponse41: its capability flags, the most it sends at once, a
// character set and a filler (32 bytes), its user ended by a NUL, its authentication data (skipped),
// and, when it says so, its database ended by a NUL. A client asking for TLS sends the first 32 bytes
// alone, with CLIENT_SSL.
func (m *mysql) login(b []byte) {
	caps := binary.LittleEndian.Uint32(b[0:4])
	switch {
	case caps&myProtocol41 == 0: // the protocol of MySQL 4.0 and before
		m.r.stop(store.UnrecordedUnknown)
		return
	case caps&mySSL != 0:
		m.r.stop(store.UnrecordedEncrypted)
		return
	case len(b) < 32:
		m.r.stop(store.UnrecordedUnknown)
		return
	}
	user, rest, ok := cutNUL(b[32:])
	if !ok {
		m.r.stop(store.UnrecordedUnknown)
		return
	}
	if rest, ok = skipAuth(rest, caps); !ok {
		m.r.stop(store.UnrecordedUnknown)
		return
	}
	var database []byte
	if caps&myConnectWithDB != 0 && len(rest) > 0 {
		database, _, _ = cutNUL(rest)
	}
	m.r.signedIn(string(user), string(database))
	m.caps = caps & m.srvCaps
	if m.caps&(myCompress|myZstdCompression) != 0 {
		m.r.stop(store.UnrecordedCompressed)
		return
	}
	m.stage = myCommands
}

// changeUser reads COM_CHANGE_USER for the new user and database: the user ended by a NUL, the
// authentication data (skipped), the database ended by a NUL.
func (m *mysql) changeUser(b []byte) {
	user, rest, ok := cutNUL(b)
	if !ok {
		m.r.stop(store.UnrecordedUnknown)
		return
	}
	if m.caps&mySecureConnection != 0 { // a length byte, then the data
		if len(rest) < 1 || len(rest) < 1+int(rest[0]) {
			m.r.stop(store.UnrecordedUnknown)
			return
		}
		rest = rest[1+int(rest[0]):]
	} else if _, rest, ok = cutNUL(rest); !ok {
		m.r.stop(store.UnrecordedUnknown)
		return
	}
	database, _, _ := cutNUL(rest)
	m.r.user, m.r.database = string(user), string(database)
}

// skipAuth passes over the authentication data of the client's answer to the greeting, as its flags say
// it is sent: with a length-encoded length, with a length byte, or ended by a NUL.
func skipAuth(b []byte, caps uint32) ([]byte, bool) {
	switch {
	case caps&myPluginAuthLenenc != 0:
		n, rest, ok := lenenc(b)
		if !ok || uint64(len(rest)) < n {
			return nil, false
		}
		return rest[n:], true
	case caps&mySecureConnection != 0:
		if len(b) < 1 || len(b) < 1+int(b[0]) {
			return nil, false
		}
		return b[1+int(b[0]):], true
	}
	_, rest, ok := cutNUL(b)
	return rest, ok
}

// lenenc reads a length-encoded integer.
func lenenc(b []byte) (uint64, []byte, bool) {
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

// skipQueryAttributes passes over the query attributes before a COM_QUERY's statement (with
// CLIENT_QUERY_ATTRIBUTES): their count and the count of sets (1), then, when there are any, which are
// NULL, a flag that their types follow, each one's type and name, and their values. The values are
// never kept.
func skipQueryAttributes(b []byte) ([]byte, bool) {
	count, b, ok := lenenc(b)
	if !ok {
		return nil, false
	}
	if _, b, ok = lenenc(b); !ok {
		return nil, false
	}
	if count == 0 {
		return b, true
	}
	if count > 4096 {
		return nil, false
	}
	n := int(count)
	nulls := (n + 7) / 8
	if len(b) < nulls+1 || b[nulls] != 1 {
		return nil, false
	}
	null, b := b[:nulls], b[nulls+1:]
	types := make([]byte, n)
	for i := range n {
		if len(b) < 2 {
			return nil, false
		}
		types[i] = b[0]
		name, rest, ok := lenenc(b[2:])
		if !ok || uint64(len(rest)) < name {
			return nil, false
		}
		b = rest[name:]
	}
	for i, t := range types {
		if null[i/8]&(1<<(i%8)) != 0 {
			continue
		}
		size, ok := binarySize(t, b)
		if !ok || len(b) < size {
			return nil, false
		}
		b = b[size:]
	}
	return b, true
}

// binarySize is the size of a value of type t in the binary protocol, at the start of b.
func binarySize(t byte, b []byte) (int, bool) {
	switch t {
	case 0x06: // NULL
		return 0, true
	case 0x01: // TINY
		return 1, true
	case 0x02, 0x0d: // SHORT, YEAR
		return 2, true
	case 0x03, 0x09, 0x04: // LONG, INT24, FLOAT
		return 4, true
	case 0x08, 0x05: // LONGLONG, DOUBLE
		return 8, true
	case 0x07, 0x0a, 0x0b, 0x0c: // TIMESTAMP, DATE, TIME, DATETIME: a length byte, then that many
		if len(b) < 1 {
			return 0, false
		}
		return 1 + int(b[0]), true
	case 0x00, 0x0f, 0x10, 0xf5, 0xf6, 0xf7, 0xf8, 0xf9, 0xfa, 0xfb, 0xfc, 0xfd, 0xfe, 0xff:
		// DECIMAL, VARCHAR, BIT, JSON, NEWDECIMAL, ENUM, SET, the BLOBs, VAR_STRING, STRING, GEOMETRY
		n, rest, ok := lenenc(b)
		if !ok || uint64(len(rest)) < n {
			return 0, false
		}
		return len(b) - len(rest) + int(n), true
	}
	return 0, false
}
