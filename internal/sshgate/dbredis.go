package sshgate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/resp"
	"github.com/openlinkos/beacon/internal/sqlwire"
	"github.com/openlinkos/beacon/internal/store"
)

// Redis through a forward (redis-cli -p 16379). Redis has no handshake: a client signs in, if it does,
// with a command (AUTH, or HELLO with AUTH) whenever it likes. So Beacon reads the client's commands
// itself as it relays them, rather than a copy: the first command's user names the account (AUTH ro
// anything; none, or a user that is no account, and Beacon takes the one account the caller may use),
// Beacon signs in with the login it keeps for it, and every AUTH and HELLO … AUTH the client sends is
// passed on with the kept login in place of what the client gave, so that the server answers it in its
// turn and the connection stays signed in as the account. Each command is recorded before its last
// bytes go on, so that its reply is told by the reader of the server's bytes, which reads each reply's
// type and size, and not its value. The server's replies pass to the client through redisReplies
// (dbredisreply.go), which hides the passwords and hashes CONFIG GET and ACL answer, and what a server's
// refusal of a sign-in repeats of it. What is not a command Beacon reads as Redis does ends the session: a
// HELLO with an AUTH in it that Beacon would not find where Redis does, or the other way round, is not
// passed on with the kept login.
//
// What a command's record keeps: its name and its arguments, quoted as redis-cli shows them, except the
// values a command writes (SET's value, HSET's, LPUSH's, MSET's, XADD's fields' values, PUBLISH's
// message, EVAL's arguments, …), each written as its size ([12 bytes]), since they are the data, as a
// statement's bound parameters are; and secrets (AUTH's and HELLO's password, CONFIG SET requirepass and
// masterauth, ACL SETUSER's passwords and hashes, MIGRATE's AUTH), written ***. An argument over 16 KiB
// is passed on as it comes and recorded by its size.

const (
	redisLine    = 64 << 10 // the longest line read: a length, an inline command
	redisKeep    = 16 << 10 // an argument kept for the record; a longer one is passed on as it comes
	redisMaxArgs = 1 << 24  // the most arguments a command has
	// What of one command is kept for its record, which keeps maxStatement bytes of it: its first
	// arguments, up to redisKeptBytes of them in all and redisKeptArgs of them; the rest pass on as they
	// come, counted.
	redisKeptBytes = 4 * maxStatement
	redisKeptArgs  = 4096
	// redisSignInArgs is the most arguments of an AUTH or HELLO, which is read whole before it goes on
	// (HELLO's are at most six).
	redisSignInArgs = 16
)

// forwardRedis serves a Redis client's connection to d.
func (g *Gate) forwardRedis(ctx context.Context, client *chanConn, who Actor, d store.Database) {
	in := bufio.NewReaderSize(client, redisLine)
	refuse := func(err error) { _, _ = io.WriteString(client, "-ERR beacon: "+oneLineText(err.Error())+"\r\n") }
	// redis-cli opens its connection and waits for a line typed: Beacon waits for the first command as
	// long as the client likes, and signs in, within the handshake's time, once it comes
	_ = client.SetDeadline(time.Time{})
	first, err := redisPeekUser(in)
	if err != nil {
		return
	}
	_ = client.SetDeadline(g.now().Add(dbHandshakeWait))
	account, _, err := g.dbAccount(who, d, first)
	if err != nil {
		refuse(err)
		return
	}
	g.forwardSignIn(ctx, client, who, d, account, d.Default, func(server sqlwire.Server, l sqlwire.Login) (*sqlwire.Conn, error) {
		sctx, cancel := context.WithTimeout(ctx, dbHandshakeWait)
		defer cancel()
		return sqlwire.Connect(sctx, server, l, d.Default, nil)
	}, refuse, nil, func(l sqlwire.Login, _ *sqlwire.Conn) dbProtocol {
		return newPullProtocol(l.User, d.Default, nil, readRedisReplies)
	}, func(l sqlwire.Login) dbRelay {
		replies := &redisReplies{password: l.Password}
		p := &redisPump{in: in, login: l, replies: replies}
		return dbRelay{pump: p.run, answers: replies.relay}
	})
}

