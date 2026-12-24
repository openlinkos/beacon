package sshgate

import (
	"bytes"
	"cmp"
	"path"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/termscreen"
)

// The lines entered in a terminal, whatever reads them: a shell with Beacon's marks or without, root's
// shell after sudo -i, another ssh, a container's shell, psql, python, a Telnet device. The channel sees
// the keys that go to the machine and what the machine sends back, not the line that is read. What
// completion, the history, a line editor's moves and pasted text make of the keys stands on the screen,
// so Beacon keeps the screen (package termscreen) and reads each line from it once it has been entered.
//
// A line is read when its Enter has been sent and the machine goes to a new line: the echo has come by
// then. Its text is what stands between the prompt and there. The prompt is what stood before the cursor
// when typing began; when it moved since (a list of completions, Ctrl-L, a search, a new size), it is
// found again by its text. Only what stands on the screen becomes a command, so what is typed without an
// echo, as at a password prompt, never does. On the alternate screen (vim, less, top) keys are not lines,
// except inside tmux and screen, which show ordinary shells there.
//
// Where the marks Beacon has bash print work, they say what the machine's own shell runs, how it ended and
// how long it took. The screen gives the lines entered while one of its commands runs, each with the
// command it was entered inside. Nothing marks where such a line's command ends: it is where the prompt
// comes back.

// Bounds of what one session keeps in memory of its commands, beside the screen (termscreen): the output
// of maxText each, of maxOutputs in all, and maxCommands of them. A session that goes over a bound has
// the rest of its commands on record, and says that its transcript is cut.
const (
	maxOutputs  = 16 << 20
	maxCommands = 10000
	maxDepth    = 8        // commands one inside another
	maxTyped    = 64 << 10 // of the keys of one line
	maxLookBack = 200      // lines above the cursor searched for a prompt
	maxInputs   = 1000     // lines a command's Inputs names

	// quietAfter is how long a machine has sent nothing when it is taken to wait for what is typed,
	// whatever stands before the cursor.
	quietAfter = 50 * time.Millisecond
	// restsAfter is how long it has sent nothing when a prompt it stands at is taken to be whole.
	restsAfter = 10 * time.Millisecond
	// keysTake is longer than keys take to a machine and back: what was not shown by then never is.
	keysTake   = 5 * time.Second
	maxWaiting = 10000    // lines entered that the machine has not shown yet, as when many are pasted at once
	maxSought  = 1000     // of them, the oldest, that a line on the screen is looked for among
	maxHeld    = 64 << 20 // bytes of what was typed in them
)

// entry is a line being typed, or entered and not read from the screen yet.
type entry struct {
	by      *Actor   // who types it: nil for the session's own user, else a participant of a share
	keys    []byte   // what was typed, while it is plain text
	plain   bool     // the keys were text, erased with Backspace or Ctrl-U at most: the line is what keys hold
	long    *cutText // what was typed, when that is more than keys hold and was plain text until then
	typed   int      // how many keys
	tail    int      // where in keys the text begins that was typed after the last other key
	tab     bool     // and that key was Tab
	prompt  string   // what stood before the cursor when typing began
	at      termscreen.Mark
	waited  bool      // the machine waited for the line when typing began, rather than printed something
	ahead   bool      // typed before the line before it had been read
	sooner  bool      // typed before the prompt came at which it is read
	bytes   int64     // how much the machine had sent when typing began
	shown   time.Time // and when it had sent that
	lines   int       // how many lines the machine has gone down since Enter
	stop    bool      // given up with Ctrl-C: nothing is read
	keyed   bool      // it began as keys for a full screen or a pager, and what was entered may be its end alone
	last    time.Time // when its last key was typed
	early   bool      // typed before the machine answered Ctrl-C
	moved   string    // the line's text, when the machine has only moved down inside it so far
	printed uint64    // how much had been printed then
	maybe   string    // the line's text where the machine went down without having taken it, for a list of completions say
	behind  string    // what stood before it on its row, when that says nothing of what read it
}

// running is a command that runs, or that waits to be told apart from input.
type running struct {
	Command
	raw     []byte // what the machine sent since
	full    bool
	echo    bool     // what comes is the end of a line that was typed, to its new line
	shut    bool     // it gets no more: the program it was entered in has ended
	marked  bool     // its marker is in the recording
	open    bool     // it may go on in the next line: it does not run yet
	early   bool     // it was entered before the machine answered Ctrl-C, whose prompt may still come
	ahead   bool     // it was typed before the prompt it was read at, so that the terminal may show it twice
	edited  bool     // it was read as the terminal showed the keys, one of which is no text (Tab, an arrow)
	unseen  []string // its lines that were typed ahead, whose prompts come once the shell reads them
	hid     int      // how many of the lines that it hides (hidesRe) it has had
	behind  string   // entry's, and how much had been printed when it was read
	printed uint64
	taken   bool // by a line editor that says so, which reads nothing until this has ended
}

// level is a shell or a program that reads lines, inside a command of the level under it.
type level struct {
	prompt string
	cur    *running
	marks  bool   // it prints marks of its own (fish), which tell when its commands start and end
	guess  bool   // the prompt was read with lines typed ahead, whose echo may stand before it
	led    string // what had been typed ahead of it then, a line each
}

// starts reports whether line starts with the level's prompt. One that was read with an echo before it is
// put right by the first line without.
func (v *level) starts(line string) bool {
	if strings.TrimSpace(v.prompt) == "" || strings.HasPrefix(line, v.prompt) {
		return strings.TrimSpace(v.prompt) != ""
	}
	for i := range v.prompt {
		rest := v.prompt[i:]
		if !v.guess || i > maxTyped || len(rest) < 3 {
			return false
		}
		if strings.HasPrefix(line, rest) && (shellPrompt(rest) || i > 0 && strings.Contains(v.led, "\n"+v.prompt[:i])) {
			v.prompt = rest
			return true
		}
	}
	return false
}

// shellLog keeps the commands of a session's terminal. From an interactive bash that Beacon started it
// follows the marks bash prints (OSC 133, as terminals' shell integration: A a prompt starts, B typing
// starts, C the command runs, D it ended), strips them from what the user sees, and takes the commands from
// them; every other line it reads from the screen.
type shellLog struct {
	mu       sync.Mutex
	state    byte // of the marked shell: 0 idle, 'B' at its prompt, 'C' a command runs
	carry    []byte
	long     *cutText // the command of a C mark longer than maxMark, whose end is still to come
	rec      *recorder
	now      func() time.Time
	commands []Command
	begun    int  // how many began
	kept     int  // the length of their outputs
	full     bool // something was cut
	closed   bool
	// ended is told each command as it ends; it may be nil. It is called with mu held.
	ended func(Command)
	// base is the command the terminal was opened for, when that is no shell (ssh -t web-01 mysql): what
	// the first lines are entered inside.
	base string
	// fault is told of a fault in reading this terminal, whose commands are not followed after it; nil lets
	// it through.
	fault  func(v any, stack []byte)
	broken bool

	scr     *termscreen.Screen
	keys    keyReader
	line    *entry     // being typed; nil when nothing is
	entered []*entry   // entered, oldest first
	cur     *running   // the marked shell's command
	levels  []*level   // the shells and programs the screen shows, each inside the one before
	loose   []*running // lines that came without a prompt: typed ahead, or a program's input
	sent    int64      // bytes the machine has sent
	cr      bool       // the last of them was \r
	crlf    bool       // a line has ended in \r\n
	last    time.Time  // when it sent the last of them
	// At the marked shell's prompt: where typing starts, the text of what was entered since, and by whom.
	start     termscreen.Mark
	atStart   bool
	ownText   string
	enteredBy *Actor
	told      string // the last command the marks named
	reading   reading

	readAt   termscreen.Mark // where a line was read last
	accepted bool            // it was at pasteOff: the new line that follows ends the same
	below    bool            // the machine has gone to a new line since
	readRow  termscreen.Mark // on the line that was read last as one of those entered: it is no other's
	alt      bool            // the alternate screen is shown
	arrows   bool            // a program reads keys (termscreen's Keys)
	ends     bool            // a shell of the machine's own has marked the end of a command
	cols     int
	right    string // what the last prompt put at the end of its row
}

// newShellLog makes the log of a terminal of cols by rows.
func newShellLog(rec *recorder, now func() time.Time, cols, rows int) *shellLog {
	return &shellLog{rec: rec, now: now, scr: termscreen.New(cols, rows), cols: cols}
}

// guard keeps a fault in reading one terminal to the records of that terminal: its session goes on, and so
// does everything else in the process. What a machine prints is not to be trusted with more. It is deferred
// with recover's value, and gives up following the terminal; the commands that ran are kept as they were.
func (l *shellLog) guard(v any) {
	if v == nil {
		return
	}
	if l.fault == nil {
		panic(v)
	}
	ran := l.under()
	l.broken, l.line, l.entered, l.levels, l.loose, l.cur = true, nil, nil, nil, nil, nil
	for _, r := range slices.Backward(ran) {
		l.file(r.Command, true)
	}
	l.fault(v, debug.Stack())
}

// resize gives the screen the terminal's new size.
func (l *shellLog) resize(cols, rows int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	defer func() { l.guard(recover()) }()
	if l.broken {
		return
	}
	l.scr.Resize(cols, rows)
	l.cols = cols
}

var markStart = []byte("\x1b]133;")

// markKey is what Beacon's marks carry and no other program's do.
const markKey = "aid=beacon"

// maxMark is the longest mark kept whole across reads: a C mark carries the command line. Of a longer one
// the beginning and the end of its command are kept.
const maxMark = 64 << 10

var commandMark = []byte("C;" + markKey + ";")

// longMark takes more of such a mark, and returns what comes after it.
func (l *shellLog) longMark(p []byte) []byte {
	end := bytes.IndexAny(p, "\x07\x1b")
	if end < 0 {
		l.long.add(p)
		return nil
	}
	l.long.add(p[:end])
	skip := 1
	if p[end] == 0x1b {
		if skip = 2; end+1 >= len(p) {
			l.carry = bytes.Clone(p[end:])
			return nil
		}
	}
	text := l.long.String()
	l.long = nil
	l.runs(strings.TrimSpace(newLines(text)))
	return p[end+skip:]
}

