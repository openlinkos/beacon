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
	"strconv"
	"strings"
	"time"
)

// ErrTooLarge is a value whose JSON would be longer than the limit given.
var ErrTooLarge = errors.New("the value is too large as JSON")

// maxExact is the largest integer a float64 holds exactly (2^53 - 1): beyond it, an Int64 is written
// {"$numberLong": "…"}, as canonical Extended JSON writes every one, so that no reader rounds it.
const maxExact = 1<<53 - 1

// Relaxed writes a document as MongoDB's relaxed Extended JSON (version 2), as mongosh and the drivers
// write it: numbers as JSON numbers (a whole double with .0), and what JSON has no word for in its
// wrapper: {"$oid": …}, {"$date": …}, {"$numberDecimal": …}, {"$binary": {"base64": …, "subType": …}},
// {"$timestamp": …}, {"$regularExpression": …}, {"$numberDouble": "NaN"} and the rest. What it writes
// is at most limit bytes; beyond, ErrTooLarge.
func Relaxed(w *bytes.Buffer, doc []byte, limit int) error {
	return RelaxedValue(w, TypeDocument, doc, limit)
}

// RelaxedValue writes one value of type typ as relaxed Extended JSON, w at most limit bytes after.
func RelaxedValue(w *bytes.Buffer, typ byte, v []byte, limit int) error {
	return writeRelaxed(w, typ, v, 0, limit)
}

func writeRelaxed(w *bytes.Buffer, typ byte, v []byte, depth, limit int) error {
	if w.Len() > limit || typ != TypeDocument && typ != TypeArray && w.Len()+len(v) > limit {
		return fmt.Errorf("%w: over %d KiB", ErrTooLarge, limit>>10)
	}
	quote := func(s string) {
		q, _ := json.Marshal(s)
		w.Write(q)
	}
	wrap := func(key string, inner func()) {
		w.WriteString(`{"` + key + `":`)
		inner()
		w.WriteByte('}')
	}
	switch typ {
	case TypeDouble:
		f := math.Float64frombits(binary.LittleEndian.Uint64(v))
		switch {
		case math.IsNaN(f):
			w.WriteString(`{"$numberDouble":"NaN"}`)
		case math.IsInf(f, 1):
			w.WriteString(`{"$numberDouble":"Infinity"}`)
		case math.IsInf(f, -1):
			w.WriteString(`{"$numberDouble":"-Infinity"}`)
		default:
			s := strconv.FormatFloat(f, 'g', -1, 64)
			if !strings.ContainsAny(s, ".eEn") { // a whole number is written as a double, with .0
				s += ".0"
			}
			w.WriteString(s)
		}
	case TypeString:
		quote(string(v[4 : len(v)-1]))
	case TypeJavaScript:
		wrap("$code", func() { quote(string(v[4 : len(v)-1])) })
	case TypeSymbol:
		wrap("$symbol", func() { quote(string(v[4 : len(v)-1])) })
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
			inner = writeRelaxed(w, t, val, depth+1, limit)
			return inner == nil
		})
		if err = errors.Join(err, inner); err != nil {
			return err
		}
		w.WriteByte(end)
	case TypeBinary:
		w.WriteString(`{"$binary":{"base64":"` + base64.StdEncoding.EncodeToString(v[5:]) + `","subType":"` + hex.EncodeToString(v[4:5]) + `"}}`)
	case TypeObjectID:
		w.WriteString(`{"$oid":"` + hex.EncodeToString(v) + `"}`)
	case TypeBool:
		w.WriteString(strconv.FormatBool(v[0] != 0))
	case TypeDateTime:
		ms := int64(binary.LittleEndian.Uint64(v))
		if t := time.UnixMilli(ms).UTC(); t.Year() >= 1970 && t.Year() <= 9999 {
			wrap("$date", func() { quote(t.Format(time.RFC3339Nano)) })
		} else {
			w.WriteString(`{"$date":{"$numberLong":"` + strconv.FormatInt(ms, 10) + `"}}`)
		}
	case TypeRegex:
		pattern, flags, _ := strings.Cut(string(v[:len(v)-1]), "\x00")
		w.WriteString(`{"$regularExpression":{"pattern":`)
		quote(pattern)
		w.WriteString(`,"options":`)
		quote(flags)
		w.WriteString("}}")
	case TypeDBPointer:
		w.WriteString(`{"$dbPointer":{"$ref":`)
		quote(string(v[4 : 4+int(binary.LittleEndian.Uint32(v))-1]))
		w.WriteString(`,"$id":{"$oid":"` + hex.EncodeToString(v[len(v)-12:]) + `"}}}`)
	case TypeInt32:
		w.WriteString(strconv.FormatInt(int64(int32(binary.LittleEndian.Uint32(v))), 10))
	case TypeTimestamp:
		fmt.Fprintf(w, `{"$timestamp":{"t":%d,"i":%d}}`, binary.LittleEndian.Uint32(v[4:]), binary.LittleEndian.Uint32(v))
	case TypeInt64: // a number, unless a float64 would round it, as JSON's readers (JavaScript, MCP) hold numbers
		n := int64(binary.LittleEndian.Uint64(v))
		if n > maxExact || n < -maxExact {
			w.WriteString(`{"$numberLong":"` + strconv.FormatInt(n, 10) + `"}`)
		} else {
			w.WriteString(strconv.FormatInt(n, 10))
		}
	case TypeDecimal:
		w.WriteString(`{"$numberDecimal":"` + Decimal128(binary.LittleEndian.Uint64(v), binary.LittleEndian.Uint64(v[8:])) + `"}`)
	case TypeCodeScope: // its length, the code (a string), the scope (a document)
		code := v[4:]
		n := int(int32(binary.LittleEndian.Uint32(code)))
		if len(code) < 4 || n < 1 || 4+n > len(code) || code[3+n] != 0 {
			return ErrInvalid
		}
		w.WriteString(`{"$code":`)
		quote(string(code[4 : 3+n]))
		w.WriteString(`,"$scope":`)
		if err := writeRelaxed(w, TypeDocument, code[4+n:], depth+1, limit); err != nil {
			return err
		}
		w.WriteByte('}')
	case TypeUndefined:
		w.WriteString(`{"$undefined":true}`)
	case TypeMinKey:
		w.WriteString(`{"$minKey":1}`)
	case TypeMaxKey:
		w.WriteString(`{"$maxKey":1}`)
	default: // null
		w.WriteString("null")
	}
	return nil
}

