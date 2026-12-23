package sshgate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime/debug"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/sqlwire"
	"github.com/openlinkos/beacon/internal/store"
)

// The caller's own database client through the SSH channel. On their own connection (signed in as
// themselves, as for the menu: ssh -N -L 15432:orders:5432 alice@beacon.example.com -p 17002), a forward
// whose host is the name of a database Beacon keeps the login of reaches that database, whatever port it
// names. Beacon answers the client's sign-in itself, as the database server would but without a
// password, since the SSH identity is the authentication: the client's user names the account (the one
// it may use, when it names none of the database's), and its database the database on the server (the
// database's default, when it names none, or only its user, as libpq does). Beacon then signs in to the
// server with the login it keeps for the account, over TLS when the database says so, tells the client
// it is signed in with what the server told Beacon, and relays the two connections byte for byte,
// reading every statement and the server's answer to it as they pass (dbinspect.go): its rows or its
// error, and how long it took. The client is not offered TLS: the SSH channel encrypts its side.
//
// A PostgreSQL client's cancel request (Ctrl-C in psql) comes on a connection of its own, through the
// same forward: Beacon passes it to the server, which knows the key it carries from the connection
// Beacon signed in on.

// dbHandshakeWait bounds a client's sign-in, and Beacon's to the server.
var dbHandshakeWait = 30 * time.Second

// databaseForward takes a forward on who's own connection whose host names a database who may see, and
// serves it; false when it names none, for the channel to be refused as before.
func (g *Gate) databaseForward(ctx context.Context, nc ssh.NewChannel, who Actor) bool {
	var p struct {
		Host     string
		Port     uint32
		OrigHost string
		OrigPort uint32
	}
	if ssh.Unmarshal(nc.ExtraData(), &p) != nil {
		return false
	}
	d, ok := g.d.Store.Database(p.Host)
	if !ok {
		return false
	}
	if pr, known := g.livePrincipal(who); !known || !pr.CoversDatabase(d) {
		return false
	}
	if err := g.KubeReady(); err != nil {
		_ = nc.Reject(ssh.Prohibited, "beacon: "+err.Error())
		return true
	}
	go g.serveDatabaseForward(ctx, nc, who, d)
	return true
}

func (g *Gate) serveDatabaseForward(ctx context.Context, nc ssh.NewChannel, who Actor, d store.Database) {
	ch, reqs, err := nc.Accept()
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	client := &chanConn{Channel: ch, name: who.Name}
	defer func() { _ = client.Close() }()
	defer g.contained(d.Name)
	_ = client.SetDeadline(g.now().Add(dbHandshakeWait))
	switch d.Engine {
	case store.DatabasePostgres:
		g.forwardPostgres(ctx, client, who, d)
	case store.DatabaseMySQL:
		g.forwardMySQL(ctx, client, who, d)
	case store.DatabaseSQLServer:
		g.forwardSQLServer(ctx, client, who, d)
	case store.DatabaseMongoDB:
		g.forwardMongo(ctx, client, who, d)
	case store.DatabaseRedis:
		g.forwardRedis(ctx, client, who, d)
	}
}

// contained, deferred, keeps a panic, which nothing a client or a server sends may cause, from ending more
// than its own connection to the database: what its caller defers besides closes that.
func (g *Gate) contained(database string) {
	if v := recover(); v != nil {
		g.d.Log.Error("a connection to a database failed; closed", "database", database, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
	}
}

// dbConns closes the connections of a database session, both of them, once each is known.
type dbConns struct {
	mu             sync.Mutex
	client, server net.Conn
	closed         bool
}

func (c *dbConns) setServer(s net.Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.server = s
	if c.closed {
		_ = s.Close()
	}
}

func (c *dbConns) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.server != nil { // first: closing the client's channel may wait for the client
		_ = c.server.Close()
	}
	if c.client != nil {
		_ = c.client.Close()
	}
}