// oneLineText is text on one line, as a reply's line must be.
func oneLineText(s string) string { return strings.Join(strings.Fields(s), " ") }

// redisPeekUser reads, without consuming it, the user the client's first command names: AUTH user …, or
// HELLO … AUTH user …; "" when it names none. It waits for the first command's bytes as they come, until
// it can tell, reading no further than the reader's buffer holds.
func redisPeekUser(in *bufio.Reader) (string, error) {
	for n := 1; ; {
		if _, err := in.Peek(n); err != nil {
			return "", err
		}
		b, _ := in.Peek(in.Buffered()) // all that has come
		if user, told := redisFirstUser(b); told {
			return user, nil
		}
		if len(b) >= in.Size() {
			return "", nil // a first command over the buffer names no user Beacon reads
		}
		n = len(b) + 1 // wait for a byte more
	}
}

// redisFirstUser reads the user a command's first bytes name; told is false while more of the command
// is needed to tell.
func redisFirstUser(b []byte) (user string, told bool) {
	if b[0] != '*' { // inline: AUTH user password, one line
		line, _, complete := strings.Cut(string(b), "\n")
		if !complete {
			return "", false
		}
		args, err := resp.Split(line)
		if err != nil || len(args) < 3 || !strings.EqualFold(args[0], "AUTH") {
			return "", true
		}
		return args[1], true
	}
	head, rest, complete := strings.Cut(string(b), "\r\n")
	if !complete {
		return "", false
	}
	count, err := strconv.Atoi(head[1:])
	if err != nil || count < 1 {
		return "", true
	}
	var args []string
	for len(args) < min(count, 8) {
		line, after, complete := strings.Cut(rest, "\r\n")
		if !complete {
			return "", false
		}
		n, err := strconv.Atoi(strings.TrimPrefix(line, "$"))
		if err != nil || !strings.HasPrefix(line, "$") || n < 0 {
			return "", true // not Redis's protocol: the relay says so
		}
		if n+2 > len(after) {
			return "", false
		}
		args = append(args, after[:n])
		rest = after[n+2:]
		if len(args) == 1 && !strings.EqualFold(args[0], "AUTH") && !strings.EqualFold(args[0], "HELLO") {
			return "", true // another command names no user
		}
	}
	switch {
	case strings.EqualFold(args[0], "AUTH") && len(args) >= 3:
		return args[1], true
	case strings.EqualFold(args[0], "HELLO"):
		for i := 1; i+1 < len(args); i++ {
			if strings.EqualFold(args[i], "AUTH") {
				return args[i+1], true
			}
		}
	}
	return "", true
}

// redisArg is an argument of a command: kept (b), or passed on as it came (big), and its size.
type redisArg struct {
	b    []byte
	size int
	big  bool
}

// redisPump relays a client's commands to the server, reading each: the client's side of the relay.
type redisPump struct {
	in      *bufio.Reader
	out     *bufio.Writer
	tap     *dbTap
	login   sqlwire.Login // what AUTH and HELLO … AUTH are passed on with
	replies *redisReplies // told of each command before its last bytes go on (nil: none)
}

// errRedisCommand is what a client sends that is not a command Beacon can read as the server does.
var errRedisCommand = errors.New("not a Redis command Beacon reads")

// errUnsent is a command not passed on, since it could not be recorded.
var errUnsent = errors.New("not recorded, and not passed on")

// run relays the client's commands until the client ends, or what it sends is not Redis's protocol, which
// ends the session. It returns the bytes it read. The kept login is forgotten as it ends.
func (p *redisPump) run(tap *dbTap, server io.Writer) int64 {
	cr := &countingReader{r: p.in}
	p.in = bufio.NewReaderSize(cr, redisLine)
	p.out, p.tap = bufio.NewWriterSize(server, 64<<10), tap
	defer func() { p.login = sqlwire.Login{} }()
	for {
		if p.in.Buffered() == 0 {
			if p.out.Flush() != nil {
				break
			}
		}
		if err := p.one(); err != nil {
			switch { // what is held of the command goes no further
			case errors.Is(err, errRedisCommand):
				p.tap.stop(store.UnrecordedUnknown)
			case errors.Is(err, errTooLarge):
				p.tap.stop(store.UnrecordedTooLarge)
			}
			break
		}
	}
	return cr.n
}

