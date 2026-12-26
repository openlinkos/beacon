package sshgate

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// maxRecording caps what one recording takes: the bytes that passed (output, a command's stdin and the
// commands marked), counted as they were sent, plus each event's few bytes of framing. The file is larger
// when what passed is binary, since asciicast's JSON escapes it, by at most six times (a control byte
// becomes \u00XX). Nothing passes once it is full: the event that does not fit is neither recorded nor
// passed on, what is typed is not passed on either, and the session is closed, its recording ending with a
// marker that says so. The last recordingReserve bytes are kept for that marker and the exit status. A
// recording whose file cannot be written closes its session too, whatever is left of the cap.
const (
	maxRecording     = 16 << 20
	recordingReserve = 1 << 10
)

// recorder writes a session as asciicast v3: a header line, then [interval, code, data] events, the
// interval counted from the previous event. Codes: o output, i what is sent without a terminal (a command's
// stdin), r resize, m marker (a command starts), x exit status. What is typed into a terminal is not recorded: the recording is what the
// screen showed, and a password typed at a prompt was not shown.
type recorder struct {
	mu    sync.Mutex
	f     io.WriteCloser
	start time.Time
	last  time.Time
	used  int64 // of maxRecording: the header, then each event's data as it passed and its framing
	full  bool
	err   error     // the first write that failed; nothing more is recorded, so nothing more passes
	size  int64     // the bytes of the whole lines in the file
	kept  bool      // the file is sealed with them, though a write failed
	begun [3][]byte // of each stream, the bytes of a character whose others are still to come
	now   func() time.Time
	tap   func(LiveEvent) // watchers of the live session (live.go): every event but what is typed
}

// The streams of a session, whose characters are put together apart.
const (
	streamOut = iota
	streamErr
	streamIn
)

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

