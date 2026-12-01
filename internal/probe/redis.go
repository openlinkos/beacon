package probe

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
)

// ---- redis

// redis signs in when the module has a password, then sends PING and wants +PONG.
func (p *Prober) redis(ctx context.Context, m RedisModule, target string) Result {
	password, err := p.secret("redis.password_file", m.PasswordFile)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	return p.serviceRun(ctx, m.IPConfig, m.ServiceTLS, target, "6379", func(conn net.Conn, _ *Result) error {
		rd := bufio.NewReaderSize(conn, 4096)
		if m.PasswordFile != "" {
			args := []string{"AUTH", password}
			if m.Username != "" {
				args = []string{"AUTH", m.Username, password}
			}
			reply, err := redisCall(conn, rd, args...)
			if err != nil {
				return err
			}
			if reply != "+OK" {
				return authError("AUTH: %s", reply)
			}
		}
		reply, err := redisCall(conn, rd, "PING")
		switch {
		case err != nil:
			return err
		case reply == "+PONG":
			return nil
		case strings.HasPrefix(reply, "-NOAUTH"), strings.HasPrefix(reply, "-WRONGPASS"), strings.HasPrefix(reply, "-NOPERM"):
			return authError("PING: %s", reply)
		}
		return answerError("PING: %s", reply)
	})
}

// redisCall sends a command as a RESP array and reads the first line of the reply.
func redisCall(w io.Writer, rd *bufio.Reader, args ...string) (string, error) {
	var b strings.Builder
	b.WriteString("*" + strconv.Itoa(len(args)) + "\r\n")
	for _, a := range args {
		b.WriteString("$" + strconv.Itoa(len(a)) + "\r\n" + a + "\r\n")
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return "", err
	}
	line, err := rd.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return "", protocolError("a reply line longer than %d bytes", rd.Size())
	}
	if err != nil {
		return "", err
	}
	s := strings.TrimRight(string(line), "\r\n")
	if s == "" || !strings.ContainsRune("+-:$*_,#!=(%~>|", rune(s[0])) {
		return "", protocolError("not a Redis reply: %.40q", s)
	}
	return s, nil
}