// output takes what the machine sent and returns it without Beacon's marks.
func (l *shellLog) output(p []byte) (out []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(p) == 0 || l.broken {
		return p
	}
	defer func() {
		if l.guard(recover()); l.broken {
			out = p
		}
	}()
	if l.sent > 0 && l.now().Sub(l.last) >= restsAfter {
		l.asked(true)
	}
	data := p
	if len(l.carry) > 0 {
		data = append(l.carry, p...)
		l.carry = nil
	}
	if l.long != nil {
		if data = l.longMark(data); l.long != nil {
			l.last = l.now()
			return nil
		}
	}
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
			l.show(data[:len(data)-k])
			out = append(out, data[:len(data)-k]...)
			l.carry = bytes.Clone(data[len(data)-k:])
			break
		}
		l.show(data[:i])
		out = append(out, data[:i]...)
		rest := data[i+len(markStart):]
		end := bytes.IndexAny(rest, "\x07\x1b")
		if end < 0 || rest[end] == 0x1b && end+1 >= len(rest) {
			if len(rest) > maxMark && bytes.HasPrefix(rest, commandMark) {
				l.long = &cutText{}
				l.longMark(rest[len(commandMark):])
				break
			}
			if len(rest) > maxMark { // not a mark after all
				l.show(data[i:])
				return append(out, data[i:]...)
			}
			l.carry = bytes.Clone(data[i:])
			break
		}
		skip := end + 1
		if rest[end] == 0x1b {
			skip = end + 2
		}
		if !l.mark(string(rest[:end])) { // another program's: the user's terminal may want it
			out = append(out, data[i:i+len(markStart)+skip]...)
		}
		data = rest[skip:]
	}
	l.last = l.now()
	l.promptBack(false)
	l.asked(false)
	return out
}

// show takes what the terminal shows: each line that was entered is read as the machine goes to a new
// one.
func (l *shellLog) show(b []byte) {
	if len(l.entered)+len(l.loose) > 0 && l.scr.Pasting() && l.scr.InEscape() { // pasteOff may have come in pieces
		if i := bytes.IndexByte(b[:min(len(b), len(pasteOff))], 'l'); i >= 0 {
			l.feed(b[:i+1])
			if b = b[i+1:]; !l.scr.Pasting() && l.reads() {
				l.accept()
			}
		}
	}
	for len(b) > 0 {
		if len(l.entered) == 0 && len(l.loose) == 0 && !l.opens() {
			i, v := bytes.Index(b, pasteOff), l.top()
			if i < 0 || v == nil || v.cur == nil {
				break
			}
			l.feed(b[:i]) // Enter alone, typed before the prompt it is taken at, which stands here now and not at the end of b
			l.promptBack(false)
			l.feed(b[i : i+len(pasteOff)])
			b = b[i+len(pasteOff):]
			continue
		}
		i, n := bytes.IndexByte(b, '\n'), 1
		if j := bytes.Index(b[:max(i, 0)], pasteOff); j >= 0 || i < 0 {
			if i < 0 {
				j = bytes.Index(b, pasteOff)
			}
			i, n = j, len(pasteOff)
		}
		if i < 0 {
			break
		}
		l.feed(b[:i])
		at := l.scr.Cursor()
		again := false
		if n == 1 && l.accepted && !l.below { // it goes down from the line it took, whose end may be rows below
			up, _, ok := l.scr.Find(l.readAt)
			again = ok && up == 0
		}
		if len(l.entered) > 0 && !l.reads() {
			l.left()
		}
		if l.scr.InText() && !again && (n == 1 || len(l.entered)+len(l.loose) > 0) && l.reads() {
			if n == 1 && l.elsewhere() {
				l.entered[0].lines++
			} else if n > 1 {
				l.accept()
			} else {
				l.readAt, l.accepted = at, false
				l.newLine(false)
			}
		}
		l.feed(b[i : i+n])
		l.below = l.below || n == 1
		b = b[i+n:]
	}
	l.feed(b)
}

// left ends a pager or an editor when the line on the screen has the prompt it was started at, and behind it
// what was typed next: both can come at once.
func (l *shellLog) left() {
	if l.scr.Alternate() || l.scr.Keys() {
		return
	}
	line := l.row()
	for i := len(l.levels) - 1; i >= 0; i-- {
		v := l.levels[i]
		if v.cur == nil || strings.TrimSpace(v.prompt) == "" {
			continue
		}
		v.starts(line)
		_, text, ok := strings.Cut(line, v.prompt)
		if text = strings.TrimSpace(text); !ok || text == "" || !slices.ContainsFunc(l.entered, func(e *entry) bool {
			return e.plain && strings.HasSuffix(strings.TrimSpace(string(e.keys)), text) || !e.plain && l.scr.Pasting()
		}) {
			continue
		}
		l.pop(i, 0, v.prompt, l.now())
		l.finish(v, 0, v.prompt, l.now())
		return
	}
}

// accept is newLine at pasteOff, by which a shell says that it has taken the line.
func (l *shellLog) accept() {
	n, ahead := len(l.entered), len(l.loose)
	l.readAt = l.scr.Cursor()
	l.newLine(true)
	l.accepted = len(l.entered) < n || len(l.entered) == n && len(l.loose) < ahead // some shells go down first, and the line that stands here comes later
	l.below = l.below && !l.accepted || l.scr.Before() == ""
}

// elsewhere reports, at little cost, that the line on the screen is not the one line that was typed ahead,
// so that a program that prints a lot meanwhile is not slowed: its last character is another.
func (l *shellLog) elsewhere() bool {
	if len(l.entered) != 1 || len(l.loose) > 0 || l.opens() {
		return false
	}
	e := l.entered[0]
	if e.waited && !e.ahead || !e.plain || l.right != "" {
		return false
	}
	want, _ := utf8.DecodeLastRune(bytes.TrimRight(e.keys, " \t\n"))
	last := l.scr.LastRune()
	return last != want && want != utf8.RuneError && !strings.ContainsRune(":*\uff1a", last)
}

// pasteOff is what a line editor (bash's from 5.1, zsh's, fish's) prints once it has taken a line: it
// asks no more for marks around pasted text. zsh then goes down with a cursor move where it had
// something under the line, a search say, rather than with a new line.
var pasteOff = []byte("\x1b[?2004l")

// feed gives b to the screen and to the commands whose output it is.
func (l *shellLog) feed(b []byte) {
	if len(b) == 0 {
		return
	}
	l.sent += int64(len(b))
	was, printed := "", uint64(0)
	if len(l.loose) > 0 {
		was, printed = l.scr.Before(), l.scr.Printed()
	}
	if !l.crlf { // a machine without a terminal of its own ends its lines with \n alone
		if l.crlf = l.cr && b[0] == '\n' || bytes.Contains(b, []byte("\r\n")); !l.crlf {
			_, _ = l.scr.Write(bytes.ReplaceAll(b, []byte{'\n'}, []byte("\r\n")))
		}
		l.cr = b[len(b)-1] == '\r'
	}
	if l.crlf {
		_, _ = l.scr.Write(b)
	}
	alt, keys := l.scr.Alternate(), l.scr.Keys()
	if (alt && !l.reads() || !alt && keys && !l.scr.Pasting()) && !l.alt && !l.arrows { // what the machine showed of the keys until now, this program reads
		if n := len(l.loose); n > 0 { // but for the line that started it
			r := l.loose[n-1]
			if v := l.top(); v != nil && v.cur == nil && was == v.prompt {
				r, l.loose = l.loose[0], l.loose[1:]
				l.again(r, v.prompt)
			} else if r.behind != "" && r.printed == printed {
				l.loose = l.loose[:n-1]
				l.inputs("")
				l.again(r, r.behind)
			}
		}
		l.unread()
		for _, e := range l.entered {
			e.keyed = true
		}
		if l.line != nil {
			l.line.keyed = true
		}
	}
	if l.arrows = keys; alt != l.alt {
		if l.alt = alt; !alt { // tmux or screen has gone, and the shells in it
			l.unplex()
		}
	}
	if l.cur != nil {
		l.cur.keep(b)
	}
	for _, v := range l.levels {
		if v.cur != nil {
			v.cur.keep(b)
		}
	}
	if n := len(l.loose); n > 0 {
		l.loose[n-1].keep(b)
	}
}

func (r *running) keep(b []byte) {
	if r.shut {
		return
	}
	if r.echo {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			return
		}
		b, r.echo = b[i+1:], false
	}
	room := maxText - len(r.raw)
	if len(b) > room {
		r.full = true
	}
	r.raw = append(r.raw, b[:min(len(b), max(room, 0))]...)
}

// opens reports whether a command waits for its next line, or for what shows that it has none.
func (l *shellLog) opens() bool {
	v := l.top()
	return v != nil && v.cur != nil && v.cur.open
}

func (l *shellLog) top() *level {
	if len(l.levels) == 0 {
		return nil
	}
	return l.levels[len(l.levels)-1]
}

// floor is the first of the levels the alternate screen shows, inside tmux or screen: those under it are
// behind it.
func (l *shellLog) floor() int {
	if !l.scr.Alternate() {
		return 0
	}
	for i := len(l.levels) - 1; i >= 0; i-- {
		if c := l.levels[i].cur; c != nil && multiplexer(c.Command.Command) {
			return i + 1
		}
	}
	return 0
}

// unplex ends the levels inside tmux or screen as its screen closes.
func (l *shellLog) unplex() {
	for i := range l.levels {
		if c := l.levels[i].cur; c != nil && multiplexer(c.Command.Command) {
			l.pop(i, 0, "", l.now())
			return
		}
	}
	if l.cur != nil && multiplexer(l.cur.Command.Command) {
		l.pop(-1, 0, "", l.now())
	}
}

// inner is the command that lines are entered inside now, at the level n; nil at the machine's own shell.
func (l *shellLog) inner(n int) *running {
	for i := min(n, len(l.levels)) - 1; i >= 0; i-- {
		if c := l.levels[i].cur; c != nil {
			return c
		}
	}
	return l.cur
}

// reads reports whether the keys are lines for a shell or a program, rather than keys for a full screen.
func (l *shellLog) reads() bool {
	c := l.inner(len(l.levels))
	name := l.base
	if c != nil {
		name = c.Command.Command
	}
	if l.scr.Alternate() {
		if multiplexer(name) {
			return true
		}
		for i := range l.levels { // a shell inside tmux, whose command runs on tmux's screen
			if b := l.levels[i].cur; b != nil && multiplexer(b.Command.Command) {
				return !fullScreen(name)
			}
		}
		return l.cur != nil && multiplexer(l.cur.Command.Command) && !fullScreen(name)
	}
	return !fullScreen(name)
}

