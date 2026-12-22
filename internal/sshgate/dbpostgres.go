package sshgate

import (
	"encoding/binary"
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/store"
)

// PostgreSQL's wire protocol, version 3, as far as the inspector reads it (dbinspect.go). The client's
// first packet is a startup message (its user and database are recorded), or a request for TLS or GSSAPI
// encryption that the server answers with one byte: S or G, and the rest is encrypted; N, and the client
// goes on in the clear. A client may also start TLS at once (PostgreSQL 17's direct TLS), or send a
// cancel request, which carries no statement. After the startup message every message is a type byte
// and a length: a simple query (Q), a parse (P, with the statement of a prepared statement) and a
// function call (F, which runs a function by its number) are statements; passwords (p), bound parameters
// (B), COPY data (d) and the rest are passed over unread.

const (
	pgSSLRequest    = 80877103
	pgGSSENCRequest = 80877104
	pgCancelRequest = 80877102
	pgMaxStartup    = 10000 // the server's own limit on a startup packet
	pgMaxMessage    = 1 << 30
)

// What a PostgreSQL reader waits for.
const (
	pgFirst    = iota // the client's first packet, or its next after an N
	pgAnswer          // the server's answer to a request for encryption
	pgMessages        // the client's messages, after the startup message
)

type postgres struct {
	r     dbReading
	stage int
	asked uint32 // the encryption the client asked for: pgSSLRequest or pgGSSENCRequest
	in    unit   // the client's packet or message being read
	typ   byte   // the type of the message whose body is being read; 0 while a header is
	skip  int64  // bytes of a message passed over still to come
	after int64  // those to pass over once what is kept of the message is read

	// The server's messages, for a reader of the answers: the one being read, its type (0 while its
	// header is), the bytes of it passed over still to come, and those to pass over once what is kept
	// of it is read.
	sin               unit
	styp              byte
	sskip, sskipAfter int64
}

func newPostgres() *postgres {
	p := &postgres{r: dbReading{server: true}}
	p.in.want(8)
	return p
}

// pgAnswerKeep is how much of a message the server answers with a reader of the answers keeps: a
// command's tag, an error's fields.
const pgAnswerKeep = 8 << 10

// newPostgresAnswers reads a connection Beacon signed in on itself as user to database, from its first
// message on, the server's answers too.
func newPostgresAnswers(user, database string) *postgres {
	p := &postgres{r: dbReading{server: true, answers: true}, stage: pgMessages}
	p.r.signedIn(user, database)
	p.in.want(5)
	p.sin.want(5)
	return p
}

func (p *postgres) state() *dbReading { return &p.r }

// server reads the server's answer to a request for encryption; before the startup message it sends
// nothing else, and after it nothing the inspector needs.
func (p *postgres) server(b []byte) {
	if p.r.done || len(b) == 0 {
		return
	}
	if p.r.answers {
		p.serverMessages(b)
		return
	}
	if p.stage != pgAnswer {
		return
	}
	switch {
	case len(b) == 1 && b[0] == 'N': // in the clear: the client's next packet is a first one again
		p.stage = pgFirst
		p.in.want(8)
	case b[0] == 'S' && p.asked == pgSSLRequest, b[0] == 'G' && p.asked == pgGSSENCRequest:
		p.r.stop(store.UnrecordedEncrypted)
	default: // an error, or not PostgreSQL
		p.r.stop(store.UnrecordedUnknown)
	}
}

func (p *postgres) client(b []byte) {
	for len(b) > 0 && !p.r.done {
		if p.skip > 0 {
			k := min(p.skip, int64(len(b)))
			p.skip -= k
			b = b[k:]
			continue
		}
		var complete bool
		switch p.stage {
		case pgAnswer: // a client waits for the answer before it says more
			p.r.stop(store.UnrecordedUnknown)
			return
		case pgFirst:
			if len(p.in.buf) == 0 && b[0] == 0x16 { // a TLS handshake record: direct TLS, without asking
				p.r.stop(store.UnrecordedEncrypted)
				return
			}
			if b, complete = p.in.fill(b); complete {
				p.first()
			}
		case pgMessages:
			if b, complete = p.in.fill(b); complete {
				p.message()
			}
		}
	}
}

// first reads the client's first packet: its length and code, then, for a startup message, the rest.
func (p *postgres) first() {
	if len(p.in.buf) > 8 {
		p.startup(p.in.buf[8:])
		return
	}
	n := binary.BigEndian.Uint32(p.in.buf[0:4])
	code := binary.BigEndian.Uint32(p.in.buf[4:8])
	switch {
	case (code == pgSSLRequest || code == pgGSSENCRequest) && n == 8:
		p.asked, p.stage = code, pgAnswer
	case code == pgCancelRequest && n == 16:
		p.r.stop("") // a cancel carries no statement, and nothing follows it
	case code>>16 == 3 && n > 8 && n <= pgMaxStartup: // protocol 3.x
		p.in.need = int(n)
	default:
		p.r.stop(store.UnrecordedUnknown)
	}
}

// startup reads a startup message's parameters, names and values each ended by a NUL, the list by
// another, for the user and the database (the user's own name unless it says).
func (p *postgres) startup(b []byte) {
	var user, database string
	for len(b) > 0 && b[0] != 0 {
		k, rest, ok := cutNUL(b)
		if !ok {
			p.r.stop(store.UnrecordedUnknown)
			return
		}
		v, rest, ok := cutNUL(rest)
		if !ok {
			p.r.stop(store.UnrecordedUnknown)
			return
		}
		switch string(k) {
		case "user":
			user = string(v)
		case "database":
			database = string(v)
		}
		b = rest
	}
	if len(b) == 0 { // the list's own NUL is missing
		p.r.stop(store.UnrecordedUnknown)
		return
	}
	if database == "" {
		database = user
	}
	p.r.signedIn(user, database)
	p.r.server = false
	p.stage, p.typ = pgMessages, 0
	p.in.want(5)
}

