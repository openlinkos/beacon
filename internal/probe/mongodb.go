package probe

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/bson"
	"github.com/openlinkos/beacon/internal/mongowire"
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
	mongoNoSuchCommand = 59
	maxMongoCommand    = 16 << 10            // the longest command a module gives, as JSON
	maxMongoReply      = 16<<20 + 16<<10 + 5 // MongoDB's largest document, with a reply's headroom over it, and the OP_MSG's own fields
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
		c := &mongowire.Conn{W: conn, R: bufio.NewReader(conn)}
		var asked []byte
		if m.Username != "" {
			asked = bson.String("saslSupportedMechs", source+"."+m.Username)
		}
		raw, doc, err := c.Run(bson.Document(bson.Int32("hello", 1), asked), mongoAdmin, maxServiceMessage)
		if err == nil && doc.Num("ok") != 1 && doc.Num("code") == mongoNoSuchCommand {
			raw, doc, err = c.Run(bson.Document(bson.Int32("isMaster", 1), asked), mongoAdmin, maxServiceMessage)
		}
		switch {
		case err != nil:
			return err
		case doc.Num("ok") != 1:
			if code := doc.Num("code"); code == 13 || code == 18 { // Unauthorized, AuthenticationFailed
				return authError("hello: %.200s", doc.Str("errmsg"))
			}
			return answerError("hello: ok %v, %.200s", doc.Num("ok"), doc.Str("errmsg"))
		case m.RequirePrimary && !doc.Flag("isWritablePrimary") && !doc.Flag("ismaster"):
			return answerError("not a writable primary (replica set %q)", doc.Str("setName"))
		}
		if m.Username != "" {
			if err := c.SignIn(mongowire.Mechanism(raw, doc), source, m.Username, password); err != nil {
				return err
			}
		}
		if m.command != nil {
			if raw, doc, err = c.Run(m.command, cmp.Or(m.Database, mongoAdmin), maxMongoReply); err != nil {
				return err
			}
			if doc.Num("ok") != 1 {
				what := strings.TrimSpace(doc.Str("codeName") + " " + doc.Str("errmsg"))
				if code := doc.Num("code"); code == 13 || code == 18 {
					return authError("the command: %.200s", what)
				}
				return answerError("the command failed: ok %v, %.200s", doc.Num("ok"), what)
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

// bsonLookup follows a JSON path's steps through a document: the value's type and bytes, or found
// false. A key steps into a document, an index into an array.
func bsonLookup(doc []byte, steps []pathStep) (typ byte, v []byte, found bool, err error) {
	typ, v = 0x03, doc
	for _, s := range steps {
		if (typ != 0x03 || s.isIdx) && (typ != 0x04 || !s.isIdx) {
			return 0, nil, false, nil
		}
		found, i := false, 0
		err := bson.Each(v, func(t byte, name string, val []byte) bool {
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
	if err := bson.AppendJSON(&b, typ, v, maxJSONText); err != nil {
		return "", err
	}
	var s string // a value written as a JSON string (a date, an ObjectId, …) is that string
	if typ != 0x03 && typ != 0x04 && json.Unmarshal(b.Bytes(), &s) == nil {
		return s, nil
	}
	return b.String(), nil
}

// mongoCommandBSON turns a command, a JSON object, into a BSON document in the object's own order (as
// bson.FromJSON reads it). Its first key is the command's name, and $db is the probe's to add.
func mongoCommandBSON(s string) ([]byte, error) { return bson.FromJSON(s) }
