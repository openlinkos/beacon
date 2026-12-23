package sshgate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bson"
	"github.com/openlinkos/beacon/internal/mongowire"
	"github.com/openlinkos/beacon/internal/sqlwire"
	"github.com/openlinkos/beacon/internal/store"
)

// MongoDB through a forward (mongosh "mongodb://127.0.0.1:17017/?directConnection=true"). A driver
// opens several connections: some to watch the server, which say hello and nothing else, and some to
// run commands, which may sign in first. So Beacon reads a client's messages itself until it signs in:
//
//   - hello (and isMaster, its old name) is passed to the server, dialled but not signed in, and the
//     server's answer back: without the client's own sign-in in it (saslSupportedMechs,
//     speculativeAuthenticate) and without compression, which Beacon would not read; a connection
//     that only ever says hello (a driver's watching) is answered so, and is no session. Such a
//     connection lives as long as the driver's: Beacon waits for its next hello as long as it likes,
//     and an awaited hello it lets the server stream (exhaustAllowed, MongoDB 4.4's streaming
//     protocol) is streamed, each of the server's answers passed on as it comes, since a driver
//     takes an answer that ends the stream for a failure of the server and starts over;
//   - the client's own sign-in is answered by Beacon: PLAIN (authMechanism=PLAIN) names the account,
//     its password passed over, and is answered done once Beacon has signed in as the account; SCRAM
//     is refused, since it would have Beacon prove a password it does not hold (connect without a user,
//     or with PLAIN);
//   - the first other command signs Beacon in as the account the client's user named, or the one the
//     caller may use, and goes on to the server.
//
// From then on the two connections are relayed as they are, and read: each command the client sends is a
// statement (its name, its collection and its filter, with what looks like a secret out), and the
// server's answer says its documents, or its error.

const (
	maxMongoMessage = 48 << 20 // MongoDB's largest message
	maxMongoDoc     = 16<<20 + 16<<10
	mongoMoreToCome = 1 << 1 // OP_MSG's moreToCome
	maxMongoAwait   = time.Hour
)

// mongoAwait is how long the server may hold an awaited hello before it answers (its maxAwaitTimeMS,
// at most maxMongoAwait), 0 for another hello.
func mongoAwait(doc []byte) time.Duration {
	d, err := bson.Parse(doc)
	if err != nil {
		return 0
	}
	return min(time.Duration(max(0, d.Num("maxAwaitTimeMS")))*time.Millisecond, maxMongoAwait)
}

// forwardMongo serves a MongoDB client's connection to d.
func (g *Gate) forwardMongo(ctx context.Context, client *chanConn, who Actor, d store.Database) {
	in := bufio.NewReaderSize(client, 64<<10)
	var pending *sqlwire.MongoPending
	defer func() {
		if pending != nil {
			_ = pending.Close()
		}
	}()
	named := "" // the user the client's hello asked the mechanisms of
	for {
		// a driver's watching connection says hello once a heartbeat, or less often: its next message
		// is waited for as long as the driver likes, and what it asks answered within the handshake's time
		_ = client.SetDeadline(time.Time{})
		req, err := sqlwire.ReadMongoRequest(in, maxMongoMessage)
		if err != nil || req.Op != mongowire.OpMsg && req.Op != mongowire.OpQuery {
			return
		}
		_ = client.SetDeadline(g.now().Add(dbHandshakeWait))
		name := req.Name()
		if pending == nil {
			sctx, cancel := context.WithTimeout(ctx, dbHandshakeWait)
			pending, err = sqlwire.MongoDial(sctx, g.dbServer(d, who, newID(g.now())))
			cancel()
			if err != nil {
				pending = nil
				_ = sqlwire.MongoAnswer(client, req, sqlwire.MongoFailure(6, "HostUnreachable", "beacon: "+signInError(d, err).Error()))
				return
			}
		}
		switch name {
		case "hello", "isMaster", "ismaster":
			if typ, v, ok := bson.Find(req.Doc, "saslSupportedMechs"); ok && typ == bson.TypeString {
				_, named, _ = strings.Cut(string(v[4:len(v)-1]), ".")
			}
			fwd := req.Without(0, "saslSupportedMechs", "speculativeAuthenticate", "compression")
			wait := dbHandshakeWait + mongoAwait(req.Doc) // an awaited hello is answered when the server's state changes, or after its maxAwaitTimeMS
			_ = client.SetDeadline(g.now().Add(wait))
			sctx, cancel := context.WithTimeout(ctx, wait)
			answer, err := pending.Pass(sctx, fwd.Raw)
			cancel()
			if err != nil {
				return
			}
			if _, err := client.Write(answer); err != nil {
				return
			}
			for sqlwire.MongoMoreToCome(answer) { // the server streams its answers to an awaited hello, until the client hangs up
				_ = client.SetDeadline(g.now().Add(wait))
				sctx, cancel := context.WithTimeout(ctx, wait)
				answer, err = pending.Next(sctx)
				cancel()
				if err != nil {
					return
				}
				if _, err := client.Write(answer); err != nil {
					return
				}
			}
			continue
		case "saslStart":
			user, ok := mongoPlain(req.Doc)
			if !ok {
				_ = sqlwire.MongoAnswer(client, req, sqlwire.MongoFailure(18, "AuthenticationFailed",
					"beacon: Beacon signs in for you, and SCRAM would have it prove a password it does not hold: connect without a user, "+
						"or name the account with authMechanism=PLAIN and any password"))
				continue
			}
			g.mongoSignIn(ctx, client, in, who, d, user, req, nil, pending)
			pending = nil
			return
		case "saslContinue", "authenticate":
			_ = sqlwire.MongoAnswer(client, req, sqlwire.MongoFailure(18, "AuthenticationFailed",
				"beacon: Beacon signs in for you: connect without a user, or name the account with authMechanism=PLAIN and any password"))
			continue
		}
		g.mongoSignIn(ctx, client, in, who, d, named, req, req.Raw, pending)
		pending = nil
		return
	}
}

