//go:build shots

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	_ "embed"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/template"
	"time"

	"golang.org/x/crypto/ssh"
)

// The machines: an SSH server whose shell knows the commands and files of machines.txt and touches nothing of this
// computer.

//go:embed machines.txt
var script string

// numbers are the machines by the last part of their address, 203.0.113.N (world.mjs has the same list).
var numbers = map[int]string{11: "web-1", 12: "web-2", 13: "api-1", 14: "db-1", 15: "cache-1", 16: "ci-1", 17: "backup-1", 18: "edge-tokyo", 19: "edge-frankfurt"}

type file struct {
	text, owner string
	mode        int
	mod         time.Time
	size        int64 // what ls says of a file nobody reads
	dir         bool
}

type host struct {
	name  string
	mu    sync.Mutex
	files map[string]*file
	set   bool // trusts Beacon's certificates
}

var (
	hosts    = map[string]*host{}
	commands = map[string]*template.Template{} // by "MACHINE COMMAND"
)

// ago is a time before now, as "3d2h" or "40m".
func ago(how string) time.Time {
	t, n := time.Now(), 0
	for _, c := range how {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
			continue
		}
		t = t.Add(-time.Duration(n) * map[rune]time.Duration{'d': 24 * time.Hour, 'h': time.Hour, 'm': time.Minute, 's': time.Second}[c])
		n = 0
	}
	return t
}

func render(name, text string) *template.Template {
	t, err := template.New(name).Funcs(template.FuncMap{"ago": func(how, layout string) string { return ago(how).Format(layout) }}).Parse(strings.ReplaceAll(text, `\e`, "\x1b"))
	if err != nil {
		log.Fatal(err)
	}
	return t
}

// loadMachines reads machines.txt: "@ MACHINE…" (or *), then "$ COMMAND" and what it prints, or "= PATH OWNER MODE AGE
// [SIZE]" and what the file holds.
func loadMachines() {
	for _, n := range numbers {
		hosts[n] = &host{name: n, files: map[string]*file{}, set: n != *bare}
	}
	var at []string
	var keep func(string)
	var body []string
	end := func() {
		if keep != nil {
			keep(strings.Join(body, "\n") + map[bool]string{true: "\n"}[len(body) > 0])
		}
		keep, body = nil, nil
	}
	for l := range strings.Lines(script) {
		l = strings.TrimSuffix(l, "\n")
		switch rest := strings.TrimPrefix(l, l[:min(2, len(l))]); {
		case keep == nil && strings.HasPrefix(l, "# "):
		case strings.HasPrefix(l, "@ "):
			end()
			at = strings.Fields(rest)
		case strings.HasPrefix(l, "$ "):
			end()
			names := at
			keep = func(s string) {
				for _, n := range names {
					commands[n+" "+rest] = render(rest, s)
				}
			}
		case strings.HasPrefix(l, "= "):
			end()
			names, f := at, strings.Fields(rest)
			keep = func(s string) {
				mode, _ := strconv.ParseInt(f[2], 8, 32)
				for _, n := range names {
					x := &file{text: s, owner: f[1], mode: int(mode), mod: ago(f[3]), dir: strings.HasSuffix(f[0], "/")}
					if len(f) > 4 {
						x.size, _ = strconv.ParseInt(f[4], 10, 64)
					}
					hosts[n].put(path.Clean(f[0]), x)
				}
			}
		case keep != nil:
			body = append(body, l)
		}
	}
	end()
}

// say is what a machine answers to a command, if it knows it.
func say(machine, command string) (string, bool) {
	t := commands[machine+" "+command]
	if t == nil {
		t = commands["* "+command]
	}
	if t == nil {
		return "", false
	}
	var b strings.Builder
	_ = t.Execute(&b, machine)
	return b.String(), true
}

func (h *host) put(p string, f *file) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for d := path.Dir(p); h.files[d] == nil; d = path.Dir(d) {
		h.files[d] = &file{dir: true, owner: map[bool]string{true: f.owner, false: "root"}[strings.HasPrefix(d, "/srv/") || strings.HasPrefix(d, "/home/")], mode: 0o755, mod: f.mod}
	}
	h.files[p] = f
}

