// Package mask takes the values of secrets out of what machines and services send back: what a command prints
// that was given one, what a server answers to a request made with one. Each occurrence of a value becomes its
// label, also where it stands escaped or encoded in one of the ways programs write a whole value (match.go), and
// where a terminal's controls stand inside it (stream.go).
//
// It is for nothing that a caller sent, in no record, answer or message: they know what they wrote, and a
// label where a value was would tell them which of their guesses is the secret.
//
// Whoever writes some of the text could test guesses against the mask. So it answers nothing but a whole value:
// what holds a part of one comes out as it is, and neither how much of a text comes out, nor when, nor
// where it is cut, depends on whether some of it could begin a value. A value that a program changed otherwise,
// or prints in parts, is not found.
package mask

import (
	"cmp"
	"slices"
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

// Masker finds the values it was made of. It is not changed after New and may be used by many at once. A
// nil Masker finds nothing.
type Masker struct {
	first [256][]*pattern // by the byte a value may begin with in a text, the longest first
	all   []*pattern
	span  int // the most a value takes in a text, encoded and in lines, in characters
}

// The most a character of a value takes encoded (\u0027), with some to spare for lines and spaces; and
// what Masker.span is a multiple of, so that it does not say how long a value is.
const (
	widest    = 8
	spanSteps = 256
)

// New is a masker of secrets, or nil when there is nothing to look for.
func New(secrets ...Secret) *Masker {
	m := &Masker{}
	seen := map[string]bool{}
	for _, s := range secrets {
		for _, p := range patternsOf(s) {
			if seen[string(p.text)] {
				continue
			}
			seen[string(p.text)] = true
			m.all = append(m.all, p)
			m.span = max(m.span, up(widest*len(s.Value), spanSteps))
		}
	}
	if len(m.all) == 0 {
		return nil
	}
	slices.SortStableFunc(m.all, func(a, b *pattern) int { return cmp.Compare(len(b.text), len(a.text)) })
	for _, p := range m.all {
		for _, b := range p.begins() {
			m.first[b] = append(m.first[b], p)
		}
	}
	said := map[string]bool{}
	for _, p := range m.all { // a label that says a value is none
		hides, known := said[p.label]
		if !known {
			_, hides = m.mask([]byte(p.label), true)
			said[p.label] = hides
		}
		if hides {
			p.label = "[secret]"
		}
	}
	return m
}

// up is n rounded up to a multiple of step.
func up(n, step int) int { return (n + step - 1) / step * step }

// longest is how much of t, from its beginning, is one of the values, and its label.
func (m *Masker) longest(t []byte) (n int, label string) {
	for _, p := range m.first[t[0]] {
		if got := p.match(t[:min(len(t), m.span)]); got > n {
			n, label = got, p.label
		}
	}
	return n, label
}

func (m *Masker) mask(b []byte, whole bool) (out []byte, found bool) {
	s := m.Stream()
	out = s.Next(b)
	if whole {
		out = append(out, s.Rest()...)
	}
	return out, s.found
}

// Bytes is b with each value replaced by its label: b itself when it holds none.
func (m *Masker) Bytes(b []byte) []byte {
	if m == nil || len(b) == 0 {
		return b
	}
	if out, found := m.mask(b, true); found {
		return out
	}
	return b
}

// String is Bytes of a text.
func (m *Masker) String(text string) string {
	if m == nil || text == "" {
		return text
	}
	return string(m.Bytes([]byte(text)))
}

// Answer is b without the values, and whether it held one. Of a text that is longer than b (not whole) the
// last Span characters stay out, in which a value could begin that does not end in b: read as much more.
func (m *Masker) Answer(b []byte, whole bool) (text []byte, found bool) {
	if m == nil {
		return b, false
	}
	return m.mask(b, whole)
}

// Span is how many characters at the end of a text that goes on Answer and Stream keep back, always the same.
func (m *Masker) Span() int {
	if m == nil {
		return 0
	}
	return m.span
}
