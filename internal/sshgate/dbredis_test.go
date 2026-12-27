package sshgate

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/openlinkos/beacon/internal/resp"
	"github.com/openlinkos/beacon/internal/sqlwire/wiretest"
	"github.com/openlinkos/beacon/internal/store"
)

// The passwords Redis's and MongoDB's commands carry are not in their records: Sentinel's, and those a
// connection signs in with after Beacon has (PLAIN's, as it is; MONGODB-CR's key).
func TestCommandRecordSecrets(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"SENTINEL SET mymaster auth-pass n3w-Pa55 quorum 2":   "SENTINEL SET mymaster auth-pass *** quorum 2",
		"SENTINEL CONFIG SET sentinel-pass n3w-Pa55":          "SENTINEL CONFIG SET sentinel-pass ***",
		"SENTINEL GET-MASTER-ADDR-BY-NAME auth-pass":          "SENTINEL GET-MASTER-ADDR-BY-NAME auth-pass",
		"CONFIG SET requirepass n3w-Pa55 maxmemory 100mb":     "CONFIG SET requirepass *** maxmemory 100mb",
		"ACL SETUSER app on >n3w-Pa55 ~* +@all":               "ACL SETUSER app on >*** ~* +@all",
		"MIGRATE host 6379 key 0 5000 AUTH2 app n3w-Pa55":     "MIGRATE host 6379 key 0 5000 AUTH2 app ***",
		`HELLO 3 AUTH app n3w-Pa55 SETNAME "my client"`:       `HELLO 3 AUTH app *** SETNAME "my client"`,
		"AUTH app n3w-Pa55":                                   "AUTH app ***",
		"GET auth-pass":                                       "GET auth-pass",
		"SENTINEL SET mymaster auth-pass":                     "SENTINEL SET mymaster auth-pass",
		"SENTINEL CONFIG SET sentinel-user app sentinel-pass": "SENTINEL CONFIG SET sentinel-user app sentinel-pass",
	} {
		if got := redisRecordLine(in); got != want {
			t.Errorf("%s:\n got %s\nwant %s", in, got, want)
		}
	}
	for in, want := range map[string]string{
		`{"saslStart": 1, "mechanism": "PLAIN", "payload": {"$binary": {"base64": "AGFwcABuM3ctUGE1NQ==", "subType": "00"}}}`: `saslStart {"mechanism":"PLAIN","payload":"***"}`,
		`{"saslContinue": 1, "conversationId": 1, "payload": {"$binary": {"base64": "Yz1iaXdz", "subType": "00"}}}`:           `saslContinue {"conversationId":1,"payload":"***"}`,
		`{"authenticate": 1, "user": "app", "nonce": "abc", "key": "0123456789abcdef"}`:                                       `authenticate {"user":"app","nonce":"abc","key":"***"}`,
		`{"find": "events", "filter": {"payload": "kept"}}`:                                                                   `find events {"payload":"kept"}`,
	} {
		if got := mongoRecordJSON(in); got != want {
			t.Errorf("%s:\n got %s\nwant %s", in, got, want)
		}
	}
}

// A client's command costs Beacon what its record keeps of it, however many arguments it has: an AUTH
// or HELLO with more than any has is refused at once, rather than read whole, and a command's arguments
// past what the record keeps pass on as they come, counted.
func TestRedisPumpBounds(t *testing.T) { // not beside others: it reads what memory the whole process has taken
	off := &dbTap{}
	off.off.Store(true)

	r, w := io.Pipe()
	defer func() { _ = w.Close() }()
	go func() { _, _ = io.WriteString(w, "*1000000\r\n$4\r\nAUTH\r\n") }() // and nothing more
	p := &redisPump{in: bufio.NewReaderSize(r, redisLine), out: bufio.NewWriter(io.Discard), tap: off}
	done := make(chan error, 1)
	go func() { done <- p.one() }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("an AUTH of a million arguments was taken")
		}
	case <-time.After(testWait):
		t.Fatal("an AUTH of a million arguments was read whole")
	}

	const args, size = 2048, 8 << 10 // 16 MiB of arguments
	value := strings.Repeat("v", size)
	var cmd strings.Builder
	fmt.Fprintf(&cmd, "*%d\r\n$5\r\nRPUSH\r\n$1\r\nk\r\n", args+2)
	for range args {
		fmt.Fprintf(&cmd, "$%d\r\n%s\r\n", size, value)
	}
	sent := cmd.String()
	var server bytes.Buffer
	server.Grow(len(sent))
	p = &redisPump{in: bufio.NewReaderSize(strings.NewReader(sent), redisLine), out: bufio.NewWriterSize(&server, 64<<10), tap: off}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	if err := p.one(); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if took := after.TotalAlloc - before.TotalAlloc; took > 4<<20 {
		t.Errorf("relaying 16 MiB of arguments took %d MiB", took>>20)
	}
	_ = p.out.Flush()
	if server.String() != sent {
		t.Errorf("the server had %d bytes of the %d sent", server.Len(), len(sent))
	}

	kept := []redisArg{{b: []byte("RPUSH"), size: 5}, {b: []byte("k"), size: 1}, {size: 3, big: true}}
	if text, _ := redisRecord(kept, 10); text != "RPUSH k [3 bytes] … [beacon: 9 arguments in all]" {
		t.Errorf("the record of a command kept in part: %q", text)
	}
}