func (h *host) get(p string) *file {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.files[p]
}

func (h *host) list(dir string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for p := range h.files {
		if p != "/" && path.Dir(p) == dir {
			out = append(out, path.Base(p))
		}
	}
	slices.Sort(out)
	return out
}

func (f *file) bytes() int64 {
	if f.dir {
		return 4096
	}
	return max(f.size, int64(len(f.text)))
}

func (f *file) String() string {
	s := []byte(map[bool]string{true: "drwxrwxrwx", false: "-rwxrwxrwx"}[f.dir])
	for i := range 9 {
		if f.mode&(1<<(8-i)) == 0 {
			s[i+1] = '-'
		}
	}
	return string(s)
}

// ---- SSH

func machine(number int, nc net.Conn) {
	h := hosts[numbers[number]]
	if h == nil {
		_ = nc.Close()
		return
	}
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: (&ssh.CertChecker{IsUserAuthority: func(k ssh.PublicKey) bool {
			b, err := os.ReadFile(*ca)
			if err != nil || !h.set {
				return false
			}
			a, _, _, _, err := ssh.ParseAuthorizedKey(b)
			return err == nil && bytes.Equal(a.Marshal(), k.Marshal())
		}}).Authenticate,
		PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, nil },
	}
	cfg.AddHostKey(h.key())
	conn, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for n := range chans {
		if n.ChannelType() != "session" {
			_ = n.Reject(ssh.Prohibited, "sessions only")
			continue
		}
		if ch, reqs, err := n.Accept(); err == nil {
			go (&shell{h: h, user: conn.User(), dir: homeOf(conn.User()), ch: ch}).serve(reqs)
		}
	}
}

func (h *host) key() ssh.Signer {
	name := filepath.Join(*dir, h.name+".key")
	b, err := os.ReadFile(name)
	if err != nil {
		_, key, _ := ed25519.GenerateKey(rand.Reader)
		block, err := ssh.MarshalPrivateKey(key, h.name)
		if err != nil {
			log.Fatal(err)
		}
		b = pem.EncodeToMemory(block)
		if err := os.WriteFile(name, b, 0o600); err != nil {
			log.Fatal(err)
		}
	}
	k, err := ssh.ParsePrivateKey(b)
	if err != nil {
		log.Fatal(err)
	}
	return k
}

func homeOf(user string) string {
	if user == "root" {
		return "/root"
	}
	return "/home/" + user
}

type shell struct {
	h         *host
	user, dir string
	ch        ssh.Channel
	pty       bool
	status    int
	left      bool
}

func (s *shell) serve(reqs <-chan *ssh.Request) {
	done := func(code int) {
		_, _ = s.ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{uint32(code)}))
		_ = s.ch.Close()
	}
	for r := range reqs {
		var p struct{ What string }
		_ = ssh.Unmarshal(r.Payload, &p)
		switch r.Type {
		case "pty-req":
			s.pty = true
		case "subsystem":
			go func() { s.sftp(); done(0) }()
		case "shell":
			go func() { s.interactive(false); done(s.status) }()
		case "exec":
			switch {
			case s.pty && strings.Contains(p.What, "BEACON_RC"):
				go func() { s.interactive(true); done(s.status) }()
			case strings.HasPrefix(p.What, "sh -s"), strings.HasPrefix(p.What, "sudo -n true"): // Beacon sets the machine up
				go func() {
					b, _ := io.ReadAll(s.ch)
					s.h.set = s.h.set || bytes.Contains(b, []byte("beacon_ca.pub"))
					done(0)
				}()
			default:
				go func() { done(s.run(context.Background(), p.What, s.ch, s.ch, s.ch.Stderr())) }()
			}
		}
		if r.WantReply {
			_ = r.Reply(true, nil)
		}
	}
}

