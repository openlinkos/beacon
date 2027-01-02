package hostevents

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/targets"
)

// Logins: what sshd, su and sudo write to the system's log, read from the systemd journal's own files
// (journal.go) or, on a machine that keeps none the collector can read, from the auth log that a syslog
// daemon writes. Only lines written after the collector started are read.

var (
	defaultJournalDirs = []string{"/var/log/journal", "/run/log/journal"}
	defaultAuthLogs    = []string{"/var/log/auth.log", "/var/log/secure"}
)

// sshd's own lines. An account that does not exist is logged twice when a password was tried (Invalid
// user, then Failed password for invalid user): both are failed logins, as sshd counts them.
var (
	sshAccepted = regexp.MustCompile(`^Accepted (\S+) for (\S+) from (\S+) port \d+`)
	// … ssh2: ED25519-CERT SHA256:… ID … (serial 7) CA ED25519 SHA256:…
	sshCertCA  = regexp.MustCompile(` CA \S+ (SHA256:[A-Za-z0-9+/=]+)`)
	sshFailed  = regexp.MustCompile(`^Failed (\S+) for (?:invalid user )?(\S*) from (\S+) port \d+`)
	sshInvalid = regexp.MustCompile(`^Invalid user (\S*) from (\S+)(?: port \d+)?`)
	// pam_unix(su:session): session opened for user root(uid=0) by alice(uid=1000)
	pamOpened = regexp.MustCompile(`^pam_unix\((su|su-l|sudo|sudo-i):session\): session opened for user ([^\s(]+)(?:\(uid=\d+\))? by ([^\s(]*)\(uid=\d+\)`)
	// pam_unix(su:auth): authentication failure; logname=alice uid=1000 euid=0 tty=pts/1 ruser=alice rhost=  user=root
	pamFailed = regexp.MustCompile(`^pam_unix\((su|su-l|sudo|sudo-i):auth\): authentication failure;.*\bruser=(\S*).*\buser=(\S+)`)
)

// parseLogin reads one log message of the program ident (sshd, su, sudo). The user of an su or a sudo
// is who ran it, since that is who signed in; who they became is in the system's own log.
func parseLogin(ident, msg string) (targets.Event, bool) {
	e := targets.Event{Kind: targets.EventLogin}
	msg = strings.TrimSpace(msg)
	switch {
	case strings.HasPrefix(ident, "sshd"): // sshd, and sshd-session since OpenSSH 9.8
		e.Service = "sshd"
		if m := sshAccepted.FindStringSubmatch(msg); m != nil {
			e.Result, e.Method, e.User, e.Source = "accepted", m[1], m[2], m[3]
			if ca := sshCertCA.FindStringSubmatch(msg[len(m[0]):]); ca != nil {
				e.CertCA = ca[1]
			}
		} else if m := sshFailed.FindStringSubmatch(msg); m != nil {
			e.Result, e.Method, e.User, e.Source = "failed", m[1], m[2], m[3]
		} else if m := sshInvalid.FindStringSubmatch(msg); m != nil {
			e.Result, e.Method, e.User, e.Source = "failed", "none", m[1], m[2]
		} else {
			return e, false
		}
	case ident == "su" || ident == "sudo":
		e.Service = ident
		if m := pamOpened.FindStringSubmatch(msg); m != nil {
			e.Result, e.User = "accepted", m[3]
			if e.User == "" {
				e.User = m[2]
			}
		} else if m := pamFailed.FindStringSubmatch(msg); m != nil {
			e.Result, e.User = "failed", m[2]
			if e.User == "" {
				e.User = m[3]
			}
		} else {
			return e, false
		}
	default:
		return e, false
	}
	return e, true
}

// parseSyslogLine takes a line of the auth log apart: the program that wrote it and its message. The
// time is the line's own when it is written in RFC 3339, as rsyslog does now; the older form has no
// year and no zone, and such a line counts as written when it was read.
func parseSyslogLine(line string) (ident, msg string, at time.Time) {
	var rest string
	if len(line) > 20 && line[4] == '-' && line[10] == 'T' {
		stamp, r, ok := strings.Cut(line, " ")
		if !ok {
			return "", "", at
		}
		at, _ = time.Parse(time.RFC3339Nano, stamp)
		rest = r
	} else if len(line) > 16 { // "Jan  2 15:04:05 "
		rest = line[16:]
	} else {
		return "", "", at
	}
	_, rest, ok := strings.Cut(rest, " ") // the host
	if !ok {
		return "", "", at
	}
	tag, msg, ok := strings.Cut(rest, ": ")
	if !ok {
		return "", "", at
	}
	if i := strings.IndexByte(tag, '['); i >= 0 {
		tag = tag[:i]
	}
	return tag, msg, at
}

