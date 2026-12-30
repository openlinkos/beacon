package sshgate

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// The chat hears what agents did on machines in batches, one message per agent and machine: after
// echoQuiet without anything new, or echoMax after the first line, whichever comes first.
const (
	echoQuiet = 20 * time.Second
	echoMax   = time.Minute
	echoLines = 10
)

type batch struct {
	agent, machine string
	lines          []string
	more           int
	first, last    time.Time
}

type echoer struct {
	g       *Gate
	mu      sync.Mutex
	pending map[string]*batch
}

func (e *echoer) line(r store.SessionRecord) string {
	lang := e.g.lang()
	cmd := short(r.Command, 120)
	switch r.Kind {
	case "exec":
		if r.Exit != nil {
			return i18n.T(lang, "ran `%s` (exit %d)", cmd, *r.Exit)
		}
		return i18n.T(lang, "ran `%s`", cmd)
	case "shell":
		d := r.Ended.Sub(r.Started)
		took := i18n.T(lang, "under a minute")
		if d >= time.Minute {
			took = i18n.T(lang, "%d min", int(d.Minutes()))
		}
		if r.Protocol == store.ProtocolTelnet {
			return i18n.T(lang, "used Telnet for %s, %d lines entered", took, r.Commands)
		}
		return i18n.T(lang, "used a shell for %s, %d commands", took, r.Commands)
	case "sftp":
		return i18n.T(lang, "transferred files")
	case "subsystem":
		return i18n.T(lang, "opened SSH subsystem `%s`", cmd)
	case KindDatabase:
		n := 0
		if r.Database != nil {
			n = r.Database.Statements
		}
		db, _ := store.TargetDatabase(r.Machine)
		commands := r.Database != nil && (r.Database.Kind == store.DatabaseMongoDB || r.Database.Kind == store.DatabaseRedis) // not SQL
		switch {
		case r.Database != nil && r.Database.Unrecorded != "" && commands:
			return i18n.T(lang, "used database %s as %s: %d commands recorded, and no more because %s", db, r.Account, n, unrecordedText(lang, r.Database.Unrecorded))
		case r.Database != nil && r.Database.Unrecorded != "":
			return i18n.T(lang, "used database %s as %s: %d SQL statements recorded, and no more because %s", db, r.Account, n, unrecordedText(lang, r.Database.Unrecorded))
		case commands:
			return i18n.T(lang, "used database %s as %s: %d commands", db, r.Account, n)
		}
		return i18n.T(lang, "used database %s as %s: %d SQL statements", db, r.Account, n)
	case "forward":
		if d := r.Database; d != nil {
			if d.Unrecorded == store.UnrecordedWriteFailed {
				return i18n.T(lang, "forwarded a port to %s, a database: %d SQL statements recorded, and others could not be saved", cmd, d.Statements)
			}
			if d.Unrecorded != "" {
				return i18n.T(lang, "forwarded a port to %s, a database: %d SQL statements recorded, and no more because %s", cmd, d.Statements, unrecordedText(lang, d.Unrecorded))
			}
			return i18n.T(lang, "forwarded a port to %s, a database: %d SQL statements recorded", cmd, d.Statements)
		}
		return i18n.T(lang, "forwarded a port to %s", cmd)
	case "file":
		verb, path, _ := strings.Cut(r.Command, " ")
		switch verb {
		case "write":
			return i18n.T(lang, "wrote %s", short(path, 120))
		case "edit":
			return i18n.T(lang, "edited %s", short(path, 120))
		}
		return "" // reading a file is recorded, not echoed
	case KindKubeExec:
		if r.Exit != nil {
			return i18n.T(lang, "ran `%s` in pod %s (exit %d)", cmd, r.Account, *r.Exit)
		}
		return i18n.T(lang, "ran `%s` in pod %s", cmd, r.Account)
	case KindKubeAttach:
		return i18n.T(lang, "attached to pod %s", r.Account)
	case KindKubePortForward:
		if ports, ok := strings.CutPrefix(r.Command, "port-forward "); ok {
			return i18n.T(lang, "forwarded port %s of pod %s", ports, r.Account)
		}
		return i18n.T(lang, "forwarded a port of pod %s", r.Account)
	}
	return i18n.T(lang, "opened %s", r.Kind)
}

// unrecordedText says in words why Beacon stopped reading a forward's database protocol.
func unrecordedText(lang i18n.Lang, why string) string {
	switch why {
	case store.UnrecordedEncrypted:
		return i18n.T(lang, "the connection is encrypted (TLS)")
	case store.UnrecordedCompressed:
		return i18n.T(lang, "the connection is compressed")
	case store.UnrecordedTooLarge:
		return i18n.T(lang, "a message was over 1 MiB")
	case store.UnrecordedDropped:
		return i18n.T(lang, "recording fell behind the connection")
	}
	return i18n.T(lang, "the bytes were not the protocol expected")
}

// add queues the line for a finished session, with the link to its replay when there is one.
func (e *echoer) add(r store.SessionRecord) {
	line := e.line(r)
	if line == "" || e.g.bot() == nil {
		return
	}
	if u := e.g.sessionSignIn(r.ID); u != "" {
		if r.RecordingState == store.EvidenceComplete || r.RecordingState == store.EvidenceTruncated ||
			(r.RecordingState == "" && r.Recording != "") {
			line += " " + i18n.T(e.g.lang(), "Replay: %s", u)
		} else {
			line += " " + i18n.T(e.g.lang(), "Session") + " " + u
		}
	}
	e.queue(r.Agent, r.Machine, line)
}

func (e *echoer) queue(actor, machine, line string) {
	if e.g.bot() == nil {
		return
	}
	now := e.g.now()
	key := actor + "\x00" + machine
	e.mu.Lock()
	defer e.mu.Unlock()
	b := e.pending[key]
	if b == nil {
		b = &batch{agent: actor, machine: machine, first: now}
		e.pending[key] = b
	}
	if len(b.lines) < echoLines {
		b.lines = append(b.lines, line)
	} else {
		b.more++
	}
	b.last = now
}

// flush sends the batches that are due, or all of them.
func (e *echoer) flush(ctx context.Context, all bool) {
	now := e.g.now()
	var due []*batch
	e.mu.Lock()
	for k, b := range e.pending {
		if all || now.Sub(b.last) >= echoQuiet || now.Sub(b.first) >= echoMax {
			due = append(due, b)
			delete(e.pending, k)
		}
	}
	e.mu.Unlock()
	sort.Slice(due, func(i, j int) bool { return due[i].first.Before(due[j].first) })
	lang := e.g.lang()
	for _, b := range due {
		var sb strings.Builder
		sb.WriteString(i18n.T(lang, "%s on %s:", e.g.d.Store.Called(b.agent), b.machine))
		for _, l := range b.lines {
			sb.WriteString("\n- " + l)
		}
		if b.more > 0 {
			sb.WriteString("\n- " + i18n.T(lang, "and %d more", b.more))
		}
		e.g.send(ctx, sb.String()) // as it is: a command in it is quoted
	}
}
