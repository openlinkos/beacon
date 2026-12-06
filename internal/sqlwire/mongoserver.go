package sqlwire

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/openlinkos/beacon/internal/bson"
	"github.com/openlinkos/beacon/internal/mongowire"
)

// MongoDB's protocol, the server's side, as Beacon answers a person's own client (mongosh, a driver)
// through a tunnel that is already encrypted: the caller reads each of the client's messages
// (ReadMongoRequest), answers what it answers itself (MongoAnswer: hello before Beacon has signed in,
// the client's own sign-in) and passes the rest to the server, its fields that would sign in or
// compress taken out first (Without).

// MongoRequest is a client's message: its header, its opcode and flags, the command it carries (OP_MSG's
// body, or OP_QUERY's query) and the database it is for (OP_MSG's $db, or the database of OP_QUERY's
// collection, db.$cmd), and the whole message as it came. Sequences counts the documents of OP_MSG's
// document sequences (the documents an insert writes, say), which are not kept in Doc.
type MongoRequest struct {
	Header    [16]byte
	Op        uint32
	Flags     uint32
	DB        string
	Doc       []byte
	Sequences int
	Raw       []byte
}

// ID is the request's id, which its answer names.
func (r MongoRequest) ID() int32 { return int32(binary.LittleEndian.Uint32(r.Header[4:])) }

// Name is the command's name: its first key.
func (r MongoRequest) Name() string {
	name := ""
	_ = bson.Each(r.Doc, func(_ byte, n string, _ []byte) bool {
		name = n
		return false
	})
	return name
}

// ReadMongoRequest reads a client's message whole, of at most limit bytes after its header. A message
// that is neither OP_MSG nor OP_QUERY (OP_COMPRESSED, the opcodes of old) is returned with its opcode and
// no command; one that does not hold together is ErrClient.
func ReadMongoRequest(r io.Reader, limit int) (MongoRequest, error) {
	h, rest, err := mongowire.ReadMessage(r, limit)
	if err != nil {
		return MongoRequest{}, fmt.Errorf("%w: %w", ErrClient, err)
	}
	req := MongoRequest{Header: h, Op: binary.LittleEndian.Uint32(h[12:]), Raw: append(h[:], rest...)}
	switch req.Op {
	case mongowire.OpMsg:
		req.Flags = binary.LittleEndian.Uint32(rest)
		b := rest[4:]
		if req.Flags&1 != 0 { // a checksum ends it
			if len(b) < 4 {
				return MongoRequest{}, fmt.Errorf("%w: an OP_MSG cut short", ErrClient)
			}
			b = b[:len(b)-4]
		}
		for len(b) > 0 {
			kind := b[0]
			b = b[1:]
			if len(b) < 4 {
				return MongoRequest{}, fmt.Errorf("%w: an OP_MSG section cut short", ErrClient)
			}
			n := int(int32(binary.LittleEndian.Uint32(b)))
			if n < 5 || n > len(b) {
				return MongoRequest{}, fmt.Errorf("%w: an OP_MSG section of %d bytes", ErrClient, n)
			}
			switch kind {
			case 0:
				req.Doc = b[:n]
			case 1: // a document sequence: its size, its identifier, its documents
				_, docs, ok := bytes.Cut(b[4:n], []byte{0})
				for ok && len(docs) >= 5 {
					k := int(int32(binary.LittleEndian.Uint32(docs)))
					if k < 5 || k > len(docs) {
						break
					}
					req.Sequences++
					docs = docs[k:]
				}
			default:
				return MongoRequest{}, fmt.Errorf("%w: an OP_MSG section of kind %d", ErrClient, kind)
			}
			b = b[n:]
		}
		if req.Doc == nil {
			return MongoRequest{}, fmt.Errorf("%w: an OP_MSG without its body", ErrClient)
		}
		if typ, v, ok := bson.Find(req.Doc, "$db"); ok && typ == bson.TypeString {
			req.DB = string(v[4 : len(v)-1])
		}
	case mongowire.OpQuery: // its flags, its collection, how many to skip and return, its query
		if len(rest) < 4 {
			return MongoRequest{}, fmt.Errorf("%w: an OP_QUERY cut short", ErrClient)
		}
		req.Flags = binary.LittleEndian.Uint32(rest)
		coll, after, ok := bytes.Cut(rest[4:], []byte{0})
		if !ok || len(after) < 8+5 {
			return MongoRequest{}, fmt.Errorf("%w: an OP_QUERY cut short", ErrClient)
		}
		q := after[8:]
		n := int(int32(binary.LittleEndian.Uint32(q)))
		if n < 5 || n > len(q) {
			return MongoRequest{}, fmt.Errorf("%w: an OP_QUERY's query of %d bytes", ErrClient, n)
		}
		req.Doc = q[:n]
		db, _, _ := bytes.Cut(coll, []byte{'.'})
		req.DB = string(db)
	}
	return req, nil
}

