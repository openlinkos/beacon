package wiretest

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/openlinkos/beacon/internal/tds"
)

// SQLServer is a fake SQL Server (16.0) wanting user and password (SQL Server authentication), its
// encryption encrypt (tds.EncryptOff: it can encrypt, and does LOGIN7 alone unless asked for more;
// tds.EncryptNotSup; tds.EncryptReq: it encrypts everything), with cfg's certificate. It answers SQL
// batches and sp_executesql: SELECT 1; SELECT * FROM t (a row of nvarchar, datetime2, decimal,
// uniqueidentifier, varbinary(max), money, bit, and a row of NULLs); UPDATE t SET x = 1 (3 rows); SELECT
// bad (error 207); USE other (the database changes); WAITFOR DELAY (two seconds); CREATE LOGIN; and an
// attention. Over TLS it reads a TDS packet from each record, as SQL Server does, and hangs up on a
// record that holds anything else. Saw notes each LOGIN7 ("login USER database DB app APP") and each
// statement after it.
func SQLServer(t *testing.T, user, password string, encrypt byte, cfg *tls.Config) *Server {
	t.Helper()
	return serve(t, cfg, false, func(s *Server, c net.Conn) { tdsConn(s, c, user, password, encrypt, cfg) })
}

func ucs2(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

func fromUCS2(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

func bvarchar(s string) []byte {
	return append([]byte{byte(len(utf16.Encode([]rune(s))))}, ucs2(s)...)
}

func tdsTok(kind byte, body []byte) []byte {
	return append(binary.LittleEndian.AppendUint16([]byte{kind}, uint16(len(body))), body...)
}

func tdsDone(status uint16, count uint64) []byte {
	b := binary.LittleEndian.AppendUint16([]byte{0xfd}, status)
	b = binary.LittleEndian.AppendUint16(b, 0xc1)
	return binary.LittleEndian.AppendUint64(b, count)
}

func tdsMessage(kind byte, number int32, class byte, msg string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(number))
	b = append(b, 1, class)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(utf16.Encode([]rune(msg)))))
	b = append(b, ucs2(msg)...)
	b = append(b, bvarchar("fake")...)
	b = append(b, bvarchar("")...)
	b = binary.LittleEndian.AppendUint32(b, 1)
	return tdsTok(kind, b)
}

func tdsEnv(typ byte, now, was string) []byte {
	return tdsTok(0xe3, append(append([]byte{typ}, bvarchar(now)...), bvarchar(was)...))
}

func tdsLoginAck() []byte {
	b := binary.BigEndian.AppendUint32([]byte{1}, tds.Version74)
	b = append(b, bvarchar("Microsoft SQL Server\x00\x00")...) // padded with NULs, as SQL Server 2022 sends it
	return tdsTok(0xad, append(b, 16, 0, 0x10, 0x27))          // 16.0.4135
}

// column is a column of COLMETADATA: its TYPE_INFO and its name.
type column struct {
	info []byte
	name string
}

var collation = []byte{0x09, 0x04, 0xd0, 0x00, 0x34}

func tdsColumns(cols ...column) []byte {
	b := binary.LittleEndian.AppendUint16([]byte{0x81}, uint16(len(cols)))
	for _, c := range cols {
		b = binary.LittleEndian.AppendUint32(b, 0) // user type
		b = binary.LittleEndian.AppendUint16(b, 1) // nullable
		b = append(append(b, c.info...), bvarchar(c.name)...)
	}
	return b
}

