package sshgate

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/openlinkos/beacon/internal/metrics"
	"github.com/openlinkos/beacon/internal/store"
)

// launcher starts an interactive shell for a session with a terminal. With bash, it marks the prompt,
// the start of each command with the command line (from the history, which is why HISTCONTROL is
// cleared) and its end with the exit status (OSC 133, as terminals' shell integration does), after
// reading the login files as a login shell would; without bash, it starts the user's shell. It is run
// by the user's login shell, so it is plain POSIX sh. The marks need PS0, from bash 4.4: an older bash
// (bash 4.2 of RHEL 7, 3.2 of macOS) marks nothing, so that its typed lines are recorded as any other
// shell's are, rather than a prompt with no command ever marked.
const launcher = `if command -v bash >/dev/null 2>&1 && f=$(mktemp 2>/dev/null); then
cat > "$f" <<'BEACON_RC'
rm -f -- "$BEACON_RC"; unset BEACON_RC
if [ -f /etc/profile ]; then . /etc/profile; fi
if [ -f ~/.bash_profile ]; then . ~/.bash_profile
elif [ -f ~/.bash_login ]; then . ~/.bash_login
elif [ -f ~/.profile ]; then . ~/.profile
fi
if [ "${BASH_VERSINFO[0]}" -gt 4 ] || { [ "${BASH_VERSINFO[0]}" -eq 4 ] && [ "${BASH_VERSINFO[1]}" -ge 4 ]; }; then
HISTCONTROL=
__beacon_prompt() { printf '\033]133;D;%s\007\033]133;A\007' "$?"; }
__beacon_command() { local c; c=$(HISTTIMEFORMAT= builtin history 1); c=${c#*[0-9]  }; c=${c//$'\a'/}; c=${c//$'\e'/}; printf '\033]133;C;%s\007' "$c"; }
PROMPT_COMMAND="__beacon_prompt${PROMPT_COMMAND:+;$PROMPT_COMMAND}"
PS1="$PS1"'\[\033]133;B\007\]'
PS0='$(__beacon_command)'"${PS0:-}"
fi
BEACON_RC
BEACON_RC=$f exec bash --noprofile --rcfile "$f" -i
fi
exec "${SHELL:-/bin/sh}" -l`

// session is one session on a machine, through the SSH channel or a tool: it records what passes and
// files the result.
type session struct {
	g          *Gate
	rec        store.SessionRecord
	cols, rows int
	pty        bool

	// stop closes the session when its recording is full or its file failed, and tells the agent why
	// (ErrRecordingLimit or ErrRecordingFailed); set before it starts. terminate closes it when a person
	// ends it (live.go), and notify tells whoever is on its terminal something; either may be nil.
	stop      func(why error)
	terminate func()
	notify    func(msg string)
	// lockNote tells a frontend that shows the session (the console's terminal) that it was locked (the
	// lock) or unlocked (nil); may be nil.
	lockNote func(*SessionLock)
	// who is the actor whose session it is, for the command records of its shell.
	who Actor
	// lockOps lets one lock or unlock (live.go) at a time tell the user and the record, in order; what
	// passes through the session never waits for it.
	lockOps sync.Mutex
	// typing passes one typist's input at a time to the command rules, the recording and the machine, in
	// that order: the session's own user's, and that of whoever joined it through a share (share.go).
	typing sync.Mutex
	// peopleNote tells a frontend that shows the session (the console's terminal) who joined it through
	// a share, whenever that changes; may be nil.
	peopleNote func([]Participant)

	mu         sync.Mutex
	started    bool
	finished   bool
	stopped    string // closed by Beacon, and why: store.StoppedRecordingLimit, StoppedRecordingFailed, StoppedTerminated
	stoppedBy  string
	stopReason string
	lock       *SessionLock // who locked the session (live.go); nil while it runs
	lockKey    string       // the principal that locked it
	cast       *recorder
	shell      *shellLog
	// write passes typed input to the machine once it takes it (nil before), and screen checks a
	// terminal's lines against the command rules (nil without a shell on a terminal): typeIn uses both.
	write  func([]byte) error
	screen *lineScreen
	// hide tells what is typed at a Telnet device's password prompt, which is neither recorded nor
	// screened, and writeHidden passes it to the device (telnet.go); both nil over SSH. lines has the
	// transcript take each line entered as a command, for a shell that prints no marks (a Telnet
	// device's); set before start.
	hide        *telnetSecrets
	writeHidden func([]byte) error
	lines       bool
	// ran are the lines a command typed at a Telnet device's prompt, each with its output (telnet_run.go):
	// the transcript's commands of a session without a shell.
	ran []Command
	// typist is whose input the recording took last: none for the session's own user, else the name of
	// a participant (share.go); joined lists who joined through a share, for the record.
	typist  string
	joined  []store.SessionParticipant
	stdin   strings.Builder
	stdout  strings.Builder
	stderr  strings.Builder
	cut     bool
	in, out atomic.Int64
}

