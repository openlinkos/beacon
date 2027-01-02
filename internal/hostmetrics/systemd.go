package hostmetrics

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The systemd plugin: the units' states, asked of systemd over the system bus with one call
// (org.freedesktop.systemd1.Manager.ListUnits), which any account may make. D-Bus is spoken by hand,
// the little of it one call without arguments needs: the EXTERNAL sign-in, Hello, the call, and the
// reply's array of structures. It reports node_systemd_units by state, and node_systemd_unit_state
// with state="failed" for the failed units alone, at most maxFailedUnits of them by name: a series for
// every unit in every state, as the Node Exporter writes them, is most of a small machine's series.

const (
	defaultSystemBus = "/run/dbus/system_bus_socket"
	maxFailedUnits   = 50
	maxBusMessage    = 16 << 20
	busTimeout       = 5 * time.Second
)

// unit is one unit as ListUnits answers it.
type unit struct{ name, active string }

func (c *Collector) systemd(s *samples) {
	path := c.SystemBus
	if path == "" {
		path = defaultSystemBus
	}
	units, err := listUnits(path)
	if err != nil {
		s.add("node_scrape_collector_success", "gauge", "Whether a collector plugin succeeded", label("collector", "systemd"), 0)
		return
	}
	s.add("node_scrape_collector_success", "gauge", "Whether a collector plugin succeeded", label("collector", "systemd"), 1)
	counts := map[string]float64{"active": 0, "activating": 0, "deactivating": 0, "inactive": 0, "failed": 0}
	var failed []string
	for _, u := range units {
		if _, ok := counts[u.active]; ok {
			counts[u.active]++
		}
		if u.active == "failed" {
			failed = append(failed, u.name)
		}
	}
	for _, state := range []string{"activating", "active", "deactivating", "failed", "inactive"} {
		s.add("node_systemd_units", "gauge", "Summary of systemd unit states", label("state", state), counts[state])
	}
	slices.Sort(failed)
	for _, name := range failed[:min(len(failed), maxFailedUnits)] {
		s.add("node_systemd_unit_state", "gauge", "Systemd unit", label("name", name, "state", "failed"), 1)
	}
}

// listUnits asks systemd for its units over the bus at path.
func listUnits(path string) ([]unit, error) {
	conn, err := (&net.Dialer{Timeout: busTimeout}).Dial("unix", path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(busTimeout))
	r := bufio.NewReader(conn)
	uid := hex.EncodeToString([]byte(strconv.Itoa(os.Getuid())))
	if _, err := io.WriteString(conn, "\x00AUTH EXTERNAL "+uid+"\r\n"); err != nil {
		return nil, err
	}
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(line, "OK ") {
		return nil, fmt.Errorf("the bus refused the sign-in: %s", strings.TrimSpace(line))
	}
	out := []byte("BEGIN\r\n")
	out = append(out, busCall(1, "/org/freedesktop/DBus", "org.freedesktop.DBus", "Hello", "org.freedesktop.DBus")...)
	out = append(out, busCall(2, "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager", "ListUnits", "org.freedesktop.systemd1")...)
	if _, err := conn.Write(out); err != nil {
		return nil, err
	}
	for {
		typ, reply, body, order, err := busRead(r)
		if err != nil {
			return nil, err
		}
		if reply != 2 {
			continue // Hello's answer, and the signals a new connection is sent
		}
		if typ != 2 {
			return nil, errors.New("systemd refused ListUnits")
		}
		return parseUnits(body, order)
	}
}

// busCall is a method call without arguments, little-endian.
func busCall(serial uint32, path, iface, member, dest string) []byte {
	b := []byte{'l', 1, 0, 1, 0, 0, 0, 0}
	b = binary.LittleEndian.AppendUint32(b, serial)
	b = append(b, 0, 0, 0, 0) // the fields' length, set below
	field := func(code byte, sig byte, v string) {
		for len(b)%8 != 0 {
			b = append(b, 0)
		}
		b = append(b, code, 1, sig, 0)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(v)))
		b = append(append(b, v...), 0)
	}
	field(1, 'o', path)
	field(2, 's', iface)
	field(3, 's', member)
	field(6, 's', dest)
	binary.LittleEndian.PutUint32(b[12:], uint32(len(b)-16))
	for len(b)%8 != 0 {
		b = append(b, 0)
	}
	return b
}

