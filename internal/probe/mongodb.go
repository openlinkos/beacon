package probe

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/md5"  //nolint:gosec // G501: MongoDB's SCRAM-SHA-1 hashes the password with MD5 first, by definition
	"crypto/sha1" //nolint:gosec // G505: SCRAM-SHA-1, which servers without SCRAM-SHA-256 for a user speak
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/scram"
)

// ---- mongodb

// MongoDB's wire protocol: one OP_MSG out, one back, and a BSON document each way. hello needs no
// sign-in. A server older than 4.4.2 does not know hello; the probe then asks isMaster, its older name.
//
// With a username, hello also asks which SASL mechanisms the user has (saslSupportedMechs), and the
// probe signs in with SCRAM-SHA-256 when it is among them, SCRAM-SHA-1 otherwise (or when the server,
// older than 4.0, does not say), through saslStart and saslContinue against the auth source, checking
// the server's signature. With a command, a JSON object written to BSON in its own order (the command's
// name is its first key), the probe runs it on the database and wants ok: 1; a JSON query then follows
// its path through the reply's BSON (or hello's, without a command) and compares what it finds, as a
// JSON query of an HTTP body does. The reply is read as it comes, up to 16 MiB, as large as MongoDB
// makes a document; the replies to hello and the sign-in, up to the 256 KiB of any service message. A
// document or an array the query compares is written as JSON up to 1 MiB, no more.
//
// Failures: auth when hello or the command needs a sign-in, or the sign-in is refused (or the server
// does not prove that it knows the password too); banner when the server is not the writable primary
// asked for, or the command fails (ok 0, with what the server said); json_query when the query does not
// hold; protocol when what answers is not MongoDB, or its BSON does not hold together. The password is
// never in a failure.

const (
	opMsg              = 2013
	mongoNoSuchCommand = 59
	maxMongoCommand    = 16 << 10            // the longest command a module gives, as JSON
	maxMongoReply      = 16<<20 + 16<<10 + 5 // MongoDB's largest document, with a reply's headroom over it, and the OP_MSG's own fields
	maxBSONDepth       = 100                 // as deep as MongoDB nests documents
	maxJSONText        = 1 << 20             // a value a JSON query compares, written as JSON: a part of a large reply
	mongoAdmin         = "admin"
)

func (m *MongoDBModule) check() error {
	m.command = nil
	switch {
	case !oneLine(m.Username, 1024):
		return errors.New("mongodb.username: at most 1024 bytes, on one line")
	case m.PasswordFile != "" && m.Username == "":
		return errors.New("mongodb: a password file needs a username")
	case m.AuthSource != "" && m.Username == "":
		return errors.New("mongodb.auth_source is the database the username signs in to: it needs a username")
	case m.AuthSource != "" && !mongoDatabase(m.AuthSource):
		return fmt.Errorf("mongodb.auth_source: %q is not a database's name", m.AuthSource)
	case m.Database != "" && !mongoDatabase(m.Database):
		return fmt.Errorf("mongodb.database: %q is not a database's name", m.Database)
	case m.Database != "" && m.Command == "":
		return errors.New("mongodb.database is where the command runs: it needs a command")
	case len(m.Command) > maxMongoCommand:
		return fmt.Errorf("mongodb.command: at most %d bytes", maxMongoCommand)
	}
	if m.Command != "" {
		b, err := mongoCommandBSON(m.Command)
		if err != nil {
			return fmt.Errorf("mongodb.command: %w", err)
		}
		m.command = b
	}
	if q := m.JSONQuery; q != nil {
		if q.Operator == "" {
			q.Operator = "=="
		}
		if !slices.Contains(JSONOperators, q.Operator) {
			return fmt.Errorf("mongodb.json_query.operator must be one of %s, not %q", strings.Join(JSONOperators, " "), q.Operator)
		}
		if _, err := parseJSONPath(q.Path); err != nil {
			return fmt.Errorf("mongodb.json_query.path %q: %w", q.Path, err)
		}
	}
	return nil
}

// mongoDatabase reports whether s may name a MongoDB database: 1 to 63 bytes, without spaces, dots,
// slashes, quotes or $*<>:|?.
func mongoDatabase(s string) bool {
	return s != "" && len(s) < 64 && !strings.ContainsAny(s, "/\\. \"$*<>:|?") && !strings.ContainsFunc(s, isControl)
}

