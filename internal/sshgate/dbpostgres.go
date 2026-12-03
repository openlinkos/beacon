package sshgate

import (
	"encoding/binary"

	"github.com/openlinkos/beacon/internal/store"
)

// PostgreSQL's wire protocol, version 3, as far as the inspector reads it (dbinspect.go). The client's
// first packet is a startup message (its user and database are recorded), or a request for TLS or GSSAPI
// encryption that the server answers with one byte: S or G, and the rest is encrypted; N, and the client
// goes on in the clear. A client may also start TLS at once (PostgreSQL 17's direct TLS), or send a
// cancel request, which carries no statement. After the startup message every message is a type byte
// and a length: a simple query (Q) and a parse (P, with the statement of a prepared statement) are
// statements; passwords (p), bound parameters (B), COPY data (d) and the rest are passed over unread.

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
}

func newPostgres() *postgres {
	p := &postgres{r: dbReading{server: true}}
	p.in.want(8)
	return p
}

func (p *postgres) state() *dbReading { return &p.r }

// server reads the server's answer to a request for encryption; before the startup message it sends
// nothing else, and after it nothing the inspector needs.
func (p *postgres) server(b []byte) {
	if p.r.done || len(b) == 0 {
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
		p.typ = 0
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
		switch {
		case n-4 > maxDBMessage:
			p.r.stop(store.UnrecordedTooLarge)
		case n == 4: // a statement needs at least its NUL
			p.r.stop(store.UnrecordedUnknown)
		default:
			p.typ = t
			p.in.want(int(n - 4))
		}
	case 'B', 'C', 'c', 'd', 'D', 'E', 'f', 'F', 'H', 'p', 'S', 'X':
		// bind, close, COPY done and data, describe, execute, COPY failed, a function call, flush, a
		// password or other answer to the server's authentication, sync, terminate: no statement
		p.skip = n - 4
		p.in.want(5)
	default:
		p.r.stop(store.UnrecordedUnknown)
	}
}

// body reads a simple query (its text, ended by a NUL) or a parse (the statement's name, then its
// text, each ended by a NUL, then the parameters' types, which are not needed).
func (p *postgres) body(t byte, b []byte) {
	if t == 'P' {
		_, rest, ok := cutNUL(b)
		if !ok {
			p.r.stop(store.UnrecordedUnknown)
			return
		}
		b = rest
	}
	q, _, ok := cutNUL(b)
	if !ok {
		p.r.stop(store.UnrecordedUnknown)
		return
	}
	p.r.statement(q, t == 'P')
}
