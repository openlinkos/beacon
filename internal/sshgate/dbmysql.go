package sshgate

import (
	"encoding/binary"
	"regexp"
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/mysqlwire"
	"github.com/openlinkos/beacon/internal/store"
)

// MySQL's client/server protocol (MariaDB's too), as far as the inspector reads it (dbinspect.go).
// Every packet is a 3-byte length, a sequence number and a payload. The server speaks first, with its
// greeting (protocol 10) and what it can do; the client answers with what it will do, its user, its
// authentication data (never kept) and its database. A client that sets CLIENT_SSL there starts TLS
// next; one that agrees on compression wraps everything after in compressed packets: neither is read
// further. After signing in, every packet numbered 0 is a command: COM_QUERY and COM_STMT_PREPARE carry
// a statement, COM_INIT_DB a change of database, COM_CHANGE_USER a change of user (its authentication
// data again skipped); those that do something without a statement (COM_DROP_DB, COM_PROCESS_KILL, …) are
// recorded as the statement they stand for (myCommandText). The rest of signing in, a statement's
// parameters (COM_STMT_EXECUTE and COM_STMT_SEND_LONG_DATA) and a file sent for LOAD DATA LOCAL INFILE are
// passed over unread: the packets of the authentication and of the file are numbered from 1. A reader of
// the answers takes such packets only where the server asked for them, and tells a file's by that, since
// their numbers start over after 255.

// Capability flags of the client and the server.
const (
	myConnectWithDB    = 1 << 3
	myCompress         = 1 << 5
	myProtocol41       = 1 << 9
	mySSL              = 1 << 11
	mySecureConnection = 1 << 15
	myPluginAuthLenenc = 1 << 21
	myDeprecateEOF     = 1 << 24
	myZstdCompression  = 1 << 26
	myQueryAttributes  = 1 << 27
)

// Status flags: another result follows (SERVER_MORE_RESULTS_EXISTS), and a result's rows wait to be
// fetched (SERVER_STATUS_CURSOR_EXISTS).
const (
	myMoreResults  = 0x0008
	myCursorExists = 0x0040
)

// What of an answer a MySQL reader of the answers waits for.
const (
	myRespFirst      = iota // the answer's first packet: OK, ERR, a file asked for, or a result's column count
	myRespColumns           // a result's column definitions
	myRespColumnsEOF        // the EOF after them, without CLIENT_DEPRECATE_EOF
	myRespRows              // a result's rows, until its EOF or OK
	myRespLeft              // so many packets more: a prepared statement's definitions
)

// maxMyWaiting is how many commands a client may send before the first is answered.
const maxMyWaiting = 1 << 16

// myAnswerKeep is how much of a packet of the server's answer a reader of the answers keeps: an OK's,
// an EOF's or an error's fields.
const myAnswerKeep = 1 << 10

// Commands the inspector reads.
const (
	myQuit          = 0x01
	myInitDB        = 0x02
	myQuery         = 0x03
	myFieldList     = 0x04
	myCreateDB      = 0x05
	myDropDB        = 0x06
	myRefresh       = 0x07
	myShutdown      = 0x08
	myProcessInfo   = 0x0a
	myProcessKill   = 0x0c
	myDebug         = 0x0d
	myChangeUser    = 0x11
	myBinlogDump    = 0x12
	myTableDump     = 0x13
	myRegisterSlave = 0x15
	myStmtPrepare   = 0x16
	myStmtExecute   = 0x17
	myLongData      = 0x18
	myStmtClose     = 0x19
	myStmtFetch     = 0x1c
	myDumpGTID      = 0x1e
	myClone         = 0x20
	myGroupStream   = 0x21
	myBulkExecute   = 0xfa // MariaDB's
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
	full    bool   // the client's last packet was 16 MiB less one: the next continues it
	after   int64  // bytes of a packet to pass over once what is kept of it is read

	// The server's packets, for a reader of the answers: the one being read (spart its header or its
	// payload, slen its length), the bytes of it passed over still to come and those to pass over once
	// what is kept of it is read, whether the last was 16 MiB less one (so the next continues it), what
	// of the answer comes next, and a result's columns and rows counted so far.
	sin               unit
	spart, slen       int
	sskip, sskipAfter int64
	sfull             bool
	resp              int
	cols              uint64
	rows              int64

	// For a reader of the answers: the commands that wait for theirs, oldest first, one for each of the
	// reading's units; and whether the server has asked for a file that the client is sending.
	waiting []byte
	file    bool
}