// mongoSignIn signs in for the client as the account user names (none: the one the caller may use),
// answering req (the client's own sign-in, PLAIN) once in, or else passing first (the command that
// asked for the sign-in) on to the server; then it relays the two connections.
func (g *Gate) mongoSignIn(ctx context.Context, client *chanConn, in *bufio.Reader, who Actor, d store.Database, user string,
	req sqlwire.MongoRequest, first []byte, pending *sqlwire.MongoPending) {
	refuse := func(err error) {
		code, name := int32(18), "AuthenticationFailed"
		if errors.Is(err, ErrDatabaseUnreachable) {
			code, name = 6, "HostUnreachable"
		}
		_ = sqlwire.MongoAnswer(client, req, sqlwire.MongoFailure(code, name, "beacon: "+err.Error()))
	}
	defer func() { _ = pending.Close() }() // after SignIn, the Conn it returned is closed instead
	account, _, err := g.dbAccount(who, d, user)
	if err != nil {
		refuse(err)
		return
	}
	database := req.DB
	if database == "" || database == "$external" {
		database = d.Default
	}
	g.forwardSignIn(ctx, client, who, d, account, database, func(_ sqlwire.Server, l sqlwire.Login) (*sqlwire.Conn, error) {
		sctx, cancel := context.WithTimeout(ctx, dbHandshakeWait)
		defer cancel()
		return pending.SignIn(sctx, l, database)
	}, refuse, func(*sqlwire.Conn) error {
		if first != nil {
			return nil
		}
		return sqlwire.MongoAnswer(client, req, bson.Document(bson.Int32("conversationId", 1), bson.Bool("done", true),
			bson.Binary("payload", nil), bson.Double("ok", 1)))
	}, func(l sqlwire.Login, _ *sqlwire.Conn) dbProtocol {
		return newPullProtocol(l.User, database, readMongoRequests, readMongoReplies)
	}, func(sqlwire.Login) dbRelay {
		return dbRelay{pump: func(tap *dbTap, server io.Writer) int64 {
			var n int64
			if first != nil { // the command that asked for the sign-in goes first
				if !tap.feed(false, first) {
					return 0
				}
				if _, err := server.Write(first); err != nil {
					return 0
				}
				n = int64(len(first))
				first, req = nil, sqlwire.MongoRequest{} // not held as long as the connection lasts
			}
			return n + copyTapped(server, in, tap, false)
		}}
	})
}

