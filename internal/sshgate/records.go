package sshgate

import (
	"context"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/i18n"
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

// Command rules applied, and the records of commands and file transfers written.

// verdict is what the command rules said of a command: its risk, and the rule that said so.
type verdict struct {
	risk string
	rule string
}

// commandVerdict applies the command rules to a command who is about to run on m (its User the
// account). A block rule refuses it: ErrBlocked with the rule's message, a command record marked blocked,
// the audit log and the chat. An alert rule lets it run, marked high risk, and the chat hears of it. An
// allow rule, or none, lets it run.
func (g *Gate) commandVerdict(ctx context.Context, who Actor, m store.Machine, kind, command string) (verdict, error) {
	if who.Key == "" {
		return verdict{}, nil
	}
	r, ok := g.d.Store.CommandVerdict(who.Key, m, command)
	if !ok {
		return verdict{}, nil
	}
	switch r.Action {
	case store.CommandBlock:
		v := verdict{risk: store.RiskBlocked, rule: r.Name}
		g.recordCommand(who, store.SessionRecord{Machine: m.Name, Account: m.User, Via: who.Via, Agent: who.Name, Principal: who.Key,
			Started: g.now().UTC()}, kind, command, 0, nil, 0, v)
		_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "command_blocked", Target: m.Name,
			Detail: fmt.Sprintf("rule %q: %s", r.Name, short(command, 200))})
		g.post(ctx, i18n.T(g.lang(), "Command rule %s refused %s's command on %s: %s", r.Name, who.Name, m.Name, short(command, 200)))
		return v, blockedError(r)
	case store.CommandAlert:
		g.post(ctx, i18n.T(g.lang(), "High-risk command (rule %s) by %s on %s: %s", r.Name, who.Name, m.Name, short(command, 200)))
		return verdict{risk: store.RiskHigh, rule: r.Name}, nil
	}
	return verdict{rule: r.Name}, nil
}

// blockedError says why a command rule refused a command, in the rule's words when it has some.
func blockedError(r store.CommandRule) error {
	msg := r.Message
	if msg == "" {
		msg = "this command is not allowed here"
	}
	return fmt.Errorf("%w: %s (rule %q)", ErrBlocked, msg, r.Name)
}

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
func (g *Gate) recordCommand(who Actor, rec store.SessionRecord, kind, command string, offset float64, exit *int, ms int64, v verdict) {
	person, agent := actorParts(rec.Agent, rec.Principal)
	if rec.Agent == "" {
		person, agent = actorParts(who.Name, who.Key)
	}
	actor := rec.Agent
	if actor == "" {
		actor = who.Name
	}
	err := g.d.Store.RecordCommand(store.CommandRecord{Session: rec.ID, Offset: offset, Actor: actor, Person: person, Agent: agent,
		Principal: rec.Principal, Via: rec.Via, Kind: kind, Machine: rec.Machine, Account: rec.Account, Command: short(command, 4000),
		Exit: exit, Ms: ms, Risk: v.risk, Rule: v.rule})
	if err != nil {
		g.d.Log.Error("command record was not written", "session", rec.ID, "err", err)
	}
}

// recordTransfer writes a file transfer of a file tool: op is upload or download, err why it failed.
func (g *Gate) recordTransfer(who Actor, rec store.SessionRecord, op, path string, size int64, err error) {
	g.writeTransfer(rec, store.TransferRecord{Operation: op, Path: path, Size: size, Protocol: "tool"}, err)
}

// writeTransfer writes a file transfer of a session, filling in who and where from its record.
func (g *Gate) writeTransfer(rec store.SessionRecord, t store.TransferRecord, err error) {
	t.Session, t.Actor, t.Principal, t.Via, t.Machine, t.Account = rec.ID, rec.Agent, rec.Principal, rec.Via, rec.Machine, rec.Account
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
