package tds

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLogin7(t *testing.T) {
	l := Login7{TDSVersion: Version74, PacketSize: 8000, ClientVersion: 7, PID: 42, Option1: 0xe0, Option2: 0x83, TypeFlags: 0x20, Option3: 0x10,
		TimeZone: -60, LCID: 0x0409, Host: "laptop", User: "ro", Password: "pä55-w0rd", App: "sqlcmd", Server: "db.example.com",
		Library: "ODBC", Language: "us_english", Database: "orders", ClientID: [6]byte{1, 2, 3, 4, 5, 6}}
	b := l.Bytes()
	if bytes.Contains(b, UCS2("pä55-w0rd")) {
		t.Fatal("the password is in LOGIN7 as it is")
	}
	got, sspi, err := ParseLogin7(b)
	if err != nil || sspi {
		t.Fatalf("%+v %t %v", got, sspi, err)
	}
	want := l
	want.Password, want.Option2, want.Option3 = "", 0x03, 0x00 // integrated security and extensions are never asked for
	if got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	// Windows authentication: its flag, or SSPI data
	b[25] |= 0x80
	if _, sspi, _ := ParseLogin7(b); !sspi {
		t.Error("integrated security")
	}
	for _, bad := range [][]byte{nil, b[:50], append(b, 0)} {
		if _, _, err := ParseLogin7(bad); err == nil {
			t.Errorf("%d bytes read", len(bad))
		}
	}
	if probe := Login("beacon-probe", "probe", "pw", "shop", "db"); int(binary.LittleEndian.Uint32(probe)) != len(probe) {
		t.Error("Login's length")
	}
}

// value is a value's bytes as a row has them.
func values(parts ...[]byte) *Tokens {
	return TokensOf(bytes.Join(parts, nil))
}

func le16(n int) []byte { return binary.LittleEndian.AppendUint16(nil, uint16(n)) }
func le32(n int) []byte { return binary.LittleEndian.AppendUint32(nil, uint32(n)) }

func TestText(t *testing.T) {
	text := UCS2("hello")
	for _, c := range []struct {
		name string
		col  Column
		b    []byte
		want string // "<nil>" for NULL
	}{
		{"int", Column{Type: 0x38}, le32(-5), "-5"},
		{"intn null", Column{Type: 0x26, Size: 4}, []byte{0}, "<nil>"},
		{"bitn", Column{Type: 0x68, Size: 1}, []byte{1, 1}, "1"},
		{"float", Column{Type: 0x3e}, binary.LittleEndian.AppendUint64(nil, 0x3ff8000000000000), "1.5"},
		{"decimal", Column{Type: 0x6a, Scale: 3}, []byte{5, 0, 0x39, 0x30, 0, 0}, "-12.345"},
		{"money", Column{Type: 0x3c}, append(le32(0), le32(12345)...), "1.2345"},
		{"smallmoney", Column{Type: 0x7a}, le32(-25000), "-2.5000"},
		{"moneyn null", Column{Type: 0x6e, Size: 8}, []byte{0}, "<nil>"},
		{"datetime", Column{Type: 0x3d}, append(le32(45631), le32(300*3600+1)...), "2024-12-07 01:00:00.003"},
		{"smalldatetime", Column{Type: 0x3a}, append(le16(45631), le16(90)...), "2024-12-07 01:30:00"},
		{"date", Column{Type: 0x28}, []byte{3, 0x9a, 0x47, 0x0b}, "2024-12-07"},
		{"time(3)", Column{Type: 0x29, Scale: 3}, []byte{4, 0xd8, 0xf0, 0x36, 0x00}, "01:00:00.600"},
		{"datetimeoffset(0)", Column{Type: 0x2b, Scale: 0}, []byte{8, 0x10, 0x0e, 0x00, 0x9a, 0x47, 0x0b, 0x3c, 0x00}, "2024-12-07 02:00:00 +01:00"},
		{"guid", Column{Type: 0x24, Size: 16}, append([]byte{16}, 0xff, 0x19, 0x96, 0x6f, 0x86, 0x8b, 0x11, 0xd0, 0xb4, 0x2d, 0, 0xc0, 0x4f, 0xc9, 0x64, 0xff),
			"6F9619FF-8B86-D011-B42D-00C04FC964FF"},
		{"nvarchar", Column{Type: 0xe7, Size: 100}, append(le16(len(text)), text...), "hello"},
		{"varchar latin-1", Column{Type: 0xa7, Size: 10}, append(le16(3), 'c', 0xe9, '!'), "cé!"},
		{"varchar null", Column{Type: 0xa7, Size: 10}, le16(0xffff), "<nil>"},
		{"varbinary", Column{Type: 0xa5, Size: 10}, append(le16(2), 0xde, 0xad), "0xDEAD"},
		{"nvarchar(max)", Column{Type: 0xe7, PLP: true}, bytes.Join([][]byte{binary.LittleEndian.AppendUint64(nil, uint64(len(text))), le32(4), text[:4],
			le32(len(text) - 4), text[4:], le32(0)}, nil), "hello"},
		{"ntext", Column{Type: 0x63}, bytes.Join([][]byte{{16}, make([]byte, 16), make([]byte, 8), le32(len(text)), text}, nil), "hello"},
		{"ntext null", Column{Type: 0x63}, []byte{0}, "<nil>"},
		{"xml", Column{Type: 0xf1}, bytes.Join([][]byte{binary.LittleEndian.AppendUint64(nil, 0xfffffffffffffffe), le32(len(text)), text, le32(0)}, nil), "hello"},
		{"sql_variant int", Column{Type: 0x62}, bytes.Join([][]byte{le32(6), {0x38, 0}, le32(7)}, nil), "7"},
		{"sql_variant nvarchar", Column{Type: 0x62}, bytes.Join([][]byte{le32(2 + 7 + len(text)), {0xe7, 7}, make([]byte, 7), text}, nil), "hello"},
		{"sql_variant null", Column{Type: 0x62}, le32(0), "<nil>"},
	} {
		v, _, err := values(c.b).Text(c.col, 0)
		got := "<nil>"
		if v != nil {
			got = *v
		}
		if err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
		// passing over the value reads it all, as reading it does
		tk := values(c.b, []byte{0x42})
		if err := tk.SkipValue(c.col); err != nil {
			t.Errorf("%s: skip: %v", c.name, err)
		} else if k, _ := tk.Kind(); k != 0x42 {
			t.Errorf("%s: skip left %x", c.name, k)
		}
	}
	// kept to a length: the start, and that it was cut
	long := UCS2(strings.Repeat("x", 100))
	v, cut, err := values(append(le16(len(long)), long...)).Text(Column{Type: 0xe7, Size: 200}, 20)
	if err != nil || !cut || *v != strings.Repeat("x", 10) {
		t.Errorf("kept: %q %t %v", *v, cut, err)
	}
	// a sql_variant longer than any is not TDS, and its length costs nothing: a client's RPC parameter
	// says it as a server's row does
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, _, err = values(le32(64<<20), []byte{0x38, 0}).Text(Column{Type: 0x62}, 100)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrProtocol) || after.TotalAlloc-before.TotalAlloc > 1<<20 {
		t.Errorf("a sql_variant of 64 MiB: %v, %d bytes taken", err, after.TotalAlloc-before.TotalAlloc)
	}
}