// mongoPlain reads a saslStart of PLAIN: the user its payload names ([authzid] NUL user NUL password),
// the password passed over. False for another mechanism.
func mongoPlain(doc []byte) (string, bool) {
	d, err := bson.Parse(doc)
	if err != nil || d.Str("mechanism") != "PLAIN" {
		return "", false
	}
	parts := bytes.SplitN(d.Bin("payload"), []byte{0}, 3)
	if len(parts) != 3 {
		return "", true
	}
	return string(parts[1]), true
}

// ---- reading the relay

// readMongoRequests reads the client's messages: each command a statement, in its database; one that
// asks for no answer (moreToCome) found at once.
func readMongoRequests(p *pullProtocol, in io.Reader) error {
	rd := bufio.NewReaderSize(in, 64<<10)
	for {
		var h [16]byte
		if _, err := io.ReadFull(rd, h[:]); err != nil {
			return err
		}
		n := int64(int32(binary.LittleEndian.Uint32(h[:]))) - 16
		if n < 0 || n > maxMongoMessage {
			return errTooLarge
		}
		body := io.LimitReader(rd, n)
		var doc []byte
		var seqs mongoSequences
		flags := uint32(0)
		switch op := binary.LittleEndian.Uint32(h[12:]); op {
		case mongowire.OpMsg:
			var err error
			if doc, seqs, flags, err = mongoSections(body, n); err != nil {
				return err
			}
		case mongowire.OpQuery: // a hello, as drivers say their first
			b, err := mongowire.ReadGrowing(body, int(min(n, maxMongoDoc)))
			if err != nil {
				return err
			}
			if _, after, ok := bytes.Cut(b[4:], []byte{0}); ok && len(after) > 8 {
				doc = after[8:]
			}
		case mongowire.OpCompressed:
			return errCompressed
		default:
			return fmt.Errorf("an opcode %d a client does not send", op)
		}
		if _, err := io.Copy(io.Discard, body); err != nil {
			return err
		}
		if typ, v, ok := bson.Find(doc, "$db"); ok && typ == bson.TypeString {
			p.r.database = string(v[4 : len(v)-1])
		}
		text := mongoRecord(doc, seqs)
		if flags&mongoMoreToCome != 0 {
			p.r.unanswered(text)
		} else {
			p.r.statementIn([]byte(text), false, true)
		}
	}
}

// errCompressed is a message compressed, which Beacon never agreed to.
var errCompressed = errors.New("a compressed MongoDB message")

// mongoSections reads an OP_MSG after its header (n bytes): its flags, its body (at most maxMongoDoc),
// and its document sequences.
func mongoSections(body io.Reader, n int64) (doc []byte, seqs mongoSequences, flags uint32, err error) {
	var b [5]byte
	if _, err := io.ReadFull(body, b[:4]); err != nil {
		return nil, nil, 0, err
	}
	flags = binary.LittleEndian.Uint32(b[:4])
	left := n - 4
	if flags&1 != 0 {
		left -= 4 // the checksum
	}
	for left > 0 {
		if _, err := io.ReadFull(body, b[:5]); err != nil {
			return nil, nil, 0, err
		}
		size := int64(int32(binary.LittleEndian.Uint32(b[1:])))
		if size < 4 || size > left-1 {
			return nil, nil, 0, errors.New("an OP_MSG section beyond its message")
		}
		switch b[0] {
		case 0:
			if size > maxMongoDoc {
				return nil, nil, 0, errTooLarge
			}
			rest, err := mongowire.ReadGrowing(body, int(size-4))
			if err != nil {
				return nil, nil, 0, err
			}
			doc = append(b[1:5:5], rest...)
		case 1: // its identifier, then documents
			if len(seqs) == maxMongoSequences {
				return nil, nil, 0, errors.New("an OP_MSG of more document sequences than a command has")
			}
			q, err := readSequence(body, size-4)
			if err != nil {
				return nil, nil, 0, err
			}
			seqs = append(seqs, q)
		default:
			return nil, nil, 0, fmt.Errorf("an OP_MSG section of kind %d", b[0])
		}
		left -= 1 + size
	}
	return doc, seqs, flags, nil
}

