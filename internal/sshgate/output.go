package sshgate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/store"
)

// A command's output, readable on its own: what one command record's command printed, cleaned of terminal
// codes and cut into pages, read from what the session already keeps. A command's or a job's (and a
// command in a pod's) is its sealed transcript's stdout and stderr; a line typed at a Telnet device's
// prompt, or a shell command the shell integration delimited, is the transcript's command with its
// output; any other shell command is what the recording shows from where it starts to where the
// session's next command starts. A SQL statement on a database Beacon keeps the login of has its output
// in its session's transcript: the result Beacon showed, for a statement Beacon ran, or the line saying
// what came of it, for one the caller's own client sent. A SQL statement sent through a forward to a
// machine's port has no output on record. Nothing is copied into the store: when the session's files are
// pruned, its output goes with them.

// Errors of the readers of a record's evidence.
var (
	ErrNoCommand  = errors.New("no such command record")
	ErrNoTransfer = errors.New("no such file transfer")
)

// The streams of a command's output.
const (
	StreamOutput = "output" // a shell command's, or a line's at a Telnet device: what the terminal showed
	StreamStdout = "stdout"
	StreamStderr = "stderr"
)

// Where a command's output was read from.
const (
	SourceTranscript = "transcript"
	SourceRecording  = "recording"
	SourceNone       = "none"
)

// DefaultOutputLimit and MaxOutputLimit are how many characters of output one read returns.
const (
	DefaultOutputLimit = maxToolText
	MaxOutputLimit     = 200000
)

// CommandOutput is a page of one command's output: Output holds the characters of Stream from Offset,
// Total how many there are in all, and NextOffset where the next page starts (none at the end).
// StderrChars, with stdout, says how much stderr there is to read. Truncated says Beacon's capture of it
// was cut at its limit. Note says why there is no output, or what to know of it.
type CommandOutput struct {
	Seq         uint64  `json:"seq"`
	Session     string  `json:"session"`
	Machine     string  `json:"machine"`
	Kind        string  `json:"kind"`
	Command     string  `json:"command"`
	Exit        *int    `json:"exit,omitempty"`
	Run         string  `json:"run,omitempty"`
	Reason      string  `json:"reason,omitempty"`
	Stream      string  `json:"stream"`
	Source      string  `json:"source"`
	Output      string  `json:"output"`
	Offset      int     `json:"offset"`
	Total       int     `json:"total"`
	NextOffset  *int    `json:"next_offset,omitempty"`
	StderrChars int     `json:"stderr_chars,omitempty"`
	Truncated   bool    `json:"truncated,omitempty"`
	Replay      string  `json:"replay,omitempty"`
	At          float64 `json:"at"` // where the command starts in the recording, in seconds
	Note        string  `json:"note,omitempty"`
}

// CommandOutputFor reads a page of the output of command record seq, for p, who must be able to see
// its session's detail as the session's own routes require.
func (g *Gate) CommandOutputFor(ctx context.Context, p store.Principal, seq uint64, stream string, offset, limit int) (CommandOutput, error) {
	if g == nil {
		return CommandOutput{}, ErrDisabled
	}
	c, ok := g.d.Store.CommandRecord(seq)
	if !ok {
		return CommandOutput{}, fmt.Errorf("%w: %d", ErrNoCommand, seq)
	}
	r, err := g.sessionRecordFor(p, c.Session)
	if err != nil {
		return CommandOutput{}, fmt.Errorf("%w: %d", ErrNoCommand, seq)
	}
	return g.commandOutput(ctx, c, r, stream, offset, limit, g.sessionSignIn(r.ID))
}