func (p *Prober) mongodb(ctx context.Context, m MongoDBModule, target string) Result {
	password, err := p.secret("mongodb.password_file", m.PasswordFile)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	if m.Command != "" && m.command == nil { // a module not made by check
		if m.command, err = mongoCommandBSON(m.Command); err != nil {
			return fail(ReasonConfig, configError("mongodb.command: %v", err))
		}
	}
	source := cmp.Or(m.AuthSource, mongoAdmin)
	return p.serviceRun(ctx, m.IPConfig, m.ServiceTLS, target, "27017", func(conn net.Conn, _ *Result) error {
		c := &mongoConn{conn: conn, rd: bufio.NewReader(conn)}
		var asked []byte
		if m.Username != "" {
			asked = bsonString("saslSupportedMechs", source+"."+m.Username)
		}
		raw, doc, err := c.run(bsonDocument(bsonInt32("hello", 1), asked), mongoAdmin, maxServiceMessage)
		if err == nil && doc.num("ok") != 1 && doc.num("code") == mongoNoSuchCommand {
			raw, doc, err = c.run(bsonDocument(bsonInt32("isMaster", 1), asked), mongoAdmin, maxServiceMessage)
		}
		switch {
		case err != nil:
			return err
		case doc.num("ok") != 1:
			if code := doc.num("code"); code == 13 || code == 18 { // Unauthorized, AuthenticationFailed
				return authError("hello: %.200s", doc.str("errmsg"))
			}
			return answerError("hello: ok %v, %.200s", doc.num("ok"), doc.str("errmsg"))
		case m.RequirePrimary && !doc.flag("isWritablePrimary") && !doc.flag("ismaster"):
			return answerError("not a writable primary (replica set %q)", doc.str("setName"))
		}
		if m.Username != "" {
			if err := c.signIn(mongoMechanism(raw, doc), source, m.Username, password); err != nil {
				return err
			}
		}
		if m.command != nil {
			if raw, doc, err = c.run(m.command, cmp.Or(m.Database, mongoAdmin), maxMongoReply); err != nil {
				return err
			}
			if doc.num("ok") != 1 {
				what := strings.TrimSpace(doc.str("codeName") + " " + doc.str("errmsg"))
				if code := doc.num("code"); code == 13 || code == 18 {
					return authError("the command: %.200s", what)
				}
				return answerError("the command failed: ok %v, %.200s", doc.num("ok"), what)
			}
		}
		if q := m.JSONQuery; q != nil {
			if err := bsonQuery(q, raw); err != nil {
				return &stepError{ReasonJSON, err}
			}
		}
		return nil
	})
}

// mongoMechanism is the SCRAM mechanism to sign in with: SCRAM-SHA-256 when hello says the user has
// it, or says nothing of the user on a server that speaks it (4.0, wire version 7, or later);
// SCRAM-SHA-1 otherwise.
func mongoMechanism(hello []byte, doc bsonDoc) string {
	typ, mechs, found, _ := bsonLookup(hello, []pathStep{{key: "saslSupportedMechs"}})
	if !found || typ != 0x04 {
		if doc.num("maxWireVersion") >= 7 {
			return "SCRAM-SHA-256"
		}
		return "SCRAM-SHA-1"
	}
	mech := "SCRAM-SHA-1"
	_ = bsonEach(mechs, func(typ byte, _ string, v []byte) bool {
		if typ == 0x02 && string(v[4:len(v)-1]) == "SCRAM-SHA-256" {
			mech = "SCRAM-SHA-256"
			return false
		}
		return true
	})
	return mech
}

// mongoConn is a connection to a MongoDB server.
type mongoConn struct {
	conn net.Conn
	rd   *bufio.Reader
	id   int32
}

