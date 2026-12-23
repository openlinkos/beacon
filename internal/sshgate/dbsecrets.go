package sshgate

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The secrets in an SQL statement's text, found so that no record, log or error keeps them. The text is
// that of any of the three SQL engines, perhaps cut short, so it is read for all of their ways to write a
// literal at once: what one of them would read as a secret is hidden, though another would not.

// span is a literal that holds a secret, from its prefix to its closing quote, and what is in it
// (in, inTo).
type span struct{ from, to, in, inTo int }

// sqlSecrets finds the literals a statement sets passwords and secrets with, in their order, none within
// another:
//
//   - after a name that ends in PASSWORD, PASSWD, PWD, PASSPHRASE or SECRET, quoted or not, with =, :=,
//     =>, :, TO or a parenthesis between them or none, and SET PASSWORD FOR user =;
//   - IDENTIFIED … BY, AS or USING, and REPLACE with the old password after any of these;
//   - every literal among the arguments of the SQL Server procedures that take a password by position;
//   - in a string, password=x as connection strings have it; and a URL's password (scheme://user:x@host).
//
// A literal is quoted ('x', "x", with a prefix as E, N or U& or MySQL's character set, or with its
// quotes doubled or escaped, within another literal), in dollar quotes, or hexadecimal; comments may stand
// before it; and it may be an argument of a function. One without its end runs to the end of the text.
func sqlSecrets(s string) []span {
	sc := secretScan{s: s, steps: 64*len(s) + 1024}
	sc.words()
	sc.connections()
	slices.SortFunc(sc.found, func(a, b span) int { return a.from - b.from })
	out := sc.found[:0]
	for _, f := range sc.found {
		if n := len(out); n > 0 && f.from < out[n-1].to { // the two readings of one place: hidden to the farther end
			last := &out[n-1]
			last.to, last.inTo = max(last.to, f.to), max(last.inTo, f.inTo)
			continue
		}
		out = append(out, f)
	}
	return out
}

// secretScan reads a statement's text for sqlSecrets. Steps bounds the work: a text made to take more is
// hidden from where it ran out.
type secretScan struct {
	s     string
	steps int
	found []span
	near  int // where the last value read ends at the nearest
}

func isWord(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= utf8.RuneSelf
}

// wordEnd is where the word at i ends (i itself: there is none).
func (c *secretScan) wordEnd(i int) int {
	for i < len(c.s) && isWord(c.s[i]) {
		n := 1
		if c.s[i] >= utf8.RuneSelf {
			var r rune
			if r, n = utf8.DecodeRuneInString(c.s[i:]); unicode.IsSpace(r) {
				break
			}
		}
		i += n
	}
	return i
}

// secretWords end the names of settings, options and columns that hold passwords.
var secretWords = []string{"password", "passwd", "pwd", "passphrase", "secret"}

// secretProcedures are SQL Server's procedures that take a password among their arguments, by position
// as well as by name: which of the arguments it is cannot be told, so that each is hidden.
var secretProcedures = []string{"sp_addlogin", "sp_password", "sp_setapprole", "sp_approlepassword", "sp_addapprole",
	"sp_addlinkedsrvlogin", "sp_change_users_login"}

// words looks at every word of the text, wherever it stands (a statement in a literal or in a comment that
// MySQL runs is a statement), for one a secret follows.
func (c *secretScan) words() {
	setting := false // after IDENTIFIED or a password, in the same statement: BY, AS, USING and REPLACE say one
	comment := strings.LastIndex(c.s, "/*")
	for i := 0; i < len(c.s); {
		if c.steps < 0 {
			c.found = append(c.found, span{i, len(c.s), i, len(c.s)})
			return
		}
		end := c.wordEnd(i)
		if end == i {
			setting = setting && c.s[i] != ';'
			i++
			continue
		}
		c.steps -= end - i
		if end-i > 128 {
			i = end
			continue
		}
		word := strings.ToLower(c.s[i:end])
		i = end
		var after func(p int, nested bool)
		switch {
		case word == "identified":
			setting = true
			continue
		case setting && (word == "by" || word == "as" || word == "using" || word == "replace"):
			after = c.value
		case slices.Contains(secretProcedures, word):
			after = c.arguments
		case slices.ContainsFunc(secretWords, func(w string) bool { return strings.HasSuffix(word, w) }):
			after = c.assigned
		default:
			continue
		}
		n := len(c.found)
		c.near = len(c.s)
		for _, nested := range []bool{false, true} { // MySQL's comments do not nest; PostgreSQL's and SQL Server's do
			after(end, nested)
			if comment < end {
				break
			}
		}
		if len(c.found) > n {
			setting = true
			i = max(i, c.near)
		}
	}
}

