package sshgate

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/sqlwire"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/tds"
)

// SQL Server through a forward (sqlcmd -S 127.0.0.1,11433). Beacon answers the client's PRELOGIN (no
// encryption: the SSH channel is its side's) and reads its LOGIN7: its user names the account, its
// database the database (none: the database's default), its password is passed over. Beacon signs in to
// the server with the login it keeps, its LOGIN7 the client's own otherwise (its TDS version, packet
// size, options and names), so that the server's answer, which Beacon passes to the client as its own,
// fits the client. Then the two connections are relayed as they are, and read: each request the
// client sends (an SQL batch's text; an RPC's statement, sp_executesql's or a prepared one's, or the
// procedure it calls; a transaction manager's request) is a statement, and the server's answer to it
// says its rows (DONE's counts) or its error.

// forwardSQLServer serves a SQL Server client's connection to d.
func (g *Gate) forwardSQLServer(ctx context.Context, client *chanConn, who Actor, d store.Database) {
	login, err := sqlwire.TDSAccept(client)
	if err != nil {
		if login.TDSVersion != 0 { // a LOGIN7 Beacon does not answer: say why
			_ = sqlwire.TDSRefuse(client, 18456, "beacon: "+err.Error())
		}
		return
	}
	account, _, err := g.dbAccount(who, d, login.User)
	if err != nil {
		_ = sqlwire.TDSRefuse(client, 18456, "beacon: "+err.Error())
		return
	}
	database := login.Database
	if database == "" {
		database = d.Default
	}
	g.forwardSignIn(ctx, client, who, d, account, database, func(server sqlwire.Server, l sqlwire.Login) (*sqlwire.Conn, error) {
		sctx, cancel := context.WithTimeout(ctx, dbHandshakeWait)
		defer cancel()
		return sqlwire.ConnectAs(sctx, server, l, database, login)
	}, func(err error) {
		_ = sqlwire.TDSRefuse(client, 18456, "beacon: "+err.Error())
	}, func(c *sqlwire.Conn) error {
		return sqlwire.TDSWelcome(client, c)
	}, func(l sqlwire.Login, c *sqlwire.Conn) dbProtocol {
		name := c.Database()
		if name == "" {
			name = database
		}
		return newPullProtocol(l.User, name, readTDSRequests, readTDSReplies)
	}, func(sqlwire.Login) dbRelay {
		return dbRelay{pump: func(tap *dbTap, server io.Writer) int64 { return copyTDSPackets(server, client, tap) }}
	})
}

// copyTDSPackets relays a client's TDS packets to the server, each whole in a write of its own, so that
// over TLS each is a record of its own, as SQL Server's own clients send them and as SQL Server reads
// them (tds.Handshake); the tap is handed each packet before it goes on. Bytes that are not TDS go on as
// they come, for the reader to stop at. It returns the bytes it relayed.
func copyTDSPackets(dst io.Writer, src io.Reader, tap *dbTap) int64 {
	br := bufio.NewReaderSize(src, 64<<10)
	buf := make([]byte, 1<<16)
	var total int64
	for {
		n := 8
		if h, err := br.Peek(8); err == nil {
			n = max(8, int(binary.BigEndian.Uint16(h[2:])))
		}
		k, err := io.ReadFull(br, buf[:n])
		if k > 0 {
			if !tap.feed(false, buf[:k]) {
				return total
			}
			w, werr := dst.Write(buf[:k])
			total += int64(w)
			if werr != nil {
				return total
			}
		}
		if err != nil {
			return total
		}
	}
}

// tdsStatementKeep is how many bytes of a statement's text (UTF-16) are read; the rest are counted.
const tdsStatementKeep = maxHeldStatement * 2

// tdsProcedure is one of the procedures of SQL Server's own that prepare and run statements and cursors:
// which of its parameters is the statement (0: it has none), and whether it prepares it.
type tdsProcedure struct {
	name     string
	at       int
	prepared bool
}

