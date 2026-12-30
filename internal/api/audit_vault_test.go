package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

// TestAuditTellsNoPersonalName: what an item in someone's own vault is called reaches its owner and
// nobody else, an administrator included, through the audit log, its search, its CSV and the export of the
// alert it was done for, for entries from before names were left out and since; the export's proof holds.
// A collection's item has its name for who sees it.
func TestAuditTellsNoPersonalName(t *testing.T) {
	t.Parallel()
	e, _, gate := bastionSetup(t)
	people(t, e) // alice is an administrator, bob is on call
	inv, err := e.Bridge.Invite(context.Background(), bridge.Actor{Name: "cli:root", Via: "cli"}, "viewer", "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(inv.URL)
	if _, err := e.Bridge.Join(context.Background(), u.Query().Get("code"), "carol", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(bytes.Repeat([]byte{7}, 32), vault.Deps{Store: e.Store, AnchorDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	e.Bridge.SetVault(v.MayRead)
	s := &Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Vault: v}
	s.Console = cookieConsole{s}
	mux := http.NewServeMux()
	s.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}
	run := testutil.GroupID() + "/d1" // all of it is done for the alert testutil fires
	as := map[string]*browser{"alice": {c: c}, "bob": {c: c}, "carol": {c: c}}
	for name, b := range as {
		b.headers = map[string]string{store.RunHeader: run}
		if code, out := b.do("POST", "/api/v1/sign-in", `{"username": "`+name+`", "password": "correct horse battery"}`); code != 200 {
			t.Fatalf("signing in: %d %v", code, out)
		}
	}
	made := func(who, path, body string) string {
		t.Helper()
		code, out := as[who].do("POST", path, body)
		id, _ := out["id"].(string)
		if code >= 300 || id == "" {
			t.Fatalf("%s: %d %v", path, code, out)
		}
		return id
	}
	coll := made("alice", "/api/v1/vault/collections", `{"name": "Ops", "members": [{"kind": "person", "name": "carol", "permission": "view"}]}`)
	mine := made("bob", "/api/v1/vault/items", `{"type": "note", "name": "Quokka bank"}`)
	made("alice", "/api/v1/vault/items", `{"type": "note", "name": "Shared switch", "collection_ids": ["`+coll+`"]}`)
	for _, a := range []store.AuditEntry{ // as they were written before
		{Actor: "bob", Via: "console", Action: "vault.item.create", Target: mine, Detail: "Quokka bank"},
		{Actor: "bob", Via: "console", Action: "vault.folder.create", Target: "f1", Detail: "Quokka papers"},
		{Actor: "bob", Via: "console", Action: "vault.send.create", Target: "s1", Detail: "Quokka letter"},
		{Actor: "bob / codex", Via: "mcp", Action: "vault.item.read", Target: mine, Detail: "to pay the quokka", Reason: "quokka"},
	} {
		a.Run = run
		if err := e.Store.Audit(a); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.Store.CheckpointAudit(); err != nil {
		t.Fatal(err)
	}

	raw := func(who, token, method, path string) []byte {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		if who != "" {
			req.Header.Set("Cookie", ConsoleCookie+"="+as[who].cookie)
			req.Header.Set(CSRFHeader, as[who].csrf)
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("%s %s as %q: %d %.300s", method, path, who, resp.StatusCode, b)
		}
		return b
	}
	token := e.Token(t, "status", "status:read")
	for _, r := range []struct {
		who          string
		mine, shared bool
	}{{"bob", true, false}, {"alice", false, true}, {"carol", false, true}, {"", false, false}} {
		tells := func(what string, b []byte, word string, may bool) {
			t.Helper()
			if got := strings.Contains(strings.ToLower(string(b)), word); got != may {
				t.Errorf("%s, read by %q: tells %q: %v, want %v", what, r.who, word, got, may)
			}
		}
		for what, path := range map[string]string{"the log": "/api/v1/audit?limit=200", "as CSV": "/api/v1/audit?format=csv"} {
			b := raw(r.who, token, "GET", path)
			tells(what, b, "quokka", r.mine)
			tells(what, b, "shared switch", r.shared)
			if !strings.Contains(string(b), mine) {
				t.Errorf("%s, read by %q: lacks the entry", what, r.who)
			}
		}
		for word, may := range map[string]bool{"quokka": r.mine, "switch": r.shared} {
			var out struct {
				Total   int                `json:"total"`
				Entries []store.AuditEntry `json:"entries"`
			}
			_ = json.Unmarshal(raw(r.who, token, "GET", "/api/v1/audit?q="+word), &out)
			if (len(out.Entries) > 0) != may || out.Total != len(out.Entries) {
				t.Errorf("a search for %q by %q found %d of %d", word, r.who, len(out.Entries), out.Total)
			}
		}

		files := unzip(t, raw(r.who, token, "POST", "/api/v1/alerts/"+testutil.GroupID()+"/export"))
		for name, b := range files {
			if !r.mine && strings.Contains(strings.ToLower(string(b)), "quokka") {
				t.Errorf("the export's %s, for %q, tells the name", name, r.who)
			}
		}
		tells("the export's proof", files["audit/entries.json"], "quokka", r.mine)
		tells("the export's proof", files["audit/entries.json"], "shared switch", r.shared)
		var entries []bridge.ChainEntry
		var chain struct {
			Links []bridge.ChainLink `json:"links"`
		}
		_ = json.Unmarshal(files["audit/entries.json"], &entries)
		_ = json.Unmarshal(files["audit/chain.json"], &chain)
		links := map[uint64]string{}
		for i, l := range chain.Links {
			if i > 0 && l.PrevHash != chain.Links[i-1].Hash {
				t.Errorf("for %q link %d does not follow the one before", r.who, l.Seq)
			}
			links[l.Seq] = l.Hash
		}
		whole, redacted := 0, 0
		for _, x := range entries {
			if links[x.Seq] != x.Hash {
				t.Errorf("for %q entry %d is not the chain's", r.who, x.Seq)
			}
			if x.Redacted {
				redacted++
			} else if whole++; canonical(x) != x.Hash {
				t.Errorf("for %q entry %d does not give its hash", r.who, x.Seq)
			}
		}
		if whole == 0 || !r.mine && redacted == 0 {
			t.Errorf("for %q: %d entries whole, %d redacted", r.who, whole, redacted)
		}
	}
	if _, err := e.Store.VerifyAudit(); err != nil {
		t.Errorf("the chain: %v", err)
	}
}
