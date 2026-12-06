package sshgate

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/sqlwire"
	"github.com/openlinkos/beacon/internal/store"
)

// One statement on a database Beacon keeps the login of, for run_command with a database (MCP), POST
// /api/v1/databases/{name}/run (REST) and the console's SQL page: Beacon opens a connection of its own
// as the account, runs the statement over the simple protocol, and answers with its columns, its rows
// (as text; null as null), how many rows it returned or affected, and the server's error. The connection
// is a session of its own (dbsession.go): a transaction does not outlive the statement.
//
// The result is kept as the statement's output, on the session's recording and in its transcript, up to
// keptSQLRows rows and maxText bytes, and read back as any command's output (GET
// /api/v1/commands/{seq}/output, get_session with command): it is what Beacon showed whoever ran it, as a
// command's stdout is kept, so that what was seen can be reconstructed later. The answer itself holds at
// most the rows asked for and maxSQLAnswer characters of values, and says how to read the rest.

const (
	defaultSQLRows    = 100
	maxSQLRows        = 1000
	maxSQLAnswer      = maxToolText
	keptSQLRows       = 10000
	maxSQLStatement   = 1 << 20
	defaultSQLTimeout = 60
	maxSQLTimeout     = 600
	maxSQLCell        = 200 // characters of a value the text of a result shows
)

// SQLInput is one statement to run: Account is the database's account (none: the one the caller may
// use), Database the database on the server (none: the database's default), Timeout in seconds (60 by
// default, at most 600) and Rows how many rows the answer holds (100 by default, at most 1000).
type SQLInput struct {
	Statement string `json:"statement"`
	Account   string `json:"account,omitempty"`
	Database  string `json:"database,omitempty"`
	Timeout   int    `json:"timeout,omitempty"`
	Rows      int    `json:"rows,omitempty"`
}

// SQLResult is what a statement came to: its columns and rows (text, nil for null), how many rows it
// returned or affected (RowCount; all of them, whatever the answer holds), its tag, and the server's
// error. Truncated says the answer holds fewer rows than the statement returned; Next how to read them.
// Session is the connection's session, Command the statement's command record, whose output is the
// whole result as text.
type SQLResult struct {
	Database        string               `json:"database"`
	Account         string               `json:"account"`
	Name            string               `json:"database_name,omitempty"`
	Columns         []sqlwire.Column     `json:"columns,omitempty"`
	Rows            [][]*string          `json:"rows,omitempty"`
	RowCount        int64                `json:"row_count"`
	Tag             string               `json:"tag,omitempty"`
	Truncated       bool                 `json:"truncated,omitempty"`
	Error           *sqlwire.ServerError `json:"error,omitempty"`
	TimedOut        bool                 `json:"timed_out,omitempty"`
	Ms              int64                `json:"duration_ms"`
	Session         string               `json:"session"`
	Command         uint64               `json:"command,omitempty"`
	RecordingState  store.EvidenceState  `json:"recording_state,omitempty"`
	TranscriptState store.EvidenceState  `json:"transcript_state,omitempty"`
	Next            string               `json:"next,omitempty"`
	Note            string               `json:"note,omitempty"`
}

