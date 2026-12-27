package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

// TestAuditNames: an entry whose target is only an id says what that is called, to whoever may read it
// where it is kept, and is found by that name; a person's entries are theirs and their agents'. What a
// reader may not read in a detail, a search does not tell either.
func TestAuditNames(t *testing.T) {
	t.Parallel()
	e, _, gate := bastionSetup(t)
	people(t, e)
	v, err := vault.Open(bytes.Repeat([]byte{7}, 32), vault.Deps{Store: e.Store, AnchorDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Vault: v}
	s.Console = cookieConsole{s}
	mux := http.NewServeMux()
	s.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}
	alice, bob := &browser{c: c}, &browser{c: c}
	for name, b := range map[string]*browser{"alice": alice, "bob": bob} {
		if code, out := b.do("POST", "/api/v1/sign-in", `{"username": "`+name+`", "password": "correct horse battery"}`); code != 200 {
			t.Fatalf("signing in: %d %v", code, out)
		}
	}
	_, item := alice.do("POST", "/api/v1/vault/items", `{"type": "note", "name": "Router at home"}`)
	id, _ := item["id"].(string)
	if id == "" {
		t.Fatalf("no item: %v", item)
	}

	now := time.Now().UTC()
	m, _ := e.Store.Machine("web")
	session, job := now.Format("20060102-150405")+"-abcdef-1", now.Format("20060102-150405")+"-abcdef"
	if err := e.Store.PutSession(store.SessionRecord{ID: session, Agent: "bob", Principal: "user:bob", Machine: "web", MachineRegistration: m.Registration(), Kind: "shell", Started: now, Ended: now}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutJob(store.Job{ID: job, Actor: "alice", Principal: "user:alice", Command: "apt-get upgrade", State: store.JobStopped, Created: now,
		Results: []store.JobResult{{Machine: "web", State: "stopped"}}}); err != nil {
		t.Fatal(err)
	}
	group := testutil.GroupID()
	if err := e.Store.PutGroup(store.Group{ID: group, Status: "firing", Annotations: map[string]string{"summary": "The relay is down"}, Common: map[string]string{"alertname": "ServiceDown"}}); err != nil {
		t.Fatal(err)
	}
	for _, a := range []store.AuditEntry{
		{Actor: "alice", Action: "add_note", Target: group, Detail: "looking"},
		{Actor: "bob / codex", Action: "ack", Target: group},
		{Actor: "bobby", Action: "ack", Target: "gone"},
		{Actor: "alice", Action: "vault.item.reveal", Target: id, Detail: "password"},
		{Actor: "alice", Action: "job_stop", Target: job},
		{Actor: "alice", Action: "create_page_link", Target: "session/" + session},
		{Actor: "alice", Action: "revoke_page_links", Target: "alert/" + group, Detail: "generation 1"},
		{Actor: "bob", Action: "ssh_exec", Target: "web", Detail: "cat /etc/relay.conf"},
		{Actor: "bob", Action: "machine_update", Target: "relay-1"},
	} {
		if err := e.Store.Audit(a); err != nil {
			t.Fatal(err)
		}
	}
	type read func(query string) (int, map[string]any)
	as := func(b *browser) read {
		return func(q string) (int, map[string]any) { return b.do("GET", "/api/v1/audit?"+q, "") }
	}
	token := func(name string, scopes ...string) read {
		secret := e.Token(t, name, scopes...)
		return func(q string) (int, map[string]any) { return c.do("GET", "/api/v1/audit?"+q, secret, "") }
	}
	status, ops := token("status", "status:read"), token("ops", "status:read", "machines:ssh")
	names := func(r read, query string) string {
		t.Helper()
		code, out := r(query)
		if code != 200 {
			t.Fatalf("%s: %d %v", query, code, out)
		}
		var got []string
		for _, x := range out["entries"].([]any) {
			a := x.(map[string]any)
			name, _ := a["target_name"].(string)
			got = append(got, a["action"].(string)+"="+name)
		}
		return strings.Join(got, ", ")
	}
	const relay = "The relay is down"
	for _, x := range []struct {
		who   string
		read  read
		query string
		want  string
	}{
		{"alice", as(alice), "person=alice&action=vault.item.reveal", "vault.item.reveal=Router at home"},
		{"bob", as(bob), "person=alice&action=vault.item.reveal", "vault.item.reveal="}, // it is hers alone
		{"alice", as(alice), "exclude=vault.item.create&q=" + url.QueryEscape("router AT"), "vault.item.reveal=Router at home"},
		{"bob", as(bob), "exclude=vault.item.create&q=" + url.QueryEscape("router AT"), ""},
		{"status", status, "action=add_note", "add_note=" + relay},
		{"status", status, "action=job_stop", "job_stop="},
		{"ops", ops, "action=job_stop", "job_stop=apt-get upgrade"},
		{"ops", ops, "q=upgrade", "job_stop=apt-get upgrade"},
		{"status", status, "q=upgrade", ""},
		{"ops", ops, "action=create_page_link", "create_page_link=web"},
		{"ops", ops, "q=relay", "machine_update=, ssh_exec=, revoke_page_links=" + relay + ", ack=" + relay + ", add_note=" + relay},
		{"status", status, "q=relay", "machine_update=, revoke_page_links=" + relay + ", ack=" + relay + ", add_note=" + relay}, // not the command
		{"status", status, "q=relay&limit=1&offset=1", "revoke_page_links=" + relay},
		{"status", status, "q=relay&person=bob", "machine_update=, ack=" + relay}, // with codex, without bobby
	} {
		if got := names(x.read, x.query); got != x.want {
			t.Errorf("%s, %s: %q, want %q", x.who, x.query, got, x.want)
		}
	}
	secret := e.Token(t, "csv", "status:read")
	resp, body := c.get("/api/v1/audit?format=csv&q=relay&person=bob", secret, "")
	if rows := readCSV(t, resp, body); len(rows) != 3 || rows[2][6] != relay {
		t.Errorf("as CSV: %q", rows)
	}
}
