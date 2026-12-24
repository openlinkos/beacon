// Package pgtest gives a test a PostgreSQL database of its own, so that the storage tests, which run on
// SQLite, run on PostgreSQL too when the environment names a server (CI's service container, or one a
// developer runs). It imports none of Beacon's packages: any of them can use it in its tests.
package pgtest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib" // the driver
)

// Database makes an empty database on the server BEACON_TEST_POSTGRES_DSN names, dropped when the test
// ends, and returns the DSN that opens it. It is "" when the environment names none.
func Database(t testing.TB) string {
	t.Helper()
	dsn := os.Getenv("BEACON_TEST_POSTGRES_DSN")
	if dsn == "" {
		return ""
	}
	if _, err := pgx.ParseConfig(dsn); err != nil {
		t.Fatal("BEACON_TEST_POSTGRES_DSN is not a valid DSN")
	}
	raw := make([]byte, 4)
	_, _ = rand.Read(raw)
	name := "beacon_test_" + hex.EncodeToString(raw)
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	run := func(query string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err := admin.ExecContext(ctx, query)
		return err
	}
	if err := run("CREATE DATABASE " + name); err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	t.Cleanup(func() {
		// the pools close asynchronously; FORCE drops through what is still open, but a connection in
		// flight can beat it: try again before giving up
		for range 3 {
			if run("DROP DATABASE "+name+" WITH (FORCE)") == nil {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
	})
	return named(dsn, name)
}

// named is dsn, a URL or key=value pairs, with name as its database.
func named(dsn, name string) string {
	if u, err := url.Parse(dsn); err == nil && u.Scheme != "" && u.Host != "" {
		u.Path = "/" + name
		return u.String()
	}
	for _, k := range []string{"dbname=", "database="} {
		if before, rest, ok := strings.Cut(dsn, k); ok {
			if i := strings.IndexAny(rest, " \t"); i >= 0 {
				return before + k + name + rest[i:]
			}
			return before + k + name
		}
	}
	return dsn + " dbname=" + name
}