// The user a Redis client's first command names, read as its bytes come: AUTH's, HELLO's AUTH's, an
// inline AUTH's; none for another command, whose bytes Beacon does not wait for.
func TestRedisFirstUser(t *testing.T) {
	t.Parallel()
	auth := string(resp.AppendCommand(nil, "AUTH", "ro", "pw"))
	for in, want := range map[string]string{
		auth: "ro",
		string(resp.AppendCommand(nil, "HELLO", "3", "AUTH", "rw", "pw", "SETNAME", "x")): "rw",
		string(resp.AppendCommand(nil, "AUTH", "pw")):                                     "",
		string(resp.AppendCommand(nil, "SET", "k", strings.Repeat("v", 100))):             "",
		"AUTH ro pw\r\n": "ro",
		"PING\r\n":       "",
		"*x\r\n":         "",
	} {
		if user, told := redisFirstUser([]byte(in)); !told || user != want {
			t.Errorf("%q: %q %t", in, user, told)
		}
	}
	for _, cut := range []int{1, 4, 10, len(auth) - 3} {
		if _, told := redisFirstUser([]byte(auth[:cut])); told {
			t.Errorf("told from %d bytes of AUTH", cut)
		}
	}
	if _, told := redisFirstUser([]byte(string(resp.AppendCommand(nil, "SET", "k", "v"))[:13])); !told {
		t.Error("waited for SET's value")
	}
	// the bytes of AUTH in two pieces: the user is read once both have come
	r, w := io.Pipe()
	go func() {
		_, _ = io.WriteString(w, auth[:9])
		time.Sleep(50 * time.Millisecond)
		_, _ = io.WriteString(w, auth[9:])
	}()
	if user, err := redisPeekUser(bufio.NewReaderSize(r, 64)); err != nil || user != "ro" {
		t.Errorf("in two pieces: %q %v", user, err)
	}
}

