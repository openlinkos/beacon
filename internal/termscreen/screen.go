// Package termscreen is a small terminal emulator: it is fed what a machine sends to a terminal and
// keeps the text the terminal shows, so that a line someone edited, completed or took from the history
// can be read as it stood on the screen. It keeps text only: no colours, no titles, no pictures. It
// follows xterm where terminals differ, and xterm.js, which the console shows, where xterm does.
package termscreen

import (
	"iter"
	"strings"
	"unicode/utf8"
)

// Bounds of what a screen keeps, whatever size a client claims its terminal has: at most MaxRows and
// History rows of MaxCols cells of the ordinary screen, and MaxRows of the alternate one, 4 bytes a cell.
// Rows take only what was printed on them.
const (
	MaxCols = 1000
	MaxRows = 500
	History = 500

	maxMarks  = 4  // combining marks kept of one cell
	maxParams = 16 // numbers read of one control sequence
	maxParam  = 1 << 16
)

const (
	blank rune = 0  // a cell nothing was printed on, or erased
	half  rune = -1 // the second half of a wide character, or the last column when one did not fit
)

// row is one row of the screen. Its cells go as far as was printed.
type row struct {
	id      uint64
	cells   []rune
	marks   map[int][]rune // combining marks, by the column of the character they stand on
	wrapped bool           // its text goes on in the row below: the terminal wrapped it
}

func (r *row) empty() bool {
	for _, c := range r.cells {
		if c != blank && c != ' ' {
			return false
		}
	}
	return true
}

// clear erases the cells [from, to).
func (r *row) clear(from, to int) {
	for c := range r.marks {
		if c >= from && c < to {
			delete(r.marks, c)
		}
	}
	if to >= len(r.cells) {
		r.cells = r.cells[:min(from, len(r.cells))]
		return
	}
	for i := from; i < to; i++ {
		r.cells[i] = blank
	}
}

// grow makes the row n cells long at least.
func (r *row) grow(n int) {
	for len(r.cells) < n {
		r.cells = append(r.cells, blank)
	}
}

// grid is one of a terminal's two screens.
type grid struct {
	rows        []*row
	x, y        int // x is cols when the last column was printed on and the next character wraps
	top, bottom int // the scroll region, both ends in it
	saved       struct {
		x, y   int
		origin bool
		g      [2]byte
		gl     int
	}
	history []*row // what scrolled off the ordinary screen, oldest at first
	first   int    // where the oldest is, once history is full
}

// Where the parser is.
const (
	ground uint8 = iota
	escape
	escapeSkip // after ESC and an intermediate: one more byte
	csi
	str    // inside OSC, DCS, SOS, PM or APC, all skipped
	strEsc // after ESC inside one
)

// Mark is a place on the screen that moves with its row as the screen scrolls.
type Mark struct {
	row uint64
	col int
}

// Screen is a terminal's screen. It is not safe for use by several goroutines at once.
type Screen struct {
	cols, nrows int
	main, alt   *grid
	g           *grid
	ids         uint64
	printed     uint64
	returned    uint64 // how much had been printed at the last carriage return
	last        rune   // the character printed last, which REP repeats
	tabs        []bool
	moved       []*row // for rotate

	state   uint8
	osc     bool // the string is an OSC, which BEL ends too
	inter   byte // the escape sequence's intermediate
	private byte // ?, >, <, = or an intermediate of a control sequence
	params  [maxParams]int
	np      int
	pending [utf8.UTFMax]byte
	npend   int

	nowrap, origin, insert, paste, keys bool
	charsets                            [2]byte
	gl                                  int
}

// New makes a blank screen of cols by rows, within the bounds.
func New(cols, rows int) *Screen {
	s := &Screen{tabs: make([]bool, MaxCols)}
	s.cols, s.nrows = clamp(cols, rows)
	s.main, s.alt = &grid{}, &grid{}
	for range s.nrows {
		s.main.rows = append(s.main.rows, s.newRow(nil))
		s.alt.rows = append(s.alt.rows, s.newRow(nil))
	}
	s.reset()
	return s
}

func clamp(cols, rows int) (int, int) {
	return min(max(cols, 1), MaxCols), min(max(rows, 1), MaxRows)
}

func (s *Screen) reset() {
	s.clear(s.main)
	s.clear(s.alt)
	s.g = s.main
	s.nowrap, s.origin, s.insert, s.paste, s.keys = false, false, false, false, false
	s.charsets, s.gl = [2]byte{'B', 'B'}, 0
	s.resetTabs()
}