func newMySQL() *mysql {
	m := &mysql{r: dbReading{server: true}}
	m.srv.want(4)
	m.in.want(4)
	return m
}

// newMySQLAnswers reads a connection Beacon signed in on itself as user to database, with the
// capabilities both sides agreed on, from its first command on, the server's answers too.
func newMySQLAnswers(user, database string, caps uint32) *mysql {
	m := &mysql{r: dbReading{server: true, answers: true}, stage: myCommands, caps: caps, srvCaps: caps}
	m.r.signedIn(user, database)
	m.in.want(4)
	m.sin.want(4)
	return m
}

func (m *mysql) state() *dbReading { return &m.r }

// le24 is a packet's 3-byte length.
func le24(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }

// server reads the server's greeting; after it, nothing the inspector needs, unless it reads the answers.
func (m *mysql) server(b []byte) {
	if m.r.answers {
		m.serverPackets(b)
		return
	}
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
			m.part, m.skip, m.after = myHeader, m.after, 0
			m.in.want(4)
		}
	}
}

// header reads a packet's length and sequence number, and decides what of it to read.
func (m *mysql) header() {
	m.length = le24(m.in.buf)
	seq := m.in.buf[3]
	continued := m.full
	m.full = m.length == 0xffffff && m.stage == myCommands
	switch {
	case continued: // the rest of a packet of 16 MiB or more
		if m.r.open != nil && len(m.r.open.statements) == 1 && m.r.open.statements[0].size > 0 {
			m.r.open.statements[0].size += m.length
		}
		m.skip = int64(m.length)
		m.in.want(4)
	case m.file: // a file's, until an empty one
		m.file = m.length > 0
		m.skip = int64(m.length)
		m.in.want(4)
	case m.stage == myLogin:
		switch {
		case seq != 1 || m.length < 4:
			m.r.stop(store.UnrecordedUnknown)
		case m.length > maxDBMessage:
			m.r.stop(store.UnrecordedTooLarge)
		default:
			m.part, m.in.need = myPayload, 4+m.length
		}
	case seq != 0 && m.r.answers && (len(m.waiting) == 0 || m.waiting[0] != myChangeUser): // nothing the server asked for
		m.r.stop(store.UnrecordedUnknown)
	case seq != 0: // a packet of authentication or of a file: not a command
		m.skip = int64(m.length)
		m.in.want(4)
	case m.length == 0:
		m.r.stop(store.UnrecordedUnknown)
	default:
		m.part, m.in.need = myCommand, 5
	}
}

// command reads a command's first byte: a command with a statement (its first maxDBMessage bytes), a
// database, a user or what it does is read whole; another is passed over; one the inspector does not know
// stops it, as does COM_CLONE, after which the connection speaks another protocol.
func (m *mysql) command() {
	c := m.in.buf[4]
	if c == 0 || c > myGroupStream && c != myBulkExecute || c == myClone {
		m.r.stop(store.UnrecordedUnknown)
		return
	}
	if m.r.answers && c != myQuit && c != myLongData && c != myStmtClose { // those have no answer
		if len(m.waiting) >= maxMyWaiting {
			m.r.stop(store.UnrecordedDropped)
			return
		}
		m.r.command()
		m.waiting = append(m.waiting, c)
	}
	if n := m.reads(c); n > 0 {
		if m.length > n && c != myQuery && c != myStmtPrepare {
			m.r.stop(store.UnrecordedTooLarge)
			return
		}
		keep := min(m.length, n)
		m.part, m.in.need, m.after = myPayload, 4+keep, int64(m.length-keep)
		if m.length == 1 {
			m.payload(m.in.buf[4:])
			m.part = myHeader
			m.in.want(4)
		}
		return
	}
	m.skip = int64(m.length - 1)
	m.part = myHeader
	m.in.want(4)
}

