package bson

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// before1970 is a date (in milliseconds) that relaxed Extended JSON writes as a number.
var before1970 int64 = -62135596800001

// every is a document of every type BSON has.
func every() []byte {
	oid := []byte{0x65, 0xa1, 0xb2, 0xc3, 0xd4, 0xe5, 0xf6, 0x07, 0x18, 0x29, 0x3a, 0x4b}
	code := binary.LittleEndian.AppendUint32(nil, 6)
	code = append(append(code, "x + 1"...), 0)
	scope := Document(Int32("x", 1))
	cws := binary.LittleEndian.AppendUint32(nil, uint32(4+len(code)+len(scope)))
	cws = append(append(cws, code...), scope...)
	ptr := append(binary.LittleEndian.AppendUint32(nil, 9), "shop.orders\x00"[:9]...)
	ptr = append(ptr[:4], "shop.ord\x00"...)
	ptr = append(ptr, oid...)
	return Document(
		Double("d", 1), Double("half", 0.5), Double("nan", math.NaN()), Double("inf", math.Inf(-1)),
		String("s", "a\"b"), Elem(TypeDocument, "doc", Document(Int32("n", 1))), Elem(TypeArray, "arr", Document(String("0", "x"), Bool("1", true))),
		Elem(TypeBinary, "bin", append(binary.LittleEndian.AppendUint32(nil, 2), 4, 1, 2)), Elem(TypeUndefined, "undef", nil),
		Elem(TypeObjectID, "_id", oid), Bool("f", false), Elem(TypeDateTime, "at", binary.LittleEndian.AppendUint64(nil, 1733563800123)),
		Elem(TypeDateTime, "old", binary.LittleEndian.AppendUint64(nil, uint64(before1970))), Elem(TypeNull, "null", nil),
		Elem(TypeRegex, "re", []byte("^a\x00i\x00")), Elem(TypeDBPointer, "ptr", ptr), Elem(TypeJavaScript, "js", code),
		Elem(TypeSymbol, "sym", code), Elem(TypeCodeScope, "cws", cws), Int32("i", -7),
		Elem(TypeTimestamp, "ts", binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, 7), 1733563800)), Int64("l", 1<<40),
		Elem(TypeDecimal, "dec", binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(nil, 150), 0x303c000000000000)),
		Elem(TypeMinKey, "min", nil), Elem(TypeMaxKey, "max", nil))
}

func TestRelaxed(t *testing.T) {
	var b bytes.Buffer
	if err := Relaxed(&b, every(), 1<<20); err != nil {
		t.Fatal(err)
	}
	want := `{"d":1.0,"half":0.5,"nan":{"$numberDouble":"NaN"},"inf":{"$numberDouble":"-Infinity"},"s":"a\"b","doc":{"n":1},` +
		`"arr":["x",true],"bin":{"$binary":{"base64":"AQI=","subType":"04"}},"undef":{"$undefined":true},` +
		`"_id":{"$oid":"65a1b2c3d4e5f60718293a4b"},"f":false,"at":{"$date":"2024-12-07T09:30:00.123Z"},` +
		`"old":{"$date":{"$numberLong":"-62135596800001"}},"null":null,"re":{"$regularExpression":{"pattern":"^a","options":"i"}},` +
		`"ptr":{"$dbPointer":{"$ref":"shop.ord","$id":{"$oid":"65a1b2c3d4e5f60718293a4b"}}},"js":{"$code":"x + 1"},"sym":{"$symbol":"x + 1"},` +
		`"cws":{"$code":"x + 1","$scope":{"x":1}},"i":-7,"ts":{"$timestamp":{"t":1733563800,"i":7}},"l":1099511627776,` +
		`"dec":{"$numberDecimal":"1.50"},"min":{"$minKey":1},"max":{"$maxKey":1}}`
	if b.String() != want {
		t.Errorf("got  %s\nwant %s", b.String(), want)
	}
	if !json.Valid(b.Bytes()) {
		t.Error("not JSON")
	}
	b.Reset()
	if err := Relaxed(&b, every(), 100); err == nil {
		t.Error("over the limit")
	}
	// an Int64 a float64 would round is wrapped, as JSON's readers (JavaScript, MCP) hold numbers
	b.Reset()
	if err := Relaxed(&b, Document(Int64("exact", 1<<53-1), Int64("big", 1<<53+1), Int64("low", -(1<<53+1))), 1<<20); err != nil {
		t.Fatal(err)
	}
	if want := `{"exact":9007199254740991,"big":{"$numberLong":"9007199254740993"},"low":{"$numberLong":"-9007199254740993"}}`; b.String() != want {
		t.Errorf("got  %s\nwant %s", b.String(), want)
	}
}

