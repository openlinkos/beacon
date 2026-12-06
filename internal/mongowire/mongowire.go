// Package mongowire speaks MongoDB's wire protocol as its drivers do, with the standard library alone:
// a command out as an OP_MSG and its answer back, and signing in with SCRAM-SHA-256 or SCRAM-SHA-1
// through saslStart and saslContinue, the server's proof checked. The probe (MongoDB monitors) and
// Beacon (MongoDB databases it keeps the logins of) share it; the documents are package bson's.
//
// Every read is bounded by the limit it is given, and a length a server gives costs memory only once it
// sends that much. The password is never in an error.
package mongowire

import (
	"bufio"
	"crypto/md5"  //nolint:gosec // G501: MongoDB's SCRAM-SHA-1 hashes the password with MD5 first, by definition
	"crypto/sha1" //nolint:gosec // G505: SCRAM-SHA-1, which servers without SCRAM-SHA-256 for a user speak
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/bson"
	"github.com/openlinkos/beacon/internal/scram"
)

// Opcodes.
const (
	OpReply      = 1
	OpQuery      = 2004
	OpCompressed = 2012
	OpMsg        = 2013
)

// The kinds of failure.
var (
	// ErrProtocol is what answers not speaking MongoDB's protocol as expected.
	ErrProtocol = errors.New("not MongoDB's protocol")
	// ErrAuth is a sign-in the server refused, or a server that could not prove it knows the password.
	ErrAuth = errors.New("MongoDB refused the sign-in")
)

// Conn is a connection to a MongoDB server: W and R are its two directions.
type Conn struct {
	W  io.Writer
	R  *bufio.Reader
	id int32
}

// Run sends cmd, a BSON document, as a command on database db, and reads the answer's document, of at
// most limit bytes: as it is, and its top-level fields.
func (c *Conn) Run(cmd []byte, db string, limit int) ([]byte, bson.Doc, error) {
	body := append(slices.Clone(cmd[:len(cmd)-1]), bson.String("$db", db)...)
	body = append(body, 0)
	binary.LittleEndian.PutUint32(body, uint32(len(body)))
	c.id++
	if _, err := c.W.Write(Message(c.id, 0, 0, body)); err != nil {
		return nil, nil, err
	}
	h, rest, err := ReadMessage(c.R, limit)
	if err != nil {
		return nil, nil, err
	}
	if op := binary.LittleEndian.Uint32(h[12:]); op != OpMsg || len(rest) < 5 || rest[4] != 0 {
		return nil, nil, fmt.Errorf("%w: a MongoDB answer without a body section (op %d)", ErrProtocol, op)
	}
	raw := rest[5:]
	if size := int(binary.LittleEndian.Uint32(raw)); size >= 5 && size <= len(raw) {
		raw = raw[:size]
	}
	doc, err := bson.Parse(raw)
	if err != nil {
		return nil, nil, err
	}
	return raw, doc, nil
}

// Message is an OP_MSG: its header (its length, id, the id it answers, its opcode), its flags and one
// body section, doc.
func Message(id, responseTo int32, flags uint32, doc []byte) []byte {
	msg := binary.LittleEndian.AppendUint32(nil, uint32(16+4+1+len(doc)))
	msg = binary.LittleEndian.AppendUint32(msg, uint32(id))
	msg = binary.LittleEndian.AppendUint32(msg, uint32(responseTo))
	msg = binary.LittleEndian.AppendUint32(msg, OpMsg)
	msg = binary.LittleEndian.AppendUint32(msg, flags)
	return append(append(msg, 0), doc...) // section kind 0: the body
}

// ReadMessage reads a message whole, of at most limit bytes after its header: its header, and the rest.
func ReadMessage(r io.Reader, limit int) ([16]byte, []byte, error) {
	var h [16]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return h, nil, err
	}
	n := int(int32(binary.LittleEndian.Uint32(h[:])))
	if n < 16+4+1+5 || n > 16+limit {
		return h, nil, fmt.Errorf("%w: not a MongoDB message (length %d, op %d)", ErrProtocol, n, binary.LittleEndian.Uint32(h[12:]))
	}
	rest, err := ReadGrowing(r, n-16)
	return h, rest, err
}

