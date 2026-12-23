// Package resp speaks Redis's protocol, RESP (versions 2 and 3), with the standard library alone:
// commands as arrays of bulk strings, a reply's first line, and whole replies of every type, read
// within bounds. The probe (Redis monitors) and Beacon (Redis databases it keeps the logins of) share
// it.
//
// Every read is bounded: a line longer than the reader's buffer, a reply nested deeper than MaxDepth, or
// bytes that are not RESP are an error that wraps ErrProtocol, never a panic.
package resp

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ErrProtocol is what answers not speaking RESP.
var ErrProtocol = errors.New("not Redis's protocol")

func protocolError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrProtocol, fmt.Sprintf(format, args...))
}

// MaxDepth is as deep as replies are read nested.
const MaxDepth = 64

// AppendCommand appends a command, an array of bulk strings, to b.
func AppendCommand(b []byte, args ...string) []byte {
	b = append(b, '*')
	b = strconv.AppendInt(b, int64(len(args)), 10)
	b = append(b, '\r', '\n')
	for _, a := range args {
		b = append(b, '$')
		b = strconv.AppendInt(b, int64(len(a)), 10)
		b = append(append(append(b, '\r', '\n'), a...), '\r', '\n')
	}
	return b
}

// Line reads a reply's first line, without its line end: its type byte and what follows it. A line
// longer than rd's buffer, or one that starts with no reply's type, is an error.
func Line(rd *bufio.Reader) (string, error) {
	line, err := rd.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return "", fmt.Errorf("%w: a reply line longer than %d bytes", ErrProtocol, rd.Size())
	}
	if err != nil {
		return "", err
	}
	s := strings.TrimRight(string(line), "\r\n")
	if s == "" || !strings.ContainsRune("+-:$*_,#!=(%~>|", rune(s[0])) {
		return "", fmt.Errorf("%w: not a Redis reply: %.40q", ErrProtocol, s)
	}
	return s, nil
}

// Reply is a reply: its type (the byte RESP gives it: + - : $ * _ , # ! = ( % ~ >), and its value.
// Text is a simple string's, an error's (! and -), a bulk or verbatim string's (kept up to the limits),
// a double's or a big number's; Int an integer's or a boolean's (1 for true); Elems an array's, a set's
// or a push's elements, or a map's keys and values in turn. Nil is a null (_, or $-1 and *-1 of RESP 2).
// Size is the bytes of a string, and Count the elements of an aggregate (a map's pairs), all of them,
// kept or not; Cut says some were not kept.
type Reply struct {
	Type  byte
	Text  string
	Int   int64
	Nil   bool
	Elems []Reply
	Size  int64
	Count int64
	Cut   bool
}

// Limits bound what Read keeps of a reply: the bytes of its strings, and the elements of its aggregates.
// Beyond them a reply is read all the same, its values counted and passed over.
type Limits struct {
	Bytes    int // bytes of strings kept, in all; 0: 1 MiB
	Elements int // elements kept, in all; 0: 10000
}

// Read reads one whole reply, an attribute before it passed over, keeping what lim allows.
func Read(rd *bufio.Reader, lim Limits) (Reply, error) {
	if lim.Bytes <= 0 {
		lim.Bytes = 1 << 20
	}
	if lim.Elements <= 0 {
		lim.Elements = 10000
	}
	r := reader{rd: rd, bytes: lim.Bytes, elems: lim.Elements, keep: true}
	return r.reply(0)
}

// Skim reads one whole reply as Read does but keeps none of its strings beyond an error's message
// (up to 512 bytes) and none of its elements: its type, size, count and, for an error, its text.
func Skim(rd *bufio.Reader) (Reply, error) {
	r := reader{rd: rd, bytes: 512}
	return r.reply(0)
}

type reader struct {
	rd           *bufio.Reader
	bytes, elems int // what may still be kept
	keep         bool
}

func (r *reader) reply(depth int) (Reply, error) {
	if depth > MaxDepth {
		return Reply{}, protocolError("a reply nested deeper than %d", MaxDepth)
	}
	for {
		line, err := Line(r.rd)
		if err != nil {
			return Reply{}, err
		}
		typ, rest := line[0], line[1:]
		if typ == '|' { // an attribute: its pairs are passed over, and the reply follows
			n, err := count(rest)
			if err != nil {
				return Reply{}, err
			}
			keep := r.keep
			r.keep = false
			for range 2 * n {
				if _, err := r.reply(depth + 1); err != nil {
					return Reply{}, err
				}
			}
			r.keep = keep
			continue
		}
		return r.value(typ, rest, depth)
	}
}

