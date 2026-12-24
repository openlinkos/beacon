package sqlwire

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/mysqlwire"
)

// Signing in to MySQL with each plugin, with and without TLS, and refused as it should be: the password
// never in an error.
func TestMySQLSignIn(t *testing.T) {
	srvTLS, ca := testPKI(t)
	login := Login{User: "app", Password: testPassword}
	ownCaps := mysqlwire.ClientLongPassword | mysqlwire.ClientProtocol41 | mysqlwire.ClientSecureConnection | mysqlwire.ClientTransactions | mysqlwire.ClientPluginAuth |
		mysqlwire.ClientMultiResults | mysqlwire.ClientMultiStatements | mysqlwire.ClientConnectWithDB
	for _, tc := range []struct {
		name   string
		fake   myFake
		tls    string
		ca     string
		want   error // nil: signed in
		text   string
		plugin string // the plugin Beacon names in its answer to the greeting
	}{
		{name: "native", fake: myFake{plugin: mysqlwire.NativePassword, password: testPassword}, plugin: mysqlwire.NativePassword},
		{name: "caching, fast", fake: myFake{plugin: mysqlwire.CachingSHA2, password: testPassword}, plugin: mysqlwire.CachingSHA2},
		{name: "caching, full over TLS", fake: myFake{plugin: mysqlwire.CachingSHA2, fullAuth: true, password: testPassword, tls: srvTLS}, tls: TLSVerify, ca: ca, plugin: mysqlwire.CachingSHA2},
		{name: "caching, full by RSA", fake: myFake{plugin: mysqlwire.CachingSHA2, fullAuth: true, password: testPassword}, plugin: mysqlwire.CachingSHA2},
		{name: "a switch to native", fake: myFake{plugin: mysqlwire.CachingSHA2, switchTo: mysqlwire.NativePassword, password: testPassword}, plugin: mysqlwire.CachingSHA2},
		{name: "a switch to caching", fake: myFake{plugin: "auth_socket", switchTo: mysqlwire.CachingSHA2, password: testPassword}, plugin: mysqlwire.NativePassword},
		{name: "clear over TLS", fake: myFake{plugin: mysqlwire.NativePassword, switchTo: mysqlwire.ClearPassword, password: testPassword, tls: srvTLS}, tls: TLSRequire, plugin: mysqlwire.NativePassword},
		{name: "clear in the clear", fake: myFake{plugin: mysqlwire.NativePassword, switchTo: mysqlwire.ClearPassword, password: testPassword}, want: ErrSignIn, text: "only over TLS"},
		{name: "an unknown plugin", fake: myFake{plugin: mysqlwire.NativePassword, switchTo: "auth_gssapi_client", password: testPassword}, want: ErrSignIn, text: "auth_gssapi_client"},
		{name: "a wrong password", fake: myFake{plugin: mysqlwire.NativePassword, password: "other"}, want: ErrSignIn, text: "1045 (28000) Access denied for user 'app'"},
		{name: "a wrong password, caching", fake: myFake{plugin: mysqlwire.CachingSHA2, password: "other"}, want: ErrSignIn, text: "1045"},
		{name: "the address refused", fake: myFake{refuse: 1130}, want: ErrUnreachable, text: "1130 Host '192.0.2.1' is not allowed"},
		{name: "TLS not offered", fake: myFake{plugin: mysqlwire.NativePassword, password: testPassword}, tls: TLSRequire, want: ErrTLS, text: "does not offer TLS"},
		{name: "TLS untrusted", fake: myFake{plugin: mysqlwire.NativePassword, password: testPassword, tls: srvTLS}, tls: TLSVerify, want: ErrTLS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logins := make(chan myLogin, 1)
			tc.fake.logins = logins
			s := server(MySQL, serve(t, tc.fake.serve))
			s.TLS, s.CA = tc.tls, tc.ca
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			c, err := Connect(ctx, s, login, "shop", map[string]string{"ignored": "by MySQL"})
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
			defer func() { _ = c.Close() }()
			got := <-logins
			want := ownCaps
			if tc.tls != "" {
				want |= mysqlwire.ClientSSL
			}
			if got.caps != want || c.Caps() != want || got.charset != myUTF8MB4 || got.user != "app" || got.database != "shop" ||
				got.plugin != tc.plugin || got.overTLS != (tc.tls != "") || got.maxPacket != maxMessage {
				t.Errorf("signed in with %+v (caps %#x, want %#x; Caps %#x)", got, got.caps, want, c.Caps())
			}
			if c.Engine() != MySQL || c.ServerVersion() != "8.0.36" {
				t.Errorf("engine %s, version %s", c.Engine(), c.ServerVersion())
			}
			r, err := c.Query(t.Context(), "SELECT 1", Limits{})
			if err != nil || len(r.Rows) != 1 || *r.Rows[0][0] != "1" || r.Columns[0] != (Column{"1", "longlong"}) || r.RowCount != 1 {
				t.Errorf("a query: %+v %v", r, err)
			}
		})
	}
}