// countingReader counts what is read through it.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.n += int64(n)
	return n, err
}

// line reads a line, without its end.
func (p *redisPump) line() ([]byte, error) {
	line, err := p.in.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return nil, fmt.Errorf("%w: a line over %d bytes", errTooLarge, redisLine)
	}
	if err != nil {
		return nil, err
	}
	return []byte(strings.TrimRight(string(line), "\r\n")), nil
}

// one relays one command.
func (p *redisPump) one() error {
	line, err := p.line()
	if err != nil {
		return err
	}
	if len(line) == 0 {
		return nil // an empty line: Redis passes over it
	}
	if line[0] != '*' { // an inline command, sent on as an array
		words, err := resp.Split(string(line))
		if err == nil && len(words) == 0 {
			return nil // spaces alone: Redis passes over them too
		}
		if err != nil {
			if bytes.IndexByte(line, 0) >= 0 { // where Redis takes the line to end
				return fmt.Errorf("%w: an inline command with a NUL", errRedisCommand)
			}
			// the server's to refuse; how it reads the line, and so what it answers, Beacon cannot tell
			if !p.tap.sent(dbStatement{text: recordText(unreadable(string(line)))}, false) {
				return errUnsent
			}
			p.replies.ask(askUntracks)
			_, err = p.out.Write(append(line, '\r', '\n'))
			return err
		}
		args := make([]redisArg, len(words))
		for i, w := range words {
			args[i] = redisArg{b: []byte(w), size: len(w)}
		}
		return p.whole(args)
	}
	n, err := strconv.Atoi(string(line[1:]))
	if err != nil || n > redisMaxArgs {
		return fmt.Errorf("%w: %.40q", errRedisCommand, line)
	}
	if n <= 0 {
		_, err := p.out.Write(append(line, '\r', '\n'))
		return err
	}
	first, err := p.bulk()
	if err != nil {
		return err
	}
	if first.big {
		return fmt.Errorf("%w: a command's name over 16 KiB", errRedisCommand)
	}
	if name := strings.ToUpper(string(first.b)); name == "AUTH" || name == "HELLO" {
		if n-1 > redisSignInArgs {
			return fmt.Errorf("%w: %s with %d arguments", errRedisCommand, name, n-1)
		}
		args := []redisArg{first}
		for range n - 1 {
			a, err := p.bulk()
			if err != nil {
				return err
			}
			if a.big {
				return fmt.Errorf("%w: an argument of AUTH or HELLO over 16 KiB", errRedisCommand)
			}
			args = append(args, a)
		}
		return p.whole(args)
	}
	// the command goes on as it comes, its last line end held back until it is recorded: the server
	// cannot answer before it has it. What its record keeps of it is kept; the rest is counted
	args := []redisArg{first}
	kept := first.size
	if _, err := fmt.Fprintf(p.out, "*%d\r\n$%d\r\n", n, first.size); err != nil {
		return err
	}
	if _, err := p.out.Write(first.b); err != nil {
		return err
	}
	for i := 1; i < n; i++ {
		if _, err := p.out.WriteString("\r\n"); err != nil {
			return err
		}
		a, err := p.pass(len(args) < redisKeptArgs && kept < redisKeptBytes)
		if err != nil {
			return err
		}
		if len(args) < redisKeptArgs {
			args = append(args, a)
		}
		kept += len(a.b)
	}
	text, untracked := redisRecord(args, n)
	if !p.tap.sent(dbStatement{text: text}, untracked) {
		return errUnsent
	}
	p.replies.ask(redisAskOf(args))
	_, err = p.out.WriteString("\r\n")
	return err
}

