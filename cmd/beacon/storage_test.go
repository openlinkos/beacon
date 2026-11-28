package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
)

func storageTestDir(t *testing.T) (dataDir string, dbPath string) {
	t.Helper()
	dataDir = filepath.Join(t.TempDir(), "data")
	return dataDir, filepath.Join(dataDir, "beacon.db")
}

func TestAuditVerifyCLI(t *testing.T) {
	dataDir, dbPath := storageTestDir(t)
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if err := st.Audit(store.AuditEntry{Actor: "alice", Action: "ack", Target: strings.Repeat("g", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.CheckpointAudit(); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	var out, errb bytes.Buffer
	if code := run([]string{"audit", "verify", "-data-dir", dataDir}, &out, &errb); code != 0 || !strings.Contains(out.String(), "audit chain OK: 5 records") {
		t.Fatalf("verify: %d %s %s", code, out.String(), errb.String())
	}
	db, err := kv.OpenSQLite(kv.SQLiteOptions{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.WriteHandle().Exec(`UPDATE audit_events SET detail = 'not what happened' WHERE seq = 2`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	out.Reset()
	if code := run([]string{"audit", "verify", "-data-dir", dataDir}, &out, &errb); code != 1 || !strings.Contains(out.String(), "broken") {
		t.Fatalf("a tampered chain: %d %s %s", code, out.String(), errb.String())
	}
}

func TestStorageCheckCLI(t *testing.T) {
	dataDir, dbPath := storageTestDir(t)
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateToken("probe", []string{"status:read"}, 24*3600*1e9, "test"); err != nil {
		t.Fatal(err)
	}
	if err := st.Audit(store.AuditEntry{Actor: "alice", Action: "ack"}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	var out, errb bytes.Buffer
	if code := run([]string{"storage", "check", "-data-dir", dataDir}, &out, &errb); code != 0 ||
		!strings.Contains(out.String(), "integrity: ok") || !strings.Contains(out.String(), "tokens 1") ||
		!strings.Contains(out.String(), "audit chain: OK, 1 records") {
		t.Fatalf("storage check: %d %s %s", code, out.String(), errb.String())
	}
	dataDir2, _ := storageTestDir(t)
	out.Reset()
	errb.Reset()
	if code := run([]string{"storage", "check", "-data-dir", dataDir2}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "no database at") {
		t.Fatalf("no database: %d %s %s", code, out.String(), errb.String())
	}
}