func (s *Screen) resetTabs() {
	for i := range s.tabs {
		s.tabs[i] = i > 0 && i%8 == 0
	}
}

// clear makes a screen blank, as it was at first.
func (s *Screen) clear(g *grid) {
	*g = grid{rows: g.rows, bottom: s.nrows - 1}
	for i, r := range g.rows {
		g.rows[i] = s.newRow(r)
	}
}

// newRow is a blank row, made of old when that is not needed any more.
func (s *Screen) newRow(old *row) *row {
	s.ids++
	if old == nil {
		return &row{id: s.ids}
	}
	old.id, old.cells, old.wrapped = s.ids, old.cells[:0], false
	if len(old.marks) > 0 {
		old.marks = nil
	}
	return old
}

// Alternate reports whether the alternate screen shows, as in an editor or a pager.
func (s *Screen) Alternate() bool { return s.g == s.alt }

// Pasting reports whether the program asked for pasted text to be marked as such (bracketed paste).
func (s *Screen) Pasting() bool { return s.paste }

// Keys reports whether the program asked for the arrow keys to be sent as it wants them (application
// cursor keys), which those do that read keys rather than lines: pagers, editors, line editors.
func (s *Screen) Keys() bool { return s.keys }

// Printed counts the characters printed so far.
func (s *Screen) Printed() uint64 { return s.printed }

// InText reports whether the next byte is text or a control character, rather than a part of a string
// the terminal does not show (a title, say).
func (s *Screen) InText() bool { return s.state != str && s.state != strEsc }

// InEscape reports whether an escape sequence has begun and not ended.
func (s *Screen) InEscape() bool { return s.state != ground }

// Write feeds the screen what the machine sent. It never fails.
func (s *Screen) Write(p []byte) (int, error) {
	n := len(p)
	for i := 0; i < n; {
		c := p[i]
		if s.state == ground && s.npend == 0 {
			if c >= 0x20 && c < 0x7f {
				j := i + 1
				for j < n && p[j] >= 0x20 && p[j] < 0x7f {
					j++
				}
				s.ascii(p[i:j])
				i = j
				continue
			}
			if c >= 0x80 {
				if r, size := utf8.DecodeRune(p[i:]); r != utf8.RuneError || size > 1 {
					s.char(r)
					i += size
					continue
				}
			}
		}
		if s.state == str { // skipped: go to the next byte that may end it
			for i < n && p[i] >= 0x20 {
				i++
			}
			if i == n {
				break
			}
			c = p[i]
		}
		s.byte(c)
		i++
	}
	return n, nil
}

// byte takes one byte that is not plain text.
func (s *Screen) byte(c byte) {
	if s.npend > 0 || c >= 0x80 && s.state == ground {
		s.utf8(c)
		return
	}
	switch s.state {
	case str:
		switch {
		case c == 0x1b:
			s.state = strEsc
		case c == 0x07 && s.osc, c == 0x18, c == 0x1a:
			s.state = ground
		}
		return
	case strEsc:
		if s.state = ground; c != '\\' { // not its end: the string is given up, and a new sequence starts
			s.state = escape
			s.byte(c)
		}
		return
	}
	if c < 0x20 {
		s.control(c)
		return
	}
	switch s.state {
	case ground: // DEL
	case escape:
		s.escape(c)
	case escapeSkip:
		s.state = ground
		if s.inter == '(' || s.inter == ')' {
			s.charsets[s.inter-'('] = c
		}
	case csi:
		s.control2(c)
	}
}

// utf8 collects the bytes of a character that came apart, or was not valid.
func (s *Screen) utf8(c byte) {
	if s.npend > 0 && c&0xc0 != 0x80 { // cut short: what came is no character, and c stands for itself
		s.npend = 0
		s.char(utf8.RuneError)
		if c < 0x80 {
			_, _ = s.Write([]byte{c})
			return
		}
	}
	s.pending[s.npend] = c
	s.npend++
	if !utf8.FullRune(s.pending[:s.npend]) {
		return
	}
	r, size := utf8.DecodeRune(s.pending[:s.npend])
	rest := s.npend - size
	s.npend = 0
	s.char(r)
	for ; rest > 0; rest-- { // what follows a byte that was not valid is not valid either: a continuation
		s.char(utf8.RuneError)
	}
}