// blank passes over white space and comments from p on. A comment MySQL runs (/*! … */) is passed over as
// far as its text begins.
func (c *secretScan) blank(p int, nested bool) int {
	s, from := c.s, p
	defer func() { c.steps -= p - from }()
	for p < len(s) && c.steps >= p-from {
		switch rest := s[p:]; {
		case s[p] <= ' ':
			p++
		case s[p] >= utf8.RuneSelf:
			r, n := utf8.DecodeRuneInString(rest)
			if !unicode.IsSpace(r) {
				return p
			}
			p += n
		case strings.HasPrefix(rest, "/*!"), strings.HasPrefix(rest, "/*M!"), strings.HasPrefix(rest, "/*+"):
			p += strings.IndexAny(rest, "!+") + 1
			for p < len(s) && s[p] >= '0' && s[p] <= '9' {
				p++
			}
		case strings.HasPrefix(rest, "/*"):
			depth := 1
			for p += 2; p < len(s) && depth > 0; {
				switch {
				case strings.HasPrefix(s[p:], "*/"):
					depth--
					p += 2
				case nested && strings.HasPrefix(s[p:], "/*"):
					depth++
					p += 2
				default:
					p++
				}
			}
		case strings.HasPrefix(rest, "*/"): // the end of a comment MySQL runs
			p += 2
		case s[p] == '#', strings.HasPrefix(rest, "--"):
			n := strings.IndexAny(rest, "\r\n")
			if n < 0 {
				n = len(rest)
			}
			p += n
		default:
			return p
		}
	}
	return p
}

// assigned reads what follows the name of a password at p: what sets it (= and the like, or nothing),
// then its value.
func (c *secretScan) assigned(p int, nested bool) {
	s := c.s
	q := p // the name may be quoted: "password" = 'x', [password] = 'x', in JSON \"password\": \"x\"
	if q < len(s) && s[q] == '\\' {
		q++
	}
	if q < len(s) && strings.IndexByte("\"'`]", s[q]) >= 0 {
		if q = c.blank(q+1, nested); q < len(s) && (s[q] == '=' || s[q] == ':') {
			p = q
		}
	}
	p = c.blank(p, nested)
	if end := c.wordEnd(p); strings.EqualFold(s[p:end], "for") { // SET PASSWORD FOR 'user'@'host' =
		p = c.blank(end, nested)
		for p < len(s) && s[p] != '=' && c.steps >= 0 {
			switch end := c.wordEnd(p); {
			case s[p] == '\'' || s[p] == '"' || s[p] == '`':
				near, _, _ := c.quoted(p)
				p = near
			case end > p:
				if strings.EqualFold(s[p:end], "to") {
					return // TO RANDOM
				}
				p = end
			case s[p] == '@' || s[p] == '.' || s[p] == '%' || s[p] == '-':
				p++
			default:
				q := c.blank(p, nested)
				if q == p {
					return
				}
				p = q
			}
			c.steps--
		}
	}
	for p < len(s) {
		end := c.wordEnd(p)
		switch {
		case s[p] == '=' || s[p] == ':':
			p++
			if p < len(s) && (s[p] == '=' || s[p] == '>') {
				p++
			}
		case strings.EqualFold(s[p:end], "to"):
			p = end
		default:
			c.value(p, nested)
			return
		}
		p = c.blank(p, nested)
	}
}

// value hides the literals of the expression at p: a literal, those next to it and joined to it (|| and
// +), and those within a function's parentheses.
func (c *secretScan) value(p int, nested bool) {
	p = c.blank(p, nested)
	c.joined(p, nested)
	// the quote may instead end the literal the statement is put together in: '… PASSWORD = ' + QUOTENAME(N'x')
	if p < len(c.s) && (c.s[p] == '\'' || c.s[p] == '"') {
		if p = c.blank(p+1, nested); strings.HasPrefix(c.s[p:], "+") || strings.HasPrefix(c.s[p:], "||") {
			c.joined(c.blank(p+1+strings.Count(c.s[p:p+1], "|"), nested), nested)
		}
	}
}