// run sends cmd, a BSON document, as a command on database db, and reads the answer's document, of at
// most limit bytes: as it is, and its top-level fields.
func (c *mongoConn) run(cmd []byte, db string, limit int) ([]byte, bsonDoc, error) {
	body := append(slices.Clone(cmd[:len(cmd)-1]), bsonString("$db", db)...)
	body = append(body, 0)
	binary.LittleEndian.PutUint32(body, uint32(len(body)))
	c.id++
	msg := binary.LittleEndian.AppendUint32(nil, uint32(16+4+1+len(body)))
	msg = binary.LittleEndian.AppendUint32(msg, uint32(c.id))
	msg = binary.LittleEndian.AppendUint32(msg, 0)
	msg = binary.LittleEndian.AppendUint32(msg, opMsg)
	msg = binary.LittleEndian.AppendUint32(msg, 0) // flags
	msg = append(append(msg, 0), body...)          // section kind 0: the body
	if _, err := c.conn.Write(msg); err != nil {
		return nil, nil, err
	}
	var h [16]byte
	if _, err := io.ReadFull(c.rd, h[:]); err != nil {
		return nil, nil, err
	}
	n, op := int(binary.LittleEndian.Uint32(h[:])), binary.LittleEndian.Uint32(h[12:])
	if n < 16+4+1+5 || n > 16+limit || op != opMsg {
		return nil, nil, protocolError("not a MongoDB message (length %d, op %d)", n, op)
	}
	rest, err := readGrowing(c.rd, n-16)
	if err != nil {
		return nil, nil, err
	}
	if rest[4] != 0 {
		return nil, nil, protocolError("a MongoDB answer without a body section")
	}
	raw := rest[5:]
	if size := int(binary.LittleEndian.Uint32(raw)); size >= 5 && size <= len(raw) {
		raw = raw[:size]
	}
	doc, err := parseBSON(raw)
	if err != nil {
		return nil, nil, err
	}
	return raw, doc, nil
}

// readGrowing reads n bytes, its buffer growing as they come rather than all at once, so that a length
// a server gives costs memory only once it sends that much.
func readGrowing(r io.Reader, n int) ([]byte, error) {
	buf := make([]byte, 0, min(n, 64<<10))
	for len(buf) < n {
		if len(buf) == cap(buf) {
			buf = append(make([]byte, 0, min(n, 2*cap(buf))), buf...)
		}
		k, err := r.Read(buf[len(buf):min(n, cap(buf))])
		buf = buf[:len(buf)+k]
		if err != nil && len(buf) < n {
			if errors.Is(err, io.EOF) {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}
	return buf, nil
}

// signIn signs in as user to the database source with SCRAM (mech SCRAM-SHA-256 or SCRAM-SHA-1).
func (c *mongoConn) signIn(mech, source, user, password string) error {
	sc := scram.New(sha256.New, user, password)
	if mech == "SCRAM-SHA-1" {
		sum := md5.Sum([]byte(user + ":mongo:" + password)) //nolint:gosec // G401: MongoDB's SCRAM-SHA-1, as above
		sc = scram.New(sha1.New, user, hex.EncodeToString(sum[:]))
	}
	options := bsonElem(0x03, "options", bsonDocument(bsonBool("skipEmptyExchange", true)))
	_, doc, err := c.run(bsonDocument(bsonInt32("saslStart", 1), bsonString("mechanism", mech), bsonBinary("payload", []byte(sc.First())),
		bsonInt32("autoAuthorize", 1), options), source, maxServiceMessage)
	if err == nil {
		err = mongoSASLError(mech, doc)
	}
	if err != nil {
		return err
	}
	conversation := int32(doc.num("conversationId"))
	final, err := sc.Final(string(doc.bin("payload")))
	if err != nil {
		return scramError(err)
	}
	cont := func(payload string) (bsonDoc, error) {
		_, doc, err := c.run(bsonDocument(bsonInt32("saslContinue", 1), bsonInt32("conversationId", conversation),
			bsonBinary("payload", []byte(payload))), source, maxServiceMessage)
		if err == nil {
			err = mongoSASLError(mech, doc)
		}
		return doc, err
	}
	if doc, err = cont(final); err != nil {
		return err
	}
	if err := sc.Verify(string(doc.bin("payload"))); err != nil {
		return scramError(err)
	}
	for range 2 { // a server that does not skip the empty exchange wants one more message
		if doc.flag("done") {
			return nil
		}
		if doc, err = cont(""); err != nil {
			return err
		}
	}
	if !doc.flag("done") {
		return protocolError("%s: the server does not end the conversation", mech)
	}
	return nil
}

// mongoSASLError is the failure of a SASL step: auth, with what the server said.
func mongoSASLError(mech string, doc bsonDoc) error {
	if doc.num("ok") == 1 {
		return nil
	}
	return authError("%s: %.200s", mech, strings.TrimSpace(doc.str("codeName")+" "+doc.str("errmsg")))
}

// ---- BSON

func bsonDocument(elems ...[]byte) []byte {
	body := bytes.Join(elems, nil)
	out := binary.LittleEndian.AppendUint32(nil, uint32(4+len(body)+1))
	return append(append(out, body...), 0)
}

func bsonElem(typ byte, name string, payload []byte) []byte {
	return append(append(append([]byte{typ}, name...), 0), payload...)
}

func bsonInt32(name string, v int32) []byte {
	return bsonElem(0x10, name, binary.LittleEndian.AppendUint32(nil, uint32(v)))
}

func bsonString(name, v string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(v)+1))
	return bsonElem(0x02, name, append(append(b, v...), 0))
}

