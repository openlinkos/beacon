package sqlwire

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // G501: PostgreSQL's md5 authentication is MD5 by definition
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/scram"
)

// PostgreSQL's frontend/backend protocol 3.0, the client's side: TLS asked for with an SSLRequest, a
// startup message, authentication (cleartext over TLS only, MD5, or SCRAM-SHA-256 without channel
// binding), then statements over the simple query protocol. Every message after the startup one is a
// type byte, a length that counts itself, and a body.

const (
	pgProtocol      = 3 << 16  // 3.0
	pgSSLRequest    = 80877103 // asks the server to speak TLS
	pgGSSENCRequest = 80877104 // asks the server to speak GSSAPI's encryption
	pgCancelRequest = 80877102 // asks the server to cancel a running statement
)

// pgSend writes a message: its type (none for the startup message), its length and its body.
func (c *Conn) pgSend(typ byte, body []byte) error {
	if _, err := c.conn.Write(pgMessage(nil, typ, body)); err != nil {
		return lost(err)
	}
	return nil
}

// pgMessage appends a message to b: its type (none for a startup message), its length and its body.
func pgMessage(b []byte, typ byte, body []byte) []byte {
	if typ != 0 {
		b = append(b, typ)
	}
	b = binary.BigEndian.AppendUint32(b, uint32(len(body)+4))
	return append(b, body...)
}

// pgRecv reads a message of at most limit bytes.
func (c *Conn) pgRecv(limit int) (byte, []byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(c.rd, h[:]); err != nil {
		return 0, nil, lost(err)
	}
	n := binary.BigEndian.Uint32(h[1:])
	if n < 4 || int64(n)-4 > int64(limit) {
		return 0, nil, fmt.Errorf("%w: not a PostgreSQL message (type %q, length %d)", ErrProtocol, h[0], n)
	}
	body := make([]byte, n-4)
	if _, err := io.ReadFull(c.rd, body); err != nil {
		return 0, nil, lost(err)
	}
	return h[0], body, nil
}

// pgRequestTLS asks the server to speak TLS and reads its one-byte answer, from the connection itself:
// nothing after it may be read before TLS.
func pgRequestTLS(conn io.ReadWriter) error {
	req := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, 8), pgSSLRequest)
	if _, err := conn.Write(req); err != nil {
		return lost(err)
	}
	var b [1]byte
	if _, err := io.ReadFull(conn, b[:]); err != nil {
		return lost(err)
	}
	switch b[0] {
	case 'S':
		return nil
	case 'N':
		return fmt.Errorf("%w: the server does not offer TLS", ErrTLS)
	case 'E':
		return fmt.Errorf("%w: the server answered the request for TLS with an error", ErrTLS)
	}
	return fmt.Errorf("%w: not a PostgreSQL answer to the request for TLS: %q", ErrProtocol, b[0])
}

// pgSignIn asks for TLS when cfg says, sends the startup message and authenticates.
func (c *Conn) pgSignIn(ctx context.Context, cfg *tls.Config, l Login, database string, params map[string]string) error {
	if cfg != nil {
		if err := pgRequestTLS(c.raw); err != nil {
			return err
		}
		if err := c.startTLS(ctx, cfg); err != nil {
			return err
		}
	}
	startup, err := pgStartup(l.User, database, params)
	if err != nil {
		return err
	}
	if err := c.pgSend(0, startup); err != nil {
		return err
	}
	return c.pgAuthenticate(l, cfg != nil)
}