// tdsProcedures are those an RPC calls by number, from 1 on; a client may call them by name too.
var tdsProcedures = []tdsProcedure{{name: "sp_cursor"}, {"sp_cursoropen", 2, false}, {"sp_cursorprepare", 3, true}, {name: "sp_cursorexecute"},
	{"sp_cursorprepexec", 4, true}, {name: "sp_cursorunprepare"}, {name: "sp_cursorfetch"}, {name: "sp_cursoroption"}, {name: "sp_cursorclose"},
	{"sp_executesql", 1, false}, {"sp_prepare", 3, true}, {name: "sp_execute"}, {"sp_prepexec", 3, true}, {"sp_prepexecrpc", 2, true},
	{name: "sp_unprepare"}}

// tdsQuiet are those that carry nothing: they run, read or drop what was recorded as it was prepared or
// opened. (sp_cursor, which changes a cursor's rows, is none.)
var tdsQuiet = []string{"sp_cursorexecute", "sp_cursorunprepare", "sp_cursorfetch", "sp_cursoroption", "sp_cursorclose", "sp_execute", "sp_unprepare"}

// readTDSRequests reads the client's requests, each a message: a statement, or several (an RPC message
// may hold many calls), or a unit of its own that the server's answer ends.
func readTDSRequests(p *pullProtocol, in io.Reader) error {
	br := bufio.NewReaderSize(in, 64<<10)
	for {
		if _, err := br.Peek(1); err != nil {
			return err
		}
		m := tds.NewMessage(br, 0, 0)
		if err := m.Start(); err != nil {
			return err
		}
		t := tds.NewTokens(m)
		text, size, own := "", 0, true
		var err error
		switch m.Type() {
		case tds.TypeBatch:
			if err = skipAllHeaders(t); err == nil {
				text, size, err = tdsText(m)
			}
		case tds.TypeRPC:
			own = false
			if err = skipAllHeaders(t); err == nil {
				err = tdsRPCs(&p.r, t)
			}
		case tds.TypeTransaction:
			if err = skipAllHeaders(t); err == nil {
				text, err = tdsTransaction(t)
			}
		case tds.TypeAttention: // the answer being read ends early, saying so: no answer of its own
			own = false
		case tds.TypeBulk: // the rows of an INSERT BULK, recorded as that statement: not again
		default:
			return errUnknownTDS
		}
		if err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, m); err != nil {
			return err
		}
		if own {
			p.r.statementOf([]byte(text), size, false, true)
		}
	}
}

// errUnknownTDS is a message of a type a client does not send once signed in.
var errUnknownTDS = tdsError("a TDS message of a type a client does not send once signed in")

type tdsError string

func (e tdsError) Error() string { return string(e) }

// skipAllHeaders passes over a request's ALL_HEADERS: their length, which counts itself, and them.
func skipAllHeaders(t *tds.Tokens) error {
	n, err := t.Length()
	if err != nil {
		return err
	}
	if n < 4 {
		return tdsError("a request's headers of " + strconv.Itoa(n) + " bytes")
	}
	return t.Skip(n - 4)
}

// tdsText reads the rest of a message as text (UTF-16), the first tdsStatementKeep bytes of it kept, and
// its size when that is not all.
func tdsText(m io.Reader) (string, int, error) {
	b, err := io.ReadAll(io.LimitReader(m, tdsStatementKeep))
	if err != nil {
		return "", 0, err
	}
	rest, err := io.Copy(io.Discard, m)
	text := tds.FromUCS2(b)
	return text, tdsSize(text, int(rest)), err
}

// tdsSize is a statement's size when text is not all of it: rest bytes of UTF-16 follow, each two counted
// as a byte, as they are but beyond ASCII.
func tdsSize(text string, rest int) int {
	if rest == 0 {
		return 0
	}
	return len(text) + rest/2
}

