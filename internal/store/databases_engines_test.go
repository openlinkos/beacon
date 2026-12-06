package store

import (
	"errors"
	"strings"
	"testing"
)

// TestDatabaseEngines: SQL Server, MongoDB and Redis are databases too, each with its port; a Redis
// database is a number, and only MongoDB has an auth source, whose change keeps the logins.
func TestDatabaseEngines(t *testing.T) {
	s, _ := openTest(t)
	withLoginKey(t, s)
	owner(t, s, "alice")
	accounts := []DatabaseAccount{{Name: "ro"}}
	for engine, port := range map[string]string{DatabaseSQLServer: "1433", DatabaseMongoDB: "27017", DatabaseRedis: "6379"} {
		if addr, err := DatabaseAddress(engine, "db.example.com"); err != nil || addr != "db.example.com:"+port {
			t.Errorf("%s: %q %v", engine, addr, err)
		}
	}
	for _, bad := range []Database{
		{Name: "cache", Engine: DatabaseRedis, Address: "cache.example.com:6379", Default: "orders", Accounts: accounts},
		{Name: "cache", Engine: DatabaseRedis, Address: "cache.example.com:6379", Default: "-1", Accounts: accounts},
		{Name: "cache", Engine: DatabaseRedis, Address: "cache.example.com:6379", AuthSource: "admin", Accounts: accounts},
		{Name: "docs", Engine: DatabaseMongoDB, Address: "docs.example.com:27017", AuthSource: "a.b", Accounts: accounts},
	} {
		if _, _, err := s.AddDatabase(bad, false, "alice", "api", nil); !errors.Is(err, ErrBadDatabase) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if _, _, err := s.AddDatabase(Database{Name: "cache", Engine: DatabaseRedis, Address: "cache.example.com:6379", Default: "2", Accounts: accounts},
		false, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddDatabase(Database{Name: "docs", Engine: DatabaseMongoDB, Address: "docs.example.com:27017", AuthSource: "users",
		Accounts: accounts}, false, "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	user, pw := "docs_ro", "pw"
	if _, err := s.PutDatabaseLogin("docs", "ro", DatabaseLoginChange{User: &user, Password: &pw}, nil, nil); err != nil {
		t.Fatal(err)
	}
	_, d, err := s.UpdateDatabase("docs", 0, "alice", "api", func(d *Database) error { d.AuthSource = "admin"; return nil }, nil)
	if err != nil || d.AuthSource != "admin" || len(d.Accounts[0].Sealed) == 0 {
		t.Fatalf("a new auth source: %+v %v", d, err)
	}
	if !strings.Contains(DatabaseSummary(d), "auth source admin") {
		t.Errorf("summary: %s", DatabaseSummary(d))
	}
}