// reads is how much of the command c is read at most; 0 for one that carries nothing: COM_QUIT, COM_PING,
// COM_STATISTICS, COM_SET_OPTION and COM_RESET_CONNECTION, and those about a statement recorded as it was
// prepared (COM_STMT_EXECUTE, COM_STMT_SEND_LONG_DATA, COM_STMT_CLOSE, COM_STMT_RESET, COM_STMT_FETCH and
// MariaDB's COM_STMT_BULK_EXECUTE).
func (m *mysql) reads(c byte) int {
	switch c {
	case myQuery, myStmtPrepare, myInitDB, myChangeUser, myFieldList, myCreateDB, myDropDB, myRefresh, myShutdown, myProcessInfo,
		myProcessKill, myDebug, myBinlogDump, myTableDump, myRegisterSlave, myDumpGTID, myGroupStream:
		return maxDBMessage
	}
	return 0
}

// myCommandText is a command that does something without a statement as the statement it stands for, or a
// comment that says what it is; b is what follows its first byte.
func myCommandText(c byte, b []byte) string {
	name, _, _ := cutNUL(b)
	quoted := "`" + strings.ReplaceAll(string(name), "`", "``") + "`"
	id := "?"
	if len(b) >= 4 {
		id = strconv.FormatUint(uint64(binary.LittleEndian.Uint32(b)), 10)
	}
	switch c {
	case myFieldList:
		return "SHOW FIELDS FROM " + quoted + " -- COM_FIELD_LIST"
	case myCreateDB:
		return "CREATE DATABASE " + quoted + " -- COM_CREATE_DB"
	case myDropDB:
		return "DROP DATABASE " + quoted + " -- COM_DROP_DB"
	case myRefresh:
		what := "?"
		if len(b) > 0 {
			what = "0x" + strconv.FormatUint(uint64(b[0]), 16)
		}
		return "FLUSH -- COM_REFRESH, flags " + what
	case myShutdown:
		return "SHUTDOWN -- COM_SHUTDOWN"
	case myProcessInfo:
		return "SHOW PROCESSLIST -- COM_PROCESS_INFO"
	case myProcessKill:
		return "KILL " + id + " -- COM_PROCESS_KILL"
	case myDebug:
		return "-- COM_DEBUG: the server writes its state to its log"
	case myBinlogDump:
		return "-- COM_BINLOG_DUMP: the server's binary log, read as a replica"
	case myDumpGTID:
		return "-- COM_BINLOG_DUMP_GTID: the server's binary log, read as a replica"
	case myTableDump:
		return "-- COM_TABLE_DUMP: a table, read as a replica"
	case myRegisterSlave:
		return "-- COM_REGISTER_SLAVE: registered as replica " + id
	case myGroupStream:
		return "-- COM_SUBSCRIBE_GROUP_REPLICATION_STREAM"
	}
	return ""
}