// tdsRPCs reads an RPC message's calls, each a statement of the one unit its answer ends: the statement it
// runs (sp_executesql's, a prepared one's, a cursor's), or the procedure it calls, as EXEC name. One that
// runs a statement recorded as it was prepared has none.
func tdsRPCs(r *dbReading, t *tds.Tokens) error {
	some := false
	for {
		text, size, prepared, more, err := tdsRPC(t)
		if err != nil {
			return err
		}
		some = some || text != ""
		r.part(text, size, prepared)
		if !more {
			break
		}
	}
	if !some && r.open != nil && !r.open.told {
		for range r.open.statements {
			r.held -= dbHeldEach
		}
		r.open = nil
	}
	r.sync()
	return nil
}

// tdsRPC reads one call: its procedure, its parameters, of which only a statement is kept, and whether
// another call follows it in the message.
func tdsRPC(t *tds.Tokens) (text string, size int, prepared, more bool, err error) {
	fail := func(err error) (string, int, bool, bool, error) { return "", 0, false, false, err }
	n, err := t.U16()
	if err != nil {
		return fail(err)
	}
	var proc tdsProcedure
	if n != 0xffff { // by name
		if n > 1046 { // SQL Server's longest: four names of 128, their brackets and dots
			return fail(tdsError("a procedure's name of " + strconv.Itoa(n) + " characters"))
		}
		b, err := t.Bytes(2 * n)
		if err != nil {
			return fail(err)
		}
		proc.name = tds.FromUCS2(b)
		text = "EXEC " + proc.name
		for _, known := range tdsProcedures {
			if strings.EqualFold(procedureName(proc.name), known.name) {
				proc = known
			}
		}
	} else {
		id, err := t.U16()
		if err != nil {
			return fail(err)
		}
		text = "EXEC -- the procedure numbered " + strconv.Itoa(id)
		if id >= 1 && id <= len(tdsProcedures) {
			proc = tdsProcedures[id-1]
			text = "EXEC " + proc.name
			if slices.Contains(tdsQuiet, proc.name) {
				text = ""
			}
		}
	}
	if err := t.Skip(2); err != nil { // the options
		return fail(err)
	}
	var statement []string
	for i := 1; ; i++ {
		k, err := t.Kind() // the length of a parameter's name, or what separates two calls
		if err != nil {
			return fail(err)
		}
		if k < 0 || k == 0xff || k == 0xfe {
			more = k > 0
			break
		}
		name, err := t.Bytes(2 * k)
		if err != nil {
			return fail(err)
		}
		status, err := t.U8()
		if err != nil {
			return fail(err)
		}
		if status&0x08 != 0 {
			return fail(tdsError("a parameter encrypted by the client, which it did not ask for"))
		}
		isStatement := proc.at > 0 && (i == proc.at || slices.Contains(tdsStatementNames, strings.ToLower(tds.FromUCS2(name))))
		v, rest, err := tdsParameter(t, isStatement)
		if err != nil {
			return fail(err)
		}
		if isStatement && v != "" {
			statement = append(statement, v)
			size += rest
		}
	}
	if len(statement) > 0 {
		text = strings.Join(statement, "\n")
		return text, tdsSize(text, size), proc.prepared, more, nil
	}
	return text, 0, false, more, nil
}

// tdsStatementNames are the names a statement's parameter has, wherever it stands.
var tdsStatementNames = []string{"@stmt", "@statement"}

// procedureName is a procedure's name without its database, its schema, its quotes and its number
// (master.[sys].sp_executesql;1).
func procedureName(name string) string {
	name, _, _ = strings.Cut(name, ";")
	name = name[strings.LastIndexByte(name, '.')+1:]
	return strings.Trim(name, "[]\" \t\r\n")
}

