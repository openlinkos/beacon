package sshgate

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/openlinkos/beacon/internal/resp"
)

// A Redis server's replies to a client through a forward. Beacon reads each as it passes and passes it on
// as it came, but for what the client must not see of what Beacon keeps: the values of the settings
// that hold passwords in CONFIG GET's answer (requirepass, which is the password Beacon keeps for an
// account that is Redis's default user, masterauth and the like), written ***; the password hashes in
// ACL GETUSER's answer, written ***; and those in ACL LIST's lines, each character after its # written
// *, the line keeping its length. These are the replies run_command masks too (redisReplySecrets). And an
// error that answers a sign-in passed on with the kept login is cut where it repeats what was sent (a
// Redis before 6 answers HELLO with "unknown command", and its arguments).
//
// Each reply answers the oldest command sent and not yet answered, as the client's commands are read
// (redisPump.answers): pipelined commands are answered in turn, a push (RESP 3's >) and an attribute
// answer none, and a transaction's answers come in EXEC's, each its queued command's. After a command
// whose replies can no longer be told from what the server sends of itself (SUBSCRIBE and its like,
// MONITOR, CLIENT REPLY OFF or SKIP, REPLCONF, SYNC; or a line Beacon could not read as a command),
// every reply is read as any of those answers might be, and a setting's value, a password list and a
// hash are hidden wherever they stand. Replies are read as their bytes come, however they are cut, and
// a value passes on as it comes rather than whole: Beacon holds at most a setting's name.

// redisAsk is what a command's reply is read as.
type redisAsk uint8

const (
	askPlain     redisAsk = iota
	askConfigGet          // CONFIG GET: settings, each with its value
	askACLUser            // ACL GETUSER: a user's rules, its password hashes among them
	askACLList            // ACL LIST: each user's rules on a line, its password hashes among them
	askMulti
	askExec
	askDiscard
	askReset
	askSignIn   // AUTH, or a HELLO with it, passed on with the kept login
	askUntracks // its replies, and those after it, can no longer be told apart
)

// redisAskOf is what the reply of a command, its first arguments as kept, is read as.
func redisAskOf(args []redisArg) redisAsk {
	upper := func(i int) string {
		if i < len(args) {
			return strings.ToUpper(string(args[i].b))
		}
		return ""
	}
	switch upper(0) {
	case "CONFIG":
		if upper(1) == "GET" {
			return askConfigGet
		}
	case "ACL":
		switch upper(1) {
		case "GETUSER":
			return askACLUser
		case "LIST":
			return askACLList
		}
	case "MULTI":
		return askMulti
	case "EXEC":
		return askExec
	case "DISCARD":
		return askDiscard
	case "RESET":
		return askReset
	case "SUBSCRIBE", "PSUBSCRIBE", "SSUBSCRIBE", "UNSUBSCRIBE", "PUNSUBSCRIBE", "SUNSUBSCRIBE", // a reply for each channel
		"MONITOR", "SYNC", "PSYNC", // what the server sends of itself after it
		"REPLCONF": // ACK and GETACK: no reply at all
		return askUntracks
	case "CLIENT":
		if upper(1) == "REPLY" && (upper(2) == "OFF" || upper(2) == "SKIP") {
			return askUntracks
		}
	case "SCRIPT":
		if upper(1) == "DEBUG" && upper(2) != "NO" { // the debugger's own replies
			return askUntracks
		}
	}
	return askPlain
}

// redisMask is how a value is read: what of it is hidden.
type redisMask uint8

const (
	maskNone    redisMask = iota
	maskConfig            // settings and their values: a value of a setting that holds a password is hidden
	maskACLUser           // a user's rules: its passwords are hidden
	maskACLList           // users' lines: the hashes in each are hidden
	maskACLLine           // a user's line: the hashes in it are hidden
	maskSecret            // hidden whole: a string as ***, and every string within it
	maskSignIn            // the answer to a sign-in: an error that repeats the sign-in is cut
	maskAny               // any of these, read where each stands
)

// mask is how the reply of a command asked as a is read.
func (a redisAsk) mask() redisMask {
	switch a {
	case askConfigGet:
		return maskConfig
	case askACLUser:
		return maskACLUser
	case askACLList:
		return maskACLList
	case askSignIn:
		return maskSignIn
	}
	return maskNone
}

