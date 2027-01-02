package sshgate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
)

// The tools behave like an agent's own: run a command, read a file with line numbers, write a file,
// replace an exact string in one. Each call is a session of its own, recorded like any other.

const (
	defaultTimeout = 2 * time.Minute
	maxTimeout     = 10 * time.Minute
	maxToolText    = 30000 // characters of each stream a tool returns; the transcript keeps more
	maxFile        = 1 << 20
	defaultLines   = 2000
)

// quote makes s one word for a POSIX shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// script runs a shell script with arguments, whatever the login shell of the machine's user is.
func script(body string, args ...string) string {
	q := make([]string, 0, len(args))
	for _, a := range args {
		q = append(q, quote(a))
	}
	return "sh -c " + quote(body) + " beacon " + strings.Join(q, " ")
}

// writerFunc takes what a command prints; an error stops the copy.
type writerFunc func([]byte) error

func (f writerFunc) Write(p []byte) (int, error) {
	if err := f(p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// run is one call of a tool on a machine: what the record calls it (Kind, Label: the command itself, or
// "read /etc/hosts" for a file tool), the command, its stdin, how long it may run, and optionally where
// its output goes as it comes (a job's), the job it is for, and whether it is one Beacon runs for one of
// its own pages rather than because someone gave it.
type run struct {
	kind, label, command string
	stdin                []byte
	timeout              time.Duration
	tap                  func(p []byte, stderr bool)
	job                  string
	beacon               bool
	started              func(session string)
	secrets              *lending           // the vault's secrets it is given (secrets.go)
	masked               func(*mask.Masker) // told what masks a command's secrets, before it starts
}

// recordKind is the kind of the command record a run has: job for a job's, beacon for Beacon's own, exec
// for any other command, none for a file tool.
func (x run) recordKind() string {
	switch {
	case x.kind != "exec":
		return ""
	case x.job != "":
		return "job"
	case x.beacon:
		return store.KindBeacon
	}
	return "exec"
}

// execute runs a tool's command on the machine (its User the account to sign in as) as one recorded
// session and returns its transcript. A command still running at the timeout is sent SIGKILL and
// abandoned; its transcript has no exit status. So is one whose access ends while it runs (the pause
// switch, a revocation, a rule changed, the machine changed, this instance lost the channel), one someone
// terminates, and one whose recording reaches its cap; each returns an error saying so, with the session
// filed as far as it went.
func (g *Gate) execute(ctx context.Context, who Actor, m store.Machine, x run) (Transcript, bool, error) {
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
	// Read access again now that it is tracked: a pause or a revocation that came after the caller's
	// check closes it from here on, and one that came before is seen here. An edit's write, a call of
	// its own, is checked again this way after its read.
	if err := g.stillCheck(who, m); err != nil {
		return Transcript{}, false, err
	}
	cl, err := g.dial(ctx, m, who, conn)
	if err != nil {
		if ended.Load() {
			return Transcript{}, false, g.endedError(who, m)
		}
		return Transcript{}, false, err
	}
	defer func() { _ = cl.Close() }()
	sess, err := cl.NewSession()
	if err != nil {
		return Transcript{}, false, fmt.Errorf("%w: %v", ErrUnreachable, err) //nolint:errorlint // one wrapped error is enough
	}
	s := g.newSession(who, m, conn+"-1")
	s.rec.Job, s.recordAs = x.job, x.recordKind()
	s.stop = func(error) { stop() }
	s.terminate = func() { stop() }
	var given placed
	kept := x.stdin
	if x.secrets != nil {
		if given, err = x.secrets.open(ctx, s); err != nil {
			_ = sess.Close()
			return Transcript{}, false, err
		}
		x.command, x.stdin, kept = given.command, given.stdin, given.kept
	}
	if err := s.start(x.kind, x.label); err != nil {
		_ = sess.Close()
		return Transcript{}, false, err
	}
	if x.started != nil {
		x.started(s.rec.ID)
	}
	out := func(p []byte, stderr bool) error {
		err := s.recorded(s.output(p, stderr))
		if err == nil && x.tap != nil {
			x.tap(p, stderr)
		}
		return err
	}
	masked := &maskedOutput{s: s, tap: x.tap}
	if x.secrets != nil {
		masked.scrub, out = x.secrets.scrub, masked.write
	}
	sess.Stdout = writerFunc(func(p []byte) error { return out(p, false) })
	sess.Stderr = writerFunc(func(p []byte) error { return out(p, true) })
	switch {
	case x.secrets != nil:
		sess.Stdin = &keptReader{data: bytes.NewReader(x.stdin), kept: kept, keep: s.input}
	case x.stdin != nil:
		sess.Stdin = recordedReader{bytes.NewReader(x.stdin), s.input}
	}
	if ctx.Err() != nil { // closed before it could start: nothing runs
		_ = sess.Close()
		why := ctx.Err()
		if ended.Load() {
			why = g.endedError(who, m)
		}
		t := s.finish(nil, false)
		if kind := x.recordKind(); kind != "" {
			g.recordNotRun(who, t.SessionRecord, kind, why)
		}
		return Transcript{}, false, why
	}
	done := make(chan error, 1)
	go func() {
		over := func() {}
		if given.guard != "" {
			over = guardFiles(cl, given.guard)
		}
		err := sess.Start(x.command)
		if err == nil {
			if err = sess.Wait(); errors.Is(err, io.EOF) { // it ended well, before all of its standard input was sent
				err = nil
			}
			if err == nil || errors.As(err, new(*ssh.ExitError)) { // it removed its files itself
				over()
			}
		}
		done <- err
	}()
	timedOut, left := false, false
	select {
	case err = <-done:
	case <-ctx.Done():
		timedOut = true
		_ = sess.Signal(ssh.SIGKILL)
		left = given.cleanup != "" && !removeLent(cl, given.cleanup)
		_ = cl.Close()
		err = <-done
	}
	if x.secrets != nil { // what is held back until a secret could be told from it
		_ = masked.end()
	}
	var exit *int
	var ee *ssh.ExitError
	switch {
	case timedOut:
	case err == nil:
		n := 0
		exit = &n
	case errors.As(err, &ee):
		n := ee.ExitStatus()
		exit = &n
	}
	t := s.finish(exit, true)
	// what is said of the file of a secret goes with the error, where there is one: that is all there is then
	noted := func(err error) error { return err }
	if left = left || given.cleanup != "" && !timedOut && exit == nil; left {
		t.note = secretFileLeft(given.dir)
		noted = func(err error) error { return fmt.Errorf("%w; %s", err, t.note) }
		g.d.Log.WarnContext(ctx, "the file of a secret could not be removed from a machine", "machine", m.Name, "session", t.ID)
	}
	switch {
	case t.Stopped == store.StoppedRecordingLimit:
		return t, false, noted(fmt.Errorf("%w (%d MiB) in session %s; limit what the command prints (head, tail, grep), or copy larger files with scp or sftp",
			ErrRecordingLimit, maxRecording>>20, t.ID))
	case t.Stopped == store.StoppedRecordingFailed:
		return t, false, noted(fmt.Errorf("%w in session %s", ErrRecordingFailed, t.ID))
	case t.Stopped == store.StoppedTerminated:
		return t, false, noted(fmt.Errorf("%w: %s ended session %s: %s", ErrTerminated, t.StoppedBy, t.ID, t.StopReason))
	case ended.Load():
		return t, false, noted(g.endedError(who, m))
	case !timedOut && exit == nil:
		return t, false, noted(fmt.Errorf("%w: %v", ErrUnreachable, err)) //nolint:errorlint // one wrapped error is enough
	}
	return t, timedOut, nil
}

// endedError says why the channel closed work that who had open on m.
func (g *Gate) endedError(who Actor, m store.Machine) error {
	if err := g.stillCheck(who, m); err != nil {
		return err
	}
	return fmt.Errorf("%w: access to %s ended while the call ran", ErrForbidden, m.Name)
}

// cut shortens a tool's output, keeping its start and its end.
func cut(s string, t Transcript) (string, bool) {
	r := []rune(s)
	if len(r) <= maxToolText {
		return s, false
	}
	head, tail := maxToolText/3, maxToolText-maxToolText/3
	note := fmt.Sprintf("%d characters cut from this reply", len(r)-head-tail)
	if t.TranscriptState == store.EvidenceComplete || t.TranscriptState == store.EvidenceTruncated {
		note += "; get_session " + t.ID + " reads the retained transcript"
	}
	return string(r[:head]) + "\n[... " + note + " ...]\n" + string(r[len(r)-tail:]), true
}

// RunInput runs a command. Timeout is in seconds (default 120, at most 600). Account is the machine's
// account to run it as; none is the default one the access rules allow. On a Telnet device each line of
// the command is typed at its prompt in turn (telnet_run.go); it takes neither Cwd nor Stdin. Secrets are
// the vault's, for the command alone (secrets.go), which Vault gives.
type RunInput struct {
	Command string      `json:"command"`
	Cwd     string      `json:"cwd,omitempty"`
	Stdin   string      `json:"stdin,omitempty"`
	Timeout int         `json:"timeout,omitempty"`
	Account string      `json:"account,omitempty"`
	Secrets []SecretRef `json:"secrets,omitempty"`

	Vault SecretSource `json:"-"`
}

// RunResult is what a command did. ExitCode is -1 when it timed out, and null on a Telnet device, which
// reports no exit status (Note says so).
type RunResult struct {
	Machine   string `json:"machine"`
	Account   string `json:"account,omitempty"`
	ExitCode  *int   `json:"exit_code"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	TimedOut  bool   `json:"timed_out,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Ms        int64  `json:"duration_ms"`
	Session   string `json:"session"`

	RecordingState  store.EvidenceState `json:"recording_state,omitempty"`
	TranscriptState store.EvidenceState `json:"transcript_state,omitempty"`
	// Note says what the result cannot tell: on a Telnet device, the exit status; of a command cut short,
	// that a file with a secret may still be on the machine.
	Note string `json:"note,omitempty"`
}

// secretFileLeft is the note on a command with a secret in a file that was cut short, when Beacon does not know
// that the file in its directory dir is gone.
func secretFileLeft(dir string) string {
	return "the file with the secret may still be on the machine, in the directory " + dir + " of the account's runtime directory, /dev/shm or /tmp"
}

// Run runs a command on a machine, as one of its accounts, in a shell without a terminal; on a Telnet
// device, at its prompt.
func (g *Gate) Run(ctx context.Context, who Actor, machine string, in RunInput) (RunResult, error) {
	t, timedOut, err := g.runCommand(ctx, who, machine, in, run{})
	if err != nil {
		return RunResult{}, err
	}
	out := RunResult{Machine: t.Machine, Account: t.Account, ExitCode: t.Exit, TimedOut: timedOut, Truncated: t.textTruncated, Ms: t.Ended.Sub(t.Started).Milliseconds(), Session: t.ID,
		RecordingState: t.RecordingState, TranscriptState: t.TranscriptState, Note: t.note}
	switch {
	case t.Protocol == store.ProtocolTelnet:
		out.Note = TelnetNoExit
	case out.ExitCode == nil:
		n := -1
		out.ExitCode = &n
	}
	var c1, c2 bool
	out.Stdout, c1 = cut(t.Stdout, t)
	out.Stderr, c2 = cut(t.Stderr, t)
	out.Truncated = out.Truncated || c1 || c2
	return out, nil
}

// runCommand admits, runs and records a command: the work Run and the jobs share. x carries a job's tap, its ID and its record kind.
func (g *Gate) runCommand(ctx context.Context, who Actor, machine string, in RunInput, x run) (Transcript, bool, error) {
	defer g.working()()
	if strings.TrimSpace(in.Command) == "" {
		return Transcript{}, false, fmt.Errorf("%w: command is empty", ErrBadInput)
	}
	m, err := g.admitAny(who, machine, in.Account)
	if err != nil {
		return Transcript{}, false, err
	}
	if m.Telnet() && (in.Cwd != "" || in.Stdin != "") {
		return Transcript{}, false, fmt.Errorf("%w: %s is a Telnet device: each line of the command is typed at its prompt, with no working directory (cwd) and no standard input (stdin)", ErrBadInput, m.Name)
	}
	if m.Telnet() && len(in.Secrets) > 0 {
		return Transcript{}, false, fmt.Errorf("%w: %s is a Telnet device, where each line is typed and shown", ErrNoSecrets, m.Name)
	}
	timeout := defaultTimeout
	if in.Timeout > 0 {
		timeout = min(time.Duration(in.Timeout)*time.Second, maxTimeout)
	}
	cmd := in.Command
	if in.Cwd != "" {
		cmd = "cd " + quote(in.Cwd) + " && " + cmd
	}
	var stdin []byte
	if in.Stdin != "" {
		stdin = []byte(in.Stdin)
	}
	lent, err := in.commandSecrets(cmd)
	if err != nil {
		return Transcript{}, false, err
	}
	if lent != nil {
		lent.taken, x.secrets = x.masked, lent
	} else if x.secrets != nil { // a secret of Beacon's own for the command (collector.go)
		x.secrets.taken = x.masked
	}
	x.kind, x.label, x.command, x.stdin, x.timeout = "exec", in.Command, cmd, stdin, timeout
	kind := x.recordKind()
	if m.Telnet() { // each line typed is a command of its own on the record, where it starts in the recording
		x.command = in.Command
		t, timedOut, err := g.telnetRun(ctx, who, m, x)
		for _, c := range t.Commands {
			g.recordCommand(who, t.SessionRecord, kind, c.Command, c.Offset, nil, c.Ms)
		}
		if t.ID != "" && len(t.Commands) == 0 { // Beacon could not sign in, or was stopped first: no line was typed
			why := err
			if why == nil {
				why = errors.New("no prompt before the timeout")
			}
			g.recordNotRun(who, t.SessionRecord, kind, why)
		}
		return t, timedOut, err
	}
	t, timedOut, err := g.execute(ctx, who, m, x)
	if t.ID != "" {
		g.writeCommand(who, t.SessionRecord, store.CommandRecord{Kind: kind, Command: t.Command, Exit: t.Exit, Ms: t.Ended.Sub(t.Started).Milliseconds(), Secrets: t.used})
	}
	return t, timedOut, err
}

// fileError turns the exit status of a file script into an error.
func fileError(t Transcript, path string) error {
	if t.Exit == nil {
		return fmt.Errorf("%w: reading %s took too long", ErrUnreachable, path)
	}
	switch *t.Exit {
	case 0:
		return nil
	case 66:
		return fmt.Errorf("%w: %s", ErrNoFile, path)
	case 65:
		return fmt.Errorf("%w: %s", ErrNotRegular, path)
	case 67:
		return fmt.Errorf("%w: %s; run a command (od, xxd, file) to look at it", ErrBinary, path)
	case 68:
		return fmt.Errorf("%w: %s is over 1 MiB; read it in parts or edit it with a command", ErrTooLarge, path)
	case 75:
		return fmt.Errorf("%w: %s; read it again", ErrChanged, path)
	}
	return fmt.Errorf("%w: %s: %s", ErrBadInput, path, strings.TrimSpace(t.Stderr))
}

const checkFile = `f=$1
if [ ! -e "$f" ]; then echo "no such file: $f" >&2; exit 66; fi
if [ ! -f "$f" ]; then echo "not a regular file: $f" >&2; exit 65; fi
if [ "$(head -c 8000 < "$f" | tr -d -c '\000' | wc -c)" -gt 0 ]; then echo "binary file: $f" >&2; exit 67; fi
`

// FileView is part of a file, as an agent's own read tool shows it: each line numbered, a tab, the line.
type FileView struct {
	Machine    string `json:"machine"`
	Path       string `json:"path"`
	Content    string `json:"content"`
	Offset     int    `json:"offset"`
	Lines      int    `json:"lines"`
	TotalLines int    `json:"total_lines"`
	More       bool   `json:"more,omitempty"` // lines follow the last one shown
	Session    string `json:"session"`

	RecordingState  store.EvidenceState `json:"recording_state,omitempty"`
	TranscriptState store.EvidenceState `json:"transcript_state,omitempty"`
}

// ReadFile reads lines of a text file, from line offset (1 is the first), at most limit (default 2000).
// Lines longer than 2000 characters are cut.
func (g *Gate) ReadFile(ctx context.Context, who Actor, machine, path string, offset, limit int) (FileView, error) {
	defer g.working()()
	m, err := g.admit(who, machine, "")
	if err != nil {
		return FileView{}, err
	}
	if path == "" {
		return FileView{}, fmt.Errorf("%w: path is empty", ErrBadInput)
	}
	if offset <= 0 {
		offset = 1
	}
	if limit <= 0 {
		limit = defaultLines
	}
	limit = min(limit, 10000)
	body := checkFile + `awk -v a="$2" -v n="$3" 'NR>=a && NR<a+n { l=$0; if (length(l)>2000) l=substr(l,1,2000) "..."; printf "%6d\t%s\n", NR, l } END { printf "%d\n", NR > "/dev/stderr" }' < "$f"`
	t, _, err := g.execute(ctx, who, m, run{kind: "file", label: "read " + path, command: script(body, path, strconv.Itoa(offset), strconv.Itoa(limit)),
		timeout: time.Minute})
	if err != nil {
		return FileView{}, err
	}
	if err := fileError(t, path); err != nil {
		g.recordTransfer(t.SessionRecord, "download", path, 0, err)
		return FileView{}, err
	}
	g.recordTransfer(t.SessionRecord, "download", path, int64(len(t.raw)), nil)
	total, _ := strconv.Atoi(strings.TrimSpace(lastLine(t.Stderr)))
	content, _ := cut(t.Stdout, t)
	shown := strings.Count(t.Stdout, "\n")
	return FileView{Machine: m.Name, Path: path, Content: content, Offset: offset, Lines: shown, TotalLines: total,
		More: offset+shown-1 < total, Session: t.ID, RecordingState: t.RecordingState, TranscriptState: t.TranscriptState}, nil
}

func lastLine(s string) string {
	s = strings.TrimRight(s, "\n")
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// Written is what a write or an edit did.
type Written struct {
	Machine      string `json:"machine"`
	Path         string `json:"path"`
	Bytes        int    `json:"bytes"`
	Replacements int    `json:"replacements,omitempty"`
	Session      string `json:"session"`

	RecordingState  store.EvidenceState `json:"recording_state,omitempty"`
	TranscriptState store.EvidenceState `json:"transcript_state,omitempty"`
}

// writeScript writes its standard input to the file $1, making its directory if needed, after saying on
// stderr what was there before (a line beacon-before: none, other, text SIZE followed by the file on
// stdout, sha256 SIZE HASH, or large SIZE). The content is printed only when $2 is text, for a text file
// of at most 256 KiB; a file whose name says it holds secrets ($2 hash) has only its hash taken, on the
// machine, as has a larger one up to 64 MiB. With $3, what is not printed has only its size taken.
const writeScript = writeScriptTop + `cat > "$f" || exit 74`

const writeScriptTop = `f=$1
d=$(dirname -- "$f")
if [ ! -d "$d" ]; then mkdir -p -- "$d" || exit 73; fi
if [ -f "$f" ]; then
	n=$(wc -c < "$f" | tr -d ' ')
	if [ "$2" = text ] && [ "$n" -le 262144 ] && [ "$(head -c 8000 < "$f" | tr -d -c '\000' | wc -c)" -eq 0 ]; then
		echo "beacon-before text $n" >&2
		cat < "$f"
	elif [ -z "$3" ] && [ "$n" -le 67108864 ]; then
		echo "beacon-before sha256 $n $( { sha256sum < "$f" || shasum -a 256 < "$f" || openssl dgst -sha256 -r < "$f"; } 2>/dev/null | cut -c1-64)" >&2
	else
		echo "beacon-before large $n" >&2
	fi
elif [ -e "$f" ]; then
	echo "beacon-before other" >&2
else
	echo "beacon-before none" >&2
fi
`

// writeSecretScript is writeScript for content with a secret: a file that is not there yet is made for its
// account alone.
const writeSecretScript = `if [ -e "$1" ]; then new=; else new=1; fi
` + writeScriptTop + `if [ -n "$new" ]; then umask 077; fi
cat > "$f" || exit 74`

// beforeWrite reads what writeScript said was there before.
func (g *Gate) beforeWrite(t Transcript) fileChange {
	var fc fileChange
	for _, line := range strings.Split(t.Stderr, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "beacon-before" {
			continue
		}
		fc.beforeKnown, fc.existed = true, f[1] != "none"
		switch f[1] {
		case "text":
			if raw, ok := g.rawStdout(t); ok {
				fc.before, fc.beforeRead = []byte(raw), true
			} else {
				fc.beforeKnown = false
			}
		case "sha256": // its content was not read: too large, not text, or secret
			if len(f) > 3 {
				fc.beforeHash = f[3]
			}
			n := maxDiffFile + 1
			if len(f) > 2 {
				n, _ = strconv.Atoi(f[2])
			}
			fc.beforeLarge, fc.beforeBinary = n > maxDiffFile, n <= maxDiffFile
		case "large":
			n := maxDiffFile + 1
			if len(f) > 2 {
				n, _ = strconv.Atoi(f[2])
			}
			fc.beforeLarge, fc.beforeBinary = n > maxDiffFile, n <= maxDiffFile
		case "other":
			fc.beforeKnown = false
		}
		break
	}
	return fc
}

// WriteFile writes content to a file, making its directory if needed. An existing file keeps its owner
// and mode. Its transfer keeps what the file was and became (filechange.go).
func (g *Gate) WriteFile(ctx context.Context, who Actor, machine, path, content string) (Written, error) {
	return g.WriteFileWith(ctx, who, machine, WriteInput{Path: path, Content: content})
}

// WriteInput writes a file. With Secrets, each {{secret:NAME}} of the content becomes the secret of that
// name, which Vault gives; without any, the content is written as it is.
type WriteInput struct {
	Path    string       `json:"path"`
	Content string       `json:"content"`
	Secrets []SecretFill `json:"secrets,omitempty"`

	Vault SecretSource `json:"-"`
}

// WriteFileWith is WriteFile with the vault's secrets in the content: the recording, the transcript and the
// diff have their labels instead, no hash of the file is kept, and a new file is for its account alone (0600).
func (g *Gate) WriteFileWith(ctx context.Context, who Actor, machine string, in WriteInput) (Written, error) {
	path, content := in.Path, in.Content
	defer g.working()()
	m, err := g.admit(who, machine, "")
	if err != nil {
		return Written{}, err
	}
	if path == "" {
		return Written{}, fmt.Errorf("%w: path is empty", ErrBadInput)
	}
	if len(content) > maxFile {
		return Written{}, fmt.Errorf("%w: content is over 1 MiB; copy large files with scp or rsync", ErrTooLarge)
	}
	mode := "text"
	if SecretFile(path) {
		mode = "hash"
	}
	x := run{kind: "file", label: "write " + path, command: script(writeScript, path, mode), stdin: []byte(content), timeout: time.Minute}
	known, size := true, len(content)
	if len(in.Secrets) > 0 {
		if m.Telnet() {
			return Written{}, fmt.Errorf("%w: %s", ErrTelnet, m.Name)
		}
		lent, err := fileSecrets(in.Vault, content, in.Secrets)
		if err != nil {
			return Written{}, err
		}
		var earlier earlierSecrets
		if earlier, known = newEarlierSecrets(content); !known {
			mode = "hash" // the file as it was could not be told from its secrets: it stays on the machine
		}
		lent.scrub = earlier.scrub
		lent.place = func(values []SecretValue, masks *mask.Masker) (placed, error) {
			whole, shown := fill(in.Content, in.Secrets, values), slices.Clone(values)
			for i := range shown { // the values alone: what else the content says is the caller's, who knows it
				shown[i].Value = masks.String(shown[i].Value)
			}
			if size = len(whole); size > maxFile {
				return placed{}, fmt.Errorf("%w: content with its secrets is over 1 MiB", ErrTooLarge)
			}
			content = fill(in.Content, in.Secrets, shown)
			return placed{command: script(writeSecretScript, path, mode, "secrets"), stdin: []byte(whole), kept: []byte(content)}, nil
		}
		x.secrets = lent
	}
	t, _, err := g.execute(ctx, who, m, x)
	if err != nil {
		return Written{}, err
	}
	if err := fileError(t, path); err != nil {
		g.recordTransfer(t.SessionRecord, "upload", path, 0, err)
		return Written{}, err
	}
	fc := g.beforeWrite(t)
	fc.wrote([]byte(content))
	fc.masked, fc.hidden = x.secrets != nil, !known
	g.writtenTransfer(t.SessionRecord, path, int64(size), fc)
	return Written{Machine: m.Name, Path: path, Bytes: size, Session: t.ID,
		RecordingState: t.RecordingState, TranscriptState: t.TranscriptState}, nil
}

// EditInput replaces OldString with NewString in a file: exactly one occurrence, or every one with
// ReplaceAll.
type EditInput struct {
	Path       string `json:"path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all,omitempty"`
}

// EditFile edits a text file by exact replacement, as an agent's own edit tool does. It fails rather
// than overwrite a file that changed after it was read.
func (g *Gate) EditFile(ctx context.Context, who Actor, machine string, in EditInput) (Written, error) {
	defer g.working()()
	m, err := g.admit(who, machine, "")
	if err != nil {
		return Written{}, err
	}
	switch {
	case in.Path == "":
		return Written{}, fmt.Errorf("%w: path is empty", ErrBadInput)
	case in.OldString == "":
		return Written{}, fmt.Errorf("%w: old_string is empty; write the whole file with write_file", ErrBadInput)
	case in.OldString == in.NewString:
		return Written{}, fmt.Errorf("%w: old_string and new_string are the same", ErrBadInput)
	}
	read := checkFile + `if [ "$(wc -c < "$f")" -gt 1048576 ]; then exit 68; fi
cksum < "$f" >&2
cat < "$f"`
	t, _, err := g.execute(ctx, who, m, run{kind: "file", label: "read " + in.Path, command: script(read, in.Path),
		timeout: time.Minute})
	if err != nil {
		return Written{}, err
	}
	if err := fileError(t, in.Path); err != nil {
		return Written{}, err
	}
	sum := strings.TrimSpace(lastLine(t.Stderr))
	raw, ok := g.rawStdout(t)
	if !ok {
		return Written{}, fmt.Errorf("%w: %s could not be read whole", ErrTooLarge, in.Path)
	}
	n := strings.Count(raw, in.OldString)
	switch {
	case n == 0:
		return Written{}, fmt.Errorf("%w: %s", ErrNoMatch, in.Path)
	case n > 1 && !in.ReplaceAll:
		return Written{}, fmt.Errorf("%w: %d times in %s; give more context or set replace_all", ErrAmbiguous, n, in.Path)
	}
	next := strings.Replace(raw, in.OldString, in.NewString, map[bool]int{true: -1, false: 1}[in.ReplaceAll])
	write := `f=$1
if [ "$(cksum < "$f")" != "$2" ]; then echo "the file changed since it was read" >&2; exit 75; fi
cat > "$f" || exit 74`
	w, _, err := g.execute(ctx, who, m, run{kind: "file", label: "edit " + in.Path, command: script(write, in.Path, sum), stdin: []byte(next),
		timeout: time.Minute})
	if err != nil {
		return Written{}, err
	}
	if err := fileError(w, in.Path); err != nil {
		g.recordTransfer(w.SessionRecord, "upload", in.Path, 0, err)
		return Written{}, err
	}
	var fc fileChange
	fc.wrote([]byte(next))
	fc.beforeKnown, fc.existed = true, true
	if len(raw) > maxDiffFile {
		fc.beforeLarge, fc.beforeHash = true, sha256Hex([]byte(raw))
	} else {
		fc.before, fc.beforeRead = []byte(raw), true
	}
	g.writtenTransfer(w.SessionRecord, in.Path, int64(len(next)), fc)
	if !in.ReplaceAll {
		n = 1
	}
	return Written{Machine: m.Name, Path: in.Path, Bytes: len(next), Replacements: n, Session: w.ID,
		RecordingState: w.RecordingState, TranscriptState: w.TranscriptState}, nil
}

// rawStdout is a file tool's output exactly as the machine sent it (the transcript's is cleaned for
// reading, which an edit must not do).
func (g *Gate) rawStdout(t Transcript) (string, bool) {
	if t.textTruncated {
		return "", false
	}
	return t.raw, true
}
