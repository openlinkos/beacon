package sshgate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// castOf is the text of a recording's events of code, each apart, and whether every line of it is whole.
func castOf(t *testing.T, file, code string) (events []string) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(b, []byte("\n")) {
		t.Fatalf("the recording ends inside a line: %q", b[max(0, len(b)-80):])
	}
	for i, line := range bytes.Split(bytes.TrimSuffix(b, []byte("\n")), []byte("\n")) {
		if !json.Valid(line) {
			t.Fatalf("line %d is not whole: %q", i, line)
		}
		if ev, c := castEvent(line); c == code {
			var s string
			_ = json.Unmarshal(ev[2], &s)
			events = append(events, s)
		}
	}
	return events
}

// TestRecordingKeepsWhatItHadWhenItsFileFails: a write that fails midway ends the session, and what was
// recorded until then is evidence all the same: the whole lines, marked truncated.
func TestRecordingKeepsWhatItHadWhenItsFileFails(t *testing.T) {
	t.Parallel()
	for _, short := range []bool{false, true} {
		t.Run(fmt.Sprintf("part of the line written %v", short), func(t *testing.T) {
			e := setup(t)
			e.g.d.Files = evidenceFaultFiles{DirFiles: DirFiles{Dir: e.dir}, castWrite: 4, shortWrite: short}
			m, _ := e.st.Machine("box")
			s := e.g.newSession(Actor{Name: "claude-code", Key: "token:claude-code", Via: "ssh"}, m, newID(time.Now())+"-1")
			s.pty = true
			if err := s.start("shell", ""); err != nil {
				t.Fatal(err)
			}
			for _, out := range []string{"first\r\n", "second\r\n", "third\r\n", "fourth\r\n"} { // the header is the first write
				s.output([]byte(out), false)
			}
			tr := s.finish(nil, true)
			if tr.RecordingState != store.EvidenceTruncated || tr.Stopped != store.StoppedRecordingFailed || !tr.Truncated {
				t.Fatalf("the recording is %s, stopped %q, truncated %v", tr.RecordingState, tr.Stopped, tr.Truncated)
			}
			if got := castOf(t, filepath.Join(e.dir, tr.Recording+".cast"), "o"); !slices.Equal(got, []string{"first\r\n", "second\r\n"}) {
				t.Fatalf("the recording holds %q", got)
			}
			f, err := e.g.Recording(tr.ID)
			if err != nil {
				t.Fatalf("it cannot be replayed: %v", err)
			}
			_ = f.Close()
		})
	}
}

// TestRecordingKeepsCharactersCutInTwo: a character whose bytes come in two reads is recorded whole, on
// each stream for itself; what never was a character stays what it was before.
func TestRecordingKeepsCharactersCutInTwo(t *testing.T) {
	t.Parallel()
	e := setup(t)
	m, _ := e.st.Machine("box")
	s := e.g.newSession(Actor{Name: "claude-code", Key: "token:claude-code", Via: "ssh"}, m, newID(time.Now())+"-1")
	if err := s.start("exec", "df"); err != nil {
		t.Fatal(err)
	}
	const out, errs = "\u78c1\u76d8\n", "\U0001f525\n"
	for i := range len(out) { // a byte at a time, the two streams in turn
		s.output([]byte{out[i]}, false)
		if i < len(errs) {
			s.output([]byte{errs[i]}, true)
		}
	}
	s.output([]byte("tail\xe7"), false) // the machine ended inside a character
	zero := 0
	tr := s.finish(&zero, true)
	got := castOf(t, filepath.Join(e.dir, tr.Recording+".cast"), "o")
	all := strings.Join(got, "")
	if strings.Count(all, string(utf8.RuneError)) != 1 || !strings.HasSuffix(all, "tail"+string(utf8.RuneError)) {
		t.Fatalf("the recording holds %q", got)
	}
	for _, r := range out[:6] + errs[:4] {
		if strings.Count(all, string(r)) != 1 {
			t.Errorf("%q is not in %q", r, got)
		}
	}
	if x := castOf(t, filepath.Join(e.dir, tr.Recording+".cast"), "x"); !slices.Equal(x, []string{"0"}) {
		t.Fatalf("the exit status is %q", x)
	}
}