func TestTypeName(t *testing.T) {
	for typ, want := range map[byte]string{0x38: "int", 0xe7: "nvarchar", 0x2a: "datetime2", 0x62: "sql_variant", 0xf0: "clr", 0x26: "int", 0x99: "0x99"} {
		if got := TypeName(typ); got != want {
			t.Errorf("%x: %s", typ, got)
		}
	}
}

// Whatever a server sends, reading it does not panic.
func FuzzTokens(f *testing.F) {
	f.Add([]byte{0x81, 1, 0, 0, 0, 0, 0, 1, 0, 0x26, 4, 1, 'a', 0, 0xd1, 4, 1, 0, 0, 0, 0xfd, 0x10, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0})
	f.Add([]byte{0x81, 1, 0, 0, 0, 0, 0, 1, 0, 0x62, 0, 0, 0, 0, 0, 0xd1, 6, 0, 0, 0, 0x38, 0, 7, 0, 0, 0})
	f.Fuzz(func(_ *testing.T, b []byte) {
		t := TokensOf(b)
		var cols []Column
		for range 100 {
			kind, err := t.Kind()
			if err != nil || kind < 0 {
				return
			}
			switch kind {
			case TokenColMetadata:
				if cols, err = t.Columns(); err != nil {
					return
				}
			case TokenRow, TokenNBCRow:
				if t.Row(cols, kind == TokenNBCRow, func(i int, null bool) error {
					if null {
						return nil
					}
					_, _, err := t.Text(cols[i], 1<<10)
					return err
				}) != nil {
					return
				}
			default:
				if ok, err := t.SkipToken(kind); !ok || err != nil {
					return
				}
			}
		}
	})
}

// replyPackets is a server's side of a connection that wraps its handshake in REPLY packets rather than
// PRELOGIN ones, as some servers do.
type replyPackets struct{ net.Conn }

func (r replyPackets) Write(b []byte) (int, error) {
	if len(b) >= 8 && b[0] == TypePrelogin {
		b = append([]byte{TypeReply}, b[1:]...)
	}
	return r.Conn.Write(b)
}

// TestHandshakeAndRecords: the TLS handshake inside TDS, its server's flights in PRELOGIN packets or in
// REPLY packets; after it, each TDS packet of a message of several goes in a TLS record of its own, as
// SQL Server reads them.
func TestHandshakeAndRecords(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	srvCfg := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	for _, reply := range []bool{false, true} {
		client, server := net.Pipe()
		records := make(chan []int, 1)
		go func() {
			defer func() { _ = server.Close() }()
			conn := server
			if reply {
				conn = replyPackets{server}
			}
			tc, err := Handshake(context.Background(), conn, bufio.NewReader(server), false, srvCfg)
			if err != nil {
				records <- nil
				return
			}
			var sizes []int
			b := make([]byte, 1<<16)
			for len(sizes) < 3 {
				n, err := tc.Read(b) // one record at most
				if err != nil {
					break
				}
				if int(binary.BigEndian.Uint16(b[2:])) != n {
					sizes = append(sizes, -n) // a record that is not one whole packet
					continue
				}
				sizes = append(sizes, n)
			}
			records <- sizes
		}()
		cfg := &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
		tc, err := Handshake(context.Background(), client, bufio.NewReader(client), true, cfg)
		if err != nil {
			t.Fatalf("REPLY packets %t: %v", reply, err)
		}
		c := &Conn{W: tc, Size: PacketSize}
		if err := c.Send(TypeBatch, make([]byte, 2*PacketSize)); err != nil {
			t.Fatal(err)
		}
		if got := <-records; fmt.Sprint(got) != fmt.Sprint([]int{PacketSize, PacketSize, 16 + 8}) {
			t.Errorf("REPLY packets %t: records of %v bytes, want a packet each", reply, got)
		}
		_ = client.Close()
	}
}