// inputBy takes the keys by typed: the session's own user when nil, else a participant of a share.
// Whoever enters a line is who its command is by.
func (l *shellLog) inputBy(p []byte, by *Actor) {
	l.mu.Lock()
	defer l.mu.Unlock()
	defer func() { l.guard(recover()) }()
	if l.broken {
		return
	}
	now := l.now()
	keys := !l.reads() || pagerPromptRe.MatchString(l.scr.Before()) // a full screen or a pager waits for them
	if !keys && len(l.entered) == 0 && (l.line == nil || l.line.keyed) {
		l.rest()
	}
	if l.line != nil && l.line.keyed && !keys && l.over(l.line) {
		l.line = nil
	}
	l.keys.read(p, l.scr.Pasting(), func(k lineKey, text []byte) {
		if l.line == nil {
			if k == keyErase || k == keyKill {
				return
			}
			l.line = l.begin(keys)
		}
		e := l.line
		if e.last = now; by == nil {
			e.by = nil
		} else {
			who := *by
			e.by = &who
		}
		switch k {
		case keyText:
			switch {
			case e.long != nil:
				e.long.add(text)
			case len(e.keys)+len(text) <= maxTyped:
				e.keys = append(e.keys, text...)
			case e.plain:
				e.plain, e.long = false, &cutText{}
				e.long.add(e.keys)
				e.long.add(text)
			}
		case keyErase:
			e.long = nil
			_, n := utf8.DecodeLastRune(e.keys)
			e.keys = e.keys[:len(e.keys)-n]
			e.tail = min(e.tail, len(e.keys))
		case keyKill:
			e.keys, e.tail, e.long = e.keys[:0], 0, nil
		case keyEdit:
			l.place(e)
			e.plain, e.tail, e.tab, e.long = false, len(e.keys), string(text) == "\t", nil
		case keyInterrupt: // the line is given up, and what a shell was reading with it
			e.stop = true
			if v := l.top(); v != nil && v.cur != nil && v.cur.open {
				v.cur = nil
			}
		}
		if k != keyEnter && k != keyInterrupt {
			e.typed++
			return
		}
		l.line = nil
		if n := len(l.entered); n >= maxWaiting || n > maxSought && n%maxSought == 0 && l.held() > maxHeld {
			l.entered = slices.Delete(l.entered, 0, min(n, maxSought))
			l.full = true
		}
		l.entered = append(l.entered, e)
	})
}

// place gives a line that was typed before its prompt came that prompt, when the shell has shown both and
// the keys still say which part is which: the line is edited now.
func (l *shellLog) place(e *entry) {
	if !e.plain || !e.waited || e.ahead || len(e.keys) == 0 || strings.TrimSpace(e.prompt) != "" || len(l.entered) > 0 || l.state == 'B' {
		return
	}
	if p, ok := strings.CutSuffix(l.scr.Before(), string(e.keys)); ok && shellPrompt(p) && asksSecret(p) == "" {
		e.prompt = p
		l.sees()
	}
}

// edited is e on a line of the screen, when it was both typed and edited, and typed before the prompt came: the
// line has what the terminal showed of the keys until then, if anything, a shell's prompt, and then a text. At a
// prompt never seen before, that text begins with the word that was typed first.
func (l *shellLog) edited(e *entry, line string) (text, prompt string) {
	keys := string(e.keys)
	if e.plain || e.stop || e.keyed || !e.ahead && strings.TrimSpace(e.prompt) != "" || l.levelAt(line) != nil {
		return "", ""
	}
	for _, v := range slices.Backward(l.levels[l.floor():]) {
		if before, text, ok := strings.Cut(line, v.prompt); ok && strings.TrimSpace(v.prompt) != "" && echoed(before, keys) == len(before) {
			return strings.TrimSpace(text), v.prompt
		}
	}
	word, _, _ := strings.Cut(strings.TrimSpace(keys), " ")
	for i := max(echoed(line, keys), 1); i < len(line) && len(word) > 1; i++ {
		n := strings.Index(line[i:], word)
		if n < 0 {
			break
		}
		if i += n; !shellPrompt(line[:i]) || asksSecret(line[:i]) != "" {
			continue
		}
		if first, last := l.atEdge(line); last != "" && len(first) > i && !strings.Contains(keys, last) {
			line, l.right = first, last // a prompt at the right end too
		}
		return strings.TrimSpace(line[i:]), line[:i]
	}
	return "", ""
}

// caretRe is how a terminal shows a key that is no text: ^W, ^[[D.
var caretRe = regexp.MustCompile(`^\^(?:\[(?:\[[0-9;]*[@-~]|O?.)|.)`)

// echoed is how much of line, from its beginning, the terminal showed of keys as they were typed, before
// anything read them: a tab as spaces, and the other keys that are no text as carets.
func echoed(line, keys string) int {
	for rest := line; ; {
		rest, keys = strings.TrimLeft(rest, " "), strings.TrimLeft(keys, " ")
		if keys != "" && rest != "" && rest[0] == keys[0] {
			rest, keys = rest[1:], keys[1:]
		} else if key := caretRe.FindString(rest); key != "" {
			rest = rest[len(key):]
		} else {
			return len(line) - len(rest)
		}
	}
}

// held is how many bytes of keys the lines waiting have.
func (l *shellLog) held() (n int) {
	for _, e := range l.entered {
		n += cap(e.keys)
		if e.long != nil {
			n += cap(e.long.head) + cap(e.long.tail)
		}
	}
	return n
}

// over reports whether e has been read without being shown: the machine has waited at a prompt since, for
// longer than keys take to it and back.
func (l *shellLog) over(e *entry) bool {
	now := l.now()
	p := l.scr.Before()
	return now.Sub(e.last) > keysTake && now.Sub(l.last) >= quietAfter && l.last.After(e.last) &&
		(l.levelOf(p) >= 0 || l.state == 'B' && l.atStart || shellPrompt(p) || asks(p))
}

// begin is a line whose first key is typed now, to a full screen or a pager when keyed.
func (l *shellLog) begin(keyed bool) *entry {
	e := &entry{plain: true, keyed: keyed}
	if keyed {
		e.ahead = true
		return e
	}
	if n := len(l.entered); n > 0 && l.over(l.entered[n-1]) {
		l.entered = nil
	}
	l.stand(e)
	if l.accepted && !l.below && l.scr.SameRow(e.at, l.readAt) { // the line before it still stands here
		e.prompt, e.ahead = "", true
		return e
	}
	known := l.state == 'B' && l.atStart || l.levelOf(l.known(e.prompt)) >= 0 || l.goesOn(e.prompt, l.first(), l.openText())
	quiet := l.sent > 0 && l.now().Sub(l.last) >= quietAfter
	e.waited = known || shellPrompt(e.prompt) || asks(e.prompt) || quiet
	if known || shellPrompt(e.prompt) {
		if quiet {
			l.right = ""
		}
		l.sees()
	}
	if asksSecret(e.prompt) != "" {
		l.hush()
	}
	if e.ahead = len(l.entered) > 0; e.waited && !e.ahead && strings.TrimSpace(e.prompt) != "" {
		l.inputs(e.prompt)
	}
	return e
}

// stand has e start where the cursor is.
func (l *shellLog) stand(e *entry) {
	e.prompt, e.at, e.bytes, e.shown = l.scr.Before(), l.scr.Cursor(), l.sent, l.last
}

// asked looks whether the machine now stands at a prompt with a line waiting that was typed before it, over
// a slow link, say, or on a busy machine: it is read here. A prompt Beacon does not know counts once
// nothing more comes for a moment (rested), as the first half of another looks like one.
func (l *shellLog) asked(rested bool) {
	e := l.line
	if len(l.entered) > 0 {
		e = l.entered[0]
	}
	if e == nil || l.state == 'B' || len(l.loose) > 0 || !l.reads() {
		return
	}
	p := l.scr.Before()
	if strings.TrimSpace(p) == "" || pagerPromptRe.MatchString(p) || !l.below && l.scr.SameRow(l.scr.Cursor(), l.readAt) {
		return
	}
	known := l.goesOn(p, l.first(), l.openText())
	for i := l.floor(); i < len(l.levels) && !known; i++ {
		known = l.levels[i].prompt == p
	}
	if !known {
		known = rested && (endsAsPrompt(p) || asks(p) || themed(p) && !l.echoes(p))
	}
	if !known {
		return
	}
	if e.waited && !e.ahead {
		more, ok := strings.CutPrefix(p, e.prompt)
		switch {
		case strings.TrimSpace(e.prompt) == "":
		case !ok || !l.scr.SameRow(e.at, l.scr.Cursor()):
			return
		case more == "":
			l.sees()
			return
		case strings.TrimSpace(more) != "" && (shellPrompt(e.prompt) || !shellPrompt(p) || alike(more, string(e.keys))):
			return // the echo of what was typed
		}
	}
	l.stand(e)
	e.waited, e.ahead, e.sooner = true, false, true
	l.sees()
}

// echoes reports whether p, which starts as a theme's prompt does, holds the beginning of a line that waits.
func (l *shellLog) echoes(p string) bool {
	shown := ""
	if v := l.levelAt(p); v != nil {
		shown = strings.TrimSpace(p[len(v.prompt):])
	}
	waiting := l.entered
	if l.line != nil {
		waiting = append(slices.Clip(waiting), l.line)
	}
	return slices.ContainsFunc(waiting, func(e *entry) bool {
		keys := strings.TrimSpace(string(e.keys))
		if shown != "" {
			return strings.HasPrefix(keys, shown) || strings.HasPrefix(shown, keys) || e.keyed && strings.Contains(keys, shown) || !e.plain
		}
		if text, _ := l.edited(e, p); text != "" { // drawn as far as this, after an edit
			return true
		}
		for i := range keys {
			if i > 0 && strings.HasSuffix(p, keys[:i]) {
				return true
			}
		}
		return keys != "" && strings.HasSuffix(p, keys)
	})
}

// sees notes what the prompt before the cursor has put at the end of its row: after a gap, as what is typed
// there has none.
func (l *shellLog) sees() {
	if t := l.scr.After(); strings.HasPrefix(t, "  ") && strings.TrimSpace(t) != "" {
		l.right = strings.TrimSpace(t)
	}
}