// busRead reads one message: its type, the serial it replies to (0 for none) and its body.
func busRead(r io.Reader) (typ byte, reply uint32, body []byte, order binary.ByteOrder, err error) {
	var head [16]byte
	if _, err = io.ReadFull(r, head[:]); err != nil {
		return 0, 0, nil, nil, err
	}
	switch head[0] {
	case 'l':
		order = binary.LittleEndian
	case 'B':
		order = binary.BigEndian
	default:
		return 0, 0, nil, nil, errors.New("not a D-Bus message")
	}
	bodyLen, fieldsLen := order.Uint32(head[4:]), order.Uint32(head[12:])
	if bodyLen > maxBusMessage || fieldsLen > maxBusMessage {
		return 0, 0, nil, nil, errors.New("a D-Bus message too large")
	}
	fields := make([]byte, (fieldsLen+7)&^7)
	if _, err = io.ReadFull(r, fields); err != nil {
		return 0, 0, nil, nil, err
	}
	body = make([]byte, bodyLen)
	if _, err = io.ReadFull(r, body); err != nil {
		return 0, 0, nil, nil, err
	}
	d := busDecoder{b: fields[:fieldsLen], order: order}
	for d.err == nil && d.pos < len(d.b) {
		d.align(8)
		code := d.byte()
		sig := d.signature()
		switch sig {
		case "u":
			if v := d.uint32(); code == 5 {
				reply = v
			}
		case "s", "o":
			d.string()
		case "g":
			d.signature()
		default:
			d.err = errors.New("a header field of an unknown type")
		}
	}
	return head[1], reply, body, order, d.err
}

// busDecoder reads D-Bus values, each aligned from the start of what it is given.
type busDecoder struct {
	b     []byte
	pos   int
	order binary.ByteOrder
	err   error
}

func (d *busDecoder) take(n int) []byte {
	if d.err != nil || n < 0 || d.pos+n > len(d.b) {
		d.err = errors.New("a D-Bus message cut short")
		return nil
	}
	b := d.b[d.pos : d.pos+n]
	d.pos += n
	return b
}

func (d *busDecoder) align(n int) {
	if pad := (n - d.pos%n) % n; pad > 0 {
		d.take(pad)
	}
}

func (d *busDecoder) byte() byte {
	if b := d.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (d *busDecoder) uint32() uint32 {
	d.align(4)
	if b := d.take(4); b != nil {
		return d.order.Uint32(b)
	}
	return 0
}

func (d *busDecoder) string() string {
	n := d.uint32()
	if n > maxBusMessage {
		d.err = errors.New("a D-Bus string too long")
		return ""
	}
	s := string(d.take(int(n)))
	d.take(1)
	return s
}

func (d *busDecoder) signature() string {
	s := string(d.take(int(d.byte())))
	d.take(1)
	return s
}

// parseUnits reads ListUnits' answer, a(ssssssouso): name, description, load, active, sub, following,
// the unit's path, a job's id, type and path.
func parseUnits(body []byte, order binary.ByteOrder) ([]unit, error) {
	d := busDecoder{b: body, order: order}
	n := int(d.uint32())
	d.align(8)
	end := d.pos + n
	if d.err != nil || end > len(body) {
		return nil, errors.New("a D-Bus message cut short")
	}
	var out []unit
	for d.err == nil && d.pos < end {
		d.align(8)
		var u unit
		u.name = d.string()
		d.string()
		d.string()
		u.active = d.string()
		d.string()
		d.string()
		d.string()
		d.uint32()
		d.string()
		d.string()
		if d.err == nil {
			out = append(out, u)
		}
	}
	return out, d.err
}
