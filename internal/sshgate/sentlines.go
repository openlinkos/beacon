package sshgate

import (
	"bytes"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// sentLines tells the commands in what is sent to a shell without a terminal: ssh -T m, or ssh m <<END.
// Nothing is echoed there and no prompt comes, so the lines alone say what they are. The shell reads the
// first, and the next as long as no command before it reads what is sent. After one that may (sudo -S, a
// program Beacon does not know), a line can be its input, a password above all, and is no command any
// more. The session's transcript has all of it.
type sentLines struct {
	line cutText
	open string    // a command that goes on in the next line
	told [2]string // the last line of the output and of the error output, when it has not ended
	over bool      // what comes may be for a program
	read int       // the bytes read to tell where commands end, a long one's again at each of its lines
}

// said takes what the machine sent. A line it leaves open that asks for something is answered by the next
// one sent.
func (l *sentLines) said(p []byte, stderr bool) {
	n := 0
	if stderr {
		n = 1
	}
	if i := bytes.LastIndexByte(p, '\n'); i >= 0 {
		l.told[n], p = "", p[i+1:]
	}
	l.told[n] += string(p)
	l.told[n] = l.told[n][max(len(l.told[n])-200, 0):]
}

// take takes what is sent and returns the commands that end in it.
func (l *sentLines) take(p []byte) (commands []string) {
	for !l.over {
		line, rest, whole := bytes.Cut(p, []byte("\n"))
		if l.line.add(line); !whole {
			return commands
		}
		commands = append(commands, l.next()...)
		p = rest
	}
	return commands
}

// end returns the command in what is left as the session ends: a last line that nothing ended is read all
// the same, and of one that was to go on the first line is certain.
func (l *sentLines) end() (commands []string) {
	if !l.over && !l.line.empty() {
		commands = l.next()
	}
	if first, _, _ := strings.Cut(l.open, "\n"); first != "" && !l.over {
		commands = append(commands, first)
	}
	l.over = true
	return commands
}

// maxRead bounds what telling the commands of one session costs.
const maxRead = 64 << 20

func (l *sentLines) next() []string {
	line, cut := strings.TrimSuffix(l.line.String(), "\r"), l.line.left > 0
	l.line = cutText{}
	if asks(l.told[0]) || asks(l.told[1]) || !utf8.ValidString(line) || strings.ContainsFunc(line, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }) {
		l.over = true
		return nil
	}
	if l.open == "" && (strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#")) {
		return nil
	}
	text := line
	if l.open != "" {
		text = l.open + "\n" + line
	}
	l.read += len(text)
	switch l.open = ""; {
	case cut || len(text) > maxTyped || l.read > maxRead:
		l.over = true
	case unfinished(text):
		l.open = text
		return nil
	default:
		l.over = !leavesInput(text)
	}
	return []string{text}
}

var (
	// hereRe is a line with one heredoc and no other input.
	hereRe   = regexp.MustCompile(`^([^<]*)<<(-?)[ \t]*['"\\]?([\w.-]+)['"]?([^<]*)$`)
	assignRe = regexp.MustCompile(`^\w+=[^'"\\]*$`)
)

