package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
)

// ---- mqtt

// MQTT 3.1.1: CONNECT, with a client id of the probe's own and a clean session, and the broker's
// CONNACK; then DISCONNECT. Return code 0 is up; 4 and 5 refused the credentials. With a topic, the
// probe first subscribes (QoS 0) and waits for a message, which a keyword or a JSON query may check.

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
		switch code := ack[3]; code {
		case 0:
			if m.Topic != "" {
				err := mqttMessage(conn, m)
				_, _ = conn.Write([]byte{0xe0, 0}) // DISCONNECT
				return err
			}
			_, _ = conn.Write([]byte{0xe0, 0}) // DISCONNECT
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

// mqttMessageMax is the largest MQTT packet the probe reads.
const mqttMessageMax = 256 << 10

// mqttMessage subscribes to the module's topic and reads packets until a message comes, then checks it
// with the keyword or the JSON query. The connection's deadline bounds the wait.
func mqttMessage(conn net.Conn, m MQTTModule) error {
	topic := []byte(m.Topic)
	body := []byte{0, 1} // packet id 1
	body = binary.BigEndian.AppendUint16(body, uint16(len(topic)))
	body = append(append(body, topic...), 0) // QoS 0
	if _, err := conn.Write(append(append([]byte{0x82}, mqttLength(len(body))...), body...)); err != nil {
		return err
	}
	subscribed := false
	for {
		kind, packet, err := mqttRead(conn)
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) && subscribed {
				return &stepError{ReasonTimeout, fmt.Errorf("no message on %s before the timeout", m.Topic)}
			}
			return err
		}
		switch kind >> 4 {
		case 9: // SUBACK
			if len(packet) < 3 || packet[2] == 0x80 {
				return authError("the broker refused the subscription to %s", m.Topic)
			}
			subscribed = true
		case 3: // PUBLISH
			if len(packet) < 2 {
				return protocolError("a PUBLISH too short to read")
			}
			n := int(binary.BigEndian.Uint16(packet))
			rest := packet[2:]
			if n > len(rest) {
				return protocolError("a PUBLISH with a topic longer than the packet")
			}
			rest = rest[n:]
			if (kind>>1)&3 > 0 { // QoS 1 or 2 carries a packet id
				if len(rest) < 2 {
					return protocolError("a PUBLISH without its packet id")
				}
				rest = rest[2:]
			}
			return mqttCheck(rest, m)
		}
	}
}

// mqttCheck checks a message with the keyword or the JSON query, if any.
func mqttCheck(payload []byte, m MQTTModule) error {
	if m.Keyword != "" && !bytes.Contains(payload, []byte(m.Keyword)) {
		return &stepError{ReasonKeyword, fmt.Errorf("the message on %s does not contain %q", m.Topic, m.Keyword)}
	}
	if q := m.JSONQuery; q != nil {
		if err := q.check(payload); err != nil {
			return &stepError{ReasonJSON, err}
		}
	}
	return nil
}

// mqttRead reads one MQTT packet: its first byte and what follows its length.
func mqttRead(conn net.Conn) (byte, []byte, error) {
	var b [1]byte
	if _, err := io.ReadFull(conn, b[:]); err != nil {
		return 0, nil, err
	}
	kind := b[0]
	n, mul := 0, 1
	for i := 0; ; i++ {
		if i == 4 {
			return 0, nil, protocolError("an MQTT length longer than four bytes")
		}
		if _, err := io.ReadFull(conn, b[:]); err != nil {
			return 0, nil, err
		}
		n += int(b[0]&0x7f) * mul
		mul *= 128
		if b[0]&0x80 == 0 {
			break
		}
	}
	if n > mqttMessageMax {
		return 0, nil, protocolError("an MQTT packet of %d bytes, more than the probe reads", n)
	}
	packet := make([]byte, n)
	_, err := io.ReadFull(conn, packet)
	return kind, packet, err
}

// mqttLength is MQTT's variable-length encoding of n.
func mqttLength(n int) []byte {
	var out []byte
	for {
		b := byte(n % 128)
		n /= 128
		if n > 0 {
			b |= 0x80
		}
		out = append(out, b)
		if n == 0 {
			return out
		}
	}
}
