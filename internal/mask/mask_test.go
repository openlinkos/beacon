package mask

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"math/rand"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

const pw = `p@ss "w'ord" <&/9>`

func TestValuesAreFoundInEachForm(t *testing.T) {
	m := New(Secret{pw, "[secret:db]"})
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
	if New(Secret{"abc", "[secret:x]"}) != nil || New(Secret{" ab \n", "[secret:x]"}) != nil {
		t.Error("a value too short to look for")
	}
}

func TestAnEchoThatReadsBackslashes(t *testing.T) {
	m := New(Secret{`a\nb\\c\td`, "[secret:x]"})
	if got := m.String("a\nb\\c\td " + `a\nb\\c\td`); got != "[secret:x] [secret:x]" {
		t.Error(got)
	}
}

func TestLinesOfAKeyAreFound(t *testing.T) {
	key := "-----BEGIN KEY-----\nAAAAB3NzaC1yc2E\nQmVhY29uIGlzIG\n-----END KEY-----\n"
	m := New(Secret{key, "[secret:key]"})
	if got := m.String("a " + key + "b"); got != "a [secret:key]b" {
		t.Errorf("the key: %q", got)
	}
	if got := m.String("-----BEGIN KEY-----\r\nAAAAB3NzaC1yc2E\r\n"); got != "-----BEGIN KEY-----\r\n[secret:key]\r\n" {
		t.Errorf("a line of it: %q", got)
	}
}

