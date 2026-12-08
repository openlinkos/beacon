package wiretest

import (
	"bufio"
	"cmp"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Redis is a fake Redis server wanting user (an ACL user; "" for the password alone, requirepass's, as a
// Redis before 6 wants it: AUTH with a user name too is the wrong number of arguments) and password,
// over TLS from the start when cfg is given. It speaks RESP 2, and RESP 3 after HELLO 3, and knows AUTH,
// HELLO, PING, SELECT, SET, GET, DEL, INCR, RPUSH, LRANGE, HSET, HGETALL, KEYS, INFO, CONFIG SET and GET
// (requirepass is the password, as for a Redis whose default user it is), ACL SETUSER, GETUSER and LIST
// (the password's SHA-256 among the user's rules), SUBSCRIBE (one message after it), DEBUG SLEEP and
// QUIT; a user called reader may not run INFO, as an ACL user with +@read and +@connection alone may
// not. Saw notes each AUTH's user ("auth USER", "auth" for the password alone) and each other command's
// words, after the sign-in.
func Redis(t *testing.T, user, password string, cfg *tls.Config) *Server {
	t.Helper()
	db := &redisData{data: map[string]string{}, lists: map[string][]string{}, hashes: map[string]map[string]string{}}
	return serve(t, cfg, true, func(s *Server, c net.Conn) { redisConn(s, c, user, password, db) })
}

// redisData is what a fake Redis holds, shared by its connections.
type redisData struct {
	mu     sync.Mutex
	data   map[string]string
	lists  map[string][]string
	hashes map[string]map[string]string
}

func redisConn(s *Server, c net.Conn, user, password string, db *redisData) {
	rd := bufio.NewReader(c)
	w := bufio.NewWriter(c)
	put := func(s string) { _, _ = w.WriteString(s) }
	authed := password == ""
	resp3 := false
	data, lists, hashes := db.data, db.lists, db.hashes
	bulk := func(v string) { fmt.Fprintf(w, "$%d\r\n%s\r\n", len(v), v) }
	array := func(n int) { fmt.Fprintf(w, "*%d\r\n", n) }
	null := func() {
		if resp3 {
			put("_\r\n")
		} else {
			put("$-1\r\n")
		}
	}
	check := func(u, p string) bool {
		if u == "" || u == "default" && user == "" {
			return user == "" && p == password
		}
		return u == user && p == password
	}
	for {
		args, err := redisRead(rd)
		if errors.Is(err, errUnbalanced) { // as Redis answers an inline command whose quotes do not close, and hangs up
			put("-ERR Protocol error: unbalanced quotes in request\r\n")
			_ = w.Flush()
			return
		}
		if err != nil {
			return
		}
		if len(args) == 0 {
			continue
		}
		name := strings.ToUpper(args[0])
		switch {
		case name == "AUTH" && user == "" && len(args) != 2:
			put("-ERR wrong number of arguments for 'auth' command\r\n")
		case name == "INFO" && user == "reader" && authed:
			put("-NOPERM User reader has no permissions to run the 'info' command\r\n")
		case name == "AUTH":
			u, p := "", ""
			switch len(args) {
			case 2:
				p = args[1]
			case 3:
				u, p = args[1], args[2]
			}
			s.note(strings.TrimSpace("auth " + u))
			if check(u, p) {
				authed = true
				put("+OK\r\n")
			} else {
				put("-WRONGPASS invalid username-password pair or user is disabled.\r\n")
			}
		case name == "HELLO":
			ok := true
			for i := 1; i < len(args); i++ {
				if strings.EqualFold(args[i], "AUTH") && i+2 < len(args) {
					s.note("hello auth " + args[i+1])
					ok = check(args[i+1], args[i+2])
					i += 2
				}
			}
			if !ok {
				put("-WRONGPASS invalid username-password pair or user is disabled.\r\n")
				break
			}
			if !authed && password != "" && ok && len(args) < 3 {
				put("-NOAUTH HELLO must be called with the client already authenticated\r\n")
				break
			}
			authed = true
			if len(args) > 1 {
				resp3 = args[1] == "3"
			}
			if resp3 {
				put("%3\r\n")
			} else {
				array(6)
			}
			bulk("server")
			bulk("redis")
			bulk("version")
			bulk("7.2.4")
			bulk("proto")
			fmt.Fprintf(w, ":%d\r\n", map[bool]int{true: 3, false: 2}[resp3])
		case !authed:
			put("-NOAUTH Authentication required.\r\n")
		default:
			s.note(strings.Join(args, " "))
			db.mu.Lock()
			switch name {
			case "PING":
				put("+PONG\r\n")
			case "QUIT":
				db.mu.Unlock()
				put("+OK\r\n")
				_ = w.Flush()
				return
			case "SELECT":
				if n, err := strconv.Atoi(args[1]); err == nil && n < 16 {
					put("+OK\r\n")
				} else {
					put("-ERR DB index is out of range\r\n")
				}
			case "SET":
				data[args[1]] = args[2]
				put("+OK\r\n")
			case "GET":
				if v, ok := data[args[1]]; ok {
					bulk(v)
				} else {
					null()
				}
			case "DEL":
				n := 0
				for _, k := range args[1:] {
					if _, ok := data[k]; ok {
						delete(data, k)
						n++
					}
				}
				fmt.Fprintf(w, ":%d\r\n", n)
			case "INCR":
				n, _ := strconv.Atoi(data[args[1]])
				data[args[1]] = strconv.Itoa(n + 1)
				fmt.Fprintf(w, ":%d\r\n", n+1)
			case "RPUSH":
				lists[args[1]] = append(lists[args[1]], args[2:]...)
				fmt.Fprintf(w, ":%d\r\n", len(lists[args[1]]))
			case "LRANGE":
				l := lists[args[1]]
				array(len(l))
				for _, v := range l {
					bulk(v)
				}
			case "HSET":
				if hashes[args[1]] == nil {
					hashes[args[1]] = map[string]string{}
				}
				for i := 2; i+1 < len(args); i += 2 {
					hashes[args[1]][args[i]] = args[i+1]
				}
				fmt.Fprintf(w, ":%d\r\n", (len(args)-2)/2)
			case "HGETALL":
				h := hashes[args[1]]
				keys := make([]string, 0, len(h))
				for k := range h {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				if resp3 {
					fmt.Fprintf(w, "%%%d\r\n", len(h))
				} else {
					array(2 * len(h))
				}
				for _, k := range keys {
					bulk(k)
					bulk(h[k])
				}
			case "KEYS":
				keys := make([]string, 0, len(data))
				for k := range data {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				array(len(keys))
				for _, k := range keys {
					bulk(k)
				}
			case "INFO":
				bulk("# Server\r\nredis_version:7.2.4\r\nredis_mode:standalone\r\n")
			case "CONFIG", "ACL":
				sub := ""
				if len(args) > 1 {
					sub = strings.ToUpper(args[1])
				}
				hash := fmt.Sprintf("%x", sha256.Sum256([]byte(password)))
				switch {
				case name == "CONFIG" && sub == "GET": // as Redis answers CONFIG GET *: requirepass is the password
					if resp3 {
						put("%2\r\n")
					} else {
						array(4)
					}
					bulk("requirepass")
					bulk(password)
					bulk("maxmemory")
					bulk("0")
				case name == "ACL" && sub == "GETUSER": // the user's password hashes, as Redis answers them
					if resp3 {
						put("%3\r\n")
					} else {
						array(6)
					}
					bulk("flags")
					array(1)
					bulk("on")
					bulk("passwords")
					array(1)
					bulk(hash)
					bulk("commands")
					bulk("+@all")
				case name == "ACL" && sub == "LIST":
					array(1)
					bulk("user " + cmp.Or(user, "default") + " on #" + hash + " ~* &* +@all")
				default:
					put("+OK\r\n")
				}
			case "SUBSCRIBE":
				array(3)
				bulk("subscribe")
				bulk(args[1])
				put(":1\r\n")
				array(3)
				bulk("message")
				bulk(args[1])
				bulk("hello")
			case "DEBUG":
				db.mu.Unlock()
				if n, err := strconv.Atoi(args[len(args)-1]); err == nil {
					time.Sleep(time.Duration(n) * time.Second)
				}
				db.mu.Lock()
				put("+OK\r\n")
			default:
				fmt.Fprintf(w, "-ERR unknown command '%s', with args beginning with: \r\n", args[0])
			}
			db.mu.Unlock()
		}
		if rd.Buffered() == 0 {
			if w.Flush() != nil {
				return
			}
		}
	}
}

// redisRead reads a command: an array of bulk strings, or a line of words.
// errUnbalanced is an inline command whose double quotes do not close.
var errUnbalanced = errors.New("unbalanced quotes")

func redisRead(rd *bufio.Reader) ([]string, error) {
	line, err := rd.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		if strings.Count(line, `"`)%2 == 1 {
			return nil, errUnbalanced
		}
		return strings.Fields(line), nil
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, n)
	for range n {
		h, err := rd.ReadString('\n')
		if err != nil {
			return nil, err
		}
		k, err := strconv.Atoi(strings.TrimRight(h[1:], "\r\n"))
		if err != nil {
			return nil, err
		}
		b := make([]byte, k+2)
		if _, err := io.ReadFull(rd, b); err != nil {
			return nil, err
		}
		args = append(args, string(b[:k]))
	}
	return args, nil
}
