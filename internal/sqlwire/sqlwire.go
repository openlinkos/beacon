// Package sqlwire speaks the wire protocols of PostgreSQL, MySQL (MariaDB's too), Microsoft SQL Server,
// MongoDB and Redis for Beacon's custody of databases. Beacon keeps a database login sealed and signs in to the database server for
// the people and agents it lets in, so that none of them holds the password: Connect signs in with the
// kept login, and Query runs one statement (a SQL statement or batch, a MongoDB command document, a
// Redis command line) and returns its result as structured data, for the API and MCP. The server's side
// (PGAccept and PGWelcome, MyPending's Greet and MyWelcome, TDSAccept and TDSWelcome, and MongoDB's and
// Redis's answers) answers a person's own client (psql, mysql, sqlcmd, mongosh, redis-cli) without
// asking for a password, after Beacon has signed in to the server for it; the caller then relays the
// bytes between the two connections. Nothing here reads, filters or
// refuses a statement: the caller records what is run.
//
// Every read is bounded, so that neither a server nor a client can make Beacon hold more than a
// bounded amount of memory, and the password is never in an error: not in Beacon's own, and not in a
// server's message repeated in one.
package sqlwire

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/mongowire"
	"github.com/openlinkos/beacon/internal/mysqlwire"
	"github.com/openlinkos/beacon/internal/tds"
)

// The database engines Beacon speaks to.
const (
	Postgres  = "postgres"
	MySQL     = "mysql"
	SQLServer = "sqlserver"
	MongoDB   = "mongodb"
	Redis     = "redis"
)

// How Beacon speaks TLS to a database server.
const (
	TLSOff     = "off"
	TLSRequire = "require" // encrypted; the certificate is not checked, so it guards against listeners only
	TLSVerify  = "verify"  // encrypted, the certificate checked against CA (none: the system's roots) for ServerName (none: Address's host)
)

// Server is where and how Beacon reaches a database server.
type Server struct {
	Engine     string // Postgres, MySQL, SQLServer, MongoDB or Redis
	Address    string // host:port, for TLS's server name when ServerName is empty, and for messages
	TLS        string // TLSOff, TLSRequire or TLSVerify ("" is off)
	CA         string // a PEM bundle, for TLSVerify
	ServerName string
	AuthSource string // MongoDB's: the database its users are defined in (none: admin)
	// Dial opens the TCP connection (directly, or through an SSH channel); required. A context's end
	// reaches the connection through its deadlines, which it should honour.
	Dial func(ctx context.Context) (net.Conn, error)
}

// Login is a database account's user and password, as Beacon keeps them.
type Login struct{ User, Password string }

// The kinds of failure. Every error from this package wraps one of them, with details; never the
// password.
var (
	ErrUnreachable = errors.New("the database server cannot be reached")
	ErrTLS         = errors.New("TLS to the database server failed")
	ErrSignIn      = errors.New("the database server refused the login")
	ErrProtocol    = errors.New("the database server does not speak its protocol as expected")
	ErrClient      = errors.New("the client does not speak the protocol as expected")
)

// Bounds on what is read.
const (
	maxMessage = 64 << 20 // a PostgreSQL message or a MySQL packet (joined from its parts), in a result
	maxSignIn  = 1 << 20  // a message or packet while signing in, or a client's answer to a greeting
	maxStartup = 10000    // a PostgreSQL startup packet: the server's own limit
	maxColumns = 1 << 16  // the columns of a result
	maxNames   = 1 << 20  // the bytes of a result's columns' names, and of the parameters a server says of itself
	maxError   = 64 << 10 // the bytes kept of each part of a server's error
	// valueCost is what a value takes in a Result beside its own bytes: its pointer and its string.
	valueCost = 24
)

