package wiretest

import (
	"bytes"
	"crypto/md5"  //nolint:gosec // G501: MongoDB's SCRAM-SHA-1, by definition
	"crypto/sha1" //nolint:gosec // G505: MongoDB's SCRAM-SHA-1, by definition
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bson"
	"github.com/openlinkos/beacon/internal/scram/scramtest"
)

// Mongo is a fake MongoDB server (7.0, wire version 21) wanting user, defined in admin, with password,
// with SCRAM-SHA-256 and SCRAM-SHA-1, over TLS from the start when cfg is given. It answers hello and
// isMaster (OP_QUERY and OP_MSG; a hello whose client metadata has no driver's name and version or no
// os's type fails, and so does a second hello that names its client, as MongoDB's do; an
// awaited hello that allows it, exhaustAllowed with maxAwaitTimeMS, streamed every 100 ms at most), the
// SASL conversation, buildInfo and ping without a sign-in, and after it: find (on "orders", three
// documents; on "big", the first 101 of 150 and a cursor left open; on another collection,
// NamespaceNotFound), insert (n, from the body or a document sequence), update, delete, createUser,
// killCursors and endSessions. Saw notes each sign-in ("signed in USER MECHANISM"), each hello's
// asking for compression or a user's mechanisms, and each command after the sign-in, as JSON.
func Mongo(t *testing.T, user, password string, cfg *tls.Config) *Server {
	t.Helper()
	return serve(t, cfg, true, func(s *Server, c net.Conn) { mongoConn(s, c, user, password) })
}

func mongoReadMsg(c net.Conn) (h [16]byte, flags uint32, doc []byte, seqs int, query bool, err error) {
	if _, err = io.ReadFull(c, h[:]); err != nil {
		return
	}
	b := make([]byte, binary.LittleEndian.Uint32(h[:])-16)
	if _, err = io.ReadFull(c, b); err != nil {
		return
	}
	if binary.LittleEndian.Uint32(h[12:]) == 2004 { // OP_QUERY: flags, collection, skip, return, query
		_, after, _ := strings.Cut(string(b[4:]), "\x00")
		return h, 0, []byte(after[8:]), 0, true, nil
	}
	flags, b = binary.LittleEndian.Uint32(b), b[4:]
	for len(b) > 0 {
		kind := b[0]
		n := int(binary.LittleEndian.Uint32(b[1:]))
		if kind == 0 {
			doc = b[1 : 1+n]
		} else {
			_, docs, _ := strings.Cut(string(b[5:1+n]), "\x00")
			for len(docs) >= 4 {
				seqs++
				docs = docs[binary.LittleEndian.Uint32([]byte(docs[:4])):]
			}
		}
		b = b[1+n:]
	}
	return h, flags, doc, seqs, false, nil
}

func mongoWrite(c net.Conn, h [16]byte, query bool, doc []byte) error {
	var out []byte
	if query {
		out = binary.LittleEndian.AppendUint32(nil, uint32(16+20+len(doc)))
		out = binary.LittleEndian.AppendUint32(out, 9)
		out = append(out, h[4:8]...)
		out = binary.LittleEndian.AppendUint32(out, 1)
		out = append(out, make([]byte, 16)...)         // flags, cursor, starting from
		out = binary.LittleEndian.AppendUint32(out, 1) // one document
	} else {
		out = binary.LittleEndian.AppendUint32(nil, uint32(16+5+len(doc)))
		out = binary.LittleEndian.AppendUint32(out, 9)
		out = append(out, h[4:8]...)
		out = binary.LittleEndian.AppendUint32(out, 2013)
		out = append(binary.LittleEndian.AppendUint32(out, 0), 0)
	}
	_, err := c.Write(append(out, doc...))
	return err
}

func mongoFail(code int32, name, msg string) []byte {
	return bson.Document(bson.Double("ok", 0), bson.String("errmsg", msg), bson.Int32("code", code), bson.String("codeName", name))
}

func mongoOrder(i int) []byte {
	oid := make([]byte, 12)
	oid[11] = byte(i)
	return bson.Document(bson.Elem(bson.TypeObjectID, "_id", oid), bson.Int32("n", int32(i)), bson.String("state", "open"),
		bson.Elem(bson.TypeDateTime, "at", binary.LittleEndian.AppendUint64(nil, uint64(1733563800000+int64(i)))))
}