// TestCaptureLongCommands: a command longer than Beacon keeps has its beginning and its end on record, and
// says how much is left out, whether the marks or the screen told it; its end alone could be what matters.
func TestCaptureLongCommands(t *testing.T) {
	t.Parallel()
	const me, sh = "me@web-01:~$ ", "me@db-01:~$ "
	for _, n := range []int{5000, 40000, 60000, 70000, 130000, 300000} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			t.Parallel()
			long := "echo " + strings.Repeat("0123456789", n/10) + "; touch /tmp/the-end"
			marks := passed(marked(0, me), "i"+long, "o"+long, "i\r", runs("", long), "o0123\r\n", marked(0, me), typedLine("id"), runs("", "id"), "ouid\r\n", marked(0, me))
			plain := passed("o"+sh, "i"+long, "o"+long, "i\r", "o\r\n0123\r\n"+sh, typedLine("id"), "o\r\nuid\r\n"+sh)
			// moved about in, and typed on at its end
			edited := passed("o"+sh, "i"+long[:len(long)-4], "o"+long[:len(long)-4], "i\x1b[D\x1b[C", "o\b\x1b[C", "i-end", "o-end", "i\r", "o\r\n0123\r\n"+sh, typedLine("id"), "o\r\nuid\r\n"+sh)
			for name, cast := range map[string][]string{"marks": marks, "screen": plain, "edited": edited} {
				for _, piece := range []int{1 << 20, 4096, 1000} {
					if piece == 1000 && n > 70000 && name != "marks" {
						continue // what is cut, and how, is the same from 70000 on: TestCutText has the sizes and the pieces
					}
					cs := replayed(timed(cast), 80, piece)
					if len(cs) != 2 || cs[1].Command != "id" || strings.TrimSpace(cs[0].Output) != "0123" {
						t.Errorf("%s, %d bytes, pieces of %d: %d commands, the first with the output %.100q", name, len(long), piece, len(cs), append(cs, Command{})[0].Output)
						continue
					}
					got, rec := cs[0].Command, commandText(cs[0].Command)
					if !strings.HasSuffix(got, long[len(long)-20:]) || !strings.HasSuffix(rec, long[len(long)-20:]) {
						t.Errorf("%s, %d bytes, pieces of %d: the end is %q, on record %q", name, len(long), piece, got[len(got)-40:], rec[len(rec)-40:])
					}
					if name != "edited" && (!strings.HasPrefix(got, "echo 0123") || !strings.HasPrefix(rec, "echo 0123")) {
						t.Errorf("%s, %d bytes, pieces of %d: it begins %q, on record %q", name, len(long), piece, got[:40], rec[:40])
					}
					if len(rec) > maxCommand+len(long)/100 || !strings.Contains(rec, "characters left out") {
						t.Errorf("%s, %d bytes, pieces of %d: %d on record, which do not say what is left out", name, len(long), piece, len(rec))
					}
					if name == "marks" && len(long) < maxMark && got != long {
						t.Errorf("a command of %d bytes is not whole in the transcript", len(long))
					}
				}
			}
		})
	}
	if got := commandText(strings.Repeat("a", maxCommand)); got != strings.Repeat("a", maxCommand) {
		t.Error("a command that fits is changed")
	}
	whole := strings.Repeat("\u78c1", 100000)
	twice := commandText(shortened(whole, 3000, 2000)) // what the transcript shortened, shortened for the record
	if n := leftOut(twice); n+len([]rune(leftRe.ReplaceAllString(twice, ""))) != 100000 {
		t.Errorf("%d left out of 100000, and %d there", n, len([]rune(twice)))
	}
}

// TestCutText: a text of any length keeps its beginning and its end and says how many characters are left
// out between them, however it came.
func TestCutText(t *testing.T) {
	t.Parallel()
	const all = cutHead + cutTail
	for _, n := range []int{0, 1, cutHead - 1, cutHead, cutHead + 1, all, all + 1, cutHead + 2*cutTail - 1, cutHead + 2*cutTail, all + 5*cutTail + 7} {
		text := strings.Repeat("0123456789", n/10+1)[:n]
		for _, piece := range []int{7, 1000, 4096, cutTail, 1 << 20} {
			var c cutText
			for i := 0; i < n; i += piece {
				c.add([]byte(text[i:min(i+piece, n)]))
			}
			want := text
			if n > all {
				want = fmt.Sprintf("%s … [%d characters left out] … %s", text[:cutHead], n-all, text[n-cutTail:])
			}
			if got := c.String(); got != want || c.empty() != (n == 0) {
				t.Errorf("%d bytes in pieces of %d: %d bytes, %.60q", n, piece, len(got), got[min(len(got), cutHead):])
			}
		}
	}
	var c cutText // characters, not bytes, and none of them kept in part
	c.add([]byte(strings.Repeat("\u78c1", 100000)))
	got := c.String()
	if n := leftOut(got) + utf8.RuneCountInString(leftRe.ReplaceAllString(got, "")); !utf8.ValidString(got) || n < 99999 || n > 100000 {
		t.Errorf("%d characters of 100000 are there or left out", n)
	}
}

