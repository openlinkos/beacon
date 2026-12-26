package mask

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"html"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// How a value stands in a text. Programs write the same character in different ways: JSON as \u0027 or \/, HTML
// as &#39; or &quot;, a URL as %27 or, for a space, +, a shell as \$ or '\''. So a value is not looked for in the
// writing of one program or another, but character by character, each as it is or in any of these ways. Its
// base64 and its hexadecimal are looked for as values of their own, in which spaces and new lines may stand.

// pattern is a value to look for.
type pattern struct {
	text  []byte
	label string
	fold  bool // hexadecimal: letters in either case
	every int  // spaces and line breaks may stand after every so many characters; 0: nowhere
}

// begins are the bytes a text may begin with where the value stands in it.
func (p *pattern) begins() []byte {
	c := p.text[0]
	out := []byte{c, '%', '&', '\\'}
	if p.fold {
		out = append(out, upper(c))
	}
	switch {
	case c == ' ':
		out = append(out, '+')
	case c == '<' || c == '>':
		out = append(out, angles[0])
	case c == '\n':
		out = append(out, '\r', '$', '\'')
	case c < ' ':
		out = append(out, '$', '\'')
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func upper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}

// patternsOf are the values a secret is looked for as: as it is, without the spaces around it, as an echo that
// reads backslashes writes it, in base64 and in hexadecimal; and, of a value of several lines, each longer
// line.
func patternsOf(s Secret) []*pattern {
	var out []*pattern
	add := func(p pattern) {
		if len(p.text) > 0 {
			p.label = s.Label
			out = append(out, &p)
		}
	}
	trimmed := strings.TrimSpace(s.Value)
	if trimmed == "" || len(trimmed) < Shortest && !s.Own {
		return nil
	}
	plain := []string{s.Value, trimmed, echoed(s.Value), echoed(trimmed)}
	if lines := strings.Split(trimmed, "\n"); len(lines) > 1 {
		plain = append(plain, strings.ReplaceAll(trimmed, "\r\n", "\n"))
		for _, l := range lines {
			if l = strings.TrimSpace(l); len(l) >= lineShortest && !strings.HasPrefix(l, "-----") {
				plain = append(plain, l)
			}
		}
	}
	for _, v := range plain {
		add(pattern{text: []byte(v)})
		if s.Own { // and as a name in lower case, or on one line
			add(pattern{text: []byte(strings.ToLower(v))})
			add(pattern{text: []byte(strings.Join(strings.Fields(v), " "))})
		}
	}
	if len(trimmed) < Shortest { // the code of less is found in anything
		return out
	}
	for _, v := range []string{s.Value, trimmed} {
		add(pattern{text: []byte(hex.EncodeToString([]byte(v))), fold: true, every: 2})
		for _, b := range []string{v, v + "\n"} { // as echo writes it too
			for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
				add(pattern{text: []byte(enc.EncodeToString([]byte(b))), every: 1})
			}
		}
	}
	return out
}