// pgRefusal is the SQLSTATE a PostgreSQL client is refused with, for err.
func pgRefusal(err error) string {
	if errors.Is(err, ErrDatabaseUnreachable) {
		return "08006"
	}
	return "28000"
}

func (g *Gate) forwardPostgres(ctx context.Context, client *chanConn, who Actor, d store.Database) {
	st, err := sqlwire.PGAccept(client)
	if err != nil {
		return
	}
	if st.Cancel != nil { // the server knows the key; Beacon only passes it on
		cctx, cancel := context.WithTimeout(ctx, dbHandshakeWait)
		defer cancel()
		if err := sqlwire.PGCancel(cctx, g.dbServer(d, who, newID(g.now())), st.Cancel); err != nil {
			g.d.Log.Info("a database client's cancel request could not be passed on", "database", d.Name, "err", err)
		}
		return
	}
	user := st.Params["user"]
	account, _, err := g.dbAccount(who, d, user)
	if err != nil {
		_ = sqlwire.PGRefuse(client, "28000", "beacon: "+err.Error())
		return
	}
	database := st.Params["database"]
	if database == "" || database == user && d.Default != "" {
		database = d.Default
	}
	params := map[string]string{}
	for k, v := range st.Params {
		if k != "user" && k != "database" {
			params[k] = v
		}
	}
	g.forwardSignIn(ctx, client, who, d, account, database, func(server sqlwire.Server, l sqlwire.Login) (*sqlwire.Conn, error) {
		sctx, cancel := context.WithTimeout(ctx, dbHandshakeWait)
		defer cancel()
		return sqlwire.Connect(sctx, server, l, database, params)
	}, func(err error) {
		_ = sqlwire.PGRefuse(client, pgRefusal(err), "beacon: "+err.Error())
	}, func(c *sqlwire.Conn) error {
		return sqlwire.PGWelcome(client, st, c)
	}, func(l sqlwire.Login, c *sqlwire.Conn) dbProtocol {
		name := database
		if name == "" {
			name = l.User // PostgreSQL's own default
		}
		return newPostgresAnswers(l.User, name)
	}, nil)
}

func (g *Gate) forwardMySQL(ctx context.Context, client *chanConn, who Actor, d store.Database) {
	sctx, cancel := context.WithTimeout(ctx, dbHandshakeWait)
	defer cancel()
	pending, err := sqlwire.MyDial(sctx, g.dbServer(d, who, newID(g.now())))
	if err != nil {
		_ = sqlwire.MyRefuse(client, 0, 2003, "HY000", "beacon: "+signInError(d, err).Error())
		return
	}
	defer func() { _ = pending.Close() }() // after SignIn, the Conn it returned is closed instead
	hello, err := pending.Greet(client)
	if err != nil {
		if errors.Is(err, sqlwire.ErrClient) {
			_ = sqlwire.MyRefuse(client, 2, 1043, "08S01", "beacon: "+err.Error())
		}
		return
	}
	account, _, err := g.dbAccount(who, d, hello.User)
	if err != nil {
		_ = sqlwire.MyRefuse(client, hello.Seq, 1045, "28000", "beacon: "+err.Error())
		return
	}
	database := hello.Database
	if database == "" {
		database = d.Default
	}
	g.forwardSignIn(ctx, client, who, d, account, database, func(_ sqlwire.Server, l sqlwire.Login) (*sqlwire.Conn, error) {
		return pending.SignIn(sctx, hello, l, database)
	}, func(err error) {
		code, state := uint16(1045), "28000"
		if errors.Is(err, ErrDatabaseUnreachable) {
			code, state = 2013, "HY000"
		}
		_ = sqlwire.MyRefuse(client, hello.Seq, code, state, "beacon: "+err.Error())
	}, func(c *sqlwire.Conn) error {
		return sqlwire.MyWelcome(client, hello, c)
	}, func(l sqlwire.Login, c *sqlwire.Conn) dbProtocol {
		return newMySQLAnswers(l.User, database, c.Caps())
	}, nil)
}

