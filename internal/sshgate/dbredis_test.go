package sshgate

import (
	"bufio"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/resp"
)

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