// control obeys a control character, which may stand inside a sequence too.
func (s *Screen) control(c byte) {
	g := s.g
	switch c {
	case '\b':
		s.back(1)
	case '\t':
		if g.x >= s.cols {
			return
		}
		for g.x = min(g.x+1, s.cols-1); g.x < s.cols-1 && !s.tabs[g.x]; g.x++ {
		}
	case '\n', '\v', '\f':
		s.lineFeed()
	case '\r':
		if g.x == 1 && s.last == ' ' && s.printed == s.returned+1 {
			s.cleared()
		}
		g.x, s.returned = 0, s.printed
	case 0x0e:
		s.gl = 1
	case 0x0f:
		s.gl = 0
	case 0x18, 0x1a:
		s.state = ground
	case 0x1b:
		s.state = escape
	}
}

func (s *Screen) escape(c byte) {
	s.state = ground
	g := s.g
	switch c {
	case '[':
		s.state, s.np, s.private = csi, 0, 0
		s.params = [maxParams]int{}
	case ']', 'P', 'X', '^', '_':
		s.state, s.osc = str, c == ']'
	case ' ', '#', '%', '(', ')', '*', '+', '-', '.', '/':
		s.state, s.inter = escapeSkip, c
	case '7':
		s.save()
	case '8':
		s.restore()
	case 'D':
		s.lineFeed()
	case 'E':
		g.x = 0
		s.lineFeed()
	case 'M':
		if s.settle(); g.y == g.top {
			s.scrollDown(g.top, 1)
		} else {
			g.y = max(g.y-1, 0)
		}
	case 'H':
		if g.x < len(s.tabs) {
			s.tabs[g.x] = true
		}
	case 'c':
		s.reset()
	}
}

func (s *Screen) save() {
	g := s.g
	g.saved.x, g.saved.y, g.saved.origin, g.saved.g, g.saved.gl = g.x, g.y, s.origin, s.charsets, s.gl
}

func (s *Screen) restore() {
	g := s.g
	g.x, g.y = min(g.saved.x, s.cols), min(g.saved.y, s.nrows-1)
	s.origin, s.gl, s.charsets = g.saved.origin, g.saved.gl, g.saved.g
	if s.charsets[0] == 0 { // nothing was saved
		s.charsets = [2]byte{'B', 'B'}
	}
}

// control2 takes one byte of a control sequence after ESC [.
func (s *Screen) control2(c byte) {
	switch {
	case c >= '0' && c <= '9':
		if s.np == 0 {
			s.np = 1
		}
		if s.np <= maxParams {
			p := &s.params[s.np-1]
			*p = min(*p*10+int(c-'0'), maxParam)
		}
	case c == ';' || c == ':':
		if s.np == 0 {
			s.np = 1
		}
		s.np = min(s.np+1, maxParams+1)
	case c < 0x40: // ?, >, <, =, or an intermediate: whichever it is, the sequence is not the plain one
		s.private = c
	default:
		s.state = ground
		if c < 0x7f {
			s.sequence(c)
		}
	}
}

// arg is the i-th number of the sequence, def when it is missing or 0.
func (s *Screen) arg(i, def int) int {
	if i >= min(s.np, maxParams) || s.params[i] == 0 {
		return def
	}
	return s.params[i]
}