func (g *Gate) commandOutput(ctx context.Context, c store.CommandRecord, r store.SessionRecord, stream string, offset, limit int, replay string) (CommandOutput, error) {
	switch {
	case offset < 0:
		return CommandOutput{}, fmt.Errorf("%w: offset is 0 or more", ErrBadInput)
	case limit < 0 || limit > MaxOutputLimit:
		return CommandOutput{}, fmt.Errorf("%w: limit is 1 to %d", ErrBadInput, MaxOutputLimit)
	case stream != "" && stream != StreamOutput && stream != StreamStdout && stream != StreamStderr:
		return CommandOutput{}, fmt.Errorf("%w: stream is stdout or stderr (a command's), or output (a shell's)", ErrBadInput)
	}
	if limit == 0 {
		limit = DefaultOutputLimit
	}
	out := CommandOutput{Seq: c.Seq, Session: c.Session, Machine: c.Machine, Kind: c.Kind, Command: c.Command, Exit: c.Exit,
		Run: c.Run, Reason: c.Reason, Source: SourceNone, Offset: offset, At: c.Offset, Replay: replay}
	text, note := "", ""
	switch {
	case c.Kind == store.KindSQL && r.Kind != KindDatabase:
		out.Stream, out.Note = StreamOutput, "a SQL statement has no output on record: Beacon records the statements sent through a forward, not what the database answered"
		return out, nil
	case r.Ended.IsZero():
		out.Stream, out.Note = StreamOutput, "the session is still open: its output can be read once it ends; watch it live meanwhile"
		return out, nil
	}
	t := g.transcript(ctx, r, "")
	switch {
	case c.Kind == store.KindSQL: // a statement on a database Beacon keeps the login of
		out.Stream = StreamOutput
		tc, ok := matchCommand(t.Commands, c)
		if !ok {
			out.Note = "the session's transcript does not hold this statement (" + string(t.TranscriptState) + "; it keeps the first 1000 statements); its record stands"
			return out, nil
		}
		out.Source, text, out.Truncated = SourceTranscript, tc.Output, t.Truncated
		note = "the result as Beacon showed it, for a statement it ran; for one a client sent through the SSH channel, what came of it (rows or error, and time)"
	case len(t.Commands) > 0 && (c.Kind == "shell" || r.Protocol == store.ProtocolTelnet):
		if tc, ok := matchCommand(t.Commands, c); ok {
			out.Stream, out.Source, text = StreamOutput, SourceTranscript, tc.Output
			out.Truncated = t.Truncated
			break
		}
		fallthrough
	case c.Kind == "shell":
		out.Stream = StreamOutput
		s, cut, err := g.recordingSlice(ctx, r, c.Offset, g.nextOffset(r, c))
		if err != nil { // the answer says so: the record stands without its output
			out.Note = "the recording cannot be read now (" + string(r.RecordingState) + "); the command's record stands"
			return out, nil //nolint:nilerr // an unreadable recording is an answer, not a failed call
		}
		out.Source, text, out.Truncated = SourceRecording, s, cut || r.RecordingState == store.EvidenceTruncated
		note = "what the recording shows from where the command starts to where the session's next command starts, the next prompt included"
	default: // a command, a job's, a command in a pod
		if t.TranscriptState != store.EvidenceComplete && t.TranscriptState != store.EvidenceTruncated && t.Stdout == "" && t.Stderr == "" {
			out.Stream, out.Note = StreamStdout, "the session's transcript is unavailable ("+string(t.TranscriptState)+"); replay the recording"
			return out, nil
		}
		out.Source, out.Truncated = SourceTranscript, t.Truncated
		out.Stream = StreamStdout
		text = t.Stdout
		if stream == StreamStderr {
			out.Stream, text = StreamStderr, t.Stderr
		} else if n := utf8.RuneCountInString(t.Stderr); n > 0 {
			out.StderrChars = n
		}
	}
	if stream == StreamStderr && out.Stream != StreamStderr {
		return CommandOutput{}, fmt.Errorf("%w: a shell command has one stream, output; stderr is a command's", ErrBadInput)
	}
	out.Output, out.Total, out.NextOffset = cutPage(text, offset, limit)
	if out.Note == "" {
		out.Note = note
	}
	return out, nil
}

// cutPage cuts the characters [offset, offset+limit) of s, and says where the next page starts.
func cutPage(s string, offset, limit int) (string, int, *int) {
	r := []rune(s)
	total := len(r)
	if offset >= total {
		return "", total, nil
	}
	end := min(total, offset+limit)
	var next *int
	if end < total {
		next = &end
	}
	return string(r[offset:end]), total, next
}

// matchCommand finds the transcript's command that c records: the one starting where it does.
func matchCommand(cs []Command, c store.CommandRecord) (Command, bool) {
	for _, tc := range cs {
		if math.Abs(tc.Offset-c.Offset) < 0.002 && (tc.Command == c.Command || strings.HasPrefix(c.Command, strings.TrimSuffix(tc.Command, "…"))) {
			return tc, true
		}
	}
	for _, tc := range cs {
		if math.Abs(tc.Offset-c.Offset) < 0.002 {
			return tc, true
		}
	}
	return Command{}, false
}