// joined is value from p on.
func (c *secretScan) joined(p int, nested bool) {
	s := c.s
	for p < len(s) && c.steps >= 0 {
		apart := false // a literal next to this one is part of it; a quote right after it ends what it is in
		if end, ok := c.literal(p); ok {
			p = c.blank(end, nested)
			apart = p > end
		} else {
			end := c.wordEnd(p)
			q := c.blank(end, nested)
			if q >= len(s) || s[q] != '(' { // a name, a parameter: no literal, unless one is joined to it
				p = q
				if end == q && (p >= len(s) || s[p] != '+' && s[p] != '|') {
					return
				}
				apart = true
			} else {
				p = c.blank(c.within(q+1, nested), nested)
			}
		}
		switch {
		case strings.HasPrefix(s[p:], "||"):
			p += 2
		case p < len(s) && s[p] == '+':
			p++
		default:
			if _, ok := c.literalStart(p); !ok || !apart {
				return
			}
		}
		p = c.blank(p, nested)
	}
}

// within hides the literals from p, after an opening parenthesis, to the one that closes it, and returns
// where that ends.
func (c *secretScan) within(p int, nested bool) int {
	s := c.s
	for depth := 1; p < len(s) && c.steps >= 0; {
		if end, ok := c.literal(p); ok {
			p = end
			continue
		}
		c.steps--
		switch s[p] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				c.reach(p + 1)
				return p + 1
			}
		}
		switch end, next := c.wordEnd(p), c.blank(p, nested); {
		case end > p:
			p = end
		case next > p:
			p = next
		default:
			p++
		}
	}
	return p
}

// arguments hides the literals of a procedure's arguments, from p to where they end: a semicolon, or a
// line's end where no comma or value is awaited.
func (c *secretScan) arguments(p int, nested bool) {
	s := c.s
	awaited, braces := true, 0 // a value is: after the procedure's name, a comma or =
	for p < len(s) && c.steps >= 0 {
		if open, ok := c.literalStart(p); ok {
			end, _ := c.literal(p)
			c.found[len(c.found)-1].from = open // its prefix stays
			p, awaited = end, false
			continue
		}
		c.steps--
		switch ch := s[p]; {
		case ch == ';':
			return
		case ch == '\n' || ch == '\r':
			if q := c.blank(p, nested); !awaited && braces == 0 && (q >= len(s) || s[q] != ',') {
				return
			}
			p = c.blank(p, nested)
			continue
		case ch == ',' || ch == '=':
			awaited = true
		case ch == '{': // {Encrypt N'x'}
			braces++
		case ch == '}':
			braces--
		case isWord(ch):
			awaited = false
			p = c.wordEnd(p)
			continue
		default:
			if q := c.blank(p, nested); q > p {
				if n := strings.IndexAny(s[p:q], "\r\n"); n >= 0 && (ch == '-' || ch == '#') { // a comment to the line's end: the line ends there
					q = p + n
				} else if ch <= ' ' {
					q = p + 1
				}
				p = q
				continue
			}
		}
		p++
	}
}

// reach notes that a value read ends at end, for the scan to go on from the nearest of them.
func (c *secretScan) reach(end int) { c.near = min(c.near, end) }

// literal hides the literal at p, and returns where it ends at the nearest; false when none is there.
func (c *secretScan) literal(p int) (int, bool) {
	open, ok := c.literalStart(p)
	if !ok {
		return p, false
	}
	s := c.s
	switch s[open] {
	case '$':
		tag := s[open : open+strings.IndexByte(s[open+1:], '$')+2]
		in := open + len(tag)
		n := strings.Index(s[in:], tag)
		end, to := len(s), len(s)
		if n >= 0 {
			to, end = in+n, in+n+len(tag)
		}
		c.found = append(c.found, span{p, end, in, to})
		c.steps -= end - p
		c.reach(end)
		return end, true
	case '0': // 0x…
		end := c.wordEnd(open)
		c.found = append(c.found, span{p, end, open, end})
		c.reach(end)
		return end, true
	}
	near, far, in := c.quoted(open)
	to := far
	for to > in && (s[to-1] == s[in-1] || s[to-1] == '\\') {
		to--
	}
	c.found = append(c.found, span{p, far, in, to})
	c.reach(near)
	return near, true
}

