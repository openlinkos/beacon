package sshgate

import (
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What the text before the cursor says: whether it is a prompt, whether two prompts are of one shell, and
// whether what was entered at one goes on in the next line. The screen tells what stands there and
// nothing tells what it means, so these are rules of thumb. What they decide is where a command ends and
// inside which other it was entered, never its text.

var (
	// accountRe is who and where in a prompt: alice@web-01.
	accountRe = regexp.MustCompile(`[\w.-]+@[\w.-]+`)
	// nameRe is the name a prompt starts with: switch-1 of switch-1(config)#, mysql of mysql>.
	nameRe  = regexp.MustCompile(`^[\[(<\s]*([\w.-]+)`)
	numbers = regexp.MustCompile(`\d+`)
	// pagerPromptRe is what a pager shows while it waits for a key: less, more, a device's.
	pagerPromptRe = regexp.MustCompile(`^(?::|.*\(END\)|lines \d+-.*|(?i:\W*more\W*(?:\(\d+%\))?.*--\W*))\s*$`)
	// psqlRe is psql's prompt, which starts with the database's name and changes with \connect, and
	// psqlNextRe the one of a line that goes on.
	psqlRe     = regexp.MustCompile(`^\S*=[*!?]?[#>] ?$`)
	psqlNextRe = regexp.MustCompile(`^\S*[-'"($][*!?]?[#>] ?$`)
	// moreRe are the prompts of a line that goes on which stand for nothing else: python's and node's
	// (...), sqlite's, ipython's, mysql's, and zsh's, which name what is open. Python from 3.13 and ipython
	// put the next line's indentation after theirs.
	moreRe = regexp.MustCompile(`^(?:\.\.\. *|\s*\.\.\.[>:] *|\s+(?:;?->|['"` + "`" + `]>|/\*>) ?|(?:(?:` +
		`for|while|repeat|select|until|if|then|else|elif|math|cond|cmdor|cmdand|pipe|errpipe|foreach|case|function|subsh|cursh|array|` +
		`quote|dquote|bquote|cmdsubst|mathsubst|elif-then|heredocd?|braceparamd?|always) ?)+> ?|(?:foreach|while)\? ?)$`)
	// sqlRe are the prompts of SQL clients whose statements end with a semicolon.
	sqlRe = regexp.MustCompile(`^(?:mysql|MariaDB \[[^\]]*\]|sqlite|SQLite\S* \S+-|SQL)> ?$`)
)

// lastMark is the last character of a prompt that is not a space, and firstMark the first.
func lastMark(s string) rune {
	r, _ := utf8.DecodeLastRuneInString(strings.TrimRightFunc(s, unicode.IsSpace))
	return r
}

func firstMark(s string) rune {
	r, _ := utf8.DecodeRuneInString(strings.TrimLeftFunc(s, unicode.IsSpace))
	return r
}

// themeMarks are the arrows that prompts of themes start or end with.
const themeMarks = "\u276f\u279c\u00bb\u03bb\u25b6\u2192\ue0b0"

// shellPrompt reports whether s ends as a shell's prompt does, or starts as one of a theme.
func shellPrompt(s string) bool { return endsAsPrompt(s) || themed(s) }

func endsAsPrompt(s string) bool {
	return strings.TrimSpace(s) != "" && strings.ContainsRune("$#%>"+themeMarks, lastMark(s))
}

// themed reports whether s starts with a theme's arrow. What was typed after such a prompt does too.
func themed(s string) bool {
	return strings.TrimSpace(s) != "" && strings.ContainsRune(themeMarks, firstMark(s))
}

// asks reports whether s ends as a question does, or a prompt for one answer: Username:, remove 'x'? and
// Continue [Y/n].
func asks(s string) bool {
	return strings.ContainsRune(":?)]\uff1a\uff1f", lastMark(s)) && strings.TrimSpace(s) != ""
}

// samePrompt reports whether a and b are prompts of one shell or program: the same but for the directory,
// the time, or a device's mode. The prompt of another account or another machine is another shell's, and
// so is root's (#) beside a person's ($).
func samePrompt(a, b string) bool {
	if a == b {
		return true
	}
	fa, fb := firstMark(a), firstMark(b)
	if fa == utf8.RuneError || fb == utf8.RuneError {
		return false
	}
	if fa == fb && fa > unicode.MaxASCII && !unicode.IsLetter(fa) { // a theme's arrow, before the directory
		return true
	}
	if psqlRe.MatchString(a) && psqlRe.MatchString(b) {
		return true
	}
	if ends := string([]rune{lastMark(a), lastMark(b)}); lastMark(a) != lastMark(b) && ends != ">#" && ends != "#>" {
		return false
	}
	ua, ub := accountRe.FindString(a), accountRe.FindString(b)
	if ua != "" || ub != "" {
		return ua == ub
	}
	dir := func(r rune) bool { return r == '/' || r == '~' }
	if dir(fa) && dir(fb) || numbers.ReplaceAllString(a, "0") == numbers.ReplaceAllString(b, "0") && !unicode.IsLetter(fa) { // a time, or a count
		return true
	}
	na, nb := nameRe.FindStringSubmatch(a), nameRe.FindStringSubmatch(b)
	return na != nil && nb != nil && na[1] == nb[1]
}

// goesOn reports whether prompt asks for the next line of command, which was entered at first.
func goesOn(prompt, first, command string, unfinished func(string) bool) bool {
	switch {
	case prompt == first:
		return false
	case moreRe.MatchString(prompt):
		return true
	case psqlRe.MatchString(first):
		return psqlNextRe.MatchString(prompt)
	case sqlRe.MatchString(first):
		return false
	case strings.TrimSpace(prompt) == ">" || strings.TrimSpace(prompt) == "?": // sh and tcsh; nslookup's own prompt too, so the command says
		return unfinished(command)
	}
	return false
}

// mayGoOn reports whether a command entered at prompt may not run yet, so that the next line can be a part
// of it: an open quote or a heredoc in a shell, a statement without its semicolon, a block in Python.
func mayGoOn(command, prompt string, unfinished func(string) bool) bool {
	last := strings.TrimSpace(command)
	switch {
	case sqlRe.MatchString(prompt) || psqlRe.MatchString(prompt):
		return !strings.HasSuffix(last, ";") && !strings.HasSuffix(strings.ToLower(last), `\g`) && !strings.HasPrefix(last, `\`) &&
			!strings.HasPrefix(last, ".") && len(strings.Fields(last)) > 1
	case strings.HasPrefix(prompt, ">>>"):
		return strings.HasSuffix(last, ":") || strings.HasSuffix(last, `\`) || strings.HasSuffix(last, "(") || strings.HasSuffix(last, "[") ||
			strings.HasSuffix(last, "{") || strings.HasSuffix(last, ",") || strings.Count(last, `"""`)%2 == 1
	}
	return shellPrompt(prompt) && !asks(prompt) && unfinished(command)
}

// unfinished reports whether a shell would read another line before it runs command: an open quote, a
// heredoc without its end, a backslash or an operator at the end, a loop or a block not closed.
func unfinished(command string) bool {
	open, _ := waits(command)
	return open
}

// waits is unfinished, and for a command that waits for the end of a heredoc the line that ends it.
func waits(command string) (open bool, end string) {
	if strings.Contains(command, " left out] … ") { // what is known of it says nothing of that
		return false, ""
	}
	var quote byte
	var heredocs []string
	depth, parens := 0, 0
	first := true // the next word is where a command's name stands
	word := func(w string) {
		if first {
			switch w {
			case "if", "for", "while", "until", "case", "select", "{":
				depth++
			case "fi", "done", "esac", "}":
				depth--
			}
		}
		switch w {
		case "do", "then", "else", "elif", "{", "!", "time":
			first = true
		default:
			first = false
		}
	}
	operator := false // the last thing read joins two commands
	s := command
	start := -1
	stop := func(i int) {
		if start >= 0 {
			word(s[start:i])
			operator = false
		}
		start = -1
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			switch {
			case c == quote:
				quote = 0
			case c == '\\' && quote != '\'':
				i++
			}
			continue
		}
		switch c {
		case '\\':
			if i+1 >= len(s) {
				return true, ""
			}
			if s[i+1] == '\n' && strings.Trim(s[i+1:], "\n") == "" {
				return true, ""
			}
			if start < 0 {
				start = i
			}
			i++
		case '\'', '"', '`':
			if start < 0 {
				start = i
			}
			quote = c
		case '#':
			if start < 0 {
				for i+1 < len(s) && s[i+1] != '\n' {
					i++
				}
			}
		case ' ', '\t':
			stop(i)
		case '\n':
			stop(i)
			first = true
			for len(heredocs) > 0 { // the lines of a heredoc, to the one that ends it
				line, _, more := strings.Cut(s[i+1:], "\n")
				if strings.TrimLeft(line, "\t") == heredocs[0] {
					heredocs = heredocs[1:]
				}
				if i += len(line) + 1; !more {
					if len(heredocs) > 0 {
						return true, heredocs[0]
					}
					break
				}
			}
		case '<':
			stop(i)
			if strings.HasPrefix(s[i:], "<<<") {
				i += 2
			} else if strings.HasPrefix(s[i:], "<<") && parens < 2 { // in $((1<<2)) it shifts
				rest := strings.TrimLeft(strings.TrimPrefix(s[i+2:], "-"), " \t")
				n := strings.IndexAny(rest, " \t\n;&|<>)")
				if n < 0 {
					n = len(rest)
				}
				if w := strings.Trim(rest[:n], `'"\`); w != "" {
					heredocs = append(heredocs, w)
				}
				i = len(s) - len(rest) + n - 1
			}
		case ';', '&', '|':
			stop(i)
			first = true
			operator = c == '|' || c == '&' && i > 0 && s[i-1] == '&'
		case '(':
			stop(i)
			first = true
			parens++
		case ')':
			stop(i)
			parens = max(parens-1, 0) // a pattern of case has only this one
			first = true
		default:
			if start < 0 {
				start = i
			}
		}
	}
	if quote != 0 {
		return true, ""
	}
	if len(heredocs) > 0 {
		return true, heredocs[0]
	}
	stop(len(s))
	return operator || depth > 0 || parens > 0, ""
}

// program is the name of the program a command line runs, past sudo, env and variables.
func program(command string) string {
	for f := range strings.FieldsSeq(command) {
		f = strings.Trim(f, `'"`)
		if strings.Contains(f, "=") || strings.HasPrefix(f, "-") || f == "sudo" || f == "env" || f == "command" || f == "exec" || f == "doas" {
			continue
		}
		return path.Base(f)
	}
	return ""
}

// multiplexer reports whether a command is tmux or screen, which show ordinary shells on the alternate
// screen.
func multiplexer(command string) bool {
	switch program(command) {
	case "tmux", "screen", "byobu":
		return true
	}
	return false
}

// fullScreen reports whether a command reads keys rather than lines, for the few that do so on the
// ordinary screen: some builds of vi, more, top.
func fullScreen(command string) bool {
	if i := strings.LastIndexAny(command, "|;&"); i >= 0 {
		command = command[i+1:]
	}
	switch program(command) {
	case "vi", "vim", "view", "vimdiff", "nvim", "nano", "emacs", "less", "more", "man", "top", "htop":
		return true
	}
	return false
}

// staysHere reports whether a command changes its own shell's prompt rather than starts another shell: the
// prompt after it is the same shell's, whatever it says.
func staysHere(command string) bool {
	f := strings.Fields(command)
	if len(f) == 0 {
		return false
	}
	switch strings.ToLower(f[0]) {
	case "cd", "pushd", "popd", "z", "export", "source", ".", "set", "unset", "alias", "conda", "deactivate", "workon", "git", "hostname",
		"hostnamectl", "use", `\c`, `\connect`, "enable", "disable", "configure", "system-view":
		return true
	}
	return strings.HasPrefix(f[0], "PS1=") || strings.HasPrefix(f[0], "PROMPT=")
}

// shellRe is a shell in a command line: bash, /bin/sh -l, sh -c "exec bash || exec sh".
var shellRe = regexp.MustCompile(`(?:^|[\s/;|&"'(])(?:ba|z|da|a|k|mk|fi|tc|c)?sh(?:$|[\s;|&"')])`)

// aShell reports whether a command that a terminal was opened for is a shell, so that what is typed in it
// is typed at the machine's own prompt.
func aShell(command string) bool {
	return shellRe.MatchString(command) || strings.TrimSpace(command) == ""
}