// tdsParameter reads a parameter's type and its value: as text when it is wanted, with the bytes of it that
// were passed over.
func tdsParameter(t *tds.Tokens, wanted bool) (text string, rest int, err error) {
	typ, err := t.U8()
	if err != nil {
		return "", 0, err
	}
	switch typ {
	case 0xf3:
		return "", 0, skipTVP(t)
	case 0xf0: // a CLR type, named here without its length and its assembly
		for range 3 {
			if err := skipName(t); err != nil {
				return "", 0, err
			}
		}
		return "", 0, t.SkipValue(tds.Column{Type: 0xf0, PLP: true})
	}
	col, err := t.TypeInfoOf(byte(typ))
	if err != nil {
		return "", 0, err
	}
	long := typ == 0x22 || typ == 0x23 || typ == 0x63 // image, text and ntext: four bytes of length here
	chars := long || typ == 0xa7 || typ == 0xaf || typ == 0xe7 || typ == 0xef
	if !chars || !wanted && !long {
		if !wanted {
			return "", 0, t.SkipValue(col)
		}
		v, _, err := t.Text(col, tdsStatementKeep)
		if err != nil || v == nil {
			return "", 0, err
		}
		return *v, 0, nil
	}
	var kept []byte
	piece := func(n int) error {
		k := 0
		if wanted {
			k = min(n, tdsStatementKeep-len(kept))
		}
		b, err := t.Bytes(k)
		if err != nil {
			return err
		}
		kept, rest = append(kept, b...), rest+n-k
		return t.Skip(n - k)
	}
	switch {
	case long:
		b, err := t.Bytes(4)
		if err != nil {
			return "", 0, err
		}
		n := binary.LittleEndian.Uint32(b)
		if n == math.MaxUint32 { // NULL
			return "", 0, nil
		}
		if n > math.MaxInt32 {
			return "", 0, tdsError("a parameter of over 2 GiB")
		}
		err = piece(int(n))
		if err != nil {
			return "", 0, err
		}
	case col.PLP:
		b, err := t.Bytes(8)
		if err != nil || binary.LittleEndian.Uint64(b) == math.MaxUint64 {
			return "", 0, err
		}
		for {
			n, err := t.Length()
			if err != nil {
				return "", 0, err
			}
			if n == 0 {
				break
			}
			if err := piece(n); err != nil {
				return "", 0, err
			}
		}
	default:
		n, err := t.U16()
		if err != nil || n == 0xffff {
			return "", 0, err
		}
		if err := piece(n); err != nil {
			return "", 0, err
		}
	}
	if typ == 0xe7 || typ == 0xef || typ == 0x63 {
		return tds.FromUCS2(kept), rest, nil
	}
	return string(kept), 2 * rest, nil
}

// skipName passes over a name whose length, in characters, is a byte.
func skipName(t *tds.Tokens) error {
	n, err := t.U8()
	if err != nil {
		return err
	}
	return t.Skip(2 * n)
}

// skipTVP passes over a table given as a parameter, after its type's byte: the names of its type, its
// columns, how they are ordered, and its rows.
func skipTVP(t *tds.Tokens) error {
	for range 3 {
		if err := skipName(t); err != nil {
			return err
		}
	}
	n, err := t.U16()
	if err != nil {
		return err
	}
	var cols []tds.Column
	if n != 0xffff {
		if n > 1024 { // the most columns a table type has
			return tdsError("a table of " + strconv.Itoa(n) + " columns")
		}
		for range n {
			head, err := t.Bytes(6) // the user type and the flags
			if err != nil {
				return err
			}
			typ, err := t.U8()
			if err != nil {
				return err
			}
			col := tds.Column{Type: byte(typ), PLP: true}
			if typ == 0xf0 {
				for range 3 {
					if err := skipName(t); err != nil {
						return err
					}
				}
			} else if col, err = t.TypeInfoOf(byte(typ)); err != nil {
				return err
			}
			if err := skipName(t); err != nil {
				return err
			}
			if binary.LittleEndian.Uint16(head[4:])&0x200 == 0 { // one that takes its default has no values
				cols = append(cols, col)
			}
		}
	}
	for {
		token, err := t.U8()
		if err != nil {
			return err
		}
		switch token {
		case 0x00: // the end of the columns
		case 0x10, 0x11: // which columns are ordered or unique, and in which order they come
			k, err := t.U16()
			if err != nil {
				return err
			}
			if err := t.Skip(k * (3 - (token - 0x10))); err != nil {
				return err
			}
			continue
		default:
			return tdsError("a table parameter's token " + strconv.Itoa(token) + " not known")
		}
		break
	}
	for {
		token, err := t.U8()
		if err != nil || token == 0x00 {
			return err
		}
		if token != 0x01 {
			return tdsError("a table parameter's row " + strconv.Itoa(token) + " not known")
		}
		for _, col := range cols {
			if err := t.SkipValue(col); err != nil {
				return err
			}
		}
	}
}