// newSession makes a session on m, as admitted: its User is the account signed in as. Its record names
// the gateway m is reached through, if any.
func (g *Gate) newSession(who Actor, m store.Machine, id string) *session {
	return &session{g: g, who: who, rec: store.SessionRecord{ID: id, Agent: who.Name, Principal: who.Key, Credential: who.Cred,
		Via: who.Via, Machine: m.Name, Account: m.User, MachineRegistration: m.Registration(), Critical: m.Critical, Gateway: m.Gateway,
		Protocol: m.Protocol, Started: g.now().UTC()}}
}

// record is the session's record as it stands.
func (s *session) record() store.SessionRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rec
}

// setDatabase keeps what was read of a forward's database protocol, for its record.
func (s *session) setDatabase(d *store.ForwardDatabase) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rec.Database = d
}

// offset is how far into the session's recording now is, in seconds.
func (s *session) offset() float64 {
	cast, _, _ := s.parts()
	return cast.offset()
}

// flag marks the session high risk when risk says so.
func (s *session) flag(risk string) {
	if risk != store.RiskHigh {
		return
	}
	s.mu.Lock()
	s.rec.Risk = store.RiskHigh
	s.mu.Unlock()
}

// start makes the local header and initial index durable before any remote operation starts.
func (s *session) start(kind, command string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return nil
	}
	rec := s.rec
	rec.Kind, rec.Command = kind, command
	pty := s.pty
	rec.PTY = &pty
	rec.Recording = rec.Started.Format("2006/01/02") + "/" + rec.ID
	rec.RecordingState, rec.TranscriptState = store.EvidenceCapturing, store.EvidenceMetadataOnly
	if metadataOnlyRecording(kind) {
		rec.RecordingState = store.EvidenceMetadataOnly
	}
	if commandKind(kind) || (kind == "shell" && pty) {
		rec.TranscriptState = store.EvidenceCapturing
	}

	cols, rows := s.cols, s.rows
	if cols <= 0 || rows <= 0 {
		cols, rows = 120, 40
	}
	w, err := createEvidence(s.g.d.Files, rec.Recording+".cast")
	if err != nil {
		return s.startError("create recording", err)
	}
	title := fmt.Sprintf("%s on %s", rec.Agent, rec.Machine)
	if rec.Cluster != "" {
		title = fmt.Sprintf("%s in pod %s/%s on cluster %s", rec.Agent, rec.Namespace, rec.Pod, rec.Cluster)
	}
	if rec.Protocol == store.ProtocolTelnet {
		title += " over Telnet"
	}
	if rec.Gateway != "" {
		title += " via gateway " + rec.Gateway
	}
	cast, err := newRecorder(w, cols, rows, command, title, s.g.now)
	if err == nil {
		err = w.Sync()
	}
	if err != nil {
		s.abandonEvidence(w)
		return s.startError("write recording header", err)
	}
	if err := s.g.d.Store.PutSession(rec); err != nil {
		s.abandonEvidence(w)
		return s.startError("store initial session record", err)
	}
	s.rec, s.cast, s.started = rec, cast, true
	if kind == "shell" && pty {
		s.shell = &shellLog{rec: s.cast, now: s.g.now, byLine: s.lines}
		s.watchShell()
	}
	s.g.goLive(s, cast)
	return nil
}

