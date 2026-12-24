package pgtest

import "testing"

func TestNamed(t *testing.T) {
	for dsn, want := range map[string]string{
		"postgres://u:p@db.example.com:5432/postgres?sslmode=disable": "postgres://u:p@db.example.com:5432/mine?sslmode=disable",
		"host=db.example.com dbname=postgres user=u":                  "host=db.example.com dbname=mine user=u",
		"host=db.example.com database=postgres":                       "host=db.example.com database=mine",
		"host=db.example.com user=u":                                  "host=db.example.com user=u dbname=mine",
	} {
		if got := named(dsn, "mine"); got != want {
			t.Errorf("%s: %s", dsn, got)
		}
	}
}
