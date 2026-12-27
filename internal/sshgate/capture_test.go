package sshgate

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// lines writes commands as the tests expect them: the text, the command it was entered inside in front of it.
func lines(cs []Command) []string {
	out := []string{}
	for _, c := range cs {
		s := c.Command
		if c.Within != "" {
			s = c.Within + " > " + s
		}
		out = append(out, s)
	}
	return out
}

// moment is something that passed in a session, and when: i or a what was typed (a: ahead), o what the
// machine sent, r a size.
type moment struct {
	at   time.Duration
	what string
}

func (m moment) String() string { return fmt.Sprintf("%q@%d", m.what, m.at.Milliseconds()) }

func (m moment) typed() bool { return m.what[0] == 'i' || m.what[0] == 'a' }

// timed gives a stream that was written down without its times those of someone who types when the machine
// is quiet.
func timed(cast []string) []moment {
	var at time.Duration
	out := make([]moment, 0, len(cast))
	for _, e := range cast {
		if e[0] == 'i' {
			at += 200 * time.Millisecond
		} else {
			at += 5 * time.Millisecond
		}
		out = append(out, moment{at, e})
	}
	return out
}

// ahead has what was typed reach Beacon by so much before what the machine had sent then: what a slow
// link or a busy machine does. The keys keep their order.
func ahead(ms []moment, by time.Duration) []moment {
	return retimed(ms, func(_ int, m moment) time.Duration { return m.at - by })
}

// bursts has n entries at a time typed at once, at the time of the first of them.
func bursts(ms []moment, n int) []moment {
	var first time.Duration
	return retimed(ms, func(i int, m moment) time.Duration {
		if i%n == 0 {
			first = m.at
		}
		return first
	})
}

func retimed(ms []moment, when func(i int, m moment) time.Duration) []moment {
	out := slices.Clone(ms)
	var last time.Duration
	i := 0
	for k, m := range out {
		if m.typed() {
			last = max(when(i, m), last)
			out[k].at = last
			i++
		}
	}
	slices.SortStableFunc(out, func(a, b moment) int { return cmp.Compare(a.at, b.at) })
	return out
}

// replayed gives a new log what passed in a session, the machine's part of it in pieces of n bytes.
func replayed(ms []moment, cols, n int) []Command {
	start := time.Unix(1700000000, 0)
	now := start
	l := newShellLog(nil, func() time.Time { return now }, cols, 24)
	for _, m := range ms {
		data := m.what[1:]
		if at := start.Add(m.at); at.After(now) {
			now = at
		}
		switch m.what[0] {
		case 'o':
			for len(data) > 0 {
				k := min(n, len(data))
				l.output([]byte(data[:k]))
				data = data[k:]
				now = now.Add(10 * time.Microsecond)
			}
		case 'i', 'a':
			l.inputBy([]byte(data), nil)
		case 'r':
			var c, r int
			_, _ = fmt.Sscanf(data, "%dx%d", &c, &r)
			l.resize(c, r)
		}
	}
	cs, _ := l.done()
	return cs
}

// slowly has the machine rest between any two things it sends.
func slowly(ms []moment, rest time.Duration) []moment {
	out := slices.Clone(ms)
	var by time.Duration
	for i := range out {
		if i > 0 && !out[i].typed() {
			by += rest
		}
		out[i].at += by
	}
	return out
}

// way is one way for a session's keys to come beside the machine's output.
type way struct {
	name string
	ms   []moment
}

// ways are those the commands must be read the same in: the keys as they came, ahead of the output as over a
// slow link or on a busy machine, and typed in bursts.
func ways(ms []moment) []way {
	return []way{
		{"as it passed", ms},
		{"keys 50 ms ahead", ahead(ms, 50*time.Millisecond)}, {"keys 300 ms ahead", ahead(ms, 300*time.Millisecond)}, {"keys 2 s ahead", ahead(ms, 2*time.Second)},
		{"in bursts of 2", bursts(ms, 2)}, {"in bursts of 3", bursts(ms, 3)}, {"all at once", bursts(ms, len(ms))},
		{"slowly", slowly(ms, 20*time.Millisecond)}, {"slowly, all at once", slowly(bursts(ms, len(ms)), 20*time.Millisecond)},
	}
}

// again replays what passed in a session in all these ways, with the machine's output in pieces of several
// sizes.
func again(t *testing.T, ms []moment, want []string, outputs map[string]string) {
	t.Helper()
	for _, w := range ways(ms) {
		for _, n := range []int{1, 7, 1 << 20} {
			if t.Failed() {
				return
			}
			if compare(t, replayed(w.ms, 80, n), want, outputs); t.Failed() {
				t.Logf("%s, %d bytes at a time: %s", w.name, n, w.ms)
			}
		}
	}
}

// setpgidRe is what bash 3.2 says of itself at times on a busy Mac.
var setpgidRe = regexp.MustCompile(`(?m)^bash: child setpgid .*\n`)

func compare(t *testing.T, cs []Command, want []string, outputs map[string]string) {
	t.Helper()
	got := lines(cs)
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("commands\n got %q\nwant %q", got, want)
	}
	for _, c := range cs {
		c.Output = setpgidRe.ReplaceAllString(c.Output, "")
		if w, ok := outputs[c.Command]; ok && strings.TrimRight(c.Output, "\n") != w {
			t.Errorf("the output of %q: %q, want %q", c.Command, c.Output, w)
		}
	}
}

// The capture over recorded sessions, for the shells and programs that are not on every machine the tests
// run on: each is what passed, i what was typed, a what was typed ahead, o what the machine sent, taken
// down in the form each program prints it.

// The marks of the bash that Beacon starts, around a prompt and before a command.
func marked(status int, prompt string) string {
	return fmt.Sprintf("o\x1b]133;D;%d;aid=beacon\a\x1b]133;A;aid=beacon\a\x1b[?2004h\x1b]0;me@web-01: ~\a\x1b[01;32m%s\x1b[00m\x1b]133;B;aid=beacon\a", status, prompt)
}

func runs(echo, command string) string {
	return "o" + echo + "\r\n\x1b[?2004l\r\x1b]133;C;aid=beacon;" + command + "\a"
}

// typedLine is a line typed and echoed.
func typedLine(s string) []string { return []string{"i" + s, "o" + s, "i\r"} }

// redrawn is a line typed in Python from 3.13, which draws all of it again at each key, in colours: keys
// typed at prompt, behind the indentation that is there.
func redrawn(prompt, indent, keys string) string {
	var b strings.Builder
	for i := range keys {
		at := len(prompt) + len(indent) + i
		fmt.Fprintf(&b, "\x1b[?25l\x1b[%dD\x1b[1;35m%s\x1b[0m%s%s\x1b[%dD\x1b[?12l\x1b[?25h\x1b[%dC", at, prompt, indent, keys[:i+1], at+1, at+1)
	}
	return b.String()
}

// passed is what passed, one part after another.
func passed(parts ...any) []string {
	var out []string
	for _, p := range parts {
		switch p := p.(type) {
		case string:
			out = append(out, p)
		case []string:
			out = append(out, p...)
		}
	}
	return out
}

