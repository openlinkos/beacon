package quick

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

func TestMain(m *testing.M) { Main(m) }

// TestStore: a copied store holds what a first start makes, and what is written to one is not in the next.
func TestStore(t *testing.T) {
	held := func(st *store.Store) (keys []string) {
		t.Helper()
		rows, err := st.Storage().Handle().Query("SELECT bucket, k FROM kv ORDER BY bucket, k")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var bucket, k string
			if err := rows.Scan(&bucket, &k); err != nil {
				t.Fatal(err)
			}
			keys = append(keys, bucket+"/"+k)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return keys
	}
	first, err := store.Open(filepath.Join(t.TempDir(), "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	want := held(first)
	if len(want) == 0 {
		t.Fatal("a first start stored nothing")
	}
	for range 2 {
		st, path := Store(t)
		if got := held(st); !slices.Equal(got, want) {
			t.Errorf("a copied store holds %q, a first start %q", got, want)
		}
		if _, err := os.Stat(path); err != nil {
			t.Error(err)
		}
		if err := st.Audit(store.AuditEntry{Actor: "alice", Action: "ack"}); err != nil {
			t.Fatal(err)
		}
		if err := st.PutMachine(store.Machine{Name: "box", Address: "box.example.com:22", User: "beacon"}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestOnlyTestsSkipTheDisk: nothing but the tests makes hashing cheap or stops waiting for the disk. That the
// product waits where nobody says otherwise is TestSQLiteOptions's in internal/kv and TestAfterCommitFsyncs's in
// internal/signedhead, neither of which is ever told to skip it.
func TestOnlyTestsSkipTheDisk(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	comment := regexp.MustCompile(`(?m)//.*$`)
	skips := regexp.MustCompile(`.*(\bSkipDisk\b|\bPasswordParams\s*=|/internal/testutil/quick").*`)
	allowed := map[string]string{
		"internal/kv/sqlite.go":         `func SkipDisk() { synchronous = "OFF" }`,
		"internal/signedhead/anchor.go": "func SkipDisk() {",
		"internal/store/accounts.go":    "var PasswordParams = Argon2Params{Time: 3, Memory: 64 * 1024, Threads: 4}",
	}
	read := 0
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if strings.HasPrefix(rel, "internal/testutil/") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			read++
			for _, line := range skips.FindAllString(comment.ReplaceAllString(string(src), ""), -1) {
				if line = strings.TrimSpace(line); line != allowed[rel] {
					t.Errorf("%s has %q, which is for tests", rel, line)
				}
				delete(allowed, rel) // once
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if read < 100 || len(allowed) != 0 {
		t.Fatalf("read %d files of the product, not finding what stands in %v", read, allowed)
	}
}
