package sqlwire

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
)

// PostgreSQL's protocol, the server's side, as Beacon answers a person's own client (psql) through a
// tunnel that is already encrypted: requests for encryption are answered N, a startup message is read
// for its user, database and parameters, and once Beacon has signed in to the server for the client,
// the client is told it is signed in with what the server said while Beacon signed in. A cancel request
// is forwarded to the server on a connection of its own, as a client would send it.

// PGStartup is what a client asked for in its first packets.
type PGStartup struct {
	Params  map[string]string // user, database, application_name, …, as the client sent them (no _pq_. options)
	Minor   uint16            // the protocol's minor version the client asked for
	Options []string          // the _pq_. options it asked for
	Cancel  []byte            // a CancelRequest's 16 bytes, when that is what came (Params nil)
}

// PGAccept reads a client's first packets as a server: an SSLRequest or a GSSENCRequest is answered N
// and the next packet read; then a startup message (protocol 3.x) or a CancelRequest. Anything else (TLS
// at once, protocol 2, a packet over 10000 bytes) is ErrClient. It reads no more than those packets.
// The caller sets deadlines.
func PGAccept(client net.Conn) (PGStartup, error) {
	for range 3 { // a GSSENCRequest, an SSLRequest, then the startup message
		pkt, err := pgReadFirst(client)
		if err != nil {
			return PGStartup{}, err
		}
		code := binary.BigEndian.Uint32(pkt[4:])
		switch {
		case len(pkt) == 8 && (code == pgSSLRequest || code == pgGSSENCRequest):
			if _, err := client.Write([]byte{'N'}); err != nil {
				return PGStartup{}, fmt.Errorf("%w: %w", ErrClient, err)
			}
		case code == pgCancelRequest:
			if len(pkt) != 16 {
				return PGStartup{}, fmt.Errorf("%w: a cancel request of %d bytes", ErrClient, len(pkt))
			}
			return PGStartup{Cancel: pkt}, nil
		case code>>16 == 3:
			return pgParseStartup(pkt)
		default:
			return PGStartup{}, fmt.Errorf("%w: not a startup message of protocol 3 (code %d)", ErrClient, code)
		}
	}
	return PGStartup{}, fmt.Errorf("%w: too many requests for encryption", ErrClient)
}

// pgReadFirst reads one of a client's first packets, whole: its length (which counts itself), its code
// and the rest.
func pgReadFirst(client io.Reader) ([]byte, error) {
	var h [4]byte
	if _, err := io.ReadFull(client, h[:]); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrClient, err)
	}
	if h[0] == 0x16 {
		return nil, fmt.Errorf("%w: the client starts TLS at once (direct TLS), which Beacon does not answer", ErrClient)
	}
	n := binary.BigEndian.Uint32(h[:])
	if n < 8 || n > maxStartup {
		return nil, fmt.Errorf("%w: not a PostgreSQL startup packet (length %d)", ErrClient, n)
	}
	pkt := make([]byte, n)
	copy(pkt, h[:])
	if _, err := io.ReadFull(client, pkt[4:]); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrClient, err)
	}
	return pkt, nil
}

// pgParseStartup reads a startup message: its version, then names and values, each ended by a NUL, the
// list by another.
func pgParseStartup(pkt []byte) (PGStartup, error) {
	st := PGStartup{Params: map[string]string{}, Minor: uint16(binary.BigEndian.Uint32(pkt[4:]))}
	rest := pkt[8:]
	for len(rest) > 0 && rest[0] != 0 {
		k, after, ok := cutNUL(rest)
		if !ok {
			return PGStartup{}, fmt.Errorf("%w: an unreadable startup message", ErrClient)
		}
		v, after, ok := cutNUL(after)
		if !ok {
			return PGStartup{}, fmt.Errorf("%w: an unreadable startup message", ErrClient)
		}
		if name, ok := strings.CutPrefix(string(k), "_pq_."); ok {
			st.Options = append(st.Options, "_pq_."+name)
		} else {
			st.Params[string(k)] = string(v)
		}
		rest = after
	}
	if len(rest) == 0 {
		return PGStartup{}, fmt.Errorf("%w: a startup message without its last NUL", ErrClient)
	}
	return st, nil
}

// PGWelcome tells the client it is signed in, with what c (Beacon's connection to the server) learnt
// signing in: NegotiateProtocolVersion first when the client asked for a minor version above 0 or for
// _pq_. options (minor 0, and the options as not recognised), then AuthenticationOk, every
// ParameterStatus the server sent, its BackendKeyData, and ReadyForQuery with the server's transaction
// status.
func PGWelcome(client io.Writer, st PGStartup, c *Conn) error {
	if c == nil || c.engine != Postgres {
		return fmt.Errorf("%w: not a connection to a PostgreSQL server", ErrClient)
	}
	var b []byte
	if st.Minor > 0 || len(st.Options) > 0 {
		body := binary.BigEndian.AppendUint32(nil, 0)
		body = binary.BigEndian.AppendUint32(body, uint32(len(st.Options)))
		for _, o := range st.Options {
			body = append(append(body, o...), 0)
		}
		b = pgMessage(b, 'v', body)
	}
	b = pgMessage(b, 'R', binary.BigEndian.AppendUint32(nil, 0))
	for _, p := range c.params {
		b = pgMessage(b, 'S', append(append(append([]byte(p[0]), 0), p[1]...), 0))
	}
	if c.key != nil {
		b = pgMessage(b, 'K', c.key)
	}
	b = pgMessage(b, 'Z', []byte{c.txStatus})
	if _, err := client.Write(b); err != nil {
		return fmt.Errorf("%w: %w", ErrClient, err)
	}
	return nil
}

// PGRefuse sends the client a FATAL ErrorResponse: S and V FATAL, C code, M message.
func PGRefuse(client io.Writer, code, message string) error {
	clean := strings.NewReplacer("\x00", "")
	body := []byte("SFATAL\x00VFATAL\x00C" + clean.Replace(code) + "\x00M" + clean.Replace(message) + "\x00\x00")
	if _, err := client.Write(pgMessage(nil, 'E', body)); err != nil {
		return fmt.Errorf("%w: %w", ErrClient, err)
	}
	return nil
}

// PGCancel forwards a cancel request (PGStartup.Cancel) to the server: on a connection of its own, TLS
// as s says (an SSLRequest first), the 16 bytes, then closed. ctx bounds it.
func PGCancel(ctx context.Context, s Server, cancel []byte) error {
	if len(cancel) != 16 || binary.BigEndian.Uint32(cancel) != 16 || binary.BigEndian.Uint32(cancel[4:]) != pgCancelRequest {
		return fmt.Errorf("%w: not a cancel request", ErrClient)
	}
	cfg, err := s.tlsConfig()
	if err != nil {
		return err
	}
	raw, err := s.dial(ctx)
	if err != nil {
		return err
	}
	c := newConn(Postgres, raw)
	defer func() { _ = c.conn.Close() }()
	return c.bounded(ctx, "cancelling at "+s.Address, func() error {
		if cfg != nil {
			if err := pgRequestTLS(c.raw); err != nil {
				return err
			}
			if err := c.startTLS(ctx, cfg); err != nil {
				return err
			}
		}
		if _, err := c.conn.Write(cancel); err != nil {
			return lost(err)
		}
		return nil
	})
}
