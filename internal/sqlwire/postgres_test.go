package sqlwire

import (
	"context"
	"errors"
	"io"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"
)

const testPassword = "s3cret-Pa55"

func connectPG(t *testing.T, s Server, l Login) (*Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := Connect(ctx, s, l, "shop", nil)
	if c != nil {
		t.Cleanup(func() { _ = c.Close() })
	}
	return c, err
}

// Signing in to PostgreSQL by each method, with and without TLS, and refused as it should be: the
// password never in an error.
func TestPostgresSignIn(t *testing.T) {
	srvTLS, ca := testPKI(t)
	login := Login{User: "app", Password: testPassword}
	for _, tc := range []struct {
		name  string
		fake  pgFake
		tls   string
		ca    string
		sni   string
		login Login
		want  error // nil: signed in
		text  string
	}{
		{name: "trust", fake: pgFake{method: "trust"}},
		{name: "md5", fake: pgFake{method: "md5", password: testPassword}},
		{name: "scram", fake: pgFake{method: "scram", password: testPassword}},
		{name: "scram, wrong password", fake: pgFake{method: "scram", password: "other"}, want: ErrSignIn, text: "28P01 password authentication failed"},
		{name: "md5, wrong password", fake: pgFake{method: "md5", password: "other"}, want: ErrSignIn, text: "28P01"},
		{name: "scram, the server's proof forged", fake: pgFake{method: "scram", password: testPassword, badSCRAM: true}, want: ErrSignIn, text: "signature"},
		{name: "scram, the server's proof missing", fake: pgFake{method: "scram", password: testPassword, unproved: true}, want: ErrSignIn, text: "without proving"},
		{name: "scram, no password", fake: pgFake{method: "scram", password: testPassword}, login: Login{User: "app"}, want: ErrSignIn, text: "has none"},
		{name: "cleartext in the clear", fake: pgFake{method: "cleartext", password: testPassword}, want: ErrSignIn, text: "only over TLS"},
		{name: "cleartext over TLS, required", fake: pgFake{method: "cleartext", password: testPassword, tls: srvTLS}, tls: TLSRequire},
		{name: "cleartext over TLS, verified by IP", fake: pgFake{method: "cleartext", password: testPassword, tls: srvTLS}, tls: TLSVerify, ca: ca},
		{name: "TLS verified by name", fake: pgFake{method: "scram", password: testPassword, tls: srvTLS}, tls: TLSVerify, ca: ca, sni: "db.example.com"},
		{name: "TLS, another name", fake: pgFake{method: "trust", tls: srvTLS}, tls: TLSVerify, ca: ca, sni: "other.example.com", want: ErrTLS},
		{name: "TLS, untrusted", fake: pgFake{method: "trust", tls: srvTLS}, tls: TLSVerify, want: ErrTLS},
		{name: "TLS not offered", fake: pgFake{method: "trust"}, tls: TLSRequire, want: ErrTLS, text: "does not offer TLS"},
		{name: "a bad CA", fake: pgFake{method: "trust"}, tls: TLSVerify, ca: "not PEM", want: ErrTLS},
		{name: "an unknown TLS mode", fake: pgFake{method: "trust"}, tls: "prefer", want: ErrTLS},
		{name: "the password repeated", fake: pgFake{method: "echo", tls: srvTLS}, tls: TLSRequire, want: ErrSignIn, text: "[password]"},
		{name: "too many clients", fake: pgFake{method: "busy"}, want: ErrUnreachable, text: "53300 sorry, too many clients"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := make(chan map[string]string, 1)
			tc.fake.params = params
			s := server(Postgres, serve(t, tc.fake.serve))
			s.TLS, s.CA, s.ServerName = tc.tls, tc.ca, tc.sni
			l := tc.login
			if l == (Login{}) {
				l = login
			}
			c, err := connectPG(t, s, l)
			noPassword(t, tc.name, err, testPassword)
			if tc.want != nil {
				if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.text) {
					t.Fatalf("%v, not %v (%q)", err, tc.want, tc.text)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := <-params; got["user"] != "app" || got["database"] != "shop" || got["application_name"] != "beacon" || len(got) != 3 {
				t.Errorf("startup parameters: %v", got)
			}
			if c.Engine() != Postgres || c.ServerVersion() != "16.4" || c.Caps() != 0 {
				t.Errorf("engine %s, version %s, caps %d", c.Engine(), c.ServerVersion(), c.Caps())
			}
			r, err := c.Query(t.Context(), "SELECT 1", Limits{})
			if err != nil || r.Tag != "SELECT 1" || len(r.Rows) != 1 || *r.Rows[0][0] != "1" || r.Columns[0].Type != "int4" {
				t.Errorf("a query: %+v %v", r, err)
			}
		})
	}
}

