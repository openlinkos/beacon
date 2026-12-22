package sshgate

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"math"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// What a Beacon that was killed left open. A session's record is stored as it starts and says nothing of
// an end, and its recording is a capture nobody reads until it is sealed. The next start on the same data
// ends such a session: its end is the last thing its recording has, its recording is sealed as far as it
// goes, and its record says that it was interrupted.

// errInterrupted is what the record of a command or a copy says that ran when Beacon was killed.
var errInterrupted = errors.New("interrupted: Beacon stopped while it ran")

// recoverable is a recordings store that seals what a Beacon that was killed left of a recording, and
// says whether it has it.
type recoverable interface {
	Recover(name string) (bool, error)
}

// EndInterrupted ends the sessions that were open when an earlier Beacon stopped without filing them.
// Of an HA pair each instance ends those it recorded itself: the other's recordings are not here. A
// Beacon that stops meanwhile waits for the one at hand, and leaves the rest to its next start.
func (g *Gate) EndInterrupted() {
	if g == nil {
		return
	}
	defer g.working()()
	n := 0
	for _, r := range g.d.Store.Sessions(math.MaxInt, func(r store.SessionRecord) bool { return r.Ended.IsZero() && !g.filing.has(r.ID) }) {
		if g.filing.closed() {
			break
		}
		r, open := g.d.Store.Session(r.ID) // read again: it may have ended as the list was read
		if !open || !r.Ended.IsZero() {
			continue
		}
		ended, err := g.endInterrupted(r)
		if err != nil {
			g.d.Log.Warn("a session left open could not be ended; the next start tries again", "session", r.ID, "err", err)
		} else if ended {
			n++
		}
	}
	if n > 0 {
		g.d.Log.Info("sessions that were open when Beacon stopped are ended and marked interrupted", "sessions", n)
	}
}

// endInterrupted ends session r, and reports false when another instance recorded it.
func (g *Gate) endInterrupted(r store.SessionRecord) (bool, error) {
	found := false
	if files, ok := g.d.Files.(recoverable); ok && r.Recording != "" {
		var err error
		if found, err = files.Recover(r.Recording + ".cast"); err != nil {
			return false, err
		}
	}
	if !found && g.inPair() {
		return false, nil
	}
	if t, ok := g.filedTranscript(r); ok { // it had ended, and only its record was not stored
		r = t.SessionRecord
	} else if err := g.interrupted(&r, found); err != nil {
		return false, err
	}
	if err := g.d.Store.PutSession(r); err != nil {
		return false, err
	}
	g.recordInterrupted(r)
	_ = g.d.Store.Audit(store.AuditEntry{Actor: r.Agent, Via: r.Via, Action: sessionAction(r), Target: r.Machine,
		Detail: short(r.Command, 200), Run: r.Run, Reason: r.Reason})
	return true, nil
}

// inPair reports whether this instance is one of an HA pair.
func (g *Gate) inPair() bool {
	g.leaderMu.Lock()
	defer g.leaderMu.Unlock()
	return g.leader != nil
}

// filedTranscript is the transcript session r left sealed, which holds its record as it ended.
func (g *Gate) filedTranscript(r store.SessionRecord) (Transcript, bool) {
	if r.Recording == "" || r.TranscriptState != store.EvidenceCapturing {
		return Transcript{}, false
	}
	data, err := g.d.Files.ReadFile(r.Recording + ".json")
	if err != nil {
		return Transcript{}, false
	}
	t, _, err := readTranscript(data, r)
	return t, err == nil && t.ID == r.ID && !t.Ended.IsZero()
}

