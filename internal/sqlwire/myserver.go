package sqlwire

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
)

// MySQL's protocol, the server's side, as Beacon answers a person's own client (mysql) through a tunnel
// that is already encrypted: Beacon dials the server and reads its greeting first, greets the client as
// the server would (without TLS or compression, and with a nonce of its own), reads the client's answer
// for its user, database and capabilities, signs in to the server with the kept login asking for the
// client's capabilities, and tells the client it is signed in; the caller then relays the bytes.

// MyPending is a connection to a MySQL server that has greeted Beacon, before Beacon signs in.
type MyPending struct {
	c      *Conn
	s      Server
	cfg    *tls.Config
	g      myGreeting
	signed bool
}

// MyDial dials s and reads the server's greeting (an ERR in its place is ErrUnreachable, with the
// server's code and message). ctx bounds it.
func MyDial(ctx context.Context, s Server) (*MyPending, error) {
	cfg, err := s.tlsConfig()
	if err != nil {
		return nil, err
	}
	raw, err := s.dial(ctx)
	if err != nil {
		return nil, err
	}
	p := &MyPending{c: newConn(MySQL, raw), s: s, cfg: cfg}
	err = p.c.bounded(ctx, "the greeting of "+s.Address, func() error {
		var err error
		p.g, err = p.c.myGreet()
		return err
	})
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	return p, nil
}

// Close closes the connection to the server; after SignIn, the Conn it returned is the caller's to
// close instead.
func (p *MyPending) Close() error {
	if p.signed {
		return nil
	}
	return p.c.conn.Close()
}

// MyHello is a client's answer to Beacon's greeting: its user and database, and what it asked for.
type MyHello struct {
	User, Database string
	Caps           uint32 // the client's capability flags
	Charset        byte
	MaxPacket      uint32
	Seq            byte // the sequence number Beacon's answer to it (OK or ERR) carries
}

// Greet sends the client a greeting mirroring the server's (its protocol, version string, connection
// ID, character set, status flags and capabilities, less CLIENT_SSL, CLIENT_COMPRESS and
// CLIENT_ZSTD_COMPRESSION_ALGORITHM), with a fresh random 20-byte nonce and the authentication plugin
// mysql_native_password, and reads the client's HandshakeResponse41: its user, database, capabilities,
// character set and largest packet. The authentication data, any plugin's name and the connection's
// attributes are passed over, never kept. A client that asks for TLS (CLIENT_SSL), speaks the protocol
// of MySQL 4.0 or before, or sends something else is ErrClient. It reads no more than the client's
// answer. The caller sets deadlines on client.
func (p *MyPending) Greet(client net.Conn) (MyHello, error) {
	nonce := make([]byte, 20)
	_, _ = rand.Read(nonce)
	for i := range nonce { // printable, and never a NUL, as servers make theirs
		nonce[i] = '!' + nonce[i]%94
	}
	caps := p.g.caps &^ (MyClientSSL | MyClientCompress | MyClientZstdCompression | MyClientOptionalMetadata)
	g := append([]byte{myGreetingVersion}, p.g.version...)
	g = binary.LittleEndian.AppendUint32(append(g, 0), p.g.connID)
	g = append(append(g, nonce[:8]...), 0)
	g = binary.LittleEndian.AppendUint16(g, uint16(caps))
	g = binary.LittleEndian.AppendUint16(append(g, p.g.charset), p.g.status)
	g = binary.LittleEndian.AppendUint16(g, uint16(caps>>16))
	if caps&MyClientPluginAuth != 0 {
		g = append(g, byte(len(nonce)+1))
	} else {
		g = append(g, 0)
	}
	g = append(append(g, make([]byte, 10)...), nonce[8:]...)
	g = append(g, 0)
	if caps&MyClientPluginAuth != 0 {
		g = append(append(g, myNativePassword...), 0)
	}
	var seq byte
	if _, err := client.Write(myPackets(nil, &seq, g)); err != nil {
		return MyHello{}, fmt.Errorf("%w: %w", ErrClient, err)
	}
	return readHello(client)
}