func TestCaptureRecorded(t *testing.T) {
	t.Parallel()
	const me, root = "me@web-01:~$ ", "\x1b[?2004h\x1b]0;root@web-01: ~\aroot@web-01:~# "
	const taken = "\r\n\x1b[?2004l\r"
	mysql := "\r\nWelcome to the MySQL monitor.  Commands end with ; or \\g.\r\nYour MySQL connection id is 12\r\n\r\nmysql> "
	const table = "+---+\r\n| 1 |\r\n+---+\r\n| 1 |\r\n+---+\r\n1 row in set (0.00 sec)\r\n\r\n"
	zero, one := 0, 1
	const python, pythonRuns = "\x1b[?2004h\x1b[?1h\x1b=\x1b[?25l\x1b[1;35m>>> \x1b[0m\x1b[4D\x1b[?12l\x1b[?25h\x1b[4C", "\n\r\x1b[?2004l\x1b[?1l\x1b>"
	cases := []struct {
		name    string
		cast    []string
		want    []string
		outputs map[string]string
		exits   map[string]*int
		secrets []string // what must be nowhere
	}{
		{name: "a block in Python 3.14, which indents the next line", cast: passed("o"+me, typedLine("python3 -q"), "o\r\n"+python,
			"i1+1\r", "o"+redrawn(">>> ", "", "1+1")+"\x1b[7D"+pythonRuns+"2\r\n"+python,
			"ifor i in range(2):\r", "o"+redrawn(">>> ", "", "for i in range(2):")+"\x1b[?25l\x1b[22D\n\x1b[1;35m... \x1b[0m    \x1b[8D\x1b[?12l\x1b[?25h\x1b[8C",
			"iprint('n', i)\r", "o"+redrawn("... ", "    ", "print('n', i)")+"\x1b[?25l\x1b[21D\n\x1b[1;35m... \x1b[0m    \x1b[8D\x1b[?12l\x1b[?25h\x1b[8C",
			"i\r", "o\x1b[8D"+pythonRuns+"n 0\r\nn 1\r\n"+python, "i\x04", "o\x1b[4D"+pythonRuns+me, typedLine("echo ok"), "o\r\nok\r\n"+me),
			want:    []string{"python3 -q", "python3 -q > 1+1", "python3 -q > for i in range(2):\nprint('n', i)", "echo ok"},
			outputs: map[string]string{"1+1": "2", "for i in range(2):\nprint('n', i)": "n 0\nn 1", "echo ok": "ok"}},
		{name: "bash 5 with marks", cast: passed(marked(0, me), typedLine("ls /x"), runs("", "ls /x"), "ols: cannot access '/x': No such file or directory\r\n", marked(2, me),
			"i\x1b[A", "ols /x", "i\x7f\x7f", "o\b\b\x1b[K", "i/ho\t", "o/home/", "i\r", runs("", "ls /home/"), "ome\r\n", marked(0, me), "i\r", "o"+taken, marked(0, me)),
			want: []string{"ls /x", "ls /home/"}, outputs: map[string]string{"ls /home/": "me"}, exits: map[string]*int{"ls /home/": &zero}},
		{name: "sudo -i and mysql in it", cast: passed(marked(0, me), typedLine("sudo -i"), runs("", "sudo -i"), "o[sudo] password for me: ", "ihunter2\r", "o\r\n", "o"+root,
			typedLine("systemctl restart nginx"), "o"+taken, "o"+root, "i\x1b[A", "osystemctl restart nginx", "i\x1b[D\x1b[D\x1b[D", "o\b\b\b", "iX\x7f", "o\x1b[1@X\b\x1b[1P", "i\r", "o"+taken, "o"+root,
			typedLine("mysql -uroot -p"), "o"+taken+"Enter password: ", "is3cret\r", "o"+mysql, typedLine("select 1"), "o\r\n    -> ", typedLine(";"), "o\r\n"+table+"mysql> ",
			typedLine("quit"), "o\r\nBye\r\n", "o"+root, typedLine("exit"), "o"+taken+"logout\r\n", marked(0, me), typedLine("echo outside"), runs("", "echo outside"), "ooutside\r\n", marked(0, me)),
			want:    []string{"sudo -i", "sudo -i > systemctl restart nginx", "sudo -i > systemctl restart nginx", "sudo -i > mysql -uroot -p", "mysql -uroot -p > select 1\n;", "mysql -uroot -p > quit", "sudo -i > exit", "echo outside"},
			outputs: map[string]string{"select 1\n;": strings.TrimSpace(strings.ReplaceAll(table, "\r", "")), "echo outside": "outside", "quit": "Bye", "exit": "logout", "systemctl restart nginx": ""},
			exits:   map[string]*int{"sudo -i": &zero, "echo outside": &zero, "exit": nil}, secrets: []string{"hunter2", "s3cret"}},
		{name: "the terminal closed in sudo -i", cast: passed(marked(0, me), typedLine("sudo -i"), runs("", "sudo -i"), "o"+root, typedLine("tail -f /var/log/syslog"), "o"+taken+"Dec 22 line\r\n"),
			want: []string{"sudo -i", "sudo -i > tail -f /var/log/syslog"}, outputs: map[string]string{"tail -f /var/log/syslog": "Dec 22 line"}, exits: map[string]*int{"sudo -i": nil}},
		{name: "a wrong password twice", cast: passed(marked(0, me), typedLine("sudo -i"), runs("", "sudo -i"), "o[sudo] password for me: ", "ihunter1\r", "o\r\nSorry, try again.\r\n[sudo] password for me: ",
			"ihunter2\r", "o\r\nsudo: 2 incorrect password attempts\r\n", marked(1, me)), want: []string{"sudo -i"}, exits: map[string]*int{"sudo -i": &one}, secrets: []string{"hunter1", "hunter2"}},
		{name: "a shell that took Beacon's prompt over", cast: passed(marked(0, me), typedLine("/bin/sh"), runs("", "/bin/sh"), "o"+me+"\x1b]133;B;aid=beacon\a", typedLine("echo inside"), "o\r\ninside\r\n"+me+"\x1b]133;B;aid=beacon\a",
			typedLine("exit"), "o\r\n", marked(0, me), typedLine("echo outside"), runs("", "echo outside"), "ooutside\r\n", marked(0, me)),
			want: []string{"/bin/sh", "/bin/sh > echo inside", "/bin/sh > exit", "echo outside"}, outputs: map[string]string{"echo inside": "inside", "echo outside": "outside"},
			exits: map[string]*int{"/bin/sh": &zero, "echo inside": nil}},
		{name: "a pasted block", cast: passed(marked(0, me), "i\x1b[200~echo 1\recho 2\x1b[201~", "o\x1b[7mecho 1\r\necho 2\x1b[27m", "i\r", "o\x1b[A\r"+me+"echo 1\r\necho 2"+taken+"\x1b]133;C;aid=beacon;echo 1\a1\r\n",
			"o\x1b]133;D;0;aid=beacon\a\x1b]133;A;aid=beacon\a\x1b]133;C;aid=beacon;echo 2\a2\r\n", marked(0, me)),
			want: []string{"echo 1", "echo 2"}, outputs: map[string]string{"echo 1": "1", "echo 2": "2"}},
		{name: "typed ahead at the marked shell", cast: passed(marked(0, me), typedLine("sleep 1"), runs("", "sleep 1"), "aecho hi\r", "oecho hi\r\n", marked(0, me), runs("echo hi", "echo hi"), "ohi\r\n", marked(0, me)),
			want: []string{"sleep 1", "echo hi"}, outputs: map[string]string{"echo hi": "hi", "sleep 1": ""}},
		// typed after Ctrl-C, before the machine has answered it
		{name: "Ctrl-C at the first line, no answer", cast: []string{"o" + me, "iecho no", "oecho no", "i\x03", "o^C", "aecho yes\r", "oecho yes\r\n", "oyes\r\n" + me, "iecho x\r", "oecho x\r\n", "ox\r\n" + me},
			want: []string{"echo yes", "echo x"}, outputs: map[string]string{"echo yes": "yes", "echo x": "x"}},
		{name: "Ctrl-C at an empty line", cast: []string{"o" + me, "i\x03", "o^C", "aecho yes\r", "oecho yes\r\n", "oyes\r\n" + me, "iecho x\r", "oecho x\r\n", "ox\r\n" + me},
			want: []string{"echo yes", "echo x"}, outputs: map[string]string{"echo yes": "yes", "echo x": "x"}},
		{name: "Ctrl-C answered after the next line", cast: []string{"o" + me, "iecho no", "oecho no", "i\x03", "o^C", "aecho yes\r", "oecho yes\r\n", "o\r\n" + me, "oyes\r\n" + me, "iecho x\r", "oecho x\r\n", "ox\r\n" + me},
			want: []string{"echo yes", "echo x"}, outputs: map[string]string{"echo yes": "yes", "echo x": "x"}},
		{name: "Ctrl-C over a slow link", cast: []string{"o" + me, "iecho no", "oecho no", "i\x03", "aecho yes\r", "o^C\r\n" + me + "echo yes\r\n", "oyes\r\n" + me, "iecho x\r", "oecho x\r\n", "ox\r\n" + me},
			want: []string{"echo yes", "echo x"}, outputs: map[string]string{"echo yes": "yes", "echo x": "x"}},
		{name: "a heredoc typed ahead", cast: []string{"o\x1b[?2004h", "ome@box:$ ", "icat <<END\rone two\rEND\recho x''y\r", "ocat <<END" + taken, "o\x1b[?2004h> ", "oone two" + taken, "o\x1b[?2004h> END" + taken,
			"oone two\r\n", "o\x1b[?2004h", "ome@box:$ ", "oecho x''y" + taken, "oxy\r\n", "o\x1b[?2004h", "ome@box:$ "}, want: []string{"cat <<END\none two\nEND", "echo x''y"},
			outputs: map[string]string{"cat <<END\none two\nEND": "one two", "echo x''y": "xy"}},
		{name: "a heredoc at the marked shell", cast: passed(marked(0, me), typedLine("cat <<END"), "o"+taken+"\x1b[?2004h> ", typedLine("  two  words"), "o"+taken+"\x1b[?2004h> ", typedLine("END"), runs("", "cat <<END\r\n  two  words\r\nEND"),
			"o  two  words\r\n", marked(0, me)), want: []string{"cat <<END\n  two  words\nEND"}, outputs: map[string]string{"cat <<END\n  two  words\nEND": "  two  words"}},
		{name: "the history turned off", cast: passed(marked(0, me), typedLine("set +o history"), runs("", "set +o history"), marked(0, me), typedLine("id -u"), runs("", "set +o history"), "o1000\r\n", marked(0, me)),
			want: []string{"set +o history", "id -u"}, outputs: map[string]string{"id -u": "1000"}},
		{name: "cat at the marked shell", cast: passed(marked(0, me), typedLine("cat"), runs("", "cat"), "ihello\r", "ohello\r\nhello\r\n", "i\x04", marked(0, me), typedLine("true"), runs("", "true"), marked(0, me)),
			want: []string{"cat", "cat > hello", "true"}, outputs: map[string]string{"cat": "hello"}},
		{name: "ssh to another machine", cast: passed(marked(0, me), typedLine("ssh web-02"), runs("", "ssh web-02"), "ome@web-02's password: ", "ihunter2\r", "o\r\nLast login: Mon\r\n\x1b[?2004hme@web-02:~$ ", typedLine("cd /srv"), "o"+taken+"\x1b[?2004hme@web-02:/srv$ ",
			"iecho half", "oecho half", "i\x03", "o^C\x1b[?2004l\r\r\n\x1b[?2004hme@web-02:/srv$ ", typedLine("ls"), "o"+taken+"site\r\n\x1b[?2004hme@web-02:/srv$ ", "i\x04", "o\x1b[?2004l\r\r\nlogout\r\nConnection to web-02 closed.\r\n", marked(0, me)),
			want: []string{"ssh web-02", "ssh web-02 > cd /srv", "ssh web-02 > ls"}, outputs: map[string]string{"ls": "site", "cd /srv": ""}, secrets: []string{"hunter2"}},
		{name: "a container's shell", cast: passed(marked(0, me), typedLine("docker exec -it app sh"), runs("", "docker exec -it app sh"), "o/ # \x1b[6n", "i\x1b[14;5R", typedLine("ps"), "o\r\nPID   USER\r\n    1 root\r\n/ # \x1b[6n", "i\x1b[17;5R",
			typedLine("cd /etc"), "o\r\n/etc # \x1b[6n", "i\x1b[18;8R", typedLine("exit"), "o\r\n", marked(0, me)),
			want: []string{"docker exec -it app sh", "docker exec -it app sh > ps", "docker exec -it app sh > cd /etc", "docker exec -it app sh > exit"}, outputs: map[string]string{"ps": "PID   USER\n    1 root"}},
		{name: "psql", cast: passed(marked(0, me), typedLine("psql"), runs("", "psql"), "opsql (16.1)\r\nType \"help\" for help.\r\n\r\nme=> ", typedLine("select 1"), "o\r\nme-> ", typedLine("+ 1;"), "o\r\n ?column?\r\n----------\r\n        2\r\n(1 row)\r\n\r\nme=> ",
			typedLine("\\c app"), "o\r\nYou are now connected to database \"app\".\r\napp=> ", typedLine("select 3;"), "o\r\n 3\r\napp=> ", typedLine("\\q"), "o\r\n", marked(0, me)),
			want: []string{"psql", "psql > select 1\n+ 1;", "psql > \\c app", "psql > select 3;", "psql > \\q"}, outputs: map[string]string{"select 3;": " 3", "\\q": ""}},
		{name: "fish 4 with marks of its own", cast: passed("o\x1b[?2004h\x1b]133;A;click_events=1\ame@web-01 ~> \x1b[K\r\x1b[13C", "il", "o\x1b[38;2;0;95;215ml\x1b[90ms -la\x1b[m\x1b[7D\x1b[C", "is", "o\x1b[13D\x1b[13Cls\x1b[90m -la\x1b[m\x1b[4D",
			"i\r", "o\x1b[K\r\n\x1b[?2004l\x1b]133;C;cmdline_url=ls\asite\r\n\x1b]133;D;0\a", "o\x1b[?2004h\x1b]133;A;click_events=1\ame@web-01 ~> \x1b[K\r\x1b[13C", typedLine("false"), "o\x1b[K\r\n\x1b[?2004l\x1b]133;C;cmdline_url=false\a\x1b]133;D;1\a",
			"o\x1b[?2004h\x1b]133;A;click_events=1\ame@web-01 ~ [1]> \x1b[K"),
			want: []string{"ls", "false"}, outputs: map[string]string{"ls": "site", "false": ""}, exits: map[string]*int{"ls": &zero, "false": &one}},
		{name: "a switch", cast: passed("o\r\nUser Access Verification\r\n\r\nswitch-1>", typedLine("enable"), "o\r\nPassword: ", "ihunter2\r", "o\r\nswitch-1#", typedLine("sh ver"), "o\r\nBeacon test switch 1.0\r\n --More-- ", "i ", "o\b\b\b\b\b\b\b\b\b\b          \b\b\b\b\b\b\b\b\b\bUptime 3 days\r\nswitch-1#",
			"iconf t\r", "oconf t\r\nswitch-1(config)#", "iint gi0/1\r", "oint gi0/1\r\nswitch-1(config-if)#", "ishut?", "oshut?\r\nshutdown  \r\n\r\nswitch-1(config-if)#shut", "idown\r", "odown\r\nswitch-1(config-if)#", "iend\r", "oend\r\nswitch-1#", "iexit\r", "oexit\r\n"),
			want: []string{"enable", "sh ver", "conf t", "int gi0/1", "shutdown", "end", "exit"}, secrets: []string{"hunter2"}},
		{name: "vim's keys", cast: passed(marked(0, me), typedLine("sudo vim /etc/hosts"), runs("", "sudo vim /etc/hosts"), "o\x1b[?1049h\x1b[22;0;0t\x1b[?1h\x1b=\x1b[H\x1b[2J127.0.0.1 localhost\x1b[1;1H", "iiecho not a command\r", "oecho not a command\r\n", "i\x1b:wq\r",
			"o\x1b[24;1H:wq\r\x1b[?1l\x1b>\x1b[24;1H\r\n\x1b[?1049l", marked(0, me)), want: []string{"sudo vim /etc/hosts"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, w := range ways(timed(c.cast)) {
				for _, n := range []int{1 << 20, 7, 1} {
					cs := replayed(w.ms, 80, n)
					compare(t, cs, c.want, c.outputs)
					for _, x := range cs {
						if want, ok := c.exits[x.Command]; ok && (want == nil) != (x.Exit == nil) || ok && want != nil && *want != *x.Exit {
							t.Errorf("the exit status of %q: %v", x.Command, x.Exit)
						}
					}
					b, _ := json.Marshal(cs)
					for _, s := range c.secrets {
						if strings.Contains(string(b), s) {
							t.Errorf("%q is in the transcript: %s", s, b)
						}
					}
					if t.Failed() {
						t.Fatalf("%s, %d bytes at a time: %s", w.name, n, w.ms)
					}
				}
			}
		})
	}
}