// whole relays a command read whole (inline, AUTH, HELLO): recorded as the client sent it, passed on
// with the kept login in place of what the client gave AUTH.
func (p *redisPump) whole(args []redisArg) error {
	words := make([]string, len(args))
	for i, a := range args {
		words[i] = string(a.b)
	}
	sent, signsIn, err := redisSignInAs(words, p.login)
	if err != nil {
		return err
	}
	text, untracked := redisRecord(args, len(args))
	if !p.tap.sent(dbStatement{text: text}, untracked) {
		return errUnsent
	}
	ask := redisAskOf(args)
	if signsIn {
		ask = askSignIn
	}
	p.replies.ask(ask)
	_, err = p.out.Write(resp.AppendCommand(nil, sent...))
	return err
}

// redisSignInAs is a command with AUTH's user and password, and HELLO's AUTH's, the kept login's, and
// whether that is in it. A HELLO that says AUTH anywhere is taken only as Redis's own documentation has it
// (HELLO protover [AUTH user password] [SETNAME name]): in any other, Redis might find the AUTH elsewhere,
// and answer with the word where Beacon put the password.
func redisSignInAs(args []string, l sqlwire.Login) (sent []string, signsIn bool, err error) {
	switch strings.ToUpper(args[0]) {
	case "AUTH":
		return sqlwire.RedisAuth(l), true, nil
	case "HELLO":
		says := slices.ContainsFunc(args[1:], func(a string) bool {
			a, _, _ = strings.Cut(a, "\x00") // as Redis compares its options, up to a NUL
			return strings.EqualFold(a, "AUTH")
		})
		if !says {
			return args, false, nil
		}
		odd := fmt.Errorf("%w: a HELLO with AUTH in other than its place", errRedisCommand)
		if _, err := strconv.ParseUint(args[1], 10, 31); err != nil {
			return nil, false, odd
		}
		sent = append(sent, args[:2]...)
		named := false
		for i := 2; i < len(args); {
			switch {
			case strings.EqualFold(args[i], "AUTH") && i+2 < len(args) && !signsIn:
				user := l.User
				if user == "" {
					user = "default" // the password alone (requirepass) is the user default's
				}
				sent, signsIn = append(sent, args[i], user, l.Password), true
				i += 3
			case strings.EqualFold(args[i], "SETNAME") && i+1 < len(args) && !named:
				sent, named = append(sent, args[i], args[i+1]), true
				i += 2
			default:
				return nil, false, odd
			}
		}
		return sent, true, nil
	}
	return args, false, nil
}

// bulk reads an argument: kept when it is at most redisKeep bytes, else passed over (big).
func (p *redisPump) bulk() (redisArg, error) {
	n, err := p.length()
	if err != nil {
		return redisArg{}, err
	}
	if n > redisKeep {
		if _, err := io.CopyN(io.Discard, p.in, int64(n)+2); err != nil {
			return redisArg{}, err
		}
		return redisArg{size: n, big: true}, nil
	}
	b := make([]byte, n+2)
	if _, err := io.ReadFull(p.in, b); err != nil {
		return redisArg{}, err
	}
	return redisArg{b: b[:n], size: n}, nil
}

// length reads an argument's length line.
func (p *redisPump) length() (int, error) {
	line, err := p.line()
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimPrefix(string(line), "$"))
	if err != nil || len(line) == 0 || line[0] != '$' || n < 0 {
		return 0, fmt.Errorf("%w: %.40q", errRedisCommand, line)
	}
	return n, nil
}

// pass relays an argument without its line end: kept when keep says so and it is at most redisKeep
// bytes, else passed on as it comes.
func (p *redisPump) pass(keep bool) (redisArg, error) {
	n, err := p.length()
	if err != nil {
		return redisArg{}, err
	}
	if _, err := fmt.Fprintf(p.out, "$%d\r\n", n); err != nil {
		return redisArg{}, err
	}
	a := redisArg{size: n}
	if keep && n <= redisKeep {
		a.b = make([]byte, n)
		if _, err := io.ReadFull(p.in, a.b); err != nil {
			return redisArg{}, err
		}
		if _, err := p.out.Write(a.b); err != nil {
			return redisArg{}, err
		}
	} else {
		a.big = true
		if _, err := io.CopyN(p.out, p.in, int64(n)); err != nil {
			return redisArg{}, err
		}
	}
	var end [2]byte
	if _, err := io.ReadFull(p.in, end[:]); err != nil {
		return redisArg{}, err
	}
	if end != [2]byte{'\r', '\n'} {
		return redisArg{}, fmt.Errorf("%w: an argument without its line end", errRedisCommand)
	}
	return a, nil
}