// dbPump relays a client's bytes to the server, reading them itself (Redis's commands), the statements
// it finds handed to tap; it returns the bytes it read once the client ends.
type dbPump func(tap *dbTap, server io.Writer) int64

// dbAnswers relays the server's bytes (from) to the client, reading them itself (Redis's replies) and
// handing tap what it writes on; it returns the bytes it wrote once the server ends.
type dbAnswers func(tap *dbTap, from io.Reader, client io.Writer) int64

// dbRelay is how a connection's two directions are relayed when not as they come: the client's bytes by
// pump, the server's by answers (either nil: as they come).
type dbRelay struct {
	pump    dbPump
	answers dbAnswers
}

// forwardSignIn opens the session of a client's connection to d as account, signs in to the server
// (signIn), tells the client it is in (welcome; nil: nothing to tell) or why not (refuse), and relays
// the two connections, read by the reader reader makes; relayed as relay says with the kept login (nil:
// as they come).
func (g *Gate) forwardSignIn(ctx context.Context, client *chanConn, who Actor, d store.Database, account, database string,
	signIn func(sqlwire.Server, sqlwire.Login) (*sqlwire.Conn, error), refuse func(error), welcome func(*sqlwire.Conn) error,
	reader func(sqlwire.Login, *sqlwire.Conn) dbProtocol, relay func(sqlwire.Login) dbRelay) {
	d, kept, err := g.dbLogin(d, account)
	if err != nil {
		refuse(err)
		return
	}
	conns := &dbConns{client: client}
	ds, err := g.openDBSession(who, d, account, "", conns.close)
	if err != nil {
		refuse(err)
		return
	}
	login := sqlwire.Login{User: kept.User, Password: kept.Password}
	c, err := signIn(g.dbServer(d, who, ds.id()), login)
	var how dbRelay
	if err == nil && relay != nil {
		how = relay(login)
	}
	login.Password, kept.Password = "", ""
	if err != nil {
		err = signInError(d, err)
		refuse(err)
		ds.finish("", false)
		return
	}
	name := database
	if name == "" && d.Engine == store.DatabasePostgres {
		name = login.User
	}
	ds.signedIn(login.User, name)
	if welcome != nil {
		if err := welcome(c); err != nil {
			_ = c.Close()
			ds.finish("", true)
			return
		}
	}
	_ = client.SetDeadline(time.Time{})
	proto := reader(login, c)
	server, rest := c.Raw()
	conns.setServer(server)
	g.relayDatabase(ds, client, server, rest, proto, how)
}

// relayDatabase relays a client's connection and the server's until either ends, reading both with
// proto, each direction as relay says, and files the session. Rest is what the server said after
// signing in, before the client asked anything.
func (g *Gate) relayDatabase(ds *dbSession, client, server net.Conn, rest []byte, proto dbProtocol, relay dbRelay) {
	tap := g.startCustodyTap(ds, proto)
	if len(rest) > 0 && relay.answers == nil {
		tap.feed(true, rest)
		if _, err := client.Write(rest); err != nil {
			_ = server.Close()
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer closeWrite(server)
		defer g.contained(ds.d.Name)
		if relay.pump != nil {
			ds.s.in.Add(relay.pump(tap, server))
		} else {
			ds.s.in.Add(copyTapped(server, client, tap, false))
		}
	}()
	until(ds.ended, func() {
		defer func() {
			_ = client.Close()
			_ = server.Close()
		}()
		defer g.contained(ds.d.Name)
		if relay.answers != nil {
			relay.answers(tap, io.MultiReader(bytes.NewReader(rest), server), counted{client, &ds.s.out})
		} else {
			copyTapped(counted{client, &ds.s.out}, server, tap, true)
		}
		closeWrite(client)
		select {
		case <-done:
		case <-time.After(time.Minute):
		}
	})
	fd := tap.finish()
	ds.finish(fd.Unrecorded, true)
}

// closeWrite ends what is written to c, where it can say so (TCP, TLS, an SSH channel), and closes it
// where it cannot.
func closeWrite(c io.Closer) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = c.Close()
}