// tdsTransaction reads a transaction manager's request as the statement it stands for.
func tdsTransaction(t *tds.Tokens) (string, error) {
	typ, err := t.U16()
	if err != nil {
		return "", err
	}
	switch typ {
	case 5:
		return "BEGIN TRANSACTION -- a transaction manager's request", nil
	case 7:
		return "COMMIT TRANSACTION -- a transaction manager's request", nil
	case 8:
		return "ROLLBACK TRANSACTION -- a transaction manager's request", nil
	case 9:
		return "SAVE TRANSACTION -- a transaction manager's request", nil
	}
	return "-- a transaction manager's request of type " + strconv.Itoa(typ), nil
}

// readTDSReplies reads the server's answers, each a message: its rows (DONE's counts), its first error
// of a severity above 10, a cancel acknowledged; a change of database moves the statements after.
func readTDSReplies(p *pullProtocol, in io.Reader) error {
	br := bufio.NewReaderSize(in, 64<<10)
	for {
		if _, err := br.Peek(1); err != nil {
			return err
		}
		t := tds.NewTokens(tds.NewMessage(br, tds.TypeReply, 0))
		var cols []tds.Column
		rows := int64(-1) // of the statement or the call being answered, whose statements each say theirs
		for {
			kind, err := t.Kind()
			if err != nil {
				return err
			}
			if kind < 0 {
				break
			}
			if skipped, err := t.SkipToken(kind); skipped {
				if err != nil {
					return err
				}
				continue
			}
			switch kind {
			case tds.TokenColMetadata:
				got, err := t.Columns()
				if err != nil {
					return err
				}
				if got != nil {
					cols = got
				}
			case tds.TokenRow, tds.TokenNBCRow:
				if err := t.Row(cols, kind == tds.TokenNBCRow, func(i int, null bool) error {
					if null {
						return nil
					}
					return t.SkipValue(cols[i])
				}); err != nil {
					return err
				}
			case tds.TokenDone, tds.TokenDoneProc, tds.TokenDoneInProc:
				status, count, err := t.Done()
				if err != nil {
					return err
				}
				if status&tds.DoneCount != 0 {
					rows = max(rows, 0) + int64(count)
				}
				if status&tds.DoneAttn != 0 {
					p.r.failed("beacon: cancelled (the client sent an attention)")
				}
				if kind != tds.TokenDoneInProc {
					p.r.completed(rows)
					rows = -1
				}
			case tds.TokenError, tds.TokenInfo:
				e, err := t.Message()
				if err != nil {
					return err
				}
				if kind == tds.TokenError && e.Class > 10 {
					p.r.failed(dbName(strconv.Itoa(int(e.Number))) + " " + cutMessage(e.Message))
				}
			case tds.TokenEnvChange:
				typ, v, err := t.EnvChange()
				if err != nil {
					return err
				}
				if typ == 1 {
					p.r.database = v
				}
			case tds.TokenReturnValue:
				if err := t.ReturnValue(); err != nil {
					return err
				}
			case tds.TokenLoginAck:
				if err := t.SkipLong(false); err != nil {
					return err
				}
			default:
				return tdsError("a TDS token " + strconv.Itoa(kind) + " not known")
			}
		}
		if rows >= 0 {
			p.r.completed(rows)
		}
		p.r.ended()
	}
}

// cutMessage is a server's message on one line, then cut at 500 characters: every engine's (PostgreSQL's,
// MySQL's, SQL Server's, MongoDB's).
func cutMessage(msg string) string {
	msg = strings.Join(strings.Fields(strings.ToValidUTF8(msg, "?")), " ")
	if r := []rune(msg); len(r) > 500 {
		msg = string(r[:500]) + "…"
	}
	return msg
}