func (r *reader) value(typ byte, rest string, depth int) (Reply, error) {
	out := Reply{Type: typ}
	switch typ {
	case '+', ',', '(':
		out.Text, out.Size = rest, int64(len(rest))
	case '-':
		out.Text, out.Size = rest, int64(len(rest))
	case ':':
		n, err := strconv.ParseInt(rest, 10, 64)
		if err != nil {
			return Reply{}, protocolError("an integer %.40q", rest)
		}
		out.Int = n
	case '#':
		if rest != "t" && rest != "f" {
			return Reply{}, protocolError("a boolean %.40q", rest)
		}
		if rest == "t" {
			out.Int = 1
		}
	case '_':
		out.Nil = true
	case '$', '!', '=':
		n, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || n < -1 {
			return Reply{}, protocolError("a string's length %.40q", rest)
		}
		if n == -1 {
			out.Nil = true
			break
		}
		out.Size = n
		keep := n
		if typ != '!' && !r.keep {
			keep = 0
		}
		keep = min(keep, int64(max(0, r.bytes)))
		b := make([]byte, keep)
		if _, err := io.ReadFull(r.rd, b); err != nil {
			return Reply{}, cutShort(err)
		}
		r.bytes -= int(keep)
		if _, err := io.CopyN(io.Discard, r.rd, n-keep); err != nil {
			return Reply{}, cutShort(err)
		}
		var end [2]byte
		if _, err := io.ReadFull(r.rd, end[:]); err != nil || end != [2]byte{'\r', '\n'} {
			return Reply{}, protocolError("a string without its line end")
		}
		out.Text, out.Cut = string(b), keep < n
		if typ == '=' && len(out.Text) >= 4 && out.Text[3] == ':' && !out.Cut { // a verbatim string's format
			out.Text = out.Text[4:]
		}
	case '*', '~', '>', '%':
		n, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || n < -1 {
			return Reply{}, protocolError("an aggregate's length %.40q", rest)
		}
		if n == -1 {
			out.Nil = true
			break
		}
		out.Count = n
		items := n
		if typ == '%' {
			items = 2 * n
		}
		for i := int64(0); i < items; i++ {
			keep := r.keep && r.elems > 0
			if keep {
				r.elems--
			}
			saved := r.keep
			r.keep = keep
			e, err := r.reply(depth + 1)
			r.keep = saved
			if err != nil {
				return Reply{}, err
			}
			if keep {
				out.Elems = append(out.Elems, e)
				out.Cut = out.Cut || e.Cut
			} else if r.keep {
				out.Cut = true
			}
		}
	default:
		return Reply{}, protocolError("a reply of type %q", typ)
	}
	return out, nil
}

// count reads an aggregate's length.
func count(s string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, protocolError("a length %.40q", s)
	}
	return n, nil
}

// cutShort is a reply that ended before what it said it held.
func cutShort(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// Split reads a command line as redis-cli does: arguments separated by spaces, an argument in double
// quotes with the escapes \n \r \t \b \a \\ \" and \xHH, or in single quotes with \' alone.
func Split(line string) ([]string, error) {
	var args []string
	i := 0
	for {
		for i < len(line) && strings.IndexByte(" \t\r\n\v\f", line[i]) >= 0 {
			i++
		}
		if i >= len(line) {
			return args, nil
		}
		var cur strings.Builder
		switch line[i] {
		case '"':
			i++
			for {
				if i >= len(line) {
					return nil, errors.New("a double quote without its end")
				}
				c := line[i]
				if c == '"' {
					i++
					break
				}
				if c == '\\' && i+1 < len(line) {
					i++
					switch e := line[i]; e {
					case 'n':
						cur.WriteByte('\n')
					case 'r':
						cur.WriteByte('\r')
					case 't':
						cur.WriteByte('\t')
					case 'b':
						cur.WriteByte('\b')
					case 'a':
						cur.WriteByte('\a')
					case 'x':
						if i+2 < len(line) {
							if v, err := strconv.ParseUint(line[i+1:i+3], 16, 8); err == nil {
								cur.WriteByte(byte(v))
								i += 2
								break
							}
						}
						cur.WriteByte('x')
					default:
						cur.WriteByte(e)
					}
					i++
					continue
				}
				cur.WriteByte(c)
				i++
			}
		case '\'':
			i++
			for {
				if i >= len(line) {
					return nil, errors.New("a single quote without its end")
				}
				c := line[i]
				if c == '\'' {
					i++
					break
				}
				if c == '\\' && i+1 < len(line) && line[i+1] == '\'' {
					cur.WriteByte('\'')
					i += 2
					continue
				}
				cur.WriteByte(c)
				i++
			}
		default:
			for i < len(line) && strings.IndexByte(" \t\r\n\v\f", line[i]) < 0 {
				cur.WriteByte(line[i])
				i++
			}
			args = append(args, cur.String())
			continue
		}
		if i < len(line) && strings.IndexByte(" \t\r\n\v\f", line[i]) < 0 {
			return nil, errors.New("a closing quote must be followed by a space")
		}
		args = append(args, cur.String())
	}
}

// Quote writes an argument as redis-cli shows it: as it is when it is printable and holds no space or
// quote, else in double quotes with escapes.
func Quote(s string) string {
	plain := s != ""
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= ' ' || c >= 0x7f || c == '"' || c == '\'' || c == '\\' {
			plain = false
			break
		}
	}
	if plain {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < ' ' || c == 0x7f {
				fmt.Fprintf(&b, `\x%02x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