// close seals complete lines only. When a write failed, those before it are sealed all the same (kept),
// and close says why the recording has no more.
func (r *recorder) close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return r.err
	}
	r.flush()
	f := r.f
	r.f = nil
	if r.err != nil {
		if k, ok := f.(interface{ Keep(size int64) error }); ok {
			r.kept = k.Keep(r.size) == nil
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
	r.size += int64(len(b))
	return true
}

// pass records what passed on one of the session's streams, and reports whether it may, as event does. The
// bytes of a character that has not come whole are recorded with its others.
func (r *recorder) pass(stream int, p []byte) bool { return r.passed(stream, p, time.Time{}) }

// passed is pass of what came earlier, at a time that is not before what is recorded already.
func (r *recorder) passed(stream int, p []byte, at time.Time) bool {
	if r == nil {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil || r.f == nil || r.full {
		return false
	}
	data := p
	if len(r.begun[stream]) > 0 {
		data = slices.Concat(r.begun[stream], p)
	}
	n := len(data) - cutCharacter(data)
	if n > 0 && !r.putAt(at, streamCode(stream), string(data[:n]), false) {
		return false
	}
	r.begun[stream] = bytes.Clone(data[n:])
	return true
}

func streamCode(stream int) string {
	if stream == streamIn {
		return "i"
	}
	return "o"
}

// cutCharacter is how many bytes at the end of p are the beginning of a character.
func cutCharacter(p []byte) int {
	for n := 1; n < utf8.UTFMax && n <= len(p); n++ {
		if b := p[len(p)-n:]; utf8.RuneStart(b[0]) {
			if utf8.FullRune(b) {
				return 0
			}
			return n
		}
	}
	return 0
}

// flush records the characters that never came whole, as the last of what passed. They fit in the reserve.
func (r *recorder) flush() {
	for i, b := range r.begun {
		if r.begun[i] = nil; len(b) > 0 {
			r.put(streamCode(i), string(b), true)
		}
	}
}

// event records one event and reports false when it was not recorded (the recording is full, or its
// file failed): what it records must not pass.
func (r *recorder) event(code, data string) bool {
	return r.add(code, data, false)
}

// takes reports whether the recording takes more, for what passes and is not recorded.
func (r *recorder) takes() bool {
	if r == nil {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err == nil && r.f != nil && !r.full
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
	if last {
		r.flush()
	}
	return r.put(code, data, last)
}

// put is add with mu held.
func (r *recorder) put(code, data string, last bool) bool {
	return r.putAt(time.Time{}, code, data, last)
}

// putAt is put of an event of an earlier time; zero: now.
func (r *recorder) putAt(at time.Time, code, data string, last bool) bool {
	if r.err != nil || r.f == nil || r.full && !last {
		return false
	}
	now := at
	switch {
	case at.IsZero():
		now = r.now()
	case at.Before(r.last):
		now = r.last
	}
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

// Command is one line entered in a terminal, whatever read it (screen.go). Inputs are the lines entered
// inside it, into psql, say, as the terminal showed them; each is a command of its own too, whose Within
// names this one.
type Command struct {
	Command string    `json:"command"`
	Inputs  []string  `json:"inputs,omitempty"`
	Output  string    `json:"output"`
	Exit    *int      `json:"exit,omitempty"`
	Started time.Time `json:"started"`
	Ms      int64     `json:"ms"`
	Offset  float64   `json:"offset"`         // where it starts in the recording, in seconds
	Risk    string    `json:"risk,omitempty"` // high when a command rule flagged it, before command rules were removed
	// By is who entered the command when it was not the session's own user but someone who joined it
	// through a share; byKey is their principal.
	By    string `json:"by,omitempty"`
	byKey string
	// Within is the command it was entered inside, sudo -i say; empty at the machine's own shell.
	Within string `json:"within,omitempty"`
	// Kind is sql for a statement sent to a database through a forward, with the database and the user
	// it went to, and whether it was prepared (its parameters are not recorded).
	Kind         string `json:"kind,omitempty"`
	Database     string `json:"database,omitempty"`
	DatabaseUser string `json:"database_user,omitempty"`
	Prepared     bool   `json:"prepared,omitempty"`
	// Record is the command's command record (its seq), whose output GET /api/v1/commands/{seq}/output reads; set
	// where a session's commands are listed (SessionCommands).
	Record uint64 `json:"record,omitempty"`
	// begun counts the commands of a terminal in the order they began: two can have one time, the clock of
	// some systems being coarse.
	begun int
}

// maxText caps the text a transcript keeps of one stream or one command's output.
const maxText = 1 << 20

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
	cr := false // the last output byte was \r
	return newCastReader(rc, func(line []byte) []byte {
		ev, code := castEvent(line)
		var data string
		if code != "o" || json.Unmarshal(ev[2], &data) != nil {
			return line
		}
		var b strings.Builder
		for i := 0; i < len(data); i++ {
			if data[i] == '\n' && !cr {
				b.WriteByte('\r')
			}
			b.WriteByte(data[i])
			cr = data[i] == '\r'
		}
		if b.Len() == len(data) {
			return line
		}
		out, _ := json.Marshal(b.String())
		return castLine(ev[0], ev[1], out)
	})
}

// withoutKeys is a recording without its input events, each event at its own time still. Recordings made
// before Beacon stopped recording what is typed into a terminal hold every key, and so the passwords typed
// at the prompts of sudo, su or mysql, which the screen never showed. Those files are evidence and stay as
// they were sealed, so whoever is handed one, or a part of one, is handed it through this.
func withoutKeys(rc io.ReadCloser) io.ReadCloser {
	version, passed := 0, 0.0 // the seconds of the events left out since the last one kept
	return newCastReader(rc, func(line []byte) []byte {
		if len(line) == 0 || line[0] != '[' {
			var header struct {
				Version int `json:"version"`
			}
			if version == 0 && json.Unmarshal(line, &header) == nil {
				version = header.Version
			}
			return line
		}
		ev, code := castEvent(line)
		var at float64
		if ev == nil || json.Unmarshal(ev[0], &at) != nil {
			return nil // a line cut short may be of an input event
		}
		if code == "i" {
			passed += at
			return nil
		}
		var name string
		if code == "m" && json.Unmarshal(ev[2], &name) == nil && strings.Contains(name, "\r\n") { // a command of several lines
			ev[2], _ = json.Marshal(newLines(name))
			line = castLine(ev[0], ev[1], ev[2])
		}
		if passed == 0 || version < 3 { // before version 3 an event has the time since the start
			return line
		}
		interval, _ := json.Marshal(math.Round((at+passed)*1e6) / 1e6)
		passed = 0
		return castLine(interval, ev[1], ev[2])
	})
}

// castEvent is an event's line of a recording, taken apart; none when it is not one.
func castEvent(line []byte) (ev []json.RawMessage, code string) {
	if len(line) == 0 || line[0] != '[' || json.Unmarshal(line, &ev) != nil || len(ev) != 3 || json.Unmarshal(ev[1], &code) != nil {
		return nil, ""
	}
	return ev, code
}

func castLine(interval, code, data []byte) []byte {
	return slices.Concat([]byte{'['}, interval, []byte{','}, code, []byte{','}, data, []byte("]\n"))
}

// castReader reads a recording with each of its lines made another, or left out.
type castReader struct {
	src  *bufio.Reader
	c    io.Closer
	line func([]byte) []byte
	buf  []byte
	err  error
}

func newCastReader(rc io.ReadCloser, line func([]byte) []byte) *castReader {
	return &castReader{src: bufio.NewReader(rc), c: rc, line: line}
}

func (r *castReader) Read(p []byte) (int, error) {
	for len(r.buf) == 0 {
		if r.err != nil {
			return 0, r.err
		}
		var line []byte
		if line, r.err = r.src.ReadBytes('\n'); len(line) > 0 {
			r.buf = r.line(line)
		}
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

func (r *castReader) Close() error { return r.c.Close() }