// maxRedisAsked is how many commands may wait for their replies (and be queued in a transaction) before
// replies are no longer told apart.
const maxRedisAsked = 1 << 20

// redisNameMax is the longest string kept as the name of the value after it: a setting's.
const redisNameMax = 32

// redisReplies relays a Redis server's replies to a client, reading each as the command it answers asks.
// The client's side (redisPump) adds each command it sends; the server's side reads them in turn.
type redisReplies struct {
	mu    sync.Mutex
	asked []redisAsk // the commands sent and not yet answered, oldest first
	lost  bool       // replies can no longer be told apart: each is read as maskAny
	// signed says a sign-in with the kept login was sent, whose password is password
	signed   bool
	password string

	// the server's side alone: whether a transaction is open, and how each command queued in it is
	// answered in EXEC's reply
	inTx bool
	tx   []redisMask

	rd *bufio.Reader
	w  *bufio.Writer
}

// ask adds a command sent, before its last bytes go to the server.
func (r *redisReplies) ask(a redisAsk) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.signed = r.signed || a == askSignIn
	if len(r.asked) == maxRedisAsked {
		r.lose()
	}
	if !r.lost {
		r.asked = append(r.asked, a)
	}
}

// signInError is a line that answers a sign-in with the kept login, or in m == maskAny may, without what
// it repeats of the sign-in: cut where a server lists the arguments it was given, or where the password
// begins. Among replies that cannot be told apart only the list is looked for: what the client wrote
// itself, cut as the password is, would tell it that it guessed right.
func (r *redisReplies) signInError(line string, m redisMask) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.signed || m != maskSignIn && m != maskAny {
		return line, false
	}
	i := strings.Index(line, "args beginning with")
	if m == maskSignIn && r.password != "" {
		if k := strings.Index(line, r.password[:min(4, len(r.password))]); k >= 0 && (i < 0 || k < i) {
			i = k
		}
	}
	if i < 0 {
		return line, false
	}
	return line[:i] + "***", true
}

// isLost reports whether replies can no longer be told apart.
func (r *redisReplies) isLost() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lost
}

// lose gives up telling replies apart; r.mu is held.
func (r *redisReplies) lose() {
	r.lost, r.asked, r.inTx, r.tx = true, nil, false, nil
}

// answer takes the command the reply whose first line is line answers: how the reply is read, and, for
// EXEC's, how each of its elements is.
func (r *redisReplies) answer(line string) (redisMask, []redisMask) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.lost && len(r.asked) == 0 { // a reply nothing asked for
		r.lose()
	}
	if r.lost {
		return maskAny, nil
	}
	a := r.asked[0]
	r.asked = r.asked[1:]
	switch {
	case a == askUntracks:
		r.lose()
		return maskAny, nil
	case a == askExec:
		inTx, each := r.inTx, make([]redisMask, len(r.tx)) // non-nil, however many were queued
		copy(each, r.tx)
		r.inTx, r.tx = false, nil
		if inTx {
			return maskNone, each
		}
	case a == askMulti:
		if line == "+OK" {
			r.inTx, r.tx = true, nil
		}
	case a == askDiscard && line == "+OK", a == askReset && line == "+RESET":
		r.inTx, r.tx = false, nil
	case r.inTx:
		if line == "+QUEUED" {
			if len(r.tx) == maxRedisAsked {
				r.lose()
				return maskAny, nil
			}
			r.tx = append(r.tx, a.mask())
		} else if a == askSignIn { // refused, rather than queued
			return maskSignIn, nil
		}
	default:
		return a.mask(), nil
	}
	return maskNone, nil
}

// frame is an aggregate being read: how many of its elements are still to come and the next one's
// place, how they are read (each: EXEC's, each element its own way), the one before when it was a short
// string (the name of the value after it), and whether it is an attribute, whose pairs come before the
// value they describe and are none of its parent's elements.
type frame struct {
	left, i int64
	mask    redisMask
	each    []redisMask
	name    string
	attr    bool
}

// child is how the frame's next element is read.
func (f *frame) child() redisMask {
	if f.each != nil {
		return f.each[f.i]
	}
	switch f.mask {
	case maskSecret:
		return maskSecret
	case maskACLList:
		return maskACLLine
	case maskConfig, maskACLUser, maskAny:
		if f.i%2 == 1 && secretName(f.mask, f.name) {
			return maskSecret
		}
		if f.mask == maskAny {
			return maskAny
		}
	}
	return maskNone
}

