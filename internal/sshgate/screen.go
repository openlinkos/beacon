package sshgate

import (
	"path"
	"strings"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/store"
)

// The lines typed into an interactive shell, as far as what is typed tells. The channel sees the keys,
// not the line the shell will run: what tab completion, history, aliases, pasted multi-line text, a line
// editor's cursor moves or a program reading its own input make of them is not known. With the shell
// integration Beacon starts bash with, the command the shell reports is what is recorded, and a line
// is taken only at the prompt; without it (a shell started some other way, a Telnet device) each line
// entered is recorded as typed, inside programs too.

// lineLog follows what is typed into a terminal and takes each line as it is entered, for the record of
// a shell without the integration. What is typed passes to the machine as it is.
//
// A session shared with others (share.go) has one log for all who type: the line is the line, whoever
// typed which part of it, and its record names who entered it.
type lineLog struct {
	g    *Gate
	who  Actor
	m    store.Machine
	s    *session
	line []byte
	esc  int     // 0 none, 1 after ESC, 2 inside a CSI or SS3 sequence
	by   *typist // who is typing now: nil for the session's own user (the session's typing lock is held)
}

// takeAs is take for what by typed: the session's own user when nil, else a participant of a share.
// The session's typing lock is held.
func (l *lineLog) takeAs(by *typist, p []byte) {
	l.by = by
	defer func() { l.by = nil }()
	l.take(p)
}

// atPrompt reports whether what is typed now is a command line: always without the shell integration
// (it cannot be told), only at the prompt with it.
func (l *lineLog) atPrompt() bool {
	_, shell, _ := l.s.parts()
	return shell == nil || shell.atPrompt()
}

// take follows what was typed, and takes each line entered at the prompt.
func (l *lineLog) take(p []byte) {
	for _, c := range p {
		switch {
		case l.esc == 1:
			l.esc = 0
			if c == '[' || c == 'O' {
				l.esc = 2
			}
		case l.esc == 2:
			if c >= 0x40 && c <= 0x7e {
				l.esc = 0
			}
		case c == 0x1b:
			l.esc = 1
		case c == '\r' || c == '\n':
			typed := strings.TrimSpace(string(l.line))
			l.line = l.line[:0]
			if typed != "" && l.atPrompt() {
				l.entered(typed)
			}
		case c == 0x7f || c == 0x08:
			if len(l.line) > 0 {
				_, n := utf8.DecodeLastRune(l.line)
				l.line = l.line[:len(l.line)-n]
			}
		case c == 0x15 || c == 0x03 || c == 0x04:
			l.line = l.line[:0]
		case c == 0x17: // the word before the cursor
			s := strings.TrimRight(string(l.line), " ")
			l.line = []byte(s[:strings.LastIndexByte(s, ' ')+1])
		case c < 0x20:
		default:
			if len(l.line) < 8192 {
				l.line = append(l.line, c)
			}
		}
	}
}

// entered takes a line entered at the prompt. Without the shell integration the line is what is
// recorded, as whoever entered it; and the shell's log takes it, for a Telnet device's transcript, whose
// commands are its lines (shellLog.enteredLine).
func (l *lineLog) entered(typed string) {
	who, rec := l.who, l.s.record()
	var by *Actor
	if l.by != nil { // entered through a share: theirs, on the record
		who, by = l.by.who, &l.by.who
		rec.Agent, rec.Principal, rec.Run, rec.Reason = who.Name, who.Key, who.Run, who.Reason
	}
	_, shell, _ := l.s.parts()
	if shell == nil || !shell.integrated() {
		l.g.recordCommand(who, rec, "shell", typed, l.s.offset(), nil, 0)
	}
	if shell != nil {
		shell.enteredLine(typed, by)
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