// watchShell has the shell's commands, as its integration reports them, checked by the alert rules as
// they start and recorded as they end. A command someone entered through a share is checked against
// their rules as well as the session's, and its record is theirs. s.mu is held.
func (s *session) watchShell() {
	g, who := s.g, s.who
	machine := func() store.Machine {
		m, _ := g.d.Store.Machine(s.rec.Machine)
		m.User = s.rec.Account
		return m
	}
	s.shell.started = func(cmd string, by *Actor) string {
		for _, a := range typists(who, by) {
			r, ok := g.d.Store.CommandVerdict(a.Key, machine(), cmd)
			if !ok || r.Action != store.CommandAlert {
				continue
			}
			v, _ := g.commandVerdictAsync(a, machine(), "shell", cmd, r, "", 0)
			go s.flag(v.risk)
			return v.risk
		}
		return ""
	}
	s.shell.ended = func(c Command) {
		rec := s.rec // mu is not held here: the shell's lock is
		if c.By != "" {
			rec.Agent, rec.Principal = c.By, c.byKey
		}
		go func() {
			v := verdict{risk: c.Risk}
			g.recordCommand(who, rec, "shell", c.Command, c.Offset, c.Exit, c.Ms, v)
		}()
	}
}

// typists are whose command rules a line typed into a session applies: the session's own principal's,
// and those of who typed it when that was someone else, through a share.
func typists(own Actor, by *Actor) []Actor {
	if by == nil || by.Key == own.Key {
		return []Actor{own}
	}
	return []Actor{own, *by}
}

func metadataOnlyRecording(kind string) bool {
	return kind == "sftp" || kind == "forward" || kind == KindKubePortForward
}

// commandKind reports whether a session of kind runs one command, whose stdin, stdout and stderr its
// transcript keeps: ssh host command, a file tool's, an exec or an attach in a pod.
func commandKind(kind string) bool {
	return kind == "exec" || kind == "file" || kind == KindKubeExec || kind == KindKubeAttach
}

func (s *session) startError(stage string, err error) error {
	s.g.d.Log.Error("SSH evidence unavailable at session start", "session", s.rec.ID, "stage", stage, "err", err)
	return ErrEvidenceUnavailable
}

func (s *session) abandonEvidence(w captureWriter) {
	if err := w.Abandon(); err != nil {
		s.g.d.Log.Warn("cannot discard unstarted SSH evidence", "session", s.rec.ID, "err", err)
	}
}

// locked is who locked the session, or nil.
func (s *session) locked() *SessionLock {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil {
		return nil
	}
	l := *s.lock
	return &l
}

// held reports whether the session is locked: what its user types is dropped, and what the machine
// prints is recorded but not passed on.
func (s *session) held() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lock != nil
}

// parts returns the recording, the shell's log and the kind, which start sets on another goroutine.
func (s *session) parts() (*recorder, *shellLog, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cast, s.shell, s.rec.Kind
}

// input takes what the agent sends: typed into a terminal, or a command's stdin. It reports whether p may
// pass to the machine: not once the recording is full or cannot be written, which closes the session, so
// that nothing reaches the machine unrecorded.
func (s *session) input(p []byte) bool { return s.inputBy(nil, p) }