// newLine is told that the machine is about to go to a new line: one of the lines entered is read, if this
// is where it ends. taken is whether the machine has said that it took one.
func (l *shellLog) newLine(taken bool) {
	line := l.row()
	l.redrawn(line, taken)
	if len(l.entered) == 0 {
		if !taken && asksSecret(line) != "" { // what a line editor took is a command that says so
			l.hush()
		}
		l.unasked(line, taken)
		return
	}
	i, text, prompt, what := l.find(line, taken || l.scr.Pasting())
	if e := l.entered[i]; what == shown && !taken && e.unsure(text, l.scr.Pasting()) {
		if e.tab {
			text, _, _ = strings.Cut(text, "\n") // the list of completions stands under it
		}
		if e.waited && !e.ahead || e.maybe != "" {
			e.maybe = text
		} else {
			l.stand(e)
			e.maybe, e.prompt, e.waited, e.ahead = text, prompt, true, false
		}
		return
	} else if what == nothing && !taken && !e.plain && !e.stop && l.scr.Pasting() { // it goes down for a list, or a search
		return
	} else if what == notYet && taken && e.maybe != "" {
		text, prompt, what = e.maybe, e.prompt, shown
	}
	switch what {
	case notYet:
		if e := l.entered[0]; e.moved == "" && e.maybe == "" {
			for _, e := range l.entered {
				e.lines++
				e.ahead = true // where it was typed is not where it is read
			}
		}
		l.unasked(line, taken)
	case nothing:
		e := l.entered[i]
		l.entered = l.entered[i+1:]
		if c := l.inner(len(l.levels)); c != nil && asksSecret(prompt) != "" && hidesRe.MatchString(c.Command.Command) && !c.hides() {
			e.waited, e.ahead, e.prompt = false, true, "" // it had been given already: this one is a command, should a shell show it
			l.entered = slices.Insert(l.entered, 0, e)
			break
		}
		if v := l.top(); v != nil && v.cur != nil && l.goesOn(prompt, v.prompt, v.cur.Command.Command) {
			if v.cur.raw = nil; e.stop { // an empty line ends a block in Python
				v.cur = nil
			}
		} else if n := l.levelOf(prompt); n >= 0 { // what ran there has ended
			back, shown := l.since(e)
			l.pop(n, back, prompt, shown)
			l.finish(l.levels[n], back, prompt, shown)
			l.levels[n].prompt = prompt
		}
	case shown:
		e := l.entered[i]
		for _, o := range l.entered[:i] { // those before it were read without being shown
			e.early = e.early || o.stop && strings.HasSuffix(strings.TrimRight(strings.TrimSuffix(line, text), " "), "^C")
			if o.maybe != "" { // but this one, as far as can be told
				l.enter(o.maybe, o.prompt, o)
			} else if c := l.inner(len(l.levels)); c != nil && !o.stop {
				c.hides() // that was a line it hides
			}
		}
		if line != "" {
			l.readRow = l.scr.Cursor()
		}
		if l.scr.EndLine(); prompt == "" && i > 0 { // the terminal's own echo: those before it had none, and may yet be read
			l.entered = slices.Delete(l.entered, i, i+1)
		} else {
			l.entered = l.entered[i+1:]
			for _, o := range l.entered { // what read keys has ended before this one was read
				o.keyed = false
			}
		}
		l.below = false
		later := slices.IndexFunc(l.loose, func(r *running) bool { return prompt != "" && r.Started.After(e.last) })
		if later < 0 {
			later = len(l.loose)
		}
		rest := slices.Clone(l.loose[later:]) // typed after it, and read after it
		l.loose = l.loose[:later]
		l.enter(text, prompt, e)
		if v := l.top(); taken && v != nil && v.cur != nil {
			v.cur.taken = true
		}
		l.loose = append(l.loose, rest...)
	}
	for _, e := range l.entered {
		if e.waited && !e.ahead && what != notYet {
			e.ahead = true
		}
	}
}

// redrawn has the lines that came without a prompt wait for theirs again, when a line editor shows the first of
// them at its prompt and has made something else of the keys: what they do to a line is known only there.
func (l *shellLog) redrawn(line string, taken bool) {
	if len(l.loose) == 0 || !l.loose[0].edited || l.state == 'B' || !taken && !l.scr.Pasting() {
		return
	}
	v := l.levelAt(line)
	if v == nil || strings.TrimSpace(line[len(v.prompt):]) == "" {
		return
	}
	if i, _ := l.reread(line, taken); i >= 0 {
		return
	}
	loose := l.loose
	l.unread()
	for i, r := range loose {
		l.entered[i].plain = !r.edited
	}
}

// unsure reports whether text may be only the beginning of e: its last keys are not in it yet, as under a
// list of completions, or a line editor that says when it takes a line (pasteOff) has not.
func (e *entry) unsure(text string, says bool) bool {
	if e.plain {
		keys := strings.TrimSpace(string(e.keys))
		return len(text) < len(keys) && strings.HasPrefix(keys, text)
	}
	return says || e.tab && (strings.Contains(text, "\n") || !strings.HasSuffix(text, strings.TrimSpace(string(e.keys[e.tail:]))))
}

// since is what came since typing of e began, the echo, and when that was: nothing for a line typed ahead.
func (l *shellLog) since(e *entry) (back int, shown time.Time) {
	if e.ahead || !e.waited {
		return 0, l.now()
	}
	if e.shown.IsZero() {
		return int(l.sent - e.bytes), l.now()
	}
	return int(l.sent - e.bytes), e.shown
}

// What a line on the screen is to one that was entered.
type sight uint8

const (
	notYet  sight = iota // another: it is still to come
	nothing              // its own, with nothing in it
	shown                // its own
)

// reading is where a shell stands in a command of many lines, so that a long heredoc is not read again at
// each of its lines.
type reading struct {
	text string // the command as far as it was read
	end  string // the line that ends the heredoc it is in
}

func (l *shellLog) goesOn(prompt, first, command string) bool {
	return goesOn(prompt, first, command, l.unfinished)
}

func (l *shellLog) mayGoOn(command, prompt string) bool {
	return mayGoOn(command, prompt, l.unfinished)
}

func (l *shellLog) unfinished(command string) bool { return l.reading.unfinished(command) }

// unfinished is waits, of a command that may only have grown since.
func (r *reading) unfinished(command string) bool {
	if more, ok := strings.CutPrefix(command, r.text); ok && r.end != "" && (more == "" || more[0] == '\n') {
		inside := true
		for line := range strings.SplitSeq(more, "\n") {
			inside = inside && strings.TrimLeft(line, "\t") != r.end
		}
		if inside {
			r.text = command
			return true
		}
	}
	open, end := waits(command)
	r.text, r.end = command, end
	return open
}

func (l *shellLog) first() string {
	if v := l.top(); v != nil && v.cur != nil {
		return v.prompt
	}
	return ""
}

func (l *shellLog) openText() string {
	if v := l.top(); v != nil && v.cur != nil {
		return v.cur.Command.Command
	}
	return ""
}

// find looks for the line on the screen among those entered, the oldest first: which it is, its text and
// the prompt before it. What was typed is only the clue. The text is always what the screen shows, so that
// what is typed without an echo, a password above all, becomes no command; and a line that is not found
// waits on, rather than is lost. editing is whether a line editor that says so shows the line.
func (l *shellLog) find(line string, editing bool) (i int, text, prompt string, what sight) {
	ask := asksSecret(line)
	if ask != "" {
		l.hush() // it may have been shown before the prompt came
	}
	first := l.entered[0]
	at := 0
	for at < len(l.entered)-1 && l.entered[at].stop {
		at++
	}
	if ask != "" {
		said, keys := strings.TrimSpace(line[len(ask):]), strings.TrimSpace(string(l.entered[at].keys))
		if strings.Trim(said, "*") == "" || strings.HasSuffix(said, keys) || strings.HasPrefix(keys, said) {
			if keys != "" { // it was read there, even where the machine still showed it, or its beginning
				l.drop(said)
			}
			return at, "", ask, nothing
		}
	}
	if l.state == 'B' && l.atStart { // the marked shell's own prompt, whose end is known
		l.atStart = false
		text = l.from(l.start)
		i = l.whose(text)
		if e := l.entered[i]; text == "" || e.stop {
			return i, "", "", nothing
		} else if !e.plain || squash(text) != squash(string(e.keys)) {
			if u, ok := l.after(e.prompt, false); ok { // drawn again since, under a list of completions
				text = u
			}
		}
		return i, pick(text, strings.TrimSpace(string(l.entered[i].keys)), l.entered[i]), "", shown
	}
	if l.scr.Headless() {
		if i, text, prompt, ok := l.headless(line); ok {
			return i, text, prompt, shown
		}
	}
	if first.waited && strings.TrimSpace(first.prompt) == "" && l.levelAt(line) != nil {
		first.ahead = true // a prompt has come since, and what was typed stands behind it
	}
	prompt, text, placed := l.stands(line)
	asking := placed && (shellPrompt(prompt) || l.levelOf(prompt) >= 0 || l.goesOn(prompt, l.first(), l.openText()))
	if n, _ := l.reread(line, false); n >= 0 && !slices.ContainsFunc(l.entered, func(e *entry) bool {
		keys := strings.TrimSpace(string(e.keys))
		_, ok := beforeText(line, keys)
		return ok && len(keys) > len(l.loose[n].Command.Command)
	}) {
		return 0, "", "", notYet
	}
	for _, r := range l.loose { // typed ahead, and read now
		if text != "" && (text == r.Command.Command || strings.HasPrefix(text, r.Command.Command+"  ")) {
			return 0, "", "", notYet
		}
	}
	var last termscreen.Mark // where the text was read last: lines pasted together were typed at one place
	there, up, found := "", 0, false
	for i, e := range l.entered[:min(len(l.entered), maxSought)] { // surely this one
		keys := strings.TrimSpace(string(e.keys))
		if e.stop {
			t := line
			if placed {
				t = text
			}
			if t, ok := strings.CutSuffix(t, "^C"); ok && (strings.TrimSpace(t) == "" || !e.plain || strings.HasSuffix(t, keys) || keys == "") ||
				placed && i == at && asking && keys != "" && squash(t) == squash(keys) {
				return i, "", prompt, nothing
			}
			continue
		}
		if !e.plain || keys == "" {
			continue
		}
		if placed && (squash(text) == squash(keys) || asking && strings.HasPrefix(text, keys+"  ")) { // before a prompt at the end of the row
			return i, keys, prompt, shown
		}
		if p, t, ok := around(line, keys); ok { // the prompt came while it was typed
			if !e.keyed {
				t = keys
			}
			return i, t, l.known(p), shown
		}
		if before, ok := strings.CutSuffix(keys, text); asking && text != "" && ok && !strings.HasSuffix(before, " ") { // what is before it went to a pager, or to a program that reads keys
			return i, text, prompt, shown
		}
		if p, ok := beforeText(line, keys); ok && (!e.keyed || strings.TrimSpace(p) != "") {
			if p == "" {
				return i, keys, "", shown
			}
			if p = l.known(p); l.levelOf(p) >= 0 || shellPrompt(p) || l.goesOn(p, l.first(), l.openText()) {
				return i, keys, p, shown
			}
			if len(keys) >= 4 && !e.keyed { // after a prompt that says nothing
				e.behind = p
				return i, keys, "", shown
			}
		}
		if e.keyed {
			continue
		}
		if i == 0 || e.at != last {
			var before string
			if up, before, found = l.scr.Find(e.at); found {
				there = l.textFrom(up, len(before))
			}
			last = e.at
		}
		if found && there == keys {
			if n, _, ok := l.scr.Find(l.readRow); !ok || n != up { // not the same command, entered before this one
				return i, keys, "", shown
			}
		}
	}
	// Of the lines typed ahead, those that are text alone may have been read as the terminal showed them: a line
	// that was edited before them comes first all the same.
	next := len(l.loose) == 0 || editing && !first.plain && !first.keyed && l.loose[0].Started.After(first.last)
	if text, prompt := l.edited(first, line); text != "" && next {
		first.ahead, first.sooner = true, true // the prompt has come since
		return 0, text, prompt, shown
	}
	if first.waited && !first.ahead && !first.stop && first.maybe == "" {
		if text, prompt, what := l.readHere(first, line, strings.TrimSpace(string(first.keys))); what != notYet || first.moved != "" {
			return 0, text, prompt, what
		}
	} else if first.plain && len(first.keys) == 0 && !first.stop && (line == "" || placed && text == "") {
		return 0, "", prompt, nothing
	}
	if !asking || text == "" || !next {
		return 0, "", "", notYet
	}
	for i, e := range l.entered[:min(len(l.entered), maxSought)] { // completed or changed by the shell, at its prompt
		if !e.plain && !e.stop || e.typed > 0 && alike(text, strings.TrimSpace(string(e.keys))) {
			if e.stop {
				return i, "", prompt, nothing
			}
			return i, text, prompt, shown
		}
	}
	return 0, "", "", notYet
}

