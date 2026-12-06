package sqlwire

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/bson"
	"github.com/openlinkos/beacon/internal/mongowire"
	"github.com/openlinkos/beacon/internal/scram"
)

// MongoDB, as its drivers speak it (packages bson and mongowire): over TLS when the database says so,
// from the start; hello, which says which SCRAM mechanisms the user has; signed in with SCRAM-SHA-256 or
// SCRAM-SHA-1 against the auth source (Server.AuthSource; none: admin), the server's proof checked. A
// command is a document, its first key the command's name, run on the database asked for (none: the
// database's default, else admin); its answer is a document, written as relaxed Extended JSON.

// maxMongoReply bounds a command's answer: MongoDB's largest document, with a reply's headroom.
const maxMongoReply = 16<<20 + 16<<10

// mongoSignIn says hello to a MongoDB server and signs in to it as l; database is where commands run.
func (c *Conn) mongoSignIn(ctx context.Context, s Server, cfg *tls.Config, l Login, database string) error {
	if cfg != nil {
		if err := c.startTLS(ctx, cfg); err != nil {
			return err
		}
	}
	c.mongo = &mongowire.Conn{W: c.conn, R: c.rd}
	return c.mongoAuth(s, l, database)
}

// mongoAuth says hello and signs in as l, on a connection open (and, as the database says, encrypted);
// the client's metadata is Beacon's unless a client's hello went on the connection first.
func (c *Conn) mongoAuth(s Server, l Login, database string) error {
	c.db = database
	source := s.AuthSource
	if source == "" {
		source = "admin"
	}
	client := bson.Document(bson.Elem(bson.TypeDocument, "driver", bson.Document(bson.String("name", "beacon"), bson.String("version", "1"))),
		bson.Elem(bson.TypeDocument, "os", bson.Document(bson.String("type", runtime.GOOS))),
		bson.Elem(bson.TypeDocument, "application", bson.Document(bson.String("name", "beacon"))))
	meta := bson.Elem(bson.TypeDocument, "client", client)
	if c.helloSeen { // the client's metadata went first: a hello may say it only once
		meta = nil
	}
	hello := bson.Document(bson.Int32("hello", 1), meta, bson.String("saslSupportedMechs", source+"."+l.User))
	raw, doc, err := c.mongo.Run(hello, "admin", maxSignIn)
	if err == nil && doc.Num("ok") != 1 && doc.Num("code") == 59 { // a server older than 4.4.2 knows hello as isMaster
		hello = bson.Document(bson.Int32("isMaster", 1), meta, bson.String("saslSupportedMechs", source+"."+l.User))
		raw, doc, err = c.mongo.Run(hello, "admin", maxSignIn)
	}
	switch {
	case err != nil:
		return mongoError(err, l.Password)
	case doc.Num("ok") != 1:
		return fmt.Errorf("%w: hello: %.300s", ErrSignIn, redact(strings.TrimSpace(doc.Str("codeName")+" "+doc.Str("errmsg")), l.Password))
	case doc.Num("maxWireVersion") < 6:
		return fmt.Errorf("%w: the server is older than MongoDB 3.6, which Beacon does not speak", ErrProtocol)
	}
	c.version = "MongoDB, wire version " + strconv.Itoa(int(doc.Num("maxWireVersion")))
	if l.User == "" && l.Password == "" {
		return nil
	}
	if err := c.mongo.SignIn(mongowire.Mechanism(raw, doc), source, l.User, l.Password); err != nil {
		return mongoError(err, l.Password)
	}
	return nil
}

// mongoError gives an error of package mongowire this package's kind.
func mongoError(err error, password string) error {
	switch {
	case errors.Is(err, mongowire.ErrAuth), errors.Is(err, scram.ErrAuth):
		return fmt.Errorf("%w: %s", ErrSignIn, redact(err.Error(), password))
	case errors.Is(err, mongowire.ErrProtocol), errors.Is(err, bson.ErrInvalid), errors.Is(err, scram.ErrProtocol):
		return fmt.Errorf("%w: %s", ErrProtocol, err.Error())
	}
	return lost(err)
}

// mongoVersion asks the server its version (buildInfo); "" when it does not say.
func (c *Conn) mongoVersion() string {
	_, doc, err := c.mongo.Run(bson.Document(bson.Int32("buildInfo", 1)), "admin", maxSignIn)
	if err != nil || doc.Str("version") == "" {
		return c.version
	}
	return "MongoDB " + doc.Str("version")
}