// inputBy is input typed by by: the session's own user when nil, else a participant of a share. When the
// typist changes, the recording first has a marker that says whose input follows ("beacon: input from
// NAME"), so a session nobody joined records as it always did.
func (s *session) inputBy(by *Actor, p []byte) bool {
	s.mu.Lock()
	if s.finished {
		s.mu.Unlock()
		return false
	}
	if metadataOnlyRecording(s.rec.Kind) || s.rec.Kind == "" {
		s.in.Add(int64(len(p)))
		s.mu.Unlock()
		return true
	}
	ok := true
	if name := typistName(by); name != s.typist {
		label := name
		if label == "" {
			label = s.rec.Agent
		}
		if ok = s.cast.event("m", "beacon: input from "+label); ok {
			s.typist = name
		}
	}
	ok = ok && s.cast.event("i", string(p))
	if ok {
		s.in.Add(int64(len(p)))
		if s.shell != nil {
			s.shell.inputBy(p, by)
		} else if commandKind(s.rec.Kind) { // the transcript keeps a command's stdin
			s.keep(&s.stdin, p)
		}
	}
	s.mu.Unlock()
	if !ok {
		s.halt()
	}
	return ok
}

// typistName is the name a typist goes by in the recording: none for the session's own user.
func typistName(by *Actor) string {
	if by == nil {
		return ""
	}
	return by.Name
}

// typist is someone typing into a session's terminal through a share (share.go): who, and how to tell
// them something on their screen.
type typist struct {
	who  Actor
	tell func(msg string)
}

// typeIn passes what was typed into the session's terminal to the machine, by its own user (by nil) or
// by a participant: dropped while the session is locked, screened by the command rules, recorded, then
// written. What is typed at a Telnet device's password prompt (hide) is written without being screened
// or recorded: the recording says only that input was hidden. One typist's input goes through at a
// time, in order. It reports false once the session takes no more: its recording failed, or the
// machine's side of it closed.
func (s *session) typeIn(by *typist, p []byte) bool {
	s.typing.Lock()
	defer s.typing.Unlock()
	if s.held() { // locked: what is typed is dropped, not kept for later
		return true
	}
	s.mu.Lock()
	screen, write, hide, writeHidden := s.screen, s.write, s.hide, s.writeHidden
	s.mu.Unlock()
	if write == nil { // the machine takes no input yet
		return true
	}
	var who *Actor
	if by != nil {
		who = &by.who
	}
	for len(p) > 0 {
		part, hidden, first := p, false, false
		if hide != nil { // a line at a time, each hidden or not
			var n int
			n, hidden, first = hide.next(p)
			part = p[:n]
		}
		p = p[len(part):]
		if hidden {
			if !s.hiddenInput(who, len(part), first) || writeHidden(part) != nil {
				return false
			}
			continue
		}
		if screen != nil {
			part = screen.screenAs(by, part)
		}
		if len(part) == 0 {
			continue
		}
		if !s.inputBy(who, part) || write(part) != nil {
			return false
		}
	}
	return true
}

// hiddenInput counts n bytes typed at a password prompt by by (the session's own user when nil), which
// are not recorded: the recording has a marker instead, at the start of each hidden line (first). It
// reports false once the session takes no more.
func (s *session) hiddenInput(by *Actor, n int, first bool) bool {
	s.mu.Lock()
	if s.finished {
		s.mu.Unlock()
		return false
	}
	ok := true
	if first {
		label := typistName(by)
		if label == "" {
			label = s.rec.Agent
		}
		ok = s.cast.event("m", "beacon: "+label+" typed at a password prompt; not recorded")
	}
	if ok {
		s.in.Add(int64(n))
	}
	s.mu.Unlock()
	if !ok {
		s.halt()
	}
	return ok
}

// takeInput lets typeIn write to the machine with w, a terminal's lines screened by screen (nil: none).
func (s *session) takeInput(w io.Writer, screen *lineScreen) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.screen = screen
	s.write = func(p []byte) error {
		_, err := w.Write(p)
		return err
	}
}

