package sshgate

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/metrics"
	"github.com/openlinkos/beacon/internal/store"
)

// launcher starts an interactive shell for a session with a terminal. With bash, it marks the prompt,
// the start of each command with the command line (from the history, which is why HISTCONTROL and
// HISTIGNORE are cleared) and its end with the exit status (OSC 133, as terminals' shell integration
// does, each with aid=beacon, which tells it from the marks a shell prints of its own), after reading the
// login files as a login shell would; without bash, it starts the user's shell. It is run by the user's
// login shell, so it is plain POSIX sh. The marks need PS0, from bash 4.4: an older bash (bash 4.2 of
// RHEL 7, 3.2 of macOS) marks nothing, so that its lines are read from the screen as any other shell's
// are (screen.go), rather than a prompt with no command ever marked.
const launcher = `if command -v bash >/dev/null 2>&1 && f=$(mktemp 2>/dev/null); then
cat > "$f" <<'BEACON_RC'
rm -f -- "$BEACON_RC"; unset BEACON_RC
if [ -f /etc/profile ]; then . /etc/profile; fi
if [ -f ~/.bash_profile ]; then . ~/.bash_profile
elif [ -f ~/.bash_login ]; then . ~/.bash_login
elif [ -f ~/.profile ]; then . ~/.profile
fi
if [ "${BASH_VERSINFO[0]}" -gt 4 ] || { [ "${BASH_VERSINFO[0]}" -eq 4 ] && [ "${BASH_VERSINFO[1]}" -ge 4 ]; }; then
HISTCONTROL= HISTIGNORE=
__beacon_prompt() { printf '\033]133;D;%s;aid=beacon\007\033]133;A;aid=beacon\007' "$?"; }
__beacon_command() { local c; c=$(HISTTIMEFORMAT= builtin history 1); c=${c#*[0-9]  }; c=${c//$'\a'/}; c=${c//$'\e'/}; printf '\033]133;C;aid=beacon;%s\007' "$c"; }
PROMPT_COMMAND="__beacon_prompt${PROMPT_COMMAND:+;$PROMPT_COMMAND}"
PS1="$PS1"'\[\033]133;B;aid=beacon\007\]'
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
	// recordAs is the kind of the command record of the one command the session runs: exec, job, beacon
	// (Beacon's own, for one of its pages) or kube_exec; none for a shell, a copy and a file tool. Set
	// before it starts.
	recordAs string
	// who is the actor whose session it is, for the command records of its shell.
	who Actor
	// typing passes one typist's input at a time to the shell's log and the machine, in that order: the session's own user's, and that of whoever joined it through a share (share.go).
	typing sync.Mutex
	// peopleNote tells a frontend that shows the session (the console's terminal) who joined it through
	// a share, whenever that changes; may be nil.
	peopleNote func([]Participant)

	mu         sync.Mutex
	started    bool
	finished   bool
	stopped    string // closed by Beacon, and why: store.StoppedRecordingLimit, StoppedRecordingFailed, StoppedUnread, StoppedTerminated, StoppedInterrupted
	stoppedBy  string
	stopReason string
	cast       *recorder
	shell      *shellLog
	sent       *sentLines // of a shell without a terminal
	// commands writes the records of the shell's commands, one after another.
	commands inOrder
	// write passes typed input to the machine once it takes it (nil before): typeIn's.
	write func([]byte) error
	// hide tells what is typed at a Telnet device's password prompt, which the capture does not see, and
	// writeHidden passes it to the device (telnet.go); both nil over SSH.
	hide        *telnetSecrets
	writeHidden func([]byte) error
	// ran are the lines a command typed at a Telnet device's prompt, each with its output (telnet_run.go):
	// the transcript's commands of a session without a shell; and those sent to a shell without a terminal.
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
	// diffs counts the file diffs sealed beside the recording (addDiff).
	diffs int
	// mask takes the vault's secrets a command was given out of what is kept of it, and used are those
	// (secrets.go); set before it starts, and none for any other session.
	mask *mask.Masker
	used []store.UsedSecret
}

// newSession makes a session on m, as admitted: its User is the account signed in as. Its record names
// the gateway m is reached through, if any.
func (g *Gate) newSession(who Actor, m store.Machine, id string) *session {
	return &session{g: g, who: who, rec: store.SessionRecord{ID: id, Agent: who.Name, Principal: who.Key, Credential: who.Cred,
		Via: who.Via, Machine: m.Name, Account: m.User, MachineRegistration: m.Registration(), Critical: m.Critical, Gateway: m.Gateway,
		Protocol: m.Protocol, Started: g.now().UTC(), Run: who.Run, Reason: who.Reason, Address: who.Address}}
}

// setRun names the agent run the session is for and why (an ssh client's BEACON_RUN and BEACON_REASON),
// before it starts: its record and its records keep them.
func (s *session) setRun(run, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return
	}
	if run != "" {
		s.rec.Run, s.who.Run = run, run
	}
	if reason != "" {
		s.rec.Reason, s.who.Reason = reason, reason
	}
}

// addDiff seals a unified diff of a file the session changed beside its recording, and returns its name;
// "" when it could not be kept.
func (s *session) addDiff(diff []byte) string {
	s.mu.Lock()
	rec := s.rec
	switch {
	case !s.started || rec.Recording == "":
		s.mu.Unlock()
		return ""
	case s.finished: // its record is stored: count the diff there
		s.mu.Unlock()
		return s.g.sealDiff(rec, diff)
	}
	s.diffs++
	name := rec.DiffName(s.diffs)
	s.mu.Unlock()
	if err := writeEvidence(s.g.d.Files, name, diff); err != nil {
		s.g.d.Log.Error("file diff could not be sealed", "session", rec.ID, "err", err)
		return ""
	}
	return name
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
	if commandKind(kind) || kind == "shell" || kind == KindDatabase {
		rec.TranscriptState = store.EvidenceCapturing
	}

	cols, rows := s.cols, s.rows
	if cols <= 0 || rows <= 0 {
		cols, rows = 120, 40
	}
	w, err := s.g.d.Files.CreateStaged(rec.Recording + ".cast")
	if err != nil {
		return s.startError("create recording", err)
	}
	title := fmt.Sprintf("%s on %s", rec.Agent, rec.Machine)
	if rec.Cluster != "" {
		title = fmt.Sprintf("%s in pod %s/%s on cluster %s", rec.Agent, rec.Namespace, rec.Pod, rec.Cluster)
	}
	if db, ok := store.TargetDatabase(rec.Machine); ok {
		title = fmt.Sprintf("%s on database %s as %s", rec.Agent, db, rec.Account)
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
	if !s.g.filing.begin(rec.ID) { // Beacon is stopping: its record could not be finished
		s.abandonEvidence(w)
		return ErrEvidenceUnavailable
	}
	if err := s.g.d.Store.PutSession(rec); err != nil {
		s.g.filing.end(rec.ID)
		s.abandonEvidence(w)
		return s.startError("store initial session record", err)
	}
	s.rec, s.cast, s.started = rec, cast, true
	if pty && (kind == "shell" || commandKind(kind)) {
		s.shell = newShellLog(s.cast, s.g.now, cols, rows)
		if kind != "shell" && !aShell(command) {
			s.shell.base = command
		}
		s.watchShell()
	} else if kind == "shell" {
		s.sent = &sentLines{}
	}
	s.g.goLive(s, cast)
	return nil
}

// watchShell has the commands of the session's terminal recorded as they end. A command someone entered
// through a share has a record of theirs. s.mu is held.
func (s *session) watchShell() {
	g, who, rec := s.g, s.who, s.rec
	s.shell.ended = func(c Command) {
		s.commands.do(func() { g.writeCommand(who, enteredBy(rec, c), lineRecord(c)) })
	}
	s.shell.fault = func(v any, stack []byte) {
		g.d.Log.Error("a terminal's commands could not be followed; its session goes on", "session", rec.ID, "fault", v, "stack", string(stack))
	}
}

// enteredBy is the session's record as whoever entered c has it: someone who joined through a share is
// not the session's run.
func enteredBy(rec store.SessionRecord, c Command) store.SessionRecord {
	if c.By != "" {
		rec.Agent, rec.Principal, rec.Run, rec.Reason = c.By, c.byKey, "", ""
	}
	return rec
}

// lineRecord is the record of a line entered in a terminal.
func lineRecord(c Command) store.CommandRecord {
	return store.CommandRecord{Kind: "shell", Command: c.Command, Within: c.Within, Time: c.Started.UTC(), Offset: c.Offset, Exit: c.Exit, Ms: c.Ms}
}

// inOrder runs what it is given one after another, beside whoever gives it.
type inOrder struct {
	mu   sync.Mutex
	todo []func()
	busy bool
	wg   sync.WaitGroup
}

func (q *inOrder) do(f func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.todo = append(q.todo, f)
	if !q.busy {
		q.busy = true
		q.wg.Go(q.run)
	}
}

func (q *inOrder) run() {
	for {
		q.mu.Lock()
		if len(q.todo) == 0 {
			q.busy = false
			q.mu.Unlock()
			return
		}
		f := q.todo[0]
		q.todo = q.todo[1:]
		q.mu.Unlock()
		f()
	}
}

// wait returns once all of it has run.
func (q *inOrder) wait() { q.wg.Wait() }

// runningCommands are the commands running now in the sessions open on the channel, as their records will
// have them once they end: without a sequence number, an exit status or a duration, newest first.
func (g *Gate) runningCommands() []store.CommandRecord {
	g.live.mu.Lock()
	open := slices.Collect(maps.Values(g.live.by))
	g.live.mu.Unlock()
	var out []store.CommandRecord
	for _, ls := range open {
		if ls.session != nil {
			out = append(out, ls.session.running()...)
		}
	}
	slices.SortStableFunc(out, func(a, b store.CommandRecord) int { return b.Time.Compare(a.Time) })
	return out
}

// running are the session's commands running now: its own, and those entered in its terminal.
func (s *session) running() []store.CommandRecord {
	s.mu.Lock()
	rec, who, shell := s.rec, s.who, s.shell
	done := s.finished
	s.mu.Unlock()
	if done {
		return nil
	}
	var out []store.CommandRecord
	if s.recordAs != "" {
		out = append(out, commandRecord(who, rec, store.CommandRecord{Kind: s.recordAs, Command: rec.Command, Time: rec.Started, Secrets: s.used}))
	}
	if shell != nil {
		for _, c := range shell.running() {
			r := lineRecord(c)
			r.Ms = 0
			out = append(out, commandRecord(who, enteredBy(rec, c), r))
		}
	}
	return out
}

// resize takes the terminal's new size: recorded, then given to the screen its lines are read from. It
// reports false once the session takes no more, which ends it.
func (s *session) resize(cols, rows int) bool {
	cast, shell, _ := s.parts()
	if !cast.event("r", fmt.Sprintf("%dx%d", cols, rows)) {
		s.halt()
		return false
	}
	if shell != nil && cols > 0 && rows > 0 {
		shell.resize(cols, rows)
	}
	return true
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

// parts returns the recording, the shell's log and the kind, which start sets on another goroutine.
func (s *session) parts() (*recorder, *shellLog, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cast, s.shell, s.rec.Kind
}

// input takes what the agent sends: typed into a terminal, or a command's stdin. It reports whether p may
// pass to the machine: not once the recording is full or cannot be written, which closes the session, so
// that nothing happens on the machine unrecorded. A command's stdin is recorded; what is typed into a
// terminal is not, since only the screen tells what of it may be seen: a password was typed too.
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
	if s.pty {
		ok = ok && s.cast.takes()
	} else {
		ok = ok && s.cast.pass(streamIn, p)
	}
	if ok {
		s.in.Add(int64(len(p)))
		if s.shell != nil {
			s.shell.inputBy(p, by)
		} else if commandKind(s.rec.Kind) || s.sent != nil { // the transcript keeps a command's stdin; a terminal shows what of it may be seen
			s.keep(&s.stdin, p)
		}
		if s.sent != nil {
			s.sentCommands(s.sent.take(p))
		}
	}
	s.mu.Unlock()
	if !ok {
		s.halt()
	}
	return ok
}

// sentCommands puts the commands sent to a shell without a terminal on record as they come. When each ran,
// and what came of it, nothing says. s.mu is held.
func (s *session) sentCommands(lines []string) {
	g, who, rec := s.g, s.who, s.rec
	for _, line := range lines {
		c := Command{Command: line, Started: g.now(), Offset: s.cast.offset()}
		if len(s.ran) < maxCommands {
			s.ran = append(s.ran, c)
		} else {
			s.cut = true
		}
		s.commands.do(func() { g.writeCommand(who, rec, lineRecord(c)) })
	}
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
// by a participant: seen by the capture, then written. What is typed at a Telnet device's password prompt
// (hide) is written without. One typist's input goes through at a time, in order. It reports false once the
// session takes no more: its recording failed, or the machine's side of it closed.
func (s *session) typeIn(by *typist, p []byte) bool {
	s.typing.Lock()
	defer s.typing.Unlock()
	s.mu.Lock()
	write, hide, writeHidden := s.write, s.hide, s.writeHidden
	s.mu.Unlock()
	if write == nil { // the machine takes no input yet
		return true
	}
	var who *Actor
	if by != nil {
		who = &by.who
	}
	for len(p) > 0 {
		part, hidden := p, false
		if hide != nil { // a line at a time, each hidden or not
			var n int
			n, hidden = hide.next(p)
			part = p[:n]
		}
		p = p[len(part):]
		if hidden {
			if !s.hiddenInput(len(part)) || writeHidden(part) != nil {
				return false
			}
			continue
		}
		if !s.inputBy(who, part) || write(part) != nil {
			return false
		}
	}
	return true
}

// hiddenInput counts n bytes typed at a password prompt, which the capture does not see. It reports false
// once the session takes no more.
func (s *session) hiddenInput(n int) bool {
	s.mu.Lock()
	ok := !s.finished
	if ok {
		if ok = s.cast.takes(); ok {
			s.in.Add(int64(n))
		}
	}
	s.mu.Unlock()
	if !ok {
		s.halt()
	}
	return ok
}

// takeInput lets typeIn write to the machine with w.
func (s *session) takeInput(w io.Writer) {
	s.mu.Lock()
	defer s.mu.Unlock()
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
// recording keeps the bytes as the machine sent them, marks and all.
func (s *session) output(p []byte, stderr bool) ([]byte, bool) {
	cast, shell, kind := s.parts()
	if metadataOnlyRecording(kind) || kind == "" {
		s.out.Add(int64(len(p)))
		return p, true
	}
	stream, b := streamOut, &s.stdout
	if stderr {
		stream, b = streamErr, &s.stderr
	}
	if !cast.pass(stream, p) {
		s.halt()
		return nil, false
	}
	s.out.Add(int64(len(p)))
	shown := p
	if shell != nil && !stderr {
		if shown = shell.output(p); kind == "shell" {
			return shown, true
		}
	}
	s.mu.Lock()
	s.keep(b, p)
	if s.sent != nil {
		s.sent.said(p, stderr)
	}
	s.mu.Unlock()
	return shown, true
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
	// One that ends without an exit of its own while Beacon stops was closed by the stop, also when it had begun
	// so lately that it was not yet among those the stop marks (Gate.interrupt).
	if s.stopped == "" && exit == nil && s.g.filing.closed() {
		s.stopped = store.StoppedInterrupted
	}
	if s.sent != nil {
		s.sentCommands(s.sent.end())
	}
	rec, cast, shell, cut, ran := s.rec, s.cast, s.shell, s.cut, s.ran
	raw, stderr, stdin := s.stdout.String(), s.stderr.String(), s.stdin.String()
	rec.Stopped, rec.StoppedBy, rec.StopReason = s.stopped, s.stoppedBy, s.stopReason
	rec.Diffs = s.diffs
	rec.Ended = s.g.now().UTC()
	rec.Participants = slices.Clone(s.joined)
	for i := range rec.Participants { // whoever is still in leaves as it ends
		if rec.Participants[i].Left.IsZero() {
			rec.Participants[i].Left = rec.Ended
		}
	}
	s.mu.Unlock()
	defer s.g.endLive(rec.ID)
	defer s.g.filing.end(rec.ID)

	rec.Exit = exit
	rec.BytesIn, rec.BytesOut = s.in.Load(), s.out.Load()
	if exit != nil && rec.RecordingState != store.EvidenceMetadataOnly {
		cast.final("x", fmt.Sprint(*exit))
	}
	err := cast.close()
	ended := err != nil || cast.truncated() // before the session did
	switch {
	case err != nil && (!cast.kept || rec.RecordingState == store.EvidenceMetadataOnly):
		rec.RecordingState = store.EvidenceUnavailable
		s.g.d.Log.Error("SSH recording could not be sealed", "session", rec.ID, "err", err)
	case rec.RecordingState == store.EvidenceMetadataOnly:
	case ended:
		rec.RecordingState = store.EvidenceTruncated
	default:
		rec.RecordingState = store.EvidenceComplete
	}

	t := Transcript{textTruncated: cut, used: s.used}
	if shell != nil {
		var more bool
		t.Commands, more = shell.done()
		s.commands.wait()
		t.textTruncated = cut || more
		t.CommandsAdvisory = len(t.Commands) > 0
		rec.Commands = len(t.Commands)
		if len(t.Commands) == 0 && rec.Kind == "shell" {
			rec.TranscriptState = store.EvidenceMetadataOnly
		}
	}
	if commandKind(rec.Kind) || s.sent != nil {
		t.raw = raw
		// the machine's masked again: cleaned of a terminal's controls, a text may hold a value it did not hold before
		t.Stdin, t.Stdout, t.Stderr = clean(stdin), s.mask.String(clean(raw)), s.mask.String(clean(stderr))
		if shell == nil {
			s.commands.wait()
			t.Commands, rec.Commands = ran, len(ran)
			t.CommandsAdvisory = s.sent != nil && len(ran) > 0
		}
	} else if rec.Kind == KindDatabase { // its statements, each with what came of it
		t.Commands, rec.Commands = ran, len(ran)
		if rec.Database != nil {
			rec.Commands = rec.Database.Statements
		}
	}
	t.Truncated = t.textTruncated || ended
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
	action := sessionAction(rec)
	if !reachedTarget {
		action += "_refused"
	}
	_ = s.g.d.Store.Audit(store.AuditEntry{Actor: rec.Agent, Via: rec.Via, Action: action, Target: rec.Machine,
		Detail: short(rec.Command, 200), Run: rec.Run, Reason: rec.Reason})
	if s.g.d.Metrics != nil {
		s.g.d.Metrics.Inc("beacon_ssh_sessions_total", "Sessions on machines through the SSH channel, by kind and how they came",
			metrics.Labels("kind", rec.Kind, "via", rec.Via))
	}
	if reachedTarget {
		s.g.echo.add(rec)
	}
	return t
}

// maxCommand is how many characters of a command its record keeps.
const maxCommand = 4000

// commandText is a command as its record keeps it: its new lines and its spaces are its own (a pasted
// block, a heredoc), without the line break that ended it. Of one longer than maxCommand it has the
// beginning and the end: what a command does can stand after anything.
func commandText(s string) string {
	s = strings.TrimRight(s, "\r\n")
	if len(s) <= maxCommand || utf8.RuneCountInString(s) <= maxCommand {
		return s
	}
	return shortened(s, maxCommand/2, maxCommand/2-50)
}

// leftRe is what stands in the place of what is left out of a text.
var leftRe = regexp.MustCompile(` … \[(\d+) characters left out\] … `)

// shortened is s with head characters of its beginning and tail of its end, saying how many are left out,
// those left out of it before among them.
func shortened(s string, head, tail int) string {
	r := []rune(s)
	if len(r) <= head+tail {
		return s
	}
	mid := string(r[head : len(r)-tail])
	return fmt.Sprintf("%s … [%d characters left out] … %s", string(r[:head]), utf8.RuneCountInString(leftRe.ReplaceAllString(mid, ""))+leftOut(mid), string(r[len(r)-tail:]))
}

// leftOut is how many characters s says are left out of it.
func leftOut(s string) (n int) {
	for _, m := range leftRe.FindAllStringSubmatch(s, -1) {
		k, _ := strconv.Atoi(m[1])
		n += k
	}
	return n
}

// cutText is a text of any length: its beginning and its end, and how much there is between them.
type cutText struct {
	head, tail []byte
	left       int // characters
}

// The bytes a cutText keeps of the beginning and of the end.
const (
	cutHead = maxMark
	cutTail = 32 << 10
)

func (c *cutText) add(p []byte) {
	n := 0
	if len(c.tail) == 0 {
		n = min(max(cutHead-len(c.head), 0), len(p))
		c.head = append(c.head, p[:n]...)
	}
	c.tail = append(c.tail, p[n:]...)
	if over := len(c.tail) - cutTail; over > 0 && len(c.tail) >= 2*cutTail {
		c.drop(over)
	}
}

func (c *cutText) drop(n int) {
	for _, b := range c.tail[:n] {
		if utf8.RuneStart(b) {
			c.left++
		}
	}
	c.tail = append(c.tail[:0], c.tail[n:]...)
}

func (c *cutText) empty() bool { return len(c.head)+len(c.tail) == 0 }

func (c *cutText) String() string {
	if over := len(c.tail) - cutTail; over > 0 {
		c.drop(over)
	}
	if c.left == 0 {
		return string(c.head) + string(c.tail)
	}
	return fmt.Sprintf("%s … [%d characters left out] … %s", strings.ToValidUTF8(string(c.head), ""), c.left, strings.ToValidUTF8(string(c.tail), ""))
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
