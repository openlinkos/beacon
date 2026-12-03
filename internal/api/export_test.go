package api

import (
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// get reads path with token and the Accept header accept, and returns the answer whole.
func (c client) get(path, token, accept string) (*http.Response, string) {
	c.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, c.srv.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := c.srv.Client().Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

// readCSV parses an export, failing the test when it is not CSV.
func readCSV(t *testing.T, resp *http.Response, body string) [][]string {
	t.Helper()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/csv") ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("not a CSV file: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatalf("%v: %q", err, body)
	}
	return rows
}

// TestExportAuditAndSignIns: the audit log and the sign-in log as CSV files, with the filters of their
// lists, up to a limit that the headers say cut the file; a cell a spreadsheet would run as a formula
// starts with a quote.
func TestExportAuditAndSignIns(t *testing.T) {
	e, c := setup(t)
	read := e.Token(t, "reader", "status:read")
	for _, a := range []store.AuditEntry{
		{Actor: "alice", Via: "console", Action: "note", Target: "web", Detail: `=HYPERLINK("http://example.com","x")`},
		{Actor: "alice", Via: "console", Action: "note", Target: "web", Detail: "+1, said \"bob\"\non two lines"},
		{Actor: "bob", Via: "api", Action: "ack", Target: "db", Detail: "-2"},
		{Actor: "@bob", Via: "api", Action: "ack", Target: "db", Detail: "fine"},
	} {
		if err := e.Store.Audit(a); err != nil {
			t.Fatal(err)
		}
	}
	resp, body := c.get("/api/v1/audit?format=csv&actor=alice", read, "")
	rows := readCSV(t, resp, body)
	if strings.Join(rows[0], ",") != "time,actor,via,action,target,detail" || len(rows) != 3 {
		t.Fatalf("the rows: %q", rows)
	}
	if rows[1][5] != "'+1, said \"bob\"\non two lines" || rows[2][5] != `'=HYPERLINK("http://example.com","x")` {
		t.Errorf("formulas: %q", rows)
	}
	if resp.Header.Get("X-Export-Rows") != "2" || resp.Header.Get("X-Total-Count") != "2" || resp.Header.Get("X-Export-Truncated") != "false" {
		t.Errorf("the headers: %v", resp.Header)
	}
	resp, body = c.get("/api/v1/audit?limit=1", read, "text/csv")
	rows = readCSV(t, resp, body)
	if len(rows) != 2 || rows[1][1] != "'@bob" || resp.Header.Get("X-Export-Truncated") != "true" || resp.Header.Get("X-Total-Count") != "4" {
		t.Errorf("cut by the limit: %q %v", rows, resp.Header)
	}
	if resp, body := c.get("/api/v1/audit?format=xml", read, ""); resp.StatusCode != 400 || !strings.Contains(body, "bad_input") {
		t.Errorf("an unknown format: %d %s", resp.StatusCode, body)
	}
	if resp, body := c.get("/api/v1/audit?format=csv&limit=10001", read, ""); resp.StatusCode != 400 {
		t.Errorf("beyond the cap: %d %s", resp.StatusCode, body)
	}
	if resp, body := c.get("/api/v1/audit", read, ""); resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Errorf("JSON as before: %d %s", resp.StatusCode, body)
	}

	// the sign-in log: an administrator's export holds everyone's
	for _, s := range []store.SignIn{
		{Username: "alice", Kind: "console", Method: "password", Result: "success", Address: "192.0.2.1", UserAgent: "Firefox/140"},
		{Username: "bob", Kind: "ssh", Method: "key", Result: "refused", Address: "192.0.2.2", Detail: "-key unknown"},
	} {
		if err := e.Store.RecordSignIn(s); err != nil {
			t.Fatal(err)
		}
	}
	admin := e.Token(t, "admin", store.PeopleScopes...)
	resp, body = c.get("/api/v1/sign-ins?format=csv&result=refused", admin, "")
	rows = readCSV(t, resp, body)
	if strings.Join(rows[0], ",") != "seq,time,username,agent,kind,method,result,address,user_agent,detail" || len(rows) != 2 ||
		rows[1][2] != "bob" || rows[1][9] != "'-key unknown" {
		t.Errorf("sign-ins: %q", rows)
	}
}

