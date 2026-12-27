package api

import (
	"net/http"
	"testing"
)

// TestDatabaseEngineRoutes: SQL Server, MongoDB and Redis databases are added through the API with their
// engines' ports; MongoDB's auth source is shown and changed; a Redis database is a number.
func TestDatabaseEngineRoutes(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	writer := e.Token(t, "writer", "status:read", "machines:write")
	for _, d := range []struct{ body, address string }{
		{`{"name":"mssql","engine":"sqlserver","address":"mssql.example.com","accounts":[{"name":"ro"}]}`, "mssql.example.com:1433"},
		{`{"name":"docs","engine":"mongodb","address":"docs.example.com","auth_source":"users","accounts":[{"name":"ro"}]}`, "docs.example.com:27017"},
		{`{"name":"cache","engine":"redis","address":"cache.example.com","default_database":"2","accounts":[{"name":"ro"}]}`, "cache.example.com:6379"},
	} {
		if code, out := c.do(http.MethodPost, "/api/v1/databases", writer, d.body); code != 201 || out["address"] != d.address {
			t.Errorf("%s: %d %v", d.body, code, out)
		}
	}
	if code, out := c.do(http.MethodGet, "/api/v1/databases/docs", writer, ""); code != 200 || out["auth_source"] != "users" || out["engine"] != "mongodb" {
		t.Errorf("docs: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPatch, "/api/v1/databases/docs", writer, `{"auth_source":"admin"}`); code != 200 || out["auth_source"] != "admin" {
		t.Errorf("a new auth source: %d %v", code, out)
	}
	for _, bad := range []string{
		`{"name":"cache2","engine":"redis","address":"cache.example.com","default_database":"orders","accounts":[{"name":"ro"}]}`,
		`{"name":"mssql2","engine":"sqlserver","address":"mssql.example.com","auth_source":"admin","accounts":[{"name":"ro"}]}`,
	} {
		if code, out := c.do(http.MethodPost, "/api/v1/databases", writer, bad); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", bad, code, out)
		}
	}
}
