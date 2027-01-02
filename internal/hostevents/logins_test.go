package hostevents

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/targets"
)

func TestParseLogin(t *testing.T) {
	for _, c := range []struct {
		ident, msg string
		want       targets.Event
		ok         bool
	}{
		{"sshd", "Accepted publickey for root from 203.0.113.5 port 51234 ssh2: ED25519 SHA256:abc", targets.Event{Result: "accepted", Method: "publickey", User: "root", Source: "203.0.113.5", Service: "sshd"}, true},
		{"sshd", "Accepted publickey for ops from 10.0.0.7 port 40022 ssh2: ED25519-CERT SHA256:userKeyFp ID beacon-alice (serial 7) CA ED25519 SHA256:q1w2e3+R/t4=", targets.Event{Result: "accepted", Method: "publickey", User: "ops", Source: "10.0.0.7", Service: "sshd", CertCA: "SHA256:q1w2e3+R/t4="}, true},
		{"sshd", "Failed publickey for ops from 10.0.0.7 port 40022 ssh2: ED25519-CERT SHA256:x ID y (serial 7) CA ED25519 SHA256:zzz", targets.Event{Result: "failed", Method: "publickey", User: "ops", Source: "10.0.0.7", Service: "sshd"}, true},
		{"sshd", "Accepted password for deploy from 2001:db8::7 port 22 ssh2", targets.Event{Result: "accepted", Method: "password", User: "deploy", Source: "2001:db8::7", Service: "sshd"}, true},
		{"sshd-session", "Accepted keyboard-interactive/pam for alice from 198.51.100.9 port 1 ssh2", targets.Event{Result: "accepted", Method: "keyboard-interactive/pam", User: "alice", Source: "198.51.100.9", Service: "sshd"}, true},
		{"sshd", "Failed password for root from 203.0.113.9 port 40000 ssh2", targets.Event{Result: "failed", Method: "password", User: "root", Source: "203.0.113.9", Service: "sshd"}, true},
		{"sshd", "Failed password for invalid user admin from 203.0.113.9 port 40000 ssh2", targets.Event{Result: "failed", Method: "password", User: "admin", Source: "203.0.113.9", Service: "sshd"}, true},
		{"sshd", "Failed publickey for git from 203.0.113.9 port 40000 ssh2: RSA SHA256:x", targets.Event{Result: "failed", Method: "publickey", User: "git", Source: "203.0.113.9", Service: "sshd"}, true},
		{"sshd", "Invalid user oracle from 203.0.113.9 port 40000", targets.Event{Result: "failed", Method: "none", User: "oracle", Source: "203.0.113.9", Service: "sshd"}, true},
		{"sshd", "Invalid user  from 203.0.113.9 port 40000", targets.Event{Result: "failed", Method: "none", Source: "203.0.113.9", Service: "sshd"}, true},
		{"sshd", "Connection closed by authenticating user root 203.0.113.9 port 40000 [preauth]", targets.Event{}, false},
		{"sshd", "pam_unix(sshd:session): session opened for user root(uid=0) by (uid=0)", targets.Event{}, false},
		{"sshd", "Server listening on 0.0.0.0 port 22.", targets.Event{}, false},
		{"su", "pam_unix(su:session): session opened for user root(uid=0) by alice(uid=1000)", targets.Event{Result: "accepted", User: "alice", Service: "su"}, true},
		{"su", "pam_unix(su-l:session): session opened for user postgres by (uid=0)", targets.Event{Result: "accepted", User: "postgres", Service: "su"}, true},
		{"su", "pam_unix(su:auth): authentication failure; logname=alice uid=1000 euid=0 tty=pts/1 ruser=alice rhost=  user=root", targets.Event{Result: "failed", User: "alice", Service: "su"}, true},
		{"su", "FAILED SU (to root) alice on pts/1", targets.Event{}, false},
		{"sudo", "pam_unix(sudo:session): session opened for user root(uid=0) by alice(uid=1000)", targets.Event{Result: "accepted", User: "alice", Service: "sudo"}, true},
		{"sudo", "pam_unix(sudo:auth): authentication failure; logname=bob uid=1001 euid=0 tty=/dev/pts/0 ruser=bob rhost=  user=bob", targets.Event{Result: "failed", User: "bob", Service: "sudo"}, true},
		{"sudo", "   alice : TTY=pts/0 ; PWD=/home/alice ; USER=root ; COMMAND=/usr/bin/cat /etc/shadow", targets.Event{}, false},
		{"sudo", "pam_unix(sudo:session): session closed for user root", targets.Event{}, false},
		{"cron", "pam_unix(cron:session): session opened for user root(uid=0) by (uid=0)", targets.Event{}, false},
		{"login", "Accepted publickey for root from 203.0.113.5 port 51234 ssh2", targets.Event{}, false},
	} {
		got, ok := parseLogin(c.ident, c.msg)
		c.want.Kind = targets.EventLogin
		if ok != c.ok || ok && got != c.want {
			t.Errorf("%s: %q\n got %+v %v\nwant %+v %v", c.ident, c.msg, got, ok, c.want, c.ok)
		}
	}
}

