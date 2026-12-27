package api

import (
	"bytes"
	"encoding/csv"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestAuditSearchKeepsItsFilters: a search among entries that have to be asked about one by one looks at
// those its filters select, however many newer ones there are; it says when it did not look at all of
// them; and an export searches once, not again for each of its pages.
func TestAuditSearchKeepsItsFilters(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	asked := 0
	e.Bridge.SetVault(func(_ store.Principal, entries []store.AuditEntry) []bool {
		asked += len(entries)
		may := make([]bool, len(entries))
		for i, a := range entries {
			may[i] = a.Actor != "dave"
		}
		return may
	})
	add := func(n int, actor, action, target string) { // in one write, with an invitation: thousands of writes take minutes on some systems
		t.Helper()
		entry := store.AuditEntry{Actor: actor, Via: "api", Action: action, Target: target, Detail: "router at home"}
		if _, _, err := e.Store.CreateInvitationRecorded("viewer", "", store.LinkMaker{Name: "cli:test", Key: "cli:test"}, func(store.AccountLink) []store.AuditEntry {
			return slices.Repeat([]store.AuditEntry{entry}, n)
		}); err != nil {
			t.Fatal(err)
		}
	}
	add(1, "bob", "vault.item.reveal", "item-1")
	add(1, "dave", "vault.item.reveal", "item-1")
	add(5000, "carol", "vault.item.create", "item-3")
	middle := time.Now()
	time.Sleep(2 * time.Millisecond)                 // the clock may count in microseconds
	add(200, "alice", "vault.item.update", "item-2") // with item-3's, more than one search looks at
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default()}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}
	token := e.Token(t, "status", "status:read")

	for _, q := range []string{"action=vault.item.reveal", "exclude=vault.item.update,vault.item.create", "target=item-1", "person=bob", "action=vault.item.reveal&to=" + middle.UTC().Format(time.RFC3339Nano)} {
		code, out := c.do("GET", "/api/v1/audit?q=ROUTER&"+q, token, "")
		if entries, _ := out["entries"].([]any); code != 200 || len(entries) != 1 || out["total"] != 1.0 || out["truncated"] != nil {
			t.Errorf("%s: %d, %v of %v, truncated %v", q, code, len(entries), out["total"], out["truncated"])
		}
	}
	code, out := c.do("GET", "/api/v1/audit?q=router&limit=10", token, "")
	if entries, _ := out["entries"].([]any); code != 200 || len(entries) != 10 || out["truncated"] != true {
		t.Errorf("more than one search looks at: %d, %d entries of %v, truncated %v", code, len(entries), out["total"], out["truncated"])
	}
	if _, out := c.do("GET", "/api/v1/audit?q=router&limit=10&target=item-3", token, ""); out["truncated"] != nil || out["total"] != 5000.0 {
		t.Errorf("as many as one search looks at: %v, truncated %v", out["total"], out["truncated"])
	}
	if _, out := c.do("GET", "/api/v1/audit?limit=10", token, ""); out["truncated"] != nil {
		t.Errorf("without a search: %v", out["truncated"])
	}

	asked = 0
	resp, body := c.get("/api/v1/audit?format=csv&q=router&limit=5000", token, "")
	rows, err := csv.NewReader(bytes.NewReader([]byte(body))).ReadAll()
	if err != nil || len(rows) != 5001 || resp.Header.Get("X-Export-Truncated") != "true" {
		t.Errorf("the export: %d rows, truncated %s, %v", len(rows), resp.Header.Get("X-Export-Truncated"), err)
	}
	if asked > 5000+1000+5000 { // once to search, once to show
		t.Errorf("the export asked about %d entries", asked)
	}
}