func (s *Screen) sequence(c byte) {
	g := s.g
	if s.private != 0 {
		switch {
		case s.private == '?' && (c == 'h' || c == 'l'):
			for i := range min(s.np, maxParams) {
				s.mode(s.params[i], c == 'h')
			}
		case s.private == '?' && c == 'J':
			s.eraseDisplay(s.arg(0, 0))
		case s.private == '?' && c == 'K':
			s.eraseLine(s.arg(0, 0))
		case s.private == '!' && c == 'p': // soft reset
			s.nowrap, s.origin, s.insert = false, false, false
			s.charsets, s.gl = [2]byte{'B', 'B'}, 0
			g.top, g.bottom = 0, s.nrows-1
		}
		return
	}
	n := s.arg(0, 1)
	switch c {
	case '@':
		s.settle()
		s.insertCells(n)
	case 'A':
		s.up(n)
	case 'B', 'e':
		s.down(n)
	case 'C', 'a':
		g.x = min(g.x+n, s.cols-1)
	case 'D':
		s.back(n)
	case 'E':
		s.down(n)
		g.x = 0
	case 'F':
		s.up(n)
		g.x = 0
	case 'G', '`':
		g.x = min(n, s.cols) - 1
	case 'H', 'f':
		s.row(n)
		g.x = min(s.arg(1, 1), s.cols) - 1
	case 'd':
		s.settle()
		s.row(n)
	case 'I':
		for ; n > 0 && g.x < s.cols-1; n-- {
			s.control('\t')
		}
	case 'Z':
		g.x = min(g.x, s.cols-1)
		for ; n > 0 && g.x > 0; n-- {
			for g.x--; g.x > 0 && !s.tabs[g.x]; g.x-- {
			}
		}
	case 'J':
		s.eraseDisplay(s.arg(0, 0))
	case 'K':
		s.eraseLine(s.arg(0, 0))
	case 'L':
		if g.y >= g.top && g.y <= g.bottom {
			s.scrollDown(g.y, n)
			g.x = 0
		}
	case 'M':
		if g.y >= g.top && g.y <= g.bottom {
			s.scrollUp(g.y, n, false)
			g.x = 0
		}
	case 'P':
		s.settle()
		s.deleteCells(n)
	case 'S':
		s.scrollUp(g.top, n, true)
	case 'T':
		s.scrollDown(g.top, n)
	case 'X':
		s.settle()
		s.eraseCells(g.x, min(g.x+n, s.cols))
	case 'b':
		if s.last != 0 { // to the row's end: no program asks for more, and it would cost more than it says
			for range min(n, max(s.cols-g.x, 1)) {
				s.put(s.last)
			}
		}
	case 'g':
		switch s.arg(0, 0) {
		case 0:
			if g.x < len(s.tabs) {
				s.tabs[g.x] = false
			}
		case 3:
			clear(s.tabs)
		}
	case 'h', 'l':
		for i := range min(s.np, maxParams) {
			if s.params[i] == 4 {
				s.insert = c == 'h'
			}
		}
	case 'r':
		top, bottom := n-1, min(s.arg(1, s.nrows), s.nrows)-1
		if top < bottom {
			g.top, g.bottom = top, bottom
			s.row(1)
			g.x = 0
		}
	case 's':
		s.save()
	case 'u':
		s.restore()
	}
}

func (s *Screen) mode(n int, on bool) {
	switch n {
	case 1:
		s.keys = on
	case 6:
		s.origin = on
		s.row(1)
		s.g.x = 0
	case 7:
		s.nowrap = !on
	case 47, 1047, 1049:
		if n == 1049 && on && s.g == s.main {
			s.save()
		}
		if on && s.g == s.main {
			x, y := s.main.x, s.main.y
			s.clear(s.alt)
			s.g = s.alt
			s.g.x, s.g.y = x, y
		} else if !on && s.g == s.alt {
			s.g = s.main
			if n == 1049 {
				s.restore()
			}
		}
	case 1048:
		if on {
			s.save()
		} else {
			s.restore()
		}
	case 2004:
		s.paste = on
	}
}

// row moves the cursor to row n, counted from 1, of the screen or, in origin mode, of the scroll region.
func (s *Screen) row(n int) {
	g := s.g
	if s.origin {
		g.y = min(g.top+n-1, g.bottom)
		return
	}
	g.y = min(n, s.nrows) - 1
}

func (s *Screen) up(n int) {
	s.settle()
	g := s.g
	limit := 0
	if g.y >= g.top {
		limit = g.top
	}
	g.y = max(g.y-n, limit)
}

func (s *Screen) down(n int) {
	s.settle()
	g := s.g
	limit := s.nrows - 1
	if g.y <= g.bottom {
		limit = g.bottom
	}
	g.y = min(g.y+n, limit)
}

func (s *Screen) back(n int) {
	s.g.x = max(min(s.g.x, s.cols-1)-n, 0)
}

// settle drops a wrap that was to come: whatever moves the cursor up or down leaves it in the last column.
func (s *Screen) settle() { s.g.x = min(s.g.x, s.cols-1) }

func (s *Screen) lineFeed() {
	s.settle()
	g := s.g
	switch {
	case g.y == g.bottom:
		s.scrollUp(g.top, 1, true)
	case g.y < s.nrows-1:
		g.y++
	}
}

// scrollUp moves the rows from top to the bottom of the scroll region up by n. Those that leave the top of
// the ordinary screen are kept in the history when keep is set.
func (s *Screen) scrollUp(top, n int, keep bool) {
	g := s.g
	n = min(n, g.bottom-top+1)
	if n == 1 { // a new line at the bottom, by far the most common
		gone := g.rows[top]
		copy(g.rows[top:g.bottom], g.rows[top+1:g.bottom+1])
		g.rows[g.bottom] = gone
	} else {
		s.rotate(g.rows[top:g.bottom+1], n)
	}
	keep = keep && top == 0 && g == s.main
	for i := g.bottom - n + 1; i <= g.bottom; i++ {
		gone := g.rows[i]
		if keep {
			if len(g.history) < History {
				g.history = append(g.history, gone)
				gone = nil
			} else {
				g.history[g.first], gone = gone, g.history[g.first]
				g.first = (g.first + 1) % History
			}
		}
		g.rows[i] = s.newRow(gone)
	}
}