// payload reads a whole packet: the client's answer to the greeting, or a command.
func (m *mysql) payload(b []byte) {
	if m.stage == myLogin {
		m.login(b)
		return
	}
	size := 0
	if m.after > 0 { // what is read of the text is not all of it
		size = m.length - 1
	}
	switch b[0] {
	case myQuery:
		q := b[1:]
		if m.caps&myQueryAttributes != 0 {
			var ok bool
			if q, ok = skipQueryAttributes(q); !ok {
				why := store.UnrecordedUnknown
				if m.after > 0 {
					why = store.UnrecordedTooLarge
				}
				m.r.stop(why)
				return
			}
			size = max(0, size-(len(b)-1-len(q)))
		}
		m.r.statementOf(q, size, false, false)
		if db := useDatabase.FindSubmatch(q); db != nil { // the statements after it go to that database
			m.r.database = string(db[1]) + string(db[2])
		}
	case myStmtPrepare:
		m.r.statementOf(b[1:], size, true, false)
	case myInitDB:
		m.r.database = string(b[1:])
	case myChangeUser:
		m.changeUser(b[1:])
	default:
		m.r.statementIn([]byte(myCommandText(b[0], b[1:])), false, false)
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
		n, rest, ok := mysqlwire.Lenenc(b)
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

// skipQueryAttributes passes over the query attributes before a COM_QUERY's statement (with
// CLIENT_QUERY_ATTRIBUTES): their count and the count of sets (1), then, when there are any, which are
// NULL, a flag that their types follow, each one's type and name, and their values. The values are
// never kept.
func skipQueryAttributes(b []byte) ([]byte, bool) {
	count, b, ok := mysqlwire.Lenenc(b)
	if !ok {
		return nil, false
	}
	if _, b, ok = mysqlwire.Lenenc(b); !ok {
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
		name, rest, ok := mysqlwire.Lenenc(b[2:])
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
		n, rest, ok := mysqlwire.Lenenc(b)
		if !ok || uint64(len(rest)) < n {
			return 0, false
		}
		return len(b) - len(rest) + int(n), true
	}
	return 0, false
}

// serverPackets reads the server's packets, for a reader of the answers, keeping of each what an answer
// is told by.
func (m *mysql) serverPackets(b []byte) {
	for len(b) > 0 && !m.r.done {
		if m.sskip > 0 {
			k := min(m.sskip, int64(len(b)))
			m.sskip -= k
			b = b[k:]
			continue
		}
		var complete bool
		if b, complete = m.sin.fill(b); !complete {
			return
		}
		if m.spart == myPayload {
			m.answer(m.sin.buf, m.slen)
			m.spart, m.sskip, m.sskipAfter = myHeader, m.sskipAfter, 0
			m.sin.want(4)
			continue
		}
		n := le24(m.sin.buf)
		continued := m.sfull
		m.sfull = n == 0xffffff
		if continued { // the rest of a packet of 16 MiB or more: nothing to tell
			m.sskip = int64(n)
			m.sin.want(4)
			continue
		}
		keep := min(n, myAnswerKeep)
		m.slen, m.sskipAfter = n, int64(n-keep)
		if keep == 0 {
			m.answer(nil, 0)
			m.sskip, m.sskipAfter = m.sskipAfter, 0
			m.sin.want(4)
			continue
		}
		m.spart = myPayload
		m.sin.want(keep)
	}
}

// answer reads one packet of the server's answer to the oldest command that waits (p is what is kept of
// it, n its length): an OK, an error, a result's column count, definitions, rows and its end; or, as the
// command has it, one packet of any kind, rows alone until their end, or what signing in anew takes.
func (m *mysql) answer(p []byte, n int) {
	if len(m.waiting) == 0 {
		return
	}
	var first byte
	if len(p) > 0 {
		first = p[0]
	}
	if first == 0xff && len(p) >= 3 && p[1] == 0xff && p[2] == 0xff { // MariaDB's report of a statement's progress
		return
	}
	deprecateEOF := m.caps&myDeprecateEOF != 0
	last := first == 0xfe && (deprecateEOF && n < 0xffffff || n < 9) // an EOF, or the OK in its place
	command := m.waiting[0]
	switch command {
	case myQuery, myStmtExecute, myProcessInfo, myBulkExecute, myStmtPrepare:
	case myFieldList, myStmtFetch, myBinlogDump, myDumpGTID, myTableDump, myGroupStream: // rows, or definitions, alone
		if m.resp == myRespFirst {
			m.rows, m.resp = 0, myRespRows
		}
	case myChangeUser: // the server may ask for more before it says OK, or why not
		if first == 0xff {
			m.r.failed(myErr(p))
		}
		if first == 0x00 || first == 0xff {
			m.end()
		}
		return
	default: // one packet
		if first == 0xff {
			m.r.failed(myErr(p))
		} else {
			m.r.completed(-1)
		}
		m.end()
		return
	}
	switch m.resp {
	case myRespFirst:
		switch {
		case first == 0xff:
			m.r.failed(myErr(p))
			m.end()
		case first == 0x00 && command == myStmtPrepare: // prepared: its parameters' and its columns' definitions follow
			m.r.completed(-1)
			m.cols, m.resp = 0, myRespLeft
			if len(p) >= 9 {
				for _, defs := range []uint16{binary.LittleEndian.Uint16(p[5:]), binary.LittleEndian.Uint16(p[7:])} {
					if defs > 0 {
						m.cols += uint64(defs)
						if !deprecateEOF {
							m.cols++
						}
					}
				}
			}
			if m.cols == 0 {
				m.end()
			}
		case first == 0x00:
			rows, status := myOK(p[1:])
			m.r.completed(rows)
			if status&myMoreResults == 0 {
				m.end()
			}
		case first == 0xfb: // a file asked for: the client sends it, then the server says OK or why not
			m.file = true
		case first == 0xfe && n < 9:
			m.end()
		default:
			cols, _, ok := mysqlwire.Lenenc(p)
			if !ok || cols == 0 {
				m.end()
				return
			}
			m.cols, m.rows, m.resp = cols, 0, myRespColumns
		}
	case myRespLeft:
		if m.cols--; m.cols == 0 {
			m.end()
		}
	case myRespColumns:
		if m.cols--; m.cols == 0 {
			m.resp = myRespColumnsEOF
			if deprecateEOF {
				m.resp = myRespRows
			}
		}
	case myRespColumnsEOF:
		m.resp = myRespRows
		if len(p) >= 5 && binary.LittleEndian.Uint16(p[3:5])&myCursorExists != 0 { // its rows are fetched later
			m.r.completed(-1)
			m.end()
		}
	case myRespRows:
		switch {
		case first == 0xff:
			m.r.failed(myErr(p))
			m.end()
		case last:
			m.r.completed(m.rows)
			var status uint16
			if deprecateEOF {
				_, status = myOK(p[1:])
			} else if len(p) >= 5 {
				status = binary.LittleEndian.Uint16(p[3:5])
			}
			m.resp = myRespFirst
			if status&myMoreResults == 0 {
				m.end()
			}
		default:
			m.rows++
		}
	}
}

// end tells the answer's end: the next command's comes after it.
func (m *mysql) end() {
	m.r.ended()
	m.waiting = m.waiting[1:]
	m.resp = myRespFirst
}

// myOK reads an OK packet's body: its affected rows and its status flags.
func myOK(b []byte) (int64, uint16) {
	rows, rest, ok := mysqlwire.Lenenc(b)
	if !ok {
		return -1, 0
	}
	if _, rest, ok = mysqlwire.Lenenc(rest); !ok || len(rest) < 2 {
		return int64(min(rows, 1<<62)), 0
	}
	return int64(min(rows, 1<<62)), binary.LittleEndian.Uint16(rest)
}

// myErr reads an error packet: its code, its SQLSTATE and its message, cut at 500 characters.
func myErr(p []byte) string {
	if len(p) < 3 {
		return "error"
	}
	code := binary.LittleEndian.Uint16(p[1:3])
	msg := p[3:]
	state := ""
	if len(msg) >= 6 && msg[0] == '#' {
		state, msg = dbName(string(msg[1:6])), msg[6:]
	}
	return strings.TrimSpace(strconv.Itoa(int(code)) + " " + state + " " + cutMessage(string(msg)))
}