// Conn is Beacon's connection to a database server, signed in. It is not safe for concurrent use.
type Conn struct {
	engine  string
	raw     net.Conn // the TCP connection
	conn    net.Conn // what is spoken over: raw, or TLS over it
	rd      *bufio.Reader
	version string
	broken  bool // a failure left the connection out of step: Query refuses
	relay   bool // signed in for a client (MyPending.SignIn): relayed, never queried
	handed  bool // handed over by Raw: neither queried nor said goodbye on

	// PostgreSQL's
	params   [][2]string // every ParameterStatus the server sent while signing in, in order
	key      []byte      // BackendKeyData's body
	txStatus byte        // ReadyForQuery's transaction status

	// MySQL's
	seq    byte   // the next packet's sequence number
	caps   uint32 // the capabilities Beacon and the server agreed on
	status uint16 // the status flags of the server's OK when Beacon signed in

	db string // MongoDB's: the database commands run on; SQL Server's: the database now

	// SQL Server's
	tds        *tds.Conn
	loginReply []byte // the server's answer to LOGIN7, for a client signed in on the connection

	mongo     *mongowire.Conn // MongoDB's
	helloSeen bool            // a client's hello went on the connection first
}

// Database is, for SQL Server, the database the server settled on; for MongoDB, the one commands run on.
func (c *Conn) Database() string { return c.db }

func newConn(engine string, raw net.Conn) *Conn {
	return &Conn{engine: engine, raw: raw, conn: raw, rd: bufio.NewReader(raw), txStatus: 'I'}
}

// Engine is Postgres, MySQL, SQLServer, MongoDB or Redis.
func (c *Conn) Engine() string { return c.engine }

// ServerVersion is PostgreSQL's server_version parameter, the version in MySQL's greeting, SQL Server's
// in its LOGINACK; for MongoDB and Redis, which say theirs only when asked, it asks (buildInfo, INFO
// server), once.
func (c *Conn) ServerVersion() string {
	switch {
	case c.broken || c.relay || c.handed:
	case c.engine == MongoDB && !strings.HasPrefix(c.version, "MongoDB "):
		c.version = c.mongoVersion()
	case c.engine == Redis && c.version == "":
		c.version = c.redisVersion()
	}
	return c.version
}

// Caps is, for MySQL, the capability flags (mysqlwire's) Beacon and the server agreed on when Beacon
// signed in (what Beacon asked for, and the server offered); 0 for PostgreSQL.
func (c *Conn) Caps() uint32 { return c.caps }

// Close says goodbye (Terminate, COM_QUIT, QUIT; SQL Server and MongoDB have none) and closes the
// connection; after Raw, it only closes it.
func (c *Conn) Close() error {
	if !c.broken && !c.handed {
		_ = c.raw.SetWriteDeadline(time.Now().Add(time.Second))
		switch c.engine {
		case Postgres:
			_ = c.pgSend('X', nil)
		case MySQL:
			c.seq = 0
			_ = c.myWrite([]byte{0x01})
		case Redis:
			_, _ = c.conn.Write([]byte("*1\r\n$4\r\nQUIT\r\n"))
		}
	}
	return c.conn.Close()
}

// Raw hands the connection over for relaying: the connection, and the bytes already read from it but
// not consumed, to pass on first. The Conn is not used after; closing the connection is the caller's.
func (c *Conn) Raw() (net.Conn, []byte) {
	c.handed = true
	var pending []byte
	if n := c.rd.Buffered(); n > 0 {
		b, _ := c.rd.Peek(n)
		pending = bytes.Clone(b)
	}
	return c.conn, pending
}

// Limits bound what a Result keeps.
type Limits struct {
	Rows  int // rows kept in the Result; 0: 1000
	Bytes int // bytes of values kept, each counted with valueCost more; 0: 1 MiB
}

func (l Limits) orDefaults() Limits {
	if l.Rows <= 0 {
		l.Rows = 1000
	}
	if l.Bytes <= 0 {
		l.Bytes = 1 << 20
	}
	return l
}

// Column is a column of a result.
type Column struct {
	Name string `json:"name"`
	// Type is, for PostgreSQL, the type's name for common OIDs (bool, int4, text, timestamptz, …), else
	// "oid NNN"; for MySQL, the column type's name (tiny, long, var_string, …) in lower case; for SQL
	// Server, the type's (int, nvarchar, datetime2, …).
	Type string `json:"type,omitempty"`
}

