//go:build darwin || linux

package sshgate

import (
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The capture over real shells: each case starts a program on a terminal of its own, with a home
// directory of its own, types into it as a person does, and says which commands must come of it.

// ptyShell is a program on a pseudo-terminal, what it prints and what is typed given to a shellLog as a
// session gives them.
type ptyShell struct {
	t      *testing.T
	log    *shellLog
	master *os.File
	mu     sync.Mutex
	out    strings.Builder
	last   time.Time
	ended  chan struct{}
	cmd    *exec.Cmd
	gate   *os.File // the pipe in its home that "grep -q . gate" reads: a command that runs until a step opens it
	began  time.Time
	now    time.Time     // the log's clock: when what passes now did
	ahead  time.Duration // how far the log's clock is ahead of the machine's
	shell  int           // the process group of the shell started, which holds the terminal at its prompt
	held   int           // the one that held it when the last key was typed
	cooked bool          // the shell has no line editor: the terminal keeps the line at its prompt
	ready  string        // what it prints last at its prompt, where the prompt is not the end
	cast   []moment      // what passed, for the replays
}

// startTerminal starts a shell on a terminal of cols by 24, in an empty home directory.
func startTerminal(t *testing.T, cols int, sh ptyKind) *ptyShell {
	t.Helper()
	path, err := exec.LookPath(sh.args[0])
	if err != nil {
		t.Skipf("no %s here", sh.args[0])
	}
	if bash := newBash(); sh.args[0] == "bash" && bash != "" {
		path = bash
	}
	master, slave, err := openPTY()
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	home, err := os.MkdirTemp("", "beacon-capture") // not t.TempDir: a shell killed at the end may still write there
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	for name, text := range sh.files {
		if err := os.WriteFile(filepath.Join(home, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Mkfifo(filepath.Join(home, "gate"), 0o600); err != nil {
		t.Fatal(err)
	}
	gate, err := os.OpenFile(filepath.Join(home, "gate"), os.O_RDWR, 0) // for both, so that neither end waits for the other to open it
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gate.Close() })
	x := &ptyShell{t: t, gate: gate, master: master, ended: make(chan struct{}), cooked: sh.cooked, ready: sh.ready, began: time.Now(), now: time.Now()}
	x.log = newShellLog(nil, func() time.Time { return x.now }, cols, 24)
	x.setSize(cols, 24)
	bin := "/usr/bin:/bin:/usr/sbin:/sbin"
	if bash := newBash(); bash != "" {
		bin = filepath.Dir(bash) + ":" + bin
	}
	x.cmd = exec.Command(path, sh.args[1:]...)
	x.cmd.Dir = home
	x.cmd.Env = append([]string{"HOME=" + home, "ZDOTDIR=" + home, "PATH=" + bin, "TERM=xterm-256color", "LANG=en_US.UTF-8",
		"HISTFILE=" + filepath.Join(home, "history"), "BASH_SILENCE_DEPRECATION_WARNING=1", "PS1=me@box:$ ", "INPUTRC=/dev/null", "SHELL=/bin/sh", "SCREENDIR=" + filepath.Join(home, "s")}, sh.env...)
	x.cmd.Stdin, x.cmd.Stdout, x.cmd.Stderr = slave, slave, slave
	x.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := x.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = slave.Close()
	go func() {
		defer close(x.ended)
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				x.mu.Lock()
				x.pass("o" + string(buf[:n]))
				x.log.output(buf[:n])
				x.out.Write(buf[:n])
				x.last = time.Now()
				x.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(x.close)
	x.shell = x.cmd.Process.Pid
	x.wait("", atPrompt)
	return x
}

// pass keeps what passes now, for the replays, and sets the log's clock by it; x.mu is held.
func (x *ptyShell) pass(what string) {
	x.now = time.Now().Add(x.ahead)
	x.cast = append(x.cast, moment{x.now.Sub(x.began), what})
}

func (x *ptyShell) setSize(cols, rows int) {
	_ = unix.IoctlSetWinsize(int(x.master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(rows), Col: uint16(cols)})
}

// close kills all that runs on the terminal: a shell inside another, in a process group of its own, may
// outlive that one on Linux and keep the terminal open.
func (x *ptyShell) close() {
	if x.cmd.ProcessState == nil {
		_ = exec.Command("pkill", "-KILL", "-s", strconv.Itoa(x.cmd.Process.Pid)).Run()
		_ = syscall.Kill(-x.cmd.Process.Pid, syscall.SIGKILL)
		_, _ = x.cmd.Process.Wait()
	}
	_ = x.master.Close()
	select {
	case <-x.ended:
	case <-time.After(5 * time.Second): // reading a terminal does not end as it is closed here
		x.t.Log("something still has the terminal open")
	}
}

// A state is what the terminal is left at by what was typed: what a program that is ready for the next key
// has printed and how it has set the terminal. Silence says nothing of that: a busy machine is silent too,
// and the terminal echoes what it is sent whoever will read it.
type state func(x *ptyShell, line string) bool

// atPrompt is the shell that was started, at its prompt.
func atPrompt(x *ptyShell, line string) bool {
	if x.ready == "" && !prompted(line) {
		return false
	}
	out := x.out.String()
	lines, _ := x.mode()
	return strings.Contains(out[strings.LastIndexByte(out, '\n')+1:], x.ready) && x.holds() == x.shell && lines == x.cooked
}

// atInnerPrompt is a shell inside that one, at its prompt.
func atInnerPrompt(x *ptyShell, line string) bool { return prompted(line) && x.holds() != x.shell }

// markAsWritten is what the launcher adds to bash's prompt, as dash prints it: it knows none of bash's escapes.
const markAsWritten = `\[\033]133;B;aid=beacon\007\]`

// prompted reports whether line ends with a prompt of the shells below, or the one sh has when it is given
// none.
func prompted(line string) bool {
	line = strings.TrimRight(strings.TrimSuffix(strings.TrimRight(line, " "), markAsWritten), " ")
	return strings.HasSuffix(line, "$") || strings.HasSuffix(line, "#") || strings.HasSuffix(line, "%1~")
}

// atMore is a line that is not a whole command, and the prompt for more of it.
func atMore(_ *ptyShell, line string) bool {
	return !prompted(line) && (strings.HasSuffix(line, "> ") || strings.HasSuffix(line, "? "))
}

// atProgram is a program that has the terminal, whatever it printed: what is typed now is for it.
func atProgram(x *ptyShell, _ string) bool { return x.holds() != x.shell }

// atStarted is a program the last line started: the line is shown to its end, the shell has let go of the
// terminal, and what is typed now is for the program, or ahead.
func atStarted(x *ptyShell, _ string) bool {
	return strings.Contains(x.out.String(), "\n") && x.holds() != x.held
}

// atHidden is a program that waits for a line the terminal does not echo.
func atHidden(x *ptyShell, _ string) bool {
	lines, echo := x.mode()
	return lines && !echo
}

// atKeys is a program that reads each key as it is typed.
func atKeys(x *ptyShell, _ string) bool {
	lines, _ := x.mode()
	return x.holds() != x.shell && !lines
}

// atScreen is GNU screen begun: at the prompt of the shell in it, or at the notice some versions show first,
// which a space ends.
func atScreen(x *ptyShell, line string) bool {
	return atInnerPrompt(x, line) || atKeys(x, line) && strings.Contains(x.out.String(), "Press Space")
}

// atScreenPrompt is its shell after that space: at the prompt the notice hid, or with the space behind the
// prompt that was there.
func atScreenPrompt(x *ptyShell, line string) bool { return atInnerPrompt(x, line) || line == " " }

// atDrawn is something printed, by a program that was there before the key and reads it when it can.
func atDrawn(x *ptyShell, _ string) bool { return x.out.Len() > 0 }

// atEnd is a program whose last line ends with text, but for spaces: some indent the next line themselves.
func atEnd(text string) state {
	return func(x *ptyShell, line string) bool {
		return x.holds() != x.shell && strings.HasSuffix(strings.TrimRight(line, " "), text)
	}
}

// atTyped is the shell at its prompt, with text after it that was typed before it.
func atTyped(text string) state {
	return func(x *ptyShell, line string) bool {
		i := strings.LastIndex(line, text)
		return i >= 0 && atPrompt(x, line[:i])
	}
}

// holds is the process group that has the terminal.
func (x *ptyShell) holds() int {
	n, _ := unix.IoctlGetInt(int(x.master.Fd()), unix.TIOCGPGRP)
	return n
}

// mode is whether the terminal gathers what is typed into lines, and whether it shows it.
func (x *ptyShell) mode() (lines, echo bool) {
	m, err := unix.IoctlGetTermios(int(x.master.Fd()), getTermios)
	return err == nil && m.Lflag&unix.ICANON != 0, err == nil && m.Lflag&unix.ECHO != 0
}

// wait waits until the program has printed want since the last key and the terminal is at what is said, and
// all of it is read. The log's clock then goes on as if a person had looked at it before the next key.
func (x *ptyShell) wait(want string, at state) {
	x.t.Helper()
	const settled, looks = 25 * time.Millisecond, 100 * time.Millisecond
	there := func() bool { // some shells print escapes between a line and its output
		out := x.out.String()
		bare := strings.ReplaceAll(escapes.ReplaceAllString(out, ""), "\r\n", "\n")
		return out != "" && (strings.Contains(out, want) || strings.Contains(strings.ReplaceAll(bare, "\r", ""), want)) && at(x, bare[strings.LastIndexByte(bare, '\n')+1:])
	}
	for deadline := time.Now().Add(testWait); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		x.mu.Lock()
		ok := there()
		if ok && time.Since(x.last) > settled {
			x.ahead += looks
			x.mu.Unlock()
			return
		}
		// on a busy machine, tcsh can give a pipeline the terminal after its pager has asked for it
		stopped := strings.Contains(x.out.String(), "Suspended (tty output)")
		x.mu.Unlock()
		if stopped {
			x.t.Skip("the shell stopped the program before it could read a key")
		}
		select {
		case <-x.ended:
			x.t.Fatalf("the shell ended after %q", x.out.String())
		default:
		}
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.t.Fatalf("waited in vain for %q after %q", want, x.out.String())
}

// step is what is typed at once, and what to wait for before the next: text the program prints, and what it
// leaves the terminal at. That is the shell's prompt, on a line of its own after Enter, and also after Ctrl-C and
// Ctrl-D, and something printed after other keys, where at does not say. Nothing is waited for when the next is typed ahead of it. Open lets
// "grep -q . gate" end, after the keys. A size resizes the terminal instead.
type step struct {
	keys, until string
	at          state
	ahead, open bool
	cols        int
}

// run types the steps and returns the commands kept, and what passed until then, in the order it was read.
func (x *ptyShell) run(steps []step) ([]Command, []moment) {
	x.t.Helper()
	early := false
	for _, s := range steps {
		x.mu.Lock()
		if s.keys != "" || s.cols > 0 {
			x.out.Reset()
		}
		switch {
		case s.cols > 0:
			x.pass(fmt.Sprintf("r%dx24", s.cols))
			x.log.resize(s.cols, 24)
			x.setSize(s.cols, 24)
		case s.keys != "":
			what := "i"
			if s.ahead || early {
				what = "a"
			}
			x.pass(what + s.keys)
			x.log.inputBy([]byte(s.keys), nil)
		}
		early, x.held = s.ahead, x.holds()
		x.mu.Unlock()
		if _, err := x.master.WriteString(s.keys); err != nil {
			x.t.Fatalf("typing %q: %v", s.keys, err)
		}
		if s.open { // once the terminal has shown the keys: Linux takes them after the write, on a busy machine long after
			x.wait(strings.ReplaceAll(s.keys, "\r", "\n"), atProgram)
			if _, err := x.gate.WriteString("open\n"); err != nil {
				x.t.Fatal(err)
			}
		}
		switch {
		case s.ahead: // apart from the next, as a person types
			time.Sleep(30 * time.Millisecond)
		case s.at != nil:
			x.wait(s.until, s.at)
		case strings.HasSuffix(s.keys, "\r"):
			x.wait(cmp.Or(s.until, "\n"), atPrompt)
		case s.keys == ctrlC || s.keys == ctrlD:
			x.wait(s.until, atPrompt)
		default:
			x.wait(s.until, atDrawn)
		}
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.now = time.Now().Add(x.ahead)
	cs, _ := x.log.done()
	return cs, slices.Clone(x.cast)
}

const (
	up    = "\x1b[A"
	left  = "\x1b[D"
	ctrlA = "\x01"
	ctrlC = "\x03"
	ctrlD = "\x04"
	ctrlL = "\x0c"
	ctrlR = "\x12"
	ctrlU = "\x15"
	ctrlW = "\x17"
)

// ptyKind is a shell the cases are typed into. What it cannot do (a line editor, completion) is left out of
// its cases.
type ptyKind struct {
	name   string
	args   []string
	files  map[string]string
	env    []string
	editor bool
	cooked bool   // it leaves the line at its prompt to the terminal
	ready  string // what it prints last at its prompt, where the prompt is not the end
	marks  bool
	inner  string // the shell started inside it, where that is another than /bin/sh
}

// ubuntuProfile is what the login files of Ubuntu add to a bash that a Mac does not have: systemd's own marks
// around each prompt and command (OSC 3008, /etc/profile.d/80-systemd-osc-context.sh).
const ubuntuProfile = `PS1='me@box:$ '
__context() { printf '\033]3008;%s;user=me;hostname=box;pid=%s;cwd=%s\033\\' "$1" "$$" "$PWD"; }
__context_prompt() {
  [ -z "$context" ] || printf '\033]3008;end=%s;exit=success\033\\' "$context"
  __context "start=shell;type=shell"
  context=$RANDOM
}
PROMPT_COMMAND+=(__context_prompt)
PS0='$(__context "start=$context;type=command")'
`

var shells = []ptyKind{
	{name: "bash as Beacon starts it", args: []string{"sh", "-c", launcher}, files: map[string]string{".bash_profile": "PS1='me@box:$ '\n"}, editor: true, marks: true},
	// On Ubuntu /bin/sh is dash: it runs the launcher, and inside that bash it takes over the prompt with the
	// environment, of which it prints bash's escapes as they are written.
	{name: "bash as Beacon starts it on Ubuntu", args: []string{"dash", "-c", launcher}, files: map[string]string{".bash_profile": ubuntuProfile}, editor: true, marks: true, inner: "/bin/dash"},
	{name: "bash", args: []string{"bash", "--noprofile", "--norc", "-i"}, editor: true},
	{name: "zsh", args: []string{"zsh", "-i"}, files: map[string]string{".zshrc": "PS1='me@box:%1~%# '\nunsetopt beep\nbindkey -e\n"}, editor: true, ready: "\x1b[?2004h"},
	{name: "zsh with a prompt on the right", args: []string{"zsh", "-i"}, files: map[string]string{".zshrc": "autoload -Uz compinit && compinit -u -D\n" +
		"PS1=$'%F{green}\u279c%f  %1~ '\nRPROMPT='%F{blue}[%*]%f'\nbindkey -e\n"}, editor: true, ready: "\x1b[?2004h"},
	{name: "dash", args: []string{"dash", "-i"}, cooked: true},
	{name: "ksh", args: []string{"ksh", "-i"}, env: []string{"EDITOR=emacs", "ENV=/dev/null"}},
	{name: "tcsh", args: []string{"tcsh"}, files: map[string]string{".tcshrc": "set prompt='me@box:%c3 # '\nunset autologout\n"}},
}

func TestCaptureShells(t *testing.T) {
	t.Parallel()
	// A test run in the background may have been started with SIGINT ignored, which the shells would
	// inherit: Ctrl-C would do nothing. A signal that is caught here is theirs by default.
	caught := make(chan os.Signal, 1)
	signal.Notify(caught, syscall.SIGINT)
	t.Cleanup(func() { signal.Stop(caught) })
	pager := "sh -c 'seq 1 99 | LESS=FRX less; true'"
	long := "echo " + strings.Repeat("abcdefghi ", 14) + "end"
	cases := []struct {
		name    string
		steps   []step
		want    []string
		outputs map[string]string
		editor  bool     // needs a line editor
		says    bool     // needs Beacon's marks, or a line editor that says when it takes a line
		skip    []string // shells that do it otherwise
	}{
		{name: "plain", steps: []step{{keys: "echo one\r", until: "\none"}, {keys: "\r"}, {keys: "  \r"}, {keys: "printf 'a\\nb'\r", until: "\nb"}, {keys: "true\r"}},
			want: []string{"echo one", "printf 'a\\nb'", "true"}, outputs: map[string]string{"echo one": "one", "printf 'a\\nb'": "a\nb", "true": ""}},
		{name: "key by key, with Backspace", steps: []step{{keys: "e"}, {keys: "c"}, {keys: "hx"}, {keys: "\x7f"}, {keys: "o"}, {keys: " hi"}, {keys: "\r", until: "hi"}},
			want: []string{"echo hi"}, outputs: map[string]string{"echo hi": "hi"}},
		{name: "long line", steps: []step{{keys: long}, {keys: "\r", until: "end"}, {keys: "echo x\r", until: "\nx"}}, want: []string{long, "echo x"},
			skip: []string{"ksh"}}, // it scrolls the line sideways
		{name: "wide text", steps: []step{{keys: "echo \u4f60\u597d\uff0c\u4e16\u754c\r", until: "\n\u4f60"}}, want: []string{"echo \u4f60\u597d\uff0c\u4e16\u754c"},
			outputs: map[string]string{"echo \u4f60\u597d\uff0c\u4e16\u754c": "\u4f60\u597d\uff0c\u4e16\u754c"}, skip: []string{"ksh", "tcsh"}},
		{name: "typed ahead", steps: []step{{keys: "grep -q . gate\r", at: atStarted}, {keys: "echo fir''st\r", ahead: true}, {keys: "echo sec''ond\r", open: true, until: "second"}},
			want: []string{"grep -q . gate", "echo fir''st", "echo sec''ond"}, outputs: map[string]string{"echo fir''st": "first", "echo sec''ond": "second"}},
		{name: "several lines at once", steps: []step{{keys: "echo a''1\recho b''2\recho c''3\r", until: "c3"}}, want: []string{"echo a''1", "echo b''2", "echo c''3"},
			outputs: map[string]string{"echo a''1": "a1", "echo b''2": "b2", "echo c''3": "c3"}},
		{name: "heredoc", steps: []step{{keys: "cat <<END\r", at: atMore}, {keys: "one two\r", at: atMore}, {keys: "three\r", at: atMore}, {keys: "END\r", until: "\nthree"}, {keys: "echo x\r", until: "\nx"}},
			want: []string{"cat <<END\none two\nthree\nEND", "echo x"}, outputs: map[string]string{"cat <<END\none two\nthree\nEND": "one two\nthree"}},
		{name: "heredoc at once", steps: []step{{keys: "cat <<END\rone two\rEND\recho x''y\r", until: "xy"}},
			want: []string{"cat <<END\none two\nEND", "echo x''y"}, outputs: map[string]string{"cat <<END\none two\nEND": "one two"}},
		{name: "open quote", steps: []step{{keys: "echo 'a b\r", at: atMore}, {keys: "c'\r", until: "\nc"}}, want: []string{"echo 'a b\nc'"},
			outputs: map[string]string{"echo 'a b\nc'": "a b\nc"}, skip: []string{"tcsh"}},
		{name: "backslash", steps: []step{{keys: "echo a \\\r", at: atMore}, {keys: "b\r", until: "\na b"}}, want: []string{"echo a \\\nb"}, outputs: map[string]string{"echo a \\\nb": "a b"},
			skip: []string{"tcsh"}},
		{name: "loop", steps: []step{{keys: "for i in 1 2\r", at: atMore}, {keys: "do echo n$i\r", at: atMore}, {keys: "done\r", until: "\nn2"}}, want: []string{"for i in 1 2\ndo echo n$i\ndone"},
			outputs: map[string]string{"for i in 1 2\ndo echo n$i\ndone": "n1\nn2"}, skip: []string{"tcsh"}},
		{name: "Ctrl-C on a half-typed line", steps: []step{{keys: "echo no"}, {keys: ctrlC}, {keys: "echo yes\r", until: "\nyes"}}, want: []string{"echo yes"},
			outputs: map[string]string{"echo yes": "yes"}},
		{name: "Ctrl-C on a command", steps: []step{{keys: "sh -c \"echo g''o; exec grep -q . gate\"\r", until: "\ngo", at: atStarted}, {keys: ctrlC}, {keys: "echo yes\r", until: "\nyes"}}, want: []string{"sh -c \"echo g''o; exec grep -q . gate\"", "echo yes"}},
		{name: "not echoed", steps: []step{{keys: "stty -echo; printf 'Password: '; read x; stty echo\r", until: "Password: ", at: atHidden}, {keys: "hunter2\r", at: atPrompt}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"stty -echo; printf 'Password: '; read x; stty echo", "echo ok"}, skip: []string{"tcsh"}},
		{name: "not echoed, without a prompt", steps: []step{{keys: "stty -echo; read x; stty echo\r", at: atHidden}, {keys: "hunter2\r", at: atPrompt}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"stty -echo; read x; stty echo", "echo ok"}, skip: []string{"tcsh"}},
		{name: "a question", steps: []step{{keys: "printf 'Name: '; read x; echo \"hi $x\"\r", until: "\nName: ", at: atDrawn}, {keys: "bob\r", until: "hi bob"}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"printf 'Name: '; read x; echo \"hi $x\"", "printf 'Name: '; read x; echo \"hi $x\" > bob", "echo ok"}, skip: []string{"tcsh"}},
		{name: "a program without a prompt", steps: []step{{keys: "cat\r", at: atStarted}, {keys: "hello\r", until: "\nhello", at: atProgram}, {keys: "world\r", until: "\nworld", at: atProgram}, {keys: ctrlD}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"cat", "cat > hello", "cat > world", "echo ok"}, outputs: map[string]string{"hello": "hello", "world": "world", "echo ok": "ok"}},
		{name: "a shell inside", steps: []step{{keys: "/bin/sh\r", at: atInnerPrompt}, {keys: "echo inside\r", until: "\ninside", at: atInnerPrompt}, {keys: "exit\r"}, {keys: "echo outside\r", until: "\noutside"}},
			want: nil, outputs: map[string]string{"echo inside": "inside", "echo outside": "outside"}},
		{name: "root's shell inside", steps: []step{{keys: "env PS1='root@box:# ' /bin/sh\r", at: atEnd("root@box:#")}, {keys: "echo inside\r", until: "\ninside", at: atEnd("root@box:#")}, {keys: "cat\r", at: atStarted}, {keys: "x1\r", until: "\nx1", at: atProgram}, {keys: ctrlD, at: atEnd("root@box:#")},
			{keys: "exit\r"}, {keys: "echo outside\r", until: "\noutside"}},
			want: []string{"env PS1='root@box:# ' /bin/sh", "env PS1='root@box:# ' /bin/sh > echo inside", "env PS1='root@box:# ' /bin/sh > cat", "cat > x1",
				"env PS1='root@box:# ' /bin/sh > exit", "echo outside"}, outputs: map[string]string{"echo inside": "inside", "x1": "x1", "echo outside": "outside"}},
		{name: "closed inside root's shell", steps: []step{{keys: "env PS1='root@box:# ' /bin/sh\r", at: atEnd("root@box:#")}, {keys: "echo inside\r", until: "\ninside", at: atEnd("root@box:#")}, {keys: "grep -q . gate\r", at: atStarted}},
			want: []string{"env PS1='root@box:# ' /bin/sh", "env PS1='root@box:# ' /bin/sh > echo inside", "env PS1='root@box:# ' /bin/sh > grep -q . gate"}},
		{name: "vi", steps: []step{{keys: "vi note\r", until: "\x1b[?1049h", at: atKeys}, {keys: "ihello\rrm -rf x\r", at: atDrawn}, {keys: "\x1b"}, {keys: ":wq\r", until: "\x1b[?1049l"}, {keys: "cat note\r", until: "\nhello"}},
			want: []string{"vi note", "cat note"}, outputs: map[string]string{"cat note": "hello\nrm -rf x"}},
		{name: "less", steps: []step{{keys: "yes | head -99 | less\r", at: atEnd(":")}, {keys: "/n\r", at: atDrawn}, {keys: "q", at: atPrompt}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"yes | head -99 | less", "echo ok"}},
		{name: "less on the ordinary screen", steps: []step{{keys: "yes | head -99 | less -X\r", at: atEnd(":")}, {keys: "/y\r", at: atDrawn}, {keys: " "}, {keys: "/n\r", at: atDrawn}, {keys: "\r", at: atDrawn}, {keys: "q", at: atPrompt}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"yes | head -99 | less -X", "echo ok"}},
		// What journalctl, systemctl and git do: a pager that leaves the alternate screen alone, under a name
		// that says nothing of it.
		{name: "a program's pager", steps: []step{{keys: pager + "\r", at: atEnd(":")}, {keys: "G", at: atEnd("(END)")}, {keys: "/9\r", at: atDrawn}, {keys: "n"}, {keys: "g"}, {keys: "&8\r", at: atDrawn}, {keys: " "}, {keys: "q", at: atPrompt}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{pager, "echo ok"}, outputs: map[string]string{"echo ok": "ok"}},
		{name: "a program's pager, and typed on", steps: []step{{keys: pager + "\r", at: atEnd(":")}, {keys: "/9\r", at: atDrawn}, {keys: "q", ahead: true}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{pager, "echo ok"}},
		{name: "a program's pager, and all at once", steps: []step{{keys: pager + "\r", at: atEnd(":")}, {keys: "/9\r", at: atDrawn}, {keys: "Gqecho ok\recho s''o\r", until: "so"}},
			want: []string{pager, "echo ok", "echo s''o"}},
		{name: "a program's pager of one screen", steps: []step{{keys: strings.ReplaceAll(pager, "99", "9") + "\r", until: "\n9"}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{strings.ReplaceAll(pager, "99", "9"), "echo ok"}},
		{name: "a program's pager in root's shell", steps: []step{{keys: "env PS1='root@box:# ' /bin/sh\r", at: atEnd("root@box:#")}, {keys: pager + "\r", at: atEnd(":")}, {keys: "G", at: atEnd("(END)")}, {keys: "/9\r", at: atDrawn}, {keys: "q", at: atEnd("root@box:#")}, {keys: "echo ok\r", until: "\nok", at: atEnd("root@box:#")}, {keys: "exit\r"}},
			want: []string{"env PS1='root@box:# ' /bin/sh", "env PS1='root@box:# ' /bin/sh > " + pager, "env PS1='root@box:# ' /bin/sh > echo ok", "env PS1='root@box:# ' /bin/sh > exit"}},
		{name: "git's pager", steps: []step{{keys: "seq 1 99 > n\r"}, {keys: "env LESS=FRX git -c core.pager=less diff --no-index /dev/null n\r", at: atEnd(":")}, {keys: "/9\r", at: atDrawn}, {keys: "q", at: atPrompt}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"seq 1 99 > n", "env LESS=FRX git -c core.pager=less diff --no-index /dev/null n", "echo ok"}},
		{name: "more", steps: []step{{keys: "seq 1 99 | more\r", until: "\n2", at: atKeys}, {keys: " "}, {keys: "q", at: atPrompt}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"seq 1 99 | more", "echo ok"}},
		{name: "python", steps: []step{{keys: "python3 -q\r", at: atEnd(">>>")}, {keys: "1+1\r", until: "\n2", at: atEnd(">>>")}, {keys: "for i in range(2):\r", until: "\n", at: atEnd("...")}, {keys: "  print('n', i)\r", until: "i)", at: atEnd("...")}, {keys: "\r", until: "\nn 1", at: atEnd(">>>")},
			{keys: "x = 5\r", until: "\n", at: atEnd(">>>")}, {keys: ctrlD}, {keys: "echo ok\r", until: "\nok"}},
			want:    []string{"python3 -q", "python3 -q > 1+1", "python3 -q > for i in range(2):\nprint('n', i)", "python3 -q > x = 5", "echo ok"},
			outputs: map[string]string{"1+1": "2", "for i in range(2):\nprint('n', i)": "n 0\nn 1", "echo ok": "ok"}},
		{name: "sqlite", steps: []step{{keys: "sqlite3 t.db\r", at: atEnd(">")}, {keys: "create table t (a int);\r", until: "\n", at: atEnd(">")}, {keys: "insert into t\r", until: "\n", at: atEnd(">")}, {keys: "values (7);\r", until: "\n", at: atEnd(">")},
			{keys: "select a from t;\r", until: "7", at: atEnd(">")}, {keys: ".quit\r"}, {keys: "echo ok\r", until: "\nok"}},
			want:    []string{"sqlite3 t.db", "sqlite3 t.db > create table t (a int);", "sqlite3 t.db > insert into t\nvalues (7);", "sqlite3 t.db > select a from t;", "sqlite3 t.db > .quit", "echo ok"},
			outputs: map[string]string{".quit": "", "echo ok": "ok"}},
		{name: "GNU screen", steps: []step{{keys: "screen -c /dev/null /bin/sh\r", at: atScreen}, {keys: " ", at: atScreenPrompt}, {keys: "echo in''side\r", until: "inside", at: atInnerPrompt}, {keys: "ls -d /bin\r", until: "\n/bin", at: atInnerPrompt}, {keys: "exit\r", until: "terminating"}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"screen -c /dev/null /bin/sh", "screen -c /dev/null /bin/sh > echo in''side", "screen -c /dev/null /bin/sh > ls -d /bin", "screen -c /dev/null /bin/sh > exit", "echo ok"}},
		{name: "cd changes the prompt", steps: []step{{keys: "mkdir d\r"}, {keys: "cd d\r"}, {keys: "echo in\r", until: "\nin"}, {keys: "cd ..\r"}, {keys: "echo out\r", until: "\nout"}},
			want: []string{"mkdir d", "cd d", "echo in", "cd ..", "echo out"}},

		{name: "arrow up", editor: true, steps: []step{{keys: "echo one\r", until: "\none"}, {keys: "echo two\r", until: "\ntwo"}, {keys: up}, {keys: up}, {keys: "\r", until: "\none"}},
			want: []string{"echo one", "echo two", "echo one"}, outputs: map[string]string{"echo two": "two"}},
		{name: "arrow up and more", editor: true, steps: []step{{keys: "echo one\r", until: "\none"}, {keys: up}, {keys: " more"}, {keys: "\r", until: "\none more"}}, want: []string{"echo one", "echo one more"}},
		{name: "edited in the middle", editor: true, steps: []step{{keys: "echo ac"}, {keys: left}, {keys: "b"}, {keys: ctrlA}, {keys: "\r", until: "\nabc"}}, want: []string{"echo abc"},
			outputs: map[string]string{"echo abc": "abc"}},
		{name: "a word erased", editor: true, steps: []step{{keys: "echo one two"}, {keys: ctrlW}, {keys: "three\r", until: "\none three"}}, want: []string{"echo one three"}},
		{name: "all erased", editor: true, steps: []step{{keys: "echo one two"}, {keys: ctrlU}, {keys: "echo z\r", until: "\nz"}}, want: []string{"echo z"}},
		{name: "long line edited", editor: true, steps: []step{{keys: long}, {keys: ctrlA}, {keys: "\x1b[C\x1b[C\x1b[C\x1b[C n"}, {keys: "\r", until: "end"}, {keys: "echo x\r", until: "\nx"}},
			want: []string{"echo n" + long[4:], "echo x"}},
		{name: "search", editor: true, steps: []step{{keys: "echo needle\r", until: "\nneedle"}, {keys: "echo hay\r", until: "\nhay"}, {keys: ctrlR}, {keys: "need"}, {keys: "\r", until: "needle\r\n"}},
			want: []string{"echo needle", "echo hay", "echo needle"}},
		{name: "completion", editor: true, steps: []step{{keys: "touch unique-name\r"}, {keys: "ls uni"}, {keys: "\t"}, {keys: "\r", until: "unique-name\r\n"}}, want: []string{"touch unique-name", "ls unique-name"}},
		{name: "completion of a word typed before the prompt", editor: true, steps: []step{{keys: "touch unique-name; grep -q . gate\r", at: atStarted}, {keys: "ls uni", ahead: true}, {open: true, at: atTyped("ls uni")}, {keys: "\t"}, {keys: "\r", until: "unique-name\r\n"}},
			want: []string{"touch unique-name; grep -q . gate", "ls unique-name"}, outputs: map[string]string{"ls unique-name": "unique-name"}},
		{name: "completion before the prompt", editor: true, says: true, steps: []step{{keys: "touch unique-name; grep -q . gate\r", at: atStarted}, {keys: "ls uni", ahead: true}, {keys: "\t", ahead: true}, {keys: "\r", open: true, until: "unique-name\r\n"}},
			want: []string{"touch unique-name; grep -q . gate", "ls unique-name"}, outputs: map[string]string{"ls unique-name": "unique-name"}},
		{name: "arrow up before the prompt", editor: true, says: true, steps: []step{{keys: "echo o''ne\r", until: "\none"}, {keys: "grep -q . gate\r", at: atStarted}, {keys: up, ahead: true}, {keys: up, ahead: true}, {keys: "\r", open: true, until: "\none"}},
			want: []string{"echo o''ne", "grep -q . gate", "echo o''ne"}, outputs: map[string]string{"echo o''ne": "one"}},
		{name: "arrow up before the prompt, and a line after it", editor: true, says: true, steps: []step{{keys: "echo o''ne\r", until: "\none"}, {keys: "grep -q . gate\r", at: atStarted}, {keys: up, ahead: true}, {keys: up, ahead: true}, {keys: "\r", ahead: true}, {keys: "echo t''wo\r", open: true, until: "\ntwo"}},
			want: []string{"echo o''ne", "grep -q . gate", "echo o''ne", "echo t''wo"}, outputs: map[string]string{"echo o''ne": "one", "echo t''wo": "two"}},
		{name: "completion with a list", editor: true, steps: []step{{keys: "touch same-1 same-2\r"}, {keys: "ls sa"}, {keys: "\t"}, {keys: "\t"}, {keys: "\t"}, {keys: ctrlU}, {keys: "ls sa\t2"}, {keys: "\r", until: "same-2\r\n"}},
			want: []string{"touch same-1 same-2", "ls same-2"}},
		{name: "Ctrl-L", editor: true, steps: []step{{keys: "echo one\r", until: "\none"}, {keys: "echo "}, {keys: ctrlL}, {keys: "two\r", until: "\ntwo"}}, want: []string{"echo one", "echo two"},
			outputs: map[string]string{"echo two": "two"}},
		{name: "resized while typing", editor: true, steps: []step{{keys: "echo one"}, {cols: 60}, {keys: " two\r", until: "\none two"}, {cols: 100}, {keys: "echo x\r", until: "\nx"}}, want: []string{"echo one two", "echo x"},
			outputs: map[string]string{"echo one two": "one two"}},
	}
	for _, sh := range shells {
		t.Run(sh.name, func(t *testing.T) {
			t.Parallel()
			if sh.marks && newBash() == "" {
				t.Skip("no bash that prints Beacon's marks")
			}
			for _, c := range cases {
				if c.editor && !sh.editor {
					continue
				}
				skip := false
				for _, s := range c.skip {
					skip = skip || s == sh.name
				}
				if skip {
					continue
				}
				if sh.inner != "" {
					c.steps, c.want = slices.Clone(c.steps), slices.Clone(c.want)
					for i := range c.steps {
						c.steps[i].keys = strings.ReplaceAll(c.steps[i].keys, "/bin/sh", sh.inner)
					}
					for i := range c.want {
						c.want[i] = strings.ReplaceAll(c.want[i], "/bin/sh", sh.inner)
					}
				}
				t.Run(c.name, func(t *testing.T) {
					t.Parallel()
					x := startTerminal(t, 80, sh)
					if c.says && !sh.marks && !strings.Contains(x.out.String(), "\x1b[?2004h") {
						t.Skip("this shell's editor does not say when it takes a line, as bash does from 5.1")
					}
					cs, cast := x.run(c.steps)
					want := c.want
					if sh.marks {
						for _, x := range cs {
							if x.Within == "" && x.Exit == nil && c.name != "closed inside root's shell" {
								t.Errorf("no exit status for %q", x.Command)
							}
						}
						switch c.name { // the history puts these on one line
						case "loop":
							want = []string{"for i in 1 2; do echo n$i; done"}
						case "backslash":
							want = []string{"echo a b"}
						}
					}
					if sh.name == "dash" && runtime.GOOS == "linux" && c.name == "a program's pager, and all at once" {
						want = []string{pager} // the terminal shows nothing of what came while less read the keys, and dash has no line editor to
					}
					if want == nil { // a shell inside, which cannot be told when it has the same prompt
						want = []string{cmp.Or(sh.inner, "/bin/sh"), "echo inside", "exit", "echo outside"}
						if sh.marks || sh.name != "bash" && sh.name != "dash" && sh.name != "ksh" { // they have another prompt than sh
							want[1], want[2] = want[0]+" > "+want[1], want[0]+" > "+want[2]
						}
					}
					if compare(t, cs, want, c.outputs); t.Failed() {
						t.Logf("as it passed, %d bytes at a time: %s", 1<<20, cast)
					}
					again(t, cast, want, c.outputs)
				})
			}
		})
	}
}