// named reports whether the frame's next element may be the name of the value after it.
func (f *frame) named() bool {
	return f.each == nil && f.i%2 == 0 && (f.mask == maskConfig || f.mask == maskACLUser || f.mask == maskAny)
}

// secretName reports whether name is that of a value hidden whole in a reply read as m: a setting that
// holds a password, or a user's passwords.
func secretName(m redisMask, name string) bool {
	config, acl := slices.Contains(redisSecretConfig, name), name == "passwords"
	switch m {
	case maskConfig:
		return config
	case maskACLUser:
		return acl
	}
	return config || acl
}

// relay relays the server's replies (from) to the client until either ends, handing tap what goes to
// the client before it goes; it returns the bytes written.
func (r *redisReplies) relay(tap *dbTap, from io.Reader, client io.Writer) int64 {
	out := &tappedWriter{w: client, tap: tap}
	r.w = bufio.NewWriterSize(out, 64<<10)
	r.rd = bufio.NewReaderSize(flushFirst{r: from, w: r.w}, redisLine)
	for {
		if err := r.reply(); err != nil {
			break
		}
	}
	_ = r.w.Flush()
	return out.n
}

// flushFirst reads r, writing on what w holds first: what has been read is passed on before Beacon
// waits for more.
type flushFirst struct {
	r io.Reader
	w *bufio.Writer
}

func (f flushFirst) Read(b []byte) (int, error) {
	if err := f.w.Flush(); err != nil {
		return 0, err
	}
	return f.r.Read(b)
}

// tappedWriter writes to w, handing tap each piece first (as copyTapped does), and counts what it wrote.
type tappedWriter struct {
	w   io.Writer
	tap *dbTap
	n   int64
}

func (t *tappedWriter) Write(b []byte) (int, error) {
	if t.tap != nil {
		t.tap.feed(true, b)
	}
	n, err := t.w.Write(b)
	t.n += int64(n)
	return n, err
}

// reply relays one reply, with what comes before it: attributes, and the empty lines a server sends
// before a snapshot after SYNC. A push is a reply of its own that answers no command.
func (r *redisReplies) reply() error {
	var stack []frame
	for {
		raw, err := r.line()
		if err != nil {
			return err
		}
		top := len(stack) == 0
		line := strings.TrimRight(string(raw), "\r\n")
		if line == "" {
			if !top {
				return fmt.Errorf("%w: an empty line within a reply", errRedisReply)
			}
			if _, err := r.w.Write(raw); err != nil { // SYNC's wait for its snapshot
				return err
			}
			continue
		}
		var m redisMask
		var each []redisMask
		switch {
		case !top:
			m = stack[len(stack)-1].child()
		case line[0] == '|' || line[0] == '>': // answers no command
			if r.isLost() {
				m = maskAny
			}
		default:
			m, each = r.answer(line)
		}
		name, done, err := r.value(raw, line, m, each, top, &stack)
		if err != nil {
			return err
		}
		if !done {
			continue
		}
		for { // the value is complete: so, perhaps, are the aggregates it ends
			if len(stack) == 0 {
				return nil
			}
			f := &stack[len(stack)-1]
			f.name, name = name, ""
			f.i++
			f.left--
			if f.left > 0 {
				break
			}
			stack = stack[:len(stack)-1]
			if f.attr { // what it describes is still to come
				break
			}
		}
	}
}

// errRedisReply is a server's reply that is not Redis's protocol.
var errRedisReply = errors.New("not a Redis reply")