// scrollDown moves the rows from top to the bottom of the scroll region down by n.
func (s *Screen) scrollDown(top, n int) {
	g := s.g
	n = min(n, g.bottom-top+1)
	s.rotate(g.rows[top:g.bottom+1], g.bottom-top+1-n)
	for i := top; i < top+n; i++ {
		g.rows[i] = s.newRow(g.rows[i])
	}
}

// rotate moves the first n of rows to their end.
func (s *Screen) rotate(rows []*row, n int) {
	s.moved = append(s.moved[:0], rows[:n]...)
	copy(rows, rows[n:])
	copy(rows[len(rows)-n:], s.moved)
	clear(s.moved)
}

func (s *Screen) eraseDisplay(how int) {
	g := s.g
	switch how {
	case 0:
		if g.x == 0 && g.y > 0 { // zsh starts its prompt so: what comes is no part of the line above
			g.rows[g.y-1].wrapped = false
		}
		s.eraseCells(g.x, s.cols)
		for _, r := range g.rows[g.y+1:] {
			s.wipe(r)
		}
	case 1:
		for _, r := range g.rows[:g.y] {
			s.wipe(r)
		}
		s.eraseCells(0, min(g.x+1, s.cols))
	case 2:
		for _, r := range g.rows {
			s.wipe(r)
		}
	case 3:
		g.history, g.first = nil, 0
	}
}

func (s *Screen) wipe(r *row) {
	r.clear(0, s.cols)
	r.wrapped = false
}

func (s *Screen) eraseLine(how int) {
	switch how {
	case 0:
		s.eraseCells(s.g.x, s.cols)
	case 1:
		s.eraseCells(0, min(s.g.x+1, s.cols))
	case 2:
		s.eraseCells(0, s.cols)
	}
}

// eraseCells erases the cells [from, to) of the cursor's row.
func (s *Screen) eraseCells(from, to int) {
	r := s.g.rows[s.g.y]
	s.split(r, from)
	s.split(r, to)
	r.clear(from, to)
	if from < s.cols && to >= s.cols {
		r.wrapped = false
	}
}

// split erases a wide character that the cells from x on would leave half of.
func (s *Screen) split(r *row, x int) {
	if x > 0 && x < len(r.cells) && r.cells[x] == half {
		r.clear(x-1, x)
		if x < len(r.cells) {
			r.cells[x] = blank
		}
	}
}

func (s *Screen) insertCells(n int) {
	x := min(s.g.x, s.cols-1)
	r := s.g.rows[s.g.y]
	if n = min(n, s.cols-x); x < len(r.cells) {
		s.split(r, x)
		r.grow(x)
		old := len(r.cells)
		r.grow(min(old+n, s.cols))
		if x+n < len(r.cells) {
			copy(r.cells[x+n:], r.cells[x:])
		}
		for i := x; i < min(x+n, len(r.cells)); i++ {
			r.cells[i] = blank
		}
		if last := len(r.cells) - 1; last == s.cols-1 && Width(r.cells[last]) == 2 { // its second half went over the edge
			r.cells[last] = blank
		}
		r.shift(x, n, s.cols)
	}
}

func (s *Screen) deleteCells(n int) {
	x := min(s.g.x, s.cols-1)
	r := s.g.rows[s.g.y]
	if n = min(n, s.cols-x); x < len(r.cells) {
		s.split(r, x)
		s.split(r, x+n)
		if x+n < len(r.cells) {
			r.cells = append(r.cells[:x], r.cells[x+n:]...)
		} else {
			r.cells = r.cells[:min(x, len(r.cells))]
		}
		r.shift(x, -n, s.cols)
	}
	r.wrapped = false
}

// shift moves the combining marks from column x on by n columns.
func (r *row) shift(x, n, cols int) {
	if len(r.marks) == 0 {
		return
	}
	moved := map[int][]rune{}
	for c, m := range r.marks {
		switch {
		case c < x:
			moved[c] = m
		case c+n >= x && c+n < cols:
			moved[c+n] = m
		}
	}
	r.marks = moved
}