// mongoQuery runs a command, a JSON object in relaxed or canonical Extended JSON (MongoDB's, as mongosh
// prints it), on c.db, and returns its answer as relaxed Extended JSON. A command that opens a cursor
// (find, aggregate, listCollections, …) answers its first batch, as the server gives it (find's: 101
// documents, or batchSize), its other documents left on the server and the cursor closed; RowCount is
// the documents of the batch, or n of a write. ok 0 is Result.Error (its code, codeName and errmsg), and
// so is a write's first writeError.
func (c *Conn) mongoQuery(statement string, lim Limits) (Result, error) {
	cmd, err := bson.FromExtendedJSON(statement)
	if err != nil {
		return Result{Error: &ServerError{Code: "BadValue", Message: "beacon: " + err.Error()}}, nil //nolint:nilerr // a command that does not read is the command's error, as the server's would be
	}
	raw, doc, err := c.mongo.Run(cmd, c.db, maxMongoReply)
	if err != nil {
		return Result{}, mongoError(err, "")
	}
	var out Result
	if doc.Num("ok") != 1 {
		out.Error = &ServerError{Code: strconv.Itoa(int(doc.Num("code"))), State: doc.Str("codeName"), Message: doc.Str("errmsg")}
	} else if typ, v, ok := bson.Find(raw, "writeErrors"); ok && typ == bson.TypeArray {
		if _, first, ok := bson.Find(v, "0"); ok {
			if e, err := bson.Parse(first); err == nil {
				out.Error = &ServerError{Code: strconv.Itoa(int(e.Num("code"))), State: e.Str("codeName"), Message: e.Str("errmsg")}
			}
		}
	}
	out.RowCount = int64(doc.Num("n"))
	cursorID, batch, ns := mongoCursor(raw)
	if batch != nil {
		out.RowCount = 0
		_ = bson.Each(batch, func(byte, string, []byte) bool { out.RowCount++; return true })
	}
	out.Reply, out.Truncated, err = mongoJSON(raw, batch, lim)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	if cursorID != 0 { // the rest of the cursor's documents are not read: close it
		out.Truncated = true
		db, coll, _ := strings.Cut(ns, ".")
		kill := bson.Document(bson.String("killCursors", coll), bson.Elem(bson.TypeArray, "cursors", bson.Document(bson.Int64("0", cursorID))))
		if _, _, err := c.mongo.Run(kill, db, maxSignIn); err != nil {
			return Result{}, mongoError(err, "")
		}
	}
	return out, nil
}

// mongoCursor is an answer's cursor: its id (0 when it is exhausted), its first or next batch, and its
// namespace; a nil batch for an answer without one.
func mongoCursor(raw []byte) (id int64, batch []byte, ns string) {
	typ, cursor, ok := bson.Find(raw, "cursor")
	if !ok || typ != bson.TypeDocument {
		return 0, nil, ""
	}
	for _, name := range []string{"firstBatch", "nextBatch"} {
		if t, b, ok := bson.Find(cursor, name); ok && t == bson.TypeArray {
			batch = b
		}
	}
	if t, v, ok := bson.Find(cursor, "id"); ok && t == bson.TypeInt64 {
		id = int64(binary.LittleEndian.Uint64(v))
	}
	if t, v, ok := bson.Find(cursor, "ns"); ok && t == bson.TypeString {
		ns = string(v[4 : len(v)-1])
	}
	return id, batch, ns
}

// mongoJSON writes an answer as relaxed Extended JSON, within lim: a batch's documents beyond lim.Rows,
// or beyond lim.Bytes in all, are left out (truncated).
func mongoJSON(raw, batch []byte, lim Limits) (json.RawMessage, bool, error) {
	var b bytes.Buffer
	if batch == nil {
		if err := bson.Relaxed(&b, raw, lim.Bytes); err != nil {
			if errors.Is(err, bson.ErrTooLarge) {
				return nil, true, nil
			}
			return nil, false, err
		}
		return b.Bytes(), false, nil
	}
	// the answer with its batch cut to what fits: each document of the batch written in turn
	cut := false
	var docs [][]byte
	n := 0
	err := bson.Each(batch, func(_ byte, _ string, v []byte) bool {
		if n >= lim.Rows {
			cut = true
			return false
		}
		var d bytes.Buffer
		if err := bson.Relaxed(&d, v, lim.Bytes); err != nil || b.Len()+d.Len() > lim.Bytes {
			cut = true
			return false
		}
		b.Write(d.Bytes())
		docs = append(docs, v)
		n++
		return true
	})
	if err != nil {
		return nil, false, err
	}
	if cut {
		raw = replaceBatch(raw, docs)
	}
	b.Reset()
	if err := bson.Relaxed(&b, raw, lim.Bytes+64<<10); err != nil {
		if errors.Is(err, bson.ErrTooLarge) {
			return nil, true, nil
		}
		return nil, false, err
	}
	return b.Bytes(), cut, nil
}