// stopInput ends typeIn's writing to the machine: its input side is closed.
func (s *session) stopInput() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.write = nil
}

// keep adds p to one of the transcript's texts, up to maxText. s.mu is held.
func (s *session) keep(b *strings.Builder, p []byte) {
	room := maxText - b.Len()
	if len(p) > room {
		s.cut = true
	}
	if room > 0 {
		b.Write(p[:min(len(p), room)])
	}
}

// output takes what the machine sends and returns what the agent should see (an interactive shell's
// marks removed), and whether it may: not once the recording is full, which closes the session. The
// recording keeps the bytes as the machine sent them, marks and all. While the session is locked, the
// recording, its watchers and the transcript still get what the machine sends, and the agent nothing.
func (s *session) output(p []byte, stderr bool) ([]byte, bool) {
	cast, shell, kind := s.parts()
	if metadataOnlyRecording(kind) || kind == "" {
		s.out.Add(int64(len(p)))
		return p, true
	}
	if !cast.event("o", string(p)) {
		s.halt()
		return nil, false
	}
	s.out.Add(int64(len(p)))
	if shell != nil && !stderr {
		out := shell.output(p)
		if s.held() {
			return nil, true
		}
		return out, true
	}
	s.mu.Lock()
	b := &s.stdout
	if stderr {
		b = &s.stderr
	}
	s.keep(b, p)
	held := s.lock != nil
	s.mu.Unlock()
	if held {
		return nil, true
	}
	return p, true
}

// errUnrecorded stops a copy whose next bytes were not recorded; the session says why (stopped).
var errUnrecorded = errors.New("not recorded")

// recorded turns output's verdict into an error for a copy that must stop.
func (s *session) recorded(_ []byte, ok bool) error {
	if !ok {
		return errUnrecorded
	}
	return nil
}

// halt closes a session whose recording took no more, once: because it is full, when the recording ends
// with a marker that says so, or because its file could not be written. The record says Beacon stopped it,
// and why.
func (s *session) halt() {
	s.mu.Lock()
	if s.stopped != "" {
		s.mu.Unlock()
		return
	}
	var why error
	failure := s.cast.failure()
	switch {
	case failure != nil:
		s.stopped, why = store.StoppedRecordingFailed, ErrRecordingFailed
	case s.cast.truncated():
		s.stopped, why = store.StoppedRecordingLimit, ErrRecordingLimit
	default:
		s.mu.Unlock()
		return
	}
	cast, stop, id := s.cast, s.stop, s.rec.ID
	s.mu.Unlock()
	if failure != nil {
		s.g.d.Log.Error("SSH recording could not be written; closed the session", "session", id, "err", failure)
	} else {
		cast.final("m", fmt.Sprintf("beacon: the recording reached its limit of %d MiB; Beacon closed the session", maxRecording>>20))
		s.g.d.Log.Warn("SSH session reached its recording limit; closed", "session", id, "limit_mib", maxRecording>>20)
	}
	if stop != nil {
		stop(why)
	}
}

// recordedReader passes on what the recording took and stops at the first read it did not.
type recordedReader struct {
	r io.Reader
	f func([]byte) bool
}

func (t recordedReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if n > 0 && !t.f(p[:n]) {
		return 0, errUnrecorded
	}
	return n, err
}

// subsystemKind is the kind of session a subsystem request opens: sftp, or any other subsystem, whose
// name, the client's, stays out of the kinds that the audit log, the metrics and the chat go by.
func subsystemKind(name string) string {
	if name == "sftp" {
		return "sftp"
	}
	return "subsystem"
}

