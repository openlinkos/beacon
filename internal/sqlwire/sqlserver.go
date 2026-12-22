package sqlwire

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"

	"github.com/openlinkos/beacon/internal/tds"
)

// Microsoft SQL Server, as its own clients speak it (package tds): PRELOGIN, in which Beacon asks for
// encryption when the database's TLS is require or verify (and says it has it but off otherwise), and
// does what the server answers: everything inside TLS, LOGIN7 alone inside TLS, or nothing; then LOGIN7
// with SQL Server authentication, the kept login's user and password. TDS 7 carries TLS 1.2 at most.
// When the database's TLS is off and the server encrypts all the same (it requires it, or encrypts
// LOGIN7 alone), its certificate is not checked: a server without one of its own presents the one it
// makes when it starts, and SQL Server's own clients check it no more than that. A statement is a SQL
// batch; its answer's last result set is the result (as for the other engines), its row count DONE's.

// tdsSignIn speaks PRELOGIN to a SQL Server, encrypts as it settles, and signs in with login (LOGIN7
// for l, into database, or a client's mirrored, with l's user and password).
func (c *Conn) tdsSignIn(ctx context.Context, s Server, cfg *tls.Config, l Login, database string, mirror *tds.Login7) error {
	c.tds = &tds.Conn{W: c.conn, R: c.rd, Size: tds.PacketSize, Limit: maxSignIn}
	ask := byte(tds.EncryptOff)
	if cfg != nil {
		ask = tds.EncryptOn
	}
	if err := c.tds.Send(tds.TypePrelogin, tds.PreloginBody(ask)); err != nil {
		return lost(err)
	}
	answer, err := c.tds.Read(tds.TypeReply)
	if err != nil {
		return tdsReadError(err)
	}
	enc, err := tds.PreloginEncryption(answer)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	mode, err := tds.Settle(ask, enc)
	switch {
	case errors.Is(err, tds.ErrEncryption):
		return fmt.Errorf("%w: %w", ErrTLS, err)
	case err != nil:
		return fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	var tc *tls.Conn
	if mode != tds.Plain {
		tcfg := cfg
		if tcfg == nil { // the server encrypts though the database's TLS is off: its certificate is not checked
			tcfg = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true} //nolint:gosec // G402: as SQL Server's own clients do when encryption is not asked for
		}
		if tc, err = tds.Handshake(ctx, c.raw, c.rd, true, tcfg); err != nil {
			if errors.Is(err, tds.ErrProtocol) {
				return fmt.Errorf("%w: %w", ErrProtocol, err)
			}
			return fmt.Errorf("%w: %w", ErrTLS, err)
		}
		c.tds.W, c.tds.R = tc, tc
	}
	login := tds.Login("beacon", l.User, l.Password, database, s.serverName())
	if mirror != nil {
		m := *mirror
		m.User, m.Password, m.Database, m.Server = l.User, l.Password, database, s.serverName()
		login = m.Bytes()
	}
	err = c.tds.Send(tds.TypeLogin7, login)
	clear(login)
	if err != nil {
		return lost(err)
	}
	switch mode {
	case tds.LoginOnly: // back to plain TDS once LOGIN7 is sent
		c.tds.W, c.tds.R = c.raw, c.rd
	case tds.Full:
		c.conn, c.rd = tc, bufio.NewReader(tc)
		c.tds.W, c.tds.R = tc, c.rd
	}
	reply, err := c.tds.Read(tds.TypeReply)
	if err != nil {
		return tdsReadError(err)
	}
	signedIn, failure, err := c.tdsLoginReply(reply)
	switch {
	case err != nil:
		return fmt.Errorf("%w: %w", ErrProtocol, err)
	case failure != nil:
		return fmt.Errorf("%w: %s", ErrSignIn, redact(failure.text(), l.Password))
	case !signedIn:
		return fmt.Errorf("%w: the server answered LOGIN7 without signing Beacon in", ErrProtocol)
	}
	c.tds.Limit = 0
	c.loginReply = reply
	return nil
}

// serverName is the name of the server for LOGIN7: the TLS server name, or the address's host.
func (s Server) serverName() string {
	if s.ServerName != "" {
		return s.ServerName
	}
	host, _, err := net.SplitHostPort(s.Address)
	if err != nil {
		return s.Address
	}
	return host
}