// ServerError is an error the database server answered a statement with.
type ServerError struct {
	// Code is PostgreSQL's SQLSTATE; MySQL's and SQL Server's error number, as text ("1146"); MongoDB's
	// error code, as text ("26"); Redis's error prefix (ERR, WRONGTYPE, NOAUTH, …).
	Code string `json:"code"`
	// State is MySQL's SQLSTATE, when it gives one; SQL Server's state; MongoDB's codeName.
	State string `json:"state,omitempty"`
	// Message is the server's message; PostgreSQL's detail and hint follow it on lines of their own
	// (DETAIL: …, HINT: …), as psql shows them.
	Message string `json:"message"`
}

// Result is what a statement returned: for PostgreSQL, MySQL and SQL Server, its columns and rows; for
// MongoDB and Redis, the reply, as JSON.
type Result struct {
	Columns []Column    `json:"columns,omitempty"`
	Rows    [][]*string `json:"rows,omitempty"` // in text form; nil is NULL
	// Reply is MongoDB's answer, as relaxed Extended JSON, or Redis's reply, as JSON; ReplyType is
	// Redis's reply's type (bulk string of 12 bytes, array of 3 elements, integer, nil, OK, …).
	Reply     json.RawMessage `json:"reply,omitempty"`
	ReplyType string          `json:"reply_type,omitempty"`
	// RowCount is how many rows the statement returned (all of them, kept or not), or how many it
	// affected; MongoDB's documents in the answer's batch, or n of a write; Redis's elements of an
	// aggregate reply, 1 for a value, 0 for nil.
	RowCount int64 `json:"row_count"`
	// Tag is PostgreSQL's command tag (SELECT 3, UPDATE 2), or the info string of MySQL's OK packet
	// when it has one.
	Tag       string       `json:"tag,omitempty"`
	Truncated bool         `json:"truncated,omitempty"` // rows beyond the Limits were counted, not kept
	Error     *ServerError `json:"error,omitempty"`
}

// keep adds a row to r when the limits leave room for it, what its values take counted in *used, a NULL's
// place too (valueCost); once a row is not kept, no later one is, so that the rows kept are the first ones.
func (r *Result) keep(lim Limits, used *int, values [][]byte) {
	size := valueCost * (1 + len(values))
	for _, v := range values {
		size += len(v)
	}
	if r.Truncated || len(r.Rows) >= lim.Rows || *used+size > lim.Bytes {
		r.Truncated = true
		return
	}
	*used += size
	row := make([]*string, len(values))
	for i, v := range values {
		if v != nil {
			s := string(v)
			row[i] = &s
		}
	}
	r.Rows = append(r.Rows, row)
}

// Connect dials s and signs in as l to database (none: the server's default, for PostgreSQL the user's
// own name), with params: PostgreSQL's startup parameters to send besides user and database
// (application_name, client_encoding, options, …; nil: application_name=beacon), which MySQL ignores.
//
// PostgreSQL: TLS is asked for with an SSLRequest first when it is on (a server that answers N fails
// as ErrTLS), then the startup message (protocol 3.0); the server may ask for the password in clear text
// (sent only over TLS), MD5 or SCRAM-SHA-256 (without channel binding; the server's proof is checked).
// MySQL: after the server's greeting, TLS is asked for when it is on (a server without CLIENT_SSL fails
// as ErrTLS); Beacon signs in with mysql_native_password or caching_sha2_password (whose full
// authentication sends the password over TLS, or, without TLS, encrypted with the server's RSA key,
// asked for as --get-server-public-key does), following the server's switch to the user's own plugin;
// mysql_clear_password only over TLS. Beacon asks for its own capabilities (LONG_PASSWORD, PROTOCOL_41,
// SECURE_CONNECTION, TRANSACTIONS, PLUGIN_AUTH, MULTI_RESULTS, MULTI_STATEMENTS, CONNECT_WITH_DB with a
// database, SSL with TLS; those the server offers) and the character set utf8mb4.
//
// A ctx deadline bounds connecting and signing in.
func Connect(ctx context.Context, s Server, l Login, database string, params map[string]string) (*Conn, error) {
	return connect(ctx, s, l, database, params, nil)
}

// ConnectAs signs in to a SQL Server for a client whose LOGIN7 was mirror: as Connect, its LOGIN7 the
// client's (its TDS version, packet size, options, names), with l's user and password into database.
func ConnectAs(ctx context.Context, s Server, l Login, database string, mirror tds.Login7) (*Conn, error) {
	if s.Engine != SQLServer {
		return nil, fmt.Errorf("%w: a client's LOGIN7 is SQL Server's", ErrClient)
	}
	return connect(ctx, s, l, database, nil, &mirror)
}