// RunSQL runs one statement on database name for who, as the account it may use.
func (g *Gate) RunSQL(ctx context.Context, who Actor, name string, in SQLInput) (SQLResult, error) {
	if g == nil {
		return SQLResult{}, ErrDisabled
	}
	stmt := strings.TrimSpace(in.Statement)
	switch {
	case stmt == "":
		return SQLResult{}, fmt.Errorf("%w: give the statement to run", ErrBadInput)
	case len(stmt) > maxSQLStatement || !utf8.ValidString(stmt) || strings.ContainsRune(stmt, 0):
		return SQLResult{}, fmt.Errorf("%w: the statement is at most 1 MiB of text", ErrBadInput)
	case in.Timeout < 0 || in.Timeout > maxSQLTimeout:
		return SQLResult{}, fmt.Errorf("%w: timeout is 1 to %d seconds", ErrBadInput, maxSQLTimeout)
	case in.Rows < 0 || in.Rows > maxSQLRows:
		return SQLResult{}, fmt.Errorf("%w: rows is 1 to %d", ErrBadInput, maxSQLRows)
	}
	timeout, rows := in.Timeout, in.Rows
	if timeout == 0 {
		timeout = defaultSQLTimeout
	}
	if rows == 0 {
		rows = defaultSQLRows
	}
	d, ok := g.d.Store.Database(name)
	p, known := g.livePrincipal(who)
	if !ok || !known || !p.CoversDatabase(d) && !dbManager(p) && !p.Owner() {
		return SQLResult{}, fmt.Errorf("%w called %q", ErrNoDatabase, name)
	}
	if !p.Has("machines:ssh") {
		return SQLResult{}, fmt.Errorf("%w: using a database requires the machines:ssh scope", ErrForbidden)
	}
	account, _, err := g.dbAccount(who, d, in.Account)
	if err != nil {
		return SQLResult{}, err
	}
	if in.Account != "" && account != in.Account {
		return SQLResult{}, fmt.Errorf("%w: database %s has no account %q", ErrBadInput, d.Name, in.Account)
	}
	d, kept, err := g.dbLogin(d, account)
	if err != nil {
		return SQLResult{}, err
	}
	database := strings.TrimSpace(in.Database)
	if database == "" {
		database = d.Default
	}
	qctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	var mu sync.Mutex
	var conn *sqlwire.Conn
	terminate := func() {
		cancel()
		mu.Lock()
		if conn != nil {
			_ = conn.Close()
		}
		mu.Unlock()
	}
	ds, err := g.openDBSession(who, d, account, short(sqlText(stmt), 200), terminate)
	if err != nil {
		return SQLResult{}, err
	}
	login := sqlwire.Login{User: kept.User, Password: kept.Password}
	kept.Password = ""
	c, err := sqlwire.Connect(qctx, g.dbServer(d, who, ds.id()), login, database, map[string]string{"application_name": "beacon"})
	login.Password = ""
	if err != nil {
		rec := ds.finish("", false)
		err = signInError(d, err)
		return SQLResult{}, fmt.Errorf("%w (session %s)", err, rec.ID)
	}
	mu.Lock()
	conn = c
	mu.Unlock()
	if database == "" && d.Engine == store.DatabasePostgres {
		database = login.User
	}
	ds.signedIn(login.User, database)
	started := g.now()
	res, qerr := c.Query(qctx, stmt, sqlwire.Limits{Rows: keptSQLRows, Bytes: maxText})
	ms := g.since(started)
	terminate() // the connection is the statement's alone
	out := SQLResult{Database: d.Name, Account: account, Name: database, Ms: ms, Session: ds.id()}
	f := dbStatement{text: stmt, at: started, ms: ms, answered: qerr == nil}
	var text string
	switch {
	case qerr != nil && errors.Is(qerr, context.DeadlineExceeded):
		out.TimedOut = true
		f.err = fmt.Sprintf("beacon: the statement did not end within %d s; Beacon closed the connection", timeout)
		text = "-- " + f.err
		out.Note = f.err + ". Whether it took effect is the database's to say: a transaction is rolled back when its connection closes."
	case qerr != nil && ds.stopped() != "":
		f.err = "beacon: the session was ended before the answer came"
		text = "-- " + f.err
		out.Note = f.err
	case qerr != nil:
		f.err = "beacon: the connection failed before the answer came"
		text = "-- " + f.err + ": " + qerr.Error()
		out.Note = text[3:]
	default:
		out.Columns, out.RowCount, out.Tag, out.Error = res.Columns, res.RowCount, res.Tag, res.Error
		if res.Error != nil { // one line, as a record's error is
			f.err = strings.Join(strings.Fields(res.Error.Code+" "+res.Error.Message), " ")
		} else {
			n := res.RowCount
			f.rows = &n
		}
		text = renderResult(res)
	}
	out.Command = ds.statement(f, text)
	rec := ds.finish("", true)
	out.RecordingState, out.TranscriptState = rec.RecordingState, rec.TranscriptState
	if qerr == nil {
		out.Rows, out.Truncated = answerRows(res.Rows, rows)
		out.Truncated = out.Truncated || res.Truncated
		if out.Truncated {
			out.Next = fmt.Sprintf("the answer holds %d of the %d rows; the whole result as text is the statement's output: get_session with command %d, or GET /api/v1/commands/%d/output, in pages",
				len(out.Rows), res.RowCount, out.Command, out.Command)
			if res.Truncated {
				out.Next += fmt.Sprintf(" (Beacon kept the first %d rows of it: narrow the statement, with LIMIT and OFFSET or WHERE, for the rest)", len(res.Rows))
			}
		}
	}
	return out, nil
}