func (c *Collector) poll() time.Duration {
	if c.Poll > 0 {
		return c.Poll
	}
	return time.Second
}

// runLogins follows the journal, or else the auth log, until ctx ends. While there is neither it says
// so once and looks again every minute: a machine may get its journal later.
func (c *Collector) runLogins(ctx context.Context) {
	dirs, logs := c.JournalDirs, c.AuthLogs
	if dirs == nil {
		dirs = defaultJournalDirs
	}
	if logs == nil {
		logs = defaultAuthLogs
	}
	for ctx.Err() == nil {
		path, jerr := findJournal(dirs)
		if jerr == nil {
			var j *journal
			if j, jerr = openJournal(path, false); jerr == nil {
				c.setStatus(KindLogins, "journal", true, false, "collecting logins from the journal", "file", path)
				jerr = c.followJournal(ctx, j, path)
				if ctx.Err() != nil {
					return
				}
			}
		}
		var lerr error
		for _, p := range logs {
			var f *os.File
			if f, lerr = os.Open(p); lerr == nil { //nolint:gosec // the system's log
				c.setStatus(KindLogins, "authlog", true, false, "collecting logins from the auth log", "file", p)
				lerr = c.followLog(ctx, f, p)
				if ctx.Err() != nil {
					return
				}
				break
			}
		}
		c.setStatus(KindLogins, "none", false, false,
			"cannot collect logins: no journal file and no auth log this account may read; the unit gives the collector CAP_DAC_READ_SEARCH for them",
			"journal", errText(jerr), "authlog", errText(lerr))
		select {
		case <-ctx.Done():
			return
		case <-time.After(60 * c.poll()):
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// followJournal reads the journal's new entries until ctx ends or the file fails; when journald starts a
// new file it moves to that one.
func (c *Collector) followJournal(ctx context.Context, j *journal, path string) error {
	defer func() { j.close() }()
	t := time.NewTicker(c.poll())
	defer t.Stop()
	for {
		if err := j.read(c.journalEntry); err != nil {
			return err
		}
		if !j.current(path) { // rotated: what was left in the old file is read, now the new one from its start
			next, err := openJournal(path, true)
			if err != nil {
				return err
			}
			j.close()
			j = next
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

func (c *Collector) journalEntry(ident, msg string, at time.Time) {
	if e, ok := parseLogin(ident, msg); ok {
		e.At = at
		c.emit(e)
	}
}

// followLog reads the lines appended to the auth log until ctx ends or the file fails; when the log is
// rotated it moves to the new file.
func (c *Collector) followLog(ctx context.Context, f *os.File, path string) error {
	defer func() { _ = f.Close() }()
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	r := bufio.NewReaderSize(f, 16<<10)
	t := time.NewTicker(c.poll())
	defer t.Stop()
	var part string
	for {
		for {
			line, err := r.ReadString('\n')
			if err != nil { // the end for now, perhaps in the middle of a line
				part += line
				if !errors.Is(err, io.EOF) {
					return err
				}
				break
			}
			line, part = part+line, ""
			if len(line) > 4<<10 {
				continue
			}
			if ident, msg, at := parseSyslogLine(strings.TrimRight(line, "\r\n")); ident != "" {
				if e, ok := parseLogin(ident, msg); ok {
					e.At = at
					c.emit(e)
				}
			}
		}
		if len(part) > 4<<10 {
			part = ""
		}
		if now, err := os.Stat(path); err == nil {
			if cur, err := f.Stat(); err == nil && !os.SameFile(now, cur) {
				next, err := os.Open(path) //nolint:gosec // the system's log
				if err != nil {
					return err
				}
				_ = f.Close()
				f, part = next, ""
				r.Reset(f)
				continue
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}
