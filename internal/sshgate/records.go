package sshgate

import (
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// signedIn writes an attempt to sign in to the SSH channel to the sign-in log, accepted or refused.
func (g *Gate) signedIn(e store.SignIn) {
	e.Kind = store.SignInSSH
	if err := g.d.Store.RecordSignIn(e); err != nil {
		g.d.Log.Warn("SSH sign-in not recorded", "err", err)
	}
}

// keyMethod is how a key signs in, as the sign-in log names it.
func keyMethod(k ssh.PublicKey) string {
	if _, ok := k.(*ssh.Certificate); ok {
		return "certificate"
	}
	return "public_key"
}

// sshSignIn is a sign-in by a known key: to target (the SSH user given: ACCOUNT@MACHINE, a machine, or
// the menu), accepted, or refused when the machine was not theirs to reach then.
func sshSignIn(sc *ssh.ServerConn, address, target string, refused error) store.SignIn {
	x := sc.Permissions.Extensions
	e := store.SignIn{Username: x["user"], Agent: x["agent"], Method: x["method"], Result: store.SignInSuccess, Address: address, Detail: target}
	if refused != nil {
		e.Result, e.Detail = store.SignInRefused, target+": "+refusalReason(refused)
	}
	return e
}

// The records of commands and file transfers written.

// actorParts splits who acted into the person and the agent: "alice / claude" is alice's agent claude.
func actorParts(name, key string) (person, agent string) {
	if p, a, ok := strings.Cut(name, " / "); ok {
		return p, a
	}
	if strings.HasPrefix(key, "user:") {
		return name, ""
	}
	return "", ""
}

// recordCommand writes a command record for a session's command; offset is where it starts in the
// recording, in seconds.
func (g *Gate) recordCommand(who Actor, rec store.SessionRecord, kind, command string, offset float64, exit *int, ms int64) {
	g.writeCommand(who, rec, store.CommandRecord{Kind: kind, Command: command, Offset: offset, Exit: exit, Ms: ms})
}

// recordNotRun writes the command record of a session that ended before its command ran, with why, so
// that every session of one command has its command on record.
func (g *Gate) recordNotRun(who Actor, rec store.SessionRecord, kind string, why error) {
	g.writeCommand(who, rec, store.CommandRecord{Kind: kind, Command: rec.Command, Error: "not run: " + short(why.Error(), 300)})
}

// errNotTaken is why a command or a copy did not run on a machine that refused the request, or closed
// the session before it.
var errNotTaken = errors.New("the machine did not accept it")

// writeCommand writes a session's command record, filled in as commandRecord says.
func (g *Gate) writeCommand(who Actor, rec store.SessionRecord, c store.CommandRecord) {
	if err := g.d.Store.RecordCommand(commandRecord(who, rec, c)); err != nil {
		g.d.Log.Error("command record was not written", "session", rec.ID, "err", err)
	}
}

// commandRecord fills in who and where of a session's command from the session's record, and when it
// started, unless c says, from where it starts in the recording. The command keeps its own new lines and
// spaces (commandText).
func commandRecord(who Actor, rec store.SessionRecord, c store.CommandRecord) store.CommandRecord {
	person, agent := actorParts(rec.Agent, rec.Principal)
	if rec.Agent == "" {
		person, agent = actorParts(who.Name, who.Key)
	}
	actor := rec.Agent
	if actor == "" {
		actor = who.Name
	}
	c.Session, c.Actor, c.Person, c.Agent, c.Principal, c.Via = rec.ID, actor, person, agent, rec.Principal, rec.Via
	c.Machine, c.Account, c.Command, c.Run, c.Reason = rec.Machine, rec.Account, commandText(c.Command), rec.Run, rec.Reason
	if c.Time.IsZero() {
		c.Time = rec.Started.Add(time.Duration(c.Offset * float64(time.Second)))
	}
	return c
}

// replays reports whether session r keeps a recording that can be played, as its record says: it has
// ended, and what passed was recorded and sealed.
func replays(r store.SessionRecord) bool {
	if r.Recording == "" || r.Ended.IsZero() {
		return false
	}
	return r.RecordingState == "" || r.RecordingState == store.EvidenceComplete || r.RecordingState == store.EvidenceTruncated
}

// noSession is the note on a command whose session is gone.
const noSession = "its session was deleted, and its output and recording with it; the command's record stands"

// outputGone answers for the output of c when its session is no longer there: none, and why. It reports
// false when the session is there, or p may not see the record.
func (g *Gate) outputGone(p store.Principal, c store.CommandRecord) (CommandOutput, bool) {
	if _, there := g.d.Store.Session(c.Session); there {
		return CommandOutput{}, false
	}
	if scope, ok := g.d.Store.RecordScope(p); !ok || !scope.Holds(c.Machine, c.Time) {
		return CommandOutput{}, false
	}
	return CommandOutput{Seq: c.Seq, Session: c.Session, Machine: c.Machine, Kind: c.Kind, Command: c.Command, Exit: c.Exit, Run: c.Run,
		Reason: c.Reason, Stream: StreamOutput, Source: SourceNone, At: c.Offset, Note: noSession, SessionState: store.SessionGone}, true
}

// recordTransfer writes a file transfer of a file tool: op is upload or download, err why it failed.
func (g *Gate) recordTransfer(who Actor, rec store.SessionRecord, op, path string, size int64, err error) {
	g.writeTransfer(rec, store.TransferRecord{Operation: op, Path: path, Size: size, Protocol: "tool"}, err)
}

// writeTransfer writes a file transfer of a session, filling in who and where from its record.
func (g *Gate) writeTransfer(rec store.SessionRecord, t store.TransferRecord, err error) {
	t.Session, t.Actor, t.Principal, t.Via, t.Machine, t.Account = rec.ID, rec.Agent, rec.Principal, rec.Via, rec.Machine, rec.Account
	t.Run, t.Reason = rec.Run, rec.Reason
	t.Person, t.Agent = actorParts(rec.Agent, rec.Principal)
	if t.Result == "" {
		t.Result = store.TransferOK
		if err != nil {
			t.Result, t.Error = store.TransferFailed, short(err.Error(), 300)
		}
	}
	if werr := g.d.Store.RecordTransfer(t); werr != nil {
		g.d.Log.Error("file transfer record was not written", "session", rec.ID, "err", werr)
	}
}
