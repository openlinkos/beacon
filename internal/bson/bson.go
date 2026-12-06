// Package bson reads and writes BSON (bsonspec.org), the documents MongoDB speaks, with the standard
// library alone: building a document, walking its elements, reading its top-level fields, writing it as
// JSON (plain JSON for the probe's JSON queries, or MongoDB's relaxed Extended JSON for Beacon's custody
// of MongoDB databases), and turning a JSON object into a document in the object's own order. The probe
// (MongoDB monitors) and Beacon (MongoDB databases it keeps the logins of) share it.
//
// Every read is bounded by what it is given: a document that does not hold together is an error that
// wraps ErrInvalid, never a panic.
package bson

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
)

// The element types.
const (
	TypeDouble     = 0x01
	TypeString     = 0x02
	TypeDocument   = 0x03
	TypeArray      = 0x04
	TypeBinary     = 0x05
	TypeUndefined  = 0x06
	TypeObjectID   = 0x07
	TypeBool       = 0x08
	TypeDateTime   = 0x09
	TypeNull       = 0x0a
	TypeRegex      = 0x0b
	TypeDBPointer  = 0x0c
	TypeJavaScript = 0x0d
	TypeSymbol     = 0x0e
	TypeCodeScope  = 0x0f
	TypeInt32      = 0x10
	TypeTimestamp  = 0x11
	TypeInt64      = 0x12
	TypeDecimal    = 0x13
	TypeMinKey     = 0xff
	TypeMaxKey     = 0x7f
)

// MaxDepth is as deep as MongoDB nests documents, and as deep as this package reads or writes them.
const MaxDepth = 100

// ErrInvalid is a document that does not hold together.
var ErrInvalid = errors.New("an unreadable BSON document")

// Document is a document of the elements given, in order.
func Document(elems ...[]byte) []byte {
	body := bytes.Join(elems, nil)
	out := binary.LittleEndian.AppendUint32(nil, uint32(4+len(body)+1))
	return append(append(out, body...), 0)
}

// Elem is an element: its type, its name and its value's bytes. It is not inlined: the documents built
// of elements stay small in the probe, which builds a few.
//
//go:noinline
func Elem(typ byte, name string, payload []byte) []byte {
	return append(append(append([]byte{typ}, name...), 0), payload...)
}

// Int32 is an element of a 32-bit integer.
//
//go:noinline // as Elem
func Int32(name string, v int32) []byte {
	return Elem(TypeInt32, name, binary.LittleEndian.AppendUint32(nil, uint32(v)))
}

// Int64 is an element of a 64-bit integer.
func Int64(name string, v int64) []byte {
	return Elem(TypeInt64, name, binary.LittleEndian.AppendUint64(nil, uint64(v)))
}

// Double is an element of a double.
func Double(name string, v float64) []byte {
	return Elem(TypeDouble, name, binary.LittleEndian.AppendUint64(nil, math.Float64bits(v)))
}

// String is an element of a string.
//
//go:noinline // as Elem
func String(name, v string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(v)+1))
	return Elem(TypeString, name, append(append(b, v...), 0))
}

// Bool is an element of a boolean.
func Bool(name string, v bool) []byte {
	b := byte(0)
	if v {
		b = 1
	}
	return Elem(TypeBool, name, []byte{b})
}

// Binary is an element of binary data of the generic subtype.
func Binary(name string, v []byte) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(v)))
	return Elem(TypeBinary, name, append(append(b, 0), v...))
}

// fixed is the size of a value of a type of a fixed size; false for another type.
func fixed(typ byte) (int, bool) {
	switch typ {
	case TypeUndefined, TypeNull, TypeMaxKey, TypeMinKey:
		return 0, true
	case TypeBool:
		return 1, true
	case TypeInt32:
		return 4, true
	case TypeDouble, TypeDateTime, TypeTimestamp, TypeInt64:
		return 8, true
	case TypeObjectID:
		return 12, true
	case TypeDecimal:
		return 16, true
	}
	return 0, false
}