// readHello reads a client's HandshakeResponse41: its capabilities, its largest packet, its character
// set and a filler (32 bytes), its user ended by a NUL, its authentication data (passed over), and, as
// its capabilities say, its database ended by a NUL, its plugin's name and its attributes (passed
// over). A client asking for TLS sends the first 32 bytes alone, with CLIENT_SSL.
func readHello(client io.Reader) (MyHello, error) {
	var h [4]byte
	if _, err := io.ReadFull(client, h[:]); err != nil {
		return MyHello{}, fmt.Errorf("%w: %w", ErrClient, err)
	}
	n := int(h[0]) | int(h[1])<<8 | int(h[2])<<16
	if h[3] != 1 || n < 4 || n > maxSignIn {
		return MyHello{}, fmt.Errorf("%w: not an answer to a MySQL greeting", ErrClient)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(client, b); err != nil {
		return MyHello{}, fmt.Errorf("%w: %w", ErrClient, err)
	}
	caps := binary.LittleEndian.Uint32(b)
	switch {
	case caps&MyClientProtocol41 == 0:
		return MyHello{}, fmt.Errorf("%w: the client speaks the protocol of MySQL 4.0 or before", ErrClient)
	case caps&MyClientSSL != 0:
		return MyHello{}, fmt.Errorf("%w: the client asks for TLS; the tunnel is encrypted already (--ssl-mode=DISABLED)", ErrClient)
	case len(b) < 33:
		return MyHello{}, fmt.Errorf("%w: a short answer to the greeting", ErrClient)
	}
	hello := MyHello{Caps: caps, MaxPacket: binary.LittleEndian.Uint32(b[4:]), Charset: b[8], Seq: h[3] + 1}
	user, rest, ok := cutNUL(b[32:])
	if !ok {
		return MyHello{}, fmt.Errorf("%w: an answer to the greeting without a user", ErrClient)
	}
	hello.User = string(user)
	if rest, ok = skipAuthData(rest, caps); !ok {
		return MyHello{}, fmt.Errorf("%w: unreadable authentication data", ErrClient)
	}
	if caps&MyClientConnectWithDB != 0 && len(rest) > 0 {
		database, _, ok := cutNUL(rest)
		if !ok {
			return MyHello{}, fmt.Errorf("%w: a database without its NUL", ErrClient)
		}
		hello.Database = string(database)
	}
	return hello, nil
}

// skipAuthData passes over the authentication data of a client's answer to the greeting, as its
// capabilities say it is sent: after a length-encoded length, after a length byte, or ended by a NUL.
func skipAuthData(b []byte, caps uint32) ([]byte, bool) {
	switch {
	case caps&MyClientPluginAuthLenenc != 0:
		n, rest, ok := MyLenenc(b)
		if !ok || uint64(len(rest)) < n {
			return nil, false
		}
		return rest[n:], true
	case caps&MyClientSecureConnection != 0:
		if len(b) < 1 || len(b) < 1+int(b[0]) {
			return nil, false
		}
		return b[1+int(b[0]):], true
	}
	_, rest, ok := cutNUL(b)
	return rest, ok
}

// SignIn signs in to the server as l to database, asking for the capabilities the client asked for
// (h.Caps) less SSL, compression, connection attributes and multi-factor authentication, with what
// signing in needs (PROTOCOL_41, SECURE_CONNECTION, PLUGIN_AUTH, CONNECT_WITH_DB with a database, SSL
// when s.TLS is on); those the server offers. It signs in with the client's character set and largest
// packet, so that both connections agree on the same capabilities for what follows (DEPRECATE_EOF,
// QUERY_ATTRIBUTES, MULTI_RESULTS and the rest pass through untouched). It authenticates as Connect
// does. The Conn it returns is for relaying (Raw); Query refuses on it. ctx bounds it.
func (p *MyPending) SignIn(ctx context.Context, h MyHello, l Login, database string) (*Conn, error) {
	if p.signed {
		return nil, fmt.Errorf("%w: signed in already", ErrClient)
	}
	p.signed = true
	caps := h.Caps &^ (MyClientSSL | MyClientCompress | MyClientZstdCompression | MyClientOptionalMetadata | MyClientConnectAttrs |
		MyClientMultiFactorAuth)
	charset, maxPacket := h.Charset, h.MaxPacket
	if charset == 0 {
		charset = myUTF8MB4
	}
	if maxPacket == 0 {
		maxPacket = maxMessage
	}
	err := p.c.bounded(ctx, "signing in to "+p.s.Address, func() error {
		return p.c.mySignIn(ctx, p.cfg, p.g, l, database, caps, charset, maxPacket)
	})
	if err != nil {
		_ = p.c.conn.Close()
		return nil, err
	}
	p.c.relay = true
	return p.c, nil
}

// MyWelcome tells the client it is signed in: an OK packet numbered h.Seq, with the status flags of the
// server's own OK (c's).
func MyWelcome(client io.Writer, h MyHello, c *Conn) error {
	if c == nil || c.engine != MySQL {
		return fmt.Errorf("%w: not a connection to a MySQL server", ErrClient)
	}
	ok := binary.LittleEndian.AppendUint16([]byte{0x00, 0, 0}, c.status&^mySessionStateChanged)
	ok = append(ok, 0, 0) // warnings
	seq := h.Seq
	if _, err := client.Write(myPackets(nil, &seq, ok)); err != nil {
		return fmt.Errorf("%w: %w", ErrClient, err)
	}
	return nil
}

// MyRefuse sends the client an ERR packet: numbered seq, with the error's code, a 5-character SQLSTATE
// (HY000 when state is not 5 characters) and the message.
func MyRefuse(client io.Writer, seq byte, code uint16, state, message string) error {
	if len(state) != 5 {
		state = "HY000"
	}
	pkt := binary.LittleEndian.AppendUint16([]byte{0xff}, code)
	pkt = append(append(append(pkt, '#'), state...), message...)
	if _, err := client.Write(myPackets(nil, &seq, pkt)); err != nil {
		return fmt.Errorf("%w: %w", ErrClient, err)
	}
	return nil
}
