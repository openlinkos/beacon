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
	was, _ := e.st.Account(name)
	if _, err := e.st.UpdateAccount(name, func(a *store.Account) error { a.Role = role; return nil }); err != nil {
		e.t.Fatal(err)
	}
	e.audit(store.AuditEntry{Actor: "mallory", Via: "api", Action: "user_role", Target: name, Detail: was.Role + " -> " + role})
}

func (e *env) audit(entry store.AuditEntry) {
	e.t.Helper()
	if err := e.st.Audit(entry); err != nil {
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

const ownerGiven, signInsFail, secretsRead, givenBack = "OwnerRoleGiven beacon warning", "SignInFailures beacon warning", "SecretReadsUnusual beacon warning", "SecretReflected beacon warning"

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

// about are whom the alerts of sign-ins posted since the last look are about, each once: it is in no label and in
// no words, which go to chats.
func (e *env) about() []string {
	e.t.Helper()
	var out []string
	for _, a := range e.out {
		name := a.Annotations[AboutAnnotation]
		if name == "" {
			continue
		}
		for k, v := range a.Labels {
			if strings.Contains(v, name) {
				e.t.Errorf("the label %s names %s", k, name)
			}
		}
		if strings.Contains(a.Annotations["summary"]+a.Annotations["description"], name) {
			e.t.Errorf("the words name %s: %q", name, a.Annotations)
		}
		if name = a.Labels["kind"] + " " + name; !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// Whoever is given the owner role is told of, with who gave it, once, over restarts, for a day or, an hour after it
// was given at the earliest, until it is taken back; the owners there were before are not.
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
	e.run(10 * time.Minute)
	if n := slices.IndexFunc(e.out, func(a posted) bool { return !a.EndsAt.After(e.now) && a.Annotations == nil }); n >= 0 {
		t.Fatalf("taken back within the minute, it ends before anyone is told: %+v", e.out[n])
	}
	e.out = nil
	e.pass(time.Hour)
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

// The record of the change is what tells: a role given and taken back before the next look, an agent or an account
// made with it and deleted, and one given while Beacon did not run are told of all the same. What does not give it
// is not.
func TestOwnerRoleGivenAndTakenBackAtOnce(t *testing.T) {
	e := people(t)
	e.account("bob", "oncall")
	e.audit(store.AuditEntry{Actor: "bob", Via: "link", Action: "user_join", Target: "bob", Detail: "oncall"})
	e.audit(store.AuditEntry{Actor: "alice", Via: "api", Action: "agent_create", Target: "owner", Detail: "alice operator every machine"})
	e.audit(store.AuditEntry{Actor: "alice", Via: "api", Action: "agent_update", Target: "root", Detail: "owner named owner -> owner none"})
	e.audit(store.AuditEntry{Actor: "alice", Via: "oauth", Action: "oauth_allow", Target: "helper", Detail: "owner everything until 2026-12-31 viewer none until 2026-12-31"})
	e.audit(store.AuditEntry{Actor: "alice", Via: "api", Action: "agent_create", Target: "named", Detail: `alice operator none; display name "x owner -> owner"`})
	e.audit(store.AuditEntry{Actor: "alice", Via: "api", Action: "agent_update", Target: "named", Detail: `operator none -> operator none; display name "none -> owner all"`})
	e.run(time.Minute)
	e.want("other roles, and a client or an agent that calls itself an owner")
	for _, own := range []store.AuditEntry{
		{Actor: "alice", Via: "api", Action: "agent_create", Target: "mine", Detail: "alice owner every machine"},
		{Actor: "alice", Via: "oauth", Action: "oauth_allow", Target: "desk", Detail: "Some Client owner every machine until 2026-12-31"},
	} {
		e.audit(own)
	}
	if _, err := e.st.CreateAgent(store.Agent{Name: "mine", Owner: "alice", Preset: store.PresetOwner, CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	e.run(10 * time.Second)
	e.audit(store.AuditEntry{Actor: "alice", Via: "api", Action: "agent_update", Target: "mine", Detail: "owner every machine -> owner none"})
	e.start()
	e.run(10 * time.Second)
	e.want("an owner who gives the role to agents of their own")
	if err := e.st.DeleteAgent("mine"); err != nil {
		t.Fatal(err)
	}

	e.role("bob", "owner")
	e.role("bob", "oncall")
	if _, err := e.st.CreateAgent(store.Agent{Name: "ghost", Owner: "alice", Preset: store.PresetOwner, CreatedBy: "alice / mine"}); err != nil {
		t.Fatal(err)
	}
	e.audit(store.AuditEntry{Actor: "alice / mine", Via: "api", Action: "agent_create", Target: "ghost", Detail: "alice owner every machine until 2026-12-01 00:00Z"})
	if err := e.st.DeleteAgent("ghost"); err != nil {
		t.Fatal(err)
	}
	e.audit(store.AuditEntry{Actor: "alice", Via: "api", Action: "agent_delete", Target: "ghost", Detail: "alice"})
	e.run(10 * time.Second)
	if w := e.words(); !strings.Contains(w, "bob was given the owner role | mallory gave it.") || !strings.Contains(w, "alice / ghost was given the owner role | alice / mine gave it.") {
		t.Fatalf("given and taken back within seconds: %q", w)
	}
	e.want("two owners", "+"+ownerGiven)
	e.start()
	e.run(50 * time.Minute)
	e.want("and for long enough to be told, over a restart", "+"+ownerGiven)
	e.run(15 * time.Minute)
	e.want("then it is over", "+"+ownerGiven, "-"+ownerGiven)

	for what, entry := range map[string]store.AuditEntry{
		"an account that was made with it": {Actor: "carol", Via: "link", Action: "user_join", Target: "carol", Detail: "owner"},
		"an agent that was changed":        {Actor: "bob", Via: "api", Action: "agent_update", Target: "ghost", Detail: "operator every machine -> owner every machine"},
		"a token claimed for an agent":     {Actor: "bob", Via: "api", Action: "token_claim", Target: "ci", Detail: "alice / runner owner"},
		"an agent that signed in":          {Actor: "bob", Via: "oauth", Action: "oauth_allow", Target: "helper", Detail: "Some Client owner every machine until 2026-12-31"},
	} {
		e.now = e.now.Add(time.Hour) // Beacon did not run
		e.audit(entry)
		e.start()
		e.run(10 * time.Second)
		if w := e.words(); !strings.Contains(w, "was given the owner role | "+entry.Actor+" gave it.") {
			t.Errorf("%s: %q", what, w)
		}
		e.pass(2 * time.Hour)
		e.out = nil
	}
}

// An alert that somebody ends is over at once and stays over, while what made it goes on; the next one is told of.
func TestRecordAlertEnded(t *testing.T) {
	e := people(t)
	e.account("bob", "oncall")
	e.role("bob", "owner")
	e.reads("alice / builder", "vault.item.read", items(10)...)
	e.run(10 * time.Second)
	e.want("two alerts", "+"+ownerGiven, "+"+secretsRead)
	end := func(alert string, labels map[string]string) bool {
		t.Helper()
		labels["alertname"], labels["severity"], labels["service"] = alert, "warning", "beacon"
		ended, err := e.w.End(labels)
		if err != nil {
			t.Fatal(err)
		}
		return ended
	}
	if end(AlertOwner, map[string]string{"kind": "person", "name": "carol", "by": "mallory"}) {
		t.Fatal("ended an alert there is not")
	}
	if !end(AlertOwner, map[string]string{"kind": "person", "name": "bob", "by": "mallory"}) || !end(AlertSecrets, map[string]string{"agent": "alice / builder"}) {
		t.Fatal("an alert that fires could not be ended")
	}
	e.want("ended", "-"+ownerGiven, "-"+secretsRead)
	e.reads("alice / builder", "vault.item.read", items(12)...)
	e.start()
	e.run(20 * time.Minute)
	e.want("the same burst goes on, over a restart")
	e.pass(time.Hour)
	e.reads("alice / builder", "vault.item.read", items(10)...)
	e.role("bob", "oncall")
	e.role("bob", "owner")
	e.run(10 * time.Second)
	e.want("another burst, and the role given again", "+"+ownerGiven, "+"+secretsRead)
}

// A burst of failures from one address, or on one account, is told of, each by itself; what is under the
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
	if got := e.about(); !slices.Equal(got, []string{"account alice", "address 192.0.2.7"}) {
		t.Fatalf("ten: %q", got)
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
	if got, w := e.about(), e.words(); !slices.Equal(got, []string{"account alice"}) || !strings.HasPrefix(w, "Sign-ins to one account keep failing") || strings.Contains(w, "\n") {
		t.Fatalf("on one account: %q: %q", got, w)
	}
	e.out = nil
	e.pass(time.Hour)
	e.out = nil
	for i := range 10 { // one subscriber's network
		e.signIns(1, "nobody", fmt.Sprintf("2001:db8:1:2::%d", i+1), store.SignInWrongPassword)
	}
	e.run(10 * time.Second)
	if got, w := e.about(), e.words(); !slices.Equal(got, []string{"address 2001:db8:1:2::/64"}) || !strings.HasPrefix(w, "Sign-ins from one address keep failing") {
		t.Fatalf("over IPv6: %q: %q", got, w)
	}
}

// Neither failures on names nobody has, however many and from however many networks, nor a crowd of addresses that
// reached the threshold hide the failures on an account.
func TestDecoysHideNoAccount(t *testing.T) {
	e := people(t)
	for look := range 2 {
		for i := range 20 { // each under the threshold for its address
			e.signIns(1, "alice", fmt.Sprintf("198.51.100.%d", 1+i), store.SignInWrongPassword)
		}
		for i := range 1100 {
			e.signIns(1, "x", fmt.Sprintf("2001:db8:%x:%x::1", look, i), store.SignInWrongPassword)
		}
		e.run(10 * time.Second)
		if got := e.about(); look == 0 && !slices.Contains(got, "account alice") {
			t.Fatalf("20 failures on alice under 1100 others: %q", got)
		}
	}
	e.start()
	e.pass(time.Hour)
	e.out = nil

	for i := range maxAddresses + 10 {
		e.signIns(burst, "x", fmt.Sprintf("203.0.113.%d", 1+i), store.SignInWrongPassword)
	}
	e.run(10 * time.Second)
	if n := len(e.about()); n != maxAddresses {
		t.Errorf("%d addresses are told of, not %d", n, maxAddresses)
	}
	for i := range burst {
		e.signIns(1, "alice", fmt.Sprintf("203.0.113.%d", 1+i), store.SignInWrongPassword)
	}
	e.run(10 * time.Second)
	if !slices.Contains(e.about(), "account alice") {
		t.Errorf("an account behind %d addresses is not told of: %q", maxAddresses+10, e.about())
	}
}

// Each use of a secret whose answer had it is told of by itself, by the name of whoever made it and nothing of the
// item, which may be somebody's own.
func TestSecretReflected(t *testing.T) {
	e := people(t)
	e.audit(store.AuditEntry{Actor: "alice / builder", Via: "mcp", Action: "vault.item.use", Target: "item-1", Detail: "GET https://api.example.com/x: 200"})
	e.run(time.Minute)
	e.want("a use whose answer had nothing of it")
	reflect := func() {
		e.audit(store.AuditEntry{Actor: "alice / builder", Via: "mcp", Action: "vault.item.use_reflected", Target: "item-1", Detail: "GET https://api.example.com/x"})
		e.run(10 * time.Second)
	}
	reflect()
	if w := e.words(); !strings.HasPrefix(w, "alice / builder used a secret and the service gave it back") || strings.Contains(w, "item-1") || strings.Contains(w, "example.com") {
		t.Errorf("it says %q", w)
	}
	first := e.out[0].Labels["case"]
	reflect()
	if n := slices.IndexFunc(e.out, func(a posted) bool { return a.Labels["case"] != first }); n < 0 {
		t.Error("the second one is no alert of its own")
	}
	e.want("two", "+"+givenBack)
	e.start()
	e.run(30 * time.Minute)
	e.want("over a restart", "+"+givenBack)
	e.pass(time.Hour)
	e.want("it ends", "+"+givenBack, "-"+givenBack)
	e.off = []string{AlertReflected}
	reflect()
	e.off = nil
	e.run(time.Minute)
	e.want("switched off when it was")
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
	e.run(41 * time.Minute)
	e.want("it ends too", "+"+secretsRead, "-"+secretsRead)
	e.reads("alice / runner", "vault.item.lend", items(10)...) // to programs on its own computer
	e.reads("alice / runner", "vault.item.request", items(40)...)
	e.run(10 * time.Second)
	e.want("ten given to programs", "+"+secretsRead)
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
