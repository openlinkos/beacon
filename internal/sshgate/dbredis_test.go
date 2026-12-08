package sshgate

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/resp"
)

// The passwords Redis's and MongoDB's commands carry are not in their records: Sentinel's, and those a
// connection signs in with after Beacon has (PLAIN's, as it is; MONGODB-CR's key).
func TestCommandRecordSecrets(t *testing.T) {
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
func TestRedisPumpBounds(t *testing.T) {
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
	case <-time.After(5 * time.Second):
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
