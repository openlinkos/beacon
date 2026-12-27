package sshgate

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// A machine's users are read from passwd lines, as getent and /etc/passwd give them, or from macOS's
// directory; system users are those under the first UID given to people (root aside), nobody, and those
// whose shell signs nobody in. A name listed twice counts once, and comments and NIS lines are not users.
func TestParseUsers(t *testing.T) {
	t.Parallel()
	linux := `root:x:0:0:root:/root:/bin/bash
daemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin
sshd:x:110:65534::/run/sshd:/usr/sbin/nologin
# a comment
deploy:x:1000:1000:Deploy,,,:/home/deploy:/bin/bash
backup-bot:x:999:999::/var/lib/backup:/bin/sh
nobody:x:65534:65534:nobody:/nonexistent:/usr/sbin/nologin
locked:x:1001:1001::/home/locked:/bin/false
+@netgroup::::::
deploy:x:1000:1000:Deploy:/home/deploy:/bin/bash
alice:x:1002:1002:Alice:/home/alice:/bin/zsh
`
	macos := `name: _www
password: *
uid: 70
gid: 70
dir: /Library/WebServer
shell: /usr/bin/false
gecos: World Wide Web Server

name: nobody
password: *
uid: -2
gid: -2
dir: /var/empty
shell: /usr/bin/false
gecos:

name: alice
password: ********
uid: 501
gid: 20
dir: /Users/alice
shell: /bin/zsh
gecos: Alice

name: root
password: *
uid: 0
gid: 0
dir: /var/root
shell: /bin/sh
gecos: System Administrator

name: root
password: *
uid: 0
gid: 0
dir: /var/root
shell: /bin/sh
`
	words := func(us []MachineUser) string {
		var out []string
		for _, u := range us {
			w := u.Name
			if u.System {
				w += "(system)"
			}
			out = append(out, w)
		}
		return strings.Join(out, " ")
	}
	if got, want := words(parseUsers(linux)), "root daemon(system) sshd(system) deploy backup-bot(system) nobody(system) locked(system) alice"; got != want {
		t.Errorf("passwd:\n got %s\nwant %s", got, want)
	}
	if u := parseUsers(linux)[3]; u.UID != 1000 || u.Home != "/home/deploy" || u.Shell != "/bin/bash" {
		t.Errorf("a user in parts: %+v", u)
	}
	if got, want := words(parseUsers(macos)), "_www(system) nobody(system) alice root"; got != want {
		t.Errorf("macOS:\n got %s\nwant %s", got, want)
	}
	if u := parseUsers(macos)[2]; u.UID != 501 || u.Home != "/Users/alice" || u.Shell != "/bin/zsh" {
		t.Errorf("a macOS user in parts: %+v", u)
	}
	if us := parseUsers("bash: getent: command not found\n"); len(us) != 0 {
		t.Errorf("no users in an error: %+v", us)
	}

	// /etc/login.defs says where people's UIDs begin, as usersCommand reads it before the users; a
	// value that is no UID leaves the default of 1000
	if !strings.Contains(usersCommand, "/etc/login.defs") || !strings.HasSuffix(usersCommand, "; getent passwd || dscacheutil -q user || cat /etc/passwd") {
		t.Errorf("the command: %s", usersCommand)
	}
	if got, want := words(parseUsers("UID_MIN 500\n"+linux)), "root daemon(system) sshd(system) deploy backup-bot nobody(system) locked(system) alice"; got != want {
		t.Errorf("UID_MIN 500:\n got %s\nwant %s", got, want)
	}
	if got, want := words(parseUsers("UID_MIN 1001\n"+linux)), "root daemon(system) sshd(system) deploy(system) backup-bot(system) nobody(system) locked(system) alice"; got != want {
		t.Errorf("UID_MIN 1001:\n got %s\nwant %s", got, want)
	}
	for _, bad := range []string{"UID_MIN \n", "UID_MIN x\n", "UID_MIN 0\n", "UID_MIN -5\n", "UID_MIN 99999999999\n"} {
		if got, want := words(parseUsers(bad+linux)), "root daemon(system) sshd(system) deploy backup-bot(system) nobody(system) locked(system) alice"; got != want {
			t.Errorf("%q:\n got %s\nwant %s", bad, got, want)
		}
	}
	if got := words(parseUsers("UID_MIN 500\nUID_MIN 1001\n" + linux)); !strings.Contains(got, "deploy(system)") {
		t.Errorf("the last UID_MIN counts: %s", got)
	}
}

// Reading a machine's users is a command run through the channel like any other: a session on record,
// with its command record, of the kind beacon, signed in as the default account the caller may use. Its answer says which
// users are the machine's accounts already. A Telnet device has none to read, and a caller without
// access to the machine reads nothing.
func TestMachineUsers(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	m, _ := e.st.Machine("box")
	m.Accounts = []store.MachineAccount{{Name: "beacon"}, {Name: "root"}}
	if err := e.st.PutMachine(m); err != nil {
		t.Fatal(err)
	}
	who := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	out, err := e.g.MachineUsers(ctx, who, "box")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(out.Users, func(u MachineUser) bool { return u.Name == "root" })
	if out.Machine != "box" || out.Account != "beacon" || out.Session == "" || i < 0 || out.Users[i].UID != 0 || out.Users[i].System || !out.Users[i].Account {
		t.Fatalf("the machine's users: %+v", out)
	}
	if slices.ContainsFunc(out.Users, func(u MachineUser) bool { return u.Account && u.Name != "root" }) {
		t.Errorf("only root is an account already: %+v", out.Users)
	}
	r, ok := e.st.Session(out.Session)
	if !ok || r.Kind != "exec" || r.Command != usersCommand || r.Agent != "claude-code" {
		t.Errorf("the session on record: %+v", r)
	}
	waitFor(t, "its command record", func() bool {
		recs, _, _ := e.st.CommandRecords(store.RecordFilter{Machine: "box"})
		return len(recs) == 1 && recs[0].Command == usersCommand && recs[0].Session == out.Session && recs[0].Kind == store.KindBeacon
	})

	if _, err := e.g.MachineUsers(ctx, Actor{Name: "nobody", Via: "api", Key: "token:nobody"}, "box"); err == nil {
		t.Error("a caller Beacon does not know read the users")
	}
	if err := e.st.PutMachine(store.Machine{Name: "switch", Address: "127.0.0.1:23", User: "admin", Protocol: store.ProtocolTelnet}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.MachineUsers(ctx, who, "switch"); !errors.Is(err, ErrTelnet) {
		t.Errorf("a Telnet device: %v", err)
	}
}