// nextOffset is where the session's next command after c starts in the recording; +Inf when none does.
func (g *Gate) nextOffset(r store.SessionRecord, c store.CommandRecord) float64 {
	next := math.Inf(1)
	recs, _, err := g.d.Store.CommandRecordsOn(store.RecordFilter{Machine: r.Machine, From: r.Started, To: endOr(r.Ended), Limit: maxSessionCommands}, nil)
	if err != nil {
		return next
	}
	for _, o := range recs {
		if o.Session == r.ID && o.Seq != c.Seq && o.Offset > c.Offset && o.Offset < next {
			next = o.Offset
		}
	}
	return next
}

// recordingSlice is what the recording's output shows between from and to (seconds into it), cleaned of
// terminal codes; cut reports that it was longer than a transcript keeps of one command.
func (g *Gate) recordingSlice(ctx context.Context, r store.SessionRecord, from, to float64) (string, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	f, err := g.openRecordingFile(ctx, r)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = f.Close() }()
	var b strings.Builder
	cut := false
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), maxRecording)
	at := 0.0
	first := true
	for sc.Scan() {
		line := sc.Bytes()
		if first { // the header
			first = false
			continue
		}
		var ev []json.RawMessage
		if json.Unmarshal(line, &ev) != nil || len(ev) != 3 {
			continue
		}
		var iv float64
		var code, data string
		if json.Unmarshal(ev[0], &iv) != nil || json.Unmarshal(ev[1], &code) != nil || json.Unmarshal(ev[2], &data) != nil {
			continue
		}
		at += iv
		if at >= to {
			break
		}
		if code != "o" || at < from-0.0005 {
			continue
		}
		if b.Len()+len(data) > maxText {
			cut = true
			break
		}
		b.WriteString(data)
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.EOF) {
		return "", false, err
	}
	return strings.TrimRight(strings.TrimLeft(clean(b.String()), "\n"), " \t\n"), cut, nil
}

// FileDiff is what a file transfer kept of a file written: its hashes before and after, whether it was a
// new file, and the unified diff of the change; DiffOmitted says why there is none (store.DiffSecret:
// contents not kept).
type FileDiff struct {
	Seq          uint64    `json:"seq"`
	Time         time.Time `json:"time"`
	Session      string    `json:"session"`
	Machine      string    `json:"machine"`
	Actor        string    `json:"actor"`
	Path         string    `json:"path"`
	Protocol     string    `json:"protocol"`
	Run          string    `json:"run,omitempty"`
	Reason       string    `json:"reason,omitempty"`
	SHA256Before string    `json:"sha256_before,omitempty"`
	SHA256After  string    `json:"sha256_after,omitempty"`
	NewFile      bool      `json:"new_file,omitempty"`
	Diff         string    `json:"diff,omitempty"`
	DiffOmitted  string    `json:"diff_omitted,omitempty"`
	Note         string    `json:"note,omitempty"`
}

// TransferDiffFor reads what file transfer seq kept of the file it wrote, for p, who must be able to
// see its session's detail.
func (g *Gate) TransferDiffFor(ctx context.Context, p store.Principal, seq uint64) (FileDiff, error) {
	if g == nil {
		return FileDiff{}, ErrDisabled
	}
	t, ok := g.d.Store.TransferRecord(seq)
	if !ok {
		return FileDiff{}, fmt.Errorf("%w: %d", ErrNoTransfer, seq)
	}
	if _, err := g.sessionRecordFor(p, t.Session); err != nil {
		return FileDiff{}, fmt.Errorf("%w: %d", ErrNoTransfer, seq)
	}
	return g.transferDiff(ctx, t), nil
}

