package sshgate

import (
	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// An ssh client names the agent run its work is for, and why, in its environment: ssh -o
// SetEnv=BEACON_RUN=ALERT/DELIVERY -o SetEnv="BEACON_REASON=restart the stuck worker" (or SendEnv with
// the variables set). Each session channel sends them before its shell, command or subsystem starts; the
// session's record, its command records and file transfers, and its audit entry keep them as given. A
// forwarded port takes those the connection's sessions gave last. Every other variable stays on the
// client: the machine keeps its own environment.

// runEnv reads an env request: the run or the reason, as Beacon keeps them. ok is false for any other
// variable; bad is a run that is not one (store.ValidRun), which is not kept.
func runEnv(payload []byte) (name, value string, ok, bad bool) {
	var p struct{ Name, Value string }
	if ssh.Unmarshal(payload, &p) != nil {
		return "", "", false, false
	}
	switch p.Name {
	case store.RunEnv:
		if !store.ValidRun(p.Value) {
			return p.Name, "", true, true
		}
		return p.Name, p.Value, true, false
	case store.ReasonEnv:
		return p.Name, store.CleanReason(p.Value), true, false
	}
	return "", "", false, false
}

// badRun says why a run was not kept.
const badRun = "beacon: BEACON_RUN is ALERT/DELIVERY, or one id of letters, digits, dashes, underscores and dots; it was not recorded\n"

// setRun keeps the run or the reason a session channel gave, for the forwards the connection opens next.
func (c *conn) setRun(name, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if name == store.RunEnv {
		c.run = value
	} else {
		c.reason = value
	}
}

// lastRun is the run and the reason the connection's sessions gave last.
func (c *conn) lastRun() (string, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.run, c.reason
}

// withRun is who acting for the run or with the reason an env request gave.
func withRun(who Actor, name, value string) Actor {
	if name == store.RunEnv {
		who.Run = value
	} else {
		who.Reason = value
	}
	return who
}