// TestExportPages: an export reads its rows a page at a time, as far as the limit or the end.
func TestExportPages(t *testing.T) {
	all := make([]int, 2500)
	for i := range all {
		all[i] = i
	}
	var asked []int
	read := func(offset, n int) ([]int, int, error) {
		asked = append(asked, offset, n)
		end := min(offset+n, len(all))
		if offset >= end {
			return nil, len(all), nil
		}
		return all[offset:end], len(all), nil
	}
	got, total, err := exportPages(10, 2200, read)
	if err != nil || len(got) != 2200 || got[0] != 10 || got[2199] != 2209 || total != 2500 {
		t.Errorf("2200 from 10: %d rows, total %d, %v", len(got), total, err)
	}
	if want := []int{10, 1000, 1010, 1000, 2010, 200}; !equalInts(asked, want) {
		t.Errorf("pages read: %v, want %v", asked, want)
	}
	asked = nil
	if got, _, _ := exportPages(2000, 10000, read); len(got) != 500 || !equalInts(asked, []int{2000, 1000}) {
		t.Errorf("to the end: %d rows, pages %v", len(got), asked)
	}
	if _, _, err := exportPages(0, 10, func(int, int) ([]int, int, error) { return nil, 0, errors.New("down") }); err == nil {
		t.Error("a failed read")
	}
	for in, want := range map[string]string{"=1+1": "'=1+1", "+1": "'+1", "-1": "'-1", "@SUM(A1)": "'@SUM(A1)", "\tx": "'\tx", "\rx": "'\rx",
		"a=b": "a=b", "": "", "1": "1"} {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestExportRecordsAndSessions: command records and sessions as CSV files, as the caller may see them.
func TestExportRecordsAndSessions(t *testing.T) {
	e, c, _ := bastionSetup(t)
	op := e.Token(t, "op", "status:read", "machines:ssh", "machines:write")
	if err := e.Store.RecordCommand(store.CommandRecord{Session: "20261203-101500-abcdef-1", Actor: "op", Via: "api", Kind: "exec",
		Machine: "web", Account: "deploy", Command: "=cmd|' /C calc'!A0"}); err != nil {
		t.Fatal(err)
	}
	resp, body := c.get("/api/v1/commands?format=csv&machine=web", op, "")
	rows := readCSV(t, resp, body)
	if len(rows) != 2 || rows[0][10] != "command" || rows[1][10] != "'=cmd|' /C calc'!A0" || rows[1][8] != "web" {
		t.Errorf("command records: %q", rows)
	}
	resp, body = c.get("/api/v1/file-transfers?format=csv", op, "")
	if rows := readCSV(t, resp, body); len(rows) != 1 || rows[0][0] != "seq" || resp.Header.Get("X-Total-Count") != "0" {
		t.Errorf("file transfers: %q %v", rows, resp.Header)
	}
	if err := e.Store.PutSession(store.SessionRecord{ID: "20261203-101500-abcdef-1", Agent: "op", Principal: "token:op", Via: "api", Machine: "web",
		Account: "deploy", Kind: "exec", Command: "uptime"}); err != nil {
		t.Fatal(err)
	}
	resp, body = c.get("/api/v1/sessions?format=csv", op, "")
	rows = readCSV(t, resp, body)
	if len(rows) != 2 || rows[0][0] != "id" || rows[1][0] != "20261203-101500-abcdef-1" || rows[1][9] != "uptime" || rows[1][10] != "false" ||
		resp.Header.Get("X-Export-Truncated") != "false" || resp.Header.Get("X-Total-Count") != "" {
		t.Errorf("sessions: %q %v", rows, resp.Header)
	}

	// locking takes a session that is open
	if code, out := c.do("POST", "/api/v1/sessions/20261203-101500-abcdef-1/lock", op, `{"reason": "x"}`); code != 409 || out["code"] != "session.not_live" {
		t.Errorf("locking an ended session: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/sessions/20261130-120000-abcdef-1/unlock", op, ""); code != 404 || out["code"] != "session.not_found" {
		t.Errorf("unlocking a session that does not exist: %d %v", code, out)
	}
}

// TestSQLStatementRecords: statements sent to a database through a forward are command records of kind
// sql, filtered by kind, with their database, user and whether they were prepared, in JSON and in CSV;
// a machine's database ports are set through PATCH and checked.
func TestSQLStatementRecords(t *testing.T) {
	e, c, _ := bastionSetup(t)
	op := e.Token(t, "op", "status:read", "machines:ssh", "machines:write")
	for _, r := range []store.CommandRecord{
		{Session: "20261203-101500-abcdef-1", Actor: "op", Via: "ssh", Kind: "exec", Machine: "web", Account: "deploy", Command: "uptime"},
		{Session: "20261203-101600-abcdef-1", Actor: "op", Via: "ssh", Kind: store.KindSQL, Machine: "web", Account: "deploy",
			Command: "SELECT * FROM orders WHERE id = $1", Database: "shop", DatabaseUser: "app", Prepared: true},
	} {
		if err := e.Store.RecordCommand(r); err != nil {
			t.Fatal(err)
		}
	}
	code, out := c.do("GET", "/api/v1/commands?kind=sql", op, "")
	cmds, _ := out["commands"].([]any)
	if code != 200 || out["total"] != float64(1) || len(cmds) != 1 {
		t.Fatalf("kind=sql: %d %v", code, out)
	}
	if got := cmds[0].(map[string]any); got["database"] != "shop" || got["database_user"] != "app" || got["prepared"] != true || got["kind"] != "sql" {
		t.Errorf("a statement's record: %v", got)
	}
	if code, out := c.do("GET", "/api/v1/commands?q=FROM+orders", op, ""); code != 200 || out["total"] != float64(1) {
		t.Errorf("searching statements: %d %v", code, out)
	}
	resp, body := c.get("/api/v1/commands?format=csv&kind=sql", op, "")
	rows := readCSV(t, resp, body)
	if len(rows) != 2 || strings.Join(rows[0][17:], ",") != "database,database_user,prepared" || strings.Join(rows[1][17:], ",") != "shop,app,true" ||
		rows[1][7] != "sql" || rows[1][10] != "SELECT * FROM orders WHERE id = $1" {
		t.Errorf("CSV: %q", rows)
	}

	code, out = c.do("PATCH", "/api/v1/machines/web", op, `{"databases": [{"port": 15432, "kind": "postgres"}]}`)
	if dbs, _ := out["databases"].([]any); code != 200 || len(dbs) != 1 || dbs[0].(map[string]any)["port"] != float64(15432) {
		t.Errorf("database ports: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/machines/web", op, `{"databases": [{"port": 15432, "kind": "redis"}]}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a kind that is no database's: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/machines/db", op, ""); code != 200 || out["machine"].(map[string]any)["databases"] == nil {
		t.Errorf("a machine declaring none lists none: %d %v", code, out)
	}
}