// tdsReadError is a failure to read a message: the connection's, or the protocol's.
func tdsReadError(err error) error {
	if errors.Is(err, tds.ErrProtocol) {
		return fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	return lost(err)
}

// tdsLoginReply reads the answer to LOGIN7: whether it signed Beacon in (LOGINACK, and no error), the
// server's first error, its version, the packet size and the database it settled on.
func (c *Conn) tdsLoginReply(reply []byte) (bool, *ServerError, error) {
	t := tds.TokensOf(reply)
	acked := false
	var failure *ServerError
	for {
		kind, err := t.Kind()
		switch {
		case err != nil:
			return false, nil, err
		case kind < 0:
			return acked && failure == nil, failure, nil
		}
		if skipped, err := t.SkipToken(kind); skipped {
			if err != nil {
				return false, nil, err
			}
			continue
		}
		switch kind {
		case tds.TokenLoginAck:
			if c.version, err = t.LoginAck(); err != nil {
				return false, nil, err
			}
			acked = true
		case tds.TokenError, tds.TokenInfo:
			m, err := t.Message()
			if err != nil {
				return false, nil, err
			}
			if kind == tds.TokenError && failure == nil {
				failure = tdsServerError(m)
			}
		case tds.TokenEnvChange:
			typ, v, err := t.EnvChange()
			if err != nil {
				return false, nil, err
			}
			c.tdsEnv(typ, v)
		case tds.TokenDone, tds.TokenDoneProc, tds.TokenDoneInProc:
			if _, _, err := t.Done(); err != nil {
				return false, nil, err
			}
		default:
			return false, nil, fmt.Errorf("a TDS token 0x%02x in the answer to LOGIN7", kind)
		}
	}
}

// tdsEnv takes what an ENVCHANGE says that Beacon needs: the database, the packet size.
func (c *Conn) tdsEnv(typ byte, v string) {
	switch typ {
	case 1:
		c.db = v
	case 4:
		if size, err := strconv.Atoi(v); err == nil && size >= 512 && size <= 32767 {
			c.tds.Size = size
		}
	}
}

// tdsServerError is an ERROR token as a ServerError: its number as the code, its state, its message.
func tdsServerError(m tds.ServerError) *ServerError {
	return &ServerError{Code: strconv.Itoa(int(m.Number)), State: strconv.Itoa(int(m.State)), Message: m.Message}
}

// tdsQuery runs statement as one SQL batch and reads its answer: the last result set's columns and rows
// (as text: numbers, dates as SQL Server writes them, binary data as 0x…), the last row count, and the
// first error of a severity above 10.
func (c *Conn) tdsQuery(statement string, lim Limits) (Result, error) {
	if err := c.tds.Send(tds.TypeBatch, tds.BatchBody(statement)); err != nil {
		return Result{}, lost(err)
	}
	t := tds.NewTokens(c.tds.Message(tds.TypeReply))
	var r Result
	var cols []tds.Column
	used := 0
	for {
		kind, err := t.Kind()
		if err != nil {
			return Result{}, tdsReadError(err)
		}
		if kind < 0 {
			return r, nil
		}
		if skipped, err := t.SkipToken(kind); skipped {
			if err != nil {
				return Result{}, tdsReadError(err)
			}
			continue
		}
		switch kind {
		case tds.TokenColMetadata:
			got, err := t.Columns()
			if err != nil {
				return Result{}, tdsReadError(err)
			}
			if got == nil { // the columns of the result set before, again
				continue
			}
			cols = got
			r.Columns, r.Rows, r.Truncated, used = make([]Column, len(cols)), nil, false, 0
			for i, col := range cols {
				r.Columns[i] = Column{Name: col.Name, Type: tdsTypeName(col)}
			}
		case tds.TokenRow, tds.TokenNBCRow:
			if cols == nil {
				return Result{}, fmt.Errorf("%w: a row without its columns", ErrProtocol)
			}
			used += valueCost * (1 + len(cols)) // as Result.keep counts them
			keep := !r.Truncated && len(r.Rows) < lim.Rows && used < lim.Bytes
			row := make([]*string, len(cols))
			err := t.Row(cols, kind == tds.TokenNBCRow, func(i int, null bool) error {
				switch {
				case null:
					return nil
				case !keep:
					return t.SkipValue(cols[i])
				}
				v, _, err := t.Text(cols[i], max(1, lim.Bytes-used))
				if v != nil {
					used += len(*v)
				}
				row[i] = v
				return err
			})
			if err != nil {
				return Result{}, tdsReadError(err)
			}
			if keep && used <= lim.Bytes {
				r.Rows = append(r.Rows, row)
			} else {
				r.Truncated = true
			}
		case tds.TokenDone, tds.TokenDoneProc, tds.TokenDoneInProc:
			status, count, err := t.Done()
			if err != nil {
				return Result{}, tdsReadError(err)
			}
			if status&tds.DoneCount != 0 {
				r.RowCount = int64(count)
			}
		case tds.TokenError, tds.TokenInfo:
			m, err := t.Message()
			if err != nil {
				return Result{}, tdsReadError(err)
			}
			if kind == tds.TokenError && m.Class > 10 && r.Error == nil {
				r.Error = tdsServerError(m)
			}
		case tds.TokenEnvChange:
			typ, v, err := t.EnvChange()
			if err != nil {
				return Result{}, tdsReadError(err)
			}
			c.tdsEnv(typ, v)
		case tds.TokenReturnValue:
			if err := t.ReturnValue(); err != nil {
				return Result{}, tdsReadError(err)
			}
		default:
			return Result{}, fmt.Errorf("%w: a TDS token 0x%02x Beacon does not know", ErrProtocol, kind)
		}
	}
}

// tdsTypeName names a column's type, by its length for the types whose length says which they are.
func tdsTypeName(col tds.Column) string {
	switch {
	case col.Type == 0x26 && col.Size == 1:
		return "tinyint"
	case col.Type == 0x26 && col.Size == 2:
		return "smallint"
	case col.Type == 0x26 && col.Size == 8:
		return "bigint"
	case col.Type == 0x6d && col.Size == 4:
		return "real"
	case col.Type == 0x6e && col.Size == 4:
		return "smallmoney"
	case col.Type == 0x6f && col.Size == 4:
		return "smalldatetime"
	}
	return tds.TypeName(col.Type)
}