func join(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// tdsAnswer is the fake's answer to a statement.
func tdsAnswer(q string) []byte {
	intn := column{[]byte{0x26, 4}, "one"}
	switch strings.TrimSpace(q) {
	case "SELECT 1":
		return join(tdsColumns(intn), []byte{0xd1, 4, 1, 0, 0, 0}, tdsDone(0x10, 1))
	case "SELECT * FROM t":
		cols := tdsColumns(
			column{append([]byte{0xe7, 100, 0}, collation...), "name"},
			column{[]byte{0x2a, 7}, "created"},
			column{[]byte{0x6a, 5, 10, 2}, "price"},
			column{[]byte{0x24, 16}, "id"},
			column{[]byte{0xa5, 0xff, 0xff}, "data"},
			column{[]byte{0x6e, 8}, "cost"},
			column{[]byte{0x68, 1}, "ok"},
		)
		name := ucs2("ä1")
		row := append([]byte{0xd1}, binary.LittleEndian.AppendUint16(nil, uint16(len(name)))...)
		row = append(row, name...)
		// 2026-12-07 09:30:00.1234567: 100ns units since midnight in five bytes, days since 0001-01-01 in three
		units := uint64((9*3600+30*60)*10_000_000 + 1234567)
		days := uint32(time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC).Unix()/86400 + 719162) // 719162 days from 0001-01-01 to 1970
		row = append(row, 8)
		row = append(row, byte(units), byte(units>>8), byte(units>>16), byte(units>>24), byte(units>>32))
		row = append(row, byte(days), byte(days>>8), byte(days>>16))
		row = append(row, 5, 1, 0xd2, 0x04, 0, 0)                                                                             // 12.34
		row = append(row, 16, 0xff, 0x19, 0x96, 0x6f, 0x86, 0x8b, 0x11, 0xd0, 0xb4, 0x2d, 0x00, 0xc0, 0x4f, 0xc9, 0x64, 0xff) // 6F9619FF-8B86-D011-B42D-00C04FC964FF
		row = append(row, 0xfe, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff)                                                     // a varbinary(max) of unknown length
		row = append(row, 2, 0, 0, 0, 1, 2, 0, 0, 0, 0)                                                                       // in chunks: 01 02, then none
		row = append(row, 8, 0, 0, 0, 0, 0x10, 0x27, 0, 0)                                                                    // money 1.0000
		row = append(row, 1, 1)                                                                                               // bit 1
		nulls := []byte{0xd2, 0x7f}                                                                                           // NBCROW: all seven NULL
		return join(cols, row, nulls, tdsDone(0x10, 2))
	case "UPDATE t SET x = 1":
		return tdsDone(0x10, 3)
	case "SELECT bad":
		return join(tdsMessage(0xaa, 207, 16, "Invalid column name 'bad'."), tdsDone(0x02, 0))
	case "USE other":
		return join(tdsEnv(1, "other", "orders"), tdsMessage(0xab, 5701, 0, "Changed database context to 'other'."), tdsDone(0, 0))
	}
	switch {
	case strings.HasPrefix(q, "WAITFOR"):
		time.Sleep(2 * time.Second)
		return tdsDone(0, 0)
	case strings.HasPrefix(q, "CREATE LOGIN"):
		return tdsDone(0, 0)
	}
	return join(tdsMessage(0xaa, 102, 15, "Incorrect syntax near '"+q+"'."), tdsDone(0x02, 0))
}

// packetRecords reads TDS over TLS as SQL Server does: a record at a time, each holding one whole TDS
// packet, as SQL Server's own clients send them (go-mssqldb found SQL Server dropping the connection when
// Go's TLS split a packet across records). Any other record, and it hangs up.
type packetRecords struct {
	tc   *tls.Conn
	saw  *Server
	left []byte
}

func (r *packetRecords) Read(b []byte) (int, error) {
	if len(r.left) == 0 {
		rec := make([]byte, 1<<16)
		n, err := r.tc.Read(rec) // a TLS connection's Read gives one record's data at most
		if err != nil {
			return 0, err
		}
		if n < 8 || int(binary.BigEndian.Uint16(rec[2:])) != n {
			r.saw.note("a TLS record that is not one TDS packet")
			return 0, io.ErrUnexpectedEOF
		}
		r.left = rec[:n]
	}
	n := copy(b, r.left)
	r.left = r.left[n:]
	return n, nil
}