// interactive reads command lines from the terminal; marks are those Beacon has bash print (OSC 133).
func (s *shell) interactive(marks bool) {
	keys, tty := make(chan byte, 4096), crlf{s.ch}
	go func() {
		defer close(keys)
		b := make([]byte, 1024)
		for {
			n, err := s.ch.Read(b)
			for _, c := range b[:n] {
				keys <- c
			}
			if err != nil {
				return
			}
		}
	}()
	mark := func(m, after string) string {
		if !marks {
			return ""
		}
		return "\x1b]133;" + m + ";aid=beacon" + after + "\x07"
	}
	for !s.left {
		where, sign := s.dir, "$"
		if where == homeOf(s.user) {
			where = "~"
		}
		if s.user == "root" {
			sign = "#"
		}
		_, _ = fmt.Fprintf(s.ch, "%s%s\x1b[01;32m%s@%s\x1b[00m:\x1b[01;34m%s\x1b[00m%s %s", mark("D;"+strconv.Itoa(s.status), ""), mark("A", ""), s.user, s.h.name, where, sign, mark("B", ""))
		var line []byte
		for entered := false; !entered; {
			c, ok := <-keys
			switch {
			case !ok || c == 4 && len(line) == 0:
				return
			case c == '\r' || c == '\n':
				entered = true
				_, _ = io.WriteString(s.ch, "\r\n")
			case c == 0x7f && len(line) > 0:
				line = line[:len(line)-1]
				_, _ = io.WriteString(s.ch, "\b \b")
			case c == 3:
				line, entered = nil, true
				_, _ = io.WriteString(s.ch, "^C\r\n")
			case c >= ' ' && c != 0x7f:
				line = append(line, c)
				_, _ = s.ch.Write([]byte{c})
			}
		}
		cmd := strings.TrimSpace(string(line))
		if cmd == "" {
			continue
		}
		_, _ = io.WriteString(s.ch, mark("C", ";"+cmd))
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan int, 1)
		go func() { done <- s.run(ctx, cmd, strings.NewReader(""), tty, tty) }()
		for running := true; running; {
			select {
			case s.status = <-done:
				running = false
			case c, ok := <-keys:
				if !ok {
					stop()
					return
				}
				if c == 3 {
					_, _ = io.WriteString(s.ch, "^C\r\n")
					stop()
				}
			}
		}
		stop()
	}
}

type crlf struct{ w io.Writer }

func (c crlf) Write(p []byte) (int, error) {
	_, err := c.w.Write(bytes.ReplaceAll(p, []byte("\n"), []byte("\r\n")))
	return len(p), err
}

// run runs a command line and answers its exit status.
func (s *shell) run(ctx context.Context, cmd string, in io.Reader, out, errs io.Writer) int {
	cmd = strings.TrimSpace(cmd)
	if strings.HasPrefix(cmd, "sh -c ") {
		return s.fileTool(cmd, in, out, errs)
	}
	if strings.HasPrefix(cmd, `awk '$1 == "UID_MIN"`) { // Beacon asks for the machine's users
		cmd = "getent passwd"
	}
	text, known := say(s.h.name, cmd)
	if !known {
		if a, b, ok := strings.Cut(cmd, " && "); ok {
			if code := s.run(ctx, a, in, out, errs); code != 0 {
				return code
			}
			return s.run(ctx, b, in, out, errs)
		}
		if rest, ok := strings.CutPrefix(cmd, "sudo "); ok {
			return s.run(ctx, rest, in, out, errs)
		}
		return s.builtin(cmd, out, errs)
	}
	code := 0
	for l := range strings.Lines(text) {
		// a line of its own: ~800 waits, !3 is the exit status, !shop up changes a web site
		if ms, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(l, "~"))); l[0] == '~' && err == nil {
			select {
			case <-ctx.Done():
				return 130
			case <-time.After(time.Duration(ms) * time.Millisecond):
			}
			continue
		}
		if l[0] == '!' {
			f := strings.Fields(l[1:])
			if len(f) == 1 {
				code, _ = strconv.Atoi(f[0])
			} else {
				setSite(f[0], strings.TrimPrefix(f[1], "up"))
			}
			continue
		}
		if _, err := io.WriteString(out, l); err != nil {
			return 1
		}
	}
	return code
}