func bsonBool(name string, v bool) []byte {
	b := byte(0)
	if v {
		b = 1
	}
	return bsonElem(0x08, name, []byte{b})
}

func bsonBinary(name string, v []byte) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(v)))
	return bsonElem(0x05, name, append(append(b, 0), v...))
}

// bsonDoc is a document's top-level fields: numbers as float64, strings, booleans and binary data;
// other values are skipped.
type bsonDoc map[string]any

func (d bsonDoc) num(k string) float64 {
	v, _ := d[k].(float64)
	return v
}

func (d bsonDoc) str(k string) string {
	v, _ := d[k].(string)
	return v
}

func (d bsonDoc) flag(k string) bool {
	v, _ := d[k].(bool)
	return v
}

func (d bsonDoc) bin(k string) []byte {
	v, _ := d[k].([]byte)
	return v
}

// bsonFixed are the sizes of the BSON types of a fixed size.
var bsonFixed = map[byte]int{0x01: 8, 0x06: 0, 0x07: 12, 0x08: 1, 0x09: 8, 0x0a: 0, 0x10: 4, 0x11: 8, 0x12: 8, 0x13: 16, 0x7f: 0, 0xff: 0}

// errBSON is a document that does not hold together.
var errBSON = protocolError("an unreadable BSON document")

// bsonEach calls f with each element of a document, in order: its type, its name and its value's
// bytes, each of the size its type says (a string's NUL-terminated, a document's own length); f returns
// false to stop. A document that does not hold together is an error, a protocol failure.
func bsonEach(b []byte, f func(typ byte, name string, v []byte) bool) error {
	if len(b) < 5 {
		return errBSON
	}
	n := int(binary.LittleEndian.Uint32(b))
	if n < 5 || n > len(b) || b[n-1] != 0 {
		return errBSON
	}
	b = b[4 : n-1]
	for len(b) > 0 {
		typ := b[0]
		end := bytes.IndexByte(b[1:], 0)
		if end < 0 {
			return errBSON
		}
		name, v := string(b[1:1+end]), b[2+end:]
		size, fixed := bsonFixed[typ]
		if !fixed {
			if len(v) < 4 {
				return errBSON
			}
			l := int(int32(binary.LittleEndian.Uint32(v)))
			switch typ {
			case 0x02, 0x0d, 0x0e: // string, JavaScript, symbol
				if l < 1 || 4+l > len(v) || v[3+l] != 0 {
					return errBSON
				}
				size = 4 + l
			case 0x03, 0x04, 0x0f: // document, array, code with scope
				if l < 5 {
					return errBSON
				}
				size = l
			case 0x05: // binary
				size = 4 + 1 + l
			case 0x0c: // DB pointer
				if l < 1 {
					return errBSON
				}
				size = 4 + l + 12
			case 0x0b: // regular expression: two C strings
				first := bytes.IndexByte(v, 0)
				second := -1
				if first >= 0 {
					second = bytes.IndexByte(v[first+1:], 0)
				}
				if second < 0 {
					return errBSON
				}
				size = first + 1 + second + 1
			default:
				return protocolError("an unknown BSON type 0x%02x", typ)
			}
		}
		if size < 0 || size > len(v) {
			return errBSON
		}
		if !f(typ, name, v[:size]) {
			return nil
		}
		b = v[size:]
	}
	return nil
}