// wrap goes to the next row because the text does.
func (s *Screen) wrap() {
	g := s.g
	g.rows[g.y].wrapped = true
	g.x = 0
	s.lineFeed()
}

// ascii prints characters of one column each.
func (s *Screen) ascii(p []byte) {
	if s.insert || s.charsets[s.gl] == '0' {
		for _, c := range p {
			s.put(rune(c))
		}
		return
	}
	s.printed += uint64(len(p))
	s.last = rune(p[len(p)-1])
	g := s.g
	for len(p) > 0 {
		if g.x >= s.cols {
			if s.nowrap {
				g.x = s.cols - 1
				p = p[len(p)-1:]
			} else {
				s.wrap()
			}
		}
		r := g.rows[g.y]
		n := min(len(p), s.cols-g.x)
		end := g.x + n
		s.split(r, g.x)
		s.split(r, end)
		if len(r.cells) < end {
			r.grow(g.x)
			if cap(r.cells) >= end {
				r.cells = r.cells[:end]
			} else {
				r.cells = append(r.cells, make([]rune, end-len(r.cells))...)
			}
		}
		cells := r.cells[g.x:end]
		for i := range cells {
			cells[i] = rune(p[i])
		}
		if len(r.marks) > 0 {
			for c := range r.marks {
				if c >= g.x && c < end {
					delete(r.marks, c)
				}
			}
		}
		if end == s.cols {
			r.wrapped = false
		}
		g.x, p = end, p[n:]
	}
}

// char prints a character that is not ASCII, or obeys it: a control character of the 8-bit set.
func (s *Screen) char(r rune) {
	if r >= 0x80 && r < 0xa0 {
		switch r {
		case 0x84, 0x85, 0x8d, 0x90, 0x98, 0x9b, 0x9d, 0x9e, 0x9f:
			s.escape(byte(r) - 0x40)
		}
		return
	}
	s.put(r)
}

// graphics are the characters of the DEC line drawing set, from 0x60 to 0x7e.
var graphics = []rune("◆▒␉␌␍␊°±␤␋┘┐┌└┼⎺⎻─⎼⎽├┤┴┬│≤≥π≠£·")

func (s *Screen) put(c rune) {
	g := s.g
	w := Width(c)
	if w == 0 {
		x := min(g.x, s.cols) - 1
		r := g.rows[g.y]
		if x > 0 && x < len(r.cells) && r.cells[x] == half {
			x--
		}
		if x >= 0 && x < len(r.cells) && len(r.marks[x]) < maxMarks {
			if r.marks == nil {
				r.marks = map[int][]rune{}
			}
			r.marks[x] = append(r.marks[x], c)
		}
		return
	}
	if c >= 0x60 && c <= 0x7e && s.charsets[s.gl] == '0' {
		c = graphics[c-0x60]
	}
	s.printed++
	s.last = c
	if w > s.cols {
		return
	}
	if g.x+w > s.cols {
		switch {
		case s.nowrap:
			g.x = s.cols - w
		case g.x < s.cols: // a wide character does not fit in the last column
			r := g.rows[g.y]
			s.split(r, g.x)
			r.grow(g.x + 1)
			r.cells[g.x] = half
			s.wrap()
		default:
			s.wrap()
		}
	}
	if s.insert {
		s.insertCells(w)
	}
	r := g.rows[g.y]
	end := g.x + w
	s.split(r, g.x)
	s.split(r, end)
	r.grow(end)
	if len(r.marks) > 0 {
		delete(r.marks, g.x)
	}
	r.cells[g.x] = c
	if w == 2 {
		r.cells[g.x+1] = half
	}
	if end == s.cols {
		r.wrapped = false
	}
	g.x = end
}

// Reading the screen. A line is one or more rows: those the terminal wrapped are one line.

// count is how many rows there are to read, the history's first; at is the i-th.
func (g *grid) count() int { return len(g.history) + len(g.rows) }

func (g *grid) at(i int) *row {
	if i < len(g.history) {
		return g.history[(g.first+i)%len(g.history)]
	}
	return g.rows[i-len(g.history)]
}

// lineOf is the first and the last row of the line that row i is a part of.
func (g *grid) lineOf(i int) (first, last int) {
	first, last = i, i
	for first > 0 && g.at(first-1).wrapped {
		first--
	}
	for last < g.count()-1 && g.at(last).wrapped {
		last++
	}
	return first, last
}

