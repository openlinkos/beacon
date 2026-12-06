package webauthn

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
)

// A minimal CBOR encoder for what Beacon writes as an authenticator (authenticator.go): the attestation
// object and a credential public key. It writes integers, byte and text strings, arrays, maps, booleans
// and null, all of definite length, with each map's entries in CTAP2's canonical order (the shorter
// encoded key first, then bytewise), as an authenticator writes them. A kind it cannot write (a float,
// undefined, a simple value) is written as null; Beacon never builds one.

// Int is an integer item.
func Int(n int64) Value { return Value{Kind: KindInt, Int: n} }

// ByteString is a byte string item.
func ByteString(b []byte) Value { return Value{Kind: KindBytes, Bytes: b} }

// TextString is a text string item.
func TextString(s string) Value { return Value{Kind: KindText, Text: s} }

// MapOf is a map item of these entries, in any order: EncodeCBOR writes them in canonical order.
func MapOf(entries ...Pair) Value { return Value{Kind: KindMap, Map: entries} }

// EncodeCBOR writes v as CBOR.
func EncodeCBOR(v Value) []byte {
	return appendValue(nil, v)
}

func appendHead(out []byte, major byte, arg uint64) []byte {
	m := major << 5
	switch {
	case arg < 24:
		return append(out, m|byte(arg))
	case arg <= math.MaxUint8:
		return append(out, m|24, byte(arg))
	case arg <= math.MaxUint16:
		return binary.BigEndian.AppendUint16(append(out, m|25), uint16(arg))
	case arg <= math.MaxUint32:
		return binary.BigEndian.AppendUint32(append(out, m|26), uint32(arg))
	}
	return binary.BigEndian.AppendUint64(append(out, m|27), arg)
}

func appendValue(out []byte, v Value) []byte {
	switch v.Kind {
	case KindInt:
		if v.Int >= 0 {
			return appendHead(out, 0, uint64(v.Int))
		}
		return appendHead(out, 1, uint64(-1-v.Int))
	case KindBytes:
		return append(appendHead(out, 2, uint64(len(v.Bytes))), v.Bytes...)
	case KindText:
		return append(appendHead(out, 3, uint64(len(v.Text))), v.Text...)
	case KindArray:
		out = appendHead(out, 4, uint64(len(v.Array)))
		for _, e := range v.Array {
			out = appendValue(out, e)
		}
		return out
	case KindMap:
		type entry struct{ k, v []byte }
		entries := make([]entry, 0, len(v.Map))
		for _, p := range v.Map {
			entries = append(entries, entry{EncodeCBOR(p.Key), EncodeCBOR(p.Value)})
		}
		slices.SortFunc(entries, func(a, b entry) int {
			if len(a.k) != len(b.k) {
				return len(a.k) - len(b.k)
			}
			return bytes.Compare(a.k, b.k)
		})
		out = appendHead(out, 5, uint64(len(entries)))
		for _, e := range entries {
			out = append(append(out, e.k...), e.v...)
		}
		return out
	case KindBool:
		if v.Bool {
			return append(out, 0xf5)
		}
		return append(out, 0xf4)
	}
	return append(out, 0xf6)
}