// interrupted fills in how r ended, from its recording (when recorded says there is one) and from the
// commands and files on record.
func (g *Gate) interrupted(r *store.SessionRecord, recorded bool) error {
	commands, ran, err := g.d.Store.CommandRecordsOn(store.RecordFilter{Session: r.ID, Limit: maxSessionCommands}, nil)
	if err != nil {
		return err
	}
	transfers, _, err := g.d.Store.TransferRecordsOn(store.RecordFilter{Session: r.ID, Limit: maxSessionCommands}, nil)
	if err != nil {
		return err
	}
	r.Stopped, r.Ended = store.StoppedInterrupted, r.Started
	later := func(t time.Time) {
		if t.After(r.Ended) {
			r.Ended = t.UTC()
		}
	}
	for _, c := range commands {
		later(c.Time.Add(time.Duration(c.Ms) * time.Millisecond))
	}
	for _, t := range transfers {
		later(t.Time)
		for n := r.Diffs + 1; t.DiffFile != "" && n <= len(transfers); n++ { // the diffs beside its recording, for its pruning
			if t.DiffFile == r.DiffName(n) {
				r.Diffs = n
			}
		}
	}
	if r.Kind == "shell" || r.Kind == KindDatabase {
		r.Commands = ran
	}
	if r.Kind == KindDatabase && r.Database != nil {
		r.Database.Statements = ran
	}
	if recorded {
		length, in, out, err := g.captured(*r)
		if err != nil {
			return err
		}
		later(r.Started.Add(length))
		r.BytesIn, r.BytesOut = in, out
	}
	if r.RecordingState == store.EvidenceCapturing {
		r.RecordingState = store.EvidenceUnavailable
		if recorded {
			r.RecordingState = store.EvidenceTruncated
		}
	}
	if r.TranscriptState == store.EvidenceCapturing {
		r.TranscriptState = store.EvidenceUnavailable
	}
	return nil
}

// captured reads how long session r's recording is, and how much of what passed it holds.
func (g *Gate) captured(r store.SessionRecord) (length time.Duration, in, out int64, err error) {
	f, err := g.d.Files.Open(r.Recording + ".cast")
	if err != nil {
		return 0, 0, 0, err
	}
	defer func() { _ = f.Close() }()
	seconds := 0.0
	for br := bufio.NewReader(f); ; {
		line, err := br.ReadBytes('\n')
		var at float64
		var data string
		if ev, code := castEvent(line); ev != nil && json.Unmarshal(ev[0], &at) == nil && json.Unmarshal(ev[2], &data) == nil {
			seconds += at
			switch code {
			case "i":
				in += int64(len(data))
			case "o":
				out += int64(len(data))
			}
		}
		if errors.Is(err, io.EOF) {
			return time.Duration(seconds * float64(time.Second)), in, out, nil
		}
		if err != nil {
			return 0, 0, 0, err
		}
	}
}

// recordInterrupted writes the record of the command or the copy session r ran, which nobody wrote.
func (g *Gate) recordInterrupted(r store.SessionRecord) {
	kind := ""
	switch {
	case r.Kind == "exec" && classifyTransfer(r.Command).op != "":
		t := classifyTransfer(r.Command)
		if _, n, err := g.d.Store.TransferRecordsOn(store.RecordFilter{Session: r.ID, Limit: 1}, nil); err != nil || n > 0 {
			return
		}
		size := r.BytesIn
		if t.op == store.TransferDownload {
			size = r.BytesOut
		}
		g.writeTransfer(r, store.TransferRecord{Operation: t.op, Path: t.path, Size: size, Protocol: t.protocol, Time: r.Started}, errInterrupted)
		return
	case r.Kind == "exec" && r.Job != "":
		kind = "job"
	case r.Kind == "exec" && r.Command == usersCommand:
		kind = store.KindBeacon
	case r.Kind == "exec":
		kind = "exec"
	case r.Kind == KindKubeExec && r.Command != "":
		kind = KindKubeExec
	case r.Kind == KindDatabase && r.Command != "":
		kind = store.KindSQL
	default:
		return
	}
	if _, n, err := g.d.Store.CommandRecordsOn(store.RecordFilter{Session: r.ID, Limit: 1}, nil); err != nil || n > 0 {
		return
	}
	c := store.CommandRecord{Kind: kind, Command: r.Command, Exit: r.Exit, Ms: r.Ended.Sub(r.Started).Milliseconds()}
	if r.Stopped == store.StoppedInterrupted {
		c.Error = errInterrupted.Error()
	}
	g.writeCommand(Actor{Name: r.Agent, Key: r.Principal}, r, c)
}

// sessionAction is what the operation log calls session r: ssh_exec, telnet_shell, kube_exec.
func sessionAction(r store.SessionRecord) string {
	switch _, database := store.TargetDatabase(r.Machine); {
	case database:
		return "database_session"
	case r.Protocol == store.ProtocolTelnet:
		return "telnet_" + r.Kind
	case r.Cluster != "": // in a pod: kube_exec, kube_attach or kube_port_forward
		return r.Kind
	}
	return "ssh_" + r.Kind
}