func connect(ctx context.Context, s Server, l Login, database string, params map[string]string, mirror *tds.Login7) (*Conn, error) {
	switch s.Engine {
	case Postgres, MySQL, SQLServer, MongoDB, Redis:
	default:
		return nil, fmt.Errorf("%w: engine %q is none of %s, %s, %s, %s and %s", ErrUnreachable, s.Engine, Postgres, MySQL, SQLServer, MongoDB, Redis)
	}
	cfg, err := s.tlsConfig()
	if err != nil {
		return nil, err
	}
	raw, err := s.dial(ctx)
	if err != nil {
		return nil, err
	}
	c := newConn(s.Engine, raw)
	err = c.bounded(ctx, "signing in to "+s.Address, func() error {
		switch s.Engine {
		case Postgres:
			return c.pgSignIn(ctx, cfg, l, database, params)
		case SQLServer:
			return c.tdsSignIn(ctx, s, cfg, l, database, mirror)
		case MongoDB:
			return c.mongoSignIn(ctx, s, cfg, l, database)
		case Redis:
			return c.redisSignIn(ctx, cfg, l, database)
		}
		g, err := c.myGreet()
		if err != nil {
			return err
		}
		caps := mysqlwire.ClientLongPassword | mysqlwire.ClientTransactions | mysqlwire.ClientMultiResults | mysqlwire.ClientMultiStatements
		return c.mySignIn(ctx, cfg, g, l, database, caps, myUTF8MB4, maxMessage)
	})
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	return c, nil
}

// Query runs statement over the simple query protocol (PostgreSQL's Q) or the text protocol (MySQL's
// COM_QUERY) and returns its result. When the text holds several statements, the result is the last
// one's, as psql -c shows it, and the first error ends it (Result.Error). A server's error is a Result
// with Error, not an error. An error return is the connection failing (ErrUnreachable) or the protocol
// not making sense (ErrProtocol), after which the connection is closed and the Conn unusable; the one
// exception is a PostgreSQL statement holding a NUL character, refused (ErrClient) before it is sent.
// The whole answer is read whatever the limits: rows beyond them are counted, not kept, so that the
// connection stays in step.
//
// PostgreSQL: COPY FROM STDIN is answered with CopyFail, and the result is the server's error; COPY TO
// STDOUT's rows are kept as one text column, COPY, each row's line without its newline (rows in the
// binary format are counted only). Notices and notifications are passed over. MySQL: a LOCAL INFILE
// request is answered with an empty file, as a client that sends no file answers it.
//
// A ctx deadline bounds the statement: when it passes, the connection is closed and the error says the
// statement timed out (it wraps context.DeadlineExceeded, and ErrUnreachable).
func (c *Conn) Query(ctx context.Context, statement string, lim Limits) (Result, error) {
	switch {
	case c.broken:
		return Result{}, fmt.Errorf("%w: the connection failed earlier", ErrUnreachable)
	case c.relay || c.handed:
		return Result{}, fmt.Errorf("%w: a connection signed in for a client, or handed over, is relayed, not queried", ErrClient)
	case c.engine == Postgres && strings.IndexByte(statement, 0) >= 0:
		return Result{}, fmt.Errorf("%w: a PostgreSQL statement cannot hold a NUL character", ErrClient)
	}
	lim = lim.orDefaults()
	var r Result
	err := c.bounded(ctx, "the statement", func() error {
		var err error
		switch c.engine {
		case Postgres:
			r, err = c.pgQuery(statement, lim)
		case SQLServer:
			r, err = c.tdsQuery(statement, lim)
		case MongoDB:
			r, err = c.mongoQuery(statement, lim)
		case Redis:
			r, err = c.redisQuery(statement, lim)
		default:
			r, err = c.myQuery(statement, lim)
		}
		return err
	})
	if err != nil {
		c.broken = true
		_ = c.conn.Close()
		return Result{}, err
	}
	return r, nil
}