// mongoSequence is a document sequence of a message, which stands for the field of its command that it is
// named after (an insert's documents, an update's updates, a delete's deletes): its first document, those
// after it as far as maxMongoSequence bytes hold them, and how many it has.
type mongoSequence struct {
	name  string
	docs  [][]byte
	count int
}

type mongoSequences []mongoSequence

const (
	maxMongoSequence  = 64 << 10 // the bytes of a sequence's documents kept beside the first
	maxMongoSequences = 16       // the sequences of one message (a bulkWrite has two)
	maxMongoField     = 256      // the length of a sequence's name
)

// readSequence reads a document sequence (n bytes): its name, its first documents, and the number of them.
func readSequence(r io.Reader, n int64) (mongoSequence, error) {
	br := bufio.NewReader(io.LimitReader(r, n))
	var q mongoSequence
	for {
		c, err := br.ReadByte()
		if err != nil {
			return q, err
		}
		if c == 0 {
			break
		}
		if len(q.name) == maxMongoField {
			return q, errors.New("a document sequence whose name does not end")
		}
		q.name += string(rune(c))
	}
	kept := 0
	for {
		var l [4]byte
		if _, err := io.ReadFull(br, l[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return q, nil
			}
			return q, err
		}
		size := int64(int32(binary.LittleEndian.Uint32(l[:])))
		if size < 5 {
			return q, errors.New("a document sequence that does not hold together")
		}
		if len(q.docs) == q.count && (q.count == 0 && size <= maxMongoDoc || kept+int(size) <= maxMongoSequence) {
			rest, err := mongowire.ReadGrowing(br, int(size-4))
			if err != nil {
				return q, err
			}
			q.docs = append(q.docs, append(l[:4:4], rest...))
			kept += int(size)
		} else if _, err := io.CopyN(io.Discard, br, size-4); err != nil {
			return q, err
		}
		q.count++
	}
}

// readMongoReplies reads the server's answers: each ends its command, saying its documents (a cursor's
// batch, or a write's n) or its error, unless more answers to the same command follow (moreToCome).
func readMongoReplies(p *pullProtocol, in io.Reader) error {
	rd := bufio.NewReaderSize(in, 64<<10)
	for {
		h, rest, err := mongowire.ReadMessage(rd, maxMongoMessage)
		if err != nil {
			return err
		}
		var doc []byte
		more := false
		switch binary.LittleEndian.Uint32(h[12:]) {
		case mongowire.OpMsg:
			flags := binary.LittleEndian.Uint32(rest)
			more = flags&mongoMoreToCome != 0
			if len(rest) > 5 && rest[4] == 0 {
				doc = rest[5:]
			}
		case mongowire.OpReply: // the answer to an OP_QUERY: its flags, cursor, start and count, then its document
			if len(rest) > 20 {
				doc = rest[20:]
			}
		case mongowire.OpCompressed:
			return errCompressed
		}
		mongoOutcome(&p.r, doc)
		if !more {
			p.r.ended()
		}
	}
}

// mongoOutcome notes what an answer says: its error (ok 0, or a write's first writeError), or its
// documents (a cursor's batch) or a write's n.
func mongoOutcome(r *dbReading, doc []byte) {
	d, err := bson.Parse(doc)
	if err != nil {
		return
	}
	failed := func(e bson.Doc) {
		r.failed(strings.TrimSpace(strconv.Itoa(int(e.Num("code"))) + " " + e.Str("codeName") + " " + cutMessage(e.Str("errmsg"))))
	}
	if d.Num("ok") != 1 {
		failed(d)
		return
	}
	if typ, v, ok := bson.Find(doc, "writeErrors"); ok && typ == bson.TypeArray {
		if _, first, ok := bson.Find(v, "0"); ok {
			if e, err := bson.Parse(first); err == nil {
				failed(e)
				return
			}
		}
	}
	if typ, cursor, ok := bson.Find(doc, "cursor"); ok && typ == bson.TypeDocument {
		for _, name := range []string{"firstBatch", "nextBatch"} {
			if t, batch, ok := bson.Find(cursor, name); ok && t == bson.TypeArray {
				k := int64(0)
				_ = bson.Each(batch, func(byte, string, []byte) bool { k++; return true })
				r.completed(k)
				return
			}
		}
	}
	if _, ok := d["n"]; ok {
		r.completed(int64(d.Num("n")))
		return
	}
	r.completed(-1)
}

