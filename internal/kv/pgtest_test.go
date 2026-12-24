package kv

// The PostgreSQL side of the suite: BEACON_TEST_POSTGRES_DSN, when set (CI's postgres service
// container, or a developer's docker run), runs the same storage tests on PostgreSQL. Each test
// gets a database of its own, created before the test and dropped after, so tests never see each
// other's rows the way the SQLite ones never share a file.

import (
	"os"
	"testing"

	"github.com/openlinkos/beacon/internal/testutil/pgtest"
)

// testDatabase is a PostgreSQL database of the test's own; the test is skipped without a server.
func testDatabase(t *testing.T) string {
	t.Helper()
	dsn := pgtest.Database(t)
	if dsn == "" {
		t.Skip("BEACON_TEST_POSTGRES_DSN names the PostgreSQL server this suite also runs on")
	}
	return dsn
}

// openAny is the backend the storage contract runs on: SQLite, or PostgreSQL when the environment
// names one. The CI runs the suite twice, once each way.
func openAny(t *testing.T) SQL {
	t.Helper()
	if os.Getenv("BEACON_TEST_POSTGRES_DSN") != "" {
		db, err := OpenPostgres(PostgresOptions{DSN: testDatabase(t)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	db, _ := openSQLite(t)
	return db
}