// What Relaxed writes, FromExtendedJSON reads back to the same document.
func TestExtendedJSONRoundTrip(t *testing.T) {
	src := Document(String("find", "orders"), Elem(TypeDocument, "filter", Document(
		Elem(TypeObjectID, "_id", bytes.Repeat([]byte{0xab}, 12)), Elem(TypeDateTime, "at", binary.LittleEndian.AppendUint64(nil, 1733563800123)),
		Int64("big", 1<<40), Int32("small", 3), Double("x", 2), Elem(TypeBinary, "b", append(binary.LittleEndian.AppendUint32(nil, 1), 0, 7)),
		Elem(TypeRegex, "re", []byte("^a\x00i\x00")),
		Elem(TypeTimestamp, "ts", binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(nil, 1), 2)),
		Elem(TypeDecimal, "dec", binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(nil, 150), 0x303c000000000000)),
		Elem(TypeMinKey, "min", nil), Double("nan", math.Inf(1)),
		Elem(TypeDocument, "op", Document(Int32("$gt", 1))))))
	var b bytes.Buffer
	if err := Relaxed(&b, src, 1<<20); err != nil {
		t.Fatal(err)
	}
	back, err := FromExtendedJSON(b.String())
	if err != nil {
		t.Fatalf("%s: %v", b.String(), err)
	}
	if !bytes.Equal(back, src) {
		var again bytes.Buffer
		_ = Relaxed(&again, back, 1<<20)
		t.Errorf("round trip:\n%s\n%s", b.String(), again.String())
	}
	// canonical forms too
	doc, err := FromExtendedJSON(`{"x": 1, "a": {"$numberInt": "5"}, "b": {"$numberLong": "6"}, "c": {"$numberDouble": "-Infinity"}, "d": {"$date": {"$numberLong": "5"}}, "e": {"$date": 7}}`)
	if err != nil {
		t.Fatal(err)
	}
	if typ, v, _ := Find(doc, "a"); typ != TypeInt32 || binary.LittleEndian.Uint32(v) != 5 {
		t.Errorf("$numberInt: %x", typ)
	}
	if typ, v, _ := Find(doc, "e"); typ != TypeDateTime || binary.LittleEndian.Uint64(v) != 7 {
		t.Errorf("$date of a number: %x", typ)
	}
	for in, want := range map[string]string{
		`{"$db": "x", "ping": 1}`:              "$db",
		`{"ping": 1, "$db": "x"}`:              "$db",
		`{"x": {"$oid": "zz"}}`:                "$oid",
		`{"x": {"$oid": "ab", "y": 1}}`:        "$oid",
		`{"x": {"$numberDecimal": "1e9999"}}`:  "$numberDecimal",
		`{"x": {"$date": "yesterday"}}`:        "$date",
		`{"x": {"$binary": "AA=="}}`:           "$binary",
		`{"$oid": "65a1b2c3d4e5f60718293a4b"}`: "the first key",
		`{}`:                                   "name and value",
		`[1]`:                                  "a JSON object",
	} {
		if _, err := FromExtendedJSON(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", in, err)
		}
	}
	// a probe's command reads $numberLong alone: another wrapper is a document there
	doc, err = FromJSON(`{"ping": 1, "x": {"$oid": "65a1b2c3d4e5f60718293a4b"}}`)
	if typ, _, _ := Find(doc, "x"); err != nil || typ != TypeDocument {
		t.Errorf("FromJSON's $oid: %x %v", typ, err)
	}
}

func TestParseDecimal128(t *testing.T) {
	for _, s := range []string{"0", "1.50", "-2", "0.001", "1.234E-7", "1E+3", "12345678901234567", "9.999999999999999999999999999999999E+6144",
		"NaN", "Infinity", "-Infinity", "1E-6176"} {
		lo, hi, err := ParseDecimal128(s)
		if err != nil {
			t.Errorf("%s: %v", s, err)
			continue
		}
		if got := Decimal128(lo, hi); got != s {
			t.Errorf("%s: %s", s, got)
		}
	}
	for _, s := range []string{"", "1.2.3", "abc", "1" + strings.Repeat("0", 34), "1E99999"} {
		if _, _, err := ParseDecimal128(s); err == nil {
			t.Errorf("%q read", s)
		}
	}
}

// Whatever a server sends, reading it does not panic.
func FuzzRelaxed(f *testing.F) {
	doc := every()
	f.Add(doc)
	for i := range doc {
		f.Add(doc[:i])
		b := bytes.Clone(doc)
		b[i] ^= 0xff
		f.Add(b)
	}
	f.Fuzz(func(_ *testing.T, b []byte) {
		var w bytes.Buffer
		_ = Relaxed(&w, b, 1<<20)
		w.Reset()
		_ = AppendJSON(&w, TypeDocument, b, 1<<20)
		_, _ = Parse(b)
	})
}

// Whatever a command says, it turns into BSON that reads back, or into an error.
func FuzzFromExtendedJSON(f *testing.F) {
	for _, s := range []string{`{"find": "x", "filter": {"_id": {"$oid": "65a1b2c3d4e5f60718293a4b"}, "at": {"$date": "2026-12-07T00:00:00Z"}}}`,
		`{"a": {"$numberDecimal": "1.5"}, "b": {"$binary": {"base64": "AA==", "subType": "00"}}}`, `{"x": {"$timestamp": {"t": 1, "i": 2}}}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		b, err := FromExtendedJSON(s)
		if err != nil {
			return
		}
		var w bytes.Buffer
		if err := Relaxed(&w, b, 1<<24); err != nil {
			t.Fatalf("%q: %v", s, err)
		}
	})
}