func TestOverlappingValuesLeaveNothing(t *testing.T) {
	m := New(Secret{"abcdef", "[1]"}, Secret{"defghi", "[2]"}, Secret{"abcdefxyz", "[3]"})
	for text, want := range map[string]string{
		"-abcdefghi-": "-[1]-", "-abcdefxyz-": "-[3]-", "abcdefabcdef": "[1][1]", "abcdefxy": "[1]xy", "abcabcdef": "abc[1]", "defghidefghi.": "[2][2].",
	} {
		if got := m.String(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

func TestALabelNeverSaysAValue(t *testing.T) {
	m := New(Secret{"hunter22", "[secret:hunter22]"})
	if got := m.String("is hunter22"); got != "is [secret]" {
		t.Error(got)
	}
}

// TestPiecesReadAsOneText: however a text is cut into pieces, what comes out is the same as of the whole.
func TestPiecesReadAsOneText(t *testing.T) {
	m := New(Secret{"s3cret-value", "[A]"}, Secret{"value-other", "[B]"}, Secret{"line one long\nline two long", "[C]"})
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
}

// TestControlsInsideAValue: whatever a terminal takes for a control and does not show may stand inside a value,
// whose characters go and whose controls stay.
func TestControlsInsideAValue(t *testing.T) {
	m := New(Secret{"s3cret-value", "[A]"}, Secret{"line one long\nline two long", "[C]"})
	for text, want := range map[string]string{
		"x s3\x1b[01;31m\x1b[Kcret\x1b[m-value.":      "x [A]\x1b[01;31m\x1b[K\x1b[m.",
		"\x1b[32ms3cret-value\x1b[0m":                 "\x1b[32m[A]\x1b[0m",
		"s3\x1b]0;title\x07cret-value":                "[A]\x1b]0;title\x07",
		"s3\x1b]0;title\x1b\\cret-value":              "[A]\x1b]0;title\x1b\\",
		"s3\x1b(B\x1b[mcret-value":                    "[A]\x1b(B\x1b[m", // tput sgr0
		"s3\x1bPq#0\x1b\\cret-value":                  "[A]\x1bPq#0\x1b\\",
		"s3\x1b7\x1b=cret-\x1b8value":                 "[A]\x1b7\x1b=\x1b8",
		"s\x003\x00c\x00r\x00e\x00t\x00-value\x00":    "[A]\x00\x00\x00\x00\x00\x00\x00",
		"s3cx\bret-value":                             "[A]x\b", // struck over
		"s3cxyz\x1b[3Dret-value":                      "[A]xyz\x1b[3D",
		"s\bs3\b3cret-value":                          "s\b[A]3\b",
		"s3\u009b31mcret-\u200bvalue\x7f\x07":         "[A]\u009b31m\u200b\x7f\x07",
		"\x1b]0;s3cret-value\x07$":                    "\x1b]0;[A]\x07$", // in a title
		"\x1b]0;s3cret-value and no end":              "\x1b]0;[A] and no end",
		"line one long\r\nline two long":              "[C]",
		"line one long\x1b[K\r\n\x1b[1mline two long": "[C]\x1b[K\x1b[1m",
		"s3cret\x1b[1":                                "s3cret\x1b[1",
		"\bs3cret\b":                                  "\bs3cret\b",
	} {
		got := m.String(text)
		if got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
		s, pieces := m.Stream(), ""
		for i := range len(text) {
			pieces += string(s.Next([]byte(text[i : i+1])))
		}
		if pieces += string(s.Rest()); pieces != m.String(text) {
			t.Errorf("%q a byte at a time: %q", text, pieces)
		}
	}
	s, n := m.Stream(), 0 // controls without an end are not kept for ever
	for range 3 << 20 / 4 {
		n += len(s.Next([]byte("\x1b[1m")))
	}
	if n == 0 || cap(s.held) > 4*maxControls {
		t.Errorf("%d bytes came out, there is room for %d", n, cap(s.held))
	}
}

// TestAGuessIsNotAnswered: a text that holds the value but for its last character comes out as any other text of
// its length does: as it is, and in the same pieces, wherever it is cut.
func TestAGuessIsNotAnswered(t *testing.T) {
	const value = "sk-live-Zq8vN4tR7wXc2LpD6hJm"
	m := New(Secret{value, "[secret:x]"})
	forms := map[string]string{"as it is": value, "in hexadecimal": hex.EncodeToString([]byte(value)), "in base64": base64.RawStdEncoding.EncodeToString([]byte(value)),
		"in lines": "736b2d6c 6976652d\n5a713876 4e347452\n37775863 324c7044\n36684a6d", "escaped": strings.ReplaceAll(url.QueryEscape(value), "Z", "%5A")}
	for what, form := range forms {
		if got := m.String(form); got != "[secret:x]" {
			t.Fatalf("%s the value is not found: %q", what, got)
		}
		for n := 1; n < len(form); n++ {
			guess, other := form[:n], strings.Repeat("~", n)
			for _, after := range []string{"", " and more", strings.Repeat(".", m.Span())} {
				said, plain := pieces(m, guess, after), pieces(m, other, after)
				if strings.Join(said, "") != guess+after {
					t.Fatalf("%s, %q comes out as %q", what, guess+after, said)
				}
				if len(said) != len(plain) {
					t.Fatalf("%s, %q comes out in %d pieces, %q in %d", what, guess, len(said), other, len(plain))
				}
				for i := range said {
					if len(said[i]) != len(plain[i]) {
						t.Fatalf("%s, piece %d of %q has %d bytes, of %q %d", what, i, guess, len(said[i]), other, len(plain[i]))
					}
				}
			}
			for _, whole := range []bool{true, false} {
				a, found := m.Answer([]byte(strings.Repeat(".", m.Span())+guess), whole)
				b, _ := m.Answer([]byte(strings.Repeat(".", m.Span())+other), whole)
				if found || len(a) != len(b) {
					t.Fatalf("%s, a text that ends in %q is cut at %d, in %q at %d, found %v", what, guess, len(a), other, len(b), found)
				}
			}
		}
	}
}

// pieces is what a stream gives out for each part, and at the end.
func pieces(m *Masker, parts ...string) (out []string) {
	s := m.Stream()
	for _, p := range parts {
		out = append(out, string(s.Next([]byte(p))))
	}
	return append(out, string(s.Rest()))
}

// TestPiecesKeepWhereTheyCameFrom: each part comes out with its own time and place, and a value that two places
// share is found.
func TestPiecesKeepWhereTheyCameFrom(t *testing.T) {
	m := New(Secret{"s3cret-value", "[A]"})
	s, at := m.Stream(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	got := s.Pieces([]byte(strings.Repeat("a", 300)), 1, at)
	got = append(got, s.Pieces([]byte("b s3cre"), 1, at.Add(time.Second))...)
	got = append(got, s.Pieces([]byte("t-value c"), 2, at.Add(2*time.Second))...)
	got = append(got, s.Last()...)
	text := map[int]string{}
	for _, p := range got {
		text[int(p.At.Sub(at)/time.Second)*10+p.From] += string(p.Text)
	}
	if len(text) != 3 || text[1] != strings.Repeat("a", 300) || text[11] != "b [A]" || text[22] != " c" {
		t.Errorf("%v", text)
	}

	// a value that something from another place came into
	for _, size := range []int{1, 3, 1000} {
		s, out := m.Stream(), map[int]string{}
		parts := []Piece{{[]byte("say s3c"), at, 1}, {[]byte("\x1b[1mwarning\n"), at, 2}, {[]byte("ret-"), at, 1}, {[]byte("s3cret"), at, 2}, {[]byte("value."), at, 1}, {[]byte("-value!"), at, 2}, {bytes.Repeat([]byte("z"), 1000), at, 1}}
		for _, p := range parts {
			for text := p.Text; len(text) > 0; text = text[min(size, len(text)):] {
				for _, x := range s.Pieces(text[:min(size, len(text))], p.From, p.At) {
					out[x.From] += string(x.Text)
				}
			}
		}
		for _, x := range s.Last() {
			out[x.From] += string(x.Text)
		}
		if want := "say [A]." + strings.Repeat("z", 1000); out[1] != want || out[2] != "\x1b[1mwarning\n[A]!" {
			t.Errorf("%d bytes at a time: %.40q and %q", size, out[1], out[2])
		}
	}
}

const awkward = `wJalr/XUtn$FEMI"K7&MDENG!bPx'RfiCY<EX>MPLE KEY+0123456789\abc%41é`

// TestWaysProgramsWriteAValue: as the writers of each format leave it, exactly.
func TestWaysProgramsWriteAValue(t *testing.T) {
	m := New(Secret{awkward, "[secret:x]"})
	b64 := base64.StdEncoding.EncodeToString([]byte(awkward))
	digits := hex.EncodeToString([]byte(awkward))
	lines := func(s string, n int, with string) string {
		var out []string
		for ; len(s) > n; s = s[n:] {
			out = append(out, s[:n])
		}
		return strings.Join(append(out, s), with)
	}
	percent := func(plain, space string, format string) string {
		var b strings.Builder
		for _, c := range []byte(awkward) {
			switch {
			case c == ' ':
				b.WriteString(space)
			case c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || strings.IndexByte(plain, c) >= 0:
				b.WriteByte(c)
			default:
				fmt.Fprintf(&b, format, c)
			}
		}
		return b.String()
	}
	for what, form := range map[string]string{
		"JSON, Go's":                    `wJalr/XUtn$FEMI\"K7\u0026MDENG!bPx'RfiCY\u003cEX\u003eMPLE KEY+0123456789\\abc%41é`,
		"JSON, PHP's":                   `wJalr\/XUtn$FEMI\"K7&MDENG!bPx'RfiCY<EX>MPLE KEY+0123456789\\abc%41\u00e9`,
		"JSON, Python's":                `wJalr/XUtn$FEMI\"K7&MDENG!bPx'RfiCY<EX>MPLE KEY+0123456789\\abc%41\u00e9`,
		"JSON, Gson's":                  `wJalr/XUtn$FEMI\"K7\u0026MDENG!bPx\u0027RfiCY\u003cEX\u003eMPLE KEY+0123456789\\abc%41é`,
		"HTML, Go's":                    `wJalr/XUtn$FEMI&#34;K7&amp;MDENG!bPx&#39;RfiCY&lt;EX&gt;MPLE KEY&#43;0123456789\abc%41é`,
		"HTML, Python's":                `wJalr/XUtn$FEMI&quot;K7&amp;MDENG!bPx&#x27;RfiCY&lt;EX&gt;MPLE KEY+0123456789\abc%41é`,
		"HTML, with apos and eacute":    `wJalr&#x2F;XUtn$FEMI&quot;K7&amp;MDENG!bPx&apos;RfiCY&lt;EX&gt;MPLE KEY+0123456789\abc%41&eacute;`,
		"a URL, curl's and Node's":      percent("-_.~", "%20", "%%%02X"),
		"a URL, encodeURIComponent's":   percent("-_.~!*'()", "%20", "%%%02X"),
		"a URL, in small letters":       percent("-_.~", "%20", "%%%02x"),
		"a form":                        percent("-_.~", "+", "%%%02X"),
		"bash, export -p":               `declare -x X="wJalr/XUtn\$FEMI\"K7&MDENG!bPx'RfiCY<EX>MPLE KEY+0123456789\\abc%41é"`,
		"bash, printf %q":               `wJalr/XUtn\$FEMI\"K7\&MDENG\!bPx\'RfiCY\<EX\>MPLE\ KEY+0123456789\\abc%41é`,
		"bash, printf %q in C's locale": `$'wJalr/XUtn$FEMI"K7&MDENG!bPx\'RfiCY<EX>MPLE KEY+0123456789\\abc%41\303\251'`,
		"bash, set":                     `X='wJalr/XUtn$FEMI"K7&MDENG!bPx'\''RfiCY<EX>MPLE KEY+0123456789\abc%41é'`,
		"dash and Python's shlex":       `'wJalr/XUtn$FEMI"K7&MDENG!bPx'"'"'RfiCY<EX>MPLE KEY+0123456789\abc%41é'`,
		"SQL and YAML":                  `'wJalr/XUtn$FEMI"K7&MDENG!bPx''RfiCY<EX>MPLE KEY+0123456789\abc%41é'`,
		"CSV":                           `"wJalr/XUtn$FEMI""K7&MDENG!bPx'RfiCY<EX>MPLE KEY+0123456789\abc%41é"`,
		"base64 in lines of 76":         lines(b64, 76, "\n"),
		"base64 in lines of 64":         lines(b64, 64, "\r\n"),
		"base64 in YAML":                lines(b64, 60, "\n    "),
		"base64 in lines in JSON":       lines(b64, 60, `\n`),
		"base64 in a query":             strings.NewReplacer("+", "%2B", "/", "%2F", "=", "%3D").Replace(b64),
		"base64 of a line":              lines(base64.StdEncoding.EncodeToString([]byte(awkward+"\n")), 76, "\n"),
		"hexadecimal in lines":          lines(digits, 60, "\n"),
		"hexadecimal in groups of four": lines(strings.ToUpper(digits), 4, " "),
		"hexadecimal in pairs":          lines(digits, 2, " "),
	} {
		got := m.String("x " + form + " y")
		if got == "x "+form+" y" || strings.Contains(got, "K7") || strings.Contains(got, digits[20:28]) || strings.Contains(got, b64[8:16]) {
			t.Errorf("%s: %s\nbecomes %s", what, form, got)
		}
	}
	for what, text := range map[string]string{"no value": "wJalr/XUtn$FEMI", "a part of it in base64": b64[:len(b64)-4], "a part of it in hexadecimal": digits[:len(digits)-2]} {
		if got := m.String(text); got != text {
			t.Errorf("%s: %q became %q", what, text, got)
		}
	}
}

// TestProgramsPrintTheValue runs the programs there are and has each print a value it was given, whole and
// unchanged, in its own way.
func TestProgramsPrintTheValue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the programs are a Unix system's")
	}
	const secret = `wJalr/XUtn$FEMI"K7&MDENG!bPxRfiCYEXAMPLEKEY+0123456789abcdefghij` // as long as an API key, with symbols in it
	m := New(Secret{secret, "[secret:x]"})
	for _, c := range []struct{ prog, script string }{
		{"base64", `printf %s "$X" | base64 -b 76 2>/dev/null || printf %s "$X" | base64`}, // GNU's default is 76 columns
		{"openssl", `printf %s "$X" | openssl base64`},
		{"bash", `export -p | grep ' X='`},
		{"bash", `declare -p X`},
		{"bash", `printf '%q\n' "$X"`},
		{"bash", `set | grep '^X='`},
		{"bash", `unset Y; set -x; : "$X"`},
		{"dash", `dash -c 'export -p' | grep ' X='`},
		{"zsh", `zsh -fc 'export -p; set -x; : $X' 2>&1 | grep wJal`},
		{"python3", `python3 -c 'import os,json;print(json.dumps(os.environ["X"]))'`},
		{"python3", `python3 -c 'import os,html;print(html.escape(os.environ["X"]))'`},
		{"python3", `python3 -c 'import os,urllib.parse as u;print(u.quote(os.environ["X"]))'`},
		{"python3", `python3 -c 'import os,urllib.parse as u;print(u.quote_plus(os.environ["X"]))'`},
		{"python3", `python3 -c 'import os;print(repr(os.environb[b"X"]))'`},
		{"node", `node -e 'console.log(encodeURIComponent(process.env.X))'`},
		{"curl", `curl -s --max-time 1 -w '%{url_effective}\n' -G --data-urlencode "k=$X" http://127.0.0.1:9/`},
		{"php", `php -r 'echo json_encode(getenv("X"));'`},
		{"jq", `jq -rn 'env.X|@uri, @html, @sh, @json, @base64'`},
		{"xxd", `printf %s "$X" | xxd -p`},
	} {
		if _, err := exec.LookPath(c.prog); err != nil {
			t.Logf("no %s here", c.prog)
			continue
		}
		cmd := exec.CommandContext(t.Context(), "bash", "-c", c.script)
		cmd.Env = append(os.Environ(), "X="+secret)
		out, _ := cmd.CombinedOutput()
		if len(out) == 0 {
			t.Logf("no output: %s", c.script)
			continue
		}
		for line := range strings.Lines(m.String(string(out))) {
			if strings.Contains(line, "K7") || !strings.Contains(m.String(string(out)), "[secret:x]") {
				t.Errorf("not found: %s\n%s", c.script, line)
			}
		}
	}
}

// TestManyReadingsOfAText: a value of characters that also begin escapes is found, and a text that can be read in very many
// ways is read in no time.
func TestManyReadingsOfAText(t *testing.T) {
	for _, value := range []string{`\\\\\\\\`, `''''''''`, `%25%25%25`, `&amp;&amp;`, `""""""`, `a\nb\tc\u0041`} {
		m := New(Secret{value, "[A]"})
		quoted, _ := json.Marshal(value)
		for _, text := range []string{value, string(quoted), url.QueryEscape(value), html.EscapeString(value), "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"} {
			if got := m.String("x" + text + "y"); !strings.Contains(got, "[A]") || strings.Contains(got, value) {
				t.Errorf("%q in %q: %q", value, text, got)
			}
		}
	}
	// Characters each of which could open an escape: a reading that tried every way through them would never
	// end. The one that does takes four times as long for four times as many, on any machine: the least of a
	// few runs each, of the short one four in a row, as others may hold it and hold up a long run more often.
	m := New(Secret{strings.Repeat(`\`, 40), "[A]"})
	least := []time.Duration{time.Hour, time.Hour}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for run := 0; run == 0 || run < 5 && least[1] >= 9*least[0]; run++ {
			for i, n := range []int{500, 2000} {
				text, times := strings.Repeat(`\`, n)+"x", 2000/n
				start := time.Now()
				for range times {
					m.String(text)
				}
				least[i] = min(least[i], time.Since(start)/time.Duration(times))
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatal("the reading does not end")
	}
	if least[1] >= 9*least[0] {
		t.Errorf("500 characters took %v, and 2000 took %v", least[0], least[1])
	}
}