// pgStartup is a startup message's body: the protocol's version, then names and values, each ended by
// a NUL, user and database first, then params in the order of their names; the list is ended by a NUL.
func pgStartup(user, database string, params map[string]string) ([]byte, error) {
	if params == nil {
		params = map[string]string{"application_name": "beacon"}
	}
	pairs := [][2]string{{"user", user}}
	if database != "" {
		pairs = append(pairs, [2]string{"database", database})
	}
	names := make([]string, 0, len(params))
	for k := range params {
		if k != "" && k != "user" && k != "database" {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	for _, k := range names {
		pairs = append(pairs, [2]string{k, params[k]})
	}
	b := binary.BigEndian.AppendUint32(nil, pgProtocol)
	for _, kv := range pairs {
		if strings.IndexByte(kv[0], 0) >= 0 || strings.IndexByte(kv[1], 0) >= 0 {
			return nil, fmt.Errorf("%w: the user, the database and startup parameters cannot hold a NUL character", ErrSignIn)
		}
		b = append(append(append(append(b, kv[0]...), 0), kv[1]...), 0)
	}
	return append(b, 0), nil
}

// pgAuthenticate answers the server's requests for authentication until it is ready for a query,
// keeping every ParameterStatus, the BackendKeyData and the transaction status.
func (c *Conn) pgAuthenticate(l Login, overTLS bool) error {
	var sc *scram.Client
	signedIn, proved := false, false
	for {
		typ, body, err := c.pgRecv(maxSignIn)
		if err != nil {
			return err
		}
		switch typ {
		case 'R':
			if len(body) < 4 {
				return fmt.Errorf("%w: a short authentication request", ErrProtocol)
			}
			code, data := binary.BigEndian.Uint32(body), body[4:]
			if code == 3 || code == 5 || code == 10 {
				if l.Password == "" {
					return fmt.Errorf("%w: the server asks for a password, and the login has none", ErrSignIn)
				}
			}
			switch code {
			case 0:
				if sc != nil && !proved {
					return fmt.Errorf("%w: the server let Beacon in without proving it knows the password (SCRAM)", ErrSignIn)
				}
				signedIn = true
			case 3:
				if !overTLS {
					return fmt.Errorf("%w: the server asks for the password in clear text; Beacon sends it only over TLS", ErrSignIn)
				}
				err = c.pgSend('p', append([]byte(l.Password), 0))
			case 5:
				if len(data) < 4 {
					return fmt.Errorf("%w: an MD5 request without a salt", ErrProtocol)
				}
				inner := md5.Sum([]byte(l.Password + l.User))                               //nolint:gosec // G401: PostgreSQL's md5 authentication
				outer := md5.Sum(append([]byte(hex.EncodeToString(inner[:])), data[:4]...)) //nolint:gosec // G401: as above
				err = c.pgSend('p', append([]byte("md5"+hex.EncodeToString(outer[:])), 0))
			case 10:
				if !slices.Contains(strings.Split(string(data), "\x00"), "SCRAM-SHA-256") {
					return fmt.Errorf("%w: the server offers no SASL mechanism Beacon speaks (SCRAM-SHA-256, without channel binding)", ErrSignIn)
				}
				sc = scram.New(sha256.New, "", l.Password) // the user is the startup message's
				first := sc.First()
				msg := append([]byte("SCRAM-SHA-256\x00"), binary.BigEndian.AppendUint32(nil, uint32(len(first)))...)
				err = c.pgSend('p', append(msg, first...))
			case 11:
				if sc == nil {
					return fmt.Errorf("%w: a SASL continuation before SASL began", ErrProtocol)
				}
				var final string
				if final, err = sc.Final(string(data)); err != nil {
					return scramFailure(err)
				}
				err = c.pgSend('p', []byte(final))
			case 12:
				if sc == nil {
					return fmt.Errorf("%w: a SASL outcome before SASL began", ErrProtocol)
				}
				if err := sc.Verify(string(data)); err != nil {
					return scramFailure(err)
				}
				proved = true
			default:
				return fmt.Errorf("%w: authentication method %d is not one Beacon speaks (cleartext over TLS, MD5, SCRAM-SHA-256)", ErrSignIn, code)
			}
			if err != nil {
				return err
			}
		case 'E':
			return pgSignInFailure(body, l.Password)
		case 'S':
			name, rest, ok := cutNUL(body)
			value, _, ok2 := cutNUL(rest)
			if !ok || !ok2 {
				return fmt.Errorf("%w: an unreadable ParameterStatus", ErrProtocol)
			}
			if !c.addParam(string(name), string(value)) {
				return fmt.Errorf("%w: more parameters than a PostgreSQL server has", ErrProtocol)
			}
			if string(name) == "server_version" {
				c.version = string(value)
			}
		case 'K':
			if len(body) < 8 || len(body) > 4+256 {
				return fmt.Errorf("%w: an unreadable BackendKeyData", ErrProtocol)
			}
			c.key = body
		case 'N', 'v': // a notice, and NegotiateProtocolVersion (Beacon asks for nothing to negotiate)
		case 'Z':
			if !signedIn || len(body) != 1 {
				return fmt.Errorf("%w: ready for a query before signing Beacon in", ErrProtocol)
			}
			c.txStatus = body[0]
			return nil
		default:
			return fmt.Errorf("%w: not a PostgreSQL message while signing in: %q", ErrProtocol, typ)
		}
	}
}

// scramFailure is the error for a SCRAM conversation that failed.
func scramFailure(err error) error {
	if errors.Is(err, scram.ErrProtocol) {
		return fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	return fmt.Errorf("%w: %w", ErrSignIn, err)
}

// pgSignInFailure is the error for an ErrorResponse while signing in, with the server's code and
// message: ErrSignIn for a refused authorisation (class 28) and whatever else is not clearly something
// other; ErrUnreachable for a server that cannot take a session (too many connections, starting up or
// shutting down, out of resources); ErrProtocol for a protocol it does not speak.
func pgSignInFailure(body []byte, password string) error {
	e := pgServerError(body)
	kind := ErrSignIn
	switch c := e.Code; {
	case strings.HasPrefix(c, "28"):
	case c == "08P01" || c == "0A000":
		kind = ErrProtocol
	case strings.HasPrefix(c, "08"), strings.HasPrefix(c, "53"), strings.HasPrefix(c, "57"), strings.HasPrefix(c, "58"), strings.HasPrefix(c, "XX"):
		kind = ErrUnreachable
	}
	return fmt.Errorf("%w: %s %s", kind, e.Code, redact(e.Message, password))
}

// pgServerError reads an ErrorResponse's fields: its SQLSTATE, message, detail and hint.
func pgServerError(body []byte) *ServerError {
	var e ServerError
	var detail, hint string
	for len(body) > 1 {
		field := body[0]
		v, rest, ok := cutNUL(body[1:])
		if !ok {
			break
		}
		v = v[:min(len(v), maxError)]
		switch field {
		case 'C':
			e.Code = string(v)
		case 'M':
			e.Message = string(v)
		case 'D':
			detail = string(v)
		case 'H':
			hint = string(v)
		}
		body = rest
	}
	if detail != "" {
		e.Message += "\nDETAIL: " + detail
	}
	if hint != "" {
		e.Message += "\nHINT: " + hint
	}
	return &e
}

// pgQuery runs statement with a simple query and reads the answer to its ReadyForQuery.
func (c *Conn) pgQuery(statement string, lim Limits) (Result, error) {
	if err := c.pgSend('Q', append([]byte(statement), 0)); err != nil {
		return Result{}, err
	}
	var (
		r        Result
		used     int  // bytes of values kept in r
		done     bool // the statement r is about has completed: a message about another begins anew
		copyText bool // COPY TO STDOUT in the text format: its rows are kept
	)
	begin := func() {
		if done {
			r, used, done, copyText = Result{}, 0, false, false
		}
	}
	for {
		typ, body, err := c.pgRecv(maxMessage)
		if err != nil {
			return Result{}, err
		}
		switch typ {
		case 'T':
			begin()
			if r.Columns, err = pgColumns(body); err != nil {
				return Result{}, err
			}
		case 'D':
			values, err := pgRow(body)
			if err != nil {
				return Result{}, err
			}
			r.RowCount++
			r.keep(lim, &used, values)
		case 'C':
			begin()
			tag, _, _ := cutNUL(body)
			r.Tag = string(tag[:min(len(tag), maxError)])
			if n, ok := tagCount(r.Tag); ok {
				r.RowCount = n
			}
			done = true
		case 'I': // an empty query
			begin()
			done = true
		case 'E':
			begin()
			r.Error = pgServerError(body)
		case 'G': // COPY FROM STDIN: the server's error follows
			begin()
			if err := c.pgSend('f', []byte("beacon runs no COPY FROM STDIN here\x00")); err != nil {
				return Result{}, err
			}
		case 'H': // COPY TO STDOUT: its rows follow, as CopyData
			begin()
			if copyText = len(body) > 0 && body[0] == 0; copyText {
				r.Columns = []Column{{Name: "COPY", Type: "text"}}
			}
		case 'd':
			r.RowCount++
			if copyText {
				r.keep(lim, &used, [][]byte{bytes.TrimSuffix(body, []byte("\n"))})
			}
		case 'c', 'N', 'A': // COPY's end, a notice, a notification
		case 'S':
			name, rest, _ := cutNUL(body)
			value, _, _ := cutNUL(rest)
			c.setParam(string(name), string(value))
		case 'Z':
			if len(body) != 1 {
				return Result{}, fmt.Errorf("%w: an unreadable ReadyForQuery", ErrProtocol)
			}
			c.txStatus = body[0]
			return r, nil
		default:
			return Result{}, fmt.Errorf("%w: not an answer to a simple query: %q", ErrProtocol, typ)
		}
	}
}

// setParam keeps a ParameterStatus the server sent after signing in.
func (c *Conn) setParam(name, value string) {
	for i := range c.params {
		if c.params[i][0] == name {
			c.params[i][1] = value[:min(len(value), 1<<10)] // each of them may be said again and again
			return
		}
	}
	_ = c.addParam(name, value)
}

// addParam keeps a ParameterStatus, unless the server has said too many of them, or too long ones.
func (c *Conn) addParam(name, value string) bool {
	size := len(name) + len(value) + 2*valueCost
	for _, p := range c.params {
		size += len(p[0]) + len(p[1]) + 2*valueCost
	}
	if size > maxNames {
		return false
	}
	c.params = append(c.params, [2]string{name, value})
	return true
}

// tagCount is the last number of a command tag (SELECT 3, INSERT 0 5): the rows the statement returned
// or affected.
func tagCount(tag string) (int64, bool) {
	i := strings.LastIndexByte(tag, ' ')
	if i < 0 {
		return 0, false
	}
	n, err := strconv.ParseInt(tag[i+1:], 10, 64)
	return n, err == nil
}

// pgColumns reads a RowDescription: for each column its name, then its table's OID and its number
// there, its type's OID, size and modifier, and its format.
func pgColumns(body []byte) ([]Column, error) {
	bad := fmt.Errorf("%w: an unreadable RowDescription", ErrProtocol)
	if len(body) < 2 {
		return nil, bad
	}
	n := int(binary.BigEndian.Uint16(body))
	if n*19 > len(body) {
		return nil, bad
	}
	cols := make([]Column, 0, n)
	rest := body[2:]
	for range n {
		name, after, ok := cutNUL(rest)
		if !ok || len(after) < 18 {
			return nil, bad
		}
		cols = append(cols, Column{Name: string(name), Type: pgTypeName(binary.BigEndian.Uint32(after[6:]))})
		rest = after[18:]
	}
	return cols, nil
}

// pgRow reads a DataRow's values: nil for NULL.
func pgRow(body []byte) ([][]byte, error) {
	bad := fmt.Errorf("%w: an unreadable DataRow", ErrProtocol)
	if len(body) < 2 {
		return nil, bad
	}
	n := int(binary.BigEndian.Uint16(body))
	if n*4 > len(body) {
		return nil, bad
	}
	values := make([][]byte, n)
	rest := body[2:]
	for i := range n {
		if len(rest) < 4 {
			return nil, bad
		}
		size := int32(binary.BigEndian.Uint32(rest))
		rest = rest[4:]
		switch {
		case size == -1:
			continue
		case size < 0 || int(size) > len(rest):
			return nil, bad
		}
		values[i], rest = rest[:size:size], rest[size:]
		if values[i] == nil {
			values[i] = []byte{}
		}
	}
	return values, nil
}

// pgTypes names the types of PostgreSQL's catalogue by OID: the built-in ones a result commonly has.
var pgTypes = map[uint32]string{
	16: "bool", 17: "bytea", 18: "char", 19: "name", 20: "int8", 21: "int2", 22: "int2vector", 23: "int4",
	24: "regproc", 25: "text", 26: "oid", 27: "tid", 28: "xid", 29: "cid", 114: "json", 142: "xml",
	194: "pg_node_tree", 199: "_json", 600: "point", 601: "lseg", 602: "path", 603: "box", 604: "polygon",
	628: "line", 650: "cidr", 651: "_cidr", 700: "float4", 701: "float8", 705: "unknown", 718: "circle",
	774: "macaddr8", 790: "money", 829: "macaddr", 869: "inet", 1000: "_bool", 1001: "_bytea",
	1005: "_int2", 1007: "_int4", 1009: "_text", 1014: "_bpchar", 1015: "_varchar", 1016: "_int8",
	1021: "_float4", 1022: "_float8", 1028: "_oid", 1041: "_inet", 1042: "bpchar", 1043: "varchar",
	1082: "date", 1083: "time", 1114: "timestamp", 1115: "_timestamp", 1182: "_date", 1183: "_time",
	1184: "timestamptz", 1185: "_timestamptz", 1186: "interval", 1187: "_interval", 1231: "_numeric",
	1266: "timetz", 1560: "bit", 1562: "varbit", 1700: "numeric", 2205: "regclass", 2206: "regtype",
	2249: "record", 2275: "cstring", 2278: "void", 2950: "uuid", 2951: "_uuid", 3220: "pg_lsn",
	3614: "tsvector", 3615: "tsquery", 3734: "regconfig", 3802: "jsonb", 3807: "_jsonb",
	3904: "int4range", 3906: "numrange", 3908: "tsrange", 3910: "tstzrange", 3912: "daterange",
	3926: "int8range", 4072: "jsonpath", 4089: "regnamespace", 4096: "regrole", 5038: "pg_snapshot",
}

func pgTypeName(oid uint32) string {
	if name, ok := pgTypes[oid]; ok {
		return name
	}
	return "oid " + strconv.FormatUint(uint64(oid), 10)
}
