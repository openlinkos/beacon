package probe

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
)

// ---- mqtt

// MQTT 3.1.1: CONNECT, with a client id of the probe's own and a clean session, and the broker's
// CONNACK; then DISCONNECT. Return code 0 is up; 4 and 5 refused the credentials.

func (p *Prober) mqtt(ctx context.Context, m MQTTModule, target string) Result {
	password, err := p.secret("mqtt.password_file", m.PasswordFile)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	if len(password) > 1024 {
		return fail(ReasonConfig, configError("mqtt.password_file: a password of at most 1024 bytes"))
	}
	port := "1883"
	if m.TLS {
		port = "8883"
	}
	return p.serviceRun(ctx, m.IPConfig, m.ServiceTLS, target, port, func(conn net.Conn, _ *Result) error {
		if _, err := conn.Write(mqttConnect(m.Username, password, m.PasswordFile != "")); err != nil {
			return err
		}
		var ack [4]byte
		if _, err := io.ReadFull(conn, ack[:]); err != nil {
			return err
		}
		if ack[0] != 0x20 || ack[1] != 2 {
			return protocolError("not an MQTT CONNACK (0x%02x 0x%02x)", ack[0], ack[1])
		}
		_, _ = conn.Write([]byte{0xe0, 0}) // DISCONNECT
		switch code := ack[3]; code {
		case 0:
			return nil
		case 4, 5:
			return authError("the broker refused the connection: %s", mqttRefusals[code])
		default:
			if s, ok := mqttRefusals[code]; ok {
				return answerError("the broker refused the connection: %s", s)
			}
			return answerError("the broker refused the connection with code %d", code)
		}
	})
}

var mqttRefusals = map[byte]string{1: "unacceptable protocol version", 2: "identifier rejected", 3: "server unavailable",
	4: "bad user name or password", 5: "not authorised"}

// mqttConnect is a CONNECT packet: protocol MQTT level 4, a clean session, keep-alive 30 seconds.
func mqttConnect(user, password string, withPassword bool) []byte {
	id := make([]byte, 6)
	_, _ = rand.Read(id)
	str := func(b []byte, s string) []byte {
		return append(binary.BigEndian.AppendUint16(b, uint16(len(s))), s...)
	}
	flags := byte(0x02)
	if user != "" {
		flags |= 0x80
	}
	if user != "" && withPassword {
		flags |= 0x40
	}
	body := str(nil, "MQTT")
	body = append(body, 4, flags, 0, 30)
	body = str(body, "beacon-probe-"+hex.EncodeToString(id))
	if user != "" {
		body = str(body, user)
	}
	if flags&0x40 != 0 {
		body = str(body, password)
	}
	out := []byte{0x10}
	for n := len(body); ; {
		b := byte(n % 128)
		n /= 128
		if n > 0 {
			b |= 0x80
		}
		out = append(out, b)
		if n == 0 {
			break
		}
	}
	return append(out, body...)
}