func mongoBatch(name, ns string, id int64, docs [][]byte) []byte {
	var elems [][]byte
	for i, d := range docs {
		elems = append(elems, bson.Elem(bson.TypeDocument, itoa(i), d))
	}
	cursor := bson.Document(bson.Elem(bson.TypeArray, name, bson.Document(elems...)), bson.Int64("id", id), bson.String("ns", ns))
	return bson.Document(bson.Elem(bson.TypeDocument, "cursor", cursor), bson.Double("ok", 1))
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return itoa(i/10) + string(rune('0'+i%10))
}

func mongoConn(s *Server, c net.Conn, user, password string) {
	var sc *scramtest.Server
	mech := ""
	signedIn, helloed := false, false
	for {
		h, flags, doc, seqs, query, err := mongoReadMsg(c)
		if err != nil {
			return
		}
		cmd, err := bson.Parse(doc)
		if err != nil {
			return
		}
		name := ""
		_ = bson.Each(doc, func(_ byte, n string, _ []byte) bool { name = n; return false })
		db := cmd.Str("$db")
		var answer []byte
		switch {
		case name == "hello" || name == "isMaster" || name == "ismaster":
			typ, meta, ok := bson.Find(doc, "client")
			if ok && helloed {
				answer = mongoFail(186, "ClientMetadataCannotBeMutated", "The client metadata document may only be sent in the first hello")
				break
			}
			if ok && !mongoClientMeta(typ, meta) {
				answer = mongoFail(183, "ClientMetadataMissingField", "Missing required sub-document 'driver' in the client metadata document")
				break
			}
			helloed = true
			fields := [][]byte{bson.Bool("isWritablePrimary", true), bson.Bool("ismaster", true), bson.Int32("maxWireVersion", 21),
				bson.Int32("minWireVersion", 0), bson.Int32("maxBsonObjectSize", 16<<20), bson.Int32("connectionId", 7)}
			if _, _, ok := bson.Find(doc, "compression"); ok {
				s.note("hello asked for compression")
				fields = append(fields, bson.Elem(bson.TypeArray, "compression", bson.Document(bson.String("0", "zlib"))))
			}
			if asked := cmd.Str("saslSupportedMechs"); asked != "" {
				s.note("hello asked the mechanisms of " + asked)
				if asked == "admin."+user {
					fields = append(fields, bson.Elem(bson.TypeArray, "saslSupportedMechs",
						bson.Document(bson.String("0", "SCRAM-SHA-1"), bson.String("1", "SCRAM-SHA-256"))))
				}
			}
			answer = bson.Document(append(fields, bson.Double("ok", 1))...)
		case name == "saslStart":
			mech = cmd.Str("mechanism")
			pw := password
			hash := sha256.New
			if mech == "SCRAM-SHA-1" {
				sum := md5.Sum([]byte(user + ":mongo:" + password)) //nolint:gosec // G401: as above
				pw, hash = hex.EncodeToString(sum[:]), sha1.New
			}
			sc = scramtest.NewServer(hash, user, pw)
			first, ok := sc.First(string(cmd.Bin("payload")))
			if db != "admin" || !ok || mech != "SCRAM-SHA-256" && mech != "SCRAM-SHA-1" {
				answer = mongoFail(18, "AuthenticationFailed", "Authentication failed.")
				break
			}
			answer = bson.Document(bson.Int32("conversationId", 1), bson.Bool("done", false), bson.Binary("payload", []byte(first)), bson.Double("ok", 1))
		case name == "saslContinue":
			if sc == nil || !sc.Started() {
				answer = mongoFail(17, "ProtocolError", "no conversation")
				break
			}
			final, ok := sc.Final(string(cmd.Bin("payload")))
			if !ok {
				answer = mongoFail(18, "AuthenticationFailed", "Authentication failed.")
				break
			}
			signedIn = true
			s.note("signed in " + user + " " + mech)
			answer = bson.Document(bson.Int32("conversationId", 1), bson.Bool("done", true), bson.Binary("payload", []byte(final)), bson.Double("ok", 1))
		case name == "buildInfo" || name == "buildinfo":
			answer = bson.Document(bson.String("version", "7.0.5"), bson.Double("ok", 1))
		case name == "ping":
			answer = bson.Document(bson.Double("ok", 1))
		case !signedIn:
			answer = mongoFail(13, "Unauthorized", "command "+name+" requires authentication")
		default:
			var j bytes.Buffer
			_ = bson.AppendJSON(&j, bson.TypeDocument, doc, 1<<20)
			s.note(j.String())
			switch name {
			case "find":
				switch cmd.Str("find") {
				case "orders":
					answer = mongoBatch("firstBatch", db+".orders", 0, [][]byte{mongoOrder(1), mongoOrder(2), mongoOrder(3)})
				case "big":
					var docs [][]byte
					for i := range 101 {
						docs = append(docs, mongoOrder(i))
					}
					answer = mongoBatch("firstBatch", db+".big", 42, docs)
				default:
					answer = mongoFail(26, "NamespaceNotFound", "ns does not exist: "+db+"."+cmd.Str("find"))
				}
			case "insert":
				n := seqs
				if _, docs, ok := bson.Find(doc, "documents"); ok {
					_ = bson.Each(docs, func(byte, string, []byte) bool { n++; return true })
				}
				answer = bson.Document(bson.Int32("n", int32(n)), bson.Double("ok", 1))
			case "update":
				answer = bson.Document(bson.Int32("n", 1), bson.Int32("nModified", 1), bson.Double("ok", 1))
			case "delete":
				answer = bson.Document(bson.Int32("n", 2), bson.Double("ok", 1))
			case "createUser", "endSessions":
				answer = bson.Document(bson.Double("ok", 1))
			case "killCursors":
				answer = bson.Document(bson.Elem(bson.TypeArray, "cursorsKilled", bson.Document(bson.Int64("0", 42))), bson.Double("ok", 1))
			default:
				answer = mongoFail(59, "CommandNotFound", "no such command: '"+name+"'")
			}
		}
		if (name == "hello" || name == "isMaster") && flags&mongoExhaustAllowed != 0 && cmd.Num("maxAwaitTimeMS") > 0 {
			mongoStream(s, c, h, answer, time.Duration(min(cmd.Num("maxAwaitTimeMS"), 100))*time.Millisecond)
			return
		}
		if mongoWrite(c, h, query, answer) != nil {
			return
		}
	}
}