// bounded runs f, bounded by ctx: when ctx ends, the connection's deadline passes, so that whatever f
// waits for fails. An error once ctx has ended is ctx's, as an endedError for what.
func (c *Conn) bounded(ctx context.Context, what string, f func() error) error {
	fired := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = c.raw.SetDeadline(time.Unix(1, 0))
		close(fired)
	})
	err := f()
	if !stop() {
		<-fired
		if err == nil { // f finished as ctx ended: the connection is fine
			_ = c.raw.SetDeadline(time.Time{})
		}
	}
	if err != nil && ctx.Err() != nil {
		return &endedError{what: what, err: ctx.Err()}
	}
	return err
}

// endedError is an operation its context ended: its deadline passed, or it was cancelled.
type endedError struct {
	what string
	err  error // the context's
}

func (e *endedError) Error() string {
	if errors.Is(e.err, context.DeadlineExceeded) {
		return e.what + " timed out"
	}
	return e.what + " was cancelled"
}

func (e *endedError) Unwrap() []error { return []error{ErrUnreachable, e.err} }

// lost is the error for a read or write on the server's connection that failed.
func lost(err error) error {
	return fmt.Errorf("%w: the connection failed: %w", ErrUnreachable, err)
}

// dial opens the connection to s.
func (s Server) dial(ctx context.Context) (net.Conn, error) {
	if s.Dial == nil {
		return nil, fmt.Errorf("%w: no way to dial %s", ErrUnreachable, s.Address)
	}
	conn, err := s.Dial(ctx)
	switch {
	case err != nil && ctx.Err() != nil:
		return nil, &endedError{what: "connecting to " + s.Address, err: ctx.Err()}
	case err != nil:
		return nil, fmt.Errorf("%w: %s: %w", ErrUnreachable, s.Address, err)
	case conn == nil:
		return nil, fmt.Errorf("%w: %s: no connection", ErrUnreachable, s.Address)
	}
	return conn, nil
}

// tlsConfig is how to speak TLS to s; nil when it is off.
func (s Server) tlsConfig() (*tls.Config, error) {
	switch s.TLS {
	case "", TLSOff:
		return nil, nil
	case TLSRequire:
		// Encrypted, the certificate not checked: as PostgreSQL's sslmode=require and MySQL's
		// --ssl-mode=REQUIRED.
		return &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}, nil //nolint:gosec // G402: TLSRequire checks no certificate, by definition
	case TLSVerify:
		cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: s.ServerName}
		if cfg.ServerName == "" {
			host, _, err := net.SplitHostPort(s.Address)
			if err != nil {
				host = s.Address
			}
			cfg.ServerName = host
		}
		if s.CA != "" {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM([]byte(s.CA)) {
				return nil, fmt.Errorf("%w: the CA bundle holds no PEM certificate", ErrTLS)
			}
			cfg.RootCAs = pool
		}
		return cfg, nil
	}
	return nil, fmt.Errorf("%w: TLS %q is none of %s, %s and %s", ErrTLS, s.TLS, TLSOff, TLSRequire, TLSVerify)
}

// startTLS speaks TLS over the connection from here on. Nothing the server sent may be waiting unread:
// it would have come before TLS, unprotected, where nothing should.
func (c *Conn) startTLS(ctx context.Context, cfg *tls.Config) error {
	if c.rd.Buffered() > 0 {
		return fmt.Errorf("%w: the server sent more than it should before TLS", ErrProtocol)
	}
	tc := tls.Client(c.raw, cfg)
	if err := tc.HandshakeContext(ctx); err != nil {
		return fmt.Errorf("%w: %w", ErrTLS, err)
	}
	c.conn, c.rd = tc, bufio.NewReader(tc)
	return nil
}

// redact takes the password out of what a server said, in case a server repeats what it was sent. A
// password shorter than 4 characters is left: it would be found in ordinary words, and taking it out
// of them would tell what it is.
func redact(text, password string) string {
	if len(password) < 4 {
		return text
	}
	return strings.ReplaceAll(text, password, "[password]")
}

// cutNUL splits b at its first NUL: what is before it, and what is after it.
func cutNUL(b []byte) (field, rest []byte, ok bool) {
	i := bytes.IndexByte(b, 0)
	if i < 0 {
		return nil, nil, false
	}
	return b[:i], b[i+1:], true
}
