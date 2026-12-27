package kv

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func openSQLite(t *testing.T) (*SQLite, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "beacon.db")
	db, err := OpenSQLite(SQLiteOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, path
}

func keys(tx Tx, bucket string, r Range) []string {
	var out []string
	tx.Range([]byte(bucket), r, func(k, v []byte) bool {
		out = append(out, string(k))
		return true
	})
	return out
}

func TestPutGetDelete(t *testing.T) {
	db := openAny(t)
	if err := db.Update(func(tx Tx) error {
		if err := tx.Put([]byte("b"), []byte("k1"), []byte("v1")); err != nil {
			return err
		}
		return tx.Put([]byte("b"), []byte("k2"), []byte("v2"))
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.View(func(tx Tx) error {
		if v := tx.Get([]byte("b"), []byte("k1")); !bytes.Equal(v, []byte("v1")) {
			t.Errorf("Get k1: %q", v)
		}
		if v := tx.Get([]byte("b"), []byte("missing")); v != nil {
			t.Errorf("Get missing: %q", v)
		}
		if v := tx.Get([]byte("nobucket"), []byte("k1")); v != nil {
			t.Errorf("Get from a bucket never written: %q", v)
		}
		if n := tx.Count([]byte("b")); n != 2 {
			t.Errorf("Count: %d", n)
		}
		if n := tx.Count([]byte("nobucket")); n != 0 {
			t.Errorf("Count of nothing: %d", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Update(func(tx Tx) error { return tx.Delete([]byte("b"), []byte("k1")) }); err != nil {
		t.Fatal(err)
	}
	_ = db.View(func(tx Tx) error {
		if v := tx.Get([]byte("b"), []byte("k1")); v != nil {
			t.Errorf("deleted key still there: %q", v)
		}
		if n := tx.Count([]byte("b")); n != 1 {
			t.Errorf("Count after delete: %d", n)
		}
		return nil
	})
	// deleting a key that is not there is not an error
	if err := db.Update(func(tx Tx) error { return tx.Delete([]byte("b"), []byte("nope")) }); err != nil {
		t.Fatal(err)
	}
}

func TestRange(t *testing.T) {
	db := openAny(t)
	err := db.Update(func(tx Tx) error {
		for _, k := range []string{"a", "ab", "abc", "b", "z", ""} { // includes the empty key
			if err := tx.Put([]byte("b"), []byte(k), []byte("v")); err != nil {
				return err
			}
		}
		return tx.Put([]byte("other"), []byte("a"), []byte("v"))
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = db.View(func(tx Tx) error {
		if got, want := keys(tx, "b", Range{}), []string{"", "a", "ab", "abc", "b", "z"}; !slices.Equal(got, want) {
			t.Errorf("whole bucket in key order: %q", got)
		}
		if got, want := keys(tx, "b", Range{Reverse: true}), []string{"z", "b", "abc", "ab", "a", ""}; !slices.Equal(got, want) {
			t.Errorf("whole bucket reversed: %q", got)
		}
		if got, want := keys(tx, "b", Range{Prefix: []byte("a")}), []string{"a", "ab", "abc"}; !slices.Equal(got, want) {
			t.Errorf("prefix: %q", got)
		}
		if got, want := keys(tx, "b", Range{Prefix: []byte("a"), Reverse: true}), []string{"abc", "ab", "a"}; !slices.Equal(got, want) {
			t.Errorf("prefix reversed: %q", got)
		}
		if got, want := keys(tx, "b", Range{Start: []byte("ab")}), []string{"ab", "abc", "b", "z"}; !slices.Equal(got, want) {
			t.Errorf("start: %q", got)
		}
		// reverse from a start begins at the last key before it, and never at it
		if got, want := keys(tx, "b", Range{Start: []byte("ab"), Reverse: true}), []string{"a", ""}; !slices.Equal(got, want) {
			t.Errorf("reverse start: %q", got)
		}
		if got, want := keys(tx, "b", Range{Start: []byte("zz"), Reverse: true}), []string{"z", "b", "abc", "ab", "a", ""}; !slices.Equal(got, want) {
			t.Errorf("reverse start past the end: %q", got)
		}
		if got, want := keys(tx, "b", Range{Prefix: []byte("a"), Start: []byte("ab")}), []string{"ab", "abc"}; !slices.Equal(got, want) {
			t.Errorf("prefix and start: %q", got)
		}
		// the prefix ends the walk when it falls out, in either direction
		var n int
		tx.Range([]byte("b"), Range{Prefix: []byte("a"), Reverse: true}, func(k, v []byte) bool {
			n++
			return true
		})
		if n != 3 {
			t.Errorf("prefix reversed walked %d", n)
		}
		// a callback can stop the walk
		var first string
		tx.Range([]byte("b"), Range{}, func(k, v []byte) bool { first = string(k); return false })
		if first != "" {
			t.Errorf("stop at once: %q", first)
		}
		if got := keys(tx, "never", Range{}); got != nil {
			t.Errorf("a bucket never written: %q", got)
		}
		return nil
	})
	// the value is what was put, byte for byte
	_ = db.Update(func(tx Tx) error {
		raw := []byte{0, 1, 2, 0xFF, 0xFE, 'x'}
		if err := tx.Put([]byte("raw"), []byte("k"), raw); err != nil {
			return err
		}
		if v := tx.Get([]byte("raw"), []byte("k")); !bytes.Equal(v, raw) {
			t.Errorf("binary value: %x", v)
		}
		return nil
	})
}

func TestSequence(t *testing.T) {
	db := openAny(t)
	var first, second uint64
	err := db.Update(func(tx Tx) error {
		var err error
		if first, err = tx.NextSequence([]byte("b")); err != nil {
			return err
		}
		second, err = tx.NextSequence([]byte("b"))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if first != 1 || second != 2 {
		t.Fatalf("NextSequence: %d %d", first, second)
	}
	// a rolled-back Update does not consume a number
	_ = db.Update(func(tx Tx) error {
		if _, err := tx.NextSequence([]byte("b")); err != nil {
			return err
		}
		return errors.New("roll back")
	})
	var third uint64
	if err := db.Update(func(tx Tx) error {
		var err error
		third, err = tx.NextSequence([]byte("b"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if third != 3 {
		t.Fatalf("after a rollback: %d", third)
	}
	_ = db.View(func(tx Tx) error {
		if s := tx.Sequence([]byte("b")); s != 3 {
			t.Errorf("Sequence: %d", s)
		}
		if s := tx.Sequence([]byte("never")); s != 0 {
			t.Errorf("Sequence of nothing: %d", s)
		}
		if _, err := tx.NextSequence([]byte("b")); err == nil {
			t.Error("NextSequence in a View should fail")
		}
		return nil
	})
	// the sequence survives a restart
	path := filepath.Join(t.TempDir(), "beacon.db")
	db2, err := OpenSQLite(SQLiteOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if err := db2.Update(func(tx Tx) error {
		if _, err := tx.NextSequence([]byte("c")); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_ = db2.Close()
	db3, err := OpenSQLite(SQLiteOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db3.Close()
	_ = db3.View(func(tx Tx) error {
		if s := tx.Sequence([]byte("c")); s != 1 {
			t.Errorf("Sequence after reopen: %d", s)
		}
		return nil
	})
}

func TestCompareAndSwap(t *testing.T) {
	db := openAny(t)
	err := db.Update(func(tx Tx) error {
		if err := tx.CompareAndSwap([]byte("b"), []byte("k"), nil, []byte("v1")); err != nil {
			return err
		}
		if err := tx.CompareAndSwap([]byte("b"), []byte("k"), []byte("v1"), []byte("v2")); err != nil {
			return err
		}
		if err := tx.CompareAndSwap([]byte("b"), []byte("missing"), nil, []byte("v")); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ old, value []byte }{
		{[]byte("v1"), []byte("v3")}, // the value moved on
		{nil, []byte("v3")},          // the key exists now
	} {
		err := db.Update(func(tx Tx) error { return tx.CompareAndSwap([]byte("b"), []byte("k"), c.old, c.value) })
		if !errors.Is(err, ErrCompareFailed) {
			t.Errorf("CAS with old %q: %v", c.old, err)
		}
	}
	// a failed insert-CAS must not abort the transaction: later Gets still see the row
	err = db.Update(func(tx Tx) error {
		if err := tx.CompareAndSwap([]byte("b"), []byte("k"), nil, []byte("v3")); !errors.Is(err, ErrCompareFailed) {
			t.Errorf("CAS insert on an existing key: %v", err)
		}
		if v := tx.Get([]byte("b"), []byte("k")); !bytes.Equal(v, []byte("v2")) {
			t.Errorf("Get after a failed CAS insert: %q (nil means the transaction was aborted)", v)
		}
		return ErrCompareFailed
	})
	if !errors.Is(err, ErrCompareFailed) {
		t.Errorf("the failed CAS insert: %v", err)
	}
	// the failed swaps changed nothing
	_ = db.View(func(tx Tx) error {
		if v := tx.Get([]byte("b"), []byte("k")); !bytes.Equal(v, []byte("v2")) {
			t.Errorf("after failed swaps: %q", v)
		}
		return nil
	})
	// swapping in nil deletes (on its own: a failed operation takes its whole transaction with it)
	if err := db.Update(func(tx Tx) error {
		return tx.CompareAndSwap([]byte("b"), []byte("k"), []byte("v2"), nil)
	}); err != nil {
		t.Fatal(err)
	}
	// a swap on a missing key with an expectation fails
	if err := db.Update(func(tx Tx) error {
		return tx.CompareAndSwap([]byte("b"), []byte("gone"), []byte("was"), []byte("v"))
	}); !errors.Is(err, ErrCompareFailed) {
		t.Fatalf("CAS on a missing key: %v", err)
	}
	_ = db.View(func(tx Tx) error {
		if v := tx.Get([]byte("b"), []byte("k")); v != nil {
			t.Errorf("CAS delete left %q", v)
		}
		return nil
	})
}

func TestUpdateRollsBack(t *testing.T) {
	db := openAny(t)
	err := db.Update(func(tx Tx) error {
		if err := tx.Put([]byte("b"), []byte("k"), []byte("v")); err != nil {
			return err
		}
		return errors.New("no")
	})
	if err == nil {
		t.Fatal("the error should come back")
	}
	_ = db.View(func(tx Tx) error {
		if v := tx.Get([]byte("b"), []byte("k")); v != nil {
			t.Errorf("a rolled-back write left %q", v)
		}
		return nil
	})
}

// A panic in a transaction ends it: the server recovers one in a request, and Beacon goes on with the same
// connections, of which only one writes.
func TestAPanicEndsItsTransaction(t *testing.T) {
	db := openAny(t)
	put := func(k string) func(Tx) error {
		return func(tx Tx) error { return tx.Put([]byte("b"), []byte(k), []byte("v")) }
	}
	for what, run := range map[string]func(fn func(Tx)) error{
		"view":        func(fn func(Tx)) error { return db.View(func(tx Tx) error { fn(tx); return nil }) },
		"update":      func(fn func(Tx)) error { return db.Update(func(tx Tx) error { fn(tx); return nil }) },
		"update both": func(fn func(Tx)) error { return db.UpdateBoth(func(tx Tx, _ *sql.Tx) error { fn(tx); return nil }) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: the panic did not come through", what)
				}
			}()
			_ = run(func(tx Tx) {
				if what != "view" {
					if err := put("half " + what)(tx); err != nil {
						t.Error(err)
					}
				}
				panic("in the middle")
			})
		}()
		for limit := time.Now().Add(10 * time.Second); db.Handle().Stats().InUse+db.WriteHandle().Stats().InUse > 0; time.Sleep(time.Millisecond) {
			if time.Now().After(limit) { // PostgreSQL's let go on their own, a moment later
				t.Fatalf("%s: a connection is still held, and the next write would wait for ever", what)
			}
		}
		if err := db.Update(put("after " + what)); err != nil {
			t.Fatalf("%s: a write after it: %v", what, err)
		}
	}
	_ = db.View(func(tx Tx) error {
		if got := keys(tx, "b", Range{}); !slices.Equal(got, []string{"after update", "after update both", "after view"}) {
			t.Errorf("written: %q", got)
		}
		return nil
	})
}

// TestSQLiteLocked: a second open of a locked database fails with ErrLocked, and reads still work
// on a handle that was open read-only — the write lock is one process's, not the file's.
func TestSQLiteLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "beacon.db")
	db, err := OpenSQLite(SQLiteOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	start := time.Now()
	if _, err := OpenSQLite(SQLiteOptions{Path: path}); !errors.Is(err, ErrLocked) {
		t.Fatalf("second open: %v", err)
	}
	if d := time.Since(start); d > 10*time.Second { // the wait for a lock of SQLite's own is 15
		t.Errorf("the lock took %s to refuse; it should not wait", d)
	}
	// a read-only handle can read while the writer holds the lock
	ro, err := OpenSQLite(SQLiteOptions{Path: path, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if err := ro.View(func(tx Tx) error {
		if n := tx.Count([]byte("kv")); n != 0 { // the kv table itself, not a bucket
			t.Errorf("kv rows: %d", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := ro.Update(func(tx Tx) error { return tx.Put([]byte("b"), []byte("k"), []byte("v")) }); err == nil {
		t.Error("an Update on a read-only handle should fail")
	}
}

// TestWritesAfterLock: the process that holds the lock keeps writing, and its transactions
// serialise.
func TestWritesAfterLock(t *testing.T) {
	db := openAny(t)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := db.Update(func(tx Tx) error {
				return tx.Put([]byte("b"), []byte(fmt.Sprintf("k%d", i)), []byte("v"))
			})
			if err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	_ = db.View(func(tx Tx) error {
		if n := tx.Count([]byte("b")); n != 8 {
			t.Errorf("writes: %d", n)
		}
		return nil
	})
}

func TestSQLiteReadOnlyMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nope.db")
	if _, err := OpenSQLite(SQLiteOptions{Path: path, ReadOnly: true}); err == nil {
		t.Fatal("a missing database should not open read-only")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the read-only open created the file")
	}
}

func TestSQLiteOptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "beacon.db")
	db, err := OpenSQLite(SQLiteOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if m := db.JournalMode(); m != "wal" {
		t.Errorf("journal mode: %s", m)
	}
	log, err := sql.Open("sqlite", db.log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	for what, c := range map[string]*sql.DB{"the writer": db.WriteHandle(), "what empties the log": log} {
		var full int
		if err := c.QueryRow("PRAGMA synchronous").Scan(&full); err != nil || full != 2 {
			t.Errorf("synchronous of %s: %d, want 2 (FULL): %v", what, full, err)
		}
	}
	if _, err := OpenSQLite(SQLiteOptions{}); err == nil {
		t.Error("no path should fail")
	}
}

func TestSQLiteEmptyValue(t *testing.T) {
	db, _ := openSQLite(t)
	if err := db.Update(func(tx Tx) error {
		if err := tx.Put([]byte("b"), []byte("empty"), []byte{}); err != nil {
			return err
		}
		return tx.Put([]byte("b"), []byte("nil"), nil)
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.View(func(tx Tx) error {
		for _, k := range []string{"empty", "nil"} {
			v := tx.Get([]byte("b"), []byte(k))
			if v == nil {
				t.Errorf("Get %s: nil, want an empty slice", k)
			} else if len(v) != 0 {
				t.Errorf("Get %s: %q", k, v)
			}
		}
		if v := tx.Get([]byte("b"), []byte("missing")); v != nil {
			t.Errorf("missing: %q", v)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteReadErrorFailsTheTransaction(t *testing.T) {
	db, _ := openSQLite(t)
	if err := db.Update(func(tx Tx) error {
		return tx.Put([]byte("b"), []byte("k"), []byte("v"))
	}); err != nil {
		t.Fatal(err)
	}
	// The table is renamed so Get fails, then renamed back so Put could succeed if the
	// transaction were still treated as healthy. The callback returns nil: Update must still
	// fail from the read, and the Put must not commit.
	err := db.Update(func(tx Tx) error {
		st := tx.(*sqliteTx)
		if _, err := st.tx.Exec("ALTER TABLE kv RENAME TO kv_hidden"); err != nil {
			t.Fatal(err)
		}
		if v := tx.Get([]byte("b"), []byte("k")); v != nil {
			t.Errorf("Get after a failed read: %q", v)
		}
		if _, err := st.tx.Exec("ALTER TABLE kv_hidden RENAME TO kv"); err != nil {
			t.Fatal(err)
		}
		_ = tx.Put([]byte("b"), []byte("k2"), []byte("v2"))
		return nil
	})
	if err == nil {
		t.Fatal("Update should return the read error")
	}
	if err := db.View(func(tx Tx) error {
		if v := tx.Get([]byte("b"), []byte("k2")); v != nil {
			t.Errorf("a write after a failed read was kept: %q", v)
		}
		if v := tx.Get([]byte("b"), []byte("k")); !bytes.Equal(v, []byte("v")) {
			t.Errorf("the earlier value: %q", v)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteMkdir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "dir", "beacon.db")
	db, err := OpenSQLite(SQLiteOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Update(func(tx Tx) error {
		return tx.Put([]byte("b"), []byte("k"), []byte("v"))
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteBusyTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "beacon.db")
	db, err := OpenSQLite(SQLiteOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for name, h := range map[string]*sql.DB{"reading": db.Handle(), "writing": db.WriteHandle()} {
		var ms int
		if err := h.QueryRow("PRAGMA busy_timeout").Scan(&ms); err != nil {
			t.Fatal(err)
		}
		if ms != 15000 {
			t.Errorf("busy_timeout while %s: %d, want 15000", name, ms)
		}
	}
}

// TestSQLiteOwnerOnly: the database and its side files are the owner's alone, as the bbolt file
// was, whether SQLite creates the database or an earlier version left it wider.
func TestSQLiteOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permission bits on Windows")
	}
	dir := t.TempDir()
	check := func(path string) {
		t.Helper()
		db, err := OpenSQLite(SQLiteOptions{Path: path})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.Update(func(tx Tx) error { return tx.Put([]byte("b"), []byte("k"), []byte("v")) }); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{path, path + "-wal", path + "-shm"} {
			fi, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if mode := fi.Mode().Perm(); mode != 0o600 {
				t.Errorf("%s: mode %o, want 600", filepath.Base(p), mode)
			}
		}
	}
	check(filepath.Join(dir, "new.db"))

	old := filepath.Join(dir, "old.db")
	check(old)
	for _, p := range []string{old, old + "-wal", old + "-shm"} {
		if err := os.Chmod(p, 0o644); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	check(old)
}

// TestSQLiteDeletedIsGone: what is deleted or replaced leaves nothing in the database's file, and nothing
// in its log once that is emptied; writes go on meanwhile, and a view that still reads what was before
// puts it off without holding them up.
func TestSQLiteDeletedIsGone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	db, err := OpenSQLite(SQLiteOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	// keys in order, as those of records are: rows put in between others are moved from page to page, and
	// SQLite can leave a copy of one in the unused part of a page, which only VACUUM clears
	b, key := []byte("b"), func(i int) []byte { return fmt.Appendf(nil, "%05d", i) }
	long := strings.Repeat("a password, ", 2000) // over several pages
	write := func(fn func(tx Tx) error) {
		t.Helper()
		if err := db.Update(fn); err != nil {
			t.Fatal(err)
		}
	}
	write(func(tx Tx) error {
		for i := range 5000 {
			v := fmt.Sprintf("password %05d of a row", i)
			if i%1000 == 0 {
				v = long + v
			}
			if err := tx.Put(b, key(i), []byte(v)); err != nil {
				return err
			}
		}
		return nil
	})
	held := func() (n int) {
		for _, side := range []string{"", "-wal"} {
			data, err := os.ReadFile(path + side)
			if err != nil {
				t.Fatal(err)
			}
			n += bytes.Count(data, []byte("password"))
		}
		return n
	}
	if done, err := db.EmptyLog(t.Context()); err != nil || !done || held() < 5000 {
		t.Fatalf("filled: %v %v, held %d times", done, err, held())
	}
	write(func(tx Tx) error {
		for i := range 5000 {
			var err error
			if i%3 == 0 {
				err = tx.Put(b, key(i), []byte("replaced"))
			} else {
				err = tx.Delete(b, key(i))
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	// as many views as there are connections to read with: EmptyLog waits for none of them
	read := make(chan struct{})
	var reading, view sync.WaitGroup
	for range readConns() {
		reading.Add(1)
		view.Go(func() {
			_ = db.View(func(tx Tx) error {
				_ = tx.Get(b, key(0))
				reading.Done()
				<-read
				return nil
			})
		})
	}
	reading.Wait()
	write(func(tx Tx) error { return tx.Put(b, []byte("after"), []byte("the view began")) })
	stop, slowest, writes := make(chan struct{}), time.Duration(0), 0
	var writer sync.WaitGroup
	writer.Go(func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
			began := time.Now()
			if err := db.Update(func(tx Tx) error { return tx.Put(b, []byte("meanwhile"), []byte("x")) }); err != nil {
				t.Errorf("a write meanwhile: %v", err)
				return
			}
			slowest = max(slowest, time.Since(began))
			writes++
		}
	})
	done, err := db.EmptyLog(t.Context())
	close(stop)
	writer.Wait()
	if done || err != nil {
		t.Errorf("emptied with a view open: %v %v", done, err)
	}
	if writes < emptyLogTries/2 || slowest > 10*time.Second { // it pauses between its tries, and holds the lock for none of them
		t.Errorf("%d writes went on meanwhile, one after %v", writes, slowest)
	}
	log, err := sql.Open("sqlite", db.log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	var ms int
	if err := log.QueryRow("PRAGMA busy_timeout").Scan(&ms); err != nil || ms > 100 {
		t.Errorf("one of its tries may hold a write up for %d ms: %v", ms, err)
	}
	close(read)
	view.Wait()
	if done, err := db.EmptyLog(t.Context()); err != nil || !done {
		t.Fatalf("after the view: %v %v", done, err)
	}
	if n := held(); n != 0 {
		t.Errorf("the files still hold what was deleted, %d times", n)
	}
	if fi, err := os.Stat(path + "-wal"); err != nil || fi.Size() != 0 {
		t.Errorf("the log: %v %v", fi, err)
	}
}
