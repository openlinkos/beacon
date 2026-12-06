// Package textdiff writes unified diffs of text, as diff -u does, for the record of a file a person or
// an agent changed on a machine. It compares lines: the common start and end are set aside, and what lies
// between is compared with Myers' algorithm, up to a bound on the edits; past it, the part that differs
// is shown as removed and added whole, which is still a correct diff, only not the shortest.
package textdiff

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Context is how many unchanged lines a hunk shows around a change.
const Context = 3

// maxEdits bounds the edit distance Myers' algorithm looks for, and so its memory (about maxEdits²
// integers).
const maxEdits = 1000

// IsText reports whether b reads as text: valid UTF-8 without NUL bytes.
func IsText(b []byte) bool { return bytes.IndexByte(b, 0) < 0 && utf8.Valid(b) }

// Unified is the unified diff of a and b, named nameA and nameB in its header; "" when they are the same.
func Unified(nameA, nameB, a, b string) string {
	if a == b {
		return ""
	}
	x, y := lines(a), lines(b)
	ops := diff(x, y)
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", nameA, nameB)
	for _, h := range hunks(ops) {
		fmt.Fprintf(&out, "@@ -%s +%s @@\n", span(h.aStart, h.aLen), span(h.bStart, h.bLen))
		for _, o := range ops[h.from:h.to] {
			out.WriteByte(o.kind)
			out.WriteString(o.text)
			if !strings.HasSuffix(o.text, "\n") {
				out.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	return out.String()
}

// lines splits s into its lines, each with its newline; the last one may have none.
func lines(s string) []string {
	if s == "" {
		return nil
	}
	out := strings.SplitAfter(s, "\n")
	if out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// op is one line of the diff: ' ' kept, '-' removed, '+' added.
type op struct {
	kind byte
	text string
}

// diff is the edit script from a to b, line by line.
func diff(a, b []string) []op {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	out := make([]op, 0, len(a)+len(b))
	for _, l := range a[:pre] {
		out = append(out, op{' ', l})
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	if mid, ok := myers(ma, mb); ok {
		out = append(out, mid...)
	} else {
		for _, l := range ma {
			out = append(out, op{'-', l})
		}
		for _, l := range mb {
			out = append(out, op{'+', l})
		}
	}
	for _, l := range a[len(a)-suf:] {
		out = append(out, op{' ', l})
	}
	return out
}

// myers finds the shortest edit script from a to b, or reports false when it is longer than maxEdits.
func myers(a, b []string) ([]op, bool) {
	n, m := len(a), len(b)
	if n == 0 || m == 0 {
		out := make([]op, 0, n+m)
		for _, l := range a {
			out = append(out, op{'-', l})
		}
		for _, l := range b {
			out = append(out, op{'+', l})
		}
		return out, true
	}
	// trace[d] holds, for each diagonal k from -d to d (index k+d), the furthest x reached with d edits.
	var trace [][]int
	at := func(d, k int) int { return trace[d][k+d] }
	end := -1
	for d := 0; d <= maxEdits && d <= n+m; d++ {
		v := make([]int, 2*d+1)
		for k := -d; k <= d; k += 2 {
			var x int
			switch {
			case d == 0:
				x = 0
			case k == -d || k != d && at(d-1, k-1) < at(d-1, k+1):
				x = at(d-1, k+1) // down: a line of b added
			default:
				x = at(d-1, k-1) + 1 // right: a line of a removed
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[k+d] = x
			if x >= n && y >= m {
				end = d
			}
		}
		trace = append(trace, v)
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		return nil, false
	}
	var rev []op
	x, y := n, m
	for d := end; d > 0; d-- {
		k := x - y
		var pk int
		if k == -d || k != d && at(d-1, k-1) < at(d-1, k+1) {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := at(d-1, pk)
		py := px - pk
		sx, sy := px, py // where the edit lands, before the snake
		if pk == k+1 {
			sy++
		} else {
			sx++
		}
		for x > sx && y > sy {
			x--
			y--
			rev = append(rev, op{' ', a[x]})
		}
		if pk == k+1 {
			rev = append(rev, op{'+', b[py]})
		} else {
			rev = append(rev, op{'-', a[px]})
		}
		x, y = px, py
	}
	for x > 0 && y > 0 {
		x--
		y--
		rev = append(rev, op{' ', a[x]})
	}
	out := make([]op, len(rev))
	for i, o := range rev {
		out[len(rev)-1-i] = o
	}
	return out, true
}

// hunk is a run of ops[from:to] shown together, and the lines of a and b it covers (1-based starts).
type hunk struct {
	from, to     int
	aStart, aLen int
	bStart, bLen int
}

// hunks groups the changes with Context lines around each; changes closer than twice that share one.
func hunks(ops []op) []hunk {
	var out []hunk
	i := 0
	for i < len(ops) {
		if ops[i].kind == ' ' {
			i++
			continue
		}
		start := max(0, i-Context)
		end := i
		for j := i; j < len(ops); j++ {
			if ops[j].kind != ' ' {
				end = j
				continue
			}
			if j-end > 2*Context {
				break
			}
		}
		stop := min(len(ops), end+Context+1)
		out = append(out, hunk{from: start, to: stop})
		i = stop
	}
	a, b := 0, 0 // lines of a and b before ops[k]
	k := 0
	for h := range out {
		for ; k < out[h].from; k++ {
			a, b = step(ops[k], a, b)
		}
		out[h].aStart, out[h].bStart = a, b
		for ; k < out[h].to; k++ {
			a, b = step(ops[k], a, b)
		}
		out[h].aLen, out[h].bLen = a-out[h].aStart, b-out[h].bStart
	}
	return out
}

func step(o op, a, b int) (int, int) {
	switch o.kind {
	case ' ':
		return a + 1, b + 1
	case '-':
		return a + 1, b
	}
	return a, b + 1
}

// span is a hunk's range as diff -u writes it: the first line and the count, the count left out when
// it is one; an empty range names the line before it.
func span(before, n int) string {
	switch n {
	case 0:
		return fmt.Sprintf("%d,0", before)
	case 1:
		return fmt.Sprintf("%d", before+1)
	}
	return fmt.Sprintf("%d,%d", before+1, n)
}