// replaceBatch is an answer with its cursor's batch made of docs alone.
func replaceBatch(raw []byte, docs [][]byte) []byte {
	arr := make([][]byte, 0, len(docs))
	for i, d := range docs {
		arr = append(arr, bson.Elem(bson.TypeDocument, strconv.Itoa(i), d))
	}
	var top [][]byte
	_ = bson.Each(raw, func(typ byte, name string, v []byte) bool {
		if name == "cursor" && typ == bson.TypeDocument {
			var inner [][]byte
			_ = bson.Each(v, func(t byte, n string, iv []byte) bool {
				if n == "firstBatch" || n == "nextBatch" {
					iv = bson.Document(arr...)
				}
				inner = append(inner, bson.Elem(t, n, iv))
				return true
			})
			v = bson.Document(inner...)
		}
		top = append(top, bson.Elem(typ, name, v))
		return true
	})
	return bson.Document(top...)
}

// MongoPending is a connection to a MongoDB server before Beacon signs in: a client's hellos are passed
// to it as they come, for its own answers, until the client asks for something else and Beacon signs in.
type MongoPending struct {
	c      *Conn
	s      Server
	signed bool
}

// MongoDial dials s, encrypted as it says. ctx bounds it.
func MongoDial(ctx context.Context, s Server) (*MongoPending, error) {
	if s.Engine != MongoDB {
		return nil, fmt.Errorf("%w: not a MongoDB server", ErrClient)
	}
	cfg, err := s.tlsConfig()
	if err != nil {
		return nil, err
	}
	raw, err := s.dial(ctx)
	if err != nil {
		return nil, err
	}
	p := &MongoPending{c: newConn(MongoDB, raw), s: s}
	if cfg != nil {
		if err := p.c.bounded(ctx, "TLS to "+s.Address, func() error { return p.c.startTLS(ctx, cfg) }); err != nil {
			_ = raw.Close()
			return nil, err
		}
	}
	p.c.mongo = &mongowire.Conn{W: p.c.conn, R: p.c.rd}
	return p, nil
}

// Pass sends a client's message to the server, as it is, and reads the server's answer, whole: the
// message to pass back. ctx bounds it.
func (p *MongoPending) Pass(ctx context.Context, msg []byte) ([]byte, error) {
	var out []byte
	err := p.c.bounded(ctx, "the hello", func() error {
		if _, err := p.c.conn.Write(msg); err != nil {
			return lost(err)
		}
		h, rest, err := mongowire.ReadMessage(p.c.rd, maxSignIn)
		if err != nil {
			return mongoError(err, "")
		}
		out = append(h[:], rest...)
		return nil
	})
	p.c.helloSeen = true
	return out, err
}

// Next reads the server's next message, whole, after an answer that said more were to come
// (MongoMoreToCome): the next answer to an awaited hello the client let the server stream
// (exhaustAllowed), as a driver's watching connection does. ctx bounds it.
func (p *MongoPending) Next(ctx context.Context) ([]byte, error) {
	var out []byte
	err := p.c.bounded(ctx, "the hello", func() error {
		h, rest, err := mongowire.ReadMessage(p.c.rd, maxSignIn)
		if err != nil {
			return mongoError(err, "")
		}
		out = append(h[:], rest...)
		return nil
	})
	return out, err
}

// MongoMoreToCome reports whether a server's message is an OP_MSG that says another answer follows it
// without being asked for (moreToCome).
func MongoMoreToCome(msg []byte) bool {
	return len(msg) >= 20 && binary.LittleEndian.Uint32(msg[12:]) == mongowire.OpMsg && binary.LittleEndian.Uint32(msg[16:])&2 != 0
}

// SignIn signs in as l, commands to run on database, as Connect does. The Conn it returns is for
// relaying (Raw); ctx bounds it.
func (p *MongoPending) SignIn(ctx context.Context, l Login, database string) (*Conn, error) {
	if p.signed {
		return nil, fmt.Errorf("%w: signed in already", ErrClient)
	}
	p.signed = true
	err := p.c.bounded(ctx, "signing in to "+p.s.Address, func() error { return p.c.mongoAuth(p.s, l, database) })
	if err != nil {
		_ = p.c.conn.Close()
		return nil, err
	}
	p.c.relay = true
	return p.c, nil
}

// Close closes the connection; after SignIn, the Conn it returned is the caller's to close instead.
func (p *MongoPending) Close() error {
	if p.signed {
		return nil
	}
	return p.c.conn.Close()
}
