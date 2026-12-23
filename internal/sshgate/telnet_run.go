package sshgate

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// Commands on a Telnet device, as run_command and jobs run them. A device has no shell to start a command
// in and reports no exit status: Beacon signs in (telnet_login.go), types each line of the command at the
// device's prompt in turn, and takes what the device prints until its shell prompt comes back as the
// line's output, without the device's echo of the line and without the prompt. A pager (--More--) is
// answered with a space. The session is recorded as any is: the recording has all the device printed,
// each line marked where it was typed, and the transcript each line with its output, as a shell's
// commands are. A line whose prompt does not come back before the timeout ends the run (timed out),
// with what the device printed so far.

// The terminal a command runs in: wide, so that the device wraps no line, and tall, so that it pages
// little. Clamped as any terminal's size is (clampTermSize).
const (
	runCols = 500
	runRows = 200
)

// TelnetNoExit is what a command's result says on a Telnet device, which reports no exit status.
const TelnetNoExit = "a Telnet device reports no exit status: read the output"

// pagerRe is a pager's prompt at the end of what a device printed: --More--, -- More --, ---(more)---,
// <--- More --->, and the like.
var pagerRe = regexp.MustCompile(`(?i)(-{2,}|<-+)\s*\(?more\b[^\n]*$`)

// telnetLines are the lines of a command, as Beacon types them at a device's prompt: each line that is
// not blank, without its trailing carriage return.
func telnetLines(command string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(command, "\r\n", "\n"), "\n") {
		if l = strings.TrimRight(l, "\r"); strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// telnetRun is execute on a Telnet device: one recorded session that signs in and types the command's
// lines at the prompt in turn. It reports whether it timed out. Its transcript's Stdout is what the lines
// printed, and its Commands each line with its output; it has no exit status.
func (g *Gate) telnetRun(ctx context.Context, who Actor, m store.Machine, x run) (Transcript, bool, error) {
	if err := g.requireLeader(); err != nil {
		return Transcript{}, false, err
	}
	conn := newID(g.now())
	ctx, cancel := context.WithTimeout(ctx, x.timeout)
	defer cancel()
	var ended atomic.Bool // closed by the channel: access ended, or the recording is full
	stop := func() { ended.Store(true); cancel() }
	untrack := g.track(stop, who, m.Name, &m)
	defer untrack()
	if err := g.stillCheck(who, m); err != nil {
		return Transcript{}, false, err
	}
	login, err := g.telnetLoginFor(m)
	if err != nil {
		return Transcript{}, false, err
	}
	nc, err := g.reachTelnet(ctx, m, who, conn)
	if err != nil {
		if ended.Load() {
			return Transcript{}, false, g.endedError(who, m)
		}
		return Transcript{}, false, err
	}
	defer func() { _ = nc.Close() }()
	closeOnEnd := context.AfterFunc(ctx, func() { _ = nc.Close() })
	defer closeOnEnd()

	s := g.newSession(who, m, conn+"-1")
	s.rec.Job, s.recordAs = x.job, x.recordKind()
	s.cols, s.rows = clampTermSize(runCols, runRows)
	s.stop = func(error) { stop() }
	s.terminate = func() { stop() }
	if err := s.start(x.kind, x.label); err != nil {
		return Transcript{}, false, err
	}
	if x.started != nil {
		x.started(s.rec.ID)
	}
	tc := newTelnetConn(nc, s.cols, s.rows, func() { g.answered(m) })
	defer tc.close()
	out := readDevice(tc, login.scrubbed())
	defer out.stop()
	show := func(b []byte) error { return s.recorded(s.output(b, false)) }
	if err := tc.offer(); err != nil {
		err = fmt.Errorf("%w: %s: %v", ErrTelnetUnreachable, where(m), err) //nolint:errorlint // one wrapped error is enough
		t := s.finish(nil, false)
		g.recordNotRun(who, t.SessionRecord, x.recordKind(), err)
		return Transcript{}, false, err
	}

	var cmds []Command
	timedOut := false
	signErr := g.signIn(m, s, tc, out, show, login)
	if signErr == nil {
		for _, line := range telnetLines(x.command) {
			c, done := s.telnetLine(ctx, tc, out, show, login, line)
			cmds = append(cmds, c)
			if x.tap != nil && c.Output != "" {
				x.tap([]byte(c.Output+"\n"), false)
			}
			if !done {
				timedOut = pastDeadline(ctx) && !ended.Load()
				break
			}
		}
	}
	timedOut = timedOut || signErr != nil && pastDeadline(ctx) && !ended.Load()
	s.ranLines(cmds)
	_ = nc.Close()
	t := s.finish(nil, true)
	switch {
	case t.Stopped == store.StoppedRecordingLimit:
		return t, false, fmt.Errorf("%w (%d MiB) in session %s; limit what the command prints", ErrRecordingLimit, maxRecording>>20, t.ID)
	case t.Stopped == store.StoppedRecordingFailed:
		return t, false, fmt.Errorf("%w in session %s", ErrRecordingFailed, t.ID)
	case t.Stopped == store.StoppedTerminated:
		return t, false, fmt.Errorf("%w: %s ended session %s: %s", ErrTerminated, t.StoppedBy, t.ID, t.StopReason)
	case ended.Load():
		return t, false, g.endedError(who, m)
	case signErr != nil && !timedOut:
		return t, false, signErr
	}
	return t, timedOut, nil
}

// lineOutput is what the device printed after a line entered: without the device's echo of the line,
// and, once the next prompt came (next), without its last line, that prompt.
func lineOutput(c Command, next bool) string {
	out := strings.TrimLeft(strings.TrimPrefix(clean(c.Output), c.Command), "\n")
	if next {
		if i := strings.LastIndexByte(out, '\n'); i >= 0 {
			out = out[:i]
		} else {
			out = ""
		}
	}
	return strings.TrimRight(out, " \t\n")
}

// telnetLine types line at the device's prompt and reads what it prints until the prompt comes back,
// answering a pager with a space. It returns the line as a command of the transcript, its output without
// the device's echo of it and without the prompt, and whether the prompt came back.
func (s *session) telnetLine(ctx context.Context, tc *telnetConn, out *deviceOutput, show func([]byte) error, l telnetLogin, line string) (Command, bool) {
	c := Command{Command: line, Started: s.g.now(), Offset: s.offset()}
	finish := func(done bool) (Command, bool) {
		c.Ms = s.g.now().Sub(c.Started).Milliseconds()
		c.Output = pagerRe.ReplaceAllString(lineOutput(c, done), "")
		return c, done
	}
	if !s.mark(line) {
		return finish(false)
	}
	if err := tc.write(telnetInput([]byte(line + "\r"))); err != nil {
		return finish(false)
	}
	var raw strings.Builder
	var cur deviceLine
	var settle time.Time
	for {
		var until time.Time
		if !settle.IsZero() {
			until = settle
		}
		if dl, ok := ctx.Deadline(); ok && (until.IsZero() || dl.Before(until)) {
			until = dl
		}
		b, err := out.next(until)
		if err != nil {
			return finish(false)
		}
		if b != nil {
			if show(b) != nil {
				return finish(false)
			}
			if raw.Len() < maxText {
				raw.Write(b[:min(len(b), maxText-raw.Len())])
				c.Output = raw.String()
			}
			cur.add(b)
			settle = time.Time{}
			text := cur.text()
			if cur.newline && l.prompt.MatchString(text) || pagerRe.MatchString(text) {
				settle = time.Now().Add(promptSettle)
			}
			continue
		}
		if pastDeadline(ctx) || ctx.Err() != nil {
			return finish(false)
		}
		text := cur.text()
		settle = time.Time{}
		switch {
		case pagerRe.MatchString(text):
			if tc.write([]byte(" ")) != nil {
				return finish(false)
			}
			cur.b = cur.b[:0]
		case cur.newline && l.prompt.MatchString(text):
			return finish(true)
		}
	}
}

// pastDeadline reports whether ctx's deadline has passed, even before its timer says so.
func pastDeadline(ctx context.Context) bool {
	dl, ok := ctx.Deadline()
	return errors.Is(ctx.Err(), context.DeadlineExceeded) || ok && !time.Now().Before(dl)
}

// ranLines gives the transcript of a command run on a Telnet device: each line with its output, and the
// outputs together as what the command printed.
func (s *session) ranLines(cmds []Command) {
	var outs []string
	for _, c := range cmds {
		if c.Output != "" {
			outs = append(outs, c.Output)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ran = cmds
	s.stdout.Reset()
	s.keep(&s.stdout, []byte(strings.Join(outs, "\n")))
}