func (s *shell) builtin(cmd string, out, errs io.Writer) int {
	f := strings.Fields(cmd)
	at := s.dir
	if n := len(f) - 1; n > 0 && !strings.HasPrefix(f[n], "-") {
		if at = f[n]; !path.IsAbs(at) {
			at = path.Join(s.dir, strings.TrimPrefix(at, "~"))
		}
	}
	x := s.h.get(path.Clean(at))
	switch f[0] {
	case "exit":
		s.left = true
	case "pwd":
		_, _ = fmt.Fprintln(out, s.dir)
	case "cd":
		if len(f) == 1 {
			at = homeOf(s.user)
		} else if x == nil || !x.dir {
			_, _ = fmt.Fprintf(errs, "bash: cd: %s: No such file or directory\n", f[1])
			return 1
		}
		s.dir = path.Clean(at)
	case "cat":
		if x == nil {
			_, _ = fmt.Fprintf(errs, "cat: %s: No such file or directory\n", f[len(f)-1])
			return 1
		}
		_, _ = io.WriteString(out, x.text)
	case "ls":
		if x == nil {
			return 0
		}
		names := s.h.list(path.Clean(at))
		if len(f) == 1 {
			_, _ = fmt.Fprintln(out, strings.Join(names, "  "))
		}
		for _, n := range names[:len(names)*min(1, len(f)-1)] {
			x := s.h.get(path.Join(at, n))
			_, _ = fmt.Fprintf(out, "%s 1 %-7s %-7s %8d %s %s\n", x, x.owner, x.owner, x.bytes(), x.mod.Format("Jan _2 15:04"), n)
		}
	default:
		_, _ = fmt.Fprintf(errs, "bash: %s: command not found\n", f[0])
		return 127
	}
	return 0
}

// fileTool answers the scripts of Beacon's read_file, write_file and edit_file (internal/sshgate/tools.go).
func (s *shell) fileTool(cmd string, in io.Reader, out, errs io.Writer) int {
	at := strings.LastIndex(cmd, "' beacon '")
	args := strings.Split(strings.Trim(cmd[at+len("' beacon '"):], "'"), "' '")
	f := s.h.get(args[0])
	if f == nil && !strings.Contains(cmd, "beacon-before") {
		_, _ = fmt.Fprintln(errs, "no such file:", args[0])
		return 66
	}
	write := func() {
		b, _ := io.ReadAll(in)
		n := &file{owner: s.user, mode: 0o644}
		if f != nil {
			*n = *f
		}
		n.text, n.mod = string(b), time.Now()
		s.h.put(args[0], n)
	}
	switch {
	case strings.Contains(cmd, "awk -v a="):
		lines := strings.Split(strings.TrimSuffix(f.text, "\n"), "\n")
		for i, l := range lines {
			_, _ = fmt.Fprintf(out, "%6d\t%s\n", i+1, l)
		}
		_, _ = fmt.Fprintln(errs, len(lines))
	case strings.Contains(cmd, "beacon-before"):
		if f == nil {
			_, _ = fmt.Fprintln(errs, "beacon-before none")
		} else {
			_, _ = fmt.Fprintln(errs, "beacon-before text", len(f.text))
			_, _ = io.WriteString(out, f.text)
		}
		write()
	case strings.Contains(cmd, "changed since it was read"):
		write()
	default:
		_, _ = fmt.Fprintln(errs, "1", len(f.text))
		_, _ = io.WriteString(out, f.text)
	}
	return 0
}

// ---- SFTP version 3, for the file manager and scp