// ReadGrowing reads n bytes, its buffer growing as they come rather than all at once, so that a length
// a server gives costs memory only once it sends that much.
func ReadGrowing(r io.Reader, n int) ([]byte, error) {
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

// Mechanism is the SCRAM mechanism to sign in with, from the answer to hello (as it is, and its fields)
// that asked for the user's (saslSupportedMechs): SCRAM-SHA-256 when it says the user has it, or says
// nothing of the user on a server that speaks it (4.0, wire version 7, or later); SCRAM-SHA-1 otherwise.
func Mechanism(hello []byte, doc bson.Doc) string {
	typ, mechs, found := bson.Find(hello, "saslSupportedMechs")
	if !found || typ != bson.TypeArray {
		if doc.Num("maxWireVersion") >= 7 {
			return "SCRAM-SHA-256"
		}
		return "SCRAM-SHA-1"
	}
	mech := "SCRAM-SHA-1"
	_ = bson.Each(mechs, func(typ byte, _ string, v []byte) bool {
		if typ == bson.TypeString && string(v[4:len(v)-1]) == "SCRAM-SHA-256" {
			mech = "SCRAM-SHA-256"
			return false
		}
		return true
	})
	return mech
}

// maxSignIn bounds an answer while signing in.
const maxSignIn = 256 << 10

// SignIn signs in as user to the database source with SCRAM (mech SCRAM-SHA-256 or SCRAM-SHA-1),
// checking the server's proof.
func (c *Conn) SignIn(mech, source, user, password string) error {
	sc := scram.New(sha256.New, user, password)
	if mech == "SCRAM-SHA-1" {
		sum := md5.Sum([]byte(user + ":mongo:" + password)) //nolint:gosec // G401: MongoDB's SCRAM-SHA-1, as above
		sc = scram.New(sha1.New, user, hex.EncodeToString(sum[:]))
	}
	options := bson.Elem(bson.TypeDocument, "options", bson.Document(bson.Bool("skipEmptyExchange", true)))
	_, doc, err := c.Run(bson.Document(bson.Int32("saslStart", 1), bson.String("mechanism", mech), bson.Binary("payload", []byte(sc.First())),
		bson.Int32("autoAuthorize", 1), options), source, maxSignIn)
	if err == nil {
		err = saslError(mech, doc)
	}
	if err != nil {
		return err
	}
	conversation := int32(doc.Num("conversationId"))
	final, err := sc.Final(string(doc.Bin("payload")))
	if err != nil {
		return scramError(err)
	}
	cont := func(payload string) (bson.Doc, error) {
		_, doc, err := c.Run(bson.Document(bson.Int32("saslContinue", 1), bson.Int32("conversationId", conversation),
			bson.Binary("payload", []byte(payload))), source, maxSignIn)
		if err == nil {
			err = saslError(mech, doc)
		}
		return doc, err
	}
	if doc, err = cont(final); err != nil {
		return err
	}
	if err := sc.Verify(string(doc.Bin("payload"))); err != nil {
		return scramError(err)
	}
	for range 2 { // a server that does not skip the empty exchange wants one more message
		if doc.Flag("done") {
			return nil
		}
		if doc, err = cont(""); err != nil {
			return err
		}
	}
	if !doc.Flag("done") {
		return fmt.Errorf("%w: %s: the server does not end the conversation", ErrProtocol, mech)
	}
	return nil
}

// saslError is the failure of a SASL step, with what the server said.
func saslError(mech string, doc bson.Doc) error {
	if doc.Num("ok") == 1 {
		return nil
	}
	return fmt.Errorf("%w: %s: %.200s", ErrAuth, mech, strings.TrimSpace(doc.Str("codeName")+" "+doc.Str("errmsg")))
}

// scramError gives a SCRAM conversation's failure its kind.
func scramError(err error) error {
	if errors.Is(err, scram.ErrProtocol) {
		return fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	return fmt.Errorf("%w: %w", ErrAuth, err)
}
