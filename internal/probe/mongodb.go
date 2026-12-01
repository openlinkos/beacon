package probe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"net"
)

// ---- mongodb

// MongoDB's wire protocol, as much as the hello command takes: one OP_MSG out, one back, and a BSON
// document each way, the one out written by hand and the one back read for a few top-level fields.
// hello needs no sign-in. A server older than 4.4.2 does not know hello; the probe then asks isMaster,
// its older name.

const (
	opMsg              = 2013
	mongoNoSuchCommand = 59
)

func (p *Prober) mongodb(ctx context.Context, m MongoDBModule, target string) Result {
	return p.serviceRun(ctx, m.IPConfig, m.ServiceTLS, target, "27017", func(conn net.Conn, _ *Result) error {
		rd := bufio.NewReader(conn)
		doc, err := mongoCommand(conn, rd, "hello", 1)
		if err == nil && doc.num("ok") != 1 && doc.num("code") == mongoNoSuchCommand {
			doc, err = mongoCommand(conn, rd, "isMaster", 2)
		}
		switch {
		case err != nil:
			return err
		case doc.num("ok") != 1:
			if code := doc.num("code"); code == 13 || code == 18 { // Unauthorized, AuthenticationFailed
				return authError("hello: %s", doc.str("errmsg"))
			}
			return answerError("hello: ok %v, %s", doc.num("ok"), doc.str("errmsg"))
		case m.RequirePrimary && !doc.flag("isWritablePrimary") && !doc.flag("ismaster"):
			return answerError("not a writable primary (replica set %q)", doc.str("setName"))
		}
		return nil
	})
}

// mongoCommand sends {name: 1, $db: "admin"} as an OP_MSG and reads the answer's document.
func mongoCommand(conn net.Conn, rd *bufio.Reader, name string, id int32) (bsonDoc, error) {
	body := bsonDocument(
		bsonInt32(name, 1),
		bsonString("$db", "admin"),
	)
	msg := binary.LittleEndian.AppendUint32(nil, uint32(16+4+1+len(body)))
	msg = binary.LittleEndian.AppendUint32(msg, uint32(id))
	msg = binary.LittleEndian.AppendUint32(msg, 0)
	msg = binary.LittleEndian.AppendUint32(msg, opMsg)
	msg = binary.LittleEndian.AppendUint32(msg, 0) // flags
	msg = append(append(msg, 0), body...)          // section kind 0: the body
	if _, err := conn.Write(msg); err != nil {
		return nil, err
	}
	var h [16]byte
	if _, err := io.ReadFull(rd, h[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint32(h[:])
	if n < 16+4+1+5 || n > maxServiceMessage || binary.LittleEndian.Uint32(h[12:]) != opMsg {
		return nil, protocolError("not a MongoDB message (length %d, op %d)", n, binary.LittleEndian.Uint32(h[12:]))
	}
	rest := make([]byte, n-16)
	if _, err := io.ReadFull(rd, rest); err != nil {
		return nil, err
	}
	if rest[4] != 0 {
		return nil, protocolError("a MongoDB answer without a body section")
	}
	return parseBSON(rest[5:])
}

// ---- BSON, the little of it hello takes

func bsonDocument(elems ...[]byte) []byte {
	body := bytes.Join(elems, nil)
	out := binary.LittleEndian.AppendUint32(nil, uint32(4+len(body)+1))
	return append(append(out, body...), 0)
}

func bsonInt32(name string, v int32) []byte {
	return binary.LittleEndian.AppendUint32(append(append([]byte{0x10}, name...), 0), uint32(v))
}

func bsonString(name, v string) []byte {
	b := append(append([]byte{0x02}, name...), 0)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(v)+1))
	return append(append(b, v...), 0)
}

// bsonDoc is a document's top-level fields: numbers as float64, strings, booleans; other values are
// skipped.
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

// bsonFixed are the sizes of the BSON types of a fixed size.
var bsonFixed = map[byte]int{0x01: 8, 0x06: 0, 0x07: 12, 0x08: 1, 0x09: 8, 0x0a: 0, 0x10: 4, 0x11: 8, 0x12: 8, 0x13: 16, 0x7f: 0, 0xff: 0}

func parseBSON(b []byte) (bsonDoc, error) {
	bad := protocolError("an unreadable BSON document")
	if len(b) < 5 {
		return nil, bad
	}
	n := int(binary.LittleEndian.Uint32(b))
	if n < 5 || n > len(b) || b[n-1] != 0 {
		return nil, bad
	}
	b = b[4 : n-1]
	d := bsonDoc{}
	for len(b) > 0 {
		typ := b[0]
		end := bytes.IndexByte(b[1:], 0)
		if end < 0 {
			return nil, bad
		}
		name, v := string(b[1:1+end]), b[2+end:]
		size, fixed := bsonFixed[typ]
		if !fixed {
			if len(v) < 4 {
				return nil, bad
			}
			l := int(binary.LittleEndian.Uint32(v))
			switch typ {
			case 0x02, 0x0d, 0x0e: // string, JavaScript, symbol
				size = 4 + l
			case 0x03, 0x04, 0x0f: // document, array, code with scope
				size = l
			case 0x05: // binary
				size = 4 + 1 + l
			case 0x0c: // DB pointer
				size = 4 + l + 12
			case 0x0b: // regular expression: two C strings
				first := bytes.IndexByte(v, 0)
				second := -1
				if first >= 0 {
					second = bytes.IndexByte(v[first+1:], 0)
				}
				if second < 0 {
					return nil, bad
				}
				size = first + 1 + second + 1
			default:
				return nil, protocolError("an unknown BSON type 0x%02x", typ)
			}
		}
		if size < 0 || size > len(v) {
			return nil, bad
		}
		switch val := v[:size]; typ {
		case 0x01:
			d[name] = math.Float64frombits(binary.LittleEndian.Uint64(val))
		case 0x10:
			d[name] = float64(int32(binary.LittleEndian.Uint32(val)))
		case 0x12:
			d[name] = float64(int64(binary.LittleEndian.Uint64(val)))
		case 0x08:
			d[name] = val[0] == 1
		case 0x02:
			if l := len(val); l >= 5 {
				d[name] = string(val[4 : l-1])
			}
		}
		b = v[size:]
	}
	return d, nil
}