// value relays a value whose first line (raw, line without its end) has been read, read as m: a string
// or a line whole, or an aggregate's first line, its frame pushed on stack (done false). Name is the
// value when it may name the one after it.
func (r *redisReplies) value(raw []byte, line string, m redisMask, each []redisMask, top bool, stack *[]frame) (name string, done bool, err error) {
	named := !top && (*stack)[len(*stack)-1].named()
	switch typ, rest := line[0], line[1:]; typ {
	case '*', '~', '%', '>', '|':
		n, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || n < -1 || n > 1<<32 {
			return "", false, fmt.Errorf("%w: an aggregate's length %.40q", errRedisReply, rest)
		}
		if _, err := r.w.Write(raw); err != nil {
			return "", false, err
		}
		if typ == '%' || typ == '|' {
			n *= 2
		}
		if n <= 0 {
			return "", typ != '|', nil // an empty attribute describes the value after it
		}
		if len(*stack) == resp.MaxDepth {
			return "", false, fmt.Errorf("%w: nested deeper than %d", errRedisReply, resp.MaxDepth)
		}
		if each != nil && int64(len(each)) != n { // EXEC answered other than as its commands were queued
			r.mu.Lock()
			r.lose()
			r.mu.Unlock()
			m, each = maskAny, nil
		}
		*stack = append(*stack, frame{left: n, mask: m, each: each, attr: typ == '|'})
		return "", false, nil
	case '$', '=', '!':
		if top && strings.HasPrefix(rest, "EOF:") { // a snapshot SYNC sends without saving it: it ends with the mark
			if _, err := r.w.Write(raw); err != nil {
				return "", false, err
			}
			return "", true, r.toMark([]byte(rest[4:]))
		}
		n, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || n < -1 {
			return "", false, fmt.Errorf("%w: a string's length %.40q", errRedisReply, rest)
		}
		if n == -1 {
			_, err := r.w.Write(raw)
			return "", true, err
		}
		return r.str(raw, typ, n, m, named, top)
	case '+', '-', ':', ',', '(', '#', '_':
		long := raw[len(raw)-1] != '\n' // a line longer than Beacon reads at once: its first part
		if typ == '-' || typ == '+' && m == maskSignIn {
			if cut, repeats := r.signInError(line, m); repeats {
				if _, err := r.w.WriteString(cut + "\r\n"); err != nil {
					return "", true, err
				}
				if long {
					return "", true, r.restOfLine(io.Discard)
				}
				return "", true, nil
			}
		}
		if typ == '+' && m == maskSecret && len(rest) > 0 {
			if _, err := r.w.WriteString("+***\r\n"); err != nil {
				return "", true, err
			}
			if long {
				return "", true, r.restOfLine(io.Discard)
			}
			return "", true, nil
		}
		if _, err := r.w.Write(raw); err != nil {
			return "", true, err
		}
		if long {
			return "", true, r.restOfLine(r.w)
		}
		if typ == '+' && named && len(rest) <= redisNameMax {
			name = strings.ToLower(rest)
		}
		return name, true, nil
	}
	return "", false, fmt.Errorf("%w: a reply of type %q", errRedisReply, line[0])
}

// str relays a string of n bytes, read as m, whose first line was raw (which a read of r.rd may
// overwrite: it is written first).
func (r *redisReplies) str(raw []byte, typ byte, n int64, m redisMask, named, top bool) (name string, done bool, err error) {
	if m == maskSecret && typ != '!' && n > 0 {
		if _, err := r.w.WriteString("$3\r\n***\r\n"); err != nil {
			return "", false, err
		}
		if _, err := r.rd.Discard(int(n)); err != nil {
			return "", false, cutShortErr(err)
		}
		return "", true, r.end(top, io.Discard)
	}
	if typ == '!' && (m == maskSignIn || m == maskAny) && n > 0 { // an error, as a line would have it
		b, err := r.rd.Peek(int(min(n, 4<<10)))
		if err != nil {
			return "", false, cutShortErr(err)
		}
		if cut, repeats := r.signInError("-"+string(b), m); repeats || n > 4<<10 && m == maskSignIn {
			if _, err := r.w.WriteString(strings.Map(oneLineRune, cut) + "\r\n"); err != nil {
				return "", false, err
			}
			if _, err := io.CopyN(io.Discard, r.rd, n); err != nil {
				return "", false, cutShortErr(err)
			}
			return "", true, r.end(top, io.Discard)
		}
		raw = fmt.Appendf(nil, "!%d\r\n", n) // the read may have overwritten it
	}
	if _, err := r.w.Write(raw); err != nil {
		return "", false, err
	}
	if named && n <= redisNameMax {
		b, err := r.rd.Peek(int(n))
		if err != nil {
			return "", false, cutShortErr(err)
		}
		name = strings.ToLower(string(b))
	}
	hashes := typ != '!' && (m == maskACLLine || m == maskAny && n >= 5 && r.startsWith("user "))
	if err := r.copyN(n, hashes); err != nil {
		return "", false, err
	}
	return name, true, r.end(top, r.w)
}

