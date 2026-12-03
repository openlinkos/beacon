package sshgate

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxRecording caps what one recording takes: the bytes that passed (input, output and the commands
// marked), counted as they were sent, plus each event's few bytes of framing. The file is larger when
// what passed is binary, since asciicast's JSON escapes it, by at most six times (a control byte becomes
// \u00XX). Nothing passes unrecorded: the event that does not fit is neither recorded nor passed on, and
// the session is closed, its recording ending with a marker that says so. The last recordingReserve
// bytes are kept for that marker and the exit status. A recording whose file cannot be written closes
// its session too, whatever is left of the cap.
const (
	maxRecording     = 16 << 20
	recordingReserve = 1 << 10
)

// recorder writes a session as asciicast v3: a header line, then [interval, code, data] events, the
// interval counted from the previous event. Codes: o output, i input, r resize, m marker (a command
// starts), x exit status.
type recorder struct {
	mu    sync.Mutex
	f     io.WriteCloser
	start time.Time
	last  time.Time
	used  int64 // of maxRecording: the header, then each event's data as it passed and its framing
	full  bool
	err   error // the first write that failed; nothing more is recorded, so nothing more passes
	now   func() time.Time
	tap   func(LiveEvent) // watchers of the live session (live.go): every event but what is typed
}

// newRecorder writes the asciicast to w, whose making and closing (a file under the recordings
// directory, an upload that Close sends) is the store's business.
func newRecorder(w io.WriteCloser, cols, rows int, command, title string, now func() time.Time) (*recorder, error) {
	hdr, _ := json.Marshal(map[string]any{"version": 3, "term": map[string]any{"cols": cols, "rows": rows, "type": "xterm-256color"},
		"timestamp": now().Unix(), "command": command, "title": title})
	hdr = append(hdr, '\n')
	r := &recorder{f: w, start: now(), now: now}
	r.last = r.start
	r.write(hdr, int64(len(hdr)), false)
	if r.err != nil {
		return nil, r.err
	}
	if r.full {
		return nil, io.ErrShortWrite
	}
	return r, nil
}

// close seals complete lines only. A failed local capture is never published as a replay.
func (r *recorder) close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return r.err
	}
	f := r.f
	r.f = nil
	if r.err != nil {
		if a, ok := f.(interface{ Abandon() error }); ok {
			_ = a.Abandon()
		} else {
			_ = f.Close()
		}
		return r.err
	}
	r.err = f.Close()
	return r.err
}

// write adds b, which counts cost against the cap, and reports whether it was recorded: not when it
// does not fit (the recording is full), when an earlier write failed or this one does, or once the
// recording is closed. Last events may use the reserve.
func (r *recorder) write(b []byte, cost int64, last bool) bool {
	if r.err != nil || r.f == nil {
		return false
	}
	limit := int64(maxRecording - recordingReserve)
	if last {
		limit = maxRecording
	} else if r.full {
		return false
	}
	if r.used+cost > limit {
		r.full = true
		return false
	}
	n, err := r.f.Write(b)
	r.used += cost
	if err == nil && n != len(b) {
		err = io.ErrShortWrite
	}
	if err != nil {
		r.err = err
		return false
	}
	return true
}

// event records one event and reports false when it was not recorded (the recording is full, or its
// file failed): what it records must not pass.
func (r *recorder) event(code, data string) bool {
	return r.add(code, data, false)
}

// final records one of the last events of a session: the exit status, or the marker that the
// recording is full. They fit in the reserve.
func (r *recorder) final(code, data string) {
	r.add(code, data, true)
}