// answerRows is what of rows the answer holds: at most n rows and maxSQLAnswer characters of values,
// each valid UTF-8; true when it holds fewer than there are.
func answerRows(rows [][]*string, n int) ([][]*string, bool) {
	out := [][]*string{}
	used := 0
	for i, row := range rows {
		if i >= n {
			return out, true
		}
		r := make([]*string, len(row))
		for j, v := range row {
			if v == nil {
				continue
			}
			s := strings.ToValidUTF8(*v, string(utf8.RuneError))
			used += len(s)
			r[j] = &s
		}
		if used > maxSQLAnswer && len(out) > 0 {
			return out, true
		}
		out = append(out, r)
	}
	return out, false
}

// cell is a value as the text of a result shows it: NULL for null, control characters as spaces, at
// most maxSQLCell characters.
func cell(v *string) string {
	if v == nil {
		return "NULL"
	}
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(*v, string(utf8.RuneError)))
	if r := []rune(s); len(r) > maxSQLCell {
		s = string(r[:maxSQLCell-1]) + "…"
	}
	return s
}

// renderResult writes a result as text, as psql's aligned output does: the columns' names, a rule, each
// row, then how many rows; a statement without rows says its tag; an error, its code and message. It
// keeps to maxText bytes.
func renderResult(res sqlwire.Result) string {
	if res.Error != nil {
		return "ERROR " + strings.TrimSpace(res.Error.Code+" "+res.Error.Message)
	}
	var b strings.Builder
	if len(res.Columns) > 0 {
		width := make([]int, len(res.Columns))
		for i, c := range res.Columns {
			width[i] = utf8.RuneCountInString(cell(&c.Name))
		}
		cells := make([][]string, len(res.Rows))
		for r, row := range res.Rows {
			cells[r] = make([]string, len(res.Columns))
			for i := range res.Columns {
				var v *string
				if i < len(row) {
					v = row[i]
				}
				cells[r][i] = cell(v)
				width[i] = max(width[i], utf8.RuneCountInString(cells[r][i]))
			}
		}
		line := func(vals []string) {
			for i, v := range vals {
				if i > 0 {
					b.WriteString(" | ")
				}
				b.WriteString(v)
				if i < len(vals)-1 {
					b.WriteString(strings.Repeat(" ", width[i]-utf8.RuneCountInString(v)))
				}
			}
			b.WriteByte('\n')
		}
		names := make([]string, len(res.Columns))
		for i, c := range res.Columns {
			names[i] = cell(&c.Name)
		}
		line(names)
		for i := range width {
			if i > 0 {
				b.WriteString("-+-")
			}
			b.WriteString(strings.Repeat("-", width[i]))
		}
		b.WriteByte('\n')
		for _, row := range cells {
			if b.Len() > maxText-1024 {
				b.WriteString("… [beacon: the text of the result is cut here]\n")
				break
			}
			line(row)
		}
		if res.Truncated {
			fmt.Fprintf(&b, "… [beacon: %d of %d rows kept]\n", len(res.Rows), res.RowCount)
		}
		if res.RowCount == 1 {
			b.WriteString("(1 row)")
		} else {
			b.WriteString("(" + strconv.FormatInt(res.RowCount, 10) + " rows)")
		}
		return b.String()
	}
	if res.Tag != "" {
		return res.Tag
	}
	return fmt.Sprintf("OK, %d rows affected", res.RowCount)
}