// played gives a stream with its times in milliseconds: each time, then what passed at it.
func played(parts ...any) []moment {
	var out []moment
	for i := 0; i < len(parts); i += 2 {
		out = append(out, moment{time.Duration(parts[i].(int)) * time.Millisecond, parts[i+1].(string)})
	}
	return out
}

// TestCaptureTypedAhead replays what passed on a busy machine, where keys come before what they are for, and
// the machine shows them where it happens to be. Two rules hold there. A line is kept, with what is known of
// it, even where nothing says surely what read it. And what may be a password is never kept, in a command, a
// line entered inside one or an output, even where that costs a line.
func TestCaptureTypedAhead(t *testing.T) {
	t.Parallel()
	const me, box, taken = "me@web-01:~$ ", "root@box:# ", "\r\n\x1b[?2004l\r"
	const mark = "\x1b[1m\x1b[7m%\x1b[27m\x1b[1m\x1b[0m                                                                               \r \r" // zsh's, before its prompt
	const zsh = "\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m\u279c\x1b[39m  work \x1b[K\x1b[62C\x1b[34m[9:37:04]\x1b[39m\x1b[71D\x1b[?2004h"
	const over, arrowUp = "\x1b[?2004l\r\r\n", "\x1b[A"
	long := strings.Repeat("abcdefghi ", 14) + "end"
	for _, c := range []struct {
		name string
		ms   []moment
		want []string
		out  map[string]string
	}{
		{"kept/the prompt came after its first key", played(0, "o"+me, 100, "i/bin/sh\r", 101, "o/bin/sh\r\n", 102, "iecho inside\r", 103, "oe", 110, "o"+box+"cho inside\r\n", 112, "oinside\r\n"+box,
			300, "iexit\r", 301, "oexit\r\n", 302, "o"+me), []string{"/bin/sh", "/bin/sh > echo inside", "/bin/sh > exit"}, map[string]string{"echo inside": "inside"}},
		{"kept/the prompt came after its first key, and the line again", played(0, "o"+me, 100, "i/bin/sh\r", 101, "o/bin/sh\r\n", 102, "iecho inside\r", 103, "oe", 110, "o"+box+"echo inside\r\n", 112, "oinside\r\n"+box,
			300, "iexit\r", 301, "oexit\r\n", 302, "o"+me), []string{"/bin/sh", "/bin/sh > echo inside", "/bin/sh > exit"}, map[string]string{"echo inside": "inside"}},
		{"kept/at a prompt never seen before", played(0, "o"+me, 100, "i/bin/sh\r", 101, "o/bin/sh\r\n", 102, "iecho inside\r", 103, "oecho inside\r\n", 110, "o%F{green}\u279c%f  %1~ echo inside\r\n", 112, "oinside\r\n%F{green}\u279c%f  %1~ "),
			[]string{"/bin/sh", "/bin/sh > echo inside"}, map[string]string{"echo inside": "inside"}},
		{"kept/two lines, the second at the prompt of the first", played(0, "o"+mark, 1, "o"+zsh, 90, "asleep 0.4\r", 262, "os\bsleep 0.4"+over, 277, "aecho fir''st\r", 277, "oecho fir''st\r\n", 513, "aecho sec''ond\r",
			514, "o"+mark, 514, "o"+zsh+"e\becho fir''st"+over, 525, "ofirst\r\n"+mark, 525, "o"+zsh, 526, "oe\becho sec''ond"+over, 541, "osecond\r\n"+mark, 595, "o"+zsh),
			[]string{"sleep 0.4", "echo fir''st", "echo sec''ond"}, map[string]string{"echo fir''st": "first", "echo sec''ond": "second"}},
		{"kept/begun before the prompt and completed at it", played(0, "o"+mark, 1, "o"+zsh, 90, "itouch unique-name\r", 121, "ot\btouch unique-name"+over, 201, "ils uni", 201, "ols uni", 280, "o"+mark, 280, "o"+zsh+"l\bls uni",
			370, "i\t", 388, "oque-name\x1b[1m \x1b[0m", 476, "i\r", 482, "o\b\x1b[0m \b", 482, "o"+over, 485, "ounique-name\r\n", 485, "o"+mark, 485, "o"+zsh),
			[]string{"touch unique-name", "ls unique-name"}, map[string]string{"ls unique-name": "unique-name"}},
		// bash 5 on a busy machine: the terminal shows the keys while the command before them runs, and bash shows them again behind its prompt
		{"kept/shown before the prompt and completed at it", played(2, "o\x1b[?2004hme@box:$ ", 41, "itouch unique-name\r", 93, "otouch unique-name"+taken, 131, "ils uni", 182, "ols uni", 200, "o\x1b[?2004h", 200, "ome@box:$ ls uni", 240, "i\t", 290, "oque-name ", 326, "i\r",
			380, "o"+taken, 387, "ounique-name\r\n", 388, "o\x1b[?2004hme@box:$ "), []string{"touch unique-name", "ls unique-name"}, map[string]string{"ls unique-name": "unique-name"}},
		{"kept/shown before the prompt and completed at it, the prompt and the line at once", played(1, "o\x1b[?2004h", 1, "ome@box:$ ", 33, "itouch unique-name\r", 84, "otouch unique-name"+taken, 117, "ils uni", 167, "ols uni", 197, "o\x1b[?2004hme@box:$ ls uni", 233, "i\t", 283, "oque-name ",
			318, "i\r", 371, "o"+taken, 375, "ounique-name\r\n", 376, "o\x1b[?2004h", 376, "ome@box:$ "), []string{"touch unique-name", "ls unique-name"}, map[string]string{"ls unique-name": "unique-name"}},
		{"kept/completed before the prompt", played(2, "o\x1b[?2004hme@box:$ ", 41, "itouch unique-name\r", 93, "otouch unique-name"+taken, 181, "ils uni", 182, "ols uni", 183, "i\t", 184, "o\t", 200, "o\x1b[?2004hme@box:$ ", 200, "ols unique-name ", 326, "i\r",
			380, "o"+taken, 387, "ounique-name\r\n", 388, "o\x1b[?2004hme@box:$ "), []string{"touch unique-name", "ls unique-name"}, map[string]string{"ls unique-name": "unique-name"}},
		{"kept/completed and entered before the prompt", played(2, "o\x1b[?2004hme@box:$ ", 41, "itouch unique-name\r", 93, "otouch unique-name"+taken, 181, "ils uni", 182, "ols uni", 183, "i\t", 184, "o\t", 185, "i\r", 186, "o\r\n", 200, "o\x1b[?2004hme@box:$ ", 200, "ols unique-name ",
			201, "o"+taken, 207, "ounique-name\r\n", 208, "o\x1b[?2004hme@box:$ "), []string{"touch unique-name", "ls unique-name"}, map[string]string{"ls unique-name": "unique-name"}},
		{"kept/completed before the first prompt", played(2, "ils uni", 3, "ols uni", 60, "i\t", 61, "o\t", 200, "o\x1b[?2004hme@box:$ ", 200, "ols unique-name ", 340, "i\r", 380, "o"+taken, 387, "ounique-name\r\n", 388, "o\x1b[?2004hme@box:$ ",
			500, "iid\r", 501, "oid"+taken+"uid=0\r\n\x1b[?2004hme@box:$ "), []string{"ls unique-name", "id"}, map[string]string{"ls unique-name": "unique-name", "id": "uid=0"}},
		{"kept/taken from the history before the prompt", played(2, "o\x1b[?2004hme@box:$ ", 41, "iecho one\r", 93, "oecho one"+taken+"one\r\n", 181, "i"+arrowUp, 182, "o^[[A", 200, "o\x1b[?2004hme@box:$ ", 200, "oecho one", 326, "i\r", 380, "o"+taken, 387, "oone\r\n", 388, "o\x1b[?2004hme@box:$ "),
			[]string{"echo one", "echo one"}, map[string]string{"echo one": "one"}},
		{"kept/taken from the history before the prompt, and a line after it", played(0, "o\x1b[?2004hme@box:$ ", 2, "itouch f\r", 3, "otouch f"+taken, 5, "i"+arrowUp, 5, "o^[[A", 6, "i\r", 6, "o\r\n", 9, "iecho one\r", 10, "oecho one\r\n", 11, "o\x1b[?2004hme@box:$ touch f\x1b[K"+taken,
			294, "o\x1b[?2004hme@box:$ ", 294, "oecho one"+taken, 295, "oone\r\n\x1b[?2004hme@box:$ "), []string{"touch f", "touch f", "echo one"}, map[string]string{"echo one": "one"}},
		{"kept/typed in the first row under a line that was completed", played(0, "o\x1b[?2004hme@box:$ ", 176, "ils uni", 190, "ols uni", 217, "i\t", 231, "oque-name ", 410, "i\r", 424, "o"+taken, 559, "itouch f\r", 573, "otouch f", 577, "o\r\n", 724, "ounique-name\r\n", 735, "o\x1b[?2004hme@box:$ ",
			735, "otouch f"+taken, 739, "o\x1b[?2004hme@box:$ "), []string{"ls unique-name", "touch f"}, nil},
		{"kept/typed where the output came right behind it", played(0, "o\x1b[?2004hme@box:$ ", 90, "iecho one\r", 130, "oecho one"+taken, 424, "itouch f", 464, "otouch f", 551, "i\r", 697, "oone\r\n", 698, "o\r\n\x1b[?2004hme@box:$ ", 699, "otouch f"+taken, 720, "o\x1b[?2004hme@box:$ "),
			[]string{"echo one", "touch f"}, nil},
		{"kept/one command entered twice before it was shown", played(0, "o\x1b[?2004hme@box:$ ", 4, "itrue\r", 10, "iid\r", 12, "itrue\r", 20, "otrue"+taken, 33, "oid\r\n", 34, "otrue\r\n", 46, "o\x1b[?2004hme@box:$ id"+taken, 47, "ouid=0\r\n\x1b[?2004hme@box:$ ",
			47, "otrue"+taken, 50, "o\x1b[?2004hme@box:$ "), []string{"true", "id", "true"}, map[string]string{"id": "uid=0"}},
		{"kept/completed before the prompt of the marked shell", played(0, marked(0, me), 80, "isleep 1\r", 81, runs("sleep 1", "sleep 1"), 182, "ils uni", 183, "ols uni", 213, "i\t", 214, "o\t", 244, "i\r", 245, "o\r\n", 413, marked(0, me), 414, "ols unique-name ", 415, runs("", "ls unique-name "),
			416, "ounique-name\r\n", 417, marked(0, me)), []string{"sleep 1", "ls unique-name"}, map[string]string{"ls unique-name": "unique-name"}},
		{"kept/given to a program with a tab in it", played(0, "o\x1b[?2004hme@box:$ ", 90, "icat\r", 91, "ocat"+taken, 200, "ia $ a", 201, "oa $ a", 210, "i\t", 211, "o\t", 220, "ib\r", 221, "ob\r\n", 222, "oa $ a\tb\r\n", 400, "i\x04", 401, "o\x1b[?2004hme@box:$ "),
			[]string{"cat", "cat > a $ a   b"}, map[string]string{"a $ a   b": "a $ a\tb"}},
		{"kept/recalled before the prompt, and more typed", played(0, "o"+mark, 1, "o"+zsh, 90, "iecho one\r", 93, "oe\becho one"+over, 94, "oone\r\n"+mark, 180, "i\x1b[A", 200, "o"+zsh+"echo one", 290, "i more", 300, "o mor", 300, "oe",
			390, "i\r", 391, "o\x1b[?2004l", 391, "o\r\r\n", 392, "oone more\r\n"+mark, 392, "o"+zsh), []string{"echo one", "echo one more"}, map[string]string{"echo one": "one", "echo one more": "one more"}},
		{"kept/shown by the terminal, and again by the shell", played(0, "o"+me, 100, "asleep 0.4\r", 174, "osleep 0.4\r\n", 330, "aecho fir''st\r", 345, "oecho fir''st\r\n", 510, "aecho sec''ond\r", 510, "o"+me, 511, "oecho fir''st\r\nfirst\r\n"+me+"echo sec''ond\r\n",
			514, "oecho sec''ond\r\nsecond\r\n"+me), []string{"sleep 0.4", "echo fir''st", "echo sec''ond"}, map[string]string{"echo fir''st": "first", "echo sec''ond": "second"}},
		{"kept/for a program, before the marked shell said that it runs", played(0, marked(0, me), 100, "iread x\r", 105, "iblue\r", 106, "oread x"+taken, 106, "oblue\r\n", 107, "o\x1b]133;C;aid=beacon;read x\a", 110, "iecho z\r", 111, "oecho z\r\n",
			120, marked(0, me)+"echo z"+taken+"\x1b]133;C;aid=beacon;echo z\az\r\n"+marked(0, me)[1:]), []string{"read x", "read x > blue", "echo z"}, map[string]string{"echo z": "z"}},
		{"kept/at a prompt whose right end came with the line", played(0, "o"+mark, 50, "iless f\r", 50, "oless f\r\n", 100, "o"+zsh+"l\bless f"+over, 110, "o\x1b[?1h\x1b=\rone\r\n\x1b[7m(END)\x1b[27m\x1b[K", 200, "iqecho ok\recho s''o\r",
			201, "o\r\x1b[K\x1b[?1l\x1b>"+mark, 202, "o"+zsh+"e\becho ok"+over, 203, "ook\r\n"+mark, 204, "o"+zsh+"e\becho s''o"+over, 205, "oso\r\n"+mark, 206, "o"+zsh),
			[]string{"less f", "echo ok", "echo s''o"}, map[string]string{"echo ok": "ok", "echo s''o": "so"}},
		{"kept/a pager's key, shown before the prompt of a shell in one with marks of its own", played(0, "o\x1b]133;D;0\a\x1b]133;A\ame@web-01:~$ \x1b]133;B\a", 50, "i/bin/sh\r", 51, "o/bin/sh\r\n\x1b]133;C;/bin/sh\a", 56, "iless f\r", 57, "oless f\r\n", 62, "iG", 62, "oG",
			64, "ome@web-01:~$ %{\x1b]133;B\a%}less f\r\n", 72, "o\x1b[?1h\x1b=\rone\r\n:\x1b[K", 74, "iq", 75, "o\r\x1b[K\x1b[?1l\x1b>", 76, "ome@web-01:~$ %{\x1b]133;B\a%}", 80, "iecho ok\r", 81, "oecho ok\r\nok\r\nme@web-01:~$ %{\x1b]133;B\a%}"),
			[]string{"/bin/sh", "/bin/sh > less f", "/bin/sh > echo ok"}, map[string]string{"echo ok": "ok"}},
		{"kept/after a list of completions that ends as the line does", played(0, "ome@web-01:~$ ", 50, "ils sa", 60, "i\t", 70, "ols sa\ame-", 100, "i\t", 110, "i\t", 120, "i2", 150, "o\r\n", 200, "i\r", 220, "osame-1  same-2  \r\nme@web-01:~$ ls same-", 230, "o2", 240, "o\r\nsame-2\r\nme@web-01:~$ "),
			[]string{"ls same-2"}, map[string]string{"ls same-2": "same-2"}},
		{"kept/shown before the first prompt, with the word Password in it and a clock behind it", played(0, "o"+mark, 80, "istty -echo; printf 'Password: '; read x\r", 86, "ostty -echo; printf 'Password: '; read x\r\n", 170, "o"+zsh[:strings.Index(zsh, "\x1b[K")], 210, "o"+zsh[strings.Index(zsh, "\x1b[K"):]+"s\bstty -echo; printf 'Password: '; read x"+over,
			300, "oPassword: ", 470, "ihunter2\r", 475, "o"+mark, 476, "o"+zsh, 560, "iecho ok\r", 562, "oe\becho ok"+over, 563, "ook\r\n"+mark, 564, "o"+zsh),
			[]string{"stty -echo; printf 'Password: '; read x", "echo ok"}, map[string]string{"echo ok": "ok"}},
		{"kept/shown before the first prompt, and a password asked for next", played(0, "o"+mark, 87, "istty -echo; printf 'Password: '; read x; stty echo\r", 93, "ostty -echo; printf 'Password: '; read x; stty echo\r\n", 176, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x ", 222, "o\x1b[K\x1b[41C\x1b[34m[10:53:52]\x1b[39m\x1b[51D\x1b[?2004hs\bstty -echo; printf 'Password: '; read x;\x1b[K\x1b[1Cstty echo\x1b[?2004l\r\r\n", 310, "oPassword: ", 483, "ihunter2\r", 488, "o"+mark, 489, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[10:53:53]\x1b[39m\x1b[51D\x1b[?2004h", 570, "iecho ok\r", 572, "oe\becho ok\x1b[?2004l\r\r\n", 572, "ook\r\n"+mark, 572, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[10:53:53]\x1b[39m\x1b[51D\x1b[?2004h"),
			[]string{"stty -echo; printf 'Password: '; read x; stty echo", "echo ok"}, map[string]string{"echo ok": "ok"}},
		{"kept/typed as the shell took the line before it, whose row had not ended", played(0, "o"+mark, 1, "o"+zsh, 100, "isleep 0.4\r", 150, "os\bsleep 0.4\x1b[?2004l", 212, "aecho fir''st\r", 262, "o\r\r\n", 263, "oecho fir''st\r\n",
			560, "o"+mark, 561, "o"+zsh+"e\becho fir''st"+over, 563, "ofirst\r\n"+mark, 564, "o"+zsh), []string{"sleep 0.4", "echo fir''st"}, map[string]string{"echo fir''st": "first"}},
		{"no password/shown before the command hid it", played(0, "o"+me, 80, "istty -echo; read x; stty echo\r", 81, "ostty -echo; read x; stty echo\r\n", 170, "ihunter2\r", 172, "ohunter2\r\n", 190, "o"+me, 270, "iecho ok\r", 271, "oecho ok\r\nok\r\n"+me),
			[]string{"stty -echo; read x; stty echo", "echo ok"}, map[string]string{"stty -echo; read x; stty echo": "", "echo ok": "ok"}},
		{"no password/shown before the marked shell said that the command runs", played(0, marked(0, me), 100, "iread -rs x\r", 105, "ihunter2\r", 106, "oread -rs x"+taken, 107, "ohunter2\r\n", 108, "o\x1b]133;C;aid=beacon;read -rs x\a", 109, marked(0, me)[0:1]+"\r\n"+marked(0, me)[1:]),
			[]string{"read -rs x"}, nil},
		{"kept/after a password that was shown, for the shell the same command starts", played(0, "o"+me, 80, "ish -c 'printf \"Password: \"; stty -echo; read p; stty echo; echo; exec sh'\r", 81, "osh -c 'printf \"Password: \"; stty -echo; read p; stty echo; echo; exec sh'\r\n",
			84, "oPassword: ", 86, "ihunter2\r", 86, "ohunter2\r\n", 91, "iecho root\r", 92, "oecho root\r\n", 95, "o\r\n", 99, "osh-3.2$ echo root\r\nroot\r\nsh-3.2$ ", 200, "iexit\r", 201, "oexit\r\n"+me),
			[]string{"sh -c 'printf \"Password: \"; stty -echo; read p; stty echo; echo; exec sh'", "sh -c 'printf \"Password: \"; stty -echo; read p; stty echo; echo; exec sh' > echo root", "sh -c 'printf \"Password: \"; stty -echo; read p; stty echo; echo; exec sh' > exit"}, map[string]string{"echo root": "root"}},
		{"kept/after a password that was shown before its prompt", played(0, "o"+me, 80, "ish -c 'printf \"Password: \"; stty -echo; read p; stty echo; echo; exec sh'\r", 81, "osh -c 'printf \"Password: \"; stty -echo; read p; stty echo; echo; exec sh'\r\n",
			86, "ihunter2\r", 86, "ohunter2\r\n", 88, "oPassword: ", 91, "iecho root\r", 92, "o\r\n", 96, "osh-3.2$ echo root\r\nroot\r\nsh-3.2$ ", 200, "iexit\r", 201, "oexit\r\n"+me),
			[]string{"sh -c 'printf \"Password: \"; stty -echo; read p; stty echo; echo; exec sh'", "sh -c 'printf \"Password: \"; stty -echo; read p; stty echo; echo; exec sh' > echo root", "sh -c 'printf \"Password: \"; stty -echo; read p; stty echo; echo; exec sh' > exit"}, map[string]string{"echo root": "root"}},
		{"no password/two of them, both shown before the command hid them", played(0, "o"+me, 80, "iread -s a; read -s b\r", 81, "oread -s a; read -s b\r\n", 90, "ihunter2\r", 91, "ohunter2\r\n", 95, "ihunter3\r", 96, "ohunter3\r\n", 99, "o"+me, 200, "iecho ok\r", 201, "oecho ok\r\nok\r\n"+me),
			[]string{"read -s a; read -s b", "echo ok"}, map[string]string{"read -s a; read -s b": "", "echo ok": "ok"}},
		{"no password/one given before its prompt, and the next at it", played(0, "o"+me, 80, "iread -sp 'Password: ' a\r", 81, "oread -sp 'Password: ' a\r\n", 86, "ihunter2\r", 86, "ohunter2\r\n", 88, "oPassword: ", 300, "ihunter3\r", 301, "o"+me, 400, "iecho ok\r", 401, "oecho ok\r\nok\r\n"+me),
			[]string{"read -sp 'Password: ' a", "echo ok"}, map[string]string{"echo ok": "ok"}},
		{"kept/after a password that was not shown nor asked for", played(0, "o"+me, 80, "iread -s p; exec sh\r", 81, "oread -s p; exec sh\r\n", 90, "ihunter2\r", 95, "iecho root\r", 96, "oecho root\r\n", 99, "osh-3.2$ echo root\r\nroot\r\nsh-3.2$ ", 200, "iexit\r", 201, "oexit\r\n"+me),
			[]string{"read -s p; exec sh", "read -s p; exec sh > echo root", "read -s p; exec sh > exit"}, map[string]string{"echo root": "root"}},
		{"kept/with its output alone, Enter having come before the prompt", played(0, "o"+mark, 1, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[Jme@web-01% \x1b[K\x1b[?2004h", 90, "iecho one\r", 93, "oe\becho one"+over, 105, "oone\r\n"+mark, 187, "i\r", 192, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[Jme@web-01% \x1b[K\x1b[?2004h"+over,
			201, "o"+mark, 206, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[Jme@web-01% \x1b[K\x1b[?2004h"), []string{"echo one"}, map[string]string{"echo one": "one"}},
		{"kept/longer than a row before the first prompt, and changed at it", played(0, "o"+mark, 81, "iecho "+long, 81, "oecho "+long, 110, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[11:35:25]\x1b[39m\x1b[51D\x1b[?2004he\becho abcdefghi abcdefghi abcdefghi abcdef\x1b[Kghi abcdefg \r\x1b[Kh\rhi abcdefghi abcdefghi abcdefghi abcdefghi abcdefghi abcdefghi abcdefghi", 110, "o abcdefg \r\x1b[Kh\rhi abcd", 175, "oefghi end", 345, "i\x01", 350, "o\x1b[A\x1b[A\x1b[12C", 432, "i\x1b[C\x1b[C\x1b[C\x1b[C n", 434, "o\x1b[1C\x1b[1C\x1b[1C\x1b[1C\x1b[1C\x1b[9P\x1b[38Chi abcdefg\x1b[9P\x1b[70Chi abcdefghi abcdefghi end\x1b[A\x1b[A\x1b[16Cn\x1b[9P\x1b[37Cghi abcdef\x1b[9P\x1b[70Cghi abcdefghi abcdefghi end\x1b[A\x1b[A\x1b[16C", 522, "i\r", 522, "o\x1b[?2004l\x1b[2B\r\r\n", 523, "on "+long+"\r\n\x1b[1m\x1b[7m%\x1b[27m\x1b[1m\x1b[0m                                                                               \r \r", 523, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[11:35:26]\x1b[39m\x1b[51D\x1b[?2004h"),
			[]string{"echo n " + long}, nil},
		{"kept/with its output alone, taken at a prompt that says nothing", timed(passed(marked(0, me), typedLine("sudo -i"), runs("", "sudo -i"), "als\r", "ols\r\n", "o\x1b[?2004hdb-1 | ", "ols"+over, "ofile-1\r\n", "o\x1b[?2004hdb-1 | ")),
			[]string{"sudo -i", "sudo -i > ls"}, map[string]string{"ls": "file-1"}},
		{"kept/with its output alone, the prompt having come with an empty line that was taken at it", played(0, "o"+mark, 2, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[12:39:33]\x1b[39m\x1b[51D\x1b[?2004h", 100, "iecho one\r", 121, "oe\becho one\x1b[?2004l\r\r\n", 142, "oone\r\n", 164, "o"+mark, 251, "i\r", 251, "o\r\n", 323, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[12:39:33]\x1b[39m\x1b[51D\x1b[?2004h\x1b[?2004l\r\r\n", 360, "o"+mark, 375, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[12:39:34]\x1b[39m\x1b[51D\x1b[?2004h"),
			[]string{"echo one"}, map[string]string{"echo one": "one"}},
		{"kept/typed before the prompt, and a word of it erased", played(0, "o"+mark, 90, "iecho one two", 176, "oecho one two", 187, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[12:44:13]\x1b[39m\x1b[51D\x1b[?2004he\becho one two", 527, "i\x17", 527, "o\b\b\b   \b\b\b", 663, "ithree\r", 683, "ot", 684, "ohree\x1b[?2004l\r\r\n", 684, "oone three\r\n"+mark, 684, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[12:44:14]\x1b[39m\x1b[51D\x1b[?2004h"),
			[]string{"echo one three"}, map[string]string{"echo one three": "one three"}},
		{"no password/typed and edited before the question that it answers", played(0, "ihunter2 xyz", 20, "i\x17", 200, "obox# Password: hunter2 xyz", 201, "o\b\b\b   \b\b\b", 400, "iabc\r", 401, "oabc\r\nbox# "),
			nil, nil},
		{"kept/typed and edited before the prompt", played(0, "iecho one two", 18, "i\x17", 44, "o"+mark, 222, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[Jme@box:a-directory-of-its-own-x% \x1b[K\x1b[?2004h", 222, "oe\becho one", 222, "o two", 322, "o\b\b\b   \b\b\b", 444, "ithree\r", 744, "ot", 744, "ohree\x1b[?2004l\r\r\n", 745, "oone three\r\n"+mark, 745, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[Jme@box:a-directory-of-its-own-x% \x1b[K\x1b[?2004h"),
			[]string{"echo one three"}, map[string]string{"echo one three": "one three"}},
		{"kept/typed and edited before the prompt, with one at the right end", played(0, "o"+mark, 90, "iecho one two", 90, "i\x17", 176, "oecho one two", 187, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[12:44:13]\x1b[39m\x1b[51D\x1b[?2004he\becho one two", 527, "o\b\b\b   \b\b\b", 663, "ithree\r", 683, "ot", 684, "ohree\x1b[?2004l\r\r\n", 684, "oone three\r\n"+mark, 684, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[12:44:14]\x1b[39m\x1b[51D\x1b[?2004h"),
			[]string{"echo one three"}, map[string]string{"echo one three": "one three"}},
		{"kept/edited before the prompt, and drawn in two parts", played(0, "o"+mark, 39, "iecho one two", 161, "oecho one two", 217, "i\x17", 256, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[13:48:29]\x1b[39m\x1b[51D\x1b[?2004he\becho one two", 370, "o\b\b\b   \b\b\b", 375, "ithree\r", 495, "oth", 515, "oree\x1b[?2004l\r\r\n", 535, "oone three\r\n", 555, "o"+mark, 575, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[13:48:29]\x1b[39m\x1b[51D", 595, "o\x1b[?2004h"),
			[]string{"echo one three"}, map[string]string{"echo one three": "one three"}},
		{"kept/found by a search typed while a command ran, and not what that printed", played(0, "iecho needle\r", 0, "iecho hay\r", 18, "o"+mark, 18, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[Jme@box:a-directory-of-its-own-x% \x1b[K\x1b[?2004h", 208, "oe\becho needle\x1b[?2004l\r\r\n", 208, "oneedle\r\n"+mark, 208, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[Jme@box:a-directory-of-its-own-x% \x1b[K\x1b[?2004h", 289, "oe\becho hay\x1b[?2004l\r\r\n", 522, "i\x12", 522, "ineed", 522, "i\r", 556, "ohay\r\n"+mark, 556, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[Jme@box:a-directory-of-its-own-x% \x1b[K\x1b[?2004h", 817, "o\r\r\nbck-i-search: _\x1b[K\x1b[A\x1b[18C", 924, "oecho \x1b[4mn\x1b[24meedle\x1b[1B\x1b[30Dn_\x1b[A\x1b[22C\x1b[4mn\x1b[4me\x1b[24m\x1b[1B\x1b[25De_\x1b[A\x1b[21C\x1b[1C\x1b[4me\x1b[4me\x1b[24m\x1b[1B\x1b[25De_\x1b[A\x1b[20C\x1b[2C\x1b[4me\x1b[4md\x1b[24m\x1b[1B\x1b[25Dd_\x1b[A\x1b[19C", 1100, "o\x1b[24mn\x1b[24me\x1b[24me\x1b[24md\x1b[1B\r\x1b[K\x1b[A\x1b[38C\x1b[?2004l\x1b[1B\r", 1100, "oneedle\r\n"+mark, 1100, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[Jme@box:a-directory-of-its-own-x% ", 1100, "o\x1b[K\x1b[?2004h"),
			[]string{"echo needle", "echo hay", "echo needle"}, map[string]string{"echo hay": "hay"}},
		{"kept/taken from the history while a command ran, and not what that printed", played(0, "iecho one\r", 191, "o"+mark, 191, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[13:52:35]\x1b[39m\x1b[51D\x1b[?2004h", 230, "iecho two\r", 302, "oe\becho one\x1b[?2004l\r\r\n", 323, "oone\r\n", 323, "o"+mark, 328, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[13:52:35]\x1b[39m\x1b[51D\x1b[?2004h", 516, "oe\becho two\x1b[?2004l\r\r\n", 604, "i\x1b[A", 685, "i\x1b[A", 783, "i\r", 794, "otwo\r\n"+mark, 797, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[13:52:35]\x1b[39m\x1b[51D\x1b[?2004h", 884, "oecho two", 965, "o\b\b\bone", 1063, "o\x1b[?2004l\r\r\n", 1063, "oone\r\n", 1063, "o"+mark, 1068, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x ", 1068, "o\x1b[K\x1b[41C\x1b[34m[13:52:36]\x1b[39m\x1b[51D\x1b[?2004h"),
			[]string{"echo one", "echo two", "echo one"}, map[string]string{"echo two": "two"}},
		{"kept/typed before the prompt, and edited in the middle", played(0, "o"+mark, 106, "iecho ac", 110, "oecho ac", 124, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own- \x1b[K\x1b[42C\x1b[34m[12:45:30]\x1b[39m\x1b[52D\x1b[?2004he\becho ac", 476, "i\x1b[D", 476, "o\b", 629, "ib", 632, "obc\b", 931, "i\x01", 933, "o\b\b\b\b\b\b\b", 1014, "i\r", 1014, "o\x1b[?2004l", 1014, "o\r\r\n", 1014, "oabc\r\n"+mark, 1014, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own- \x1b[K\x1b[42C\x1b[34m[12:45:31]\x1b[39m\x1b[52D\x1b[?2004h"),
			[]string{"echo abc"}, map[string]string{"echo abc": "abc"}},
		{"kept/typed ahead into a program, with its output", played(0, "ienv PS1='root@box:# ' /bin/sh\r", 0, "iecho inside\r", 0, "icat\r", 0, "ix1\r", 164, "i\x04", 255, "iexit\r", 342, "iecho outside\r", 1216, "o"+mark, 1216, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x ", 1216, "o\x1b[K\x1b[41C\x1b[34m[12:41:42]\x1b[39m\x1b[51D\x1b[?2004h", 1473, "oe", 1477, "o\benv PS1='root@box:# ' /bin/sh\x1b[?2004l\r\r\n", 1489, "o\x1b[?1034h", 1489, "oroot@box:# ", 1576, "oecho inside\r\n", 1583, "oinside\r\nroot@box:# ", 1755, "ocat\r\n", 1849, "ox1\r\nx1\r\n", 2164, "o^D\b\b", 2164, "oroot@box:# ", 2255, "oe", 2255, "oxit\r\nexit\r\n", 2357, "o"+mark+"echo outside\r\n", 2359, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[12:41:43]\x1b[39m\x1b[51D\x1b[?2004he\becho outside\x1b[?2004l\r\r\n", 2400, "ooutside\r\n"+mark, 2402, "o\r\x1b[0m\x1b[27m\x1b[24m\x1b[J\x1b[32m➜\x1b[39m  a-directory-of-its-own-x \x1b[K\x1b[41C\x1b[34m[12:41:43]\x1b[39m\x1b[51D\x1b[?2004h"),
			[]string{"env PS1='root@box:# ' /bin/sh", "env PS1='root@box:# ' /bin/sh > echo inside", "env PS1='root@box:# ' /bin/sh > cat", "cat > x1", "env PS1='root@box:# ' /bin/sh > exit", "echo outside"}, map[string]string{"x1": "x1"}},
		{"kept/a shell that says something as it ends", played(0, "o"+me, 100, "i/bin/sh\r", 101, "o/bin/sh\r\n", 110, "o"+box, 200, "iexit\r", 219, "oexit\r\n", 300, "iecho outside\r", 434, "oexit\r\n", 434, "o"+me, 523, "oecho outside\r\n", 526, "ooutside\r\n"+me),
			[]string{"/bin/sh", "/bin/sh > exit", "echo outside"}, map[string]string{"echo outside": "outside", "exit": "exit"}},
		{"kept/the session ended before the shell said what runs", played(0, marked(0, me), 100, "iecho last\r", 101, "oecho last"+taken), []string{"echo last"}, nil},
		{"kept/a pager after a prompt never seen before", played(0, "o"+me, 100, "i/bin/sh\r", 101, "iless -X f\r", 102, "iG", 103, "i/udp\r", 104, "iq", 105, "iecho after\r", 150, "o/bin/sh\r\n", 155, "obox ~ %{%}", 155, "oless -X f\r\n",
			160, "o\x1b[?1h\x1b=\r", 160, "oone\r\ntwo\r\n\x1b[7m(END)\x1b[27m\x1b[K", 170, "o\r\x1b[K/\x1b[Ku\bu\x1b[Kd\bd\x1b[Kp\bp\r\x1b[K", 171, "oPattern not found", 172, "o\r\x1b[K\x1b[?1l\x1b>", 173, "obox ~ %{%}", 174, "oecho after\r\nafter\r\nbox ~ %{%}"),
			[]string{"/bin/sh", "/bin/sh > less -X f", "/bin/sh > echo after"}, map[string]string{"echo after": "after"}},
		{"kept/a pager and its keys, shown before it started", played(0, "o"+me, 100, "iless -X f\r", 101, "oless -X f\r\n", 102, "iG", 102, "oG", 103, "i/udp\r", 103, "o/udp\r\n", 110, "o\x1b[?1h\x1b=\r", 111, "oone\r\ntwo\r\n\x1b[7m(END)\x1b[27m\x1b[K",
			120, "o\r\x1b[K/udp\r\x1b[KPattern not found\r\x1b[K:", 200, "iqecho after\r", 201, "o\r\x1b[K\x1b[?1l\x1b>"+me+"echo after\r\nafter\r\n"+me),
			[]string{"less -X f", "echo after"}, map[string]string{"echo after": "after"}},

		{"no password/typed before its prompt", played(0, "o"+me, 100, "isudo -i\r", 101, "osudo -i\r\n", 102, "ihunter2\r", 102, "ohunter2\r\n", 110, "oPassword: ", 200, "ihunter2\r", 210, "o\r\n"+box, 400, "iid\r", 401, "oid\r\nuid=0\r\n"+box),
			[]string{"sudo -i", "sudo -i > id"}, map[string]string{"id": "uid=0"}},
		{"no password/shown behind its prompt", played(0, "o"+me, 100, "isudo -i\r", 101, "osudo -i\r\n", 102, "oPassword: ", 103, "ihunter2\r", 103, "ohunter2\r\n", 110, "o"+box, 400, "iid\r", 401, "oid\r\nuid=0\r\n"+box),
			[]string{"sudo -i", "sudo -i > id"}, map[string]string{"sudo -i": "Password: \n" + box + "id\nuid=0\n" + strings.TrimSpace(box), "id": "uid=0"}},
		{"no password/shown in part behind its prompt", played(0, "o"+me, 100, "isudo -i\r", 101, "osudo -i\r\n", 102, "oPassword: ", 103, "ihunter2\r", 103, "ohun", 105, "o\r\n", 110, "o"+box, 400, "iid\r", 401, "oid\r\nuid=0\r\n"+box),
			[]string{"sudo -i", "sudo -i > id"}, map[string]string{"sudo -i": "Password: \n" + box + "id\nuid=0\n" + strings.TrimSpace(box), "id": "uid=0"}},
		{"no password/at the marked shell", played(0, marked(0, me), 100, "isudo id\r", 101, runs("sudo id", "sudo id"), 102, "ihunter2\r", 102, "oPassword: hunter2\r\n", 110, "o\r\nuid=0\r\n"+marked(0, me)[1:], 300, "iid\r", 301, runs("id", "id"), 302, "ouid=1\r\n"+marked(0, me)[1:]),
			[]string{"sudo id", "id"}, map[string]string{"sudo id": "Password: \n\nuid=0", "id": "uid=1"}},
		{"no password/typed before its prompt, with a line after it", played(0, "o"+me, 100, "isudo -i\r", 101, "osudo -i\r\n", 102, "ihunter2\r", 102, "ohunter2\r\n", 103, "iid\r", 103, "oid\r\n", 110, "oPassword: ", 111, "o\r\n", 112, "o"+box+"id\r\nuid=0\r\n"+box),
			[]string{"sudo -i", "sudo -i > id"}, map[string]string{"id": "uid=0"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, n := range []int{1 << 20, 7, 1} {
				cs := replayed(c.ms, 80, n)
				compare(t, cs, c.want, c.out)
				if b, _ := json.Marshal(cs); strings.Contains(string(b), "hun") {
					t.Errorf("the password is in the transcript: %s", b)
				}
				if t.Failed() {
					t.Fatalf("%d bytes at a time: %s", n, c.ms)
				}
			}
		})
	}
}

// TestCaptureFault: a fault in reading one terminal ends the reading of that terminal alone. What ran is
// kept, and what the machine sends passes on.
func TestCaptureFault(t *testing.T) {
	t.Parallel()
	l := newShellLog(nil, time.Now, 80, 24)
	faults := 0
	l.fault = func(any, []byte) { faults++ }
	l.output([]byte("me@box:$ "))
	l.inputBy([]byte("sudo -i\r"), nil)
	l.output([]byte("sudo -i\r\nroot@box:# "))
	l.scr = nil
	for range 2 {
		if out := l.output([]byte("more\r\n")); string(out) != "more\r\n" {
			t.Errorf("the machine's output: %q", out)
		}
		l.inputBy([]byte("id\r"), nil)
		l.resize(100, 30)
	}
	if cs, _ := l.done(); faults != 1 || len(cs) != 1 || cs[0].Command != "sudo -i" {
		t.Errorf("%d faults, commands %q", faults, lines(cs))
	}
}

// feed passes what was recorded through a session, as its terminal and its machine do.
func (s *session) feed(t *testing.T, cast []string) {
	t.Helper()
	for _, e := range cast {
		var ok bool
		if e[0] == 'o' {
			_, ok = s.output([]byte(e[1:]), false)
		} else {
			ok = s.input([]byte(e[1:]))
		}
		if !ok {
			t.Fatalf("%q was refused", e)
		}
	}
}

// TestTerminalCommands: the commands of an open terminal: those running are listed, an ended one's output
// is read while the session goes on, and each has its record, in the order they were entered, with the
// command it was entered inside.
func TestTerminalCommands(t *testing.T) {
	t.Parallel()
	e := setup(t)
	m, _ := e.st.Machine("box")
	s := e.g.newSession(Actor{Name: "claude-code", Key: "token:claude-code"}, m, "20261130-120000-abcdef-1")
	s.pty = true
	if err := s.start("shell", ""); err != nil {
		t.Fatal(err)
	}
	const me, root, taken = "me@web-01:~$ ", "root@web-01:~# ", "\r\n"
	records := func() []store.CommandRecord {
		s.commands.wait()
		recs, _, err := e.st.CommandRecords(store.RecordFilter{Session: s.rec.ID})
		if err != nil {
			t.Fatal(err)
		}
		return recs
	}
	s.feed(t, passed(marked(0, me), typedLine("sudo -i"), runs("", "sudo -i"), "o[sudo] password for me: ", "ihunter2\r", "o"+taken+root, typedLine("whoami"), "o"+taken+"root\r\n"+root,
		typedLine("sleep 60"), "o"+taken))
	var now []string
	for _, c := range e.g.runningCommands() {
		if c.Session != s.rec.ID || c.Seq != 0 || c.Exit != nil || c.Ms != 0 || c.Machine != "box" || c.Actor != "claude-code" || c.Kind != "shell" {
			t.Errorf("a running command: %+v", c)
		}
		now = append(now, c.Within+">"+c.Command)
	}
	if got := strings.Join(now, " "); got != "sudo -i>sleep 60 >sudo -i" && got != ">sudo -i sudo -i>sleep 60" {
		t.Errorf("running: %q", got)
	}
	recs := records()
	if len(recs) != 1 || recs[0].Command != "whoami" || recs[0].Within != "sudo -i" {
		t.Fatalf("the records while it is open: %+v", recs)
	}
	out, err := e.g.commandOutput(context.Background(), recs[0], s.record(), "", 0, 0, "")
	if err != nil || out.Output != "root" || out.Source != SourceTranscript || out.SessionState != store.SessionLive {
		t.Errorf("the output while it is open: %+v %v", out, err)
	}
	s.feed(t, passed("i\x03", "o^C\r\n"+root, typedLine("exit"), "o"+taken+"logout\r\n", marked(0, me), typedLine("tail -f log"), runs("", "tail -f log"), "oline\r\n"))
	tr := s.finish(nil, true)
	got := map[string]store.CommandRecord{}
	for _, r := range records() {
		got[r.Command] = r
	}
	if len(got) != 5 || got["sudo -i"].Exit == nil || *got["sudo -i"].Exit != 0 || got["sleep 60"].Within != "sudo -i" || got["exit"].Within != "sudo -i" ||
		got["tail -f log"].Within != "" || got["tail -f log"].Exit != nil {
		t.Errorf("the records: %+v", got)
	}
	if want := []string{"sudo -i", "sudo -i > whoami", "sudo -i > sleep 60", "sudo -i > exit", "tail -f log"}; strings.Join(lines(tr.Commands), "|") != strings.Join(want, "|") {
		t.Errorf("the transcript's commands: %q", lines(tr.Commands))
	}
	for text, want := range map[string]string{"whoami": "root", "exit": "logout", "tail -f log": "line"} {
		out, err := e.g.commandOutput(context.Background(), got[text], tr.SessionRecord, "", 0, 0, "")
		if err != nil || out.Output != want && out.Output != want+"\n" || out.Source != SourceTranscript || out.SessionState != store.SessionEnded {
			t.Errorf("the output of %q once it ended: %+v %v", text, out, err)
		}
	}
	if len(e.g.runningCommands()) != 0 {
		t.Error("an ended session has running commands")
	}
}

// TestPodTerminalCommands: the lines entered in a pod's terminal are records of their own: at the pod's
// own prompt in a shell, inside the command in any other program. The transcript keeps no keys.
func TestPodTerminalCommands(t *testing.T) {
	t.Parallel()
	e := setup(t)
	for _, c := range []struct {
		kind, command string
		tty           bool
		cast          []string
		want          []string
	}{
		{KindKubeExec, "/bin/sh", true, passed("o/ # \x1b[6n", "i\x1b[1;5R", typedLine("ls"), "o\r\napp\r\n/ # ", typedLine("exit"), "o\r\n"), []string{"kube_exec /bin/sh", "shell ls", "shell exit"}},
		{KindKubeExec, "sh -c 'exec bash || exec sh'", true, passed("oroot@app:/# ", typedLine("id"), "o\r\nuid=0\r\nroot@app:/# "), []string{"kube_exec sh -c 'exec bash || exec sh'", "shell id"}},
		{KindKubeExec, "psql", true, passed("oapp=# ", typedLine("select 1;"), "o\r\n 1\r\napp=# "), []string{"kube_exec psql", "shell psql > select 1;"}},
		{KindKubeAttach, "", true, passed("o$ ", typedLine("ls"), "o\r\napp\r\n$ "), []string{"shell ls"}},
		{KindKubeExec, "cat", false, passed("ihello\n", "ohello\n"), []string{"kube_exec cat"}},
	} {
		k, err := e.g.OpenKubeSession(Actor{Name: "claude-code", Key: "token:claude-code"}, KubeTarget{Cluster: "prod", Namespace: "web", Pod: "app-1", Kind: c.kind, Command: c.command, TTY: c.tty}, func() {})
		if err != nil {
			t.Fatal(err)
		}
		k.s.feed(t, c.cast)
		rec := k.Finish(nil)
		recs, _, err := e.st.CommandRecords(store.RecordFilter{Session: rec.ID})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, r := range recs {
			s := r.Kind + " "
			if r.Within != "" {
				s += r.Within + " > "
			}
			got[s+r.Command] = true
		}
		for _, w := range c.want {
			if !got[w] || len(got) != len(c.want) {
				t.Errorf("%s %q: records %v, want %q", c.kind, c.command, got, c.want)
				break
			}
		}
		if tr, err := e.g.Session(rec.ID); err != nil || (tr.Stdin == "") != c.tty || tr.Stdout == "" {
			t.Errorf("%s %q: the transcript %+v %v", c.kind, c.command, tr, err)
		}
	}
}

// FuzzCapture: whatever a machine sends and a person types, the capture neither fails nor hides output, and
// it ends.
func FuzzCapture(f *testing.F) {
	f.Add([]byte("$ \x00ls\r\x01ls\r\nfile\r\n$ "), uint8(80))
	f.Add([]byte("\x1b]133;A;aid=beacon\a$ \x1b]133;B;aid=beacon\a\x00cat <<E\rx\rE\r\x01cat <<E\r\n> x\r\n> E\r\n\x1b]133;C;aid=beacon;cat\ax\r\n\x1b]133;D;0;aid=beacon\a"), uint8(20))
	f.Add([]byte("> \x00'\r'\r\x01'\r\n> '\r\n> \x00\x1b[A\x1b[200~a\rb\x1b[201~\r\x01\x1b[?2004la\r\nb\r\n\x1b[?1049h\x1b[?1049l"), uint8(3))
	f.Add([]byte("\u279c  x \x00i\x7f\x15tmux\r\x01tmux\r\n\x1b[?1049h$ \x00ls\r\x01ls\r\n$ \x1b[?1049l$ "), uint8(40))
	f.Fuzz(func(t *testing.T, data []byte, cols uint8) {
		now := time.Unix(1700000000, 0)
		l := newShellLog(nil, func() time.Time { now = now.Add(10 * time.Millisecond); return now }, int(cols), 10)
		sent, seen := 0, 0
		for i, part := range strings.FieldsFunc(string(data), func(r rune) bool { return r == 0 || r == 1 }) {
			if i%2 == 0 {
				sent += len(part)
				seen += len(l.output([]byte(part)))
			} else {
				l.inputBy([]byte(part), nil)
			}
			l.running()
			if i%7 == 6 {
				l.resize(int(cols)+i, 5+i%20)
			}
		}
		if !strings.Contains(string(data), "\x1b") && seen != sent {
			t.Errorf("%d bytes were sent and %d shown", sent, seen)
		}
		for _, c := range first(l.done()) {
			if strings.TrimSpace(c.Command) == "" {
				t.Errorf("an empty command: %+v", c)
			}
		}
	})
}

func first(cs []Command, _ bool) []Command { return cs }

// BenchmarkCapture: what a machine prints passes through the capture, with a command running and a line
// typed ahead of it.
func BenchmarkCapture(b *testing.B) {
	chunk := []byte(strings.Repeat("Dec 22 08:00:00 web-01 app[123]: GET /index.html 200 12ms\r\n", 500))
	for _, ahead := range []bool{false, true} {
		b.Run(fmt.Sprintf("ahead=%v", ahead), func(b *testing.B) {
			l := newShellLog(nil, time.Now, 120, 40)
			l.output([]byte("$ "))
			l.inputBy([]byte("cat log\r"), nil)
			l.output([]byte("cat log\r\n"))
			if ahead {
				l.inputBy([]byte("echo never shown\r"), nil)
			}
			b.SetBytes(int64(len(chunk)))
			for b.Loop() {
				l.output(chunk)
			}
		})
	}
}
