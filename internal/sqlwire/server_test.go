package sqlwire

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"
)

// pgPacket is a client's first packet: its length, code and rest.
func pgPacket(code uint32, rest []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(rest)))
	return append(binary.BigEndian.AppendUint32(b, code), rest...)
}

// PGAccept answers requests for encryption with N and reads a startup message or a cancel request, and
// nothing after it; it refuses anything else.
func TestPGAccept(t *testing.T) {
	startup := pgPacket(3<<16|2, []byte("user\x00alice\x00database\x00shop\x00application_name\x00psql\x00_pq_.compression\x00on\x00\x00"))
	cancel := pgPacket(pgCancelRequest, []byte{0, 0, 0x30, 0x39, 0xde, 0xad, 0xbe, 0xef})
	for _, tc := range []struct {
		name  string
		in    []byte
		ns    int // the Ns answered
		want  PGStartup
		error bool
	}{
		{name: "SSL, then startup", in: append(pgPacket(pgSSLRequest, nil), startup...), ns: 1, want: PGStartup{
			Params: map[string]string{"user": "alice", "database": "shop", "application_name": "psql"}, Minor: 2, Options: []string{"_pq_.compression"}}},
		{name: "GSS, SSL, then startup", in: append(append(pgPacket(pgGSSENCRequest, nil), pgPacket(pgSSLRequest, nil)...), pgPacket(3<<16, []byte("user\x00bob\x00\x00"))...),
			ns: 2, want: PGStartup{Params: map[string]string{"user": "bob"}}},
		{name: "cancel", in: cancel, want: PGStartup{Cancel: cancel}},
		{name: "direct TLS", in: []byte{0x16, 0x03, 0x01, 0x02, 0x00, 0x01}, error: true},
		{name: "protocol 2", in: pgPacket(2<<16, []byte("user\x00bob\x00\x00")), error: true},
		{name: "too long", in: pgPacket(3<<16, make([]byte, maxStartup)), error: true},
		{name: "too short", in: []byte{0, 0, 0, 4}, error: true},
		{name: "a short cancel", in: pgPacket(pgCancelRequest, []byte{1, 2, 3}), error: true},
		{name: "no last NUL", in: pgPacket(3<<16, []byte("user\x00bob\x00")), error: true},
		{name: "a name without a value", in: pgPacket(3<<16, []byte("user\x00bob")), error: true},
		{name: "SSL thrice", in: bytes.Repeat(pgPacket(pgSSLRequest, nil), 3), ns: 3, error: true},
		{name: "the client goes", in: pgPacket(pgSSLRequest, nil), ns: 1, error: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, srv := tcpPair(t)
			after := []byte("Q\x00\x00\x00\x0dSELECT 1\x00")
			in := append(bytes.Clone(tc.in), after...)
			if tc.name == "the client goes" {
				in = tc.in
			}
			if _, err := client.Write(in); err != nil {
				t.Fatal(err)
			}
			if tc.name == "the client goes" {
				_ = client.(*net.TCPConn).CloseWrite()
			}
			st, err := PGAccept(srv)
			if tc.error {
				if !errors.Is(err, ErrClient) {
					t.Errorf("%+v %v", st, err)
				}
			} else if err != nil || !reflect.DeepEqual(st, tc.want) {
				t.Errorf("%+v %v", st, err)
			}
			answer := make([]byte, tc.ns)
			if _, err := io.ReadFull(client, answer); err != nil || string(answer) != strings.Repeat("N", tc.ns) {
				t.Errorf("answered %q %v", answer, err)
			}
			if tc.error {
				return
			}
			rest := make([]byte, len(after))
			if _, err := io.ReadFull(srv, rest); err != nil || !bytes.Equal(rest, after) {
				t.Errorf("read past the startup: %q %v", rest, err)
			}
		})
	}
}

// pgMessages splits a server's messages.
func pgMessages(t *testing.T, b []byte) (types string, bodies [][]byte) {
	t.Helper()
	for len(b) > 0 {
		if len(b) < 5 {
			t.Fatalf("a short message: %q", b)
		}
		n := int(binary.BigEndian.Uint32(b[1:]))
		types += string(b[0])
		bodies = append(bodies, b[5:1+n])
		b = b[1+n:]
	}
	return types, bodies
}

