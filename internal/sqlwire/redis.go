package sqlwire

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/resp"
)

// Redis, as redis-cli speaks it (package resp): over TLS when the database says so, from the start (Redis
// has no request for it); signed in with AUTH, as the kept login's user (an ACL user, Redis 6 and later)
// or, as the user default (or none), with the password alone (requirepass, which is the user default's
// password since Redis 6, and the only one before); then SELECT of the database asked for, a number.
// Beacon's own connections speak RESP 2; a client's connection, relayed, speaks what the client asks
// for (HELLO 3).

// RedisAuth is the AUTH command that signs in as l: AUTH user password for an ACL user, AUTH password
// for the user default (requirepass), which every Redis reads, Redis 5 and before too.
func RedisAuth(l Login) []string {
	if l.User == "" || l.User == "default" {
		return []string{"AUTH", l.Password}
	}
	return []string{"AUTH", l.User, l.Password}
}

// redisSignIn signs in to a Redis server as l and selects database (none: the server's 0).
func (c *Conn) redisSignIn(ctx context.Context, cfg *tls.Config, l Login, database string) error {
	if cfg != nil {
		if err := c.startTLS(ctx, cfg); err != nil {
			return err
		}
	}
	c.rd = bufio.NewReaderSize(c.conn, 64<<10)
	if l.Password != "" || l.User != "" {
		r, err := c.redisCall(resp.Limits{Bytes: maxSignIn}, RedisAuth(l)...)
		switch {
		case err != nil:
			return err
		case r.Type == '-' || r.Type == '!':
			return fmt.Errorf("%w: %s", ErrSignIn, redact(r.Text, l.Password))
		case r.Type != '+':
			return fmt.Errorf("%w: AUTH answered with a reply of type %q", ErrProtocol, r.Type)
		}
	}
	if database != "" && database != "0" {
		r, err := c.redisCall(resp.Limits{Bytes: maxSignIn}, "SELECT", database)
		switch {
		case err != nil:
			return err
		case r.Type == '-' || r.Type == '!':
			return fmt.Errorf("%w: SELECT %s: %s", ErrSignIn, database, r.Text)
		}
	}
	return nil
}

// redisCall sends a command and reads its reply.
func (c *Conn) redisCall(lim resp.Limits, args ...string) (resp.Reply, error) {
	if _, err := c.conn.Write(resp.AppendCommand(nil, args...)); err != nil {
		return resp.Reply{}, lost(err)
	}
	r, err := resp.Read(c.rd, lim)
	if err != nil {
		return resp.Reply{}, redisReadError(err)
	}
	return r, nil
}

// redisReadError is a failure to read a reply: the connection's, or the protocol's.
func redisReadError(err error) error {
	if errors.Is(err, resp.ErrProtocol) {
		return fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	return lost(err)
}

// redisVersion asks the server its version: INFO server's redis_version, or, for a user whose ACL does
// not let it run INFO (one with +@read alone, say), HELLO's version (Redis 6 and later); "" when neither
// says.
func (c *Conn) redisVersion() string {
	r, err := c.redisCall(resp.Limits{Bytes: 64 << 10}, "INFO", "server")
	if err != nil {
		return ""
	}
	if r.Type != '-' && r.Type != '!' {
		for line := range strings.SplitSeq(r.Text, "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "redis_version:"); ok {
				return "Redis " + v
			}
		}
	}
	if r, err = c.redisCall(resp.Limits{Bytes: 64 << 10}, "HELLO"); err != nil || r.Type != '*' && r.Type != '%' {
		return ""
	}
	for i := 0; i+1 < len(r.Elems); i += 2 {
		if r.Elems[i].Text == "version" && r.Elems[i+1].Text != "" {
			return "Redis " + r.Elems[i+1].Text
		}
	}
	return ""
}