func TestParseSyslogLine(t *testing.T) {
	ident, msg, at := parseSyslogLine("Jan  2 15:04:05 web-1 sshd[1234]: Accepted publickey for root from 203.0.113.5 port 1 ssh2")
	if ident != "sshd" || msg != "Accepted publickey for root from 203.0.113.5 port 1 ssh2" || !at.IsZero() {
		t.Fatalf("%q %q %s", ident, msg, at)
	}
	ident, msg, at = parseSyslogLine("2027-01-02T15:04:05.123456+08:00 web-1 sudo: pam_unix(sudo:session): session opened for user root(uid=0) by alice(uid=1000)")
	if ident != "sudo" || msg != "pam_unix(sudo:session): session opened for user root(uid=0) by alice(uid=1000)" || !at.Equal(time.Date(2027, 1, 2, 7, 4, 5, 123456000, time.UTC)) {
		t.Fatalf("%q %q %s", ident, msg, at)
	}
	for _, bad := range []string{"", "short", "Jan  2 15:04:05 web-1", "Jan  2 15:04:05 web-1 no colon here"} {
		if ident, _, _ := parseSyslogLine(bad); ident != "" {
			t.Errorf("%q gives %q", bad, ident)
		}
	}
}

// sink gathers what a collector emits.
type sink struct {
	mu     sync.Mutex
	events []targets.Event
}

func (s *sink) emit(e targets.Event) {
	s.mu.Lock()
	s.events = append(s.events, e)
	s.mu.Unlock()
}

func (s *sink) take() []targets.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.events
	s.events = nil
	return out
}

