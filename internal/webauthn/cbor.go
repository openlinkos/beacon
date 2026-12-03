package webauthn

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"unicode/utf8"
)

// A minimal CBOR decoder (RFC 8949) for what WebAuthn carries: the attestation object, the credential
// public key (a COSE_Key) and an authenticator's extension outputs. It reads integers, byte and text
// strings, arrays, maps, tags (whose number it drops), the simple values and floats, all of definite
// length; an indefinite length, a reserved value or a duplicate map key is malformed. It never allocates
// more than the input could hold: a length is checked against the bytes that remain before anything is
// made, nesting stops at maxDepth, and one input holds at most maxItems items in all.

// Kind is the kind of a decoded CBOR item.
type Kind uint8

// The kinds of item. Unsigned and negative integers are both KindInt.
const (
	KindInt Kind = iota + 1
	KindBytes
	KindText
	KindArray
	KindMap
	KindBool
	KindNull
	KindUndefined
	KindFloat
	KindSimple
)

// Value is one decoded CBOR item: Int for an integer or a simple value, Bytes, Text, Array, Map, Bool or
// Float as Kind says.
type Value struct {
	Kind  Kind
	Int   int64
	Bytes []byte
	Text  string
	Array []Value
	Map   []Pair
	Bool  bool
	Float float64
}

// Pair is one entry of a CBOR map, in the order it came.
type Pair struct {
	Key, Value Value
}

const (
	// maxDepth bounds how deeply arrays, maps and tags nest.
	maxDepth = 16
	// maxItems bounds how many items one input holds in all, however they nest.
	maxItems = 4096
)

// ErrCBOR is any malformed CBOR: truncated, too deep, too long, or of a form this decoder refuses.
var ErrCBOR = errors.New("malformed CBOR")

func malformed(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrCBOR}, args...)...)
}

// Decode reads the first CBOR item of data, and returns it with the bytes after it.
func Decode(data []byte) (Value, []byte, error) {
	d := decoder{data: data}
	v, err := d.value(0)
	if err != nil {
		return Value{}, nil, err
	}
	return v, data[d.pos:], nil
}

// DecodeAll reads data as exactly one CBOR item.
func DecodeAll(data []byte) (Value, error) {
	v, rest, err := Decode(data)
	if err != nil {
		return Value{}, err
	}
	if len(rest) != 0 {
		return Value{}, malformed("%d bytes after the item", len(rest))
	}
	return v, nil
}

type decoder struct {
	data  []byte
	pos   int
	items int
}

func (d *decoder) left() int { return len(d.data) - d.pos }

// take returns the next n bytes, which the caller has checked are there.
func (d *decoder) take(n int) []byte {
	b := d.data[d.pos : d.pos+n : d.pos+n]
	d.pos += n
	return b
}

// head reads an item's initial byte and its argument.
func (d *decoder) head() (major, info byte, arg uint64, err error) {
	if d.left() < 1 {
		return 0, 0, 0, malformed("truncated")
	}
	b := d.take(1)[0]
	major, info = b>>5, b&0x1f
	size := 0
	switch {
	case info < 24:
		return major, info, uint64(info), nil
	case info == 24:
		size = 1
	case info == 25:
		size = 2
	case info == 26:
		size = 4
	case info == 27:
		size = 8
	case info == 31:
		return 0, 0, 0, malformed("indefinite lengths are not taken")
	default:
		return 0, 0, 0, malformed("reserved additional information %d", info)
	}
	if d.left() < size {
		return 0, 0, 0, malformed("truncated")
	}
	raw := d.take(size)
	switch size {
	case 1:
		arg = uint64(raw[0])
	case 2:
		arg = uint64(binary.BigEndian.Uint16(raw))
	case 4:
		arg = uint64(binary.BigEndian.Uint32(raw))
	default:
		arg = binary.BigEndian.Uint64(raw)
	}
	return major, info, arg, nil
}

// count checks a length or a count against what remains: each of n parts takes at least per bytes.
func (d *decoder) count(n uint64, per int) (int, error) {
	if n > uint64(d.left()/per) {
		return 0, malformed("a length of %d is more than the %d bytes left", n, d.left())
	}
	return int(n), nil
}

// room checks that n more items fit within maxItems, before anything is made for them.
func (d *decoder) room(n int) error {
	if n > maxItems-d.items {
		return malformed("more than %d items", maxItems)
	}
	return nil
}