// ---- the record

// redisSecretConfig are the settings CONFIG SET sets secrets with.
var redisSecretConfig = []string{"requirepass", "masterauth", "masteruser", "tls-key-file-pass", "tls-client-key-file-pass"}

// redisReplySecrets is the reply, as JSON, of the command line, with what holds passwords hidden, as a
// forward hides it (dbredisreply.go): when the line is CONFIG GET, the values of the settings that hold
// them as *** (requirepass is the password Beacon keeps for an account that is Redis's default user);
// ACL GETUSER's password hashes as ***; and the hashes in ACL LIST's lines, each character after the #
// as *. No answer or record holds a password. Any other reply is as it is.
func redisReplySecrets(line string, reply json.RawMessage) json.RawMessage {
	words, err := resp.Split(line)
	if err != nil {
		return reply
	}
	args := make([]redisArg, len(words))
	for i, w := range words {
		args[i] = redisArg{b: []byte(w)}
	}
	mask := redisAskOf(args).mask()
	if mask == maskNone {
		return reply
	}
	d := json.NewDecoder(bytes.NewReader(reply))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return reply
	}
	hidden := func(name string, value any) any {
		if !secretName(mask, strings.ToLower(name)) {
			return value
		}
		switch t := value.(type) {
		case string:
			if t != "" {
				return "***"
			}
		case []any: // a user's passwords
			for i := range t {
				t[i] = "***"
			}
		}
		return value
	}
	switch t := v.(type) {
	case []any:
		for i := range t {
			switch s, _ := t[i].(string); {
			case mask == maskACLList:
				if s != "" {
					t[i] = aclLineHidden(s)
				}
			case i%2 == 1: // RESP2's: each name, then its value
				name, _ := t[i-1].(string)
				t[i] = hidden(name, t[i])
			}
		}
	case map[string]any: // RESP3's map
		for k, value := range t {
			t[k] = hidden(k, value)
		}
	default:
		return reply
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if e.Encode(v) != nil {
		return reply
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// redisSentinelSecrets are the options Sentinel's SET and CONFIG SET set secrets with.
var redisSentinelSecrets = []string{"auth-pass", "sentinel-pass"}

// redisFlags are the options of ZADD, GEOADD and XADD that come before what they add.
var redisFlags = []string{"NX", "XX", "GT", "LT", "CH", "INCR", "NOMKSTREAM"}

// redisRecord is a command of total arguments, its name among them, as its record keeps it (redis-cli's
// quoting, the values it writes as their sizes, secrets as ***; args are its first, those kept), and
// whether it untracks its answers: SUBSCRIBE and its like, MONITOR, CLIENT REPLY OFF or SKIP, REPLCONF
// and the others after which replies can no longer be told apart (redisAskOf).
func redisRecord(args []redisArg, total int) (string, bool) {
	upper := func(i int) string {
		if i < len(args) {
			return strings.ToUpper(string(args[i].b))
		}
		return ""
	}
	name := upper(0)
	hide := map[int]string{} // the arguments recorded otherwise: *** for a secret, its size for a value
	secret := func(i int) {
		if i < len(args) {
			hide[i] = "***"
		}
	}
	values := func(from, step int) {
		for i := from; i < len(args); i += max(step, 1) {
			hide[i] = ""
			if step == 0 {
				break
			}
		}
	}
	switch name {
	case "AUTH":
		secret(len(args) - 1)
		if len(args) > 3 {
			for i := 1; i < len(args); i++ {
				secret(i)
			}
		}
	case "HELLO":
		for i := 1; i < len(args); i++ {
			if upper(i) == "AUTH" {
				secret(i + 2)
			}
		}
	case "CONFIG":
		if upper(1) == "SET" {
			for i := 2; i+1 < len(args); i += 2 {
				if slices.Contains(redisSecretConfig, strings.ToLower(string(args[i].b))) {
					secret(i + 1)
				}
			}
		}
	case "ACL":
		if upper(1) == "SETUSER" {
			for i := 3; i < len(args); i++ {
				if r := string(args[i].b); r != "" && strings.ContainsRune("<>#!", rune(r[0])) {
					hide[i] = r[:1] + "***"
				}
			}
		}
	case "MIGRATE":
		for i := 1; i < len(args); i++ {
			switch upper(i) {
			case "AUTH":
				secret(i + 1)
			case "AUTH2":
				secret(i + 2)
			}
		}
	case "SENTINEL": // SENTINEL SET master auth-pass x …; SENTINEL CONFIG SET sentinel-pass x …
		if upper(1) != "SET" && (upper(1) != "CONFIG" || upper(2) != "SET") {
			break
		}
		for i := 3; i+1 < len(args); i += 2 {
			if slices.Contains(redisSentinelSecrets, strings.ToLower(string(args[i].b))) {
				secret(i + 1)
			}
		}
	case "SET", "SETNX", "GETSET", "APPEND", "PUBLISH", "SPUBLISH":
		values(2, 0)
	case "SETEX", "PSETEX", "SETRANGE", "HSETNX", "LSET", "LREM", "RESTORE", "JSON.SET":
		values(3, 0)
	case "MSET", "MSETNX":
		values(2, 2)
	case "HSET", "HMSET":
		values(3, 2)
	case "LPUSH", "RPUSH", "LPUSHX", "RPUSHX", "SADD", "SREM", "PFADD":
		values(2, 1)
	case "LINSERT":
		values(3, 1)
	case "ZADD", "GEOADD":
		i := 2
		for i < len(args) && slices.Contains(redisFlags, upper(i)) {
			i++
		}
		if name == "ZADD" {
			values(i+1, 2) // score member …: the members
		} else {
			values(i+2, 3) // longitude latitude member …: the members
		}
	case "XADD":
		i := 2
		for i < len(args) {
			switch upper(i) {
			case "NOMKSTREAM":
				i++
				continue
			case "MAXLEN", "MINID":
				i += 2
				if v := upper(i - 1); v == "=" || v == "~" {
					i++
				}
				continue
			case "LIMIT":
				i += 2
				continue
			}
			break
		}
		values(i+2, 2) // the id, then field value …: the values
	case "EVAL", "EVALSHA", "EVAL_RO", "EVALSHA_RO", "FCALL", "FCALL_RO":
		if keys, err := strconv.Atoi(string(argBytes(args, 2))); err == nil && keys >= 0 {
			values(3+keys, 1)
		}
	}
	var b strings.Builder
	b.WriteString(name)
	cut := total > len(args)
	for i, a := range args[1:] {
		b.WriteByte(' ')
		h, hidden := hide[i+1]
		switch {
		case hidden && h != "":
			b.WriteString(h)
		case hidden || a.big:
			fmt.Fprintf(&b, "[%d bytes]", a.size)
		default:
			b.WriteString(resp.Quote(string(a.b)))
		}
		if b.Len() > maxStatement {
			cut = true
			break
		}
	}
	if cut {
		fmt.Fprintf(&b, " … [beacon: %d arguments in all]", max(total, len(args))-1)
	}
	return b.String(), redisAskOf(args) == askUntracks
}

// argBytes is argument i's bytes, or nil.
func argBytes(args []redisArg, i int) []byte {
	if i < len(args) {
		return args[i].b
	}
	return nil
}

// ---- the server's replies

// readRedisReplies reads the server's replies, each its command's answer: its type and size, or the
// error's message. A push (RESP 3's >) is the server's own, and answers nothing.
func readRedisReplies(p *pullProtocol, in io.Reader) error {
	rd := bufio.NewReaderSize(in, redisLine)
	for {
		if _, err := rd.Peek(1); err != nil {
			return err
		}
		r, err := resp.Skim(rd)
		if err != nil {
			return err
		}
		switch r.Type {
		case '>':
			continue
		case '-', '!':
			p.r.failed(oneLineText(r.Text))
		default:
			p.r.replied(sqlwire.ReplyType(r))
			if r.Type == '*' || r.Type == '~' || r.Type == '%' {
				p.r.completed(r.Count)
			}
		}
		p.r.ended()
	}
}
