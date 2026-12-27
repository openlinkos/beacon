package api

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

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
	t.Parallel()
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
	if strings.Join(rows[0], ",") != "time,actor,via,action,target,detail,target_name" || len(rows) != 3 {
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
	t.Parallel()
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
	t.Parallel()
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
}

// TestSessionsExclude: exclude leaves kinds of session out before the limit, so that every page is full
// and the next goes on from it, in JSON and in CSV, along with the other filters; a kind there is none
// of leaves nothing out.
func TestSessionsExclude(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	op := e.Token(t, "op", "status:read", "machines:ssh", "machines:write")
	for i, s := range []struct{ kind, machine string }{{"shell", "web"}, {"exec", "web"}, {"sftp", "web"}, {"exec", "web"}, {"exec", "web"},
		{"shell", "web"}, {"exec", "web"}, {"shell", "db"}} {
		at := time.Date(2026, 12, 3, 10, i, 0, 0, time.UTC)
		if err := e.Store.PutSession(store.SessionRecord{ID: at.Format("20060102-150405") + "-abcdef-1", Agent: "op", Principal: "token:op", Via: "ssh",
			Machine: s.machine, Kind: s.kind, Started: at, Ended: at.Add(time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	list := func(query string) (kinds, next string) {
		t.Helper()
		code, out := c.do("GET", "/api/v1/sessions?"+query, op, "")
		if code != 200 {
			t.Fatalf("%s: %d %v", query, code, out)
		}
		var got []string
		for _, s := range out["sessions"].([]any) {
			got = append(got, s.(map[string]any)["kind"].(string))
		}
		next, _ = out["next"].(string)
		return strings.Join(got, " "), next
	}
	got, next := list("exclude=exec&limit=2&state=ended")
	if got != "shell shell" || next == "" {
		t.Errorf("the first page: %q, next %q", got, next)
	}
	if got, next = list("exclude=exec&limit=3&state=ended&before=" + next); got != "sftp shell" || next != "" {
		t.Errorf("the next page: %q, next %q", got, next)
	}
	for query, want := range map[string]string{
		"exclude=exec,%20sftp,":     "shell shell shell",
		"exclude=exec&machine=web":  "shell sftp shell",
		"exclude=exec&kind=exec":    "",
		"exclude=exec&kind=sftp":    "sftp",
		"exclude=nothing&limit=2":   "shell exec",
		"exclude=&limit=2":          "shell exec",
		"exclude=shell,exec,sftp,x": "",
	} {
		if got, _ := list(query); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
	// what ran one command elsewhere is a command record too; a client's connection and a shell in a pod are not
	yes, no := true, false
	for i, s := range []store.SessionRecord{{Kind: "database", Command: "SELECT 1"}, {Kind: "database"}, {Kind: "kube_exec", Command: "ls", PTY: &no},
		{Kind: "kube_exec", Command: "sh", PTY: &yes}} {
		s.Started = time.Date(2026, 12, 2, 10, i, 0, 0, time.UTC)
		s.ID, s.Agent, s.Principal, s.Via, s.Machine, s.Ended = s.Started.Format("20060102-150405")+"-abcdef-1", "op", "token:op", "ssh", "db", s.Started.Add(time.Second)
		if err := e.Store.PutSession(s); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := list("exclude=exec&machine=db"); got != "shell kube_exec database" {
		t.Errorf("one command each: %q", got)
	}
	if got, _ := list("exclude=exec&kind=database"); got != "database" {
		t.Errorf("a database's: %q", got)
	}
	resp, body := c.get("/api/v1/sessions?format=csv&exclude=exec&limit=3", op, "")
	rows := readCSV(t, resp, body)
	if len(rows) != 4 || rows[1][8] != "shell" || rows[2][8] != "shell" || rows[3][8] != "sftp" || resp.Header.Get("X-Export-Truncated") != "true" {
		t.Errorf("as CSV: %q %v", rows, resp.Header)
	}
	if code, out := c.do("GET", "/api/v1/sessions?exclude="+strings.Join(manyNames(101), ","), op, ""); code != 400 || out["code"] != "bad_input" {
		t.Errorf("too many kinds: %d %v", code, out)
	}
}

// manyNames are n names, no two alike.
func manyNames(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("name%d", i)
	}
	return out
}

// TestAuditExclude: exclude leaves actions out of the audit log in the query itself, so the total, the
// pages and the CSV file agree, along with the other filters; an action there is none of leaves nothing
// out. target selects one cluster's requests.
func TestAuditExclude(t *testing.T) {
	t.Parallel()
	e, c := setup(t)
	read := e.Token(t, "reader", "status:read")
	for _, a := range []store.AuditEntry{
		{Actor: "alice", Via: "console", Action: "console_sign_in"},
		{Actor: "alice", Via: "console", Action: "machine_update", Target: "web"},
		{Actor: "alice", Via: "ssh", Action: "ssh_exec", Target: "web"},
		{Actor: "bob", Via: "console", Action: "console_sign_in"},
		{Actor: "bob", Via: "ssh", Action: "ssh_shell", Target: "web"},
		{Actor: "bob", Via: "api", Action: "ack", Target: "db"},
		{Actor: "bob", Via: "kube", Action: store.KubeRequestAction, Target: store.ClusterTarget("prod"), Kube: &store.KubeRequest{Cluster: "prod", Verb: "list"}},
		{Actor: "bob", Via: "kube", Action: store.KubeRequestAction, Target: store.ClusterTarget("prod-2"), Kube: &store.KubeRequest{Cluster: "prod-2", Verb: "get"}},
		{Actor: "bob", Via: "console", Action: "cluster_check", Target: store.ClusterTarget("prod")},
		{Actor: "alice", Via: "console", Action: "note", Target: "db"},
	} {
		if err := e.Store.Audit(a); err != nil {
			t.Fatal(err)
		}
	}
	const others = "exclude=console_sign_in,ssh_exec,ssh_shell,kube_request"
	for query, want := range map[string]struct {
		actions string
		total   float64
	}{
		others:                                    {"note cluster_check ack machine_update", 4},
		others + "&limit=2":                       {"note cluster_check", 4},
		others + "&limit=2&offset=2":              {"ack machine_update", 4},
		others + "&actor=alice":                   {"note machine_update", 2},
		others + "&target=web":                    {"machine_update", 1},
		"exclude=ack&action=ack":                  {"", 0},
		"exclude=nothing&limit=1":                 {"note", 10},
		"exclude=%20ack%20,,&limit=1":             {"note", 9},
		"target=cluster:prod&action=kube_request": {"kube_request", 1},
	} {
		code, out := c.do("GET", "/api/v1/audit?"+query, read, "")
		var got []string
		for _, a := range out["entries"].([]any) {
			got = append(got, a.(map[string]any)["action"].(string))
		}
		if code != 200 || strings.Join(got, " ") != want.actions || out["total"] != want.total {
			t.Errorf("%s: %d %q of %v, want %q of %v", query, code, got, out["total"], want.actions, want.total)
		}
	}
	resp, body := c.get("/api/v1/audit?format=csv&offset=1&limit=2&"+others, read, "")
	rows := readCSV(t, resp, body)
	if len(rows) != 3 || rows[1][3] != "cluster_check" || rows[2][3] != "ack" || resp.Header.Get("X-Total-Count") != "4" || resp.Header.Get("X-Export-Truncated") != "true" {
		t.Errorf("as CSV: %q %v", rows, resp.Header)
	}
	if code, out := c.do("GET", "/api/v1/audit?exclude="+strings.Join(manyNames(101), ","), read, ""); code != 400 || out["code"] != "bad_input" {
		t.Errorf("too many actions: %d %v", code, out)
	}
}

// TestSQLStatementRecords: statements sent to a database through a forward are command records of kind
// sql, filtered by kind, with their database, user and whether they were prepared, in JSON and in CSV;
// a machine's database ports are set through PATCH and checked.
func TestSQLStatementRecords(t *testing.T) {
	t.Parallel()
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
	if len(rows) != 2 || strings.Join(rows[0][17:], ",") != "database,database_user,prepared,rows,error,within" || strings.Join(rows[1][17:], ",") != "shop,app,true,,," ||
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

// TestCommandRecordsList: the list's filters (exclude, account, session, result), newest first by when a
// command started, what each record says of its session, running beside the first page only, and a CSV file
// with within as its last column and none that run.
func TestCommandRecordsList(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	op := e.Token(t, "op", "status:read", "machines:ssh")
	now := time.Now().UTC().Truncate(time.Second)
	id := now.Format("20060102-150405") + "-abcdef-1"
	m, _ := e.Store.Machine("web")
	if err := e.Store.PutSession(store.SessionRecord{ID: id, Agent: "op", Principal: "token:op", Via: "api", Machine: "web", MachineRegistration: m.Registration(),
		Account: "deploy", Kind: "shell", Started: now, Ended: now.Add(10 * time.Minute), Recording: "x", RecordingState: store.EvidenceComplete}); err != nil {
		t.Fatal(err)
	}
	zero, one := 0, 1
	for _, r := range []store.CommandRecord{
		{Time: now.Add(2 * time.Minute), Session: id, Kind: "shell", Account: "deploy", Command: "cat /etc/shadow", Within: "sudo -i", Exit: &one},
		{Time: now.Add(time.Minute), Session: id, Kind: "shell", Account: "deploy", Command: "sudo -i", Exit: &zero}, // ended last
		{Time: now.Add(3 * time.Minute), Session: "20200101-000000-abcdef-1", Kind: "job", Account: "beacon", Command: "uptime", Exit: &zero},
		{Time: now.Add(4 * time.Minute), Session: "20200101-000000-abcdef-1", Kind: store.KindBeacon, Account: "beacon", Command: "getent passwd", Exit: &zero},
	} {
		r.Actor, r.Via, r.Machine = "op", "console", "web"
		if err := e.Store.RecordCommand(r); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]string{
		"":                                  "getent passwd, uptime, cat /etc/shadow, sudo -i",
		"exclude=job,%20beacon":             "cat /etc/shadow, sudo -i",
		"exclude=job,beacon&kind=beacon":    "",
		"kind=beacon":                       "getent passwd",
		"account=deploy":                    "cat /etc/shadow, sudo -i",
		"session=" + id:                     "cat /etc/shadow, sudo -i",
		"result=failed":                     "cat /etc/shadow",
		"session=" + id + "&account=beacon": "",
		"limit=1&offset=1":                  "uptime",
		"from=" + now.Add(3*time.Minute).Format(time.RFC3339):       "getent passwd, uptime",
		"to=" + now.Add(time.Minute).Format(time.RFC3339) + "&q=su": "sudo -i",
	} {
		code, out := c.do("GET", "/api/v1/commands?"+query, op, "")
		list, _ := out["commands"].([]any)
		var got []string
		for _, x := range list {
			got = append(got, x.(map[string]any)["command"].(string))
		}
		if code != 200 || strings.Join(got, ", ") != want {
			t.Errorf("%q: %d %v, want %s", query, code, got, want)
		}
		if _, first := out["running"].([]any); first == strings.Contains(query, "offset=1") {
			t.Errorf("%q: running %v", query, out["running"])
		}
	}
	_, out := c.do("GET", "/api/v1/commands", op, "")
	inside, gone := out["commands"].([]any)[2].(map[string]any), out["commands"].([]any)[0].(map[string]any)
	if inside["within"] != "sudo -i" || inside["session_state"] != "ended" || inside["recording_available"] != true ||
		gone["session_state"] != "gone" || gone["recording_available"] != false || gone["within"] != nil || gone["running"] != nil {
		t.Errorf("what the records say: %v and %v", inside, gone)
	}
	if code, out := c.do("GET", fmt.Sprintf("/api/v1/commands/%v/output", gone["seq"]), op, ""); code != 200 || out["session_state"] != "gone" || out["note"] == nil || out["source"] != "none" {
		t.Errorf("the output of a command whose session is gone: %d %v", code, out)
	}
	for _, bad := range []string{"result=ok", "exclude=" + strings.Join(manyNames(101), ",")} {
		if code, out := c.do("GET", "/api/v1/commands?"+bad, op, ""); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%.20s: %d %v", bad, code, out)
		}
	}
	resp, body := c.get("/api/v1/commands?format=csv&exclude=job,beacon", op, "")
	rows := readCSV(t, resp, body)
	if len(rows) != 3 || rows[0][len(rows[0])-1] != "within" || rows[1][len(rows[1])-1] != "sudo -i" || rows[2][len(rows[2])-1] != "" || resp.Header.Get("X-Total-Count") != "2" {
		t.Errorf("as CSV: %q", rows)
	}
}

// TestSessionPages: the list of sessions says of each how many commands it had, from the command records,
// from which address it came and whether there is a recording to play; a page by its offset has the total.
func TestSessionPages(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	op, status := e.Token(t, "op", "status:read", "machines:ssh"), e.Token(t, "status", "status:read")
	now := time.Now().UTC().Truncate(time.Second)
	m, _ := e.Store.Machine("web")
	id := func(i int) string {
		return now.Add(-time.Duration(i)*time.Hour).Format("20060102-150405") + "-abcdef-1"
	}
	for i, who := range []string{"alice", "alice / claude", "bob", "alicia"} {
		r := store.SessionRecord{ID: id(i), Agent: who, Principal: "user:alice", Via: "ssh", Machine: "web", MachineRegistration: m.Registration(), Kind: "shell",
			Started: now.Add(-time.Duration(i) * time.Hour), Ended: now.Add(-time.Duration(i)*time.Hour + 30*time.Minute), Address: fmt.Sprintf("192.0.2.%d", i), Recording: "x", RecordingState: store.EvidenceComplete}
		if i == 2 {
			r.RecordingState, r.Commands = store.EvidenceUnavailable, 9 // its command records are no longer kept
		}
		if err := e.Store.PutSession(r); err != nil {
			t.Fatal(err)
		}
		for k := range i {
			if i == 2 {
				break
			}
			if err := e.Store.RecordCommand(store.CommandRecord{Time: r.Started.Add(time.Duration(k) * time.Minute), Session: r.ID, Actor: who, Machine: "web", Kind: "shell", Command: "uptime"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	list := func(query, token string) (out []map[string]any, body map[string]any) {
		t.Helper()
		code, body := c.do("GET", "/api/v1/sessions?"+query, token, "")
		if code != 200 {
			t.Fatalf("%s: %d %v", query, code, body)
		}
		for _, x := range body["sessions"].([]any) {
			out = append(out, x.(map[string]any))
		}
		return out, body
	}
	all, body := list("", op)
	if len(all) != 4 || body["total"] != nil {
		t.Fatalf("without an offset: %v", body)
	}
	for i, want := range []struct {
		commands any
		plays    bool
	}{{nil, true}, {1.0, true}, {9.0, false}, {3.0, true}} {
		if s := all[i]; s["commands"] != want.commands || s["recording_available"] != want.plays || s["address"] != fmt.Sprintf("192.0.2.%d", i) {
			t.Errorf("session %d: %v", i, s)
		}
	}
	for query, want := range map[string]struct {
		first string
		n     int
		total float64
	}{
		"offset=0":                      {id(0), 4, 4},
		"offset=1&limit=2":              {id(1), 2, 4},
		"offset=4":                      {"", 0, 4},
		"offset=0&limit=1&person=alice": {id(0), 1, 2}, // with her agent, without alicia
		"offset=0&from=" + now.Add(-90*time.Minute).Format(time.RFC3339): {id(0), 2, 2},
		"offset=0&limit=1&state=live":                                    {"", 0, 0},
	} {
		got, body := list(query, op)
		if len(got) != want.n || body["total"] != want.total || want.n > 0 && got[0]["id"] != want.first {
			t.Errorf("%s: %v", query, body)
		}
	}
	if got, _ := list("", status); len(got) != 4 || got[1]["address"] != nil || got[1]["commands"] != nil || got[1]["recording_available"] != nil {
		t.Errorf("status:read sees where from, or what was run: %v", got)
	}
	if code, out := c.do("GET", "/api/v1/sessions?offset=-1", op, ""); code != 400 || out["code"] != "bad_input" {
		t.Errorf("an offset below 0: %d %v", code, out)
	}
	resp, text := c.get("/api/v1/sessions?format=csv&person=bob", op, "")
	if rows := readCSV(t, resp, text); len(rows) != 2 || rows[0][len(rows[0])-1] != "address" || rows[1][len(rows[1])-1] != "192.0.2.2" {
		t.Errorf("as CSV: %q", rows)
	}
}

// TestJobPages: the run history narrowed by person, machine, time, result and text, a page at a time.
func TestJobPages(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	op := e.Token(t, "op", "machines:ssh")
	now := time.Now().UTC().Truncate(time.Second)
	id := func(i int) string { return now.Add(-time.Duration(i)*time.Hour).Format("20060102-150405") + "-abcdef" }
	for i, j := range []store.Job{
		{Actor: "alice", Command: "df -h", Results: []store.JobResult{{Machine: "web", State: "ok", Output: "20G"}, {Machine: "db", State: "timed_out", Output: "secret"}}},
		{Actor: "alice / claude", Command: "Uptime", Results: []store.JobResult{{Machine: "web", State: "ok"}}},
		{Actor: "bob", File: &store.JobFile{Name: "nginx.conf", Path: "/etc/nginx/nginx.conf"}, Results: []store.JobResult{{Machine: "db", State: "refused"}}},
		{Actor: "bob", Command: "true", State: store.JobStopped, Results: []store.JobResult{{Machine: "db", State: "stopped"}}},
	} {
		j.ID, j.Created, j.Principal = id(i), now.Add(-time.Duration(i)*time.Hour), "user:someone"
		if j.State == "" {
			j.State = store.JobDone
		}
		if err := e.Store.PutJob(j); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]struct {
		ids   string
		total any
	}{
		"":                               {id(0) + " " + id(1) + " " + id(2) + " " + id(3), nil},
		"offset=0":                       {id(0) + " " + id(1) + " " + id(2) + " " + id(3), 4.0},
		"offset=1&limit=2":               {id(1) + " " + id(2), 4.0},
		"offset=0&person=alice":          {id(0) + " " + id(1), 2.0},
		"offset=0&machine=db":            {id(0) + " " + id(2) + " " + id(3), 3.0},
		"offset=0&result=failed":         {id(0) + " " + id(2), 2.0},
		"offset=0&q=UPTIME":              {id(1), 1.0},
		"offset=0&q=%2Fetc%2Fnginx":      {id(2), 1.0},
		"offset=0&state=stopped":         {id(3), 1.0},
		"offset=9":                       {"", 4.0},
		"offset=0&person=alice&q=nobody": {"", 0.0},
		"offset=0&from=" + now.Add(-2*time.Hour).Format(time.RFC3339) + "&to=" + now.Add(-time.Minute).Format(time.RFC3339): {id(1) + " " + id(2), 2.0},
	} {
		code, out := c.do("GET", "/api/v1/jobs?"+query, op, "")
		var ids []string
		for _, x := range out["jobs"].([]any) {
			j := x.(map[string]any)
			ids = append(ids, j["id"].(string))
			for _, r := range j["results"].([]any) {
				if r.(map[string]any)["output"] != nil {
					t.Errorf("%s: a list with a machine's output", query)
				}
			}
		}
		if code != 200 || strings.Join(ids, " ") != want.ids || out["total"] != want.total {
			t.Errorf("%q: %d %v of %v, want %+v", query, code, ids, out["total"], want)
		}
	}
	for _, bad := range []string{"result=ok", "offset=-1", "from=yesterday", "limit=501"} {
		if code, out := c.do("GET", "/api/v1/jobs?"+bad, op, ""); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", bad, code, out)
		}
	}
}

// TestRecordsOfNoMachine: someone who may read sessions but reaches no machine, cluster or database sees no
// command, SQL statement or file transfer, in a list, a CSV file or the timeline; "no machine" is never taken
// for "any machine".
func TestRecordsOfNoMachine(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	op := e.Token(t, "op", "status:read", "machines:ssh", "machines:write")
	none, _, err := e.Store.CreateToken("none", []string{"status:read", "sessions:read"}, time.Hour, "test") // no access rule names it
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.RecordCommand(store.CommandRecord{Session: "20261203-101500-abcdef-1", Actor: "op", Via: "api", Kind: "exec",
		Machine: "web", Account: "deploy", Command: "cat /etc/motd"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.RecordTransfer(store.TransferRecord{Session: "20261203-101500-abcdef-1", Actor: "op", Via: "api", Machine: "web",
		Account: "deploy", Operation: "upload", Path: "/tmp/motd", Result: "ok"}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/commands", "/api/v1/file-transfers"} {
		if code, out := c.do("GET", path, op, ""); code != 200 || out["total"] != float64(1) {
			t.Fatalf("%s for the operator: %d %v", path, code, out)
		}
		if code, out := c.do("GET", path, none, ""); code != 200 || out["total"] != float64(0) {
			t.Errorf("%s for someone who reaches nothing: %d %v", path, code, out)
		}
		resp, body := c.get(path+"?format=csv", none, "")
		if rows := readCSV(t, resp, body); len(rows) != 1 || resp.Header.Get("X-Total-Count") != "0" {
			t.Errorf("%s as CSV: %q", path, rows)
		}
	}
	for _, kind := range []string{"command", "file"} {
		count := func(token string) int {
			code, out := c.do("GET", "/api/v1/timeline?kinds="+kind, token, "")
			events, ok := out["events"].([]any)
			if code != 200 || !ok {
				t.Fatalf("the timeline: %d %v", code, out)
			}
			return len(events)
		}
		if a, b := count(op), count(none); a != 1 || b != 0 {
			t.Errorf("%s events: the operator %d, someone who reaches nothing %d", kind, a, b)
		}
	}
}
