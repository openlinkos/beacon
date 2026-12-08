package sshgate

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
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
			tap.feed(false, buf[:k])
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

// The procedures an RPC calls by number, and which of their parameters is the statement.
const (
	tdsCursorOpen        = 2
	tdsCursorPrepare     = 3
	tdsCursorPrepExec    = 5
	tdsExecuteSQL        = 10
	tdsPrepare           = 11
	tdsPrepExec          = 13
	tdsStatementKeep     = maxStatement * 2 // the bytes of a statement's text (UTF-16) kept
	tdsMaxStatementParam = 4
)

// readTDSRequests reads the client's requests, each a message: a statement, or a unit of its own that
// the server's answer ends.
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
		text, prepared, own := "", false, true
		var err error
		switch m.Type() {
		case tds.TypeBatch:
			if err = skipAllHeaders(t); err == nil {
				text, err = tdsText(m)
			}
		case tds.TypeRPC:
			if err = skipAllHeaders(t); err == nil {
				text, prepared, err = tdsRPC(t)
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
			p.r.statementIn([]byte(text), prepared, true)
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
	if err != nil || n < 4 {
		return err
	}
	return t.Skip(n - 4)
}

// tdsText reads the rest of a message as text (UTF-16), the first tdsStatementKeep bytes of it kept.
func tdsText(m io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(m, tdsStatementKeep))
	if err != nil {
		return "", err
	}
	return tds.FromUCS2(b), nil
}

// tdsRPC reads an RPC: the procedure it calls, and the statement it runs: sp_executesql's, a prepared
// one's (prepared), a cursor's; the procedure's name, as EXEC name, for one called by name; none for the
// rest (sp_execute and sp_unprepare, the cursors' fetches and closes), whose statement was recorded as
// it was prepared. Parameters' values are not read, but for the statement's.
func tdsRPC(t *tds.Tokens) (string, bool, error) {
	n, err := t.U16()
	if err != nil {
		return "", false, err
	}
	if n != 0xffff { // by name
		b, err := t.Bytes(2 * n)
		if err != nil {
			return "", false, err
		}
		return "EXEC " + tds.FromUCS2(b), false, nil
	}
	id, err := t.U16()
	if err != nil {
		return "", false, err
	}
	at, prepared := 0, false
	switch id {
	case tdsExecuteSQL:
		at = 1
	case tdsCursorOpen:
		at = 2
	case tdsPrepare, tdsPrepExec, tdsCursorPrepare:
		at, prepared = 3, true
	case tdsCursorPrepExec:
		at, prepared = 4, true
	default:
		return "", false, nil
	}
	if err := t.Skip(2); err != nil { // the options
		return "", false, err
	}
	for i := 1; i <= at && i <= tdsMaxStatementParam; i++ {
		k, err := t.U8() // the parameter's name
		if err != nil {
			return "", false, err
		}
		if err := t.Skip(2*k + 1); err != nil { // and its status
			return "", false, err
		}
		col, err := t.TypeInfo()
		if err != nil {
			return "", false, err
		}
		if i < at {
			if err := t.SkipValue(col); err != nil {
				return "", false, err
			}
			continue
		}
		v, _, err := t.Text(col, tdsStatementKeep)
		if err != nil || v == nil {
			return "", prepared, err
		}
		return *v, prepared, nil
	}
	return "", false, nil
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
					p.r.completed(int64(count))
				}
				if status&tds.DoneAttn != 0 {
					p.r.failed("beacon: cancelled (the client sent an attention)")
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