// text appends the cells [0, to) of r; a wrapped row's to its full width.
func (s *Screen) text(b *strings.Builder, r *row, to int) {
	for i, c := range r.cells[:min(to, len(r.cells))] {
		switch c {
		case half:
			continue
		case blank:
			c = ' '
		}
		b.WriteRune(c)
		for _, m := range r.marks[i] {
			b.WriteRune(m)
		}
	}
	if r.wrapped {
		for i := len(r.cells); i < min(to, s.cols); i++ {
			b.WriteByte(' ')
		}
	}
}

// rowsText is the text of the rows first to last of one line, the last one's cells up to to.
func (s *Screen) rowsText(first, last, to int) string {
	var b strings.Builder
	for i := first; i < last; i++ {
		s.text(&b, s.g.at(i), s.cols)
	}
	r := s.g.at(last)
	s.text(&b, r, to)
	if to <= s.cols && !r.wrapped {
		for i := len(r.cells); i < to; i++ { // blank cells before the cursor
			b.WriteByte(' ')
		}
	}
	return b.String()
}

func (s *Screen) cursorRow() int { return len(s.g.history) + s.g.y }

// Cursor is where the cursor is.
func (s *Screen) Cursor() Mark { return Mark{row: s.g.rows[s.g.y].id, col: s.g.x} }

// SameRow reports whether two places are on one row.
func (s *Screen) SameRow(a, b Mark) bool { return a.row == b.row }

// LastRune is the last character on the cursor's row that is not a space; 0 when it is empty.
func (s *Screen) LastRune() rune {
	c := s.g.rows[s.g.y].cells
	for i := len(c) - 1; i >= 0; i-- {
		if c[i] > ' ' {
			return c[i]
		}
	}
	return 0
}

// Before is the text of the cursor's line up to the cursor.
func (s *Screen) Before() string {
	first, _ := s.g.lineOf(s.cursorRow())
	return s.rowsText(first, s.cursorRow(), s.g.x)
}

// After is the text of the cursor's line from the cursor on.
func (s *Screen) After() string {
	after, ok := strings.CutPrefix(s.line(s.cursorRow()), s.Before())
	if !ok { // nothing stands as far as the cursor
		return ""
	}
	return after
}

// line is the text of the line row i is a part of.
func (s *Screen) line(i int) string {
	first, last := s.g.lineOf(i)
	return s.rowsText(first, last, s.cols+1)
}

// Line is the text of the n-th line above the cursor's (0: the cursor's own), and false when there is
// none that far up.
func (s *Screen) Line(n int) (string, bool) {
	i := s.cursorRow()
	for ; n > 0; n-- {
		first, _ := s.g.lineOf(i)
		if i = first - 1; i < 0 {
			return "", false
		}
	}
	return s.line(i), true
}

// Lines gives the text of the cursor's line (0) and of each above it, as Line does.
func (s *Screen) Lines() iter.Seq2[int, string] {
	return func(yield func(int, string) bool) {
		n := 0
		for i := s.cursorRow(); i >= 0; n++ {
			if !yield(n, s.line(i)) {
				return
			}
			first, _ := s.g.lineOf(i)
			i = first - 1
		}
	}
}

// Find tells how many lines above the cursor's m is, and the text of its line before it; false when its
// row is gone, or is below the cursor's.
func (s *Screen) Find(m Mark) (n int, before string, ok bool) {
	i := s.cursorRow()
	_, i = s.g.lineOf(i)
	for i >= 0 {
		first, last := s.g.lineOf(i)
		for j := first; j <= last; j++ {
			if s.g.at(j).id == m.row {
				return n, s.rowsText(first, j, m.col), true
			}
		}
		i = first - 1
		n++
	}
	return 0, "", false
}

// Headless reports whether the cursor's line may have lost its beginning: it starts in the oldest row there
// is, and rows older than that are gone.
func (s *Screen) Headless() bool {
	first, _ := s.g.lineOf(s.cursorRow())
	return first == 0 && len(s.g.history) == History
}

// LastLine reports whether nothing stands under the cursor's line.
func (s *Screen) LastLine() bool {
	_, last := s.g.lineOf(s.cursorRow())
	return last+1 >= s.g.count() || s.g.at(last+1).empty()
}

// cleared is told of a space between two carriage returns: the end of what zsh prints before its prompt, a
// mark and as many spaces as take the cursor to a new row unless it was at the start of one. Where they
// went over the edge, the row they went into is a new line's all the same.
func (s *Screen) cleared() {
	y := s.cursorRow()
	if y == 0 || !s.g.at(y-1).wrapped || !s.g.at(y).empty() {
		return
	}
	r := s.g.at(y - 1)
	if len(s.g.at(y).cells) == s.cols { // the mark was in this row too
		r.wrapped = false
	}
	for x := len(r.cells) - 1; x >= 0; x-- {
		if c := r.cells[x]; c != blank && c != ' ' {
			r.wrapped = r.wrapped && c != '%' && c != '#'
			return
		}
	}
}

