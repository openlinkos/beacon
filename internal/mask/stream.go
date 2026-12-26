package mask

import (
	"bytes"
	"slices"
	"time"
	"unicode"
	"unicode/utf8"
)

// Stream is a masker of text that comes in pieces, a command's output. Its last characters (Masker.Span) are
// always kept back until more comes or the text ends, whatever they are: kept only where they could begin
// a value, they would say that they do.
//
// A terminal's controls (colours, titles, a letter struck over, NUL) may stand inside a value and are not part
// of it. So the text is read twice: as a terminal shows it, without them, and as it came, without the control
// characters, for a value inside of a control, a title say. A value is replaced where either has it, and the
// controls stay. Where the text comes from several places at once, a command's two outputs, each is read so by
// itself too, for a value that the other one's text came into.
type Stream struct {
	m     *Masker
	held  []byte         // what is kept back
	out   []bool         // which of it belongs to a value, and does not come out
	base  int            // the place of held's first byte: places count from the beginning of the text
	label map[int]string // what comes out before the byte at a place
	from  []origin       // where what is held came from, by the place where that begins
	all   reading
	own   map[int]*reading // of what came from each place; nil while there is one
	found bool
}

// reading is a text as it is read for values.
type reading struct {
	shown view // as a terminal shows it
	came  view // as it came
	esc   control
}

type origin struct {
	place, from int
	at          time.Time
}

// view is one reading of what is held: its characters, the place of each, and how many of them were looked at
// as the beginning of a value.
type view struct {
	text  []byte
	place []int
	done  int
}

func (v *view) add(b byte, place int) { v.text, v.place = append(v.text, b), append(v.place, place) }

// back takes the last character out again: it was part of a control, or is struck over.
func (v *view) back() {
	_, n := utf8.DecodeLastRune(v.text[v.done:])
	if n == 0 || v.text[len(v.text)-1] == '\n' {
		return
	}
	v.text, v.place = v.text[:len(v.text)-n], v.place[:len(v.place)-n]
}

// Piece is text that came out: when it had come, and what it came from.
type Piece struct {
	Text []byte
	At   time.Time
	From int
}

const (
	// maxControls bounds what is held of controls without a text between them.
	maxControls = 1 << 20
	// atOnce is how much is read before what can be told of it comes out.
	atOnce = 4 << 10
)

// Stream begins a text.
func (m *Masker) Stream() *Stream { return &Stream{m: m} }

// Next is what of the text can be told once p has come, in a slice of its own.
func (s *Stream) Next(p []byte) []byte { return join(s.Pieces(p, 0, time.Time{})) }

// Rest is what was kept, once the text has ended.
func (s *Stream) Rest() []byte { return join(s.Last()) }

func join(ps []Piece) []byte {
	var out []byte
	for _, p := range ps {
		out = append(out, p.Text...)
	}
	return out
}

// Pieces is Next for a text whose parts came at different times and from different places: each comes out with
// its own.
func (s *Stream) Pieces(p []byte, from int, at time.Time) []Piece {
	if len(p) == 0 {
		return nil
	}
	if s.m == nil {
		return []Piece{{bytes.Clone(p), at, from}}
	}
	n := len(s.from)
	if n > 0 && s.own == nil && s.from[n-1].from != from {
		first := s.all.clone()
		s.own = map[int]*reading{s.from[n-1].from: &first}
	}
	if s.own != nil && s.own[from] == nil {
		s.own[from] = &reading{}
	}
	if n == 0 || s.from[n-1].from != from || !s.from[n-1].at.Equal(at) {
		s.from = append(s.from, origin{s.base + len(s.held), from, at})
	}
	var out []Piece
	for len(p) > 0 {
		n := min(len(p), atOnce)
		for _, b := range p[:n] {
			place := s.base + len(s.held)
			s.held, s.out = append(s.held, b), append(s.out, false)
			s.all.take(b, place)
			if s.own != nil {
				s.own[from].take(b, place)
			}
		}
		p = p[n:]
		keep := s.m.span
		if len(s.held) > maxControls+widest*keep { // nothing but controls for a megabyte
			keep = 0
		}
		out = s.release(keep, out)
	}
	return out
}

// Last is Rest with where it came from.
func (s *Stream) Last() []Piece {
	if s.m == nil {
		return nil
	}
	out := s.release(0, nil)
	*s = Stream{m: s.m, found: s.found}
	return out
}

func (r *reading) clone() reading {
	c := *r
	for _, v := range []*view{&c.shown, &c.came} {
		v.text, v.place = bytes.Clone(v.text), slices.Clone(v.place)
	}
	return c
}

// take reads one more byte.
func (r *reading) take(b byte, place int) {
	seen := b >= ' ' && b != 0x7f || b == '\n' || b == '\r' || b == '\t'
	if seen {
		r.came.add(b, place)
	}
	switch {
	case r.esc.takes(b):
		for ; r.esc.left > 0; r.esc.left-- { // the cursor went back over so many characters
			r.shown.back()
		}
	case b == '\b':
		r.shown.back()
	case seen:
		r.shown.add(b, place)
		if b >= utf8.RuneSelf {
			r.unseen()
		}
	}
}

// unseen takes the last character out of what is shown when nobody sees it: a control of the second set, which
// may begin a longer one, or a format character (a zero-width space).
func (r *reading) unseen() {
	c, n := utf8.DecodeLastRune(r.shown.text)
	switch {
	case c == utf8.RuneError && n <= 1:
	case c >= 0x80 && c < 0xa0:
		r.shown.back()
		r.esc.begin(byte(c) - 0x40)
	case unicode.Is(unicode.Cf, c):
		r.shown.back()
	}
}