// oneLineRune is r, or a space for a line's end.
func oneLineRune(r rune) rune {
	if r == '\r' || r == '\n' {
		return ' '
	}
	return r
}

// startsWith reports whether what comes next starts with p.
func (r *redisReplies) startsWith(p string) bool {
	b, err := r.rd.Peek(len(p))
	return err == nil && string(b) == p
}

// copyN passes n bytes on as they come; hashes hides the hashes in a line of ACL LIST's.
func (r *redisReplies) copyN(n int64, hashes bool) error {
	h := aclHashes{start: true}
	for n > 0 {
		if r.rd.Buffered() == 0 {
			if _, err := r.rd.Peek(1); err != nil {
				return cutShortErr(err)
			}
		}
		b, _ := r.rd.Peek(int(min(int64(r.rd.Buffered()), n)))
		if hashes {
			b = bytes.Clone(b)
			h.hide(b)
		}
		if _, err := r.w.Write(b); err != nil {
			return err
		}
		_, _ = r.rd.Discard(len(b))
		n -= int64(len(b))
	}
	return nil
}

// end reads a string's line end, writing it to w. At the top, a string may have none: the snapshot after
// SYNC, which the commands the server replicates follow.
func (r *redisReplies) end(top bool, w io.Writer) error {
	b, err := r.rd.Peek(2)
	switch {
	case err == nil && string(b) == "\r\n":
		_, _ = r.rd.Discard(2)
		_, err = io.WriteString(w, "\r\n")
		return err
	case top:
		return nil
	case err != nil:
		return cutShortErr(err)
	}
	return fmt.Errorf("%w: a string without its line end", errRedisReply)
}

// line reads a reply's first line, with its end; one longer than the reader's buffer is its first part.
func (r *redisReplies) line() ([]byte, error) {
	line, err := r.rd.ReadSlice('\n')
	switch {
	case errors.Is(err, bufio.ErrBufferFull):
		if line[0] != '+' && line[0] != '-' {
			return nil, fmt.Errorf("%w: a line over %d bytes", errRedisReply, r.rd.Size())
		}
		return bytes.Clone(line), nil
	case err != nil:
		return nil, err
	}
	return line, nil
}

// restOfLine writes the rest of a long line to w.
func (r *redisReplies) restOfLine(w io.Writer) error {
	for {
		b, err := r.rd.ReadSlice('\n')
		if len(b) > 0 {
			if _, werr := w.Write(b); werr != nil {
				return werr
			}
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return err
		}
	}
}

// toMark passes on a snapshot up to and with its end mark.
func (r *redisReplies) toMark(mark []byte) error {
	if len(mark) == 0 {
		return fmt.Errorf("%w: a snapshot without its end mark", errRedisReply)
	}
	var tail []byte // the end of what has passed, one byte shorter than the mark
	for {
		if _, err := r.rd.Peek(1); err != nil {
			return cutShortErr(err)
		}
		b, _ := r.rd.Peek(r.rd.Buffered())
		seen := append(slices.Clone(tail), b...)
		i := bytes.Index(seen, mark)
		n := len(b)
		if i >= 0 { // the mark cannot lie in the tail alone, which is shorter
			n = i + len(mark) - len(tail)
		}
		if _, err := r.w.Write(b[:n]); err != nil {
			return err
		}
		_, _ = r.rd.Discard(n)
		if i >= 0 {
			return nil
		}
		tail = seen[max(0, len(seen)-len(mark)+1):]
	}
}

// cutShortErr is a reply that ended before what it said it held.
func cutShortErr(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// aclHashes hides the password hashes in a line of ACL LIST's (user NAME on #HASH ~* +@all), read in
// pieces: after the user's name, each character of a word that starts with # (a hash) or > (a
// password, which Redis does not answer) is written *.
type aclHashes struct {
	words  int  // the words begun
	start  bool // the next character begins a word
	hiding bool
}

func (h *aclHashes) hide(b []byte) {
	for i, c := range b {
		switch {
		case c == ' ':
			h.start, h.hiding = true, false
		case h.start:
			h.start = false
			h.words++
			h.hiding = h.words > 2 && (c == '#' || c == '>')
		case h.hiding:
			b[i] = '*'
		}
	}
}

// aclLineHidden is a line of ACL LIST's with its hashes hidden.
func aclLineHidden(s string) string {
	b := []byte(s)
	h := aclHashes{start: true}
	h.hide(b)
	return string(b)
}