// PGWelcome passes on what the server said while Beacon signed in, after negotiating the protocol's
// version down when the client asked for more.
func TestPGWelcome(t *testing.T) {
	s := server(Postgres, serve(t, (&pgFake{method: "scram", password: testPassword}).serve))
	c, err := Connect(t.Context(), s, Login{User: "app", Password: testPassword}, "", map[string]string{"application_name": "psql"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	var out bytes.Buffer
	if err := PGWelcome(&out, PGStartup{Minor: 2, Options: []string{"_pq_.compression", "_pq_.other"}}, c); err != nil {
		t.Fatal(err)
	}
	types, bodies := pgMessages(t, out.Bytes())
	if types != "vRSSSKZ" {
		t.Fatalf("messages %q", types)
	}
	if want := "\x00\x00\x00\x00\x00\x00\x00\x02_pq_.compression\x00_pq_.other\x00"; string(bodies[0]) != want {
		t.Errorf("NegotiateProtocolVersion %q", bodies[0])
	}
	if string(bodies[1]) != "\x00\x00\x00\x00" || string(bodies[2]) != "server_version\x0016.4\x00" || string(bodies[3]) != "client_encoding\x00UTF8\x00" ||
		string(bodies[4]) != "DateStyle\x00ISO, MDY\x00" || !bytes.Equal(bodies[5], []byte{0, 0, 0x30, 0x39, 0xde, 0xad, 0xbe, 0xef}) || string(bodies[6]) != "I" {
		t.Errorf("the welcome: %q", bodies)
	}
	out.Reset()
	if err := PGWelcome(&out, PGStartup{}, c); err != nil {
		t.Fatal(err)
	}
	if types, _ := pgMessages(t, out.Bytes()); types != "RSSSKZ" {
		t.Errorf("without negotiation: %q", types)
	}
	if err := PGWelcome(&out, PGStartup{}, &Conn{engine: MySQL}); !errors.Is(err, ErrClient) {
		t.Errorf("a MySQL connection: %v", err)
	}

	out.Reset()
	if err := PGRefuse(&out, "28000", "no access rule lets alice use shop"); err != nil {
		t.Fatal(err)
	}
	types, bodies = pgMessages(t, out.Bytes())
	if types != "E" || string(bodies[0]) != "SFATAL\x00VFATAL\x00C28000\x00Mno access rule lets alice use shop\x00\x00" {
		t.Errorf("a refusal: %q %q", types, bodies)
	}
	if e := pgServerError(bodies[0]); e.Code != "28000" || e.Message != "no access rule lets alice use shop" {
		t.Errorf("a refusal read back: %+v", e)
	}
}

// PGCancel forwards the 16 bytes on a connection of its own, over TLS when the server is spoken to so.
func TestPGCancel(t *testing.T) {
	srvTLS, _ := testPKI(t)
	cancel := pgPacket(pgCancelRequest, []byte{0, 0, 0x30, 0x39, 0xde, 0xad, 0xbe, 0xef})
	for _, mode := range []string{TLSOff, TLSRequire} {
		cancels := make(chan []byte, 1)
		f := &pgFake{method: "trust", cancels: cancels}
		if mode == TLSRequire {
			f.tls = srvTLS
		}
		s := server(Postgres, serve(t, f.serve))
		s.TLS = mode
		if err := PGCancel(t.Context(), s, cancel); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		select {
		case got := <-cancels:
			if !bytes.Equal(got, cancel) {
				t.Errorf("%s: forwarded %x", mode, got)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: nothing forwarded", mode)
		}
	}
	s := server(Postgres, "127.0.0.1:1")
	if err := PGCancel(t.Context(), s, cancel[:12]); !errors.Is(err, ErrClient) {
		t.Errorf("not a cancel: %v", err)
	}
}

// myHandshake is a client's HandshakeResponse41, built by hand.
func myHandshake(caps uint32, user string, auth []byte, database, plugin string, attrs map[string]string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, caps)
	b = binary.LittleEndian.AppendUint32(b, 16<<20)
	b = append(append(b, 0x21), make([]byte, 23)...)
	b = append(append(b, user...), 0)
	switch {
	case caps&MyClientPluginAuthLenenc != 0:
		b = append(b, 0xfc, byte(len(auth)), byte(len(auth)>>8)) // a needlessly long length, as a client may send it
	case caps&MyClientSecureConnection != 0:
		b = append(b, byte(len(auth)))
	}
	b = append(b, auth...)
	if caps&MyClientSecureConnection == 0 {
		b = append(b, 0)
	}
	if caps&MyClientConnectWithDB != 0 {
		b = append(append(b, database...), 0)
	}
	if caps&MyClientPluginAuth != 0 {
		b = append(append(b, plugin...), 0)
	}
	if caps&MyClientConnectAttrs != 0 {
		var kv []byte
		for k, v := range attrs {
			kv = append(appendLenenc(kv, uint64(len(k))), k...)
			kv = append(appendLenenc(kv, uint64(len(v))), v...)
		}
		b = append(appendLenenc(b, uint64(len(kv))), kv...)
	}
	return b
}

// readPacket reads one packet from r: its sequence number and payload.
func readPacket(t *testing.T, r io.Reader) (byte, []byte) {
	t.Helper()
	var h [4]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, int(h[0])|int(h[1])<<8|int(h[2])<<16)
	if _, err := io.ReadFull(r, b); err != nil {
		t.Fatal(err)
	}
	return h[3], b
}

// The MySQL server's side: Beacon greets the client as the server did (without TLS or compression),
// reads its answer, signs in to the server asking for the client's capabilities, and welcomes the client.
func TestMyServer(t *testing.T) {
	srvTLS, _ := testPKI(t)
	base := MyClientLongPassword | MyClientProtocol41 | MyClientSecureConnection | MyClientTransactions | MyClientPluginAuth |
		MyClientMultiResults | MyClientMultiStatements | MyClientDeprecateEOF | MyClientQueryAttributes | MyClientLocalFiles |
		MyClientPSMultiResults | MyClientSessionTrack
	auth := bytes.Repeat([]byte{7}, 32)
	attrs := map[string]string{"_client_name": "libmysql", "program_name": "mysql"}
	for _, tc := range []struct {
		name     string
		resp     []byte
		tls      bool // the server offers TLS, and Beacon speaks it to the server
		database string
		want     MyHello
		error    bool
	}{
		{name: "with a database, attributes", resp: myHandshake(base|MyClientConnectWithDB|MyClientConnectAttrs|MyClientCompress, "alice", auth, "shop",
			myCachingSHA2, attrs), database: "shop", want: MyHello{User: "alice", Database: "shop", Caps: base | MyClientConnectWithDB | MyClientConnectAttrs | MyClientCompress}},
		{name: "without a database", resp: myHandshake(base, "bob", auth[:20], "", myNativePassword, nil),
			want: MyHello{User: "bob", Caps: base}},
		{name: "lenenc authentication data, over TLS", resp: myHandshake(base|MyClientPluginAuthLenenc|MyClientConnectWithDB, "carol", auth, "", myNativePassword, nil),
			tls: true, database: "shop", want: MyHello{User: "carol", Caps: base | MyClientPluginAuthLenenc | MyClientConnectWithDB}},
		{name: "an SSL request", resp: myHandshake(base|MyClientSSL, "", nil, "", "", nil)[:32], error: true},
		{name: "protocol 4.0", resp: myHandshake(MyClientLongPassword, "dave", nil, "", "", nil), error: true},
		{name: "a short answer", resp: []byte{0, 2, 0, 0}, error: true},
		{name: "no user's end", resp: append(myHandshake(base, "", nil, "", "", nil)[:32], "eve"...), error: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logins := make(chan myLogin, 1)
			f := &myFake{plugin: myCachingSHA2, password: testPassword, status: 0x0002 | mySessionStateChanged, logins: logins}
			if tc.tls {
				f.tls = srvTLS
			}
			s := server(MySQL, serve(t, f.serve))
			if tc.tls {
				s.TLS = TLSRequire
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			p, err := MyDial(ctx, s)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = p.Close() }()
			client, srv := tcpPair(t)
			type greeted struct {
				h   MyHello
				err error
			}
			done := make(chan greeted, 1)
			go func() {
				h, err := p.Greet(srv)
				done <- greeted{h, err}
			}()
			seq, pkt := readPacket(t, client)
			g, err := parseGreeting(pkt)
			if err != nil || seq != 0 {
				t.Fatalf("the greeting: %d %v", seq, err)
			}
			if g.version != "8.0.36" || g.caps != myFakeCaps&^MyClientCompress || g.connID != 7 || g.charset != 0xff || g.status != 2 ||
				g.plugin != myNativePassword || len(g.nonce) != 20 || bytes.Equal(g.nonce, []byte("abcdefghij0123456789")) || bytes.IndexByte(g.nonce, 0) >= 0 {
				t.Errorf("the greeting: %+v (caps %#x)", g, g.caps)
			}
			next := byte(1)
			if _, err := client.Write(myPackets(nil, &next, tc.resp)); err != nil {
				t.Fatal(err)
			}
			got := <-done
			if tc.error {
				if !errors.Is(got.err, ErrClient) {
					t.Errorf("%+v %v", got.h, got.err)
				}
				return
			}
			tc.want.Charset, tc.want.MaxPacket, tc.want.Seq = 0x21, 16<<20, 2
			if got.err != nil || got.h != tc.want {
				t.Fatalf("%+v %v", got.h, got.err)
			}

			c, err := p.SignIn(ctx, got.h, Login{User: "app", Password: testPassword}, tc.database)
			noPassword(t, tc.name, err, testPassword)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			login := <-logins
			want := got.h.Caps&^(MyClientCompress|MyClientConnectAttrs|MyClientConnectWithDB) | MyClientPluginAuth
			if tc.database != "" {
				want |= MyClientConnectWithDB
			}
			if tc.tls {
				want |= MyClientSSL
			}
			if login.caps != want || c.Caps() != want || login.charset != 0x21 || login.maxPacket != 16<<20 || login.user != "app" ||
				login.database != tc.database || login.overTLS != tc.tls {
				t.Errorf("signed in with %+v (caps %#x, want %#x; Caps %#x)", login, login.caps, want, c.Caps())
			}
			if _, err := p.SignIn(ctx, got.h, Login{User: "app", Password: testPassword}, ""); !errors.Is(err, ErrClient) {
				t.Errorf("signing in twice: %v", err)
			}
			if _, err := c.Query(ctx, "SELECT 1", Limits{}); !errors.Is(err, ErrClient) {
				t.Errorf("a query on a relayed connection: %v", err)
			}

			if err := MyWelcome(srv, got.h, c); err != nil {
				t.Fatal(err)
			}
			seq, ok := readPacket(t, client)
			if seq != 2 || !bytes.Equal(ok, []byte{0, 0, 0, 2, 0, 0, 0}) {
				t.Errorf("the welcome: %d %x", seq, ok)
			}

			raw, pending := c.Raw()
			if len(pending) != 0 {
				t.Errorf("pending %q", pending)
			}
			if _, err := raw.Write([]byte{9, 0, 0, 0, myComQuery, 'S', 'E', 'L', 'E', 'C', 'T', ' ', '1'}); err != nil {
				t.Fatal(err)
			}
			if seq, first := readPacket(t, raw); seq != 1 || !bytes.Equal(first, []byte{1}) {
				t.Errorf("relayed: %d %x", seq, first)
			}
		})
	}
}