// redisQuery runs a command line, as redis-cli reads one, and returns its reply as JSON: a string as a
// string (one that is not UTF-8 written as redis-cli writes it, with \xHH), a number as a number, nil as
// null, an array or a set as an array, a map as an object (its keys as text), a boolean as a boolean.
// Type says the reply's type; RowCount is an aggregate's elements, 1 for a value, 0 for nil; an error
// reply is Result.Error, its first word the code (ERR, WRONGTYPE, NOAUTH, …).
func (c *Conn) redisQuery(statement string, lim Limits) (Result, error) {
	args, err := resp.Split(statement)
	if err != nil || len(args) == 0 {
		return Result{Error: &ServerError{Code: "ERR", Message: "beacon: not a command line: " + errText(err)}}, nil
	}
	r, err := c.redisCall(resp.Limits{Bytes: lim.Bytes, Elements: lim.Rows}, args...)
	if err != nil {
		return Result{}, err
	}
	out := Result{ReplyType: ReplyType(r)}
	if r.Type == '-' || r.Type == '!' {
		code, msg, _ := strings.Cut(r.Text, " ")
		out.Error = &ServerError{Code: code, Message: msg}
		return out, nil
	}
	switch {
	case r.Nil:
	case r.Type == '*' || r.Type == '~' || r.Type == '%' || r.Type == '>':
		out.RowCount = r.Count
	default:
		out.RowCount = 1
	}
	var b bytes.Buffer
	redisJSON(&b, r)
	out.Reply, out.Truncated = b.Bytes(), r.Cut
	return out, nil
}

// errText is an error's text, or "" for none.
func errText(err error) string {
	if err == nil {
		return "it is empty"
	}
	return err.Error()
}

// ReplyType says a reply's type as the record keeps it: its type and size, never its value (simple
// string OK and QUEUED, which say how a command went, aside).
func ReplyType(r resp.Reply) string {
	n := func(what string, k int64, unit string) string {
		if k == 1 {
			return what + " of 1 " + unit
		}
		return what + " of " + strconv.FormatInt(k, 10) + " " + unit + "s"
	}
	switch {
	case r.Nil:
		return "nil"
	case r.Type == '+' && (r.Text == "OK" || r.Text == "QUEUED" || r.Text == "PONG"):
		return r.Text
	}
	switch r.Type {
	case '+':
		return "simple string"
	case '-', '!':
		return "error"
	case ':':
		return "integer"
	case '$':
		return n("bulk string", r.Size, "byte")
	case '=':
		return n("verbatim string", r.Size, "byte")
	case ',':
		return "double"
	case '#':
		return "boolean"
	case '(':
		return "big number"
	case '*':
		return n("array", r.Count, "element")
	case '~':
		return n("set", r.Count, "element")
	case '%':
		return n("map", r.Count, "pair")
	case '>':
		return n("push", r.Count, "element")
	}
	return "reply"
}

// redisJSON writes a reply as JSON.
func redisJSON(b *bytes.Buffer, r resp.Reply) {
	text := func(s string) {
		if !utf8.ValidString(s) {
			s = redisEscape(s)
		}
		q, _ := json.Marshal(s)
		b.Write(q)
	}
	switch {
	case r.Nil:
		b.WriteString("null")
		return
	}
	switch r.Type {
	case ':': // a number, unless a float64 would round it (JSON's readers, JavaScript and MCP, hold numbers so)
		if r.Int > 1<<53-1 || r.Int < -(1<<53-1) {
			text(strconv.FormatInt(r.Int, 10))
		} else {
			b.WriteString(strconv.FormatInt(r.Int, 10))
		}
	case '#':
		b.WriteString(strconv.FormatBool(r.Int == 1))
	case ',':
		f, err := strconv.ParseFloat(r.Text, 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			text(r.Text) // inf, -inf and nan, as Redis writes them
			return
		}
		b.WriteString(strconv.FormatFloat(f, 'g', -1, 64))
	case '(': // a big number, as a string: no float64 holds it
		text(r.Text)
	case '*', '~', '>':
		b.WriteByte('[')
		for i, e := range r.Elems {
			if i > 0 {
				b.WriteByte(',')
			}
			redisJSON(b, e)
		}
		b.WriteByte(']')
	case '%':
		b.WriteByte('{')
		for i := 0; i+1 < len(r.Elems); i += 2 {
			if i > 0 {
				b.WriteByte(',')
			}
			k := r.Elems[i]
			key := k.Text
			if k.Type == ':' {
				key = strconv.FormatInt(k.Int, 10)
			}
			text(key)
			b.WriteByte(':')
			redisJSON(b, r.Elems[i+1])
		}
		b.WriteByte('}')
	default:
		text(r.Text)
	}
}

// redisEscape writes text that is not UTF-8 as redis-cli does, its bytes outside printable ASCII as \xHH.
func redisEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			b.WriteString(`\\`)
		case c >= 0x20 && c < 0x7f:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, `\x%02x`, c)
		}
	}
	return b.String()
}