// A Redis server's replies reach the client as they were sent, but for the passwords Beacon keeps from
// it, whichever command each answers and however its bytes come: CONFIG GET's, ACL GETUSER's and ACL
// LIST's among other replies (a value called requirepass too), in RESP 3's maps, in EXEC's answer, after
// a push or an attribute; and, once replies can no longer be told apart (MONITOR, REPLCONF ACK, a reply
// nothing asked for), wherever such an answer stands. A snapshot after SYNC passes as it is.
func TestRedisRepliesHidden(t *testing.T) {
	t.Parallel()
	bulk := func(s string) string { return "$" + strconv.Itoa(len(s)) + "\r\n" + s + "\r\n" }
	config := func(head, pw string) string {
		return head + bulk("requirepass") + bulk(pw) + bulk("maxmemory") + bulk("0")
	}
	hash := strings.Repeat("ab", 32)
	getuser := func(head, pw string) string {
		return head + bulk("flags") + "*1\r\n" + bulk("on") + bulk("passwords") + "*1\r\n" + bulk(pw) + bulk("commands") + bulk("+@all")
	}
	acl := "*1\r\n" + bulk("user default on #"+hash+" ~* &* +@all")
	aclHidden := "*1\r\n" + bulk("user default on #"+strings.Repeat("*", 64)+" ~* &* +@all")
	mark := "8d2c09b1f3a54e6f7a8b9c0d1e2f3a4b5c6d7e8f" // as Redis makes one: 40 random characters
	long := "+" + strings.Repeat("x", 100<<10) + "\r\n"
	big := bulk(strings.Repeat("v", 100<<10))
	for _, c := range []struct {
		name          string
		asked         [][]string
		server, wants string
	}{
		{"pipelined", [][]string{{"GET", "k"}, {"config", "get", "*"}, {"ACL", "GETUSER", "default"}, {"ACL", "LIST"}, {"HGETALL", "h"}, {"PING"}},
			bulk("requirepass") + config("*4\r\n", "pw") + getuser("*6\r\n", hash) + acl + config("*4\r\n", "x") + "+PONG\r\n",
			bulk("requirepass") + config("*4\r\n", "***") + getuser("*6\r\n", "***") + aclHidden + config("*4\r\n", "x") + "+PONG\r\n"},
		{"RESP 3, a push and an attribute", [][]string{{"CONFIG", "GET", "*"}, {"ACL", "GETUSER", "default"}},
			">3\r\n" + bulk("message") + bulk("requirepass") + bulk("pw") + "|1\r\n" + bulk("ttl") + ":3\r\n" + config("%2\r\n", "pw") + getuser("%3\r\n", hash),
			">3\r\n" + bulk("message") + bulk("requirepass") + bulk("pw") + "|1\r\n" + bulk("ttl") + ":3\r\n" + config("%2\r\n", "***") + getuser("%3\r\n", "***")},
		{"a transaction", [][]string{{"MULTI"}, {"CONFIG", "GET", "*"}, {"GET", "k"}, {"EXEC"}, {"GET", "k"}},
			"+OK\r\n+QUEUED\r\n+QUEUED\r\n*2\r\n" + config("*4\r\n", "pw") + bulk("requirepass") + bulk("requirepass"),
			"+OK\r\n+QUEUED\r\n+QUEUED\r\n*2\r\n" + config("*4\r\n", "***") + bulk("requirepass") + bulk("requirepass")},
		{"a transaction discarded", [][]string{{"MULTI"}, {"CONFIG", "GET", "*"}, {"DISCARD"}, {"HGETALL", "h"}},
			"+OK\r\n+QUEUED\r\n+OK\r\n" + config("*4\r\n", "x"),
			"+OK\r\n+QUEUED\r\n+OK\r\n" + config("*4\r\n", "x")},
		{"after MONITOR", [][]string{{"MONITOR"}, {"CONFIG", "GET", "*"}},
			"+OK\r\n+1796759939.5 [0 127.0.0.1:1] \"GET\" \"k\"\r\n" + config("*4\r\n", "pw") + acl + getuser("%3\r\n", hash) + "*1\r\n" + config("*4\r\n", "pw"),
			"+OK\r\n+1796759939.5 [0 127.0.0.1:1] \"GET\" \"k\"\r\n" + config("*4\r\n", "***") + aclHidden + getuser("%3\r\n", "***") + "*1\r\n" + config("*4\r\n", "***")},
		{"after REPLCONF ACK, which has no reply", [][]string{{"REPLCONF", "ACK", "0"}, {"CONFIG", "GET", "*"}},
			config("*4\r\n", "pw"), config("*4\r\n", "***")},
		{"a reply nothing asked for", nil, config("*4\r\n", "pw"), config("*4\r\n", "***")},
		{"EXEC answering other than as queued", [][]string{{"MULTI"}, {"GET", "k"}, {"EXEC"}},
			"+OK\r\n+QUEUED\r\n*2\r\n" + bulk("v") + config("*4\r\n", "pw"), "+OK\r\n+QUEUED\r\n*2\r\n" + bulk("v") + config("*4\r\n", "***")},
		{"a snapshot", [][]string{{"SYNC"}, {"CONFIG", "GET", "*"}},
			"\n\n$9\r\nREDIS0011*1\r\n$4\r\nPING\r\n" + config("*4\r\n", "pw"), "\n\n$9\r\nREDIS0011*1\r\n$4\r\nPING\r\n" + config("*4\r\n", "***")},
		{"a snapshot to its mark", [][]string{{"PSYNC", "?", "-1"}},
			"+FULLRESYNC 8d2 0\r\n$EOF:" + mark + "\r\nREDIS0011\r\n$1\r\n" + mark[:39] + "x" + mark + "*1\r\n$4\r\nPING\r\n",
			"+FULLRESYNC 8d2 0\r\n$EOF:" + mark + "\r\nREDIS0011\r\n$1\r\n" + mark[:39] + "x" + mark + "*1\r\n$4\r\nPING\r\n"},
		{"long values", [][]string{{"GET", "k"}, {"GET", "k"}}, long + big, long + big},
	} {
		for _, oneByte := range []bool{false, true} {
			r := &redisReplies{}
			for _, cmd := range c.asked {
				args := make([]redisArg, len(cmd))
				for i, a := range cmd {
					args[i] = redisArg{b: []byte(a), size: len(a)}
				}
				r.ask(redisAskOf(args))
			}
			var from io.Reader = strings.NewReader(c.server)
			if oneByte {
				from = iotest.OneByteReader(from)
			}
			var got bytes.Buffer
			if n := r.relay(nil, from, &got); got.String() != c.wants || n != int64(got.Len()) {
				t.Errorf("%s (a byte at a time: %t): %d bytes\n%.400q\nwant\n%.400q", c.name, oneByte, n, got.String(), c.wants)
			}
		}
	}
}