func (s *shell) sftp() {
	type open struct {
		name  string
		data  []byte
		names []string
		write bool
	}
	handles, next := map[string]*open{}, 0
	for {
		var head [4]byte
		if _, err := io.ReadFull(s.ch, head[:]); err != nil {
			return
		}
		b := make([]byte, min(binary.BigEndian.Uint32(head[:]), 1<<20))
		if _, err := io.ReadFull(s.ch, b); err != nil || len(b) == 0 {
			return
		}
		typ, b := b[0], b[1:]
		u32 := func() (v uint32) {
			if len(b) >= 4 {
				v, b = binary.BigEndian.Uint32(b), b[4:]
			}
			return
		}
		str := func() string {
			n := min(int(u32()), len(b))
			v := string(b[:n])
			b = b[n:]
			return v
		}
		send := func(typ byte, parts ...any) {
			p := []byte{0, 0, 0, 0, typ}
			for _, x := range parts {
				switch x := x.(type) {
				case uint32:
					p = binary.BigEndian.AppendUint32(p, x)
				case string:
					p = append(binary.BigEndian.AppendUint32(p, uint32(len(x))), x...)
				case *file:
					kind := uint32(0o100000)
					if x.dir {
						kind = 0o040000
					}
					id := map[string]uint32{"root": 0, "www-data": 33, "beacon": 1001, "deploy": 1002, "postgres": 115}[x.owner]
					p = binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint32(p, 15), uint64(x.bytes()))
					for _, v := range []uint32{id, id, kind | uint32(x.mode), uint32(x.mod.Unix()), uint32(x.mod.Unix())} {
						p = binary.BigEndian.AppendUint32(p, v)
					}
				}
			}
			binary.BigEndian.PutUint32(p, uint32(len(p)-4))
			_, _ = s.ch.Write(p)
		}
		if typ == 1 {
			send(2, uint32(3))
			continue
		}
		id := u32()
		status := func(code uint32) {
			send(101, id, code, []string{"Success", "End of file", "No such file", "Permission denied", "Failure"}[code], "")
		}
		name := func() string {
			if p := str(); path.IsAbs(p) {
				return path.Clean(p)
			} else {
				return path.Join(homeOf(s.user), p)
			}
		}
		switch typ {
		case 3: // open
			p, flags := name(), u32()
			f := s.h.get(p)
			if f == nil && flags&8 == 0 {
				status(2)
				continue
			}
			o := &open{name: p, write: flags&2 != 0}
			if f != nil && flags&16 == 0 {
				o.data = []byte(f.text)
			}
			next++
			handles[strconv.Itoa(next)] = o
			send(102, id, strconv.Itoa(next))
		case 11: // opendir
			p := name()
			if f := s.h.get(p); f == nil || !f.dir {
				status(2)
				continue
			}
			next++
			handles[strconv.Itoa(next)] = &open{name: p, names: s.h.list(p)}
			send(102, id, strconv.Itoa(next))
		case 12: // readdir
			o := handles[str()]
			if o == nil || len(o.names) == 0 {
				status(1)
				continue
			}
			parts := []any{id, uint32(len(o.names))}
			for _, n := range o.names {
				f := s.h.get(path.Join(o.name, n))
				parts = append(parts, n, fmt.Sprintf("%s 1 %s %s %d %s %s", f, f.owner, f.owner, f.bytes(), f.mod.Format("Jan _2 15:04"), n), f)
			}
			o.names = nil
			send(104, parts...)
		case 4: // close
			h := str()
			if o := handles[h]; o != nil && o.write {
				n := &file{owner: s.user, mode: 0o644}
				if f := s.h.get(o.name); f != nil {
					*n = *f
				}
				n.text, n.mod = string(o.data), time.Now()
				s.h.put(o.name, n)
			}
			delete(handles, h)
			status(0)
		case 5: // read
			o := handles[str()]
			at := int(u32())<<32 | int(u32())
			n := int(u32())
			if o == nil || at >= len(o.data) {
				status(1)
				continue
			}
			send(103, id, string(o.data[at:min(len(o.data), at+n)]))
		case 6: // write
			o := handles[str()]
			at := int(u32())<<32 | int(u32())
			o.data = append(o.data[:min(at, len(o.data))], str()...)
			status(0)
		case 7, 17, 8: // lstat, stat, fstat
			p := ""
			if typ == 8 {
				p = handles[str()].name
			} else {
				p = name()
			}
			if f := s.h.get(p); f != nil {
				send(105, id, f)
			} else {
				status(2)
			}
		case 16: // realpath
			p := name()
			send(104, id, uint32(1), p, p, &file{})
		default:
			status(0)
		}
	}
}