func (r *recorder) add(code, data string, last bool) bool {
	if r == nil {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil || r.f == nil || r.full && !last {
		return false
	}
	now := r.now()
	b, cost := eventLine(math.Round(now.Sub(r.last).Seconds()*1e6)/1e6, code, data)
	if !r.write(b, cost, last) {
		return false
	}
	r.last = now
	if r.tap != nil && code != "i" {
		r.tap(LiveEvent{Type: code, T: math.Round(now.Sub(r.start).Seconds()*1e3) / 1e3, Data: data})
	}
	return true
}

// offset is how far into the recording now is, in seconds.
func (r *recorder) offset() float64 {
	if r == nil {
		return 0
	}
	return math.Round(r.now().Sub(r.start).Seconds()*1e3) / 1e3
}

// eventLine is one event's line of the recording, and what it costs of the cap: its framing, and its
// data as it passed rather than as JSON escapes it.
func eventLine(interval float64, code, data string) ([]byte, int64) {
	var q bytes.Buffer
	enc := json.NewEncoder(&q)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(data)
	quoted := bytes.TrimSuffix(q.Bytes(), []byte{'\n'})
	iv, _ := json.Marshal(interval)
	cd, _ := json.Marshal(code)
	line := make([]byte, 0, len(iv)+len(cd)+len(quoted)+5)
	line = append(append(append(line, '['), iv...), ',')
	line = append(append(append(line, cd...), ','), quoted...)
	line = append(line, ']', '\n')
	return line, int64(len(line)-len(quoted)) + int64(len(data))
}

// failure is why a write of the recording failed, or nil.
func (r *recorder) failure() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

// truncated reports whether the recording reached its cap.
func (r *recorder) truncated() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.full
}

// Command is one command run at an interactive shell's prompt, as the shell-integration marks delimit
// it. Inputs are the lines typed into the program while it ran (into psql, say).
type Command struct {
	Command string    `json:"command"`
	Inputs  []string  `json:"inputs,omitempty"`
	Output  string    `json:"output"`
	Exit    *int      `json:"exit,omitempty"`
	Started time.Time `json:"started"`
	Ms      int64     `json:"ms"`
	Offset  float64   `json:"offset"`         // where it starts in the recording, in seconds
	Risk    string    `json:"risk,omitempty"` // high when an alert rule matched it
	// By is who entered the command when it was not the session's own user but someone who joined it
	// through a share; byKey is their principal.
	By    string `json:"by,omitempty"`
	byKey string
	// Kind is sql for a statement sent to a database through a forward, with the database and the user
	// it went to, and whether it was prepared (its parameters are not recorded).
	Kind         string `json:"kind,omitempty"`
	Database     string `json:"database,omitempty"`
	DatabaseUser string `json:"database_user,omitempty"`
	Prepared     bool   `json:"prepared,omitempty"`
}

// maxText caps the text a transcript keeps of one stream or one command's output.
const maxText = 1 << 20

// shellLog follows the marks an interactive bash prints when Beacon starts it (OSC 133, as terminals'
// shell integration: A a prompt starts, B typing starts, C;command the command runs, D;status it ended),
// strips them from what the agent sees, and lists the commands. The command line comes from the shell;
// what was typed since the prompt stands in when the shell does not say (its history is off, say).
type shellLog struct {
	mu       sync.Mutex
	state    byte // 0 idle, 'B' typing a command, 'C' a command runs
	marked   bool // a mark has come: the shell integration works
	typed    strings.Builder
	line     strings.Builder
	cur      *Command
	full     bool
	carry    []byte
	rec      *recorder
	now      func() time.Time
	commands []Command
	// entered is who pressed Enter on the line typed at the prompt: nil for the session's own user, else
	// a participant of a share.
	entered *Actor
	// started is told each command as it starts, with who entered it, and returns its risk (the command
	// rules); ended each command as it ends. Either may be nil. They are called with mu held.
	started func(command string, by *Actor) string
	ended   func(Command)
	// byLine lists each line entered as a command while no mark has come (enteredLine): a Telnet device
	// prints no marks. Its commands have no exit status, and their records are the line screen's.
	byLine bool
}

// integrated reports whether the shell integration's marks have come.
func (l *shellLog) integrated() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.marked
}

// atPrompt reports whether what is typed now is a command line at the prompt: always until a mark has
// come, since it cannot be told.
func (l *shellLog) atPrompt() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.marked || l.state != 'C'
}

// enteredLine takes a line entered at a terminal whose shell prints no marks, by by (nil: the session's
// own user), when the log goes by lines (byLine): the command of the line before ends, and this one
// starts, its output what the device prints until the next line is entered.
func (l *shellLog) enteredLine(line string, by *Actor, risk string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.byLine || l.marked {
		return
	}
	l.endLine()
	l.cur = &Command{Command: line, Started: l.now(), Offset: l.rec.offset(), Risk: risk}
	if by != nil {
		l.cur.By, l.cur.byKey = by.Name, by.Key
	}
	l.state = 'C'
	l.rec.event("m", line)
}