// mongoClientMeta reports whether a hello's client metadata holds what MongoDB requires of it: driver's
// name and version, and os's type.
func mongoClientMeta(typ byte, meta []byte) bool {
	if typ != bson.TypeDocument {
		return false
	}
	_, driver, ok := bson.Find(meta, "driver")
	_, os, ok2 := bson.Find(meta, "os")
	if !ok || !ok2 {
		return false
	}
	d, err := bson.Parse(driver)
	o, err2 := bson.Parse(os)
	return err == nil && err2 == nil && d.Str("name") != "" && d.Str("version") != "" && o.Str("type") != ""
}

// mongoExhaustAllowed is OP_MSG's flag by which a client lets the server stream its answers.
const mongoExhaustAllowed = 1 << 16

// mongoStream answers an awaited hello that lets the server stream, as MongoDB 4.4 and later do: after
// each wait, the answer again, flagged moreToCome and answering the one before it, until the client hangs
// up. A driver's watching connection sends nothing else.
func mongoStream(s *Server, c net.Conn, h [16]byte, answer []byte, wait time.Duration) {
	s.note("hello streamed")
	to := binary.LittleEndian.Uint32(h[4:])
	for id := uint32(100); ; id++ {
		time.Sleep(wait)
		out := binary.LittleEndian.AppendUint32(nil, uint32(16+5+len(answer)))
		out = binary.LittleEndian.AppendUint32(out, id)
		out = binary.LittleEndian.AppendUint32(out, to)
		out = binary.LittleEndian.AppendUint32(out, 2013)
		out = append(binary.LittleEndian.AppendUint32(out, 2), 0) // moreToCome
		if _, err := c.Write(append(out, answer...)); err != nil {
			return
		}
		to = id
	}
}
