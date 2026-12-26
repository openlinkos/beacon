package mask

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/rand"
	"net/url"
	"strings"
	"testing"
)

const pw = `p@ss "w'ord" <&/9>`

func TestValuesAreFoundInEachForm(t *testing.T) {
	m := New(Secret{pw, "[secret:db]", false})
	j, _ := json.Marshal(map[string]string{"password": pw})
	for what, text := range map[string]string{
		"as it is": "x " + pw + " y", "json": string(j), "a query": "?p=" + url.QueryEscape(pw), "a path": "/p/" + url.PathEscape(pw),
		"base64": base64.StdEncoding.EncodeToString([]byte(pw)), "base64 for a URL": base64.RawURLEncoding.EncodeToString([]byte(pw)),
		"base64 of a line": base64.StdEncoding.EncodeToString([]byte(pw + "\n")), "hex": hex.EncodeToString([]byte(pw)),
		"a shell's quotes": `'` + strings.ReplaceAll(pw, `'`, `'\''`) + `'`,
	} {
		got := m.String(text)
		if !strings.Contains(got, "[secret:db]") || strings.Contains(got, "ss ") || strings.Contains(got, "w'") {
			t.Errorf("%s: %q", what, got)
		}
	}
	if m.String("nothing here") != "nothing here" || (*Masker)(nil).String("x") != "x" {
		t.Error("text without a value changed")
	}
	if New(Secret{"abc", "[secret:x]", false}) != nil || New(Secret{" ab \n", "[secret:x]", false}) != nil {
		t.Error("a value too short to look for")
	}
}

func TestAnEchoThatReadsBackslashes(t *testing.T) {
	m := New(Secret{`a\nb\\c\td`, "[secret:x]", false})
	if got := m.String("a\nb\\c\td " + `a\nb\\c\td`); got != "[secret:x] [secret:x]" {
		t.Error(got)
	}
}

func TestLinesOfAKeyAreFound(t *testing.T) {
	key := "-----BEGIN KEY-----\nAAAAB3NzaC1yc2E\nQmVhY29uIGlzIG\n-----END KEY-----\n"
	m := New(Secret{key, "[secret:key]", false})
	if got := m.String("a " + key + "b"); got != "a [secret:key]b" {
		t.Errorf("the key: %q", got)
	}
	if got := m.String("-----BEGIN KEY-----\r\nAAAAB3NzaC1yc2E\r\n"); got != "-----BEGIN KEY-----\r\n[secret:key]\r\n" {
		t.Errorf("a line of it: %q", got)
	}
}

func TestOverlappingValuesLeaveNothing(t *testing.T) {
	m := New(Secret{"abcdef", "[1]", false}, Secret{"defghi", "[2]", false}, Secret{"abcdefxyz", "[3]", false})
	for text, want := range map[string]string{
		"-abcdefghi-": "-[1]-", "-abcdefxyz-": "-[3]-", "abcdefabcdef": "[1][1]", "abcdefxy": "[1]xy", "abcabcdef": "abc[1]", "defghidefghi.": "[2][2].",
	} {
		if got := m.String(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

func TestALabelNeverSaysAValue(t *testing.T) {
	m := New(Secret{"hunter22", "[secret:hunter22]", false})
	if got := m.String("is hunter22"); got != "is [secret]" {
		t.Error(got)
	}
}

// TestPiecesReadAsOneText: however a text is cut into pieces, what comes out is the same as of the whole,
// and no piece that came out before the end holds the beginning of a value.
func TestPiecesReadAsOneText(t *testing.T) {
	m := New(Secret{"s3cret-value", "[A]", false}, Secret{"value-other", "[B]", false}, Secret{"line one long\nline two long", "[C]", false})
	rng := rand.New(rand.NewSource(1))
	parts := []string{"s3cret-value", "value-other", "s3cret-", "value", "line one long", "\n", "line two long", " ", "s3", "x", "-other"}
	for range 2000 {
		var text strings.Builder
		for range rng.Intn(8) {
			text.WriteString(parts[rng.Intn(len(parts))])
		}
		whole, s, got := text.String(), m.Stream(), ""
		for b := []byte(whole); len(b) > 0; {
			n := 1 + rng.Intn(len(b))
			got += string(s.Next(b[:n]))
			b = b[n:]
		}
		got += string(s.Rest())
		if want := m.String(whole); got != want {
			t.Fatalf("%q in pieces: %q, want %q", whole, got, want)
		}
		if strings.Contains(got, "s3cret-value") || strings.Contains(got, "value-other") {
			t.Fatalf("%q: %q", whole, got)
		}
	}
	s := m.Stream()
	if got := string(s.Next([]byte("a s3cret-"))); got != "a " {
		t.Errorf("the beginning of a value came out: %q", got)
	}
}

func TestColoursInsideAValue(t *testing.T) {
	m := New(Secret{"s3cret-value", "[A]", false}, Secret{"line one long\nline two long", "[C]", false})
	for text, want := range map[string]string{
		"x s3\x1b[01;31m\x1b[Kcret\x1b[m-value.": "x [A].",
		"\x1b[32ms3cret-value\x1b[0m":            "\x1b[32m[A]\x1b[0m",
		"s3\x1b]0;title\x07cret-value":           "s3\x1b]0;title\x07cret-value",
		"line one long\r\nline two long":         "[C]",
		"s3cret\x1b[1":                           "s3cret\x1b[1",
	} {
		if got := m.String(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
		s, got := m.Stream(), ""
		for i := range len(text) {
			got += string(s.Next([]byte(text[i : i+1])))
		}
		if got += string(s.Rest()); got != want {
			t.Errorf("%q a byte at a time: %q, want %q", text, got, want)
		}
	}
	s, n := m.Stream(), 0 // what never ends is not kept for ever
	for range 5000 {
		n += len(s.Next([]byte("s\x1b[1m")))
	}
	if n == 0 || len(s.held) > 2*maxColours {
		t.Errorf("%d bytes came out, %d are held", n, len(s.held))
	}
}
