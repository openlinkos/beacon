package webauthn

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math"
	"testing"

	"github.com/openlinkos/beacon/internal/testutil/softkey"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The examples of RFC 8949, appendix A, that this decoder takes.
func TestCBORDecodesTheRFCExamples(t *testing.T) {
	ints := map[string]int64{
		"00": 0, "17": 23, "1818": 24, "1903e8": 1000, "1a000f4240": 1000000, "1b000000e8d4a51000": 1000000000000,
		"20": -1, "29": -10, "3863": -100, "3903e7": -1000, "3b7fffffffffffffff": math.MinInt64,
	}
	for in, want := range ints {
		v, err := DecodeAll(unhex(t, in))
		if err != nil || v.Kind != KindInt || v.Int != want {
			t.Errorf("%s: %+v %v, want %d", in, v, err, want)
		}
	}
	if v, err := DecodeAll(unhex(t, "4401020304")); err != nil || v.Kind != KindBytes || !bytes.Equal(v.Bytes, []byte{1, 2, 3, 4}) {
		t.Errorf("bytes: %+v %v", v, err)
	}
	if v, err := DecodeAll(unhex(t, "62c3bc")); err != nil || v.Kind != KindText || v.Text != "ü" {
		t.Errorf("text: %+v %v", v, err)
	}
	if v, err := DecodeAll(unhex(t, "8301820203820405")); err != nil || v.Kind != KindArray || len(v.Array) != 3 || v.Array[2].Array[1].Int != 5 {
		t.Errorf("array: %+v %v", v, err)
	}
	v, err := DecodeAll(unhex(t, "a26161016162820203"))
	if err != nil || v.Kind != KindMap {
		t.Fatalf("map: %+v %v", v, err)
	}
	if a, ok := v.GetText("a"); !ok || a.Int != 1 {
		t.Errorf("map a: %+v", a)
	}
	if b, ok := v.GetText("b"); !ok || len(b.Array) != 2 {
		t.Errorf("map b: %+v", b)
	}
	for in, want := range map[string]Kind{"f4": KindBool, "f5": KindBool, "f6": KindNull, "f7": KindUndefined, "f0": KindSimple, "f8ff": KindSimple} {
		if v, err := DecodeAll(unhex(t, in)); err != nil || v.Kind != want {
			t.Errorf("%s: %+v %v", in, v, err)
		}
	}
	for in, want := range map[string]float64{"f93c00": 1, "f9c400": -4, "f93e00": 1.5, "fa47c35000": 100000, "fb3ff199999999999a": 1.1, "f90001": 5.960464477539063e-8} {
		if v, err := DecodeAll(unhex(t, in)); err != nil || v.Kind != KindFloat || v.Float != want {
			t.Errorf("%s: %+v %v, want %v", in, v, err, want)
		}
	}
	if v, err := DecodeAll(unhex(t, "f97c00")); err != nil || !math.IsInf(v.Float, 1) {
		t.Errorf("infinity: %+v %v", v, err)
	}
	// a tag is dropped, what it marks kept
	if v, err := DecodeAll(unhex(t, "c11a514b67b0")); err != nil || v.Kind != KindInt || v.Int != 1363896240 {
		t.Errorf("a tag: %+v %v", v, err)
	}
	// Decode leaves what follows
	v, rest, err := Decode(unhex(t, "0102"))
	if err != nil || v.Int != 1 || !bytes.Equal(rest, []byte{2}) {
		t.Errorf("Decode: %+v %x %v", v, rest, err)
	}
	if _, err := DecodeAll(unhex(t, "0102")); !errors.Is(err, ErrCBOR) {
		t.Errorf("trailing bytes: %v", err)
	}
}