// The settings and the hashes that hold passwords reach a client through a forward as ***, as
// run_command answers them: CONFIG GET's (RESP 2's array and RESP 3's map), ACL GETUSER's and the hashes
// in ACL LIST's lines, among other commands sent at once; every other reply comes as the server sent it,
// a hash's field called requirepass too.
func TestDatabaseForwardRedisSecrets(t *testing.T) {
	t.Parallel()
	const password = "r3dis-s3cret-Pa55"
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(password)))
	srv := wiretest.Redis(t, "", password, nil) // requirepass: the login Beacon keeps is the default user's
	e := engineEnv(t, store.DatabaseRedis, srv.Addr, "default", password, "")
	conn := e.forward(t, "6379")
	var sent []byte
	for _, c := range [][]string{{"HSET", "h", "requirepass", "x"}, {"HGETALL", "h"}, {"CONFIG", "GET", "*"}, {"ACL", "GETUSER", "default"},
		{"ACL", "LIST"}, {"PING"}, {"HELLO", "3"}, {"config", "get", "*pass*"}, {"ACL", "GETUSER", "default"}} {
		sent = resp.AppendCommand(sent, c...)
	}
	if _, err := conn.Write(sent); err != nil {
		t.Fatal(err)
	}
	bulk := func(s string) string { return "$" + strconv.Itoa(len(s)) + "\r\n" + s + "\r\n" }
	line := "user default on #" + strings.Repeat("*", 64) + " ~* &* +@all"
	want := ":1\r\n" +
		"*2\r\n" + bulk("requirepass") + bulk("x") +
		"*4\r\n" + bulk("requirepass") + bulk("***") + bulk("maxmemory") + bulk("0") +
		"*6\r\n" + bulk("flags") + "*1\r\n" + bulk("on") + bulk("passwords") + "*1\r\n" + bulk("***") + bulk("commands") + bulk("+@all") +
		"*1\r\n" + bulk(line) +
		"+PONG\r\n" +
		"%3\r\n" + bulk("server") + bulk("redis") + bulk("version") + bulk("7.2.4") + bulk("proto") + ":3\r\n" +
		"%2\r\n" + bulk("requirepass") + bulk("***") + bulk("maxmemory") + bulk("0") +
		"%3\r\n" + bulk("flags") + "*1\r\n" + bulk("on") + bulk("passwords") + "*1\r\n" + bulk("***") + bulk("commands") + bulk("+@all")
	got := make([]byte, len(want))
	_ = conn.SetReadDeadline(time.Now().Add(testWait))
	n, err := io.ReadFull(conn, got)
	if err != nil || string(got) != want {
		t.Fatalf("the client read %v:\n%q\nwant\n%q", err, got[:n], want)
	}
	_ = conn.Close()
	rec := e.databaseSession(t)
	var lines []string
	for _, c := range e.statements(t, rec.ID) {
		lines = append(lines, record(c))
	}
	if got := strings.Join(lines, "\n"); !strings.Contains(got, "CONFIG GET * | 4 | array of 4 elements | ") ||
		!strings.Contains(got, "CONFIG get *pass* | 2 | map of 2 pairs | ") {
		t.Errorf("records:\n%s", got)
	}
	e.noSecrets(t, password, hash)
}
