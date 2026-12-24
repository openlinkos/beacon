package testutil

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite" // the store's own driver
)

// FullDisk makes the database at path refuse every write of the store's keys and values, as a full disk
// does; what it answers makes room again.
func FullDisk(t *testing.T, path string) (room func()) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=busy_timeout(10000)") // a running Beacon writes too
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	each := func(format func(op string) string) {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			if _, err := db.Exec(format(op)); err != nil {
				t.Fatal(err)
			}
		}
	}
	each(func(op string) string {
		return "CREATE TRIGGER full_" + op + " BEFORE " + op + " ON kv BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END"
	})
	return func() { each(func(op string) string { return "DROP TRIGGER full_" + op }) }
}
