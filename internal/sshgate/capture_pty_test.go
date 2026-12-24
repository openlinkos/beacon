//go:build darwin || linux

package sshgate

import (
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
	began  time.Time
	now    time.Time // the log's clock: when what passes now did
	cast   []moment  // what passed, for the replays
}

// startTerminal starts args on a terminal of cols by 24, in an empty home directory.
func startTerminal(t *testing.T, cols int, files map[string]string, env []string, args ...string) *ptyShell {
	t.Helper()
	path, err := exec.LookPath(args[0])
	if err != nil {
		t.Skipf("no %s here", args[0])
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
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(home, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	x := &ptyShell{t: t, master: master, ended: make(chan struct{}), began: time.Now(), now: time.Now()}
	x.log = newShellLog(nil, func() time.Time { return x.now }, cols, 24)
	x.setSize(cols, 24)
	bin := "/usr/bin:/bin:/usr/sbin:/sbin"
	if bash := newBash(); bash != "" {
		bin = filepath.Dir(bash) + ":" + bin
	}
	x.cmd = exec.Command(path, args[1:]...)
	x.cmd.Dir = home
	x.cmd.Env = append([]string{"HOME=" + home, "ZDOTDIR=" + home, "PATH=" + bin, "TERM=xterm-256color", "LANG=en_US.UTF-8",
		"HISTFILE=" + filepath.Join(home, "history"), "BASH_SILENCE_DEPRECATION_WARNING=1", "PS1=me@box:$ ", "INPUTRC=/dev/null", "SHELL=/bin/sh", "SCREENDIR=" + filepath.Join(home, "s")}, env...)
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
	x.quiet("")
	return x
}

// newBash is a bash that prints Beacon's marks, 4.4 or later, "" when the first on PATH is older.
var newBash = sync.OnceValue(func() string {
	path, err := exec.LookPath("bash")
	if err != nil || exec.Command(path, "-c", `[ "${BASH_VERSINFO[0]}" -gt 4 ] || { [ "${BASH_VERSINFO[0]}" -eq 4 ] && [ "${BASH_VERSINFO[1]}" -ge 4 ]; }`).Run() != nil {
		return ""
	}
	return path
})

// pass keeps what passes now, for the replays, and sets the log's clock by it; x.mu is held.
func (x *ptyShell) pass(what string) {
	x.now = time.Now()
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

// quiet waits until the program has printed want since the last key and then nothing for a while.
func (x *ptyShell) quiet(want string) {
	x.t.Helper()
	const still = 80 * time.Millisecond
	printed := func() bool { // some shells print escapes between a line and its output
		out := x.out.String()
		return out != "" && (strings.Contains(out, want) || strings.Contains(strings.ReplaceAll(escapes.ReplaceAllString(out, ""), "\r", ""), want))
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-x.ended:
			return
		case <-time.After(10 * time.Millisecond):
		}
		x.mu.Lock()
		ok := time.Since(x.last) > still && printed()
		x.mu.Unlock()
		if ok {
			return
		}
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, m := range x.cast { // on a busy machine, tcsh can give a pipeline the terminal after its pager has asked for it
		if strings.Contains(m.what, "Suspended (tty output)") {
			x.t.Skip("the shell stopped the program before it could read a key")
		}
	}
	x.t.Fatalf("waited in vain for %q after %q", want, x.out.String())
}

// step is what is typed at once, and what to wait for before the next: text the program prints, or none
// when it is typed ahead. A size resizes the terminal instead.
type step struct {
	keys, until string
	ahead       bool
	cols        int
}

// run types the steps and returns the commands kept, and what passed until then, in the order it was read.
func (x *ptyShell) run(steps []step) ([]Command, []moment) {
	x.t.Helper()
	ahead := false
	for _, s := range steps {
		x.mu.Lock()
		x.out.Reset()
		x.mu.Unlock()
		if s.cols > 0 {
			x.mu.Lock()
			x.pass(fmt.Sprintf("r%dx24", s.cols))
			x.log.resize(s.cols, 24)
			x.setSize(s.cols, 24)
			x.mu.Unlock()
			time.Sleep(150 * time.Millisecond)
			continue
		}
		x.mu.Lock()
		if s.ahead || ahead {
			x.pass("a" + s.keys)
		} else {
			x.pass("i" + s.keys)
		}
		x.log.inputBy([]byte(s.keys), nil)
		ahead = s.ahead
		x.mu.Unlock()
		if _, err := x.master.WriteString(s.keys); err != nil {
			x.t.Fatalf("typing %q: %v", s.keys, err)
		}
		if !s.ahead {
			x.quiet(s.until)
		} else {
			time.Sleep(30 * time.Millisecond)
		}
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.now = time.Now()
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

// shells are the shells the cases are typed into. What each cannot do (a line editor, completion) is
// left out of its cases.
var shells = []struct {
	name   string
	args   []string
	files  map[string]string
	env    []string
	editor bool
	marks  bool
}{
	{name: "bash as Beacon starts it", args: []string{"sh", "-c", launcher}, files: map[string]string{".bash_profile": "PS1='me@box:$ '\n"}, editor: true, marks: true},
	{name: "bash", args: []string{"bash", "--noprofile", "--norc", "-i"}, editor: true},
	{name: "zsh", args: []string{"zsh", "-i"}, files: map[string]string{".zshrc": "PS1='me@box:%1~%# '\nunsetopt beep\nbindkey -e\n"}, editor: true},
	{name: "zsh with a prompt on the right", args: []string{"zsh", "-i"}, files: map[string]string{".zshrc": "autoload -Uz compinit && compinit -u -D\n" +
		"PS1=$'%F{green}\u279c%f  %1~ '\nRPROMPT='%F{blue}[%*]%f'\nbindkey -e\n"}, editor: true},
	{name: "dash", args: []string{"dash", "-i"}},
	{name: "ksh", args: []string{"ksh", "-i"}, env: []string{"EDITOR=emacs", "ENV=/dev/null"}},
	{name: "tcsh", args: []string{"tcsh"}, files: map[string]string{".tcshrc": "set prompt='me@box:%c3 # '\nunset autologout\n"}},
}

func TestCaptureShells(t *testing.T) {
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
		{name: "typed ahead", steps: []step{{keys: "sleep 0.4\r", ahead: true}, {keys: "echo fir''st\r", ahead: true}, {keys: "echo sec''ond\r", until: "second"}},
			want: []string{"sleep 0.4", "echo fir''st", "echo sec''ond"}, outputs: map[string]string{"echo fir''st": "first", "echo sec''ond": "second"}},
		{name: "several lines at once", steps: []step{{keys: "echo a''1\recho b''2\recho c''3\r", until: "c3"}}, want: []string{"echo a''1", "echo b''2", "echo c''3"},
			outputs: map[string]string{"echo a''1": "a1", "echo b''2": "b2", "echo c''3": "c3"}},
		{name: "heredoc", steps: []step{{keys: "cat <<END\r"}, {keys: "one two\r"}, {keys: "three\r"}, {keys: "END\r", until: "\nthree"}, {keys: "echo x\r", until: "\nx"}},
			want: []string{"cat <<END\none two\nthree\nEND", "echo x"}, outputs: map[string]string{"cat <<END\none two\nthree\nEND": "one two\nthree"}},
		{name: "heredoc at once", steps: []step{{keys: "cat <<END\rone two\rEND\recho x''y\r", until: "xy"}},
			want: []string{"cat <<END\none two\nEND", "echo x''y"}, outputs: map[string]string{"cat <<END\none two\nEND": "one two"}},
		{name: "open quote", steps: []step{{keys: "echo 'a b\r"}, {keys: "c'\r", until: "\nc"}}, want: []string{"echo 'a b\nc'"},
			outputs: map[string]string{"echo 'a b\nc'": "a b\nc"}, skip: []string{"tcsh"}},
		{name: "backslash", steps: []step{{keys: "echo a \\\r"}, {keys: "b\r", until: "\na b"}}, want: []string{"echo a \\\nb"}, outputs: map[string]string{"echo a \\\nb": "a b"},
			skip: []string{"tcsh"}},
		{name: "loop", steps: []step{{keys: "for i in 1 2\r"}, {keys: "do echo n$i\r"}, {keys: "done\r", until: "\nn2"}}, want: []string{"for i in 1 2\ndo echo n$i\ndone"},
			outputs: map[string]string{"for i in 1 2\ndo echo n$i\ndone": "n1\nn2"}, skip: []string{"tcsh"}},
		{name: "Ctrl-C on a half-typed line", steps: []step{{keys: "echo no"}, {keys: ctrlC}, {keys: "echo yes\r", until: "\nyes"}}, want: []string{"echo yes"},
			outputs: map[string]string{"echo yes": "yes"}},
		{name: "Ctrl-C on a command", steps: []step{{keys: "sh -c \"echo g''o; exec sleep 9\"\r", until: "\ngo"}, {keys: ctrlC}, {keys: "echo yes\r", until: "\nyes"}}, want: []string{"sh -c \"echo g''o; exec sleep 9\"", "echo yes"}},
		{name: "not echoed", steps: []step{{keys: "stty -echo; printf 'Password: '; read x; stty echo\r", until: "Password: "}, {keys: "hunter2\r"}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"stty -echo; printf 'Password: '; read x; stty echo", "echo ok"}, skip: []string{"tcsh"}},
		{name: "not echoed, without a prompt", steps: []step{{keys: "stty -echo; read x; stty echo\r"}, {keys: "hunter2\r"}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"stty -echo; read x; stty echo", "echo ok"}, skip: []string{"tcsh"}},
		{name: "a question", steps: []step{{keys: "printf 'Name: '; read x; echo \"hi $x\"\r", until: "\nName: "}, {keys: "bob\r", until: "hi bob"}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"printf 'Name: '; read x; echo \"hi $x\"", "printf 'Name: '; read x; echo \"hi $x\" > bob", "echo ok"}, skip: []string{"tcsh"}},
		{name: "a program without a prompt", steps: []step{{keys: "cat\r"}, {keys: "hello\r", until: "\nhello"}, {keys: "world\r", until: "\nworld"}, {keys: ctrlD}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"cat", "cat > hello", "cat > world", "echo ok"}, outputs: map[string]string{"hello": "hello", "world": "world", "echo ok": "ok"}},
		{name: "a shell inside", steps: []step{{keys: "/bin/sh\r"}, {keys: "echo inside\r", until: "\ninside"}, {keys: "exit\r"}, {keys: "echo outside\r", until: "\noutside"}},
			want: nil, outputs: map[string]string{"echo inside": "inside", "echo outside": "outside"}},
		{name: "root's shell inside", steps: []step{{keys: "env PS1='root@box:# ' /bin/sh\r"}, {keys: "echo inside\r", until: "\ninside"}, {keys: "cat\r"}, {keys: "x1\r", until: "\nx1"}, {keys: ctrlD},
			{keys: "exit\r"}, {keys: "echo outside\r", until: "\noutside"}},
			want: []string{"env PS1='root@box:# ' /bin/sh", "env PS1='root@box:# ' /bin/sh > echo inside", "env PS1='root@box:# ' /bin/sh > cat", "cat > x1",
				"env PS1='root@box:# ' /bin/sh > exit", "echo outside"}, outputs: map[string]string{"echo inside": "inside", "x1": "x1", "echo outside": "outside"}},
		{name: "closed inside root's shell", steps: []step{{keys: "env PS1='root@box:# ' /bin/sh\r"}, {keys: "echo inside\r", until: "\ninside"}, {keys: "sleep 5\r"}},
			want: []string{"env PS1='root@box:# ' /bin/sh", "env PS1='root@box:# ' /bin/sh > echo inside", "env PS1='root@box:# ' /bin/sh > sleep 5"}},
		{name: "vi", steps: []step{{keys: "vi note\r", until: "note"}, {keys: "ihello\rrm -rf x\r"}, {keys: "\x1b"}, {keys: ":wq\r", until: "\x1b[?1049l"}, {keys: "cat note\r", until: "\nhello"}},
			want: []string{"vi note", "cat note"}, outputs: map[string]string{"cat note": "hello\nrm -rf x"}},
		{name: "less", steps: []step{{keys: "yes | head -99 | less\r", until: "y"}, {keys: "/n\r"}, {keys: "q"}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"yes | head -99 | less", "echo ok"}},
		{name: "less on the ordinary screen", steps: []step{{keys: "yes | head -99 | less -X\r", until: ":"}, {keys: "/y\r"}, {keys: " "}, {keys: "/n\r"}, {keys: "\r"}, {keys: "q"}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"yes | head -99 | less -X", "echo ok"}},
		// What journalctl, systemctl and git do: a pager that leaves the alternate screen alone, under a name
		// that says nothing of it.
		{name: "a program's pager", steps: []step{{keys: pager + "\r", until: ":"}, {keys: "G", until: "(END)"}, {keys: "/9\r"}, {keys: "n"}, {keys: "g"}, {keys: "&8\r"}, {keys: " "}, {keys: "q"}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{pager, "echo ok"}, outputs: map[string]string{"echo ok": "ok"}},
		{name: "a program's pager, and typed on", steps: []step{{keys: pager + "\r", until: ":"}, {keys: "/9\r"}, {keys: "q", ahead: true}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{pager, "echo ok"}},
		{name: "a program's pager, and all at once", steps: []step{{keys: pager + "\r", until: ":"}, {keys: "/9\r"}, {keys: "Gqecho ok\recho s''o\r", until: "so"}},
			want: []string{pager, "echo ok", "echo s''o"}},
		{name: "a program's pager of one screen", steps: []step{{keys: strings.ReplaceAll(pager, "99", "9") + "\r", until: "\n9"}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{strings.ReplaceAll(pager, "99", "9"), "echo ok"}},
		{name: "a program's pager in root's shell", steps: []step{{keys: "env PS1='root@box:# ' /bin/sh\r"}, {keys: pager + "\r", until: ":"}, {keys: "G", until: "(END)"}, {keys: "/9\r"}, {keys: "q"}, {keys: "echo ok\r", until: "\nok"}, {keys: "exit\r"}},
			want: []string{"env PS1='root@box:# ' /bin/sh", "env PS1='root@box:# ' /bin/sh > " + pager, "env PS1='root@box:# ' /bin/sh > echo ok", "env PS1='root@box:# ' /bin/sh > exit"}},
		{name: "git's pager", steps: []step{{keys: "seq 1 99 > n\r"}, {keys: "env LESS=FRX git -c core.pager=less diff --no-index /dev/null n\r", until: ":"}, {keys: "/9\r"}, {keys: "q"}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"seq 1 99 > n", "env LESS=FRX git -c core.pager=less diff --no-index /dev/null n", "echo ok"}},
		{name: "more", steps: []step{{keys: "seq 1 99 | more\r", until: "2"}, {keys: " "}, {keys: "q"}, {keys: "echo ok\r", until: "\nok"}},
			want: []string{"seq 1 99 | more", "echo ok"}},
		{name: "python", steps: []step{{keys: "python3 -q\r", until: ">>> "}, {keys: "1+1\r", until: "\n2"}, {keys: "for i in range(2):\r"}, {keys: "  print('n', i)\r"}, {keys: "\r", until: "\nn 1"},
			{keys: "x = 5\r"}, {keys: ctrlD}, {keys: "echo ok\r", until: "\nok"}},
			want:    []string{"python3 -q", "python3 -q > 1+1", "python3 -q > for i in range(2):\nprint('n', i)", "python3 -q > x = 5", "echo ok"},
			outputs: map[string]string{"1+1": "2", "for i in range(2):\nprint('n', i)": "n 0\nn 1", "echo ok": "ok"}},
		{name: "sqlite", steps: []step{{keys: "sqlite3 t.db\r", until: "> "}, {keys: "create table t (a int);\r"}, {keys: "insert into t\r"}, {keys: "values (7);\r"},
			{keys: "select a from t;\r", until: "7"}, {keys: ".quit\r"}, {keys: "echo ok\r", until: "\nok"}},
			want:    []string{"sqlite3 t.db", "sqlite3 t.db > create table t (a int);", "sqlite3 t.db > insert into t\nvalues (7);", "sqlite3 t.db > select a from t;", "sqlite3 t.db > .quit", "echo ok"},
			outputs: map[string]string{".quit": "", "echo ok": "ok"}},
		{name: "GNU screen", steps: []step{{keys: "screen -c /dev/null /bin/sh\r"}, {keys: " "}, {keys: "echo in''side\r", until: "inside"}, {keys: "ls -d /bin\r"}, {keys: "exit\r", until: "terminating"}, {keys: "echo ok\r", until: "\nok"}},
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
		{name: "completion of a word typed before the prompt", editor: true, steps: []step{{keys: "touch unique-name; sleep 0.3\r"}, {keys: "ls uni", ahead: true}, {until: "ls uni"}, {keys: "\t"}, {keys: "\r", until: "unique-name\r\n"}},
			want: []string{"touch unique-name; sleep 0.3", "ls unique-name"}, outputs: map[string]string{"ls unique-name": "unique-name"}},
		{name: "completion before the prompt", editor: true, steps: []step{{keys: "touch unique-name; sleep 0.3\r"}, {keys: "ls uni", ahead: true}, {keys: "\t", ahead: true}, {keys: "\r", until: "unique-name\r\n"}},
			want: []string{"touch unique-name; sleep 0.3", "ls unique-name"}, outputs: map[string]string{"ls unique-name": "unique-name"}},
		{name: "arrow up before the prompt", editor: true, steps: []step{{keys: "echo o''ne\r", until: "\none"}, {keys: "sleep 0.4\r"}, {keys: up, ahead: true}, {keys: up, ahead: true}, {keys: "\r", until: "\none"}},
			want: []string{"echo o''ne", "sleep 0.4", "echo o''ne"}, outputs: map[string]string{"echo o''ne": "one"}},
		{name: "arrow up before the prompt, and a line after it", editor: true, steps: []step{{keys: "echo o''ne\r", until: "\none"}, {keys: "sleep 0.4\r"}, {keys: up, ahead: true}, {keys: up, ahead: true}, {keys: "\r", ahead: true}, {keys: "echo t''wo\r", until: "\ntwo"}},
			want: []string{"echo o''ne", "sleep 0.4", "echo o''ne", "echo t''wo"}, outputs: map[string]string{"echo o''ne": "one", "echo t''wo": "two"}},
		{name: "completion with a list", editor: true, steps: []step{{keys: "touch same-1 same-2\r"}, {keys: "ls sa"}, {keys: "\t"}, {keys: "\t"}, {keys: "\t"}, {keys: ctrlU}, {keys: "ls sa\t2"}, {keys: "\r", until: "same-2\r\n"}},
			want: []string{"touch same-1 same-2", "ls same-2"}},
		{name: "Ctrl-L", editor: true, steps: []step{{keys: "echo one\r", until: "\none"}, {keys: "echo "}, {keys: ctrlL}, {keys: "two\r", until: "\ntwo"}}, want: []string{"echo one", "echo two"},
			outputs: map[string]string{"echo two": "two"}},
		{name: "resized while typing", editor: true, steps: []step{{keys: "echo one"}, {cols: 60}, {keys: " two\r", until: "\none two"}, {cols: 100}, {keys: "echo x\r", until: "\nx"}}, want: []string{"echo one two", "echo x"},
			outputs: map[string]string{"echo one two": "one two"}},
	}
	for _, sh := range shells {
		t.Run(sh.name, func(t *testing.T) {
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
				t.Run(c.name, func(t *testing.T) {
					t.Parallel()
					x := startTerminal(t, 80, sh.files, sh.env, sh.args...)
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
						want = []string{"/bin/sh", "echo inside", "exit", "echo outside"}
						if sh.marks || sh.name != "bash" && sh.name != "dash" && sh.name != "ksh" { // they have another prompt than sh
							want[1], want[2] = "/bin/sh > "+want[1], "/bin/sh > "+want[2]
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