// myAnswers are the fake's answers to the statements the tests run.
func myAnswers(t *testing.T, infile chan<- []byte) func(q []byte, b *myBackend) {
	return func(q []byte, b *myBackend) {
		switch string(q) {
		case "SELECT * FROM t":
			b.write([]byte{3})
			b.write(myColumnDef("id", 0x03))
			b.write(myColumnDef("name", 0xfd))
			b.write(myColumnDef("note", 0xfc))
			b.write(myEOFPacket(2))
			for i, name := range []string{"one", "two", "three", "four", "five"} {
				var note *string
				if i%2 == 0 {
					note = ptr("a note")
				}
				b.write(myTextRow(ptr(string(rune('1'+i))), ptr(name), note))
			}
			b.write(myEOFPacket(2))
		case "SELECT 1":
			b.write([]byte{1})
			b.write(myColumnDef("1", 0x08))
			b.write(myEOFPacket(2))
			b.write(myTextRow(ptr("1")))
			b.write(myEOFPacket(2))
		case "UPDATE t SET x = 1":
			b.write(myOKPacket(3, 2, "Rows matched: 3  Changed: 3  Warnings: 0"))
		case "SELECT * FROM missing":
			b.write(myErrPacket(1146, "42S02", "Table 'shop.missing' doesn't exist"))
		case "SELECT 1; UPDATE t SET x = 1":
			b.write([]byte{1})
			b.write(myColumnDef("1", 0x08))
			b.write(myEOFPacket(2))
			b.write(myTextRow(ptr("1")))
			b.write(myEOFPacket(2 | myMoreResults))
			b.write(myOKPacket(2, 2, ""))
		case "UPDATE t SET x = 1; SELECT * FROM missing; SELECT 2":
			b.write(myOKPacket(2, 2|myMoreResults, ""))
			b.write(myErrPacket(1146, "42S02", "Table 'shop.missing' doesn't exist"))
		case "LOAD DATA LOCAL INFILE '/etc/passwd' INTO TABLE t":
			b.write(append([]byte{0xfb}, "/etc/passwd"...))
			infile <- b.read()
			b.write(myOKPacket(0, 2, "Records: 0  Deleted: 0  Skipped: 0  Warnings: 0"))
		case "SELECT big":
			b.write([]byte{2})
			b.write(myColumnDef("big", 0xfb))
			b.write(myColumnDef("small", 0x03))
			b.write(myEOFPacket(2))
			b.write(myTextRow(ptr(strings.Repeat("x", mysqlwire.MaxPayload+10)), nil))
			b.write(myTextRow(ptr("y"), ptr("1")))
			b.write(myEOFPacket(2))
		case "SELECT sleep(60)":
			b.read() // until the client goes
		default:
			t.Errorf("an unexpected statement: %q", q)
		}
	}
}

