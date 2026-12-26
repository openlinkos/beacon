package watch

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// people is a Beacon with an owner, set up while the watch ran.
func people(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, "locations: []\n")
	e.run(time.Minute)
	e.account("alice", "owner")
	e.run(time.Minute)
	e.want("the first owner, at the setup, is told to nobody")
	return e
}

func (e *env) account(name, role string) {
	e.t.Helper()
	code, _, err := e.st.CreateSetupLink()
	if errors.Is(err, store.ErrHasAccounts) {
		code, _, err = e.st.CreateInvitation(role, "", store.LinkMaker{Name: "alice", Key: store.LinkCLI})
	}
	if err == nil {
		_, err = e.st.Join(code, name, "", "correct horse battery")
	}
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) role(name, role string) {
	e.t.Helper()
	if _, err := e.st.UpdateAccount(name, func(a *store.Account) error { a.Role = role; return nil }); err != nil {
		e.t.Fatal(err)
	}
	if err := e.st.Audit(store.AuditEntry{Actor: "mallory", Via: "api", Action: "user_role", Target: name}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) signIns(n int, user, address, result string) {
	e.t.Helper()
	for range n {
		if err := e.st.RecordSignIn(store.SignIn{Time: e.now, Username: user, Kind: "console", Method: "password", Result: result, Address: address}); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *env) reads(actor, action string, items ...string) {
	e.t.Helper()
	for _, id := range items {
		if err := e.st.Audit(store.AuditEntry{Time: e.now, Actor: actor, Via: "mcp", Action: action, Target: id}); err != nil {
			e.t.Fatal(err)
		}
	}
}

func items(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("item-%d", i)
	}
	return out
}

const ownerGiven, signInsFail, secretsRead = "OwnerRoleGiven beacon warning", "SignInFailures beacon warning", "SecretReadsUnusual beacon warning"

// words are what the alerts posted since the last look say, each once.
func (e *env) words() string {
	var out []string
	for _, a := range e.out {
		if s := a.Annotations["summary"] + " | " + a.Annotations["description"]; len(a.Annotations) > 0 && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return strings.Join(out, "\n")
}

// Whoever is given the owner role is told of, with who gave it, once, over restarts, for a day or until it
// is taken back; the owners there were before are not.
func TestOwnerRoleGiven(t *testing.T) {
	e := people(t)
	e.account("bob", "oncall")
	if _, err := e.st.CreateAgent(store.Agent{Name: "builder", Owner: "alice", Preset: "operator", CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	e.run(time.Minute)
	e.want("other roles")
	e.role("bob", "owner")
	e.run(10 * time.Second)
	if w := e.words(); !strings.HasPrefix(w, "bob was given the owner role | mallory gave it.") || strings.Contains(w, "\n") {
		t.Fatalf("it says %q", w)
	}
	e.want("a person", "+"+ownerGiven)
	if _, err := e.st.UpdateAgent("builder", func(a *store.Agent) error { a.Preset = store.PresetOwner; return nil }); err != nil {
		t.Fatal(err)
	}
	e.start()
	e.run(10 * time.Second)
	if w := e.words(); !strings.Contains(w, "alice / builder was given the owner role") || !strings.Contains(w, "bob was given") {
		t.Fatalf("after a restart it says %q", w)
	}
	e.out = nil
	e.role("bob", "oncall")
	e.run(10 * time.Second)
	if n := slices.IndexFunc(e.out, func(a posted) bool { return a.Labels["name"] == "bob" && !a.EndsAt.After(e.now) }); n < 0 {
		t.Fatalf("taken back, and it still stands: %+v", e.out)
	}
	e.out = nil
	e.now = e.now.Add(24 * time.Hour)
	e.run(10 * time.Second)
	e.want("a day later", "-"+ownerGiven)
	e.role("bob", "owner")
	e.run(10 * time.Second)
	e.want("given again", "+"+ownerGiven)
	if err := e.st.DeleteAgent("builder"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateAgent(store.Agent{Name: "builder", Owner: "alice", Preset: store.PresetOwner, CreatedBy: "bob"}); err != nil {
		t.Fatal(err)
	}
	e.run(10 * time.Second)
	if w := e.words(); !strings.Contains(w, "alice / builder was given the owner role | bob gave it") {
		t.Fatalf("another agent of a name that was an owner's: %q", w)
	}
}

// A burst of failures from one address, or on one account from many, is told of; what is under the
// threshold, spread over time, refused by the SSH channel or typed as a name nobody has is not.
func TestSignInFailures(t *testing.T) {
	e := people(t)
	e.signIns(9, "alice", "192.0.2.7", store.SignInWrongPassword)
	e.signIns(30, "alice", "192.0.2.7", store.SignInSuccess)
	e.signIns(50, "root", "192.0.2.8", store.SignInRefused)
	e.run(10 * time.Second)
	e.want("nine")
	e.run(10 * time.Minute)
	e.signIns(9, "alice", "192.0.2.7", store.SignInWrongPassword)
	e.run(10 * time.Second)
	e.want("nine more, ten minutes later")
	e.signIns(1, "alice", "192.0.2.7", store.SignInLocked)
	e.run(10 * time.Second)
	if w := e.words(); !strings.HasPrefix(w, "Sign-ins from 192.0.2.7 keep failing") || strings.Contains(w, "\n") {
		t.Fatalf("ten: %q", w)
	}
	e.want("ten", "+"+signInsFail)
	e.start()
	e.run(30 * time.Minute)
	e.want("it lingers over a restart", "+"+signInsFail)
	e.run(15 * time.Minute)
	e.want("and ends", "+"+signInsFail, "-"+signInsFail)

	for i := range 12 { // each from an address of its own, and none again
		e.signIns(1, "alice", fmt.Sprintf("192.0.2.%d", 100+i), store.SignInWrongPassword)
		e.signIns(1, "hunter2-is-my-password", fmt.Sprintf("192.0.2.%d", 100+i), store.SignInWrongPassword)
	}
	e.run(10 * time.Second)
	if w := e.words(); !strings.HasPrefix(w, "Sign-ins as alice keep failing") || strings.Contains(w, "hunter2") || strings.Contains(w, "\n") {
		t.Fatalf("on one account: %q", w)
	}
	e.out = nil
	e.run(time.Hour)
	e.out = nil
	for i := range 10 { // one subscriber's network
		e.signIns(1, "nobody", fmt.Sprintf("2001:db8:1:2::%d", i+1), store.SignInWrongPassword)
	}
	e.run(10 * time.Second)
	if w := e.words(); !strings.HasPrefix(w, "Sign-ins from 2001:db8:1:2::/64 keep failing") {
		t.Fatalf("over IPv6: %q", w)
	}
}

// One agent that reads many different secrets, or exports them, is told of; one that reads the same again,
// that uses them unseen, and a person are not.
func TestSecretReadsUnusual(t *testing.T) {
	e := people(t)
	e.reads("alice / builder", "vault.item.read", items(9)...)
	e.reads("alice / builder", "vault.item.totp", items(9)...)
	e.reads("alice / deployer", "vault.item.use", items(40)...)
	e.reads("alice", "vault.item.reveal", items(40)...)
	e.run(10 * time.Second)
	e.want("nine, some twice; forty used; a person's")
	e.reads("alice / builder", "vault.item.read", "item-9")
	e.run(10 * time.Second)
	if w := e.words(); !strings.HasPrefix(w, "alice / builder reads many secrets") || strings.Contains(w, "\n") || strings.Contains(w, "item-") {
		t.Fatalf("ten: %q", w)
	}
	e.want("ten", "+"+secretsRead)
	e.run(41 * time.Minute)
	e.want("it ends", "+"+secretsRead, "-"+secretsRead)
	e.reads("alice / other", "vault.export", "collection-1")
	e.run(10 * time.Second)
	e.want("an export", "+"+secretsRead)
}

// What is switched off is told to nobody, nor made up for when it is on again.
func TestOwnAlertsOff(t *testing.T) {
	e := people(t)
	e.off = []string{AlertOwner, AlertSignIns, AlertSecrets}
	e.account("bob", "owner")
	e.signIns(20, "alice", "192.0.2.7", store.SignInWrongPassword)
	e.reads("alice / builder", "vault.item.read", items(20)...)
	e.run(time.Minute)
	e.want("switched off")
	e.run(15 * time.Minute)
	e.off = nil
	e.run(time.Minute)
	e.want("switched on after it")
	e.account("carol", "owner")
	e.run(10 * time.Second)
	e.want("from then on", "+"+ownerGiven)
	e.off = []string{AlertOwner}
	e.run(10 * time.Second)
	e.want("switched off while it stands", "-"+ownerGiven)
}
