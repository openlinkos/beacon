// Package mask takes the values of secrets out of text: what a command prints that was given one, what a
// server answers to a request made with one. Each occurrence of a value becomes its label, also where it
// stands escaped or encoded in one of the ways programs write a whole value (Forms). A value a program
// changed otherwise, or prints a part of, is not found.
package mask

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"html"
	"net/url"
	"slices"
	"strings"
)

// Shortest is the fewest characters a value has that is looked for. A shorter one stands in too much text
// that has nothing to do with it.
const Shortest = 4

// lineShortest is the fewest characters a line of a value of several lines has, a private key's, to be
// looked for on its own.
const lineShortest = 8

// Secret is a value to take out and the label put in its place.
type Secret struct {
	Value string
	Label string
}

type form struct {
	text  []byte
	label string
}

// Masker finds the values it was made of. It is not changed after New and may be used by many at once. A
// nil Masker finds nothing.
type Masker struct {
	first [256][]form // by the byte they begin with, the longest first
	all   []form
}

// New is a masker of secrets, or nil when there is nothing to look for.
func New(secrets ...Secret) *Masker {
	m := &Masker{}
	seen := map[string]bool{}
	for _, s := range secrets {
		for _, f := range Forms(s.Value) {
			if !seen[f] {
				seen[f] = true
				m.all = append(m.all, form{text: []byte(f), label: s.Label})
			}
		}
	}
	if len(m.all) == 0 {
		return nil
	}
	for i := range m.all { // a label that says a value is none
		if m.finds(m.all[i].label) {
			m.all[i].label = "[secret]"
		}
	}
	slices.SortStableFunc(m.all, func(a, b form) int { return cmp.Compare(len(b.text), len(a.text)) })
	for _, f := range m.all {
		m.first[f.text[0]] = append(m.first[f.text[0]], f)
	}
	return m
}

func (m *Masker) finds(text string) bool {
	return slices.ContainsFunc(m.all, func(f form) bool { return bytes.Contains([]byte(text), f.text) })
}

// Forms are the texts value is looked for in: as it is, without the spaces around it, escaped for JSON,
// HTML, a URL and a shell's single quotes, as an echo that reads backslashes writes it, in base64 and in
// hexadecimal; and, of a value of several lines, each longer line.
func Forms(value string) []string {
	var out []string
	add := func(forms ...string) {
		for _, f := range forms {
			if len(f) >= Shortest && !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	if len(strings.TrimSpace(value)) < Shortest {
		return nil
	}
	trimmed := strings.TrimSpace(value)
	for _, v := range []string{value, trimmed} {
		raw := []byte(v)
		add(v, jsonText(v, true), jsonText(v, false), html.EscapeString(v), url.QueryEscape(v), url.PathEscape(v),
			strings.ReplaceAll(v, "'", `'\''`), echoed(v), hex.EncodeToString(raw), strings.ToUpper(hex.EncodeToString(raw)))
		for _, b := range [][]byte{raw, append(raw[:len(raw):len(raw)], '\n')} { // as echo writes it too
			add(base64.StdEncoding.EncodeToString(b), base64.RawStdEncoding.EncodeToString(b),
				base64.URLEncoding.EncodeToString(b), base64.RawURLEncoding.EncodeToString(b))
		}
	}
	if lines := strings.Split(trimmed, "\n"); len(lines) > 1 {
		add(strings.ReplaceAll(trimmed, "\r\n", "\n"))
		for _, l := range lines {
			if l = strings.TrimSpace(l); len(l) >= lineShortest && !strings.HasPrefix(l, "-----") {
				add(l)
			}
		}
	}
	return out
}

// echoes is what the echo of some shells (dash, sh of macOS) writes for a backslash and the letter after it.
var echoes = strings.NewReplacer(`\\`, `\`, `\a`, "\a", `\b`, "\b", `\f`, "\f", `\n`, "\n", `\r`, "\r", `\t`, "\t", `\v`, "\v")

func echoed(v string) string { return echoes.Replace(v) }

func jsonText(v string, escapeHTML bool) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(escapeHTML)
	if enc.Encode(v) != nil {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSuffix(b.String(), "\n"), `"`), `"`)
}

// Bytes is b with each value replaced by its label: b itself when it holds none.
func (m *Masker) Bytes(b []byte) []byte {
	if m == nil || len(b) == 0 {
		return b
	}
	s := m.Stream()
	out := append(s.Next(b), s.Rest()...)
	if bytes.Equal(out, b) {
		return b
	}
	return out
}

// String is Bytes of a text.
func (m *Masker) String(text string) string {
	if m == nil || text == "" {
		return text
	}
	return string(m.Bytes([]byte(text)))
}

// Stream is a masker of text that comes in pieces: what may be the beginning of a value is kept until the
// next piece says whether it is.
type Stream struct {
	m     *Masker
	held  []byte
	cover int // how many of the bytes to come belong to a value found already
}

// Stream begins a text.
func (m *Masker) Stream() *Stream { return &Stream{m: m} }

// Next is what of the text can be told once p has come, in a slice of its own.
func (s *Stream) Next(p []byte) []byte { return s.run(p, false) }

// Rest is what was kept, once the text has ended.
func (s *Stream) Rest() []byte { return s.run(nil, true) }

func (s *Stream) run(p []byte, end bool) []byte {
	if s.m == nil {
		return bytes.Clone(p)
	}
	data := append(s.held, p...)
	s.held = nil
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); i++ {
		rest := data[i:]
		for _, f := range s.m.first[rest[0]] {
			n, short := match(rest, f.text)
			if short && !end {
				s.held = bytes.Clone(rest)
				return out
			}
			if n == 0 {
				continue
			}
			if s.cover == 0 {
				out = append(out, f.label...)
			}
			s.cover = max(s.cover, n)
			break // the longest that begins here
		}
		if s.cover > 0 {
			s.cover--
			continue
		}
		out = append(out, rest[0])
	}
	return out
}

// maxColours is how many bytes of a terminal's colours may stand inside a value and it is found still.
const maxColours = 1 << 10

// match reads value at the beginning of data, past the colours set inside it (grep --color writes them
// around what it found) and the carriage return before a new line: how many bytes it takes there, none when
// it is not there; short when data ends before that can be told.
func match(data, value []byte) (n int, short bool) {
	for k := 0; k < len(value); {
		switch {
		case n == len(data):
			return 0, true
		case data[n] == value[k]:
			n++
			k++
		case k > 0 && data[n] == '\r' && value[k] == '\n':
			n++
		case k > 0 && data[n] == 0x1b && n < len(value)+maxColours:
			m, cut := colour(data[n:])
			if cut {
				return 0, true
			}
			if m == 0 {
				return 0, false
			}
			n += m
		default:
			return 0, false
		}
	}
	return n, false
}

// colour is the length of the control sequence (ESC [ parameters, a letter) data begins with, 0 for none;
// cut when data ends inside it.
func colour(data []byte) (n int, cut bool) {
	const longest = 32
	for i, c := range data[:min(len(data), longest)] {
		switch {
		case i == 0:
		case i == 1:
			if c != '[' {
				return 0, false
			}
		case c >= 0x40 && c <= 0x7e:
			return i + 1, false
		case c < 0x20 || c > 0x3f:
			return 0, false
		}
	}
	return 0, len(data) < longest
}
