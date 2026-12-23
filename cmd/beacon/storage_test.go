package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/config"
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

// Data that a key has sealed is never given another: without its key file Beacon refuses to start, says so,
// and leaves the directory as it is. Data without one, as on the first start, gets a key.
func TestAMissingKeyFileIsNotReplaced(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "master.key")
	open := func() *store.Store {
		st, err := store.Open(filepath.Join(dir, "beacon.db"))
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := open()
	key, err := loadMasterKey(st, path)
	if err != nil {
		t.Fatalf("the first start: %v", err)
	}
	if _, err := config.OpenManager(st, key, config.Seed{PublicURL: "http://localhost:17001"}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	kept, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	var log bytes.Buffer
	if code := serve([]string{"-data-dir", dir}, &log); code != 1 || !strings.Contains(log.String(), "master.key is missing") {
		t.Errorf("exit %d: %s", code, log.String())
	}
	if files, _ := filepath.Glob(path + "*"); len(files) != 0 {
		t.Errorf("a new key was written: %v", files)
	}

	if err := os.WriteFile(path, kept, 0o600); err != nil {
		t.Fatal(err)
	}
	st = open()
	defer func() { _ = st.Close() }()
	if again, err := loadMasterKey(st, path); err != nil || !bytes.Equal(again, key) {
		t.Errorf("with its key file back: %v", err)
	}
}