// leavesInput reports whether nothing in command reads what is sent to the shell that runs it. It knows
// programs that never do, and takes every other for one that may.
func leavesInput(command string) bool {
	if first, body, ok := strings.Cut(command, "\n"); ok {
		if m := hereRe.FindStringSubmatch(first); m != nil {
			lines := strings.Split(body, "\n")
			if slices.IndexFunc(lines, func(s string) bool { return s == m[3] || m[2] != "" && strings.TrimLeft(s, "\t") == m[3] }) == len(lines)-1 {
				if strings.Count(m[1], `"`)%2 == 0 && strings.Count(m[1], "'")%2 == 0 {
					m[1] = strings.NewReplacer(`"`, "", "'", "").Replace(m[1])
				}
				command = m[1] + " </dev/null " + m[4]
			}
		}
	}
	if strings.Contains(command, "\\\n") && !strings.Contains(command, "#") { // one line, where no remark ends in it
		command = strings.ReplaceAll(command, "\\\n", " ")
	}
	if strings.ContainsAny(command, "`(") || strings.Contains(command, "stdin") || strings.Contains(command, "/fd/") {
		return false
	}
	start, piped := 0, false
	for i := 0; i <= len(command); i++ {
		if i < len(command) {
			switch c := command[i]; {
			case c == '&' && (i > 0 && (command[i-1] == '>' || command[i-1] == '<') || i+1 < len(command) && command[i+1] == '>'): // 2>&1, &>
				continue
			case !strings.ContainsRune("\n;&|", rune(c)):
				continue
			}
		}
		if !piped && !partLeavesInput(command[start:i]) {
			return false
		}
		piped = i < len(command) && command[i] == '|' && command[i-min(i, 1)] != '|' && !strings.HasPrefix(command[i:], "||")
		start = i + 1
	}
	return true
}

// partLeavesInput is leavesInput for one of the commands of a line.
func partLeavesInput(part string) bool {
	words := strings.Fields(part)
	for len(words) > 0 && slices.Contains([]string{"if", "then", "elif", "else", "while", "until", "do", "!", "time", "{"}, words[0]) {
		words = words[1:]
	}
	if len(words) == 0 || strings.HasPrefix(words[0], "#") || slices.Contains([]string{"for", "done", "fi", "}"}, words[0]) {
		return true
	}
	if !strings.ContainsAny(part, `'"\`) && slices.ContainsFunc(words, func(w string) bool { return w[0] == '<' && !strings.HasPrefix(w, "<&") }) {
		return true // it reads that
	}
	if words[0] == "sudo" { // which asks at a terminal only, unless it is told to (-S)
		for words = words[1:]; len(words) > 0 && words[0][0] == '-'; words = words[1:] {
			switch words[0] {
			case "-n", "-E", "-H":
			case "-u", "-g":
				words = words[min(1, len(words)-1):]
			default:
				return false
			}
		}
	}
	for len(words) > 0 && assignRe.MatchString(words[0]) {
		words = words[1:]
	}
	if len(words) == 0 {
		return true
	}
	files, flags := 0, "" // what is a file for certain, and the letters of the flags
	for _, w := range words[1:] {
		switch w = strings.Trim(w, `'"`); {
		case w == "-" || strings.HasSuffix(w, "=-") || strings.HasPrefix(w, "--interactive"):
			return false
		case strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--"):
			flags += w[1:]
		case strings.Contains(w, "/") && !strings.ContainsAny(w, "$>"):
			files++
		}
	}
	switch path.Base(words[0]) {
	case ":", "true", "false", "cd", "pwd", "echo", "printf", "export", "readonly", "local", "unset", "set", "shopt", "umask", "ulimit", "test", "[", "[[", "type",
		"wait", "kill", "sleep", "break", "continue", "ls", "mkdir", "rmdir", "touch", "chmod", "chown", "chgrp", "stat", "readlink", "realpath", "basename", "dirname",
		"du", "df", "uname", "hostname", "hostnamectl", "timedatectl", "date", "uptime", "whoami", "id", "groups", "who", "w", "last", "free", "ps", "pgrep", "pkill",
		"ss", "ip", "netstat", "lsblk", "systemctl", "journalctl", "dmesg", "nproc", "printenv", "sync":
		return true
	case "rm", "cp", "mv", "ln", "killall": // -i asks
		return !strings.ContainsAny(flags, "iI")
	case "sed": // of files, in place
		return strings.HasPrefix(flags, "i")
	case "cat", "head", "tail", "wc", "md5sum", "sha256sum":
		return files > 0 && !strings.Contains(part, ">")
	}
	return false
}