// EndLine says that the cursor's line has ended: what is printed under it is no part of it, even where
// the terminal had wrapped the line into a row that was erased since.
func (s *Screen) EndLine() {
	_, last := s.g.lineOf(s.cursorRow())
	for i := s.cursorRow(); i <= last; i++ {
		if r := s.g.at(i); r.wrapped && (i == last || s.g.at(i+1).empty()) {
			r.wrapped = false
			return
		}
	}
}

// Resize gives the terminal its new size. The lines of the ordinary screen are wrapped anew, as the
// terminals people use do; a program on the alternate screen draws it again itself.
func (s *Screen) Resize(cols, rows int) {
	cols, rows = clamp(cols, rows)
	if cols == s.cols && rows == s.nrows {
		return
	}
	s.reflow(s.main, cols, rows)
	alt := s.alt
	for len(alt.rows) < rows {
		alt.rows = append(alt.rows, s.newRow(nil))
	}
	alt.rows = alt.rows[:rows]
	for _, r := range alt.rows {
		if cols < len(r.cells) {
			s.split(r, cols)
			r.clear(cols, len(r.cells))
		}
		if cols != s.cols {
			r.wrapped = false
		}
	}
	alt.x, alt.y = min(alt.x, cols-1), min(alt.y, rows-1)
	alt.top, alt.bottom = 0, rows-1
	s.cols, s.nrows = cols, rows
}

// reflow wraps g's lines at cols, and keeps the cursor on the character it was at.
func (s *Screen) reflow(g *grid, cols, rows int) {
	cur := len(g.history) + g.y
	end := cur // the last row with anything on it
	for i := g.count() - 1; i > cur; i-- {
		if len(g.at(i).cells) > 0 {
			end = i
			break
		}
	}
	var out []*row
	x, y := 0, 0
	for i := 0; i <= end; {
		first, last := g.lineOf(i)
		i = last + 1
		if last > end {
			last = end
		}
		var cells []rune
		marks := map[int][]rune{}
		at := -1 // the cursor's place in the line
		for j := first; j <= last; j++ {
			r := g.at(j)
			if j == cur {
				at = len(cells) + g.x
			}
			base := len(cells)
			for c, m := range r.marks {
				marks[base+c] = m
			}
			cells = append(cells, r.cells...)
			if j < last {
				if n := len(cells); n == base+s.cols && cells[n-1] == half && (n < 2 || Width(cells[n-2]) != 2) { // a wide character did not fit there
					cells = cells[:n-1]
				} else {
					for len(cells) < base+s.cols {
						cells = append(cells, blank)
					}
				}
			}
		}
		id := g.at(first).id
		for from, more := 0, true; more; {
			to := min(from+cols, len(cells))
			r := &row{id: id}
			if to < len(cells) && cells[to] == half && to-1 > from {
				to-- // the wide character goes to the next row whole
			}
			r.cells = append(make([]rune, 0, to-from+1), cells[from:to]...)
			for c, m := range marks {
				if c >= from && c < to {
					if r.marks == nil {
						r.marks = map[int][]rune{}
					}
					r.marks[c-from] = m
				}
			}
			more = to < len(cells)
			if more && to-from < cols {
				r.cells = append(r.cells, half)
			}
			r.wrapped = more
			if at >= from && (at < to || !more) {
				if y, x = len(out), at-from; x > cols { // past the text's end, where nothing stands
					x = cols
				}
			}
			out = append(out, r)
			s.ids++
			id, from = s.ids, to
		}
	}
	top := max(len(out)-rows, 0)
	top = min(top, y)
	if y-top >= rows {
		top = y - rows + 1
	}
	g.history, g.first = nil, 0
	if from := max(top-History, 0); top > 0 {
		g.history = append(g.history, out[from:top]...)
	}
	g.rows = append([]*row(nil), out[top:min(len(out), top+rows)]...)
	for len(g.rows) < rows {
		g.rows = append(g.rows, s.newRow(nil))
	}
	g.x, g.y = x, y-top
	g.top, g.bottom = 0, rows-1
	g.saved.x, g.saved.y = min(g.saved.x, cols-1), min(g.saved.y, rows-1)
}