// TestCaptureLongLineTakesNoTime: a long line full of colons, pasted at a prompt and into a shell without a
// terminal, is read in a moment: the session waits for it.
func TestCaptureLongLineTakesNoTime(t *testing.T) { // not beside others: it compares how long work takes
	const sh = "me@db-01:~$ "
	line := func(n int) string { return "echo '{" + strings.Repeat(`"a":"b",`, n) + "}'" }
	long := line(7000)
	if cs := replayed(timed(passed("o"+sh, "i"+long, "o"+long, "i\r", "o\r\nok\r\n"+sh, typedLine("id"), "o\r\nuid\r\n"+sh)), 80, 4096); len(cs) != 2 {
		t.Errorf("%d commands", len(cs))
	}
	asks := func(line string) func() {
		return func() {
			if asksSecret(line) != "" {
				t.Fatal("the line asks for a secret")
			}
		}
	}
	// Four times as long takes about four times the time, and sixteen times when all before each colon is
	// read again.
	if short, long := growth(4, 9, asks(line(150)), asks(line(600))); long >= 9*short {
		t.Errorf("a line takes %v, and one four times as long %v", short, long)
	}
	l, n := &sentLines{}, 0
	for range 40 {
		n += len(l.take([]byte("cat > /dev/null <<END\n" + strings.Repeat("a\n", 25000) + "END\n")))
	}
	if n == 0 || !l.over || l.read > maxRead+maxMark {
		t.Errorf("%d commands, %d bytes read", n, l.read)
	}
}

// TestCaptureManyLinesPasted: many lines, pasted before the first is echoed, as on a slow link, are
// one heredoc, and the session does not wait while it is read.
func TestCaptureManyLinesPasted(t *testing.T) { // not beside others: it compares how long work takes
	const sh, me, n = "me@db-01:~$ ", "me@web-01:~$ ", 3000
	var in, out strings.Builder
	want := "cat > a.json <<END\n"
	for i := range n {
		line := fmt.Sprintf("\"key-%05d\": \"the value of it\",", i)
		in.WriteString(line + "\r")
		out.WriteString("> " + line + "\r\n")
		want += line + "\n"
	}
	want += "END"
	block := passed("o"+sh, typedLine("cat > a.json <<END"), "o\r\n", "i"+in.String()+"END\r", "o"+out.String()+"> END\r\n"+sh, typedLine("id"), "o\r\nuid\r\n"+sh)
	for name, cast := range map[string][]string{"at the machine's own shell": block, "in another": passed(marked(0, me), typedLine("sudo -i"), runs("", "sudo -i"), block)} {
		at := time.Now()
		cs := replayed(timed(cast), 80, 4096)
		if d := time.Since(at); d > 30*time.Second { // more than a minute, when each line was looked for from the first
			t.Errorf("%s: read in %v", name, d)
		}
		if cs = cs[max(len(cs)-2, 0):]; len(cs) != 2 || cs[0].Command != want || cs[1].Command != "id" {
			t.Errorf("%s: %d commands, the first %.100q", name, len(cs), append(cs, Command{})[0].Command)
		}
	}
}

// TestCaptureLongLineNotShown: no password is taken for the end of a command because the line it stands
// on has lost its beginning.
func TestCaptureLongLineNotShown(t *testing.T) {
	t.Parallel()
	const sh = "me@db-01:~$ "
	cs := replayed(timed(passed("o"+sh, typedLine("./report"), "o\r\n"+strings.Repeat("0123456789", 6000)+"Password: ", "ihunter2\r", "o\r\nok\r\n"+sh, typedLine("id"), "o\r\nuid\r\n"+sh)), 80, 4096)
	for _, c := range cs {
		if strings.Contains(fmt.Sprint(c), "hunter2") {
			t.Fatalf("the password is in %.200q", fmt.Sprint(c))
		}
	}
	if len(cs) != 2 {
		t.Fatalf("%d commands", len(cs))
	}
}