// finish files the session: the transcript next to the recording, the record, the audit log, the chat.
func (s *session) finish(exit *int, reachedTarget bool) Transcript {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return Transcript{}
	}
	s.finished = true
	rec, cast, shell, cut, ran := s.rec, s.cast, s.shell, s.cut, s.ran
	raw, stderr, stdin := s.stdout.String(), s.stderr.String(), s.stdin.String()
	rec.Stopped, rec.StoppedBy, rec.StopReason = s.stopped, s.stoppedBy, s.stopReason
	rec.Ended = s.g.now().UTC()
	rec.Participants = slices.Clone(s.joined)
	for i := range rec.Participants { // whoever is still in leaves as it ends
		if rec.Participants[i].Left.IsZero() {
			rec.Participants[i].Left = rec.Ended
		}
	}
	s.mu.Unlock()
	defer s.g.endLive(rec.ID)

	rec.Exit = exit
	rec.BytesIn, rec.BytesOut = s.in.Load(), s.out.Load()
	if exit != nil && rec.RecordingState != store.EvidenceMetadataOnly {
		cast.final("x", fmt.Sprint(*exit))
	}
	if err := cast.close(); err != nil {
		rec.RecordingState = store.EvidenceUnavailable
		s.g.d.Log.Error("SSH recording could not be sealed", "session", rec.ID, "err", err)
	} else if rec.RecordingState != store.EvidenceMetadataOnly {
		rec.RecordingState = store.EvidenceComplete
		if cast.truncated() {
			rec.RecordingState = store.EvidenceTruncated
		}
	}

	t := Transcript{textTruncated: cut}
	if shell != nil {
		t.Commands, t.textTruncated = shell.done()
		t.CommandsAdvisory = len(t.Commands) > 0
		rec.Commands = len(t.Commands)
		if len(t.Commands) == 0 {
			rec.TranscriptState = store.EvidenceMetadataOnly
		}
	} else if commandKind(rec.Kind) {
		t.raw = raw
		t.Stdin, t.Stdout, t.Stderr = clean(stdin), clean(raw), clean(stderr)
		t.Commands, rec.Commands = ran, len(ran)
	}
	t.Truncated = t.textTruncated || cast.truncated()
	if rec.TranscriptState != store.EvidenceMetadataOnly {
		rec.TranscriptState = store.EvidenceComplete
		if t.textTruncated {
			rec.TranscriptState = store.EvidenceTruncated
		}
		t.SessionRecord = rec
		if err := s.g.file(t); err != nil {
			rec.TranscriptState = store.EvidenceUnavailable
			s.g.d.Log.Error("SSH transcript could not be sealed", "session", rec.ID, "err", err)
		}
	}
	t.SessionRecord = rec
	s.mu.Lock()
	s.rec = rec
	s.mu.Unlock()
	if err := s.g.d.Store.PutSession(rec); err != nil {
		s.g.d.Log.Error("session record was not stored", "session", rec.ID, "err", err)
	}
	action := "ssh_" + rec.Kind
	if rec.Cluster != "" { // in a pod: kube_exec, kube_attach or kube_port_forward
		action = rec.Kind
	}
	if rec.Protocol == store.ProtocolTelnet {
		action = "telnet_" + rec.Kind
	}
	if !reachedTarget {
		action += "_refused"
	}
	_ = s.g.d.Store.Audit(store.AuditEntry{Actor: rec.Agent, Via: rec.Via, Action: action, Target: rec.Machine,
		Detail: short(rec.Command, 200)})
	if s.g.d.Metrics != nil {
		s.g.d.Metrics.Inc("beacon_ssh_sessions_total", "Sessions on machines through the SSH channel, by kind and how they came",
			metrics.Labels("kind", rec.Kind, "via", rec.Via))
	}
	if reachedTarget {
		s.g.echo.add(rec)
	}
	return t
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// relay copies src to dst through f, which may change what passes, or stop it.
func relay(dst io.Writer, src io.Reader, f func([]byte) ([]byte, bool)) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			out, ok := f(buf[:n])
			if !ok {
				return
			}
			if len(out) > 0 {
				if _, werr := dst.Write(out); werr != nil {
					return
				}
			}
		}
		if err != nil {
			return
		}
	}
}