// ---- the record

// mongoPlumbing are the fields of a command that a driver adds of itself: sessions, the cluster's time,
// read preferences, the API's version. The record leaves them out.
var mongoPlumbing = []string{"lsid", "$clusterTime", "txnNumber", "$readPreference", "$db", "apiVersion", "apiStrict",
	"apiDeprecationErrors", "$audit", "$client", "mayBypassWriteBlocking", "autocommit", "startTransaction", "signature"}

// mongoSignInSecrets are the fields of the commands that sign in on a connection that carry the password
// or what proves it: SASL's payload (PLAIN's holds the password as it is), MONGODB-CR's key.
var mongoSignInSecrets = map[string][]string{"saslStart": {"payload"}, "saslContinue": {"payload"}, "authenticate": {"key"}}

// mongoSecret is a field whose value looks like a secret: a password, a token, a key.
var mongoSecret = regexp.MustCompile(`(?i)(passw|^pwd$|secret|token|credential|api_?key|private_?key|access_?key)`)

// mongoRecord is a command as its record keeps it: its name and its collection (or the value its name
// has), and, for a command that reads or writes documents, its filter (find's filter, count's and
// findAndModify's query, update's and delete's q, aggregate's pipeline, distinct's key and query, the
// first of a bulkWrite's operations), the documents it writes counted and not kept; for another, its other
// fields. Values whose names look like secrets (pwd, password, token, …) are ***, and the fields drivers add
// of themselves left out. Seqs are the fields of it sent as document sequences.
func mongoRecord(doc []byte, seqs mongoSequences) string {
	var b strings.Builder
	for range bson.MaxDepth + 1 { // an explain of a command, and so on
		inner := mongoCommand(&b, doc, seqs)
		if inner == nil {
			return b.String()
		}
		doc = inner
	}
	fmt.Fprintf(&b, "[beacon: nested deeper than %d levels]", bson.MaxDepth)
	return b.String()
}

// mongoListKept is how many of an array's documents mongoCommand looks at; the rest it counts.
const mongoListKept = 16