// Malformed input fails with ErrCBOR, never panics, and never makes more than the input could hold.
func TestCBORMalformed(t *testing.T) {
	deep := bytes.Repeat([]byte{0x81}, maxDepth+2) // arrays in arrays
	deep = append(deep, 0x00)
	deepMap := bytes.Repeat([]byte{0xa1, 0x01}, maxDepth+2)
	deepMap = append(deepMap, 0x00)
	deepTags := bytes.Repeat([]byte{0xc1}, maxDepth+2)
	deepTags = append(deepTags, 0x00)
	many := append(softkey.Head(4, maxItems+1), bytes.Repeat([]byte{0x00}, maxItems+1)...)
	cases := map[string][]byte{
		"empty":                       {},
		"a truncated argument":        unhex(t, "19"),
		"a truncated 8-byte argument": unhex(t, "1b0000"),
		"a truncated byte string":     unhex(t, "4401"),
		"a truncated text string":     unhex(t, "64616263"),
		"a truncated array":           unhex(t, "830102"),
		"a truncated map":             unhex(t, "a20102"),
		"a map key without its value": unhex(t, "a101"),
		"a huge byte string":          softkey.Head(2, math.MaxUint64),
		"a huge text string":          softkey.Head(3, 1<<62),
		"a huge array":                softkey.Head(4, math.MaxUint32),
		"a huge map":                  softkey.Head(5, math.MaxUint64),
		"an array longer than left":   append(softkey.Head(4, 1000), make([]byte, 999)...),
		"a map longer than left":      append(softkey.Head(5, 500), make([]byte, 999)...),
		"nested too deep":             deep,
		"maps nested too deep":        deepMap,
		"tags nested too deep":        deepTags,
		"too many items":              many,
		"an indefinite byte string":   unhex(t, "5f42010243030405ff"),
		"an indefinite array":         unhex(t, "9f0102ff"),
		"an indefinite map":           unhex(t, "bf6161f5ff"),
		"a break on its own":          unhex(t, "ff"),
		"reserved information":        unhex(t, "1c"),
		"a simple value below 32":     unhex(t, "f818"),
		"an integer too large":        unhex(t, "1b8000000000000000"),
		"an integer too small":        unhex(t, "3b8000000000000000"),
		"text that is not UTF-8":      unhex(t, "62c328"),
		"a duplicate map key":         unhex(t, "a201010103"),
		"a duplicate text key":        unhex(t, "a2616101616102"),
		"an array as a map key":       unhex(t, "a18001"),
	}
	for name, in := range cases {
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("%s: panic %v", name, p)
				}
			}()
			if v, err := DecodeAll(in); !errors.Is(err, ErrCBOR) {
				t.Errorf("%s: %+v %v, want ErrCBOR", name, v, err)
			}
		}()
	}

	// exactly maxDepth deep, and exactly maxItems items, are fine
	ok := append(bytes.Repeat([]byte{0x81}, maxDepth), 0x00)
	if _, err := DecodeAll(ok); err != nil {
		t.Errorf("%d deep: %v", maxDepth, err)
	}
	full := append(softkey.Head(4, maxItems-1), bytes.Repeat([]byte{0x00}, maxItems-1)...)
	if _, err := DecodeAll(full); err != nil {
		t.Errorf("%d items: %v", maxItems, err)
	}
}

// A header that claims far more than the input holds allocates nothing for it.
func TestCBORDoesNotAllocateForClaims(t *testing.T) {
	inputs := [][]byte{
		softkey.Head(4, math.MaxUint32),
		softkey.Head(5, math.MaxUint32),
		softkey.Head(2, math.MaxUint32),
		append(softkey.Head(4, 60000), make([]byte, 60000)...), // fits the bytes, not the item budget
	}
	for i, in := range inputs {
		allocs := testing.AllocsPerRun(10, func() { _, _ = DecodeAll(in) })
		if allocs > 10 {
			t.Errorf("input %d: %v allocations", i, allocs)
		}
	}
}

// Random and cut-short input never panics.
func TestCBORFuzzish(t *testing.T) {
	k := softkey.New(softkey.ES256)
	att := softkey.Encode(map[any]any{"fmt": "none", "attStmt": map[any]any{}, "authData": k.COSE()})
	for n := range len(att) {
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("cut at %d: panic %v", n, p)
				}
			}()
			_, _ = DecodeAll(att[:n])
		}()
	}
	seed := uint32(1)
	buf := make([]byte, 64)
	for range 20000 {
		for i := range buf {
			seed = seed*1664525 + 1013904223
			buf[i] = byte(seed >> 24)
		}
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("%x: panic %v", buf, p)
				}
			}()
			_, _, _ = Decode(buf)
		}()
	}
}

func FuzzCBOR(f *testing.F) {
	f.Add(softkey.New(softkey.ES256).COSE())
	f.Add([]byte{0xa2, 0x61, 0x61, 0x01, 0x61, 0x62, 0x82, 0x02, 0x03})
	f.Fuzz(func(_ *testing.T, in []byte) {
		_, _, _ = Decode(in)
		_, _ = ParsePublicKey(in)
	})
}