// noHead stands for the beginning of a line that is known no more.
const noHead = "… [the beginning left out] … "

// headless finds the line on the screen among those entered when it is so long that its beginning has gone
// off the top: what is left of it is the end of what was typed. Of a line that was edited, or that the shell
// completed, it has the end as the screen shows it, when it was typed at a shell's prompt.
func (l *shellLog) headless(line string) (i int, text, prompt string, ok bool) {
	end := squash(line)
	for i, e := range l.entered {
		here := e.waited && !e.ahead
		if _, _, there := l.scr.Find(e.at); there && here || e.stop {
			continue
		}
		keys, typed := string(e.keys), string(e.keys)
		if e.long != nil {
			if keys, typed = e.long.String(), string(e.long.head)+string(e.long.tail); e.long.left > 0 {
				typed = strings.ToValidUTF8(string(e.long.tail), "")
			}
		}
		if prompt = ""; here {
			prompt = e.prompt
		}
		switch typed = squash(typed); {
		case !e.plain && e.long == nil:
			if here && (shellPrompt(e.prompt) || l.levelOf(e.prompt) >= 0) {
				return i, noHead + strings.TrimSpace(line), prompt, true
			}
		case len(end) >= 100 && strings.HasSuffix(typed, end), e.long != nil && e.long.left > 0 && strings.HasSuffix(end, typed):
			return i, strings.TrimSpace(keys), prompt, true
		}
	}
	return 0, "", "", false
}

// unread takes back the lines that came without a prompt, when they turn out to be a password, or keys for a
// program that has only started then: the terminal had shown them before anything read them. They become
// commands only should a shell show them again, at its prompt.
func (l *shellLog) unread() {
	if len(l.loose) == 0 {
		return
	}
	var back []*entry
	for _, r := range l.loose {
		text := r.Command.Command
		e := &entry{keys: []byte(text), typed: 1, plain: true, ahead: true, keyed: true, last: r.Started}
		if r.By != "" {
			e.by = &Actor{Name: r.By, Key: r.byKey}
		}
		back = append(back, e)
		for _, c := range l.under() {
			c.Inputs = without(c.Inputs, text)
		}
		for i := range l.commands {
			l.commands[i].Inputs = without(l.commands[i].Inputs, text)
		}
	}
	l.loose, l.entered = nil, append(back, l.entered...)
}

// hush is unread at a prompt for a password: one of the lines may be it, so the outputs hold them no more.
func (l *shellLog) hush() {
	for _, r := range l.loose {
		l.drop(r.Command.Command)
	}
	l.unread()
}

// drop takes text, which the terminal has just shown of the keys, out of the outputs of what runs.
func (l *shellLog) drop(text string) {
	if text == "" {
		return
	}
	for _, r := range append(l.under(), l.loose...) {
		if i := bytes.LastIndex(r.raw, []byte(text)); i >= 0 {
			r.raw = slices.Delete(r.raw, i, i+len(text))
		}
	}
}

func without(list []string, text string) []string {
	return slices.DeleteFunc(list, func(s string) bool { return s == text })
}

// secretAhead is further before its colon than passwordPrompt looks, in bytes.
const secretAhead = 400

// asksSecret is what line holds up to the end of a prompt for a password; empty when it has none.
func asksSecret(line string) string {
	for i, r := range line {
		if n := utf8.RuneLen(r); (r == ':' || r == '\uff1a') && passwordPrompt.MatchString(line[max(0, i-secretAhead):i+n]) {
			return line[:i+n]
		}
	}
	return ""
}

// whose is which of the lines entered text is: the first that says the same, else the first at all.
func (l *shellLog) whose(text string) int {
	for i, e := range l.entered {
		if !e.stop && e.plain && squash(string(e.keys)) == squash(text) {
			return i
		}
	}
	return 0
}

// stands is how the line on the screen divides: the prompt before it, and its text. It is false where
// nothing says where the prompt ends.
func (l *shellLog) stands(line string) (prompt, text string, ok bool) {
	e := l.entered[0]
	if t, there := strings.CutPrefix(line, e.prompt); there && e.maybe != "" { // drawn again
		return e.prompt, strings.TrimSpace(t), true
	}
	if e.waited && !e.ahead && e.maybe == "" {
		if n, before, there := l.scr.Find(e.at); there && before == e.prompt {
			return e.prompt, l.textFrom(n, len(before)), true
		}
	}
	if v := l.levelAt(line); v != nil {
		return v.prompt, strings.TrimSpace(line[len(v.prompt):]), true
	}
	return "", "", false
}

// readHere reads a line at the place where the machine waited for it.
func (l *shellLog) readHere(e *entry, line, keys string) (text, prompt string, what sight) {
	if e.typed == 0 { // Enter alone: nothing, unless the line stood there already (an expansion to confirm)
		for _, v := range l.levels {
			if t, ok := strings.CutPrefix(e.prompt, v.prompt); ok && shellPrompt(v.prompt) && strings.TrimSpace(t) != "" {
				return strings.TrimSpace(t), v.prompt, shown
			}
		}
		if bare := line + " "; strings.TrimSpace(e.prompt) == "" { // line has lost the space that ends most prompts
			if v := l.levelAt(bare); v != nil && strings.TrimSpace(bare[len(v.prompt):]) == "" {
				return "", v.prompt, nothing // the prompt came after it
			}
		}
		return "", e.prompt, nothing
	}
	if e.plain && keys == "" { // spaces, or all erased again
		return "", e.prompt, nothing
	}
	if e.moved != "" && l.scr.Printed() != e.printed { // it was the end of the line after all
		return e.moved, e.prompt, shown
	}
	t, ok := "", false
	if n, before, there := l.scr.Find(e.at); there && before == e.prompt {
		t, ok = l.textFrom(n, len(before)), true
	}
	if u, there := l.after(e.prompt, !ok); there { // drawn again since: under a list of completions, after Ctrl-L
		if t, ok = u, true; e.plain && squash(t) == squash(keys) {
			return keys, e.prompt, shown
		}
	}
	if ok && e.plain && strings.TrimSpace(e.prompt) == "" && strings.HasPrefix(t, keys) {
		t = keys // what follows was printed by what ran then, before it was entered
	}
	if v := l.top(); ok && !e.plain && strings.TrimSpace(e.prompt) == "" && !l.scr.Pasting() && v != nil && v.cur != nil && v.cur.taken && (keys == "" || !begins(t, keys)) {
		return "", "", notYet // the shell reads nothing until what it runs has ended: that printed this
	}
	switch {
	case !ok || e.plain && (t == "" || !alike(t, keys) || strings.TrimSpace(e.prompt) == "" && !begins(t, keys)): // read without being shown, or printed by itself: it may yet come
		return "", "", notYet
	case t == "":
		return "", e.prompt, nothing
	case !l.scr.LastLine() && !l.scr.Pasting() && e.moved == "": // the machine moves down inside the line first
		e.moved, e.printed = t, l.scr.Printed()
		return "", "", notYet
	}
	return t, e.prompt, shown
}

// pick is a line's text: what was typed when that is what stands on the screen, which shows a tab as
// spaces and may be cut at the top, else what stands there.
func pick(shown, keys string, e *entry) string {
	if e.plain && keys != "" && squash(shown) == squash(keys) {
		return keys
	}
	return shown
}

// squash is s without its white space, which the screen shows its own way.
func squash(s string) string { return strings.Join(strings.Fields(s), "") }

// alike reports whether shown can be what the machine made of the keys: it starts as they do. An
// abbreviation written out is, and what a program printed after a hidden line is not.
func alike(shown, keys string) bool {
	a, _ := utf8.DecodeRuneInString(shown)
	b, _ := utf8.DecodeRuneInString(keys)
	return a == b
}

