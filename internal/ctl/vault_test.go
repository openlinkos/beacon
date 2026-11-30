package ctl

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

func TestVaultHandler(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	code, _, _ := db.CreateSetupLink()
	a, err := db.Join(code, "alice", "Alice", "password-of-alice")
	if err != nil {
		t.Fatal(err)
	}
	sid, _, _ := db.CreateAccountSession(a, time.Hour, store.SessionInfo{})
	alice, _ := db.AccountPrincipal("alice")
	alice = alice.InConsoleSession(sid)
	v, err := vault.Open(bytes.Repeat([]byte{9}, 32), vault.Deps{Store: db, AnchorDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	name := "Ops"
	if _, err := v.CreateCollection(t.Context(), alice, "console", vault.CollectionInput{Name: &name}); err != nil {
		t.Fatal(err)
	}
	h := VaultHandler(v)
	post := func(path string, in any) (int, map[string]any) {
		b, _ := json.Marshal(in)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
		req.Header.Set(UserHeader, "root")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	status, out := post("/v1/vault/import", VaultImportRequest{Collection: "Ops", Format: vault.FormatChromeCSV,
		Content: "name,url,username,password\nmail,https://mail.example.com,bob,pw-1\n"})
	if status != http.StatusOK || out["imported"] != float64(1) {
		t.Fatalf("import: %d %v", status, out)
	}
	if status, _ := post("/v1/vault/import", VaultImportRequest{Collection: "Missing", Format: vault.FormatChromeCSV, Content: "x"}); status != http.StatusNotFound {
		t.Fatalf("import into a missing collection: %d", status)
	}
	status, out = post("/v1/vault/export", VaultExportRequest{Collection: "Ops", ExportPassword: "export-password"})
	if status != http.StatusOK || out["items"] != float64(1) || strings.Contains(out["content"].(string), "pw-1") {
		t.Fatalf("export: %d %v", status, out)
	}
	if status, out = post("/v1/vault/purge", nil); status != http.StatusOK || out["items"] != float64(0) {
		t.Fatalf("purge: %d %v", status, out)
	}
	entries := db.AuditLog(10)
	if len(entries) == 0 || entries[len(entries)-1].Actor == "" {
		t.Fatal("no audit")
	}
	var imported bool
	for _, e := range entries {
		imported = imported || e.Action == "vault.import" && strings.HasPrefix(e.Actor, "cli:") && e.Via == "cli"
	}
	if !imported {
		t.Fatalf("the import is not recorded as the command line's: %+v", entries)
	}
}