// MongoAnswer answers req with doc: an OP_REPLY to an OP_QUERY, an OP_MSG to an OP_MSG.
func MongoAnswer(w io.Writer, req MongoRequest, doc []byte) error {
	var msg []byte
	if req.Op == mongowire.OpQuery {
		msg = binary.LittleEndian.AppendUint32(nil, uint32(16+4+8+4+4+len(doc)))
		msg = binary.LittleEndian.AppendUint32(msg, uint32(req.ID()+1<<20))
		msg = binary.LittleEndian.AppendUint32(msg, uint32(req.ID()))
		msg = binary.LittleEndian.AppendUint32(msg, mongowire.OpReply)
		msg = binary.LittleEndian.AppendUint32(msg, 8) // AwaitCapable
		msg = binary.LittleEndian.AppendUint64(msg, 0) // no cursor
		msg = binary.LittleEndian.AppendUint32(msg, 0) // starting from
		msg = binary.LittleEndian.AppendUint32(msg, 1) // one document
		msg = append(msg, doc...)
	} else {
		msg = mongowire.Message(req.ID()+1<<20, req.ID(), 0, doc)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("%w: %w", ErrClient, err)
	}
	return nil
}

// MongoFailure is a command's answer that it failed: ok 0, with the code, its name and the message.
func MongoFailure(code int32, name, message string) []byte {
	return bson.Document(bson.Double("ok", 0), bson.String("errmsg", message), bson.Int32("code", code), bson.String("codeName", name))
}

// Without is req with the flags clear (OP_MSG's exhaustAllowed, say) and the command's top-level fields of
// those names taken out, as a message of its own (OP_MSG without a checksum, or OP_QUERY), its other
// sections as they came.
func (r MongoRequest) Without(clear uint32, names ...string) MongoRequest {
	var keep [][]byte
	dropped := false
	_ = bson.Each(r.Doc, func(typ byte, name string, v []byte) bool {
		for _, n := range names {
			if n == name {
				dropped = true
				return true
			}
		}
		keep = append(keep, bson.Elem(typ, name, v))
		return true
	})
	if !dropped && (r.Op != mongowire.OpMsg || r.Flags&(clear|1) == 0) {
		return r
	}
	doc := bson.Document(keep...)
	out := r
	out.Doc = doc
	body := r.Raw[16:]
	switch r.Op {
	case mongowire.OpMsg:
		flags := r.Flags &^ (clear | 1) // no checksum: it no longer holds
		sections := body[4:]
		if r.Flags&1 != 0 {
			sections = sections[:len(sections)-4]
		}
		var rest []byte
		for len(sections) > 0 {
			kind := sections[0]
			n := int(int32(binary.LittleEndian.Uint32(sections[1:])))
			if kind == 0 {
				rest = append(append(rest, 0), doc...)
			} else {
				rest = append(rest, sections[:1+n]...)
			}
			sections = sections[1+n:]
		}
		out.Flags = flags
		out.Raw = binary.LittleEndian.AppendUint32(nil, uint32(16+4+len(rest)))
		out.Raw = append(out.Raw, r.Raw[4:16]...)
		out.Raw = binary.LittleEndian.AppendUint32(out.Raw, flags)
		out.Raw = append(out.Raw, rest...)
	case mongowire.OpQuery:
		coll, after, _ := bytes.Cut(body[4:], []byte{0})
		q := after[8:]
		n := int(int32(binary.LittleEndian.Uint32(q)))
		head := append(append(append([]byte{}, body[:4]...), coll...), 0)
		head = append(head, after[:8]...)
		msg := append(append(head, doc...), q[n:]...)
		out.Raw = binary.LittleEndian.AppendUint32(nil, uint32(16+len(msg)))
		out.Raw = append(append(out.Raw, r.Raw[4:16]...), msg...)
	}
	binary.LittleEndian.PutUint32(out.Header[:], uint32(len(out.Raw)))
	return out
}