// The startup parameters the caller gives are sent, besides user and database; a NUL in them is refused
// before anything is sent.
func TestPostgresParams(t *testing.T) {
	params := make(chan map[string]string, 1)
	s := server(Postgres, serve(t, (&pgFake{method: "trust", params: params}).serve))
	c, err := Connect(t.Context(), s, Login{User: "app"}, "", map[string]string{"application_name": "psql", "client_encoding": "UTF8",
		"user": "intruder", "database": "other"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	want := map[string]string{"user": "app", "application_name": "psql", "client_encoding": "UTF8"}
	if got := <-params; !reflect.DeepEqual(got, want) {
		t.Errorf("startup parameters: %v", got)
	}
	if _, err := Connect(t.Context(), s, Login{User: "a\x00b"}, "", nil); !errors.Is(err, ErrSignIn) {
		t.Errorf("a NUL in the user: %v", err)
	}
	if _, err := Connect(t.Context(), Server{Engine: Postgres, Address: "db.example.com:5432"}, Login{}, "", nil); !errors.Is(err, ErrUnreachable) {
		t.Errorf("no Dial: %v", err)
	}
	if _, err := Connect(t.Context(), Server{Engine: "oracle", Address: "db.example.com:1521", Dial: s.Dial}, Login{}, "", nil); !errors.Is(err, ErrUnreachable) {
		t.Errorf("another engine: %v", err)
	}
}

// pgAnswers are the fake's answers to the statements the tests run.
func pgAnswers(t *testing.T, copyFail chan<- string) func(q string, b *pgBackend) {
	return func(q string, b *pgBackend) {
		switch q {
		case "SELECT * FROM t":
			b.send('T', rowDescription(pgCol{"id", 23}, pgCol{"name", 25}, pgCol{"at", 1184}, pgCol{"x", 99999}))
			b.send('N', []byte("SNOTICE\x00C00000\x00Mjust so\x00\x00"))
			for i, name := range []string{"one", "two", "three", "four", "five"} {
				var at *string
				if i%2 == 0 {
					at = ptr("2026-12-06 10:00:00+00")
				}
				b.send('D', dataRow(ptr(string(rune('1'+i))), ptr(name), at, ptr("")))
			}
			b.send('S', []byte("TimeZone\x00UTC\x00"))
			b.send('A', []byte("\x00\x00\x00\x01chan\x00payload\x00"))
			b.send('C', []byte("SELECT 5\x00"))
		case "SELECT * FROM missing":
			b.send('E', []byte("SERROR\x00VERROR\x00C42P01\x00Mrelation \"missing\" does not exist\x00DFrom the test.\x00HCreate it.\x00P15\x00\x00"))
		case "SELECT 1; UPDATE t SET x = 1":
			b.send('T', rowDescription(pgCol{"?column?", 23}))
			b.send('D', dataRow(ptr("1")))
			b.send('C', []byte("SELECT 1\x00"))
			b.send('C', []byte("UPDATE 2\x00"))
		case "SELECT 1; SELECT * FROM missing; SELECT 2":
			b.send('T', rowDescription(pgCol{"?column?", 23}))
			b.send('D', dataRow(ptr("1")))
			b.send('C', []byte("SELECT 1\x00"))
			b.send('E', []byte("SERROR\x00C42P01\x00Mrelation \"missing\" does not exist\x00\x00"))
		case "INSERT INTO t VALUES (1), (2), (3)":
			b.send('C', []byte("INSERT 0 3\x00"))
		case "CREATE TABLE u ()":
			b.send('C', []byte("CREATE TABLE\x00"))
		case "":
			b.send('I', nil)
		case "COPY t FROM STDIN":
			b.send('G', []byte{0, 0, 1, 0, 0})
			typ, msg := b.recv(true)
			if typ == 'f' {
				copyFail <- strings.TrimSuffix(string(msg), "\x00")
			}
			b.send('E', []byte("SERROR\x00C57014\x00MCOPY from stdin failed: "+strings.TrimSuffix(string(msg), "\x00")+"\x00\x00"))
		case "COPY t TO STDOUT":
			b.send('H', []byte{0, 0, 2, 0, 0, 0, 0})
			b.send('d', []byte("1\tone\n"))
			b.send('d', []byte("2\ttwo\n"))
			b.send('c', nil)
			b.send('C', []byte("COPY 2\x00"))
		case "COPY t TO STDOUT (FORMAT binary)":
			b.send('H', []byte{1, 0, 2, 0, 1, 0, 1})
			b.send('d', []byte("PGCOPY\n\xff\r\n\x00"))
			b.send('c', nil)
			b.send('C', []byte("COPY 1\x00"))
		case "SELECT pg_sleep(60)":
			b.recv(true) // until the client goes
		default:
			t.Errorf("an unexpected statement: %q", q)
		}
	}
}

// Queries over the simple query protocol: rows with NULLs, within limits, an error, several statements,
// command tags, an empty query, COPY both ways, a timeout.
func TestPostgresQuery(t *testing.T) {
	copyFail := make(chan string, 1)
	s := server(Postgres, serve(t, (&pgFake{method: "scram", password: testPassword, answer: pgAnswers(t, copyFail)}).serve))
	c, err := connectPG(t, s, Login{User: "app", Password: testPassword})
	if err != nil {
		t.Fatal(err)
	}
	query := func(q string, lim Limits) Result {
		t.Helper()
		r, err := c.Query(t.Context(), q, lim)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return r
	}

	r := query("SELECT * FROM t", Limits{})
	wantCols := []Column{{"id", "int4"}, {"name", "text"}, {"at", "timestamptz"}, {"x", "oid 99999"}}
	if !reflect.DeepEqual(r.Columns, wantCols) || len(r.Rows) != 5 || r.RowCount != 5 || r.Truncated || r.Tag != "SELECT 5" {
		t.Errorf("all rows: %+v", r)
	}
	if r.Rows[1][2] != nil || r.Rows[0][2] == nil || *r.Rows[4][1] != "five" || r.Rows[0][3] == nil || *r.Rows[0][3] != "" {
		t.Errorf("NULLs and empty strings: %+v", r.Rows)
	}
	r = query("SELECT * FROM t", Limits{Rows: 2})
	if len(r.Rows) != 2 || r.RowCount != 5 || !r.Truncated || *r.Rows[1][1] != "two" {
		t.Errorf("two rows kept: %+v", r)
	}
	r = query("SELECT * FROM t", Limits{Bytes: 10*valueCost + 29}) // the first row's values are 26 bytes, the second's 4
	if len(r.Rows) != 1 || r.RowCount != 5 || !r.Truncated {
		t.Errorf("29 bytes kept: %d rows, %+v", len(r.Rows), r)
	}
	if r = query("SELECT * FROM t", Limits{Bytes: 10*valueCost + 30}); len(r.Rows) != 2 || !r.Truncated {
		t.Errorf("30 bytes kept: %d rows, %+v", len(r.Rows), r)
	}

	r = query("SELECT * FROM missing", Limits{})
	if r.Error == nil || r.Error.Code != "42P01" || r.Error.Message != "relation \"missing\" does not exist\nDETAIL: From the test.\nHINT: Create it." {
		t.Errorf("an error: %+v", r.Error)
	}
	r = query("SELECT 1; UPDATE t SET x = 1", Limits{})
	if r.Tag != "UPDATE 2" || r.RowCount != 2 || r.Columns != nil || r.Rows != nil || r.Error != nil {
		t.Errorf("the last statement's: %+v", r)
	}
	r = query("SELECT 1; SELECT * FROM missing; SELECT 2", Limits{})
	if r.Error == nil || r.Error.Code != "42P01" || r.Columns != nil || r.Tag != "" {
		t.Errorf("the first error ends it: %+v", r)
	}
	if r = query("INSERT INTO t VALUES (1), (2), (3)", Limits{}); r.Tag != "INSERT 0 3" || r.RowCount != 3 {
		t.Errorf("an insert: %+v", r)
	}
	if r = query("CREATE TABLE u ()", Limits{}); r.Tag != "CREATE TABLE" || r.RowCount != 0 {
		t.Errorf("a tag without a count: %+v", r)
	}
	if r = query("", Limits{}); !reflect.DeepEqual(r, Result{}) {
		t.Errorf("an empty query: %+v", r)
	}
	r = query("COPY t FROM STDIN", Limits{})
	if r.Error == nil || r.Error.Code != "57014" || <-copyFail != "beacon runs no COPY FROM STDIN here" {
		t.Errorf("COPY FROM STDIN: %+v", r)
	}
	r = query("COPY t TO STDOUT", Limits{})
	if r.RowCount != 2 || len(r.Rows) != 2 || *r.Rows[1][0] != "2\ttwo" || r.Columns[0].Name != "COPY" || r.Tag != "COPY 2" {
		t.Errorf("COPY TO STDOUT: %+v", r)
	}
	if r = query("COPY t TO STDOUT (FORMAT binary)", Limits{}); r.RowCount != 1 || r.Rows != nil || r.Columns != nil {
		t.Errorf("COPY TO STDOUT in binary: %+v", r)
	}
	if _, err := c.Query(t.Context(), "SELECT '\x00'", Limits{}); !errors.Is(err, ErrClient) {
		t.Errorf("a NUL: %v", err)
	}
	if r = query("SELECT 1; UPDATE t SET x = 1", Limits{}); r.Tag != "UPDATE 2" {
		t.Errorf("after a NUL refused, the connection is in step: %+v", r)
	}
	if len(c.params) != 4 || c.params[3] != [2]string{"TimeZone", "UTC"} {
		t.Errorf("parameters reported after signing in: %v", c.params)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err = c.Query(ctx, "SELECT pg_sleep(60)", Limits{})
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrUnreachable) || err.Error() != "the statement timed out" {
		t.Errorf("a timeout: %v", err)
	}
	if _, err := c.Query(t.Context(), "SELECT 1", Limits{}); !errors.Is(err, ErrUnreachable) {
		t.Errorf("after a timeout: %v", err)
	}
}

// A server that never answers: ctx bounds signing in.
func TestConnectTimeout(t *testing.T) {
	addr := serve(t, func(c net.Conn) { _, _ = io.Copy(io.Discard, c) })
	for _, engine := range []string{Postgres, MySQL} {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		_, err := Connect(ctx, server(engine, addr), Login{User: "app", Password: testPassword}, "", nil)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "timed out") {
			t.Errorf("%s: %v", engine, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Connect(ctx, server(Postgres, addr), Login{}, "", nil); !errors.Is(err, context.Canceled) || !errors.Is(err, ErrUnreachable) {
		t.Errorf("cancelled: %v", err)
	}
}