// message reads a message's header (its type and length) or, for a statement, its body.
func (p *postgres) message() {
	if p.typ != 0 {
		p.body(p.typ, p.in.buf)
		p.typ, p.skip, p.after = 0, p.after, 0
		p.in.want(5)
		return
	}
	t := p.in.buf[0]
	n := int64(binary.BigEndian.Uint32(p.in.buf[1:5]))
	if n < 4 || n > pgMaxMessage {
		p.r.stop(store.UnrecordedUnknown)
		return
	}
	switch t {
	case 'Q', 'P':
		if n == 4 { // a statement needs at least its NUL
			p.r.stop(store.UnrecordedUnknown)
			return
		}
		keep := min(n-4, maxDBMessage)
		p.typ, p.after = t, n-4-keep
		p.in.want(int(keep))
	case 'F': // a function's number, then its arguments
		if n < 8 {
			p.r.stop(store.UnrecordedUnknown)
			return
		}
		p.typ, p.after = t, n-8
		p.in.want(4)
	case 'S': // sync: the extended protocol's messages since the last one have their answer
		p.r.sync()
		p.skip = n - 4
		p.in.want(5)
	case 'B', 'C', 'c', 'd', 'D', 'E', 'f', 'H', 'p', 'X':
		// bind, close, COPY done and data, describe, execute (of a statement recorded as it was
		// prepared), COPY failed, flush, a password or other answer to the server's authentication,
		// terminate: no statement
		p.skip = n - 4
		p.in.want(5)
	default:
		p.r.stop(store.UnrecordedUnknown)
	}
}

// body reads a simple query (its text, ended by a NUL), a parse (the statement's name, then its text, each
// ended by a NUL, then the parameters' types, which are not needed), of either the first maxDBMessage
// bytes, or a function call's number.
func (p *postgres) body(t byte, b []byte) {
	if t == 'F' {
		call := "-- a function call, of the function numbered " + strconv.FormatUint(uint64(binary.BigEndian.Uint32(b)), 10) + " (pg_proc's oid)"
		p.r.statementIn([]byte(call), false, true)
		return
	}
	why := store.UnrecordedUnknown
	if p.after > 0 {
		why = store.UnrecordedTooLarge
	}
	if t == 'P' {
		_, rest, ok := cutNUL(b)
		if !ok {
			p.r.stop(why)
			return
		}
		b = rest
	}
	q, _, ok := cutNUL(b)
	size := 0
	switch {
	case ok:
	case p.after > 0: // the rest of the text is passed over
		size = len(b) + int(p.after) - 1
	default:
		p.r.stop(why)
		return
	}
	p.r.statementOf(q, size, t == 'P', t == 'Q')
}

// serverMessages reads the server's messages, for a reader of the answers: a command completed (its tag
// says its rows), an error (its code and message) and ready for a query (the answer ends). The rest are
// passed over, at any size.
func (p *postgres) serverMessages(b []byte) {
	for len(b) > 0 && !p.r.done {
		if p.sskip > 0 {
			k := min(p.sskip, int64(len(b)))
			p.sskip -= k
			b = b[k:]
			continue
		}
		var complete bool
		if b, complete = p.sin.fill(b); !complete {
			return
		}
		if p.styp != 0 {
			p.answer(p.styp, p.sin.buf)
			p.styp, p.sskip, p.sskipAfter = 0, p.sskipAfter, 0
			p.sin.want(5)
			continue
		}
		t := p.sin.buf[0]
		n := int64(binary.BigEndian.Uint32(p.sin.buf[1:5])) - 4
		if n < 0 || n > pgMaxMessage {
			p.r.stop(store.UnrecordedUnknown)
			return
		}
		switch t {
		case 'C', 'E', 'Z':
			keep := min(n, pgAnswerKeep)
			if keep == 0 {
				p.answer(t, nil)
				p.sin.want(5)
				continue
			}
			p.styp, p.sskipAfter = t, n-keep
			p.sin.want(int(keep))
		default:
			p.sskip = n
			p.sin.want(5)
		}
	}
}

// answer reads one of the server's messages an answer is told by.
func (p *postgres) answer(t byte, body []byte) {
	switch t {
	case 'C':
		tag, _, _ := cutNUL(body)
		p.r.completed(tagRows(string(tag)))
	case 'E':
		code, msg := pgFields(body)
		p.r.failed(strings.TrimSpace(code + " " + msg))
	case 'Z':
		p.r.ended()
	}
}

// tagRows is the rows a command's tag says (SELECT 3, INSERT 0 2, UPDATE 1, COPY 5); -1 for a tag that
// says none.
func tagRows(tag string) int64 {
	f := strings.Fields(tag)
	if len(f) < 2 {
		return -1
	}
	n, err := strconv.ParseInt(f[len(f)-1], 10, 64)
	if err != nil || n < 0 {
		return -1
	}
	return n
}

// pgFields reads an error's code and message, the message cut at 500 characters.
func pgFields(body []byte) (code, msg string) {
	for len(body) > 1 {
		field := body[0]
		v, rest, ok := cutNUL(body[1:])
		if !ok {
			break
		}
		switch field {
		case 'C':
			code = dbName(string(v))
		case 'M':
			msg = string(v)
		}
		body = rest
	}
	return code, cutMessage(msg)
}