// endLine ends the command of the line entered last (lineOutput). mu is held.
func (l *shellLog) endLine() {
	if l.cur == nil {
		return
	}
	c := *l.cur
	c.Ms = l.now().Sub(c.Started).Milliseconds()
	c.Output = lineOutput(c, true)
	l.commands = append(l.commands, c)
	l.cur = nil
}

// lineOutput is what the device printed after a line entered: without the device's echo of the line,
// when it came after the line was sent whole (pasted, say), and, once the next line is entered (next),
// without its last line, the prompt that next line was typed at.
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

var markStart = []byte("\x1b]133;")

// maxMark is the longest mark kept whole across reads: a C mark carries the command line.
const maxMark = 64 << 10

// output takes bytes from the shell and returns them without the marks.
func (l *shellLog) output(p []byte) []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	data := append(append([]byte(nil), l.carry...), p...)
	l.carry = nil
	var out []byte
	for {
		i := bytes.Index(data, markStart)
		if i < 0 {
			k := 0
			for n := min(len(data), len(markStart)-1); n > 0; n-- {
				if bytes.HasPrefix(markStart, data[len(data)-n:]) {
					k = n
					break
				}
			}
			out = append(out, l.plain(data[:len(data)-k])...)
			l.carry = append([]byte(nil), data[len(data)-k:]...)
			return out
		}
		out = append(out, l.plain(data[:i])...)
		rest := data[i+len(markStart):]
		end := bytes.IndexAny(rest, "\x07\x1b")
		if end < 0 || (rest[end] == 0x1b && end+1 >= len(rest)) {
			if len(rest) > maxMark { // not a mark of ours after all
				out = append(out, l.plain(data[i:])...)
				return out
			}
			l.carry = append([]byte(nil), data[i:]...)
			return out
		}
		skip := end + 1
		if rest[end] == 0x1b {
			skip = end + 2
		}
		l.mark(string(rest[:end]))
		data = rest[skip:]
	}
}

func (l *shellLog) plain(b []byte) []byte {
	if l.state == 'C' && l.cur != nil {
		room := maxText - len(l.cur.Output)
		if len(b) > room {
			l.full = true
		}
		l.cur.Output += string(b[:min(len(b), room)])
	}
	return b
}

func (l *shellLog) mark(body string) {
	l.marked = true
	switch {
	case body == "A": // a new prompt; a prompt redrawn (after a resize, say) repeats only B
		l.state = 'B'
		l.typed.Reset()
		l.entered = nil
	case body == "B":
		l.state = 'B'
	case body == "C" || strings.HasPrefix(body, "C;"):
		cmd := strings.TrimSpace(strings.TrimPrefix(body, "C;"))
		if body == "C" || cmd == "" {
			cmd = strings.TrimSpace(strings.ReplaceAll(l.typed.String(), "\r", "\n"))
		}
		l.cur = &Command{Command: cmd, Started: l.now(), Offset: l.rec.offset()}
		if by := l.entered; by != nil {
			l.cur.By, l.cur.byKey = by.Name, by.Key
		}
		if l.started != nil {
			l.cur.Risk = l.started(cmd, l.entered)
		}
		l.entered = nil
		l.state = 'C'
		l.line.Reset()
		l.rec.event("m", cmd)
	case strings.HasPrefix(body, "D"):
		if l.state == 'C' && l.cur != nil {
			if n, err := strconv.Atoi(strings.TrimPrefix(body, "D;")); err == nil {
				l.cur.Exit = &n
			}
			l.cur.Ms = l.now().Sub(l.cur.Started).Milliseconds()
			l.cur.Output = clean(l.cur.Output)
			l.commands = append(l.commands, *l.cur)
			if l.ended != nil {
				l.ended(*l.cur)
			}
			l.cur = nil
		}
		l.state = 0
	}
}

// input takes the bytes the agent typed.
func (l *shellLog) input(p []byte) { l.inputBy(p, nil) }