func (g *Gate) transferDiff(ctx context.Context, t store.TransferRecord) FileDiff {
	out := FileDiff{Seq: t.Seq, Time: t.Time, Session: t.Session, Machine: t.Machine, Actor: t.Actor, Path: t.Path, Protocol: t.Protocol,
		Run: t.Run, Reason: t.Reason, SHA256Before: t.SHA256Before, SHA256After: t.SHA256After, NewFile: t.NewFile, DiffOmitted: t.DiffOmitted}
	switch {
	case t.DiffFile != "":
	case t.DiffOmitted == store.DiffSecret:
		out.Note = "contents not kept: the file's name says it holds secrets; the hashes tell whether it changed"
		return out
	case t.Operation != store.TransferUpload:
		out.Note = "no file was written"
		return out
	case t.DiffOmitted != "":
		out.Note = "no diff is kept: " + strings.ReplaceAll(t.DiffOmitted, "_", " ")
		return out
	case t.SHA256Before != "" && t.SHA256Before == t.SHA256After:
		out.Note = "the file did not change"
		return out
	default:
		out.Note = "no diff is kept for this transfer"
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var data []byte
	var err error
	if files, ok := g.d.Files.(interface {
		ReadFileContext(context.Context, string) ([]byte, error)
	}); ok {
		data, err = files.ReadFileContext(ctx, t.DiffFile)
	} else {
		data, err = g.d.Files.ReadFile(t.DiffFile)
	}
	if err != nil {
		out.Note = "the diff cannot be read now"
		return out
	}
	out.Diff = string(data)
	return out
}

// SessionPartFor answers get_session's narrower questions for p: the record of the session that ran
// command record command, with a page of its output; or of the one that wrote file transfer transfer,
// with what it kept of the file. id, when given, must be that session.
func (g *Gate) SessionPartFor(ctx context.Context, p store.Principal, id string, command, transfer uint64, stream string, offset, limit int) (Transcript, error) {
	if g == nil {
		return Transcript{}, ErrDisabled
	}
	if command != 0 && transfer != 0 {
		return Transcript{}, fmt.Errorf("%w: give command or transfer, not both", ErrBadInput)
	}
	var session string
	t := Transcript{}
	if command != 0 {
		out, err := g.CommandOutputFor(ctx, p, command, stream, offset, limit)
		if err != nil {
			return Transcript{}, err
		}
		if id != "" && out.Session != id {
			return Transcript{}, fmt.Errorf("%w: %d is not in session %s", ErrNoCommand, command, id)
		}
		session, t.CommandOutput = out.Session, &out
	} else {
		d, err := g.TransferDiffFor(ctx, p, transfer)
		if err != nil {
			return Transcript{}, err
		}
		if id != "" && d.Session != id {
			return Transcript{}, fmt.Errorf("%w: %d is not in session %s", ErrNoTransfer, transfer, id)
		}
		session, t.FileDiff = d.Session, &d
	}
	r, err := g.sessionRecordFor(p, session)
	if err != nil {
		return Transcript{}, err
	}
	t.SessionRecord, t.Page = r, g.sessionSignIn(r.ID)
	return t, nil
}

// SessionEvidence is what a session keeps beside its record, for an export: its recording as it was
// sealed (nil when there is none to read; the caller closes it) and its transcript's file (nil when none).
type SessionEvidence struct {
	Record     store.SessionRecord
	Recording  io.ReadCloser
	Transcript []byte
}

// SessionEvidenceFor opens session id's recording and reads its transcript, for p, who must be able to
// see its detail.
func (g *Gate) SessionEvidenceFor(ctx context.Context, p store.Principal, id string) (SessionEvidence, error) {
	r, err := g.sessionRecordFor(p, id)
	if err != nil {
		return SessionEvidence{}, err
	}
	out := SessionEvidence{Record: r}
	if f, err := g.openRecordingFile(ctx, r); err == nil {
		out.Recording = f
	}
	if r.Recording != "" && !r.Ended.IsZero() && (r.TranscriptState == store.EvidenceComplete || r.TranscriptState == store.EvidenceTruncated ||
		r.TranscriptState == "") {
		if files, ok := g.d.Files.(interface {
			ReadFileContext(context.Context, string) ([]byte, error)
		}); ok {
			out.Transcript, _ = files.ReadFileContext(ctx, r.Recording+".json")
		} else {
			out.Transcript, _ = g.d.Files.ReadFile(r.Recording + ".json")
		}
	}
	return out, nil
}

// CommandOutputPage reads a page of MaxOutputLimit characters of command record c's output from offset,
// for a caller that has checked who may see its session r.
func (g *Gate) CommandOutputPage(ctx context.Context, c store.CommandRecord, r store.SessionRecord, stream string, offset int) (CommandOutput, error) {
	return g.commandOutput(ctx, c, r, stream, offset, MaxOutputLimit, "")
}

// TransferDiffOf reads what transfer t kept, for a caller that has checked who may see its session.
func (g *Gate) TransferDiffOf(ctx context.Context, t store.TransferRecord) FileDiff {
	return g.transferDiff(ctx, t)
}
