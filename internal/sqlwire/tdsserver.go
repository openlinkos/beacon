package sqlwire

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"

	"github.com/openlinkos/beacon/internal/tds"
)

// SQL Server's protocol, the server's side, as Beacon answers a person's own client (sqlcmd, a driver)
// through a tunnel that is already encrypted: its PRELOGIN is answered that Beacon has no encryption
// (ENCRYPT_NOT_SUP: the client goes on in the clear, or, when it requires encryption, gives up), its
// LOGIN7 read for its user, database and options (its password passed over, never kept), and once
// Beacon has signed in to the server for it, mirroring its LOGIN7, the client is told it is signed in
// with the server's own answer to Beacon's LOGIN7.

// minTDSVersion is the oldest TDS a client may speak: 7.2 (SQL Server 2005), whose tokens Beacon reads.
const minTDSVersion = 0x72090002

// TDSAccept reads a client's PRELOGIN and answers it, then reads its LOGIN7: what it asked for, its
// password passed over. A client that does not speak TDS 7.2 or later (TLS at once, as TDS 8 does),
// that asks for Windows authentication, or sends something else is ErrClient; one that requires
// encryption gives up on Beacon's answer, and its LOGIN7 never comes (ErrClient too). It reads no more
// than those two messages. The caller sets deadlines.
func TDSAccept(client net.Conn) (tds.Login7, error) {
	c := &tds.Conn{W: client, R: client, Size: tds.PacketSize, Limit: maxSignIn}
	pre, err := c.Read(tds.TypePrelogin)
	if err != nil {
		return tds.Login7{}, fmt.Errorf("%w: not a TDS PRELOGIN (TDS 8 and its TLS at once are not answered): %w", ErrClient, err)
	}
	opts, err := tds.PreloginOptions(pre)
	if err != nil {
		return tds.Login7{}, fmt.Errorf("%w: %w", ErrClient, err)
	}
	version := []byte{16, 0, 0, 0, 0, 0}
	if v := opts[0x00]; len(v) == 6 {
		copy(version, v)
	}
	if err := c.Send(tds.TypeReply, tdsPreloginAnswer(version)); err != nil {
		return tds.Login7{}, fmt.Errorf("%w: %w", ErrClient, err)
	}
	b, err := c.Read(tds.TypeLogin7)
	if err != nil {
		if enc := opts[0x01]; len(enc) == 1 && (enc[0] == tds.EncryptOn || enc[0] == tds.EncryptReq) {
			return tds.Login7{}, fmt.Errorf("%w: the client requires encryption, and the tunnel is encrypted already (sqlcmd -No, Encrypt=Optional)", ErrClient)
		}
		return tds.Login7{}, fmt.Errorf("%w: not a LOGIN7: %w", ErrClient, err)
	}
	login, sspi, err := tds.ParseLogin7(b)
	clear(b) // the password, obfuscated, goes no further
	switch {
	case err != nil:
		return tds.Login7{}, fmt.Errorf("%w: %w", ErrClient, err)
	case sspi:
		return login, fmt.Errorf("%w: Windows authentication is not answered: sign in with a user name, the account's, and any password", ErrClient)
	case login.TDSVersion < minTDSVersion: // its requests have no headers, and their first characters would be read as those
		return login, fmt.Errorf("%w: the client speaks a TDS older than 7.2", ErrClient)
	}
	if login.TDSVersion > tds.Version74 {
		login.TDSVersion = tds.Version74
	}
	return login, nil
}

// tdsPreloginAnswer is Beacon's answer to a client's PRELOGIN: the client's version echoed, no
// encryption, the default instance, no thread id, no MARS.
func tdsPreloginAnswer(version []byte) []byte {
	b := tds.PreloginBody(tds.EncryptNotSup)
	if opts, err := tds.PreloginOptions(b); err == nil && len(opts[0x00]) == 6 {
		copy(opts[0x00], version)
	}
	return b
}

// TDSRefuse tells a client its LOGIN7 failed: an ERROR (18456, the number SQL Server's own refusals
// carry, or the number given) with the message, and a DONE that says so.
func TDSRefuse(client io.Writer, number int32, message string) error {
	msg := tds.UCS2(message)
	if len(msg) > 2*4000 {
		msg = msg[:2*4000]
	}
	body := binary.LittleEndian.AppendUint32(nil, uint32(number))
	body = append(body, 1, 14) // state, class
	body = binary.LittleEndian.AppendUint16(body, uint16(len(msg)/2))
	body = append(body, msg...)
	server := tds.UCS2("beacon")
	body = append(append(body, byte(len(server)/2)), server...)
	body = append(body, 0)                           // no procedure
	body = binary.LittleEndian.AppendUint32(body, 1) // line
	out := binary.LittleEndian.AppendUint16([]byte{tds.TokenError}, uint16(len(body)))
	out = append(out, body...)
	out = append(out, tds.TokenDone)
	out = binary.LittleEndian.AppendUint16(out, tds.DoneError)
	out = append(out, make([]byte, 10)...) // the current command and the row count
	c := &tds.Conn{W: client, Size: tds.PacketSize}
	if err := c.Send(tds.TypeReply, out); err != nil {
		return fmt.Errorf("%w: %w", ErrClient, err)
	}
	return nil
}

// TDSWelcome tells the client it is signed in, with the server's answer to the LOGIN7 c (Beacon's
// connection, signed in for the client by ConnectAs) sent: its LOGINACK, the database, the language and
// the packet size it settled on.
func TDSWelcome(client io.Writer, c *Conn) error {
	if c == nil || c.engine != SQLServer || c.loginReply == nil {
		return errors.New("sqlwire: not a connection to SQL Server signed in")
	}
	w := &tds.Conn{W: client, Size: tds.PacketSize}
	if err := w.Send(tds.TypeReply, c.loginReply); err != nil {
		return fmt.Errorf("%w: %w", ErrClient, err)
	}
	return nil
}
