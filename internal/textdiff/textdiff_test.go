package textdiff

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
)

func TestUnified(t *testing.T) {
	a := "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\n"
	b := "one\ntwo\nthree\nfour\nFIVE\nsix\nseven\neight\nnine\nten\neleven\n"
	want := `--- a/f
+++ b/f
@@ -2,9 +2,10 @@
 two
 three
 four
-five
+FIVE
 six
 seven
 eight
 nine
 ten
+eleven
`
	if got := Unified("a/f", "b/f", a, b); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := Unified("a", "b", a, a); got != "" {
		t.Errorf("same text: %q", got)
	}
}

func TestNewFileAndNoNewline(t *testing.T) {
	got := Unified("/dev/null", "b/f", "", "x\ny")
	want := "--- /dev/null\n+++ b/f\n@@ -0,0 +1,2 @@\n+x\n+y\n\\ No newline at end of file\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	got = Unified("a/f", "b/f", "x\n", "")
	if want := "--- a/f\n+++ b/f\n@@ -1 +0,0 @@\n-x\n"; got != want {
		t.Errorf("emptied: got %q, want %q", got, want)
	}
}

// apply applies a unified diff to a, as patch does, so that the tests can check that a diff takes a to b.
func apply(t *testing.T, a, d string) string {
	t.Helper()
	if d == "" {
		return a
	}
	src := lines(a)
	var out []string
	pos := 0
	body := strings.SplitAfter(d, "\n")
	for i := 2; i < len(body); i++ {
		l := body[i]
		if l == "" {
			continue
		}
		if strings.HasPrefix(l, "@@ ") {
			minus := strings.Fields(l)[1][1:]
			start, _, _ := strings.Cut(minus, ",")
			n, _ := strconv.Atoi(start)
			count := 1
			if _, c, ok := strings.Cut(minus, ","); ok {
				count, _ = strconv.Atoi(c)
			}
			if count > 0 {
				n--
			}
			out = append(out, src[pos:n]...)
			pos = n
			continue
		}
		if strings.HasPrefix(l, "\\") { // the line before had no newline
			last := len(out) - 1
			if body[i-1][0] == '-' {
				continue
			}
			out[last] = strings.TrimSuffix(out[last], "\n")
			continue
		}
		switch l[0] {
		case ' ':
			out = append(out, src[pos])
			pos++
		case '-':
			pos++
		case '+':
			out = append(out, l[1:])
		}
	}
	out = append(out, src[pos:]...)
	return strings.Join(out, "")
}

func TestRandomRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	words := []string{"a\n", "b\n", "c\n", "d\n", "e\n", "f\n"}
	gen := func() string {
		var b strings.Builder
		for range r.IntN(40) {
			b.WriteString(words[r.IntN(len(words))])
		}
		if r.IntN(4) == 0 {
			b.WriteString("tail")
		}
		return b.String()
	}
	for i := range 500 {
		a, b := gen(), gen()
		d := Unified("a", "b", a, b)
		if got := apply(t, a, d); got != b {
			t.Fatalf("case %d: applying the diff gives %q, want %q\n%s", i, got, b, d)
		}
	}
}

func TestLargeRewriteStaysCorrect(t *testing.T) {
	var a, b strings.Builder
	for i := range 3000 {
		a.WriteString("old " + strconv.Itoa(i) + "\n")
		b.WriteString("new " + strconv.Itoa(i) + "\n")
	}
	d := Unified("a", "b", a.String(), b.String())
	if got := apply(t, a.String(), d); got != b.String() {
		t.Fatal("a rewrite past the bound does not apply")
	}
}

func TestIsText(t *testing.T) {
	if !IsText([]byte("plain\n")) || IsText([]byte{0, 1}) || IsText([]byte{0xff, 0xfe}) {
		t.Error("IsText")
	}
}