// MyDial fails as ErrUnreachable on a server that refuses Beacon's address in place of greeting it.
func TestMyDialRefused(t *testing.T) {
	s := server(MySQL, serve(t, (&myFake{refuse: 1130}).serve))
	if _, err := MyDial(t.Context(), s); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "1130 Host") {
		t.Errorf("%v", err)
	}
	if _, err := MyDial(t.Context(), server(MySQL, "127.0.0.1:1")); !errors.Is(err, ErrUnreachable) {
		t.Errorf("nothing listening: %v", err)
	}
}

// MyRefuse's ERR packet, and MyWelcome's refusal of a PostgreSQL connection.
func TestMyRefuse(t *testing.T) {
	var out bytes.Buffer
	if err := MyRefuse(&out, 2, 1045, "28000", "no access rule lets alice use shop"); err != nil {
		t.Fatal(err)
	}
	seq, pkt := readPacket(t, &out)
	if seq != 2 || *myServerError(pkt) != (ServerError{Code: "1045", State: "28000", Message: "no access rule lets alice use shop"}) {
		t.Errorf("%d %q", seq, pkt)
	}
	out.Reset()
	if err := MyRefuse(&out, 0, 2003, "bad", "the server is down"); err != nil {
		t.Fatal(err)
	}
	if _, pkt := readPacket(t, &out); myServerError(pkt).State != "HY000" {
		t.Errorf("a state not of 5 characters: %q", pkt)
	}
	if err := MyWelcome(&out, MyHello{}, &Conn{engine: Postgres}); !errors.Is(err, ErrClient) {
		t.Errorf("a PostgreSQL connection: %v", err)
	}
}