// begins reports whether one of the two is the beginning of the other.
func begins(a, b string) bool {
	a, b = squash(a), squash(b)
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

// from is the text from the place at to the end of the cursor's line, none when the place is gone.
func (l *shellLog) from(at termscreen.Mark) string {
	n, before, ok := l.scr.Find(at)
	if !ok {
		return ""
	}
	return l.textFrom(n, len(before))
}

// textFrom is the text from the n-th line above the cursor's, past its first skip bytes, to the end of the
// cursor's line.
func (l *shellLog) textFrom(n, skip int) string {
	var lines []string
	for i, t := range l.scr.Lines() {
		if t = strings.TrimRight(t, " "); i == n {
			t = l.cutRight(t)
			t = t[min(skip, len(t)):]
		}
		if lines = append(lines, t); i == n {
			break
		}
	}
	slices.Reverse(lines)
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// row is the line on the screen, without the prompt at its right end.
func (l *shellLog) row() string {
	line, _ := l.scr.Line(0)
	line = strings.TrimRight(line, " ")
	if l.right != "" {
		return l.cutRight(line)
	}
	v := l.levelAt(line)
	first, last := l.atEdge(line)
	if v == nil || last == "" || len(first) <= len(v.prompt) {
		return line
	}
	text := strings.TrimSpace(first[len(v.prompt):])
	if text == "" || !slices.ContainsFunc(l.entered, func(e *entry) bool {
		return e.plain && strings.HasSuffix(strings.TrimSpace(string(e.keys)), text)
	}) {
		return line
	}
	l.right = last // it came at once with what was typed ahead, so that it never stood there alone
	return first
}

// cutRight is a line without the prompt at its right end, where the last prompt had one: what stands at
// the edge of the terminal after a gap. Its text may have changed since, as a clock's does.
func (l *shellLog) cutRight(line string) string {
	if l.right == "" {
		return line
	}
	if cut, ok := strings.CutSuffix(line, l.right); ok && strings.HasSuffix(cut, " ") {
		return strings.TrimRight(cut, " ")
	}
	first, last := l.atEdge(line)
	if last == "" || len(last) > len(l.right)+8 || firstMark(last) != firstMark(l.right) && lastMark(last) != lastMark(l.right) {
		return line // what was typed reaches the edge
	}
	return first
}

// atEdge divides a line that reaches the edge of the terminal at its widest gap; last is empty for another.
func (l *shellLog) atEdge(line string) (first, last string) {
	width := 0
	for _, r := range line {
		width += termscreen.Width(r)
	}
	if width < l.cols-2 || width > l.cols {
		return line, ""
	}
	gap, at := 1, -1
	for i := 0; i < len(line); {
		n := len(line[i:]) - len(strings.TrimLeft(line[i:], " "))
		if n > gap {
			gap, at = n, i
		}
		i += max(n, 1)
	}
	if at < 0 {
		return line, ""
	}
	return line[:at], line[at+gap:]
}

// after is the text after the prompt of the nearest line that starts with it, or, when similar, with one
// like it.
func (l *shellLog) after(prompt string, similar bool) (string, bool) {
	if strings.TrimSpace(prompt) == "" {
		return "", false
	}
	for n, t := range l.scr.Lines() {
		if n >= maxLookBack {
			break
		}
		if strings.HasPrefix(t, prompt) || similar && len(t) >= len(prompt) && samePrompt(t[:len(prompt)], prompt) && utf8.ValidString(t[:len(prompt)]) {
			return l.textFrom(n, len(prompt)), true
		}
	}
	return "", false
}

// known is the prompt that p ends with, when that is one Beacon has seen: what stood before it on its row
// was printed without a new line.
func (l *shellLog) known(p string) string {
	for i := len(l.levels) - 1; i >= 0; i-- {
		if q := l.levels[i].prompt; len(strings.TrimSpace(q)) >= 3 && strings.HasSuffix(p, q) {
			return q
		}
	}
	if q, ok := strings.CutSuffix(p, "^C"); ok { // typed on, in the row of a line given up
		if v := l.levelAt(q); v != nil {
			return v.prompt
		}
		for _, e := range l.entered {
			if t, ok := strings.CutSuffix(q, string(e.keys)); ok && e.stop && e.plain && shellPrompt(t) {
				return t
			}
		}
	}
	return p
}

// levelAt is the deepest level whose prompt line starts with; nil for none.
func (l *shellLog) levelAt(line string) *level {
	for i := len(l.levels) - 1; i >= l.floor(); i-- {
		if v := l.levels[i]; v.starts(line) {
			return v
		}
	}
	return nil
}

// levelOf is the level whose prompt this is, -1 for none: the same text at any level before one that only
// resembles it.
func (l *shellLog) levelOf(prompt string) int {
	if strings.TrimSpace(prompt) == "" {
		return -1
	}
	for i := len(l.levels) - 1; i >= l.floor(); i-- {
		if l.levels[i].prompt == prompt || spaced(l.levels[i].prompt, prompt) {
			return i
		}
	}
	for i := len(l.levels) - 1; i >= l.floor(); i-- {
		if samePrompt(l.levels[i].prompt, prompt) && (shellPrompt(prompt) || asks(prompt)) {
			return i
		}
	}
	return -1
}

// spaced reports whether a is b with more spaces after it, which were typed before the command.
func spaced(a, b string) bool {
	return len(a) > len(b) && strings.HasSuffix(b, " ") && strings.TrimRight(a[len(b):], " ") == "" && a[:len(b)] == b
}

// enter takes a line read from the screen: a command of its own, or the next line of one.
func (l *shellLog) enter(text, prompt string, e *entry) {
	if l.state == 'B' && (prompt != "" || l.ownText == "") { // the marked shell names the command itself, and this is its text should it not
		if l.ownText != "" {
			l.ownText += "\n"
		}
		l.ownText += text
		l.enteredBy = e.by
		return
	}
	prompt = l.known(prompt)
	at := l.now()
	back, shown := l.since(e)
	v := l.top()
	if v != nil && v.cur != nil && !v.cur.lineless(back) && (l.goesOn(prompt, v.prompt, v.cur.Command.Command) ||
		strings.TrimSpace(prompt) == "" && (v.cur.open && (e.ahead || v.marks) || l.unfinished(v.cur.Command.Command) && shellPrompt(v.prompt))) {
		c := v.cur
		c.Command.Command += "\n" + text
		c.raw = nil
		if strings.TrimSpace(prompt) == "" {
			c.unseen = append(c.unseen, text)
		}
		l.input(l.inner(len(l.levels)-1), text)
		if c.open = v.marks || l.mayGoOn(c.Command.Command, v.prompt); !c.open {
			l.marker(c)
		}
		return
	}
	if strings.TrimSpace(prompt) == "" {
		c := l.inner(len(l.levels))
		if c != nil && c.hides() {
			l.drop(text)
			return
		}
		if n := len(l.loose); n > 0 && !l.loose[n-1].shut { // the output of the one before it ends where this one stands
			l.loose[n-1].raw = cutLastLine(l.loose[n-1].raw, "")
		}
		within := ""
		if c != nil {
			within = c.Command.Command
			c.raw, c.echo = c.raw[:bytes.LastIndexByte(c.raw, '\n')+1], true // the line's echo is no output
		} else if len(l.levels) == 0 {
			within = l.base
		}
		r := l.newCommand(text, within, e.by, at)
		r.edited, r.behind, r.printed = !e.plain, e.behind, l.scr.Printed()
		l.loose = append(l.loose, r)
		return
	}
	l.inputs("")
	i := l.levelOf(prompt)
	last := len(l.levels) - 1
	if i < 0 && last >= l.floor() {
		c := v.cur
		if c == nil || staysHere(c.Command.Command) || asks(v.prompt) && !shellPrompt(v.prompt) || len(l.levels) >= maxDepth {
			i = last // the same shell with another prompt, or the next question
		}
	}
	if i < 0 {
		l.levels = append(l.levels, &level{})
		i = len(l.levels) - 1
	} else {
		l.pop(i, back, l.levels[i].prompt, shown)
		l.finish(l.levels[i], back, prompt, shown)
	}
	v = l.levels[i]
	if v.guess = v.guess && v.prompt == prompt; v.prompt == "" && (e.ahead || e.sooner) {
		v.guess, v.led = true, l.ahead(e)
	}
	v.prompt = prompt
	within := ""
	if c := l.inner(i); c != nil {
		within = c.Command.Command
		l.input(c, text)
	} else {
		within = l.base
	}
	v.cur = l.newCommand(text, within, e.by, at)
	v.cur.early, v.cur.ahead = e.early, e.ahead || e.sooner || e.prompt != prompt
	if v.cur.open = v.marks || l.mayGoOn(text, prompt); !v.cur.open {
		l.marker(v.cur)
	}
}

// hidesRe is a command that has the terminal show nothing of what is typed, and readsRe each line it takes so.
var (
	hidesRe = regexp.MustCompile(`\bstty\b[^;|&]*\s-echo\b|\bread\b[^;|&]*\s-[a-zA-Z]*s`)
	readsRe = regexp.MustCompile(`\bread\b`)
)

// hides reports whether the line that r gets is one it means to hide, though the terminal still showed it:
// it was typed before the terminal had been told not to. It counts them.
func (r *running) hides() bool {
	text := r.Command.Command
	if !hidesRe.MatchString(text) || r.hid >= max(len(readsRe.FindAllString(text, -1)), 1) {
		return false
	}
	r.hid++
	return true
}

// ahead is what has been typed after e, a line each with a new line before it.
func (l *shellLog) ahead(e *entry) string {
	var b strings.Builder
	for _, o := range append(slices.Clone(l.entered), l.line) {
		if o != nil && o != e && o.plain {
			b.WriteString("\n" + string(o.keys))
		}
	}
	return b.String()
}

// lineless reports whether nothing at all was printed on lines of its own since the command was entered,
// up to back bytes ago, which a line that goes on needs. It is false for one that has printed.
func (r *running) lineless(back int) bool {
	raw := r.raw[:max(len(r.raw)-back, 0)]
	out := strings.Split(strings.TrimPrefix(clean(string(raw)), "\n"), "\n")
	return len(out) > 1 && strings.TrimSpace(strings.Join(out[:len(out)-1], "")) != ""
}

func (l *shellLog) newCommand(text, within string, by *Actor, at time.Time) *running {
	l.begun++
	r := &running{Command: Command{Command: text, Within: within, Started: at, Offset: l.rec.offset(), begun: l.begun}}
	if by != nil {
		r.By, r.byKey = by.Name, by.Key
	}
	return r
}

// marker puts the command into the recording as a marker, once: where it runs.
func (l *shellLog) marker(r *running) {
	if !r.marked && r.Command.Command != "" {
		r.marked = true
		l.rec.event("m", r.Command.Command)
	}
}

// input notes a line entered inside c.
func (l *shellLog) input(c *running, text string) {
	if c != nil && len(c.Inputs) < maxInputs {
		c.Inputs = append(c.Inputs, text)
	}
}

// around is the prompt that stands in line, when that line holds nothing else but keys: some of them were
// echoed before the prompt came, and the rest, or all of them again, after it. after is what follows it.
func around(line, keys string) (prompt, after string, ok bool) {
	n := 0
	for n < len(line) && n < len(keys) && line[n] == keys[n] {
		n++
	}
	for ; n > 0; n-- {
		for _, k := range []string{keys, keys[n:]} {
			if p, there := strings.CutSuffix(line[n:], k); there && k != "" && (shellPrompt(p) || asks(p) || themed(p)) {
				return p, k, true
			}
		}
	}
	return "", "", false
}

// beforeText is what stands before text in line, when text is all that follows: but for what a prompt puts
// at the end of its row.
func beforeText(line, text string) (string, bool) {
	if p, ok := strings.CutSuffix(line, text); ok {
		return p, true
	}
	p, after, ok := strings.Cut(line, text)
	return p, ok && strings.HasPrefix(after, "  ")
}

// unasked is told of a new line that no Enter asked for, line being the text above it. It shows that an
// open command runs, and what became of the lines typed ahead: a shell shows each again at its prompt as
// it reads it, or, where the terminal had echoed it already, prints what it does.
func (l *shellLog) unasked(line string, taken bool) {
	if l.opens() && line != "" && !l.goesOn(line+" ", l.first(), l.openText()) {
		if c := l.top().cur; !l.unfinished(c.Command.Command) || !shellPrompt(l.top().prompt) || sqlRe.MatchString(l.top().prompt) {
			c.open = false
			l.marker(c)
		}
	}
	if len(l.loose) == 0 || l.state == 'B' {
		return
	}
	if i, p := l.reread(line, taken); i >= 0 {
		r, rest := l.loose[i], l.loose[i+1:]
		l.loose = l.loose[:i] // read by the program that ran then
		l.inputs("")
		l.loose = rest
		l.again(r, p)
		return
	}
	prompt, rest := "", ""
	if v := l.levelAt(line); v != nil {
		prompt, rest = v.prompt, strings.TrimSpace(line[len(v.prompt):])
	}
	if rest != "" { // something was printed after the prompt: the first of them runs
		r := l.loose[0]
		l.loose = l.loose[1:]
		l.again(r, prompt)
		if v := l.top(); v.cur != nil {
			v.cur.raw = []byte("\n" + rest)
		}
	}
}

// reread is which of the lines that came without a prompt stands in line now, read at the prompt before it;
// -1 for none. The longest counts: another may be its end. Where a line editor has taken the line, the
// oldest of them is it if it ends the line, whatever the prompt.
func (l *shellLog) reread(line string, taken bool) (i int, prompt string) {
	i = -1
	v := l.levelAt(line)
	for n, r := range l.loose {
		text := r.Command.Command
		p, ok := beforeText(line, text)
		if !ok || strings.TrimSpace(p) == "" || i >= 0 && len(text) <= len(l.loose[i].Command.Command) {
			continue
		}
		first := n == len(l.loose)-1 && len(text) >= 4 && strings.TrimSpace(clean(string(r.raw))) == strings.TrimSpace(clean(line)) // since it was typed
		if p = l.known(p); v != nil && strings.TrimSpace(line[len(v.prompt):]) == text || l.levelOf(p) >= 0 || shellPrompt(p) || first || taken && n == 0 {
			i, prompt = n, p
		}
	}
	return i, prompt
}

// again enters a line that was typed ahead, at the prompt where it turned out to be read. Those that
// follow it wait on.
func (l *shellLog) again(r *running, prompt string) {
	rest := l.loose
	l.loose = nil
	e := &entry{ahead: true}
	if r.By != "" {
		e.by = &Actor{Name: r.By, Key: r.byKey}
	}
	l.enter(r.Command.Command, prompt, e)
	l.loose = rest
}

// inputs files the lines that came without a prompt as what they were entered inside: nothing read them
// at a prompt before this one.
func (l *shellLog) inputs(prompt string) {
	l.shut(nil, prompt)
	for _, r := range l.loose {
		l.end(r)
	}
	l.loose = nil
}

// shut is told that what the lines without a prompt were entered in ended, and prompt stands there now:
// they are inputs of c, if they were entered inside it, and what is printed from now on is not theirs.
func (l *shellLog) shut(c *running, prompt string) {
	for i, r := range l.loose {
		if r.shut {
			continue
		}
		if r.shut = true; i == len(l.loose)-1 && prompt != "" {
			r.raw = cutLastLine(r.raw, prompt)
		}
		for _, o := range append([]*running{c}, l.under()...) {
			if o != nil && o.Command.Command == r.Within {
				l.input(o, r.Command.Command)
				break
			}
		}
	}
}

// under are the commands that run, the deepest first.
func (l *shellLog) under() []*running {
	var out []*running
	for i := len(l.levels) - 1; i >= 0; i-- {
		if c := l.levels[i].cur; c != nil {
			out = append(out, c)
		}
	}
	if l.cur != nil {
		out = append(out, l.cur)
	}
	return out
}

// promptBack looks whether the prompt of a level stands at the cursor again, after what the machine sent:
// its command has ended, and with it all that ran inside it. A prompt that only resembles the level's (in
// another directory, say) counts once nothing more comes (rested): it may be the first half of another.
func (l *shellLog) promptBack(rested bool) {
	if l.line != nil && l.line.waited && !l.line.ahead || l.state == 'B' || len(l.levels) == 0 || l.scr.Alternate() && !l.reads() {
		return
	}
	at, here := l.scr.Before(), l.scr.Cursor()
	if strings.TrimSpace(at) == "" || !l.below && l.scr.SameRow(here, l.readAt) {
		return
	}
	like := rested && (endsAsPrompt(at) || asks(at) || themed(at) && (len(l.entered) == 0 || !l.scr.SameRow(here, l.entered[0].at)))
	for i := len(l.levels) - 1; i >= l.floor(); i-- {
		v := l.levels[i]
		if strings.TrimSpace(v.prompt) == "" || v.marks && v.cur != nil && l.ends { // it says so itself; a shell inside can have its prompt from it
			continue
		}
		v.starts(at)
		for len(l.loose) > 0 && v.cur != nil && strings.HasPrefix(at, v.prompt+v.prompt) { // typed ahead, and printed nothing
			r := l.loose[0]
			l.loose = l.loose[1:]
			l.again(r, v.prompt)
			at = at[len(v.prompt):]
		}
		same := at == v.prompt || spaced(v.prompt, at) || len(strings.TrimSpace(v.prompt)) >= 3 && strings.HasSuffix(at, v.prompt)
		if !same && (v.cur == nil || !like || !samePrompt(at, v.prompt)) {
			continue
		}
		if i == len(l.levels)-1 && (v.cur == nil || v.cur.answered(v.prompt)) {
			return
		}
		prompt := at
		if strings.HasSuffix(at, v.prompt) {
			prompt = v.prompt
		}
		l.pop(i, 0, prompt, l.last)
		l.finish(v, 0, prompt, l.last)
		v.prompt = prompt
		return
	}
}

// rest is promptBack once the machine has sent nothing for a while.
func (l *shellLog) rest() {
	if l.sent > 0 && l.now().Sub(l.last) >= quietAfter {
		l.promptBack(true)
	}
}

// pop ends the levels above the i-th, and what runs in them.
func (l *shellLog) pop(i, back int, prompt string, at time.Time) {
	for n := len(l.levels) - 1; n > i; n-- {
		l.finish(l.levels[n], back, prompt, at)
	}
	l.levels = l.levels[:min(i+1, len(l.levels))]
}

// answered takes the prompt by which the machine answered Ctrl-C out of what it sent to a line entered
// before that, and reports whether nothing else has come: the line runs yet.
func (r *running) answered(prompt string) bool {
	if !r.early {
		return false
	}
	rest, ok := strings.CutPrefix(strings.TrimLeft(clean(string(r.raw)), "\n"), strings.TrimRight(prompt, " "))
	if ok {
		r.raw, r.early = []byte(strings.TrimLeft(rest, " ")), false
	}
	return ok && strings.TrimSpace(rest) == ""
}

// finish ends the command of a level: its output is what came up to back bytes ago, without the prompt
// that ended it.
func (l *shellLog) finish(v *level, back int, prompt string, at time.Time) {
	r := v.cur
	if r == nil {
		return
	}
	v.cur = nil
	l.shut(r, prompt)
	if !r.full {
		r.raw = r.raw[:max(len(r.raw)-back, 0)]
	}
	r.raw = cutLastLine(r.raw, prompt)
	r.answered(prompt)
	r.Ms = max(at.Sub(r.Started).Milliseconds(), 0)
	l.end(r)
}

// partialRe is what zsh prints before its prompt to end a line that a program left open: a mark, and
// spaces to the end of the row.
var partialRe = regexp.MustCompile(`(?:\x1b\[[0-9;]*m)*[%#](?:\x1b\[[0-9;]*m)* +\r \r`)

// cutLastLine is what the machine sent without its last line, where the next prompt stands. What a program
// printed before the prompt without ending the line stays.
func cutLastLine(raw []byte, prompt string) []byte {
	raw = partialRe.ReplaceAll(raw, []byte("\n"))
	i := bytes.LastIndexByte(raw, '\n')
	last := clean(string(raw[i+1:]))
	if rest, ok := strings.CutSuffix(last, prompt); ok && prompt != "" && rest != "" {
		return append(raw[:i+1:i+1], rest...)
	}
	return raw[:max(i, 0)]
}

// end files a command that ended, or that the session ended.
func (l *shellLog) end(r *running) {
	l.marker(r)
	c := r.Command
	out := strings.TrimPrefix(clean(string(r.raw)), "\n")
	if r.ahead {
		out = strings.TrimPrefix(out, c.Command+"\n")
	}
	for _, u := range r.unseen {
		next, ok := strings.CutPrefix(out, "> ")
		if !ok {
			next, ok = strings.CutPrefix(out, "? ")
		}
		if ok {
			out = strings.TrimPrefix(next, u+"\n")
		}
	}
	c.Output = strings.TrimRight(out, " \t\n")
	l.file(c, r.full)
}

func (l *shellLog) file(c Command, cut bool) {
	if strings.TrimSpace(c.Command) == "" { // the marks named none, and nothing showed it
		return
	}
	if l.kept+len(c.Output) > maxOutputs {
		c.Output, cut = "", true
	}
	l.kept += len(c.Output)
	l.full = l.full || cut
	if len(l.commands) < maxCommands {
		l.commands = append(l.commands, c)
	} else {
		l.full = true
	}
	if l.ended != nil {
		l.ended(c)
	}
}

// mark takes a mark and reports whether it was Beacon's own, which is not shown to the user.
func (l *shellLog) mark(body string) bool {
	kind, rest, _ := strings.Cut(body, ";")
	switch {
	case rest == markKey || strings.HasPrefix(rest, markKey+";"):
		rest = strings.TrimPrefix(strings.TrimPrefix(rest, markKey), ";")
	case kind == "D" && strings.HasSuffix(rest, ";"+markKey):
		rest = strings.TrimSuffix(rest, ";"+markKey)
	default:
		l.foreign(kind, rest)
		return false
	}
	switch kind {
	case "A": // a new prompt; one drawn again (after a resize, say) repeats only B
		if l.state != 'C' { // else a shell inside took Beacon's prompt over with its environment
			l.state, l.atStart, l.ownText, l.enteredBy = 'B', false, "", nil
		}
	case "B":
		if l.state != 'C' {
			if l.state = 'B'; l.ownText == "" {
				l.start, l.atStart = l.scr.Cursor(), true
			}
		}
	case "C":
		l.runs(strings.TrimSpace(newLines(rest)))
	case "D":
		l.ran(rest)
	}
	return true
}

// newLines is s with its lines ended by \n alone: the terminal of the machine makes \r\n of each in what
// passes through it, a mark's text too.
func newLines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// runs takes the C mark: the marked shell runs text.
func (l *shellLog) runs(text string) {
	if l.cur != nil { // the line before it, of several entered together
		l.endOwn()
	}
	if l.enteredBy == nil && l.ownText == "" && len(l.entered) > 0 { // entered, and not echoed on a line of its own
		if l.atStart {
			l.ownText = l.from(l.start)
		}
		i := l.whose(cmp.Or(text, l.ownText))
		l.enteredBy, l.entered = l.entered[i].by, l.entered[i+1:]
	}
	switch {
	case text == "": // the history is off
		if text = l.ownText; text == "" && len(l.loose) > 0 {
			text = l.loose[0].Command.Command
		}
	case text == l.told && l.ownText != "" && squash(l.ownText) != squash(text) && !strings.ContainsAny(l.ownText, "!^"):
		text = l.ownText // the history took no more, and tells its last line again
	default:
		l.told = text
	}
	if l.line != nil { // half typed as the command started
		l.line.waited, l.line.ahead = false, true
	}
	by := l.enteredBy
	i := slices.IndexFunc(l.loose, func(r *running) bool { return squash(r.Command.Command) == squash(text) })
	if i < 0 && l.ownText == "" && len(l.loose) > 0 && l.loose[0].edited { // what the shell has made of its keys
		i = 0
	}
	if i >= 0 { // typed ahead, and read now
		if r := l.loose[i]; r.By != "" {
			by = &Actor{Name: r.By, Key: r.byKey}
		}
		rest := l.loose[i+1:]
		l.loose = l.loose[:i]
		l.inputs("")
		l.loose = rest
	}
	l.state, l.atStart, l.ownText, l.enteredBy = 'C', false, "", nil
	l.levels = nil
	l.cur = l.newCommand(text, l.base, by, l.now())
	if len(l.loose) > 0 && l.cur.hides() {
		l.loose = l.loose[1:]
	}
	for i, r := range l.loose {
		if r.Within == "" { // entered before the mark came, and for the command, or after it
			r.Within, r.Started = text, l.cur.Started.Add(time.Duration(i+1)*time.Microsecond)
		}
	}
	l.marker(l.cur)
}

// ran takes the D mark: the marked shell's command ended with status.
func (l *shellLog) ran(status string) {
	if l.cur != nil {
		if n, err := strconv.Atoi(status); err == nil {
			l.cur.Exit = &n
		}
		l.endOwn()
	}
	l.state = 0
}

// endOwn ends the marked shell's command, and all that ran inside it.
func (l *shellLog) endOwn() {
	now := l.now()
	if v := l.top(); v != nil {
		l.pop(-1, 0, "", now)
	}
	r := l.cur
	l.cur = nil
	l.shut(r, "")
	r.Ms = now.Sub(r.Started).Milliseconds()
	r.Output = clean(string(r.raw))
	l.file(r.Command, r.full)
}

// foreign takes a mark of a shell that prints its own (fish 4, or a terminal's integration in someone's
// startup files): when the command read from the screen starts, and how it ended. The command's text it may
// carry is not taken: any program can print it.
func (l *shellLog) foreign(kind, rest string) {
	switch kind {
	case "C":
		if len(l.entered) > 0 && l.reads() { // entered at the end of a full row, where the shell prints no new line
			l.newLine(false)
		}
		if v := l.top(); v != nil && v.cur != nil {
			v.marks, v.cur.open = true, false
			l.marker(v.cur)
		}
	case "D":
		l.ends = true
		for i := len(l.levels) - 1; i >= 0; i-- {
			v := l.levels[i]
			if !v.marks || v.cur == nil {
				continue
			}
			status, _, _ := strings.Cut(rest, ";")
			if n, err := strconv.Atoi(status); err == nil {
				v.cur.Exit = &n
			}
			now := l.now()
			l.pop(i, 0, "", now)
			r := v.cur
			v.cur = nil
			r.Ms = max(now.Sub(r.Started).Milliseconds(), 0)
			l.end(r)
			return
		}
	}
}

// running are the commands that run now, the outermost first.
func (l *shellLog) running() []Command {
	l.mu.Lock()
	defer l.mu.Unlock()
	defer func() { l.guard(recover()) }()
	if l.closed || l.broken {
		return nil
	}
	l.rest()
	var out []Command
	for _, r := range l.under() {
		if !r.open && r.Command.Command != "" {
			c := r.Command
			c.Inputs = nil
			out = append(out, c)
		}
	}
	slices.Reverse(out)
	return out
}

// command finds an ended command by where it starts in the recording, and its text.
func (l *shellLog) command(c store.CommandRecord) (Command, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return matchCommand(l.commands, c)
}

// done ends the log as the session ends, and returns the commands in the order they started: those still
// running are the last to be told to ended, without an exit status. A command that waited for its next
// line never ran, and is none.
func (l *shellLog) done() ([]Command, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.closed {
		l.closed = true
		l.wind()
	}
	out := slices.Clone(l.commands)
	slices.SortFunc(out, func(a, b Command) int { return cmp.Or(a.Started.Compare(b.Started), a.begun-b.begun) })
	return out, l.full
}

// wind files what runs yet when the session ends.
func (l *shellLog) wind() {
	defer func() { l.guard(recover()) }()
	if !l.broken {
		if l.long != nil {
			l.longMark([]byte{'\a'})
		}
		l.promptBack(true)
		if len(l.entered) > 0 && l.entered[0].maybe != "" {
			l.enter(l.entered[0].maybe, l.entered[0].prompt, l.entered[0])
		}
		l.inputs("")
		now := l.now()
		for i := len(l.levels) - 1; i >= 0; i-- {
			v := l.levels[i]
			r := v.cur
			if r == nil {
				continue
			}
			if typing := r.open && l.unfinished(r.Command.Command) && shellPrompt(v.prompt) && !sqlRe.MatchString(v.prompt); !typing {
				r.Ms = max(now.Sub(r.Started).Milliseconds(), 0)
				l.end(r)
			}
		}
		l.levels = nil
		if l.cur != nil {
			l.endOwn()
		} else if l.state == 'B' && l.ownText != "" && !l.unfinished(l.ownText) { // taken, but the session ended before it said so
			l.end(l.newCommand(l.ownText, "", l.enteredBy, now))
		}
	}
}

// lineKey is what a key does to the line being typed.
type lineKey uint8

const (
	keyText      lineKey = iota // text, which the line takes as it is
	keyErase                    // Backspace
	keyKill                     // Ctrl-U
	keyEdit                     // any other: Tab, an arrow, Ctrl-R, Alt-B
	keyEnter                    // Enter
	keyInterrupt                // Ctrl-C
)

// keyReader tells the keys in what is typed into a terminal. What a terminal answers by itself (where its
// cursor is, what it can do, that it has the focus, where the mouse is) is no key.
type keyReader struct {
	state  uint8  // 0 none, 1 after ESC, 2 in a control sequence, 3 after ESC O, 4 in a string, 5 after ESC in one
	seq    []byte // the control sequence's own bytes
	paste  bool   // between the marks of pasted text
	cr     bool   // the last byte pasted was a carriage return
	mouse  int    // bytes of an old mouse report still to come
	inside bool   // the program asked for those marks, so that a new line in the text enters nothing
}

func (k *keyReader) read(p []byte, pasting bool, each func(lineKey, []byte)) {
	for i := 0; i < len(p); i++ {
		c := p[i]
		if k.mouse > 0 {
			k.mouse--
			continue
		}
		switch k.state {
		case 1:
			switch k.state = 0; c {
			case '[':
				k.state, k.seq = 2, k.seq[:0]
			case 'O':
				k.state = 3
			case ']', 'P', '_', '^':
				k.state = 4
			case 0x1b:
				k.state = 1
				each(keyEdit, nil)
			case '\r', '\n':
				each(keyEdit, nil)
				each(keyEnter, nil)
			default:
				each(keyEdit, nil)
			}
			continue
		case 2:
			if c < 0x40 || c > 0x7e {
				if len(k.seq) < 64 {
					k.seq = append(k.seq, c)
				}
				continue
			}
			k.state = 0
			k.sequence(c, pasting, each)
			continue
		case 3:
			k.state = 0
			if c == 'M' { // the number pad's Enter
				each(keyEnter, nil)
			} else {
				each(keyEdit, nil)
			}
			continue
		case 4:
			switch c {
			case 0x1b:
				k.state = 5
			case 0x07:
				k.state = 0
			}
			continue
		case 5:
			k.state = 0
			if c != '\\' {
				k.state = 1
				i--
			}
			continue
		}
		switch {
		case c == 0x1b:
			k.state = 1
		case c == '\r' || c == '\n':
			if !k.paste || !k.inside {
				each(keyEnter, nil)
			} else if c == '\r' || !k.cr {
				each(keyText, []byte{'\n'})
			}
		case k.paste && c == '\t':
			each(keyText, []byte{c})
		case c == 0x7f || c == 0x08:
			each(keyErase, nil)
		case c == 0x15:
			each(keyKill, nil)
		case c == 0x03:
			each(keyInterrupt, nil)
		case c == 0x04 || c == 0x0c || c == 0x0e || c == 0x1a || c == 0:
			if c == 0x0e { // Ctrl-N takes a line from the history
				each(keyEdit, nil)
			} // Ctrl-D, Ctrl-L and Ctrl-Z change no line
		case c < 0x20:
			each(keyEdit, p[i:i+1])
		default:
			j := i + 1
			for j < len(p) && p[j] >= 0x20 && p[j] != 0x7f {
				j++
			}
			each(keyText, p[i:j])
			i = j - 1
		}
		k.cr = c == '\r'
	}
}

// sequence tells what a control sequence is, c being its last byte.
func (k *keyReader) sequence(c byte, pasting bool, each func(lineKey, []byte)) {
	first := byte(0)
	if len(k.seq) > 0 {
		first = k.seq[0]
	}
	switch {
	case c == '~' && string(k.seq) == "200":
		k.paste, k.inside, k.cr = true, pasting, false
	case c == '~' && string(k.seq) == "201":
		k.paste = false
	case c == 'c' || c == 'n' || c == 't' || c == 'y' || c == 'I' && first == 0 || c == 'O' && first == 0 || first == '?' || first == '>' || first == '<':
	case c == 'R' && bytes.IndexByte(k.seq, ';') > 0 && !bytes.HasPrefix(k.seq, []byte("1;")): // where the cursor is
	case c == 'M' && first == 0:
		k.mouse = 3
	default:
		each(keyEdit, nil)
	}
}

// transferCommand is a command that copies files rather than runs anything else: scp's and rsync's
// server side. Op is upload or download; Path where.
type transferCommand struct {
	op, path, protocol string
}

// classifyTransfer reads an exec request: scp -t PATH is an upload, scp -f PATH a download; rsync
// --server is an upload, with --sender a download. Anything with shell syntax beyond the plain words of
// such a command is a command like any other.
func classifyTransfer(command string) transferCommand {
	if strings.ContainsAny(command, ";&|`$()<>\n\\\"'*?") {
		return transferCommand{}
	}
	f := strings.Fields(command)
	if len(f) < 2 {
		return transferCommand{}
	}
	switch path.Base(f[0]) {
	case "scp":
		var op string
		for _, a := range f[1:] {
			if !strings.HasPrefix(a, "-") {
				break
			}
			if strings.Contains(a, "t") {
				op = store.TransferUpload
			} else if strings.Contains(a, "f") {
				op = store.TransferDownload
			}
		}
		if op == "" {
			return transferCommand{}
		}
		return transferCommand{op: op, path: f[len(f)-1], protocol: "scp"}
	case "rsync":
		if f[1] != "--server" {
			return transferCommand{}
		}
		op := store.TransferUpload
		for _, a := range f[2:] {
			if a == "--sender" {
				op = store.TransferDownload
			}
		}
		return transferCommand{op: op, path: f[len(f)-1], protocol: "rsync"}
	}
	return transferCommand{}
}