// inputBy takes the bytes by typed: the session's own user when nil, else a participant of a share.
// Whoever enters the line at the prompt is who the command is by.
func (l *shellLog) inputBy(p []byte, by *Actor) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byLine && !l.marked { // each line is a command of its own (enteredLine)
		return
	}
	switch l.state {
	case 'B':
		room := maxText - l.typed.Len()
		if len(p) > room {
			l.full = true
		}
		l.typed.Write(p[:min(len(p), room)])
		if bytes.ContainsAny(p, "\r\n") {
			l.entered = nil
			if by != nil {
				who := *by
				l.entered = &who
			}
		}
	case 'C':
		if l.cur == nil {
			return
		}
		for _, c := range string(p) {
			if c == '\r' || c == '\n' {
				if s := strings.TrimSpace(l.line.String()); s != "" {
					l.cur.Inputs = append(l.cur.Inputs, s)
				}
				l.line.Reset()
				continue
			}
			l.line.WriteRune(c)
		}
	}
}

// done returns the commands, with the one still running (when the shell ended inside it).
func (l *shellLog) done() ([]Command, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := append([]Command(nil), l.commands...)
	if l.cur != nil {
		c := *l.cur
		if l.byLine && !l.marked {
			c.Output = lineOutput(c, false)
		} else {
			c.Output = clean(c.Output)
		}
		c.Ms = l.now().Sub(c.Started).Milliseconds()
		out = append(out, c)
	}
	return out, l.full
}

var escapes = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|\x1b[@-Z\\^_=>]`)

// clean turns terminal output into plain text for agents: no escape sequences, no carriage returns
// (a line redrawn in place keeps its last state), no backspaces.
func clean(s string) string {
	s = escapes.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if j := strings.LastIndexByte(strings.TrimRight(l, "\r"), '\r'); j >= 0 {
			l = l[j+1:]
		}
		l = strings.TrimRight(l, "\r")
		if strings.IndexByte(l, '\b') >= 0 {
			var b []rune
			for _, c := range l {
				if c == '\b' {
					if len(b) > 0 {
						b = b[:len(b)-1]
					}
					continue
				}
				b = append(b, c)
			}
			l = string(b)
		}
		lines[i] = l
	}
	return strings.Join(lines, "\n")
}

// replayable is a recording of a session without a terminal as a terminal would have shown it. Such a
// session's lines end in a bare \n, which a terminal takes as "down one line" without going back to the
// line's start, so a player draws them as a staircase; a terminal's tty turns them into \r\n (onlcr)
// before they are shown, and so does this, in the output events only. The file keeps what was sent, as
// the transcript does.
func replayable(rc io.ReadCloser) io.ReadCloser {
	return &crlfReader{src: bufio.NewReader(rc), c: rc}
}

type crlfReader struct {
	src *bufio.Reader
	c   io.Closer
	buf []byte
	cr  bool // the last output byte was \r
	err error
}

func (r *crlfReader) Read(p []byte) (int, error) {
	for len(r.buf) == 0 {
		if r.err != nil {
			return 0, r.err
		}
		var line []byte
		line, r.err = r.src.ReadBytes('\n')
		r.buf = r.event(line)
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

func (r *crlfReader) Close() error { return r.c.Close() }

// event returns one line of the recording with its output's bare \n made \r\n; the header and the
// other events as they are.
func (r *crlfReader) event(line []byte) []byte {
	var ev []json.RawMessage
	if len(line) == 0 || line[0] != '[' || json.Unmarshal(line, &ev) != nil || len(ev) != 3 {
		return line
	}
	var code, data string
	if json.Unmarshal(ev[1], &code) != nil || code != "o" || json.Unmarshal(ev[2], &data) != nil {
		return line
	}
	var b strings.Builder
	for i := 0; i < len(data); i++ {
		if data[i] == '\n' && !r.cr {
			b.WriteByte('\r')
		}
		b.WriteByte(data[i])
		r.cr = data[i] == '\r'
	}
	if b.Len() == len(data) {
		return line
	}
	out, _ := json.Marshal(b.String())
	return append(append(append(append(append(append([]byte{'['}, ev[0]...), ','), ev[1]...), ','), out...), ']', '\n')
}
