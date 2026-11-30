package sshgate

import (
	"context"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Command rules on an interactive shell's lines, as far as what is typed tells. The channel sees the
// keys, not the line the shell will run: what tab completion, history, aliases, pasted multi-line
// text, a line editor's cursor moves or a program reading its own input make of them is not known. A
// line typed after any of those is checked as typed, which can miss. With the shell integration Beacon
// starts bash with, a line is checked only at the prompt, and the command the shell reports is what is
// recorded and what an alert rule sees; without it every line is checked, inside programs too.

// lineScreen follows what is typed into a terminal and checks each line against the command rules when
// it is entered: a blocked line is not entered (Enter is withheld and the line erased with Ctrl-E
// Ctrl-U), and the terminal says why.
type lineScreen struct {
	g    *Gate
	who  Actor
	m    store.Machine
	s    *session
	line []byte
	esc  int // 0 none, 1 after ESC, 2 inside a CSI or SS3 sequence
}

// atPrompt reports whether what is typed now is a command line: always without the shell integration
// (it cannot be told), only at the prompt with it.
func (l *lineScreen) atPrompt() bool {
	_, shell, _ := l.s.parts()
	return shell == nil || shell.atPrompt()
}

// screen takes what was typed and returns what may pass to the machine.
func (l *lineScreen) screen(p []byte) []byte {
	out := make([]byte, 0, len(p)+2)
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
			if typed != "" && l.atPrompt() && l.blocked(typed) {
				out = append(out, 0x05, 0x15) // end of line, then erase it: the shell runs nothing
				continue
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
		out = append(out, c)
	}
	return out
}

// blocked applies the command rules to a typed line. A block rule withholds it; without the shell
// integration the line is also what is recorded, with an alert rule's risk.
func (l *lineScreen) blocked(typed string) bool {
	r, ok := l.g.d.Store.CommandVerdict(l.who.Key, l.m, typed)
	_, shell, _ := l.s.parts()
	integrated := shell != nil && shell.integrated()
	if ok && r.Action == store.CommandBlock {
		_, _ = l.g.commandVerdictAsync(l.who, l.m, "shell", typed, r, l.s.record().ID, l.s.offset())
		if n := l.s.notify; n != nil {
			n(fmt.Sprintf("beacon: %v", blockedError(r)))
		}
		return true
	}
	if !integrated {
		v := verdict{}
		if ok {
			v, _ = l.g.commandVerdictAsync(l.who, l.m, "shell", typed, r, "", 0)
		}
		l.s.flag(v.risk)
		l.g.recordCommand(l.who, l.s.record(), "shell", typed, l.s.offset(), nil, 0, v)
	}
	return false
}

// commandVerdictAsync is commandVerdict for a rule already found, telling the chat without waiting:
// it runs inside a terminal's input. A block is recorded against session at offset.
func (g *Gate) commandVerdictAsync(who Actor, m store.Machine, kind, command string, r store.CommandRule, session string, offset float64) (verdict, error) {
	switch r.Action {
	case store.CommandBlock:
		v := verdict{risk: store.RiskBlocked, rule: r.Name}
		rec := store.SessionRecord{ID: session, Machine: m.Name, Account: m.User, Via: who.Via, Agent: who.Name, Principal: who.Key}
		g.recordCommand(who, rec, kind, command, offset, nil, 0, v)
		_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "command_blocked", Target: m.Name,
			Detail: fmt.Sprintf("rule %q: %s", r.Name, short(command, 200))})
		go g.post(context.Background(), i18n.T(g.lang(), "Command rule %s refused %s's command on %s: %s", r.Name, who.Name, m.Name, short(command, 200)))
		return v, blockedError(r)
	case store.CommandAlert:
		go g.post(context.Background(), i18n.T(g.lang(), "High-risk command (rule %s) by %s on %s: %s", r.Name, who.Name, m.Name, short(command, 200)))
		return verdict{risk: store.RiskHigh, rule: r.Name}, nil
	}
	return verdict{rule: r.Name}, nil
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
				op = store.ActionUpload
			} else if strings.Contains(a, "f") {
				op = store.ActionDownload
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
		op := store.ActionUpload
		for _, a := range f[2:] {
			if a == "--sender" {
				op = store.ActionDownload
			}
		}
		return transferCommand{op: op, path: f[len(f)-1], protocol: "rsync"}
	}
	return transferCommand{}
}