// mongoCommand writes a command to b as mongoRecord says; of an explain, its name alone, and it returns the
// command it explains.
func mongoCommand(b *strings.Builder, doc []byte, seqs mongoSequences) (explained []byte) {
	type field struct {
		typ  byte
		name string
		v    []byte
	}
	var cmd field
	found := false
	_ = bson.Each(doc, func(typ byte, name string, v []byte) bool {
		cmd, found = field{typ, name, v}, true
		return false
	})
	if !found {
		return nil
	}
	get := func(name string) (field, bool) {
		typ, v, ok := bson.Find(doc, name)
		return field{typ, name, v}, ok
	}
	// list is a field that is an array of documents, sent in the command or as a sequence: the first of
	// them, and how many they are
	list := func(name string) (docs [][]byte, count int) {
		if f, ok := get(name); ok && f.typ == bson.TypeArray {
			_ = bson.Each(f.v, func(typ byte, _ string, v []byte) bool {
				if count < mongoListKept && typ == bson.TypeDocument {
					docs = append(docs, v)
				}
				count++
				return true
			})
		}
		for _, q := range seqs {
			if q.name == name {
				docs, count = append(docs, q.docs...), count+q.count
			}
		}
		return docs, count
	}
	b.WriteString(cmd.name)
	switch {
	case cmd.typ == bson.TypeString:
		b.WriteString(" " + string(cmd.v[4:len(cmd.v)-1]))
	case cmd.name == "explain" && cmd.typ == bson.TypeDocument:
		b.WriteByte(' ')
		return cmd.v
	case cmd.typ != bson.TypeInt32 && cmd.typ != bson.TypeDouble && cmd.typ != bson.TypeBool && cmd.typ != bson.TypeInt64:
		b.WriteString(" " + mongoJSON(cmd.typ, cmd.v))
	}
	value := func(name string) {
		if f, ok := get(name); ok {
			b.WriteString(" " + mongoJSON(f.typ, f.v))
		}
	}
	more := func(count int) {
		if count > 1 {
			fmt.Fprintf(b, " … and %d more", count-1)
		}
	}
	each := func(name, part, what string) { // the first statement's part, and how many more
		docs, count := list(name)
		if len(docs) > 0 {
			if t, q, ok := bson.Find(docs[0], part); ok {
				b.WriteString(" " + mongoJSON(t, q))
			}
			more(count)
		} else if count > 0 {
			fmt.Fprintf(b, " [%d %s]", count, what)
		}
	}
	switch cmd.name {
	case "find":
		value("filter")
	case "count", "findAndModify", "findandmodify":
		value("query")
	case "distinct":
		value("key")
		value("query")
	case "aggregate":
		value("pipeline")
	case "update":
		each("updates", "q", "updates")
	case "delete":
		each("deletes", "q", "deletes")
	case "insert":
		_, k := list("documents")
		fmt.Fprintf(b, " [%d documents]", k)
	case "bulkWrite": // operations on the namespaces of nsInfo, by their place in it
		spaces, _ := list("nsInfo")
		for _, ns := range spaces {
			if t, v, ok := bson.Find(ns, "ns"); ok && t == bson.TypeString && b.Len() <= maxStatement {
				b.WriteString(" " + string(v[4:len(v)-1]))
			}
		}
		ops, count := list("ops")
		if len(ops) > 0 {
			var op [][]byte
			_ = bson.Each(ops[0], func(typ byte, name string, v []byte) bool {
				if name == "document" || name == "updateMods" { // what it writes
					op = append(op, bson.String(name, fmt.Sprintf("[%d bytes]", len(v))))
				} else {
					op = append(op, bson.Elem(typ, name, v))
				}
				return true
			})
			b.WriteString(" " + mongoJSON(bson.TypeDocument, bson.Document(op...)))
			more(count)
		}
	case "getMore", "killCursors":
		if f, ok := get("collection"); ok && f.typ == bson.TypeString {
			b.WriteString(" " + string(f.v[4:len(f.v)-1]))
		}
	default:
		var rest [][]byte
		first := true
		_ = bson.Each(doc, func(typ byte, name string, v []byte) bool {
			switch {
			case first:
				first = false
			case slices.Contains(mongoPlumbing, name):
			case slices.Contains(mongoSignInSecrets[cmd.name], name):
				rest = append(rest, bson.String(name, "***"))
			default:
				rest = append(rest, bson.Elem(typ, name, v))
			}
			return true
		})
		for _, q := range seqs {
			rest = append(rest, bson.String(q.name, fmt.Sprintf("[%d documents]", q.count)))
		}
		if len(rest) > 0 {
			b.WriteString(" " + mongoJSON(bson.TypeDocument, bson.Document(rest...)))
		}
	}
	return nil
}

// maxMongoJSON is the largest value written as JSON: a larger one's JSON is over maxStatement, and taking
// the secrets out of it costs its size again for each level it is nested.
const maxMongoJSON = 16 * maxStatement

// mongoJSON is a value as relaxed Extended JSON, its fields that look like secrets ***, at most
// maxStatement bytes (beyond, its size).
func mongoJSON(typ byte, v []byte) string {
	if len(v) > maxMongoJSON {
		return fmt.Sprintf("[%d bytes of BSON]", len(v))
	}
	if typ == bson.TypeDocument || typ == bson.TypeArray {
		v = redactBSON(v, 0)
	}
	var b bytes.Buffer
	if err := bson.RelaxedValue(&b, typ, v, maxStatement); err != nil {
		return fmt.Sprintf("[%d bytes of BSON]", len(v))
	}
	return b.String()
}

// redactBSON is a document (or array) with the values of its fields that look like secrets, at any
// depth, the string ***.
func redactBSON(doc []byte, depth int) []byte {
	if depth > bson.MaxDepth {
		return doc
	}
	var out [][]byte
	changed := false
	err := bson.Each(doc, func(typ byte, name string, v []byte) bool {
		switch {
		case mongoSecret.MatchString(name):
			out = append(out, bson.String(name, "***"))
			changed = true
		case typ == bson.TypeDocument || typ == bson.TypeArray:
			r := redactBSON(v, depth+1)
			changed = changed || !bytes.Equal(r, v)
			out = append(out, bson.Elem(typ, name, r))
		default:
			out = append(out, bson.Elem(typ, name, v))
		}
		return true
	})
	if err != nil || !changed {
		return doc
	}
	return bson.Document(out...)
}