// parseBSON reads a document's top-level fields.
func parseBSON(b []byte) (bsonDoc, error) {
	d := bsonDoc{}
	err := bsonEach(b, func(typ byte, name string, v []byte) bool {
		switch typ {
		case 0x01:
			d[name] = math.Float64frombits(binary.LittleEndian.Uint64(v))
		case 0x10:
			d[name] = float64(int32(binary.LittleEndian.Uint32(v)))
		case 0x12:
			d[name] = float64(int64(binary.LittleEndian.Uint64(v)))
		case 0x08:
			d[name] = v[0] == 1
		case 0x02:
			d[name] = string(v[4 : len(v)-1])
		case 0x05:
			d[name] = v[5:]
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	return d, nil
}

// bsonLookup follows a JSON path's steps through a document: the value's type and bytes, or found
// false. A key steps into a document, an index into an array.
func bsonLookup(doc []byte, steps []pathStep) (typ byte, v []byte, found bool, err error) {
	typ, v = 0x03, doc
	for _, s := range steps {
		if (typ != 0x03 || s.isIdx) && (typ != 0x04 || !s.isIdx) {
			return 0, nil, false, nil
		}
		found, i := false, 0
		err := bsonEach(v, func(t byte, name string, val []byte) bool {
			if s.isIdx && i == s.index || !s.isIdx && name == s.key {
				typ, v, found = t, val, true
				return false
			}
			i++
			return true
		})
		if err != nil || !found {
			return 0, nil, false, err
		}
	}
	return typ, v, true, nil
}

// bsonQuery checks a JSON query of a document: the value at the path, compared as a JSON query of a
// body compares it.
func bsonQuery(q *JSONQuery, doc []byte) error {
	steps, err := parseJSONPath(q.Path)
	if err != nil {
		return err
	}
	typ, v, found, err := bsonLookup(doc, steps)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%s: not found", q.Path)
	}
	got, err := bsonText(typ, v)
	if err != nil {
		return err
	}
	if compare(got, q.Operator, q.Value) {
		return nil
	}
	shown := got
	if len(shown) > 100 {
		shown = shown[:100] + "…"
	}
	return fmt.Errorf("%s is %s, expected %s %s", q.Path, shown, q.Operator, q.Value)
}

// bsonText is a value as a JSON query compares it: a string as it is, a number as a number, anything
// else as JSON.
func bsonText(typ byte, v []byte) (string, error) {
	switch typ {
	case 0x02:
		return string(v[4 : len(v)-1]), nil
	case 0x10:
		return strconv.FormatInt(int64(int32(binary.LittleEndian.Uint32(v))), 10), nil
	case 0x12:
		return strconv.FormatInt(int64(binary.LittleEndian.Uint64(v)), 10), nil
	case 0x01:
		return strconv.FormatFloat(math.Float64frombits(binary.LittleEndian.Uint64(v)), 'f', -1, 64), nil
	}
	var b bytes.Buffer
	if err := bsonJSON(&b, typ, v, 0); err != nil {
		return "", err
	}
	var s string // a value written as a JSON string (a date, an ObjectId, …) is that string
	if typ != 0x03 && typ != 0x04 && json.Unmarshal(b.Bytes(), &s) == nil {
		return s, nil
	}
	return b.String(), nil
}

// bsonToJSON writes a BSON document as JSON: documents, arrays, strings, numbers, booleans and null as
// themselves, an ObjectId in hex, a date in RFC 3339, binary data in base64, a timestamp as its t and i,
// a decimal128 as its string, a regular expression as /pattern/flags.
func bsonToJSON(doc []byte) ([]byte, error) {
	var b bytes.Buffer
	if err := bsonJSON(&b, 0x03, doc, 0); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func bsonJSON(w *bytes.Buffer, typ byte, v []byte, depth int) error {
	if w.Len() > maxJSONText || typ != 0x03 && typ != 0x04 && len(v) > maxJSONText {
		return fmt.Errorf("the value is over %d KiB as JSON: query a part of it", maxJSONText>>10)
	}
	quote := func(s string) {
		q, _ := json.Marshal(s)
		w.Write(q)
	}
	switch typ {
	case 0x01:
		switch f := math.Float64frombits(binary.LittleEndian.Uint64(v)); {
		case math.IsNaN(f):
			quote("NaN")
		case math.IsInf(f, 0):
			quote(strings.Replace(strconv.FormatFloat(f, 'g', -1, 64), "Inf", "Infinity", 1)) // as Extended JSON writes them
		default:
			q, _ := json.Marshal(f)
			w.Write(q)
		}
	case 0x02, 0x0d, 0x0e:
		quote(string(v[4 : len(v)-1]))
	case 0x03, 0x04:
		if depth >= maxBSONDepth {
			return protocolError("BSON nested deeper than %d", maxBSONDepth)
		}
		open, end := byte('{'), byte('}')
		if typ == 0x04 {
			open, end = '[', ']'
		}
		w.WriteByte(open)
		first := true
		var inner error
		err := bsonEach(v, func(t byte, name string, val []byte) bool {
			if !first {
				w.WriteByte(',')
			}
			first = false
			if typ == 0x03 {
				quote(name)
				w.WriteByte(':')
			}
			inner = bsonJSON(w, t, val, depth+1)
			return inner == nil
		})
		if err = errors.Join(err, inner); err != nil {
			return err
		}
		w.WriteByte(end)
	case 0x05:
		quote(base64.StdEncoding.EncodeToString(v[5:]))
	case 0x07:
		quote(hex.EncodeToString(v))
	case 0x08:
		w.WriteString(strconv.FormatBool(v[0] != 0))
	case 0x09:
		quote(time.UnixMilli(int64(binary.LittleEndian.Uint64(v))).UTC().Format(time.RFC3339Nano))
	case 0x0b:
		pattern, flags, _ := strings.Cut(string(v[:len(v)-1]), "\x00")
		quote("/" + pattern + "/" + flags)
	case 0x0c:
		quote(string(v[4 : 4+int(binary.LittleEndian.Uint32(v))-1]))
	case 0x10:
		w.WriteString(strconv.FormatInt(int64(int32(binary.LittleEndian.Uint32(v))), 10))
	case 0x11:
		fmt.Fprintf(w, `{"t":%d,"i":%d}`, binary.LittleEndian.Uint32(v[4:]), binary.LittleEndian.Uint32(v))
	case 0x12:
		w.WriteString(strconv.FormatInt(int64(binary.LittleEndian.Uint64(v)), 10))
	case 0x13:
		quote(decimal128(binary.LittleEndian.Uint64(v), binary.LittleEndian.Uint64(v[8:])))
	default: // undefined, null, code with scope, min and max key
		w.WriteString("null")
	}
	return nil
}

// decimal128 is an IEEE 754 decimal128 (in the binary integer decimal encoding, as BSON keeps it) as
// MongoDB writes it: 1.5, 0.001, 1.23E+40, NaN, Infinity.
func decimal128(lo, hi uint64) string {
	sign := ""
	if hi>>63 == 1 {
		sign = "-"
	}
	var exp int
	var cHi, cLo uint64
	switch {
	case hi>>58&0x1f == 0x1f:
		return "NaN"
	case hi>>58&0x1f == 0x1e:
		return sign + "Infinity"
	case hi>>61&3 == 3: // a coefficient beyond 10³⁴-1, which is not canonical: zero
		exp = int(hi>>47&0x3fff) - 6176
	default:
		exp = int(hi>>49&0x3fff) - 6176
		cHi, cLo = hi&(1<<49-1), lo
		if cHi > 0x0001ed09bead87c0 || cHi == 0x0001ed09bead87c0 && cLo > 0x378d8e63ffffffff {
			cHi, cLo = 0, 0
		}
	}
	var digits []byte
	for cHi != 0 || cLo != 0 {
		var r uint64
		cHi, r = bits.Div64(0, cHi, 10)
		cLo, r = bits.Div64(r, cLo, 10)
		digits = append(digits, byte('0'+r))
	}
	if len(digits) == 0 {
		digits = []byte{'0'}
	}
	slices.Reverse(digits)
	d, n := string(digits), len(digits)
	adjusted := exp + n - 1
	switch {
	case exp == 0:
		return sign + d
	case exp < 0 && adjusted >= -6:
		if n > -exp {
			return sign + d[:n+exp] + "." + d[n+exp:]
		}
		return sign + "0." + strings.Repeat("0", -exp-n) + d
	}
	out := sign + d[:1]
	if n > 1 {
		out += "." + d[1:]
	}
	if adjusted >= 0 {
		return out + "E+" + strconv.Itoa(adjusted)
	}
	return out + "E" + strconv.Itoa(adjusted)
}

// mongoCommandBSON turns a command, a JSON object, into a BSON document in the object's own order:
// objects, arrays, strings, numbers (int32 when whole and in its range, then int64, then double),
// booleans and null, and Extended JSON's {"$numberLong": "…"}. Its first key is the command's name, and
// $db is the probe's to add.
func mongoCommandBSON(s string) ([]byte, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New(`a JSON object, such as {"ping": 1}`)
	}
	doc, _, err := jsonToBSON(dec, 1, false)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("more than one JSON object")
	}
	if len(doc) == 5 {
		return nil, errors.New(`the command's name and value, such as {"ping": 1}`)
	}
	return doc, nil
}

// jsonToBSON reads an object's or an array's members, its opening already read, as a BSON document; an
// object that is Extended JSON's {"$numberLong": "…"} is that number instead.
func jsonToBSON(dec *json.Decoder, depth int, array bool) (doc []byte, long *int64, err error) {
	if depth > maxBSONDepth {
		return nil, nil, fmt.Errorf("nested deeper than %d", maxBSONDepth)
	}
	var body []byte
	for i := 0; ; i++ {
		t, err := dec.Token()
		if err != nil {
			return nil, nil, errors.New("not JSON")
		}
		if t == json.Delim('}') || t == json.Delim(']') {
			break
		}
		name := strconv.Itoa(i)
		if !array {
			name = t.(string) // an object's keys are strings: the decoder sees to it
			switch {
			case strings.ContainsRune(name, 0):
				return nil, nil, errors.New("a key holds NUL")
			case depth == 1 && name == "$db":
				return nil, nil, errors.New("$db: give the database as mongodb.database")
			case depth == 1 && i == 0 && strings.HasPrefix(name, "$"):
				return nil, nil, fmt.Errorf("the first key is the command's name, not %q", name)
			case i == 0 && name == "$numberLong":
				return jsonLong(dec)
			}
			if t, err = dec.Token(); err != nil {
				return nil, nil, errors.New("not JSON")
			}
		}
		elem, err := jsonValueToBSON(dec, t, name, depth)
		if err != nil {
			return nil, nil, err
		}
		body = append(body, elem...)
	}
	return bsonDocument(body), nil, nil
}

// jsonLong reads the rest of {"$numberLong": "…"}.
func jsonLong(dec *json.Decoder) ([]byte, *int64, error) {
	t, err := dec.Token()
	s, isString := t.(string)
	if err != nil || !isString {
		return nil, nil, errors.New(`$numberLong is a string, such as {"$numberLong": "42"}`)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return nil, nil, fmt.Errorf("$numberLong %q is not a 64-bit integer", s)
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('}') {
		return nil, nil, errors.New("$numberLong stands alone in its object")
	}
	return nil, &n, nil
}

// jsonValueToBSON is the element name: t, reading the rest of t when it opens an object or array.
func jsonValueToBSON(dec *json.Decoder, t json.Token, name string, depth int) ([]byte, error) {
	switch v := t.(type) {
	case json.Delim:
		doc, long, err := jsonToBSON(dec, depth+1, v == '[')
		switch {
		case err != nil:
			return nil, err
		case long != nil:
			return bsonElem(0x12, name, binary.LittleEndian.AppendUint64(nil, uint64(*long))), nil
		case v == '[':
			return bsonElem(0x04, name, doc), nil
		}
		return bsonElem(0x03, name, doc), nil
	case string:
		return bsonString(name, v), nil
	case bool:
		return bsonBool(name, v), nil
	case nil:
		return bsonElem(0x0a, name, nil), nil
	case json.Number:
		s := v.String()
		if !strings.ContainsAny(s, ".eE") {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				if n >= math.MinInt32 && n <= math.MaxInt32 {
					return bsonInt32(name, int32(n)), nil
				}
				return bsonElem(0x12, name, binary.LittleEndian.AppendUint64(nil, uint64(n))), nil
			}
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("%s is beyond a double", s)
		}
		return bsonElem(0x01, name, binary.LittleEndian.AppendUint64(nil, math.Float64bits(f))), nil
	}
	return nil, errors.New("not JSON")
}