// tdsLogin reads a LOGIN7's user, password (its obfuscation undone), application and database.
func tdsLogin(b []byte) (user, password, app, database string) {
	field := func(i int) []byte {
		off, n := binary.LittleEndian.Uint16(b[36+4*i:]), binary.LittleEndian.Uint16(b[38+4*i:])
		return b[off : int(off)+2*int(n)]
	}
	pw := append([]byte(nil), field(2)...)
	for i, c := range pw {
		c ^= 0xa5
		pw[i] = c<<4 | c>>4
	}
	return fromUCS2(field(1)), fromUCS2(pw), fromUCS2(field(3)), fromUCS2(field(8))
}

func tdsConn(s *Server, c net.Conn, user, password string, encrypt byte, cfg *tls.Config) {
	rd := bufio.NewReader(c)
	srv := &tds.Conn{W: c, R: rd, Size: tds.PacketSize}
	pre, err := srv.Read(tds.TypePrelogin)
	if err != nil {
		return
	}
	opts, err := tds.PreloginOptions(pre)
	if err != nil || len(opts[0x01]) != 1 {
		return
	}
	ask, reply := opts[0x01][0], encrypt
	if ask == tds.EncryptOn && encrypt != tds.EncryptNotSup {
		reply = tds.EncryptOn
	}
	if srv.Send(tds.TypeReply, tds.PreloginBody(reply)) != nil {
		return
	}
	mode, err := tds.Settle(ask, reply)
	if err != nil {
		return
	}
	if mode != tds.Plain {
		tc, err := tds.Handshake(context.Background(), c, rd, false, cfg)
		if err != nil {
			return
		}
		srv.W, srv.R = tc, &packetRecords{tc: tc, saw: s}
	}
	login, err := srv.Read(tds.TypeLogin7)
	if err != nil {
		return
	}
	if mode == tds.LoginOnly {
		srv.W, srv.R = c, rd
	}
	u, p, app, db := tdsLogin(login)
	s.note("login " + u + " database " + db + " app " + app)
	if u != user || p != password {
		_ = srv.Send(tds.TypeReply, join(tdsMessage(0xaa, 18456, 14, "Login failed for user '"+u+"'."), tdsDone(0x02, 0)))
		return
	}
	if db == "" {
		db = "master"
	}
	if srv.Send(tds.TypeReply, join(tdsEnv(1, db, "master"), tdsMessage(0xab, 5701, 0, "Changed database context to '"+db+"'."),
		tdsLoginAck(), tdsEnv(4, "4096", "4096"), tdsDone(0, 0))) != nil {
		return
	}
	for {
		m := tds.NewMessage(srv.R, 0, 0)
		b, err := io.ReadAll(m)
		if err != nil {
			return
		}
		var q string
		switch m.Type() {
		case tds.TypeBatch:
			q = fromUCS2(b[binary.LittleEndian.Uint32(b):])
		case tds.TypeRPC: // sp_executesql: its first parameter, an nvarchar(max) in chunks
			rest := b[binary.LittleEndian.Uint32(b):]
			if len(rest) < 6 || binary.LittleEndian.Uint16(rest) != 0xffff || binary.LittleEndian.Uint16(rest[2:]) != 10 {
				_ = srv.Send(tds.TypeReply, join(tdsMessage(0xaa, 2812, 16, "Could not find stored procedure."), tdsDone(0x02, 0)))
				continue
			}
			rest = rest[6:]
			rest = rest[1+2*int(rest[0])+1:] // the name and the status
			rest = rest[1+2+5:]              // nvarchar(max): its type, length and collation
			rest = rest[8:]                  // the length of it all
			var text []byte
			for {
				n := binary.LittleEndian.Uint32(rest)
				rest = rest[4:]
				if n == 0 {
					break
				}
				text = append(text, rest[:n]...)
				rest = rest[n:]
			}
			q = fromUCS2(text)
		case tds.TypeAttention:
			_ = srv.Send(tds.TypeReply, tdsDone(0x20, 0))
			continue
		default:
			return
		}
		s.note(q)
		if srv.Send(tds.TypeReply, tdsAnswer(q)) != nil {
			return
		}
	}
}