// Queries over the text protocol: a result set with NULLs, within limits, an OK with rows affected, an
// ERR, several results, LOCAL INFILE answered with nothing, a row in several packets, a timeout.
func TestMySQLQuery(t *testing.T) {
	infile := make(chan []byte, 1)
	s := server(MySQL, serve(t, (&myFake{plugin: mysqlwire.CachingSHA2, password: testPassword, answer: myAnswers(t, infile)}).serve))
	c, err := Connect(t.Context(), s, Login{User: "app", Password: testPassword}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	query := func(q string, lim Limits) Result {
		t.Helper()
		r, err := c.Query(t.Context(), q, lim)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return r
	}

	r := query("SELECT * FROM t", Limits{})
	wantCols := []Column{{"id", "long"}, {"name", "var_string"}, {"note", "blob"}}
	if !reflect.DeepEqual(r.Columns, wantCols) || len(r.Rows) != 5 || r.RowCount != 5 || r.Truncated {
		t.Errorf("all rows: %+v", r)
	}
	if r.Rows[1][2] != nil || *r.Rows[0][2] != "a note" || *r.Rows[4][1] != "five" {
		t.Errorf("NULLs: %+v", r.Rows)
	}
	if r = query("SELECT * FROM t", Limits{Rows: 3}); len(r.Rows) != 3 || r.RowCount != 5 || !r.Truncated {
		t.Errorf("three rows kept: %+v", r)
	}
	if r = query("SELECT * FROM t", Limits{Bytes: 4*valueCost + 10}); len(r.Rows) != 1 || r.RowCount != 5 || !r.Truncated {
		t.Errorf("a row of three values and 10 bytes kept: %+v", r)
	}
	if r = query("UPDATE t SET x = 1", Limits{}); r.RowCount != 3 || r.Tag != "Rows matched: 3  Changed: 3  Warnings: 0" || r.Columns != nil {
		t.Errorf("an update: %+v", r)
	}
	r = query("SELECT * FROM missing", Limits{})
	if r.Error == nil || *r.Error != (ServerError{Code: "1146", State: "42S02", Message: "Table 'shop.missing' doesn't exist"}) {
		t.Errorf("an error: %+v", r.Error)
	}
	if r = query("SELECT 1; UPDATE t SET x = 1", Limits{}); r.RowCount != 2 || r.Columns != nil || r.Error != nil {
		t.Errorf("the last result's: %+v", r)
	}
	if r = query("UPDATE t SET x = 1; SELECT * FROM missing; SELECT 2", Limits{}); r.Error == nil || r.Error.Code != "1146" {
		t.Errorf("the first error ends it: %+v", r)
	}
	r = query("LOAD DATA LOCAL INFILE '/etc/passwd' INTO TABLE t", Limits{})
	if sent := <-infile; sent == nil || len(sent) != 0 || r.Error != nil || !strings.HasPrefix(r.Tag, "Records: 0") {
		t.Errorf("LOCAL INFILE: sent %q, %+v", sent, r)
	}
	r = query("SELECT big", Limits{})
	if r.RowCount != 2 || len(r.Rows) != 0 || !r.Truncated {
		t.Errorf("a row of 16 MiB, not kept: %+v", r)
	}
	r = query("SELECT big", Limits{Bytes: 32 << 20})
	if r.RowCount != 2 || len(r.Rows) != 2 || len(*r.Rows[0][0]) != mysqlwire.MaxPayload+10 || r.Rows[0][1] != nil || *r.Rows[1][1] != "1" {
		t.Errorf("a row of 16 MiB, kept: %d rows", len(r.Rows))
	}
	if r = query("SELECT 1", Limits{}); *r.Rows[0][0] != "1" {
		t.Errorf("still in step: %+v", r)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := c.Query(ctx, "SELECT sleep(60)", Limits{}); !errors.Is(err, context.DeadlineExceeded) || err.Error() != "the statement timed out" {
		t.Errorf("a timeout: %v", err)
	}
	if _, err := c.Query(t.Context(), "SELECT 1", Limits{}); !errors.Is(err, ErrUnreachable) {
		t.Errorf("after a timeout: %v", err)
	}
}

// A packet over the bound is refused rather than read.
func TestMySQLBound(t *testing.T) {
	c := newConn(MySQL, nil)
	big := []byte{0xff, 0xff, 0xff, 0}
	c.rd.Reset(bytes.NewReader(append(append(big, make([]byte, mysqlwire.MaxPayload)...), 0xff, 0xff, 0xff, 1)))
	if _, err := c.myRead(mysqlwire.MaxPayload + 10); !errors.Is(err, ErrProtocol) {
		t.Errorf("a packet over the bound: %v", err)
	}
	c = newConn(MySQL, nil)
	c.rd.Reset(bytes.NewReader([]byte{1, 0, 0, 3, 0}))
	if _, err := c.myRead(100); !errors.Is(err, ErrProtocol) {
		t.Errorf("a packet out of order: %v", err)
	}
}