func (d *decoder) value(depth int) (Value, error) {
	if depth > maxDepth {
		return Value{}, malformed("nested more than %d deep", maxDepth)
	}
	if d.items++; d.items > maxItems {
		return Value{}, malformed("more than %d items", maxItems)
	}
	major, info, arg, err := d.head()
	if err != nil {
		return Value{}, err
	}
	switch major {
	case 0:
		if arg > math.MaxInt64 {
			return Value{}, malformed("an integer too large")
		}
		return Value{Kind: KindInt, Int: int64(arg)}, nil
	case 1:
		if arg > math.MaxInt64 {
			return Value{}, malformed("an integer too small")
		}
		return Value{Kind: KindInt, Int: -1 - int64(arg)}, nil
	case 2, 3:
		n, err := d.count(arg, 1)
		if err != nil {
			return Value{}, err
		}
		b := d.take(n)
		if major == 2 {
			return Value{Kind: KindBytes, Bytes: b}, nil
		}
		if !utf8.Valid(b) {
			return Value{}, malformed("a text string that is not UTF-8")
		}
		return Value{Kind: KindText, Text: string(b)}, nil
	case 4:
		n, err := d.count(arg, 1)
		if err == nil {
			err = d.room(n)
		}
		if err != nil {
			return Value{}, err
		}
		out := make([]Value, 0, n)
		for range n {
			v, err := d.value(depth + 1)
			if err != nil {
				return Value{}, err
			}
			out = append(out, v)
		}
		return Value{Kind: KindArray, Array: out}, nil
	case 5:
		n, err := d.count(arg, 2)
		if err == nil {
			err = d.room(2 * n)
		}
		if err != nil {
			return Value{}, err
		}
		out := make([]Pair, 0, n)
		seen := make(map[string]bool, min(n, 64))
		for range n {
			k, err := d.value(depth + 1)
			if err != nil {
				return Value{}, err
			}
			key, ok := k.key()
			if !ok {
				return Value{}, malformed("a map key that is not an integer or a string")
			}
			if seen[key] {
				return Value{}, malformed("a duplicate map key")
			}
			seen[key] = true
			v, err := d.value(depth + 1)
			if err != nil {
				return Value{}, err
			}
			out = append(out, Pair{Key: k, Value: v})
		}
		return Value{Kind: KindMap, Map: out}, nil
	case 6:
		return d.value(depth + 1) // a tag: what it marks, without its number
	default:
		return simple(info, arg)
	}
}

// simple reads major type 7: false, true, null, undefined, a float or another simple value.
func simple(info byte, arg uint64) (Value, error) {
	switch info {
	case 20:
		return Value{Kind: KindBool}, nil
	case 21:
		return Value{Kind: KindBool, Bool: true}, nil
	case 22:
		return Value{Kind: KindNull}, nil
	case 23:
		return Value{Kind: KindUndefined}, nil
	case 24:
		if arg < 32 {
			return Value{}, malformed("a simple value in two bytes below 32")
		}
		return Value{Kind: KindSimple, Int: int64(arg)}, nil
	case 25:
		return Value{Kind: KindFloat, Float: halfFloat(uint16(arg))}, nil
	case 26:
		return Value{Kind: KindFloat, Float: float64(math.Float32frombits(uint32(arg)))}, nil
	case 27:
		return Value{Kind: KindFloat, Float: math.Float64frombits(arg)}, nil
	}
	return Value{Kind: KindSimple, Int: int64(arg)}, nil
}

// halfFloat is an IEEE 754 half-precision float (RFC 8949, appendix D).
func halfFloat(h uint16) float64 {
	exp, mant := int(h>>10)&0x1f, float64(h&0x3ff)
	var v float64
	switch exp {
	case 0:
		v = math.Ldexp(mant, -24)
	case 31:
		if mant == 0 {
			v = math.Inf(1)
		} else {
			v = math.NaN()
		}
	default:
		v = math.Ldexp(mant+1024, exp-25)
	}
	if h&0x8000 != 0 {
		return -v
	}
	return v
}

// key is how a map key is told apart from the others: integers and strings only.
func (v Value) key() (string, bool) {
	switch v.Kind {
	case KindInt:
		return "i" + strconv.FormatInt(v.Int, 10), true
	case KindText:
		return "t" + v.Text, true
	case KindBytes:
		return "b" + hex.EncodeToString(v.Bytes), true
	}
	return "", false
}

// Get returns the entry of a map whose key is the integer k.
func (v Value) Get(k int64) (Value, bool) {
	for _, p := range v.Map {
		if p.Key.Kind == KindInt && p.Key.Int == k {
			return p.Value, true
		}
	}
	return Value{}, false
}

// GetText returns the entry of a map whose key is the text k.
func (v Value) GetText(k string) (Value, bool) {
	for _, p := range v.Map {
		if p.Key.Kind == KindText && p.Key.Text == k {
			return p.Value, true
		}
	}
	return Value{}, false
}
