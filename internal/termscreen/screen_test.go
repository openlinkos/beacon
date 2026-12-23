package termscreen

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"
)

// show is the screen as text: its rows down to the last with anything on it, each without what is blank
// at its end.
func show(s *Screen) string {
	var out []string
	for i := range s.g.rows {
		var b strings.Builder
		s.text(&b, s.g.rows[i], s.cols)
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

// TestScreen: what each control function terminals share leaves on a screen of 10 columns and 4 rows,
// whether what the machine sent came whole or a byte at a time.
func TestScreen(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"text", "ab\r\ncd", "ab\ncd"},
		{"a bare new line keeps the column", "ab\ncd", "ab\n  cd"},
		{"wrap", "0123456789ab", "0123456789\nab"},
		{"the last column does not wrap by itself", "0123456789\r\nab", "0123456789\nab"},
		{"the last column, then back to its row's start", "0123456789\rX", "X123456789"},
		{"no autowrap", "\x1b[?7l0123456789ab", "012345678b"},
		{"scroll", "1\r\n2\r\n3\r\n4\r\n5", "2\n3\n4\n5"},
		{"backspace", "abc\b\bX", "aXc"},
		{"backspace at the last column", "0123456789\bX", "01234567X9"},
		{"tab", "a\tb", "a       b"},
		{"tab stops", "\x1b[3g\x1b[4G\x1bH\ra\tb", "a  b"},
		{"erase to the end", "abcdef\x1b[3D\x1b[K", "abc"},
		{"erase to the start", "abcdef\x1b[3D\x1b[1K", "    ef"},
		{"erase the row", "abc\x1b[2KX", "   X"},
		{"clear", "abc\r\ndef\x1b[H\x1b[2Jx", "x"},
		{"clear below", "ab\r\ncd\r\nef\x1b[2;2H\x1b[J", "ab\nc"},
		{"clear above", "ab\r\ncd\r\nef\x1b[2;1H\x1b[1J", "\n d\nef"},
		{"insert characters", "abcd\x1b[3D\x1b[2@XY", "aXYbcd"},
		{"insert at the edge", "0123456789\x1b[1G\x1b[3@", "   0123456"},
		{"insert mode", "abcd\x1b[3D\x1b[4hXY\x1b[4l", "aXYbcd"},
		{"delete characters", "abcdef\x1b[4D\x1b[2P", "abef"},
		{"erase characters", "abcdef\x1b[4D\x1b[2X", "ab  ef"},
		{"insert rows", "1\r\n2\r\n3\x1b[2;1H\x1b[LX", "1\nX\n2\n3"},
		{"delete rows", "1\r\n2\r\n3\x1b[1;1H\x1b[2M", "3"},
		{"scroll region", "1\r\n2\r\n3\r\n4\x1b[2;3r\x1b[3;1H\nX", "1\n3\nX\n4"},
		{"scroll down at the region's top", "1\r\n2\r\n3\r\n4\x1b[2;3r\x1b[2;1H\x1bMX", "1\nX\n2\n4"},
		{"scroll up", "1\r\n2\r\n3\x1b[S", "2\n3"},
		{"scroll down", "1\r\n2\x1b[T", "\n1\n2"},
		{"origin mode", "\x1b[2;3r\x1b[?6h\x1b[1;1HX\x1b[?6l", "\nX"},
		{"cursor moves", "\x1b[2;3HA\x1b[AB\x1b[2BC\x1b[1GD\x1b[2dE", "   B\n EA\nD   C"},
		{"save and restore", "ab\x1b7cd\x1b8X", "abXd"},
		{"repeat", "a\x1b[3b", "aaaa"},
		{"alternate screen", "ab\x1b[?1049hxyz\x1b[?1049lc", "abc"},
		{"colours", "\x1b[1;31ma\x1b[0mb\x1b[38;5;196mc\x1b[38:2::1:2:3md", "abcd"},
		{"a title", "\x1b]0;alice@web: ~\x07a\x1b]2;t\x1b\\b", "ab"},
		{"a string cut short by a new sequence", "\x1b]0;x\x1b[31ma", "a"},
		{"a string given up", "\x1bPq#0\x18a", "a"},
		{"BEL inside a DCS", "\x1bPq\x07x\x1b\\a", "a"},
		{"wide", "\u4f60\u597d", "\u4f60\u597d"},
		{"wide at the edge", "012345678\u4f60", "012345678\n\u4f60"},
		{"half of a wide character overwritten", "\u4f60\u597d\x1b[2GX", " X\u597d"},
		{"half of a wide character erased", "\u4f60\u597d\x1b[4G\x1b[K", "\u4f60"},
		{"a combining mark", "e\u0301x", "e\u0301x"},
		{"a combining mark over a wide character", "\u304b\u3099x", "\u304b\u3099x"},
		{"line drawing", "\x1b(0lqk\x1b(Bq", "┌─┐q"},
		{"shifted line drawing", "\x1b)0\x0eq\x0fq", "─q"},
		{"bytes that are no character", "a\xffb\xe4\xbdc", "a\ufffdb\ufffdc"},
		{"8-bit controls", "ab\u009b1Dc", "ac"},
		{"private sequences", "\x1b[>c\x1b[?2004h\x1b[6 q\x1b[=1ua", "a"},
		{"reset", "ab\x1bcx", "x"},
		{"a new line inside a sequence", "a\x1b[1\nCb", "a\n  b"},
		{"zsh's mark of a partial line", "ab\x1b[7m%\x1b[27m\x1b[1m\x1b[0m         \r \r$ ", "ab%\n$"},
	} {
		s := New(10, 4)
		_, _ = s.Write([]byte(c.in))
		if got := show(s); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		one := New(10, 4)
		for i := range len(c.in) {
			_, _ = one.Write([]byte{c.in[i]})
		}
		if got := show(one); got != c.want {
			t.Errorf("%s, a byte at a time: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestLines: the lines are read whole across the rows the terminal wrapped them into, and across those
// that scrolled off.
func TestLines(t *testing.T) {
	s := New(10, 4)
	_, _ = s.Write([]byte("$ first\r\n$ echo "))
	m := s.Cursor()
	if got := s.Before(); got != "$ echo " {
		t.Errorf("before the cursor: %q", got)
	}
	_, _ = s.Write([]byte("0123456789\u4f60\u597d end"))
	if got, _ := s.Line(0); got != "$ echo 0123456789\u4f60\u597d end" {
		t.Errorf("a line of three rows: %q", got)
	}
	n, before, ok := s.Find(m)
	if n != 0 || before != "$ echo " || !ok {
		t.Errorf("the mark: %d %q %t", n, before, ok)
	}
	_, _ = s.Write([]byte("\x1b[3D")) // back over "end"
	if got, want := s.Before(), "$ echo 0123456789\u4f60\u597d "; got != want || s.After() != "end" {
		t.Errorf("around the cursor: %q %q", got, s.After())
	}
	if got, _ := s.Line(1); got != "$ first" {
		t.Errorf("the line above: %q", got)
	}
	for range 8 {
		_, _ = s.Write([]byte("\r\nx"))
	}
	if n, before, ok = s.Find(m); n != 8 || before != "$ echo " || !ok {
		t.Errorf("the mark, scrolled off: %d %q %t", n, before, ok)
	}
	if got, _ := s.Line(8); got != "$ echo 0123456789\u4f60\u597d end" {
		t.Errorf("the line, scrolled off: %q", got)
	}
	if _, ok := s.Line(10); ok {
		t.Error("a line above the first")
	}
	_, _ = s.Write([]byte(strings.Repeat("\r\n", History+10)))
	if _, _, ok = s.Find(m); ok || len(s.main.history) != History {
		t.Errorf("a line past the history was found; %d rows kept", len(s.main.history))
	}
}

// TestLineEnds: a line that filled its last row exactly, or was shortened to it, is not joined with what
// is printed under it once it has ended.
func TestLineEnds(t *testing.T) {
	s := New(10, 4)
	_, _ = s.Write([]byte("01234567890\b\x1b[K\x1b[A")) // wrapped, and the last character erased again
	if !s.LastLine() {
		t.Error("something stands under the line")
	}
	s.EndLine()
	_, _ = s.Write([]byte("\r\noutput"))
	if got, _ := s.Line(0); got != "output" {
		t.Errorf("the line under it: %q", got)
	}
	_, _ = s.Write([]byte("\x1b[A"))
	if s.LastLine() {
		t.Error("nothing stands under the line above")
	}
}

// TestResize: the ordinary screen's lines are wrapped anew and the cursor stays where it was in its
// line; the alternate screen's are cut.
func TestResize(t *testing.T) {
	s := New(10, 4)
	_, _ = s.Write([]byte("one\r\n$ 0123456789\u4f60\u597de\u0301x\x1b[2D"))
	before, line := s.Before(), "$ 0123456789\u4f60\u597de\u0301x"
	for _, size := range [][2]int{{30, 4}, {7, 4}, {5, 2}, {12, 9}, {3, 3}, {10, 4}} {
		s.Resize(size[0], size[1])
		if got, _ := s.Line(0); got != line || s.Before() != before {
			t.Errorf("%v: %q, before the cursor %q", size, got, s.Before())
		}
	}
	if got, _ := s.Line(1); got != "one" {
		t.Errorf("the line above: %q", got)
	}
	_, _ = s.Write([]byte("X"))
	if got, _ := s.Line(0); got != "$ 0123456789\u4f60\u597dXx" {
		t.Errorf("typed after it: %q", got)
	}
	_, _ = s.Write([]byte("\x1b[?1049h\x1b[H0123456789"))
	s.Resize(5, 2)
	if got := show(s); got != "01234" {
		t.Errorf("the alternate screen: %q", got)
	}
}

func TestWidth(t *testing.T) {
	for i := 1; i < len(wide); i++ {
		if wide[i][0] <= wide[i-1][1] || wide[i][0] > wide[i][1] {
			t.Errorf("the table is out of order at %x", wide[i][0])
		}
	}
	for r, want := range map[rune]int{'a': 1, 'é': 1, '\u0301': 0, '\u4e2d': 2, '\u3002': 2, '😀': 2, '│': 1, '\u200d': 0, '\uff71': 1, '\ud55c': 2, '❯': 1, '➜': 1} {
		if got := Width(r); got != want {
			t.Errorf("%q takes %d columns, want %d", r, got, want)
		}
	}
}

// check fails when the screen is not whole.
func check(t *testing.T, s *Screen) {
	t.Helper()
	for _, g := range []*grid{s.main, s.alt} {
		if len(g.rows) != s.nrows || g.x < 0 || g.x > s.cols || g.y < 0 || g.y >= s.nrows || g.top < 0 || g.bottom >= s.nrows || g.top > g.bottom {
			t.Fatalf("%d rows of %d, the cursor at %d,%d of %d columns, the region %d to %d", len(g.rows), s.nrows, g.x, g.y, s.cols, g.top, g.bottom)
		}
		for i := range g.count() {
			if r := g.at(i); len(r.cells) > s.cols {
				t.Fatalf("a row of %d cells on a screen of %d columns", len(r.cells), s.cols)
			}
		}
		if len(g.history) > History {
			t.Fatalf("%d rows of history", len(g.history))
		}
	}
	for _, text := range []string{s.Before(), s.After()} {
		if !utf8.ValidString(text) {
			t.Fatalf("not text: %q", text)
		}
	}
	_, _ = s.Line(3)
	_, _, _ = s.Find(s.Cursor())
	_ = s.LastLine()
}

// FuzzScreen: nothing a machine sends, however it is cut, breaks the screen, and the cuts change nothing.
func FuzzScreen(f *testing.F) {
	for _, seed := range []string{"$ ls\r\n", "\x1b[2;3r\x1b[5M\x1b[?1049h\u4f60\x1b[999999999999;3H", "\x1b]0;t\x07\x1b[4habc\x1b[3P\x1b[b", "e\u0301\x1b[2@\x1b[?6h\x1b[9T\x1b8"} {
		f.Add([]byte(seed), uint16(10), uint16(4), uint8(3))
	}
	f.Fuzz(func(t *testing.T, in []byte, cols, rows uint16, cut uint8) {
		w, h := int(cols%40)+1, int(rows%12)+1
		whole, parts := New(w, h), New(w, h)
		_, _ = whole.Write(in)
		check(t, whole)
		for i := 0; i < len(in); i += int(cut) + 1 {
			_, _ = parts.Write(in[i:min(i+int(cut)+1, len(in))])
		}
		if show(whole) != show(parts) {
			t.Fatalf("whole %q, in parts %q", show(whole), show(parts))
		}
		whole.Resize(int(rows%40)+1, int(cols%12)+1)
		check(t, whole)
		whole.EndLine()
		_, _ = whole.Write(in)
		check(t, whole)
		whole.Resize(w, h)
		check(t, whole)
	})
}

// TestRandom does what the fuzzer does, with sequences a terminal knows, on every run.
func TestRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	parts := []string{"a", "word ", "\u4f60", "e\u0301", "\r", "\n", "\b", "\t", "\x1b[%dA", "\x1b[%dB", "\x1b[%dC", "\x1b[%dD", "\x1b[%dG", "\x1b[%d;3H", "\x1b[%dJ",
		"\x1b[%dK", "\x1b[%d@", "\x1b[%dP", "\x1b[%dX", "\x1b[%dL", "\x1b[%dM", "\x1b[%dS", "\x1b[%dT", "\x1b[%d;5r", "\x1b7", "\x1b8", "\x1bM", "\x1bD", "\x1b[?1049h",
		"\x1b[?1049l", "\x1b[4h", "\x1b[4l", "\x1b[%db", "\x1b[?6h", "\x1b[?6l", "\x1b[?7h", "\x1b[?7l", "\x1b(0", "\x1b(B", "a longer text that wraps over a few rows"}
	for range 300 {
		s := New(1+r.IntN(30), 1+r.IntN(10))
		for range 200 {
			p := strings.Replace(parts[r.IntN(len(parts))], "%d", string(rune('0'+r.IntN(10))), 1)
			_, _ = s.Write([]byte(p))
			if r.IntN(40) == 0 {
				s.Resize(1+r.IntN(30), 1+r.IntN(10))
			}
			check(t, s)
		}
	}
}

// zsh ends a line that a program left open with a mark and as many spaces as reach the next row. The prompt
// after them is a line of its own, also where the line that was left open took them over the edge.
func TestLineLeftOpen(t *testing.T) {
	mark := "\x1b[7m%\x1b[27m" + strings.Repeat(" ", 19) + "\r \r"
	for _, open := range []string{"", "a", "ls sa", "twenty characters 20"} {
		s := New(20, 5)
		_, _ = s.Write([]byte(open + mark + "\r\x1b[J$ next"))
		if got, _ := s.Line(0); got != "$ next" {
			t.Errorf("after %q the prompt's line is %q", open, got)
		}
		if got, _ := s.Line(1); !strings.HasPrefix(got, open) {
			t.Errorf("the line above it is %q, want %q", got, open)
		}
	}
	s := New(20, 5) // a line editor goes to the next row with a space and a carriage return
	_, _ = s.Write([]byte("\r$ eighteen letters:," + " \r" + "and more"))
	if got, _ := s.Line(0); got != "$ eighteen letters:,and more" {
		t.Errorf("a line that goes on: %q", got)
	}
}

func TestKeys(t *testing.T) {
	s := New(20, 5)
	for _, c := range []struct {
		seq  string
		want bool
	}{{"\x1b[?1h\x1b=", true}, {"\x1b[?2004h", true}, {"\x1b[?1l\x1b>", false}, {"\x1b[?1h", true}, {"\x1bc", false}} {
		if _, _ = s.Write([]byte(c.seq)); s.Keys() != c.want {
			t.Errorf("after %q: %v", c.seq, s.Keys())
		}
	}
}

func benchmark(b *testing.B, line string) {
	data := []byte(strings.Repeat(line, 1<<20/len(line)))
	s := New(120, 40)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		_, _ = s.Write(data)
	}
}

func BenchmarkLog(b *testing.B) {
	benchmark(b, "2026-12-22T07:18:03.123Z level=info msg=\"request served\" path=/api/v1/commands status=200 ms=12\r\n")
}

func BenchmarkShortLines(b *testing.B) { benchmark(b, "drwx\r\n") }

func BenchmarkColours(b *testing.B) {
	benchmark(b, "\x1b[01;34mdirectory\x1b[0m  \x1b[01;32mprogram\x1b[0m  file.txt  \x1b[38;5;196mred\x1b[0m\r\n")
}

func BenchmarkChinese(b *testing.B) {
	benchmark(b, "\u670d\u52a1\u5668\u5df2\u7ecf\u542f\u52a8\uff0c\u6b63\u5728\u7b49\u5f85\u8fde\u63a5\uff0c\u7aef\u53e3 17006\r\n")
}

func BenchmarkBinary(b *testing.B) {
	r := rand.New(rand.NewPCG(3, 4))
	line := make([]byte, 4096)
	for i := range line {
		line[i] = byte(r.UintN(256))
	}
	benchmark(b, string(line))
}

// BenchmarkCostly are the sequences that make a terminal do the most for their few bytes, on the largest
// screen there is: a machine that sends nothing else is still read at some speed.
func BenchmarkCostly(b *testing.B) {
	for name, seq := range map[string]string{"repeat": "a\x1b[9999b", "scroll": "\x1b[250S", "scroll down": "\x1b[250T", "clear": "\x1b[2J", "reset": "\x1bc",
		"alternate": "\x1b[?1049h\x1b[?1049l", "insert": "\x1b[1;1H\x1b[9L", "characters": "\x1b[1;1H\x1b[@", "new lines": "\n"} {
		b.Run(name, func(b *testing.B) {
			data := []byte(strings.Repeat(seq, 1<<16/len(seq)))
			s := New(MaxCols, MaxRows)
			_, _ = s.Write([]byte(strings.Repeat("x", MaxCols*MaxRows)))
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				_, _ = s.Write(data)
			}
		})
	}
}