// FromExtendedJSON turns a JSON object into a document as FromJSON does, reading MongoDB's Extended JSON
// (canonical or relaxed) as the values it stands for: {"$oid"}, {"$date"}, {"$numberInt"},
// {"$numberLong"}, {"$numberDouble"}, {"$numberDecimal"}, {"$binary"}, {"$timestamp"},
// {"$regularExpression"}, {"$minKey"} and {"$maxKey"}. Any other object, $-key or not ({"$match": …},
// {"$gt": 1}), is a document.
func FromExtendedJSON(s string) ([]byte, error) {
	return fromJSON(s, extended)
}

// end reads the end of a wrapper's object.
func (p jsonParser) end(key string) error {
	if t, err := p.dec.Token(); err != nil || t != json.Delim('}') {
		return fmt.Errorf("%s stands alone in its object", key)
	}
	return nil
}

// extended reads Extended JSON's wrappers.
func extended(p jsonParser, key string) (*element, bool, error) {
	switch key {
	case "$oid", "$date", "$numberInt", "$numberDouble", "$numberDecimal", "$binary", "$timestamp", "$regularExpression", "$minKey", "$maxKey":
	default:
		return nil, false, nil
	}
	e, err := p.wrapped(key)
	if err != nil {
		return nil, true, err
	}
	return e, true, p.end(key)
}

// wrapped reads a wrapper's value, after its key.
func (p jsonParser) wrapped(key string) (*element, error) {
	t, err := p.dec.Token()
	if err != nil {
		return nil, errors.New("not JSON")
	}
	str, isString := t.(string)
	switch key {
	case "$numberInt":
		n, err := strconv.ParseInt(str, 10, 32)
		if !isString || err != nil {
			return nil, errors.New(`$numberInt is a 32-bit integer as a string, such as {"$numberInt": "42"}`)
		}
		return &element{TypeInt32, binary.LittleEndian.AppendUint32(nil, uint32(int32(n)))}, nil
	case "$numberDouble":
		f, err := strconv.ParseFloat(strings.Replace(str, "Infinity", "Inf", 1), 64)
		if !isString || err != nil {
			return nil, errors.New(`$numberDouble is a number as a string, such as {"$numberDouble": "1.5"}`)
		}
		return &element{TypeDouble, binary.LittleEndian.AppendUint64(nil, math.Float64bits(f))}, nil
	case "$numberDecimal":
		lo, hi, err := ParseDecimal128(str)
		if !isString || err != nil {
			return nil, errors.New(`$numberDecimal is a decimal as a string, such as {"$numberDecimal": "1.50"}`)
		}
		return &element{TypeDecimal, binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(nil, lo), hi)}, nil
	case "$oid":
		b, err := hex.DecodeString(str)
		if !isString || err != nil || len(b) != 12 {
			return nil, errors.New(`$oid is 24 hexadecimal digits, such as {"$oid": "65a1b2c3d4e5f60718293a4b"}`)
		}
		return &element{TypeObjectID, b}, nil
	case "$date":
		return p.date(t)
	case "$minKey", "$maxKey":
		if n, ok := t.(json.Number); !ok || n.String() != "1" {
			return nil, fmt.Errorf(`%s is 1, as {"%s": 1}`, key, key)
		}
		if key == "$minKey" {
			return &element{TypeMinKey, nil}, nil
		}
		return &element{TypeMaxKey, nil}, nil
	}
	if t != json.Delim('{') {
		return nil, fmt.Errorf("%s is an object", key)
	}
	fields, err := p.fields()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	switch key {
	case "$binary":
		data, err := base64.StdEncoding.DecodeString(fields["base64"])
		sub, serr := hex.DecodeString(fields["subType"])
		if err != nil || serr != nil || len(sub) != 1 || len(fields) != 2 {
			return nil, errors.New(`$binary is {"base64": "…", "subType": "00"}`)
		}
		return &element{TypeBinary, append(append(binary.LittleEndian.AppendUint32(nil, uint32(len(data))), sub[0]), data...)}, nil
	case "$timestamp":
		ts, terr := strconv.ParseUint(fields["t"], 10, 32)
		inc, ierr := strconv.ParseUint(fields["i"], 10, 32)
		if terr != nil || ierr != nil || len(fields) != 2 {
			return nil, errors.New(`$timestamp is {"t": seconds, "i": increment}`)
		}
		return &element{TypeTimestamp, binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, uint32(inc)), uint32(ts))}, nil
	}
	pattern, ok := fields["pattern"]
	options := fields["options"]
	if !ok || len(fields) > 2 || strings.ContainsRune(pattern+options, 0) {
		return nil, errors.New(`$regularExpression is {"pattern": "…", "options": "…"}`)
	}
	return &element{TypeRegex, []byte(pattern + "\x00" + options + "\x00")}, nil
}