// Each calls f with each element of a document, in order: its type, its name and its value's bytes, each
// of the size its type says (a string's with its length and NUL, a document's own length); f returns
// false to stop. A document that does not hold together is an error.
func Each(b []byte, f func(typ byte, name string, v []byte) bool) error {
	if len(b) < 5 {
		return ErrInvalid
	}
	n := int(binary.LittleEndian.Uint32(b))
	if n < 5 || n > len(b) || b[n-1] != 0 {
		return ErrInvalid
	}
	b = b[4 : n-1]
	for len(b) > 0 {
		typ := b[0]
		end := bytes.IndexByte(b[1:], 0)
		if end < 0 {
			return ErrInvalid
		}
		name, v := string(b[1:1+end]), b[2+end:]
		size, isFixed := fixed(typ)
		if !isFixed {
			if len(v) < 4 {
				return ErrInvalid
			}
			l := int(int32(binary.LittleEndian.Uint32(v)))
			switch typ {
			case TypeString, TypeJavaScript, TypeSymbol:
				if l < 1 || 4+l > len(v) || v[3+l] != 0 {
					return ErrInvalid
				}
				size = 4 + l
			case TypeDocument, TypeArray, TypeCodeScope:
				if l < 5 {
					return ErrInvalid
				}
				size = l
			case TypeBinary:
				size = 4 + 1 + l
			case TypeDBPointer:
				if l < 1 {
					return ErrInvalid
				}
				size = 4 + l + 12
			case TypeRegex: // two C strings
				first := bytes.IndexByte(v, 0)
				second := -1
				if first >= 0 {
					second = bytes.IndexByte(v[first+1:], 0)
				}
				if second < 0 {
					return ErrInvalid
				}
				size = first + 1 + second + 1
			default: // a type BSON does not have
				return ErrInvalid
			}
		}
		if size < 0 || size > len(v) {
			return ErrInvalid
		}
		if !f(typ, name, v[:size]) {
			return nil
		}
		b = v[size:]
	}
	return nil
}

// Find is the top-level element of doc called name: its type and its value's bytes; false when doc has
// none (or does not hold together).
func Find(doc []byte, name string) (typ byte, v []byte, ok bool) {
	_ = Each(doc, func(t byte, n string, val []byte) bool {
		if n == name {
			typ, v, ok = t, val, true
			return false
		}
		return true
	})
	return typ, v, ok
}

// Doc is a document's top-level fields: numbers as float64, strings, booleans and binary data; other
// values are left out.
type Doc map[string]any

// Num is the number called k; 0 when there is none.
func (d Doc) Num(k string) float64 {
	v, _ := d[k].(float64)
	return v
}

// Str is the string called k.
func (d Doc) Str(k string) string {
	v, _ := d[k].(string)
	return v
}

// Flag is the boolean called k.
func (d Doc) Flag(k string) bool {
	v, _ := d[k].(bool)
	return v
}

// Bin is the binary data called k.
func (d Doc) Bin(k string) []byte {
	v, _ := d[k].([]byte)
	return v
}

// Parse reads a document's top-level fields.
func Parse(b []byte) (Doc, error) {
	d := Doc{}
	err := Each(b, func(typ byte, name string, v []byte) bool {
		switch typ {
		case TypeDouble:
			d[name] = math.Float64frombits(binary.LittleEndian.Uint64(v))
		case TypeInt32:
			d[name] = float64(int32(binary.LittleEndian.Uint32(v)))
		case TypeInt64:
			d[name] = float64(int64(binary.LittleEndian.Uint64(v)))
		case TypeBool:
			d[name] = v[0] == 1
		case TypeString:
			d[name] = string(v[4 : len(v)-1])
		case TypeBinary:
			d[name] = v[5:]
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	return d, nil
}
