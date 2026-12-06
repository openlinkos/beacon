package resp

import (
	"bufio"
	"errors"
	"slices"
	"strings"
	"testing"
)

func read(s string, lim Limits) (Reply, error) {
	return Read(bufio.NewReaderSize(strings.NewReader(s), 64), lim)
}

func TestRead(t *testing.T) {
	r, err := read("*3\r\n$3\r\nfoo\r\n:42\r\n*2\r\n+OK\r\n$-1\r\n", Limits{})
	if err != nil || r.Type != '*' || r.Count != 3 || len(r.Elems) != 3 || r.Elems[0].Text != "foo" || r.Elems[1].Int != 42 ||
		r.Elems[2].Elems[0].Text != "OK" || !r.Elems[2].Elems[1].Nil || r.Cut {
		t.Fatalf("%+v %v", r, err)
	}
	// RESP 3: a map, a set, a double, a boolean, null, a big number, a verbatim string, an attribute before a reply
	r, err = read("|1\r\n+ttl\r\n:3\r\n%2\r\n+a\r\n~1\r\n,1.5\r\n+b\r\n#t\r\n", Limits{})
	if err != nil || r.Type != '%' || r.Count != 2 || len(r.Elems) != 4 || r.Elems[1].Type != '~' || r.Elems[1].Elems[0].Text != "1.5" || r.Elems[3].Int != 1 {
		t.Fatalf("RESP 3: %+v %v", r, err)
	}
	if r, err := read("=9\r\ntxt:hello\r\n", Limits{}); err != nil || r.Text != "hello" || r.Size != 9 {
		t.Errorf("verbatim: %+v %v", r, err)
	}
	if r, err := read("-WRONGTYPE Operation against a key\r\n", Limits{}); err != nil || r.Type != '-' || r.Text != "WRONGTYPE Operation against a key" {
		t.Errorf("an error: %+v %v", r, err)
	}
	// limits: the strings' bytes and the elements kept, the rest counted
	r, err = read("*3\r\n$5\r\nabcde\r\n$5\r\nfghij\r\n$5\r\nklmno\r\n", Limits{Bytes: 7, Elements: 2})
	if err != nil || r.Count != 3 || len(r.Elems) != 2 || r.Elems[0].Text != "abcde" || r.Elems[1].Text != "fg" || !r.Elems[1].Cut || !r.Cut {
		t.Fatalf("limits: %+v %v", r, err)
	}
	// skimmed: type, size and count, an error's text
	r, err = Skim(bufio.NewReader(strings.NewReader("*2\r\n$5\r\nhello\r\n$3\r\nyou\r\n")))
	if err != nil || r.Count != 2 || len(r.Elems) != 0 {
		t.Errorf("skim: %+v %v", r, err)
	}
	if r, err := Skim(bufio.NewReader(strings.NewReader("$11\r\nhello world\r\n"))); err != nil || r.Text != "" || r.Size != 11 {
		t.Errorf("skim a string: %+v %v", r, err)
	}
	for _, bad := range []string{"hello\r\n", "$x\r\n", "*-2\r\n", "$5\r\nab\r\n", "$2\r\nabcd", ":x\r\n", "#x\r\n", strings.Repeat("*1\r\n", 100) + ":1\r\n"} {
		if _, err := read(bad, Limits{}); err == nil {
			t.Errorf("%q read", bad)
		} else if !errors.Is(err, ErrProtocol) && !strings.Contains(err.Error(), "EOF") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := Line(bufio.NewReaderSize(strings.NewReader("+"+strings.Repeat("x", 100)+"\r\n"), 16)); !errors.Is(err, ErrProtocol) {
		t.Errorf("a long line: %v", err)
	}
}

func TestSplitAndQuote(t *testing.T) {
	for in, want := range map[string][]string{
		`SET k v`:               {"SET", "k", "v"},
		`  SET   "a b"  'c d' `: {"SET", "a b", "c d"},
		`SET k "a\"b\n\x41\\"`:  {"SET", "k", "a\"b\nA\\"},
		`SET k 'it\'s'`:         {"SET", "k", "it's"},
		`SET k ""`:              {"SET", "k", ""},
		"":                      nil,
		`HSET h "f" "ä"`:        {"HSET", "h", "f", "ä"},
		`ECHO "\xzz"`:           {"ECHO", "xzz"},
	} {
		got, err := Split(in)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{`SET "a`, `SET 'a`, `SET "a"b`} {
		if _, err := Split(bad); err == nil {
			t.Errorf("%q split", bad)
		}
	}
	for in, want := range map[string]string{"plain": "plain", "a b": `"a b"`, "": `""`, "q\"": `"q\""`, "\x01": `"\x01"`, "ä": `"ä"`} {
		if got := Quote(in); got != want {
			t.Errorf("Quote(%q) = %s", in, got)
		}
		if back, err := Split("X " + Quote(in)); err != nil || len(back) != 2 || back[1] != in {
			t.Errorf("%q does not read back: %q %v", in, back, err)
		}
	}
	if got := string(AppendCommand(nil, "SET", "k", "")); got != "*3\r\n$3\r\nSET\r\n$1\r\nk\r\n$0\r\n\r\n" {
		t.Errorf("a command: %q", got)
	}
}

// Whatever a server sends, reading it does not panic.
func FuzzRead(f *testing.F) {
	for _, s := range []string{"*2\r\n$1\r\na\r\n:1\r\n", "%1\r\n+a\r\n_\r\n", "|1\r\n+a\r\n+b\r\n:1\r\n", "=5\r\ntxt:a\r\n"} {
		f.Add(s)
	}
	f.Fuzz(func(_ *testing.T, s string) {
		_, _ = read(s, Limits{Bytes: 100, Elements: 10})
		_, _ = Skim(bufio.NewReaderSize(strings.NewReader(s), 64))
		_, _ = Split(s)
	})
}