// date reads $date's value: an RFC 3339 time, milliseconds since 1970, or {"$numberLong": "…"}.
func (p jsonParser) date(t json.Token) (*element, error) {
	ms := func(n int64) *element {
		return &element{TypeDateTime, binary.LittleEndian.AppendUint64(nil, uint64(n))}
	}
	switch v := t.(type) {
	case string:
		at, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return nil, errors.New(`$date is a time, such as {"$date": "2026-12-07T09:30:00Z"}`)
		}
		return ms(at.UnixMilli()), nil
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			return nil, errors.New("$date in milliseconds is a whole number")
		}
		return ms(n), nil
	case json.Delim:
		if v == '{' {
			fields, err := p.fields()
			if n, perr := strconv.ParseInt(fields["$numberLong"], 10, 64); err == nil && perr == nil && len(fields) == 1 {
				return ms(n), nil
			}
		}
	}
	return nil, errors.New(`$date is a time, such as {"$date": "2026-12-07T09:30:00Z"}`)
}

// fields reads an object of strings and numbers, its opening read, as text.
func (p jsonParser) fields() (map[string]string, error) {
	out := map[string]string{}
	for {
		t, err := p.dec.Token()
		if err != nil {
			return nil, errors.New("not JSON")
		}
		if t == json.Delim('}') {
			return out, nil
		}
		k, _ := t.(string)
		v, err := p.dec.Token()
		if err != nil {
			return nil, errors.New("not JSON")
		}
		switch x := v.(type) {
		case string:
			out[k] = x
		case json.Number:
			out[k] = x.String()
		default:
			return nil, fmt.Errorf("%s is a string or a number", k)
		}
	}
}

// ParseDecimal128 reads a decimal (1.50, -2E+3, NaN, Infinity) as a decimal128's two halves. It keeps
// every digit given, so that 1.50 stays 1.50; more than 34 significant digits, or an exponent beyond
// decimal128's, is an error rather than rounded.
func ParseDecimal128(s string) (lo, hi uint64, err error) {
	sign := uint64(0)
	body := s
	if b, ok := strings.CutPrefix(body, "-"); ok {
		sign, body = 1<<63, b
	} else {
		body = strings.TrimPrefix(body, "+")
	}
	switch strings.ToLower(body) {
	case "nan":
		return 0, 0x7c00000000000000, nil
	case "inf", "infinity":
		return 0, sign | 0x7800000000000000, nil
	}
	mant, expPart, hasExp := strings.Cut(strings.ToUpper(body), "E")
	exp := 0
	if hasExp {
		e, err := strconv.Atoi(expPart)
		if err != nil {
			return 0, 0, errors.New("not a decimal")
		}
		exp = e
	}
	whole, frac, _ := strings.Cut(mant, ".")
	digits := strings.TrimLeft(whole+frac, "0")
	exp -= len(frac)
	if whole+frac == "" || strings.Trim(whole+frac, "0123456789") != "" {
		return 0, 0, errors.New("not a decimal")
	}
	if len(digits) > 34 {
		return 0, 0, errors.New("more than 34 significant digits")
	}
	if exp < -6176 || exp > 6111 {
		return 0, 0, errors.New("an exponent beyond decimal128's")
	}
	var cHi, cLo uint64
	for _, d := range digits { // the coefficient, times ten plus each digit, in 128 bits
		h1, l1 := mul10(cHi, cLo)
		cLo = l1 + uint64(d-'0')
		cHi = h1
		if cLo < l1 {
			cHi++
		}
	}
	return cLo, sign | uint64(exp+6176)<<49 | cHi, nil
}

// mul10 is a 128-bit number times ten.
func mul10(hi, lo uint64) (uint64, uint64) {
	h8, l8 := hi<<3|lo>>61, lo<<3
	h2, l2 := hi<<1|lo>>63, lo<<1
	l := l8 + l2
	h := h8 + h2
	if l < l8 {
		h++
	}
	return h, l
}