// literalStart is where the literal at p opens, past its prefix: a quote (perhaps escaped), the dollar of
// a dollar quote, or 0x; false when no literal is there.
func (c *secretScan) literalStart(p int) (int, bool) {
	s := c.s
	if p >= len(s) {
		return 0, false
	}
	quote := func(i int) bool {
		return i < len(s) && (s[i] == '\'' || s[i] == '"' || s[i] == '\\' && i+1 < len(s) && (s[i+1] == '\'' || s[i+1] == '"'))
	}
	if quote(p) {
		return p, true
	}
	switch ch := s[p]; {
	case ch == '$':
		i := p + 1
		if i < len(s) && s[i] >= '0' && s[i] <= '9' { // $1: a parameter
			return 0, false
		}
		i = c.wordEnd(i)
		return p, i < len(s) && s[i] == '$'
	case ch == '0':
		return p, p+2 < len(s) && s[p+1]|0x20 == 'x'
	case strings.IndexByte("eEnNbBxX", ch) >= 0 && quote(p+1):
		return p + 1, true
	case (ch == 'u' || ch == 'U') && p+1 < len(s) && s[p+1] == '&' && quote(p+2):
		return p + 2, true
	case ch == '_': // MySQL's character set: _utf8mb4 'x'
		i := c.blank(c.wordEnd(p), false)
		return i, quote(i)
	}
	return 0, false
}

// quoted reads the quoted literal that opens at p: where it ends if a backslash means nothing in it (near)
// and if one escapes the character after it (far), and where what it holds begins. Within another literal
// its quotes are doubled, once for each literal it is in, or escaped.
func (c *secretScan) quoted(p int) (near, far, in int) {
	s := c.s
	if s[p] == '\\' { // \'x\'
		q := s[p+1]
		for i := p + 2; i < len(s); i++ {
			if s[i] == q {
				c.steps -= i - p
				return i + 1, i + 1, p + 2
			}
		}
		c.steps -= len(s) - p
		return len(s), len(s), p + 2
	}
	q := s[p]
	run := func(i int) int {
		n := 0
		for i+n < len(s) && s[i+n] == q {
			n++
		}
		return n
	}
	n := run(p)
	unit := n & -n // the quotes that stand for one: the literal's own, and pairs of them that it holds
	ends := func(escapes bool) int {
		first := true
		for i := p + n; i < len(s); {
			if s[i] == '\\' && escapes {
				i += 2
				continue
			}
			if s[i] != q {
				i++
				continue
			}
			m := run(i)
			if first && m < unit { // '' or ”” with nothing in it, and the next literal
				return p + n
			}
			first = false
			if k := m / unit; k%2 == 1 || m%unit != 0 {
				return i + k*unit
			}
			i += m
		}
		if first && unit > 1 {
			return p + n
		}
		return len(s)
	}
	near = ends(false)
	if far = near; strings.IndexByte(s[p:near], '\\') >= 0 {
		far = ends(true)
	}
	if far < near {
		near, far = far, near
	}
	c.steps -= 2 * (far - p)
	return near, far, p + unit
}

var (
	// secretPair is a password in a connection string: password=x, PWD=x or PWD={x}, to a space, a
	// semicolon, an ampersand or a quote.
	secretPair = regexp.MustCompile(`(?i)(?:password|passwd|pwd|passphrase|secret)=(\{[^{}]*\}|[^\s;&'"\\{}$][^\s;&'"\\]*)`)
	// secretURL is a URL with a password: scheme://user:x@host.
	secretURL = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s:/?#@'"]*:([^\s@/?#'"]+)@`)
)

// connections hides the passwords of the connection strings and URLs in the text's strings.
func (c *secretScan) connections() {
	for _, m := range secretURL.FindAllStringSubmatchIndex(c.s, -1) {
		c.found = append(c.found, span{m[2], m[3], m[2], m[3]})
	}
	pairs := secretPair.FindAllStringSubmatchIndex(c.s, -1)
	if len(pairs) == 0 {
		return
	}
	c.steps = 64*len(c.s) + 1024
	for _, escapes := range []bool{false, true} { // outside of a string, password=x is a column and its value
		next := 0
		for i := 0; i < len(c.s) && next < len(pairs); {
			if c.steps < 0 {
				c.found = append(c.found, span{i, len(c.s), i, len(c.s)})
				return
			}
			open, ok := c.literalStart(i)
			if !ok || c.s[open] == '0' || c.s[open] == '\\' {
				i++
				continue
			}
			end, to := len(c.s), len(c.s)
			if c.s[open] == '$' {
				tag := c.s[open : open+strings.IndexByte(c.s[open+1:], '$')+2]
				if n := strings.Index(c.s[open+len(tag):], tag); n >= 0 {
					to = open + len(tag) + n
					end = to + len(tag)
				}
			} else if near, far, _ := c.quoted(open); escapes {
				end = far
			} else {
				end = near
			}
			for next < len(pairs) && pairs[next][2] < end {
				if m := pairs[next]; m[2] > open && m[2] < to {
					c.found = append(c.found, span{m[2], min(m[3], to), m[2], min(m[3], to)})
				}
				next++
			}
			i = end
		}
	}
}
