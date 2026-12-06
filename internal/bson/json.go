package bson

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ToJSON writes a document as plain JSON: documents, arrays, strings, numbers, booleans and null as
// themselves, an ObjectId in hex, a date in RFC 3339, binary data in base64, a timestamp as its t and i,
// a decimal128 as its string, a regular expression as /pattern/flags. It is at most limit bytes.
func ToJSON(doc []byte, limit int) ([]byte, error) {
	var b bytes.Buffer
	if err := AppendJSON(&b, TypeDocument, doc, limit); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// AppendJSON writes a value of type typ as plain JSON (ToJSON), at most limit bytes of it.
func AppendJSON(w *bytes.Buffer, typ byte, v []byte, limit int) error {
	return writeJSON(w, typ, v, 0, limit)
}

func writeJSON(w *bytes.Buffer, typ byte, v []byte, depth, limit int) error {
	if w.Len() > limit || typ != TypeDocument && typ != TypeArray && len(v) > limit {
		return fmt.Errorf("the value is over %d KiB as JSON: query a part of it", limit>>10)
	}
	quote := func(s string) {
		q, _ := json.Marshal(s)
		w.Write(q)
	}
	switch typ {
	case TypeDouble:
		switch f := math.Float64frombits(binary.LittleEndian.Uint64(v)); {
		case math.IsNaN(f):
			quote("NaN")
		case math.IsInf(f, 0):
			quote(strings.Replace(strconv.FormatFloat(f, 'g', -1, 64), "Inf", "Infinity", 1)) // as Extended JSON writes them
		default:
			q, _ := json.Marshal(f)
			w.Write(q)
		}
	case TypeString, TypeJavaScript, TypeSymbol:
		quote(string(v[4 : len(v)-1]))
	case TypeDocument, TypeArray:
		if depth >= MaxDepth {
			return fmt.Errorf("%w: nested deeper than %d", ErrInvalid, MaxDepth)
		}
		open, end := byte('{'), byte('}')
		if typ == TypeArray {
			open, end = '[', ']'
		}
		w.WriteByte(open)
		first := true
		var inner error
		err := Each(v, func(t byte, name string, val []byte) bool {
			if !first {
				w.WriteByte(',')
			}
			first = false
			if typ == TypeDocument {
				quote(name)
				w.WriteByte(':')
			}
			inner = writeJSON(w, t, val, depth+1, limit)
			return inner == nil
		})
		if err = errors.Join(err, inner); err != nil {
			return err
		}
		w.WriteByte(end)
	case TypeBinary:
		quote(base64.StdEncoding.EncodeToString(v[5:]))
	case TypeObjectID:
		quote(hex.EncodeToString(v))
	case TypeBool:
		w.WriteString(strconv.FormatBool(v[0] != 0))
	case TypeDateTime:
		quote(time.UnixMilli(int64(binary.LittleEndian.Uint64(v))).UTC().Format(time.RFC3339Nano))
	case TypeRegex:
		pattern, flags, _ := strings.Cut(string(v[:len(v)-1]), "\x00")
		quote("/" + pattern + "/" + flags)
	case TypeDBPointer:
		quote(string(v[4 : 4+int(binary.LittleEndian.Uint32(v))-1]))
	case TypeInt32:
		w.WriteString(strconv.FormatInt(int64(int32(binary.LittleEndian.Uint32(v))), 10))
	case TypeTimestamp:
		fmt.Fprintf(w, `{"t":%d,"i":%d}`, binary.LittleEndian.Uint32(v[4:]), binary.LittleEndian.Uint32(v))
	case TypeInt64:
		w.WriteString(strconv.FormatInt(int64(binary.LittleEndian.Uint64(v)), 10))
	case TypeDecimal:
		quote(Decimal128(binary.LittleEndian.Uint64(v), binary.LittleEndian.Uint64(v[8:])))
	default: // undefined, null, code with scope, min and max key
		w.WriteString("null")
	}
	return nil
}

// Decimal128 is an IEEE 754 decimal128 (in the binary integer decimal encoding, as BSON keeps it) as
// MongoDB writes it: 1.5, 0.001, 1.23E+40, NaN, Infinity.
func Decimal128(lo, hi uint64) string {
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
