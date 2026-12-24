package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"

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
	for _, name := range []string{"alice", "bob", "carol"} {
		if err := st.RecordSignIn(store.SignIn{Username: name, Kind: "console", Method: "password", Result: store.SignInSuccess}); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.Close()

	verify := func(wantCode int, want ...string) {
		t.Helper()
		var out, errb bytes.Buffer
		code := run([]string{"audit", "verify", "-data-dir", dataDir}, &out, &errb)
		if code != wantCode {
			t.Errorf("exit %d: %s %s", code, out.String(), errb.String())
		}
		for _, w := range want {
			if !strings.Contains(out.String(), w) {
				t.Errorf("no %q in:\n%s%s", w, out.String(), errb.String())
			}
		}
	}
	change := func(query string) {
		t.Helper()
		db, err := kv.OpenSQLite(kv.SQLiteOptions{Path: dbPath})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if _, err := db.WriteHandle().Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	verify(0, "audit chain OK: 5 records", "sign-in chain OK: 3 records")
	change(`UPDATE sign_ins SET actor = 'mallory' WHERE seq = 2`)
	verify(1, "audit chain OK: 5 records", "sign-in chain broken at 2")
	change(`UPDATE sign_ins SET actor = 'bob' WHERE seq = 2`)
	change(`UPDATE audit_events SET detail = 'not what happened' WHERE seq = 2`)
	verify(1, "audit chain broken at 2", "sign-in chain OK: 3 records")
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

// The service asks PostgreSQL to end a statement that hangs, and a session that waits for a lock or sits
// idle in a transaction, when it opens the database: a stand-in for the server reads what it asks for.
func TestPostgresSessionsAreBounded(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	asked := make(chan map[string]string, 1)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
			msg, _ := pgproto3.NewBackend(conn, conn).ReceiveStartupMessage()
			if m, ok := msg.(*pgproto3.StartupMessage); ok {
				select {
				case asked <- m.Parameters:
				default:
				}
			}
			_ = conn.Close()
		}
	}()
	dir := t.TempDir()
	dsn := filepath.Join(dir, "dsn")
	if err := os.WriteFile(dsn, []byte("postgres://beacon@"+ln.Addr().String()+"/beacon?sslmode=disable"), 0o600); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if code := serve([]string{"-data-dir", dir, "-storage", "postgres", "-postgres-dsn-file", dsn}, &log); code != 1 {
		t.Fatalf("exit %d: %s", code, log.String())
	}
	select {
	case got := <-asked:
		for _, name := range []string{"statement_timeout", "lock_timeout", "idle_in_transaction_session_timeout"} {
			if got[name] != "15000" {
				t.Errorf("%s is %q, want 15000", name, got[name])
			}
		}
	default:
		t.Fatalf("the service never reached the server: %s", log.String())
	}
}

// How often the operation log is signed is a setting: the one stored counts from the start, and a change
// of it from then on.
func TestCheckpointIntervalFollowsTheSettings(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	now := time.Now()
	st.SetClock(func() time.Time { return now })
	open := func() *config.Manager {
		mgr, err := config.OpenManager(st, bytes.Repeat([]byte{0x5a}, 32), config.Seed{PublicURL: "https://beacon.example.com"})
		if err != nil {
			t.Fatal(err)
		}
		return mgr
	}
	set := func(mgr *config.Manager, every time.Duration) {
		c, _ := mgr.Current()
		next := *c
		next.Storage.Audit.CheckpointInterval = config.Duration(every)
		if _, _, err := mgr.Update(context.Background(), "alice", "console", config.SettingsInput{Settings: &next}); err != nil {
			t.Fatal(err)
		}
	}
	signedAfter := func(d time.Duration) bool {
		if _, err := st.CheckpointAudit(); err != nil {
			t.Fatal(err)
		}
		before, err := st.AuditCheckpoints()
		if err != nil {
			t.Fatal(err)
		}
		now = now.Add(d)
		if err := st.Audit(store.AuditEntry{Actor: "alice", Action: "ack"}); err != nil {
			t.Fatal(err)
		}
		after, err := st.AuditCheckpoints()
		if err != nil {
			t.Fatal(err)
		}
		return len(after) > len(before)
	}
	set(open(), time.Hour)

	mgr := open()
	followCheckpointInterval(st, mgr)
	if signedAfter(30*time.Minute) || !signedAfter(time.Hour) {
		t.Error("the interval stored before the start does not count")
	}
	set(mgr, 5*time.Minute)
	if signedAfter(4*time.Minute) || !signedAfter(5*time.Minute) {
		t.Error("the interval changed while the service runs does not count")
	}
}