// release looks for the values that begin before the last keep characters, and adds to out all that stands
// before those.
func (s *Stream) release(keep int, out []Piece) []Piece {
	end := s.read(&s.all, s.base+len(s.held), keep)
	for _, r := range s.own {
		s.read(r, end, 0)
	}
	return s.give(end-s.base, out)
}

// read looks for the values that begin in r before the place end and before its last keep characters, and
// says the place of the first that it did not look at.
func (s *Stream) read(r *reading, end, keep int) int {
	same := len(r.shown.text) == len(r.came.text) // no control among them: one reading is enough
	first := end
	for _, v := range []*view{&r.shown, &r.came} {
		for limit := len(v.text) - keep; v.done < limit && v.place[v.done] < end; v.done++ {
			if !same || v == &r.shown {
				s.look(v)
			}
		}
		if v.done < len(v.text) {
			first = min(first, v.place[v.done])
		}
	}
	return first
}

// look marks the value that begins where v was read to, if one does.
func (s *Stream) look(v *view) {
	n, label := s.m.longest(v.text[v.done:])
	if n == 0 {
		return
	}
	s.found = true
	if place := v.place[v.done]; !s.out[place-s.base] {
		if s.label == nil {
			s.label = map[int]string{}
		}
		s.label[place] = label
	}
	for _, place := range v.place[v.done : v.done+n] {
		s.out[place-s.base] = true
	}
}

// give adds the first n bytes held to out, without the values, and holds the others on.
func (s *Stream) give(n int, out []Piece) []Piece {
	if n <= 0 {
		return out
	}
	for i, b := range s.held[:n] {
		place := s.base + i
		for len(s.from) > 1 && s.from[1].place <= place {
			s.from = s.from[1:]
		}
		label := s.label[place]
		if s.out[i] && label == "" {
			continue
		}
		of := s.from[0]
		if k := len(out) - 1; k < 0 || out[k].From != of.from || !out[k].At.Equal(of.at) {
			out = append(out, Piece{At: of.at, From: of.from})
		}
		last := &out[len(out)-1]
		if last.Text = append(last.Text, label...); !s.out[i] {
			last.Text = append(last.Text, b)
		}
		if label != "" {
			delete(s.label, place)
		}
	}
	s.base += n
	s.held, s.out = s.held[n:], s.out[n:] // append makes room of its own from time to time
	s.all.forget(s.base)
	for _, r := range s.own {
		r.forget(s.base)
	}
	return out
}

// forget leaves out what stands before a place.
func (r *reading) forget(place int) {
	for _, v := range []*view{&r.shown, &r.came} {
		gone := 0
		for gone < len(v.place) && v.place[gone] < place {
			gone++
		}
		v.text, v.place, v.done = v.text[gone:], v.place[gone:], max(v.done-gone, 0)
	}
}

// control reads a terminal's control sequences, one byte after another.
type control struct {
	state int
	size  int // how long the sequence is
	param int // the first number of a CSI sequence
	left  int // how far the sequence that just ended moved the cursor back
}

const (
	inText   = iota
	inEscape // after ESC
	inCSI    // ESC [ parameters, a letter
	inSet    // ESC ( and the like: a character set to come
	inTitle  // ESC ] and other strings, until BEL or ESC \
	inEnd    // ESC inside such a string
)

// How long the numbers and the string of a control may be: one that does not end is text.
const (
	longestNumbers = 256
	longestControl = 4 << 10
)

// takes reports whether b is part of a control sequence.
func (c *control) takes(b byte) bool {
	c.size++
	switch c.state {
	case inText:
		if b != 0x1b {
			return false
		}
		c.state, c.size = inEscape, 0
	case inEscape:
		switch {
		case b == 0x1b:
		case b < ' ': // carried out in between, but a new line, which no program writes there
			if b == '\n' || b == '\r' || b == '\t' {
				c.state = inText
				return false
			}
		case b < 0x30:
			c.state = inSet
		case b < 0x7f:
			c.begin(b)
		default:
			c.state = inText
			return b == 0x7f
		}
	case inCSI:
		switch {
		case b == 0x1b:
			c.state, c.size = inEscape, 0
		case b >= '0' && b <= '9' && c.param < 1000:
			c.param = c.param*10 + int(b-'0')
		case b >= 0x40 && b < 0x7f:
			c.state = inText
			if b == 'D' {
				c.left = max(c.param, 1)
			}
		case b == '\n' || b == '\r' || b == '\t' || b >= 0x7f || c.size > longestNumbers:
			c.state = inText
			return false
		}
	case inSet:
		if b == '\n' || b == '\r' || b == '\t' || b >= 0x7f {
			c.state = inText
			return false
		}
		if b >= 0x30 {
			c.state = inText
		}
	case inTitle:
		switch {
		case b == 7 || b == 0x18 || b == 0x1a:
			c.state = inText
		case b == 0x1b:
			c.state = inEnd
		case c.size > longestControl:
			c.state = inText
			return false
		}
	case inEnd:
		if b == '\\' {
			c.state = inText
			return true
		}
		c.state, c.size = inEscape, 0 // another sequence begins
		return c.takes(b)
	}
	return true
}

// begin starts what the byte after ESC says.
func (c *control) begin(b byte) {
	c.size, c.param = 0, 0
	switch b {
	case '[':
		c.state = inCSI
	case ']', 'P', 'X', '^', '_':
		c.state = inTitle
	default:
		c.state = inText
	}
}
