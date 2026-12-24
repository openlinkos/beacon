package sshgate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestSetupMachine: a person who may change a machine sets it up with a login given once. As root the
// setup runs at once; as another account it goes through sudo, with the sudo password when sudo asks for
// one. A wrong login, a wrong sudo password or a machine that does not show its pinned host key sets
// nothing up; an agent may not; and no password reaches the audit, the chat or the answer. (The machine
// here runs a harmless script in place of the setup lines, and a stand-in for sudo.)
func TestSetupMachine(t *testing.T) {
	needShell(t)
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := setup(t)
	e.g.testSetupScript = func(m store.Machine) string { return "echo setting up " + m.Name + "\necho done\n" }
	code, _, _ := e.st.CreateSetupLink()
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	alice := Actor{Name: "alice", Via: "api", Key: "user:alice"}

	tg := newTargetWith(t, e.g.d.CA.PublicKey(), func(cfg *ssh.ServerConfig) {
		cfg.PasswordCallback = func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if (c.User() == "root" || c.User() == "admin") && string(pw) == "hunter2" {
				return nil, nil
			}
			return nil, errors.New("no")
		}
	}, testutil.Signer(t))
	pinned := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(tg.hostKey.PublicKey())))
	if err := e.st.PutMachine(store.Machine{Name: "fresh", Address: tg.addr, User: "beacon", HostKey: pinned}); err != nil {
		t.Fatal(err)
	}
	fake := t.TempDir()
	sudo := "#!/bin/sh\nn= s=\nwhile [ $# -gt 0 ]; do case \"$1\" in -n) n=1; shift;; -S) s=1; shift;; -p) shift 2;; *) break;; esac; done\n" +
		"if [ -n \"$n\" ]; then echo 'sudo: a password is required' >&2; exit 1; fi\n" +
		"if [ -n \"$s\" ]; then IFS= read -r pw; [ \"$pw\" = sudo-pw ] || { echo 'Sorry, try again.' >&2; exit 1; }; fi\nexec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(fake, "sudo"), []byte(sudo), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()

	res, err := e.g.SetupMachine(ctx, alice, "fresh", SetupInput{Username: "root", Password: "hunter2"})
	if err != nil || !strings.Contains(res.Output, "setting up fresh") || !strings.Contains(res.Output, "done") {
		t.Fatalf("as root: %+v %v", res, err)
	}
	if res, err := e.g.SetupMachine(ctx, alice, "fresh", SetupInput{Username: "admin", Password: "hunter2", SudoPassword: "sudo-pw"}); err != nil ||
		!strings.Contains(res.Output, "setting up fresh") {
		t.Fatalf("through sudo: %+v %v", res, err)
	}
	res, err = e.g.SetupMachine(ctx, alice, "fresh", SetupInput{Username: "admin", Password: "hunter2", SudoPassword: "wrong-sudo"})
	if !errors.Is(err, ErrSetupFailed) || strings.Contains(fmt.Sprint(err, res), "wrong-sudo") || strings.Contains(res.Output, "setting up") {
		t.Errorf("a wrong sudo password: %+v %v", res, err)
	}
	if _, err := e.g.SetupMachine(ctx, alice, "fresh", SetupInput{Username: "root", Password: "nope"}); !errors.Is(err, ErrSetupFailed) ||
		strings.Contains(err.Error(), "nope") {
		t.Errorf("a wrong login: %v", err)
	}
	other := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(testutil.Signer(t).PublicKey())))
	if err := e.st.PutMachine(store.Machine{Name: "imposter", Address: tg.addr, User: "beacon", HostKey: other}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.SetupMachine(ctx, alice, "imposter", SetupInput{Username: "root", Password: "hunter2"}); !errors.Is(err, ErrUnreachable) ||
		!strings.Contains(err.Error(), "pinned host key") {
		t.Errorf("another host key: %v", err)
	}
	agent := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	if _, err := e.g.SetupMachine(ctx, agent, "fresh", SetupInput{Username: "root", Password: "hunter2"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("an agent: %v", err)
	}
	for _, bad := range []SetupInput{{Username: "Root!", Password: "x"}, {Username: "root"}, {Username: "root", Password: "a", PrivateKey: "b"},
		{Username: "root", PrivateKey: "not a key"}} {
		if _, err := e.g.SetupMachine(ctx, alice, "fresh", bad); !errors.Is(err, ErrBadInput) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	var setups []string
	for _, a := range e.st.AuditLog(100) {
		if strings.Contains(a.Detail, "hunter2") || strings.Contains(a.Detail, "sudo-pw") {
			t.Errorf("a password in the audit: %+v", a)
		}
		if a.Action == "machine_setup" {
			setups = append(setups, a.Actor+" "+a.Target+": "+a.Detail)
		}
	}
	slices.Sort(setups)
	const ran = "alice fresh: ran Beacon's setup script as "
	if want := []string{ran + "admin with sudo", ran + "admin with sudo, failed", ran + "root"}; !slices.Equal(setups, want) { // the failed one: the wrong sudo password
		t.Errorf("the setups in the audit: %q", setups)
	}
	if chat := e.bot.all(); strings.Contains(chat, "hunter2") || strings.Contains(chat, "sudo-pw") || !strings.Contains(chat, "set up machine fresh") {
		t.Errorf("the chat: %s", chat)
	}
}
