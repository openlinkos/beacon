package sshgate

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Account discovery, as JumpServer's: the users that exist on a machine, read through the channel as a
// command any person could type, in a session recorded like any other, its command record of the kind
// beacon since Beacon, not the person, gave the command (store.KindBeacon), so that a person can choose
// which become the machine's accounts. Beacon reads; it changes nothing on the machine, and an account
// added needs no secret: Beacon signs in with its certificates and the machine's own sshd decides.

// usersCommand lists a machine's users: from its name service (getent), from macOS's directory
// (dscacheutil, where /etc/passwd holds only the system's own), or from /etc/passwd. Before them it says
// the first UID Linux gives to people, from /etc/login.defs where there is one (UID_MIN 1000).
const usersCommand = `awk '$1 == "UID_MIN" { print "UID_MIN " $2 }' /etc/login.defs 2>/dev/null; ` +
	"getent passwd || dscacheutil -q user || cat /etc/passwd"

// firstPersonUID is the first UID given to people on Linux when /etc/login.defs does not say.
const firstPersonUID = 1000

// MachineUser is one of a machine's own users: its name, UID, home and shell; whether it looks like one
// of the system's rather than a person's or a service's that signs in (System: a UID under the first
// one given to people, root aside, or a shell that signs nobody in, such as nologin); and whether it is
// one of the machine's accounts in Beacon already (Account).
type MachineUser struct {
	Name    string `json:"name"`
	UID     int64  `json:"uid"`
	Home    string `json:"home,omitempty"`
	Shell   string `json:"shell,omitempty"`
	System  bool   `json:"system,omitempty"`
	Account bool   `json:"account,omitempty"`
}

// MachineUsers are the users on a machine, as the session that read them (Session, signed in as
// Account) found them, in the order the machine listed them.
type MachineUsers struct {
	Machine string        `json:"machine"`
	Account string        `json:"account"`
	Session string        `json:"session"`
	Users   []MachineUser `json:"users"`
}

// MachineUsers reads the users on a machine as who, through a session of its own as the default
// account who may use (usersCommand), and says which are its accounts already. A Telnet device has none
// to read.
func (g *Gate) MachineUsers(ctx context.Context, who Actor, machine string) (MachineUsers, error) {
	if g == nil {
		return MachineUsers{}, ErrDisabled
	}
	if m, ok := g.d.Store.Machine(machine); ok && m.Telnet() {
		return MachineUsers{}, fmt.Errorf("%w: %s is a Telnet device: Beacon reads no users there", ErrTelnet, m.Name)
	}
	t, _, err := g.runCommand(ctx, who, machine, RunInput{Command: usersCommand, Timeout: 30}, run{beacon: true})
	if err != nil {
		return MachineUsers{}, err
	}
	out := MachineUsers{Machine: t.Machine, Account: t.Account, Session: t.ID, Users: parseUsers(t.Stdout)}
	if len(out.Users) == 0 {
		return MachineUsers{}, fmt.Errorf("%w: %s listed no users (getent, dscacheutil and /etc/passwd); session %s has what it said",
			ErrNoFile, t.Machine, t.ID)
	}
	if m, ok := g.d.Store.Machine(machine); ok {
		for i := range out.Users {
			out.Users[i].Account = m.HasAccount(out.Users[i].Name)
		}
	}
	return out, nil
}

// parseUsers reads users from passwd lines (name:x:uid:gid:gecos:home:shell) or from macOS's
// dscacheutil, records of "key: value" lines apart by blank lines; the first of each name counts. The
// UID_MIN lines usersCommand prints first say where people's UIDs begin, the last one counting.
func parseUsers(text string) []MachineUser {
	firstPerson := int64(firstPersonUID)
	for {
		line, rest, _ := strings.Cut(text, "\n")
		v, ok := strings.CutPrefix(line, "UID_MIN ")
		if !ok {
			break
		}
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n > 0 && n < 1<<31 {
			firstPerson = n
		}
		text = rest
	}
	var out []MachineUser
	add := func(u MachineUser, firstPerson int64) {
		if u.Name == "" || slices.ContainsFunc(out, func(x MachineUser) bool { return x.Name == u.Name }) {
			return
		}
		shell := path.Base(u.Shell)
		u.System = u.Name != "root" && (u.UID < firstPerson || u.UID == 65534 || strings.HasPrefix(u.Name, "_")) ||
			shell == "nologin" || shell == "false"
		out = append(out, u)
	}
	if strings.HasPrefix(text, "name: ") || strings.Contains(text, "\nname: ") { // macOS: people from 501
		var u MachineUser
		for line := range strings.Lines(text + "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), ": ")
			switch {
			case !ok && strings.TrimSpace(line) == "":
				add(u, 500)
				u = MachineUser{}
			case k == "name":
				u.Name = v
			case k == "uid":
				u.UID, _ = strconv.ParseInt(v, 10, 64)
			case k == "dir":
				u.Home = v
			case k == "shell":
				u.Shell = v
			}
		}
		return out
	}
	for line := range strings.Lines(text) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), ":")
		if len(f) < 7 || strings.HasPrefix(f[0], "#") || strings.HasPrefix(f[0], "+") || strings.HasPrefix(f[0], "-") {
			continue
		}
		uid, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil {
			continue
		}
		add(MachineUser{Name: f[0], UID: uid, Home: f[5], Shell: f[6]}, firstPerson)
	}
	return out
}