// wait waits for n events.
func (s *sink) wait(t *testing.T, n int) []targets.Event {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		have := len(s.events)
		s.mu.Unlock()
		if have >= n {
			return s.take()
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("waited for %d events, have %+v", n, s.take())
	return nil
}

func waitStatus(t *testing.T, c *Collector, kind, source string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, s := range c.Status() {
			if s.Kind == kind && s.Source == source {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("status of %s is not %s: %+v", kind, source, c.Status())
}

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
}

// TestLoginsFromTheAuthLog: without a journal the auth log is followed: only lines written after the
// collector started, a line written in two parts once, and the new file after a rotation.
func TestLoginsFromTheAuthLog(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "auth.log")
	appendTo(t, log, "Jan  2 15:04:05 web-1 sshd[1]: Accepted password for old from 203.0.113.1 port 1 ssh2\n")
	s := &sink{}
	c := &Collector{JournalDirs: []string{filepath.Join(dir, "no-journal")}, AuthLogs: []string{filepath.Join(dir, "secure"), log}, Emit: s.emit, Poll: 5 * time.Millisecond}
	c.Apply(t.Context(), &targets.Security{Logins: true})
	defer c.Stop()
	waitStatus(t, c, KindLogins, "authlog")
	time.Sleep(20 * time.Millisecond) // it is at the end of the file now

	appendTo(t, log, "Jan  2 15:04:06 web-1 sshd[2]: Accepted publickey for root from 203.0.113.5 port 1 ssh2\nJan  2 15:04:07 web-1 sshd[3]: Failed pass")
	got := s.wait(t, 1)
	if got[0].User != "root" || got[0].Result != "accepted" || got[0].At.IsZero() {
		t.Fatalf("got %+v", got)
	}
	appendTo(t, log, "word for admin from 203.0.113.9 port 2 ssh2\nJan  2 15:04:08 web-1 cron[4]: nothing\n")
	if got = s.wait(t, 1); got[0].User != "admin" || got[0].Result != "failed" || got[0].Source != "203.0.113.9" {
		t.Fatalf("got %+v", got)
	}

	if err := os.Rename(log, log+".1"); err != nil {
		t.Fatal(err)
	}
	appendTo(t, log, "2027-01-02T15:04:09+00:00 web-1 su[5]: pam_unix(su:session): session opened for user root(uid=0) by alice(uid=1000)\n")
	if got = s.wait(t, 1); got[0].Service != "su" || got[0].User != "alice" || !got[0].At.Equal(time.Date(2027, 1, 2, 15, 4, 9, 0, time.UTC)) {
		t.Fatalf("got %+v", got)
	}
}

// TestLoginsFailSoft: a machine with neither a journal nor an auth log says so, once, and goes on.
func TestLoginsFailSoft(t *testing.T) {
	dir := t.TempDir()
	s := &sink{}
	c := &Collector{JournalDirs: []string{dir}, AuthLogs: []string{filepath.Join(dir, "auth.log")}, Emit: s.emit, Poll: time.Millisecond}
	c.Apply(t.Context(), &targets.Security{Logins: true})
	defer c.Stop()
	waitStatus(t, c, KindLogins, "none")
	if st := c.Status(); len(st) != 1 || st[0].OK {
		t.Fatalf("status %+v", st)
	}
	// the log appears later: it is found
	appendTo(t, filepath.Join(dir, "auth.log"), "")
	waitStatus(t, c, KindLogins, "authlog")
	c.Apply(t.Context(), nil)
	if st := c.Status(); len(st) != 0 {
		t.Fatalf("status of a kind switched off: %+v", st)
	}
}

// journalFile writes a journal file as journald does, as far as the reader reads one: a header, and
// data and entry objects appended one after the other.
type journalFile struct {
	t       *testing.T
	path    string
	compact bool
	buf     []byte
	seq     uint64
	data    map[string]uint64
	written int
}

const testHeaderSize = 272

func newJournalFile(t *testing.T, path string, compact bool) *journalFile {
	j := &journalFile{t: t, path: path, compact: compact, buf: make([]byte, testHeaderSize), data: map[string]uint64{}}
	copy(j.buf, journalSignature)
	if compact {
		binary.LittleEndian.PutUint32(j.buf[12:], incompatibleCompact|4)
	}
	binary.LittleEndian.PutUint64(j.buf[88:], testHeaderSize)
	j.flush()
	return j
}

// flush writes what was appended and then the header, as journald does: a reader never sees a header
// that points past what is written.
func (j *journalFile) flush() {
	j.t.Helper()
	f, err := os.OpenFile(j.path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		j.t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if j.written < testHeaderSize {
		j.written = testHeaderSize
	}
	if _, err := f.WriteAt(j.buf[j.written:], int64(j.written)); err != nil {
		j.t.Fatal(err)
	}
	j.written = len(j.buf)
	if _, err := f.WriteAt(j.buf[:testHeaderSize], 0); err != nil {
		j.t.Fatal(err)
	}
}

// object appends an object and makes it the tail.
func (j *journalFile) object(kind, flags byte, body []byte) uint64 {
	for len(j.buf)%8 != 0 {
		j.buf = append(j.buf, 0)
	}
	off := uint64(len(j.buf))
	head := make([]byte, 16)
	head[0], head[1] = kind, flags
	binary.LittleEndian.PutUint64(head[8:], uint64(16+len(body)))
	j.buf = append(append(j.buf, head...), body...)
	binary.LittleEndian.PutUint64(j.buf[136:], off)
	return off
}

func (j *journalFile) field(kv string, flags byte) uint64 {
	if off, ok := j.data[kv]; ok && flags == 0 {
		return off // journald keeps one object for a value, however many entries have it
	}
	pad := 48
	if j.compact {
		pad = 56
	}
	off := j.object(objectData, flags, append(make([]byte, pad), kv...))
	j.data[kv] = off
	return off
}

// entry appends an entry with the fields; counted says whether journald has counted it yet.
func (j *journalFile) entry(at time.Time, counted bool, fields ...string) {
	var offs []uint64
	for _, f := range fields {
		flags := byte(0)
		if len(f) > 0 && f[0] == '!' { // a compressed value
			f, flags = f[1:], 4
		}
		offs = append(offs, j.field(f, flags))
	}
	j.object(7, 0, make([]byte, 64)) // a tag object in between, as any other kind may be
	j.seq++
	body := make([]byte, 48)
	binary.LittleEndian.PutUint64(body[0:], j.seq)
	binary.LittleEndian.PutUint64(body[8:], uint64(at.UnixMicro()))
	copy(body[24:40], "a boot's 16 bytes")
	for _, o := range offs {
		if j.compact {
			body = binary.LittleEndian.AppendUint32(body, uint32(o))
		} else {
			body = binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(body, o), 0)
		}
	}
	j.object(objectEntry, 0, body)
	if counted {
		binary.LittleEndian.PutUint64(j.buf[160:], j.seq)
	}
	j.flush()
}

func (j *journalFile) count() {
	binary.LittleEndian.PutUint64(j.buf[160:], j.seq)
	j.flush()
}

type journalLine struct {
	ident, msg string
	at         time.Time
}

func readJournal(t *testing.T, j *journal) []journalLine {
	t.Helper()
	var out []journalLine
	if err := j.read(func(ident, msg string, at time.Time) { out = append(out, journalLine{ident, msg, at}) }); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestJournal(t *testing.T) {
	for _, compact := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "system.journal")
		w := newJournalFile(t, path, compact)
		at := time.Date(2027, 1, 2, 3, 4, 5, 678000, time.UTC)
		w.entry(at, true, "MESSAGE=before the collector started", "SYSLOG_IDENTIFIER=sshd", "_PID=1")

		j, err := openJournal(path, false)
		if err != nil {
			t.Fatal(err)
		}
		if got := readJournal(t, j); len(got) != 0 {
			t.Fatalf("compact %v: entries from before it was opened: %+v", compact, got)
		}
		w.entry(at, true, "_PID=2", "MESSAGE=Accepted publickey for root from 203.0.113.5 port 1 ssh2", "PRIORITY=6", "SYSLOG_IDENTIFIER=sshd", "_COMM=sshd")
		w.entry(at.Add(time.Second), true, "SYSLOG_IDENTIFIER=cron", "MESSAGE=job")
		w.entry(at, true, "MESSAGE=no identifier")
		w.entry(at, true, "!MESSAGE=compressed", "SYSLOG_IDENTIFIER=sshd")
		w.entry(at, true, "SYSLOG_IDENTIFIER=sshd", "MESSAGE="+string(make([]byte, maxFieldBytes+1)))
		got := readJournal(t, j)
		if len(got) != 2 || got[0].ident != "sshd" || got[0].msg != "Accepted publickey for root from 203.0.113.5 port 1 ssh2" || !got[0].at.Equal(at) || got[1].ident != "cron" || !got[1].at.Equal(at.Add(time.Second)) {
			t.Fatalf("compact %v: %+v", compact, got)
		}
		if got := readJournal(t, j); len(got) != 0 {
			t.Fatalf("compact %v: read twice: %+v", compact, got)
		}

		// An entry journald has appended and not yet counted waits for the next reading; nothing after it
		// is read before it.
		w.entry(at, false, "SYSLOG_IDENTIFIER=su", "MESSAGE=half written")
		if got := readJournal(t, j); len(got) != 0 {
			t.Fatalf("compact %v: an entry not yet counted: %+v", compact, got)
		}
		w.count()
		w.entry(at, true, "SYSLOG_IDENTIFIER=sudo", "MESSAGE=next")
		if got := readJournal(t, j); len(got) != 2 || got[0].msg != "half written" || got[1].msg != "next" {
			t.Fatalf("compact %v: %+v", compact, got)
		}

		// A broken entry stops the reading only maxStuck times.
		w.seq += 1000
		w.entry(at, false, "SYSLOG_IDENTIFIER=su", "MESSAGE=never counted")
		w.seq -= 1001 // journald goes on as if it had not been
		w.entry(at, true, "SYSLOG_IDENTIFIER=su", "MESSAGE=after the broken one")
		for range maxStuck {
			if got := readJournal(t, j); len(got) != 0 {
				t.Fatalf("compact %v: %+v", compact, got)
			}
		}
		if got := readJournal(t, j); len(got) != 1 || got[0].msg != "after the broken one" {
			t.Fatalf("compact %v: past a broken entry: %+v", compact, got)
		}
		j.close()

		all, err := openJournal(path, true)
		if err != nil {
			t.Fatal(err)
		}
		if got := readJournal(t, all); len(got) != 5 || got[0].msg != "before the collector started" {
			t.Fatalf("compact %v: from the start: %+v", compact, got)
		}
		all.close()
	}
	if _, err := openJournal(filepath.Join(t.TempDir(), "none"), false); err == nil {
		t.Fatal("a missing file opens")
	}
	bad := filepath.Join(t.TempDir(), "bad.journal")
	if err := os.WriteFile(bad, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openJournal(bad, false); err == nil {
		t.Fatal("a file that is no journal opens")
	}
}

// TestLoginsFromTheJournal: the journal is preferred to the auth log, found under a machine's
// directory, and followed into the file journald starts when it rotates.
func TestLoginsFromTheJournal(t *testing.T) {
	dir := t.TempDir()
	machine := filepath.Join(dir, "journal", "0123456789abcdef0123456789abcdef")
	if err := os.MkdirAll(machine, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(machine, "system.journal")
	w := newJournalFile(t, path, true)
	at := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	w.entry(at, true, "SYSLOG_IDENTIFIER=sshd", "MESSAGE=Accepted password for old from 203.0.113.1 port 1 ssh2")
	log := filepath.Join(dir, "auth.log")
	appendTo(t, log, "")

	s := &sink{}
	c := &Collector{JournalDirs: []string{filepath.Join(dir, "none"), filepath.Join(dir, "journal")}, AuthLogs: []string{log}, Emit: s.emit, Poll: 5 * time.Millisecond}
	c.Apply(context.Background(), &targets.Security{Logins: true})
	defer c.Stop()
	waitStatus(t, c, KindLogins, "journal")
	time.Sleep(20 * time.Millisecond)
	w.entry(at, true, "SYSLOG_IDENTIFIER=sshd", "MESSAGE=Failed password for invalid user admin from 203.0.113.9 port 2 ssh2")
	got := s.wait(t, 1)
	if got[0].Result != "failed" || got[0].User != "admin" || !got[0].At.Equal(at) || got[0].Kind != targets.EventLogin {
		t.Fatalf("got %+v", got)
	}

	// journald renames the full file and starts another: the last entry of the old one and the first of
	// the new one are both read.
	w.entry(at, true, "SYSLOG_IDENTIFIER=sudo", "MESSAGE=pam_unix(sudo:session): session opened for user root(uid=0) by alice(uid=1000)")
	if err := os.Rename(path, filepath.Join(machine, "system@0001.journal")); err != nil {
		t.Fatal(err)
	}
	next := newJournalFile(t, path, false)
	next.entry(at.Add(time.Minute), true, "SYSLOG_IDENTIFIER=sshd", "MESSAGE=Accepted publickey for root from 203.0.113.5 port 3 ssh2")
	got = s.wait(t, 2)
	if got[0].Service != "sudo" || got[1].User != "root" || !got[1].At.Equal(at.Add(time.Minute)) {
		t.Fatalf("got %+v", got)
	}
}