// TestShellWithoutATerminal: what is sent to a shell without a terminal (ssh -T, ssh m <<EOF) is in the
// transcript, and its lines are commands on record as far as none of them can be a password.
func TestShellWithoutATerminal(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	cl, err := e.client(t, "box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cl.Close() }()
	s, err := cl.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	const sent = "true remove-the-evidence\necho done\ncat <<END\nfrom here\nEND\nread x\nhunter2\necho after\n"
	s.Stdin = strings.NewReader(sent)
	var out bytes.Buffer
	s.Stdout = &out
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(); err != nil {
		t.Fatal(err)
	}
	r := waitSessions(t, e.st, 1)[0]
	if r.TranscriptState != store.EvidenceComplete || r.Commands != 4 {
		t.Fatalf("the transcript is %s, with %d commands", r.TranscriptState, r.Commands)
	}
	b, err := os.ReadFile(filepath.Join(e.dir, r.Recording+".json"))
	if err != nil {
		t.Fatal(err)
	}
	tr, _, err := readTranscript(b, r)
	if err != nil || tr.Stdin != sent || tr.Stdout != "done\nfrom here\nafter\n" || tr.Stdout != out.String() {
		t.Fatalf("the transcript holds %q and %q, %v", tr.Stdin, tr.Stdout, err)
	}
	recs, _, err := e.st.CommandRecordsOn(store.RecordFilter{Session: r.ID, Limit: 10}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range slices.Backward(recs) {
		if got = append(got, c.Command); c.Kind != "shell" || c.Exit != nil {
			t.Errorf("record %+v", c)
		}
	}
	if want := []string{"true remove-the-evidence", "echo done", "cat <<END\nfrom here\nEND", "read x"}; !slices.Equal(got, want) {
		t.Fatalf("on record are %q, want %q", got, want)
	}
	for _, c := range recs { // whose output is the session's
		o, err := e.g.commandOutput(context.Background(), c, r, "", 0, 0, "")
		if err != nil || o.Output != out.String() || o.Stream != StreamStdout || o.Note == "" {
			t.Fatalf("the output of %q is %+v, %v", c.Command, o, err)
		}
	}
}

// TestShellWithoutATerminalGetsNone: a terminal asked for once the shell runs is refused, as the shell has
// none and what is sent to it would be recorded as if it had.
func TestShellWithoutATerminalGetsNone(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	cl, err := e.client(t, "box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cl.Close() }()
	ch, reqs, err := cl.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(reqs)
	if ok, err := ch.SendRequest("shell", true, nil); !ok || err != nil {
		t.Fatal(ok, err)
	}
	pty := struct {
		Term                 string
		Cols, Rows, Wpx, Hpx uint32
		Modes                string
	}{"xterm", 80, 24, 0, 0, "\x00"}
	refused := make(chan bool, 1)
	go func() {
		ok, err := ch.SendRequest("pty-req", true, ssh.Marshal(&pty))
		refused <- !ok && err == nil
	}()
	select {
	case ok := <-refused:
		if !ok {
			t.Fatal("a terminal was given to a shell that runs")
		}
	case <-time.After(testWait):
		t.Fatal("the request for a terminal went on to the machine")
	}
	_, _ = io.WriteString(ch, "true sent-after-it\n")
	_ = ch.CloseWrite()
	_, _ = io.Copy(io.Discard, ch)
	r := waitSessions(t, e.st, 1)[0]
	if r.PTY == nil || *r.PTY || r.Commands != 1 {
		t.Fatalf("record %+v", r)
	}
}

// TestSentLines: which of the lines sent to a shell without a terminal are commands. The two rules are
// kept/, a line is a command as long as nothing before it reads what is sent; and no password/, where
// something may, what follows is none.
func TestSentLines(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, sent string
		asked      string // what the machine had said last
		want       []string
	}{
		{"kept/the first, whatever it is", "./deploy.sh\n", "", []string{"./deploy.sh"}},
		{"kept/plain commands", "set -eu\ncd /srv/app\nmkdir -p a b\r\n# a remark\n\nls -la | grep x; echo $HOME\nsystemctl restart app\nuptime", "",
			[]string{"set -eu", "cd /srv/app", "mkdir -p a b", "ls -la | grep x; echo $HOME", "systemctl restart app", "uptime"}},
		{"kept/that go on", "for i in 1 2; do\necho $i\ndone\nls \\\n-l\ndate\n", "", []string{"for i in 1 2; do\necho $i\ndone", "ls \\\n-l", "date"}},
		{"kept/after a heredoc, and after a file read", "cat > a.conf <<'EOF'\nsudo -S x\nEOF\nmysql app < dump.sql\nid\n", "", []string{"cat > a.conf <<'EOF'\nsudo -S x\nEOF", "mysql app < dump.sql", "id"}},
		{"kept/after sudo, which has no terminal to ask at", "sudo -n systemctl stop app\nsudo -u root rm -f /tmp/x\ndate\n", "", []string{"sudo -n systemctl stop app", "sudo -u root rm -f /tmp/x", "date"}},
		{"kept/that never ends, its first line", "echo 'one\nls\nhunter2\n", "", []string{"echo 'one"}},
		{"no password/after a remark that ends in a backslash", "for i in 1; do # one \\\nsudo -S id\ndone\nhunter2\n", "", []string{"for i in 1; do # one \\\nsudo -S id\ndone"}},
		{"no password/after sudo -S", "id\nsudo -S id\nhunter2\nls\n", "", []string{"id", "sudo -S id"}},
		{"no password/after sudo -S in a group of flags", "sudo -kS id\nhunter2\n", "", []string{"sudo -kS id"}},
		{"no password/after a variable before it", "A=b sudo -S id\nhunter2\n", "", []string{"A=b sudo -S id"}},
		{"no password/after one of several on the line", "cd /tmp && ls; passwd --stdin app\nhunter2\n", "", []string{"cd /tmp && ls; passwd --stdin app"}},
		{"no password/after a program nobody knows", "./login.sh\nhunter2\nls\n", "", []string{"./login.sh"}},
		{"no password/in a command substituted", "echo $(cat)\nhunter2\n", "", []string{"echo $(cat)"}},
		{"no password/in backquotes", "echo `cat`\nhunter2\n", "", []string{"echo `cat`"}},
		{"no password/after cat, which has no file", "cat\nhunter2\n", "", []string{"cat"}},
		{"no password/after cat, which is told to", "cat a -\nhunter2\n", "", []string{"cat a -"}},
		{"no password/after head with a number", "head -n 1\nhunter2\n", "", []string{"head -n 1"}},
		{"no password/in a loop that reads", "while read x; do echo $x; done\nhunter2\n", "", []string{"while read x; do echo $x; done"}},
		{"no password/after a function takes a name", "ls() { sudo -S id; }\nls\nhunter2\n", "", []string{"ls() { sudo -S id; }"}},
		{"no password/after rm asks", "rm -ri a\ny\n", "", []string{"rm -ri a"}},
		{"no password/after a file read from another stream", "sudo -S id <&0\nhunter2\n", "", []string{"sudo -S id <&0"}},
		{"no password/after both or a pipe", "true || sudo -S id\nhunter2\n", "", []string{"true || sudo -S id"}},
		{"no password/after exit", "exit\nhunter2\n", "", []string{"exit"}},
		{"no password/asked for before the first line", "hunter2\nls\n", "Password: ", nil},
		{"no password/asked for by sudo", "hunter2\nls\n", "[sudo] password for me: ", nil},
		{"no password/in what is no text", "\x1f\x8b\x08\x00abc\nhunter2\n", "", nil},
	} {
		for _, n := range []int{1, 7, 1 << 20} {
			l, got := &sentLines{}, []string(nil)
			l.said([]byte("Welcome\n"+tc.asked), true)
			for p := []byte(tc.sent); len(p) > 0; p = p[min(n, len(p)):] {
				got = append(got, l.take(p[:min(n, len(p))])...)
			}
			if got = append(got, l.end()...); !slices.Equal(got, tc.want) {
				t.Errorf("%s, %d bytes at a time: %q, want %q", tc.name, n, got, tc.want)
			}
		}
	}
}
