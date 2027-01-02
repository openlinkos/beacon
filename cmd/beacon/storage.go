package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
)

func storagePath(b config.Bootstrap) string {
	if b.StoragePath != "" {
		return b.StoragePath
	}
	return filepath.Join(b.DataDir, "beacon.db")
}

// statementTimeout is how long one PostgreSQL statement may run, and a session wait for a lock or sit
// idle in a transaction, before the server cancels it: one that hangs would hold up every other write.
const statementTimeout = 15 * time.Second

func storeOptions(b config.Bootstrap) store.Options {
	return store.Options{
		Driver:           b.StorageDriver,
		Path:             storagePath(b),
		DSN:              b.PostgresDSN,
		StatementTimeout: statementTimeout,
	}
}

// followCheckpointInterval has the store sign its logs as often as the settings say, now and after each
// change. The settings are in the database, so they are read only once it is open.
func followCheckpointInterval(st *store.Store, mgr *config.Manager) {
	set := func(c *config.Config) { st.SetCheckpointInterval(c.Storage.Audit.CheckpointInterval.D()) }
	mgr.OnChange(set)
	cfg, _ := mgr.Current()
	set(cfg)
}

func openRead(stderr io.Writer, b config.Bootstrap) (*store.Store, bool) {
	if b.StorageDriver == "postgres" {
		st, err := store.OpenReadWith(storeOptions(b))
		if err != nil {
			fmt.Fprintln(stderr, err)
			return nil, false
		}
		return st, true
	}
	path := storagePath(b)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat(filepath.Join(b.DataDir, "status.db")); err == nil {
			fmt.Fprintf(stderr, "no SQL database at %s yet; the service migrates the bbolt file there when it next starts\n", path)
		} else {
			fmt.Fprintf(stderr, "no database at %s\n", path)
		}
		return nil, false
	}
	st, err := store.OpenReadWith(store.Options{Path: path})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return nil, false
	}
	return st, true
}

const auditUsage = "audit verify [-data-dir DIR] [-from-seq N]"

func auditCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "verify" {
		fmt.Fprintln(stderr, auditUsage)
		return 2
	}
	fs := flag.NewFlagSet("audit verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	boot := config.ParseStorageFlags(fs)
	from := fs.Uint64("from-seq", 0, "verify from the checkpoint covering this record (default: all)")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if err := boot.FinalizeStorage(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	st, ok := openRead(stderr, *boot)
	if !ok {
		return 1
	}
	defer func() { _ = st.Close() }()
	audit, signIns := verifyAuditChain(st, *from, stdout), verifySignInChain(st, stdout)
	if res, err := st.VerifySecurityEvents(); err != nil {
		fmt.Fprintf(stdout, "security events chain broken at %d: %v\n", res.BrokenAt, err)
		return 1
	} else if res.Events > 0 {
		fmt.Fprintf(stdout, "security events chain OK: %d records\n", res.Events)
	}
	if !audit || !signIns {
		return 1
	}
	return 0
}

// verifySignInChain says on stdout whether the sign-in log's chain is whole, and reports it.
func verifySignInChain(st *store.Store, stdout io.Writer) bool {
	res, err := st.VerifySignIns()
	if err != nil {
		fmt.Fprintf(stdout, "sign-in chain broken at %d: %v\n", res.BrokenAt, err)
		return false
	}
	fmt.Fprintf(stdout, "sign-in chain OK: %d records\n", res.Events)
	return true
}

// verifyAuditChain says on stdout whether the audit log's chain is whole, from the checkpoint at from on
// when it is above 0, and reports it.
func verifyAuditChain(st *store.Store, from uint64, stdout io.Writer) bool {
	var res store.Result
	var err error
	if from > 0 {
		res, err = st.VerifyAuditSince(from)
	} else {
		res, err = st.VerifyAudit()
	}
	if err != nil {
		fmt.Fprintf(stdout, "audit chain broken at %d: %v\n", res.BrokenAt, err)
		return false
	}
	cps, cpErr := st.AuditCheckpoints()
	last := "none yet"
	if cpErr == nil && len(cps) > 0 {
		last = fmt.Sprintf("%d records, %s", cps[len(cps)-1].Seq, cps[len(cps)-1].Time.Format(time.RFC3339))
	}
	fmt.Fprintf(stdout, "audit chain OK: %d records from %d to %d, %d checkpoints (last covers %s)\n",
		res.Events, res.FirstSeq, res.LastSeq, res.Checkpoints, last)
	if res.Events == 0 && res.Head == "" {
		fmt.Fprintln(stdout, "the audit log is empty")
	}
	return true
}

const storageUsage = "storage check [-data-dir DIR]\n       beacon storage migrate -to postgres [-data-dir DIR] -postgres-dsn-file FILE"

func storageCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "migrate" {
		return storageMigrate(args[1:], stdout, stderr)
	}
	if len(args) == 0 || args[0] != "check" {
		fmt.Fprintln(stderr, storageUsage)
		return 2
	}
	fs := flag.NewFlagSet("storage check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	boot := config.ParseStorageFlags(fs)
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return 2
	}
	if err := boot.FinalizeStorage(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	st, ok := openRead(stderr, *boot)
	if !ok {
		return 1
	}
	defer func() { _ = st.Close() }()
	db := st.Storage()
	failed := false
	say := func(format string, args ...any) { fmt.Fprintf(stdout, format+"\n", args...) }
	say("storage: %s", db.Where())
	health, err := db.Health()
	if err != nil {
		say("integrity: could not check: %v", err)
		failed = true
	} else if health != "ok" {
		say("integrity: %s", strings.ReplaceAll(health, "\n", "; "))
		failed = true
	} else {
		say("integrity: ok")
	}
	if parts, _, err := bucketCounts(db); err != nil {
		say("buckets: could not read: %v", err)
		failed = true
	} else {
		say("buckets: %s", strings.Join(parts, ", "))
	}
	entries, total, err := st.AuditQuery(store.AuditFilter{Limit: 1})
	if err != nil {
		say("audit: could not read: %v", err)
		failed = true
	} else {
		what := "empty"
		if total > 0 {
			what = fmt.Sprintf("%d entries, newest %s", total, entries[0].Time.Format(time.RFC3339))
		}
		say("audit: %s", what)
	}
	if res, err := st.VerifyAudit(); err != nil {
		say("audit chain: broken at %d: %v", res.BrokenAt, err)
		failed = true
	} else {
		say("audit chain: OK, %d records, head %s…", res.Events, shortHash(res.Head))
	}
	if failed {
		return 1
	}
	return 0
}

func storageMigrate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("storage migrate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	boot := config.ParseStorageFlags(fs)
	to := fs.String("to", "", "postgres: the driver to move into")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintln(stderr, storageUsage)
		return 2
	}
	if *to != "postgres" {
		fmt.Fprintln(stderr, storageUsage)
		return 2
	}
	boot.StorageDriver = "postgres"
	if err := boot.FinalizeStorage(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	src := store.Options{Driver: "sqlite", Path: storagePath(*boot)}
	dst := storeOptions(*boot)
	dst.Driver = "postgres"
	done, err := store.MigrateToPostgres(src, dst)
	if err != nil {
		fmt.Fprintf(stderr, "the migration did not complete: %v\n", err)
		return 1
	}
	if !done {
		if _, err := os.Stat(src.Path); errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(stderr, "no SQLite database at %s to move\n", src.Path)
		} else {
			fmt.Fprintln(stderr, "the PostgreSQL database holds something already; nothing was copied")
		}
		return 1
	}
	st, err := store.OpenReadWith(dst)
	if err != nil {
		fmt.Fprintf(stderr, "the database is in place, but reading it back failed: %v\n", err)
		return 1
	}
	defer func() { _ = st.Close() }()
	db := st.Storage()
	_, buckets, err := bucketCounts(db)
	if err != nil {
		fmt.Fprintf(stderr, "the database is in place, but counting what it holds failed: %v\n", err)
		return 1
	}
	entries, _, err := st.AuditQuery(store.AuditFilter{Limit: 1})
	if err != nil {
		fmt.Fprintf(stderr, "the database is in place, but reading its audit log failed: %v\n", err)
		return 1
	}
	what := "empty"
	if len(entries) > 0 {
		what = fmt.Sprintf("newest %s", entries[0].Time.Format(time.RFC3339))
	}
	fmt.Fprintf(stdout, "moved %s into %s: %d entries across the buckets, the audit log %s\n",
		src.Path, db.Where(), buckets, what)
	fmt.Fprintln(stdout, "the SQLite file is kept as it is; start beacon serve with -storage postgres -postgres-dsn-file FILE")
	return 0
}

// bucketCounts is how many entries each bucket of the database holds, as "NAME COUNT", and all of them.
func bucketCounts(db kv.SQL) (parts []string, total int, err error) {
	names, err := db.Buckets(context.Background())
	if err != nil {
		return nil, 0, err
	}
	err = db.View(func(tx kv.Tx) error {
		for _, name := range names {
			if n := tx.Count([]byte(name)); n > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", name, n))
				total += n
			}
		}
		return nil
	})
	return parts, total, err
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}