// echoes is what the echo of some shells (dash, sh of macOS) writes for a backslash and the letter after it.
var echoes = strings.NewReplacer(`\\`, `\`, `\a`, "\a", `\b`, "\b", `\f`, "\f", `\n`, "\n", `\r`, "\r", `\t`, "\t", `\v`, "\v")

func echoed(v string) string { return echoes.Replace(v) }

// place is how far a value was followed: n bytes of the text, k of the value.
type place struct{ n, k int }

// maxPlaces bounds the work on a text that can be read as the value in very many ways.
const maxPlaces = 4096

// match is how much of t, from its beginning, is the whole value: the most that can be read as it, 0 when it
// does not stand there.
func (p *pattern) match(t []byte) int {
	at := place{}
	var room [8]place
	for at.k < len(p.text) {
		if at.n == len(t) {
			return 0
		}
		ways := p.ways(t, at, room[:0])
		switch len(ways) {
		case 0:
			return 0
		case 1:
			at = ways[0]
		default:
			return p.farthest(t, slices.Clone(ways))
		}
	}
	return at.n
}

func (p *pattern) farthest(t []byte, todo []place) int {
	best, seen := 0, map[place]bool{}
	for len(todo) > 0 && len(seen) < maxPlaces {
		at := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		switch {
		case seen[at]:
		case at.k == len(p.text):
			best = max(best, at.n)
		case at.n < len(t):
			seen[at] = true
			todo = p.ways(t, at, todo)
		}
	}
	return best
}

// angles are what stands for < and > in the group bot's messages, which mention nobody.
const angles = "‹›"

// controls are the letters that stand for a control character after a backslash.
var controls = map[byte]byte{'a': 7, 'b': 8, 't': 9, 'n': 10, 'v': 11, 'f': 12, 'r': 13, 'e': 27, 'E': 27}

// ways adds to out where the next character of the value may end in t: one place for each way it is written
// there.
func (p *pattern) ways(t []byte, at place, out []place) []place {
	c, rest, value := p.text[at.k], t[at.n:], p.text[at.k:]
	add := func(n, k int) { out = append(out, place{at.n + n, at.k + k}) }
	b := rest[0]
	if b == c || p.fold && b == upper(c) {
		add(1, 1)
	}
	if p.every > 0 && at.k > 0 && at.k%p.every == 0 {
		if n := gap(rest); n > 0 {
			add(n, 0)
		}
	}
	begins := func(s string) bool { return len(rest) >= len(s) && string(rest[:len(s)]) == s }
	switch b {
	case '\r':
		if c == '\n' && begins("\r\n") {
			add(2, 1)
		}
	case '+':
		if c == ' ' {
			add(1, 1)
		}
	case '%':
		if x, ok := number(rest[1:], 2, 16); ok && (byte(x) == c || p.fold && byte(x) == upper(c)) {
			add(3, 1)
		}
	case '&':
		if s, n := entity(rest); n > 0 && bytes.HasPrefix(value, []byte(s)) {
			add(n, len(s))
		}
	case '\\':
		if s, n := escaped(rest); n > 0 && bytes.HasPrefix(value, []byte(s)) {
			add(n, len(s))
		}
	case '\'':
		for _, s := range []string{`'\''`, `'"'"'`, `''`} {
			if c == '\'' && begins(s) {
				add(len(s), 1)
			}
		}
		if c < ' ' && begins(`'$'\`) { // zsh and ls close the quotes for it
			if s, n := escaped(rest[3:]); n > 0 && s[0] == c && bytes.HasPrefix(rest[3+n:], []byte(`''`)) {
				add(3+n+2, 1)
			}
		}
	case '$':
		if c < ' ' && begins(`$'\`) {
			if s, n := escaped(rest[2:]); n > 0 && s[0] == c && bytes.HasPrefix(rest[2+n:], []byte(`'`)) {
				add(2+n+1, 1)
			}
		}
	case '"':
		if c == '"' && begins(`""`) {
			add(2, 1)
		}
	case angles[0]:
		if c == '<' && begins(angles[:3]) || c == '>' && begins(angles[3:]) {
			add(3, 1)
		}
	}
	return out
}

// gap is the length of the space or the line break that rest begins with where a program writes a long code in
// lines or in groups: as it is, or as JSON and a URL write a line break.
func gap(rest []byte) int {
	switch rest[0] {
	case ' ', '\t', '\r', '\n':
		return 1
	case '\\':
		if len(rest) > 1 && (rest[1] == 'n' || rest[1] == 'r') {
			return 2
		}
	case '%':
		if x, ok := number(rest[1:], 2, 16); ok && (x == '\n' || x == '\r') {
			return 3
		}
	}
	return 0
}

// number reads the n digits of a base that t begins with.
func number(t []byte, n, base int) (x int, ok bool) {
	if len(t) < n {
		return 0, false
	}
	for _, c := range t[:n] {
		d := base
		switch {
		case c >= '0' && c <= '9':
			d = int(c - '0')
		case c >= 'a' && c <= 'f':
			d = int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = int(c-'A') + 10
		}
		if d >= base {
			return 0, false
		}
		x = x*base + d
	}
	return x, true
}

// entity is the text of the HTML entity t begins with, and its length; none: 0.
func entity(t []byte) (string, int) {
	const longest = 12
	end := bytes.IndexByte(t[:min(len(t), longest)], ';')
	if end < 2 {
		return "", 0
	}
	name := string(t[:end+1])
	if s := html.UnescapeString(name); s != name {
		return s, end + 1
	}
	return "", 0
}

// escaped is the text of the escape with a backslash t begins with, as JSON, JavaScript, Go, Python and the shells
// write one, and its length; none: 0.
func escaped(t []byte) (string, int) {
	if len(t) < 2 {
		return "", 0
	}
	c, rest := t[1], t[2:]
	switch {
	case c == 'u':
		x, ok := number(rest, 4, 16)
		if !ok {
			return "", 0
		}
		if utf16.IsSurrogate(rune(x)) {
			if len(rest) < 10 || rest[4] != '\\' || rest[5] != 'u' {
				return "", 0
			}
			y, ok := number(rest[6:], 4, 16)
			if r := utf16.DecodeRune(rune(x), rune(y)); ok && r != utf8.RuneError {
				return string(r), 12
			}
			return "", 0
		}
		return string(rune(x)), 6
	case c == 'U':
		if x, ok := number(rest, 8, 16); ok && x <= utf8.MaxRune {
			return string(rune(x)), 10
		}
	case c == 'x':
		if x, ok := number(rest, 2, 16); ok {
			return string([]byte{byte(x)}), 4
		}
	case c >= '0' && c <= '7':
		if x, ok := number(t[1:], 3, 8); ok && x < 256 {
			return string([]byte{byte(x)}), 4
		}
	case controls[c] > 0:
		return string([]byte{controls[c]}), 2
	case c < utf8.RuneSelf && (c < '0' || c > '9') && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z'):
		return string([]byte{c}), 2
	}
	return "", 0
}
