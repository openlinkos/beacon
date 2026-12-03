package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ---- snmp

// SNMP v1 and v2c: one GetRequest for one OID over UDP, encoded in BER by hand, and the agent's
// GetResponse, matched by its request id (a late answer to an earlier request is passed over). The
// request is sent again every second until the module's timeout. Failures: dns as for any target;
// timeout when no answer comes, which is also what a wrong community looks like, since an SNMP v1 or
// v2c agent drops a request with a community it does not know without a word; connect when the port is
// closed (the host says so over ICMP); protocol when what answers is not an SNMP GetResponse to the
// request, or names another OID; no_such_object when the agent has no such object or instance (v2c's
// noSuchObject, noSuchInstance and endOfMibView, v1's noSuchName); auth for authorizationError and
// noAccess; banner for any other error status (tooBig, genErr, …); value when the value does not meet
// the module's condition. The community is a secret: it is never in an error or a result. SNMP v3 is
// in snmpv3.go.

// snmpVersions are the version field's values by SNMPModule.Version.
var snmpVersions = map[string]int64{"1": 0, "2c": 1, "": 1, "3": 3}

// snmpErrors are the error-status values by number (RFC 3416).
var snmpErrors = []string{"noError", "tooBig", "noSuchName", "badValue", "readOnly", "genErr", "noAccess", "wrongType", "wrongLength",
	"wrongEncoding", "wrongValue", "noCreation", "inconsistentValue", "resourceUnavailable", "commitFailed", "undoFailed",
	"authorizationError", "notWritable", "inconsistentName"}

// BER tags an SNMP message uses.
const (
	berInteger   = 0x02
	berOctets    = 0x04
	berNull      = 0x05
	berOIDTag    = 0x06
	berSequence  = 0x30
	snmpIP       = 0x40
	snmpCounter  = 0x41
	snmpGauge    = 0x42
	snmpTicks    = 0x43
	snmpOpaque   = 0x44
	snmpCounter6 = 0x46
	snmpNoObject = 0x80
	snmpNoInst   = 0x81
	snmpEndOfMIB = 0x82
	snmpGetPDU   = 0xa0
	snmpRespPDU  = 0xa2
)

// maxOIDText bounds an OID as written, before it is read: 128 arcs of at most ten digits and a dot.
const maxOIDText = 128 * 11

// ValidOID reports whether s is an OID an SNMP probe can get: dotted numbers (a leading dot is
// allowed), the first 0, 1 or 2, the second below 40 after 0 or 1, two to 128 arcs, each at most
// 4294967295.
func ValidOID(s string) bool {
	_, err := parseOID(s)
	return err == nil
}

// parseOID reads a dotted OID such as 1.3.6.1.2.1.1.3.0 (or .1.3.6.1.2.1.1.3.0).
func parseOID(s string) ([]uint32, error) {
	if len(s) > maxOIDText {
		return nil, errors.New("at most 128 arcs")
	}
	parts := strings.Split(strings.TrimPrefix(s, "."), ".")
	if len(parts) < 2 || len(parts) > 128 {
		return nil, errors.New("two to 128 numbers separated by dots, such as 1.3.6.1.2.1.1.3.0")
	}
	arcs := make([]uint32, 0, len(parts))
	for _, p := range parts {
		if p == "" || strings.ContainsFunc(p, func(r rune) bool { return r < '0' || r > '9' }) {
			return nil, errors.New("numbers separated by dots, such as 1.3.6.1.2.1.1.3.0")
		}
		n, err := strconv.ParseUint(p, 10, 32)
		if err != nil {
			return nil, errors.New("each number at most 4294967295")
		}
		arcs = append(arcs, uint32(n))
	}
	switch {
	case arcs[0] > 2:
		return nil, errors.New("the first number is 0, 1 or 2")
	case arcs[0] < 2 && arcs[1] >= 40:
		return nil, errors.New("the second number is below 40 after 0 or 1")
	}
	return arcs, nil
}

// oidText is an OID written with dots.
func oidText(arcs []uint32) string {
	var b strings.Builder
	for i, a := range arcs {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(strconv.FormatUint(uint64(a), 10))
	}
	return b.String()
}

func (s *SNMPModule) check() error {
	if !slices.Contains(SNMPVersions, s.Version) && s.Version != "" {
		return fmt.Errorf("snmp.version: one of %s, not %q", strings.Join(SNMPVersions, ", "), s.Version)
	}
	if s.OID != "" {
		if _, err := parseOID(s.OID); err != nil {
			return fmt.Errorf("snmp.oid: %w", err)
		}
		s.OID = strings.TrimPrefix(s.OID, ".")
	}
	if s.Operator != "" && !slices.Contains(JSONOperators, s.Operator) {
		return fmt.Errorf("snmp.operator: one of %s, not %q", strings.Join(JSONOperators, " "), s.Operator)
	}
	if !oneLine(s.Expect, 1024) {
		return errors.New("snmp.expect: at most 1024 bytes, on one line")
	}
	return s.checkV3()
}

func (p *Prober) snmp(ctx context.Context, m SNMPModule, target string) Result {
	community := "public"
	if m.CommunityFile != "" {
		c, err := p.secret("snmp.community_file", m.CommunityFile)
		if err != nil {
			return fail(ReasonConfig, err)
		}
		community = c
	}
	var user *usmUser
	if m.Version == "3" {
		u, err := p.usmUser(m)
		if err != nil {
			return fail(ReasonConfig, err)
		}
		user = u
	}
	arcs, err := parseOID(m.OID)
	if err != nil {
		return fail(ReasonConfig, configError("snmp.oid: %v", err))
	}
	version, ok := snmpVersions[m.Version]
	if !ok {
		return fail(ReasonConfig, configError("snmp.version: one of %s", strings.Join(SNMPVersions, ", ")))
	}
	id := snmpRandomID()

	var r Result
	conn, err := p.dialUDP(ctx, m.IPConfig, withPort(target, "161"))
	if err != nil {
		return failed(ctx, r, err)
	}
	defer func() { _ = conn.Close() }()
	var text string
	var num float64
	var isNum bool
	if user != nil {
		var h snmpHeader
		if h, err = user.get(ctx, conn, id, arcs); err == nil {
			text, num, isNum, err = snmpPDUAnswer(h, id, oidText(arcs))
		}
	} else {
		var ans []byte
		ans, err = exchangeUDP(ctx, conn, snmpGet(version, community, id, arcs), func(b []byte) bool {
			h, err := parseSNMP(b)
			return err != nil || h.id == id // anything but another request's answer
		})
		if err == nil {
			text, num, isNum, err = snmpAnswer(ans, version, id, oidText(arcs))
		}
	}
	if isNum {
		r.Samples = append(r.Samples, Sample{Name: "probe_snmp_value", Value: num})
	}
	if err == nil {
		err = snmpCondition(m, text)
	}
	if err != nil {
		return failed(ctx, r, err)
	}
	r.Success = true
	return r
}

// snmpCondition compares the value with the module's condition, when it has one: Operator, or
// Expect alone for ==.
func snmpCondition(m SNMPModule, value string) error {
	op := m.Operator
	if op == "" {
		if m.Expect == "" {
			return nil
		}
		op = "=="
	}
	if compare(value, op, m.Expect) {
		return nil
	}
	shown := value
	if len(shown) > 100 {
		shown = shown[:100] + "…"
	}
	return &stepError{ReasonValue, fmt.Errorf("%s is %s, expected %s %s", m.OID, shown, op, m.Expect)}
}

// snmpRandomID is a request id (or a message id) at random, from 0 to 2³¹-1.
func snmpRandomID() int64 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return int64(binary.BigEndian.Uint32(b[:]) & 0x7fffffff)
}

// snmpAnswer reads a v1 or v2c GetResponse to request id for oid: the value as text, and as a number
// when it is one.
func snmpAnswer(b []byte, version, id int64, oid string) (text string, num float64, isNum bool, err error) {
	h, err := parseSNMP(b)
	switch {
	case err != nil:
		return "", 0, false, protocolError("not an SNMP message: %v", err)
	case h.version != version:
		return "", 0, false, protocolError("an answer in another SNMP version (%d)", h.version)
	}
	return snmpPDUAnswer(h, id, oid)
}

// snmpPDUAnswer reads the PDU of an answer to request id for oid, of any version.
func snmpPDUAnswer(h snmpHeader, id int64, oid string) (text string, num float64, isNum bool, err error) {
	switch {
	case h.pdu != snmpRespPDU:
		return "", 0, false, protocolError("not a GetResponse (PDU 0x%02x)", h.pdu)
	case h.id != id:
		return "", 0, false, protocolError("an answer to another request")
	case h.status == 2:
		return "", 0, false, &stepError{ReasonNoSuch, fmt.Errorf("%s: noSuchName", oid)}
	case h.status == 6 || h.status == 16:
		return "", 0, false, authError("%s: %s", oid, snmpErrors[h.status])
	case h.status > 0 && h.status < int64(len(snmpErrors)):
		return "", 0, false, answerError("%s: the agent answered %s", oid, snmpErrors[h.status])
	case h.status != 0:
		return "", 0, false, answerError("%s: the agent answered error %d", oid, h.status)
	}
	got, tag, value, err := firstBinding(h.bindings)
	if err != nil {
		return "", 0, false, protocolError("the variable bindings: %v", err)
	}
	if got != oid {
		return "", 0, false, protocolError("an answer for %.80s, not %s", got, oid)
	}
	switch tag {
	case snmpNoObject:
		return "", 0, false, &stepError{ReasonNoSuch, fmt.Errorf("%s: noSuchObject", oid)}
	case snmpNoInst:
		return "", 0, false, &stepError{ReasonNoSuch, fmt.Errorf("%s: noSuchInstance", oid)}
	case snmpEndOfMIB:
		return "", 0, false, &stepError{ReasonNoSuch, fmt.Errorf("%s: endOfMibView", oid)}
	}
	text, num, isNum, err = snmpValue(tag, value)
	if err != nil {
		return "", 0, false, protocolError("%s: %v", oid, err)
	}
	return text, num, isNum, nil
}

// snmpValue is a value as text: numbers in decimal, an octet string as text when it is printable and
// as hex bytes (00:1a:2b) when not, an address or OID with dots, NULL empty.
func snmpValue(tag byte, v []byte) (string, float64, bool, error) {
	switch tag {
	case berInteger:
		n, err := berSigned(v)
		if err != nil {
			return "", 0, false, err
		}
		return strconv.FormatInt(n, 10), float64(n), true, nil
	case snmpCounter, snmpGauge, snmpTicks, snmpCounter6:
		n, err := berUnsigned(v)
		if err != nil {
			return "", 0, false, err
		}
		return strconv.FormatUint(n, 10), float64(n), true, nil
	case berOctets:
		return octetText(v), 0, false, nil
	case berNull:
		return "", 0, false, nil
	case berOIDTag:
		s, err := berOIDText(v)
		return s, 0, false, err
	case snmpIP:
		if len(v) != 4 {
			return "", 0, false, errors.New("an IpAddress of other than four bytes")
		}
		return net.IP(v).String(), 0, false, nil
	}
	return hexBytes(v), 0, false, nil // Opaque and anything newer
}

// octetText is an octet string as text, when it is printable UTF-8 (trailing NULs, which some agents
// send, left out), or as hex bytes.
func octetText(v []byte) string {
	t := string(bytes.TrimRight(v, "\x00"))
	if !utf8.ValidString(t) {
		return hexBytes(v)
	}
	for _, r := range t {
		if (r < 0x20 && r != '\t' && r != '\r' && r != '\n') || (r >= 0x7f && r < 0xa0) {
			return hexBytes(v) // a control character: binary, such as a MAC address
		}
	}
	return t
}

func hexBytes(v []byte) string {
	parts := make([]string, len(v))
	for i := range v {
		parts[i] = hex.EncodeToString(v[i : i+1])
	}
	return strings.Join(parts, ":")
}

// ---- BER, as much as SNMP needs

// snmpGet is a GetRequest for arcs, with a NULL value.
func snmpGet(version int64, community string, id int64, arcs []uint32) []byte {
	binding := berTLV(berSequence, berTLV(berOIDTag, berOID(arcs)), berTLV(berNull))
	pdu := berTLV(snmpGetPDU, berTLV(berInteger, berInt(id)), berTLV(berInteger, berInt(0)), berTLV(berInteger, berInt(0)),
		berTLV(berSequence, binding))
	return berTLV(berSequence, berTLV(berInteger, berInt(version)), berTLV(berOctets, []byte(community)), pdu)
}

// berTLV is tag, the length and the parts as one value.
func berTLV(tag byte, parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := append([]byte{tag}, berLength(n)...)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// berLength is a length in the short form below 128, in the long form from there.
func berLength(n int) []byte {
	if n < 0x80 {
		return []byte{byte(n)}
	}
	var b []byte
	for x := n; x > 0; x >>= 8 {
		b = append([]byte{byte(x)}, b...)
	}
	return append([]byte{0x80 | byte(len(b))}, b...)
}

// berInt is an INTEGER's content: the fewest bytes of two's complement.
func berInt(v int64) []byte {
	n := 1
	for x := v; x > 127 || x < -128; x >>= 8 {
		n++
	}
	out := make([]byte, n)
	for i := n - 1; i >= 0; i-- {
		out[i] = byte(v)
		v >>= 8
	}
	return out
}

// berOID is an OBJECT IDENTIFIER's content: the first two arcs as one, each in base 128.
func berOID(arcs []uint32) []byte {
	var out []byte
	put := func(v uint64) {
		var tmp [10]byte
		i := len(tmp) - 1
		tmp[i] = byte(v & 0x7f)
		for v >>= 7; v > 0; v >>= 7 {
			i--
			tmp[i] = byte(v&0x7f) | 0x80
		}
		out = append(out, tmp[i:]...)
	}
	put(uint64(arcs[0])*40 + uint64(arcs[1]))
	for _, a := range arcs[2:] {
		put(uint64(a))
	}
	return out
}

// berRead reads one value off b: its tag, its content, and what follows. Only the forms SNMP uses
// are read: one-byte tags, and definite lengths of at most four bytes.
func berRead(b []byte) (tag byte, content, rest []byte, err error) {
	if len(b) < 2 {
		return 0, nil, nil, errors.New("cut short")
	}
	tag = b[0]
	if tag&0x1f == 0x1f {
		return 0, nil, nil, errors.New("a tag of more than one byte")
	}
	n, i := uint64(b[1]), 2
	if n&0x80 != 0 {
		k := int(n & 0x7f)
		if k == 0 || k > 4 || len(b) < 2+k {
			return 0, nil, nil, errors.New("a length SNMP does not use")
		}
		n = 0
		for _, c := range b[2 : 2+k] {
			n = n<<8 | uint64(c)
		}
		i += k
	}
	if n > uint64(len(b)-i) {
		return 0, nil, nil, errors.New("cut short")
	}
	return tag, b[i : i+int(n)], b[i+int(n):], nil
}

// berExpect reads a value of tag off b.
func berExpect(b []byte, tag byte, what string) (content, rest []byte, err error) {
	t, c, rest, err := berRead(b)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", what, err)
	}
	if t != tag {
		return nil, nil, fmt.Errorf("%s: tag 0x%02x, not 0x%02x", what, t, tag)
	}
	return c, rest, nil
}

// berSigned reads an INTEGER of at most eight bytes.
func berSigned(v []byte) (int64, error) {
	if len(v) == 0 || len(v) > 8 {
		return 0, errors.New("an INTEGER of 1 to 8 bytes")
	}
	n := int64(int8(v[0]))
	for _, c := range v[1:] {
		n = n<<8 | int64(c)
	}
	return n, nil
}

// berUnsigned reads a counter, gauge or time ticks: at most eight bytes, after a leading zero.
func berUnsigned(v []byte) (uint64, error) {
	if len(v) == 9 && v[0] == 0 {
		v = v[1:]
	}
	if len(v) == 0 || len(v) > 8 {
		return 0, errors.New("an unsigned number of 1 to 8 bytes")
	}
	var n uint64
	for _, c := range v {
		n = n<<8 | uint64(c)
	}
	return n, nil
}

// berOIDText reads an OBJECT IDENTIFIER's content as dotted numbers.
func berOIDText(v []byte) (string, error) {
	if len(v) == 0 {
		return "", errors.New("an empty OID")
	}
	var b strings.Builder
	first := true
	for len(v) > 0 {
		var x uint64
		i := 0
		for ; ; i++ {
			if i >= len(v) || i >= 9 {
				return "", errors.New("an OID cut short or with too large a number")
			}
			x = x<<7 | uint64(v[i]&0x7f)
			if v[i]&0x80 == 0 {
				break
			}
		}
		v = v[i+1:]
		if first {
			a, c := min(x/40, 2), x
			c -= a * 40
			b.WriteString(strconv.FormatUint(a, 10) + "." + strconv.FormatUint(c, 10))
			first = false
			continue
		}
		b.WriteString("." + strconv.FormatUint(x, 10))
	}
	return b.String(), nil
}

// snmpHeader is what a message says before its variable bindings.
type snmpHeader struct {
	version, id, status, index int64
	community                  []byte
	pdu                        byte
	bindings                   []byte
}

// parseSNMP reads an SNMP v1 or v2c message up to its variable bindings.
func parseSNMP(b []byte) (snmpHeader, error) {
	var h snmpHeader
	msg, _, err := berExpect(b, berSequence, "the message")
	if err != nil {
		return h, err
	}
	v, msg, err := berExpect(msg, berInteger, "the version")
	if err != nil {
		return h, err
	}
	if h.version, err = berSigned(v); err != nil {
		return h, fmt.Errorf("the version: %w", err)
	}
	if h.community, msg, err = berExpect(msg, berOctets, "the community"); err != nil {
		return h, err
	}
	err = parsePDU(msg, &h) // before h is returned: a return's operands are not evaluated in a set order
	return h, err
}

// parsePDU reads a PDU up to its variable bindings into h.
func parsePDU(b []byte, h *snmpHeader) error {
	var pdu, v []byte
	var err error
	if h.pdu, pdu, _, err = berRead(b); err != nil {
		return fmt.Errorf("the PDU: %w", err)
	}
	if h.pdu&0xe0 != 0xa0 {
		return fmt.Errorf("the PDU: tag 0x%02x", h.pdu)
	}
	for _, f := range []struct {
		to   *int64
		what string
	}{{&h.id, "the request id"}, {&h.status, "the error status"}, {&h.index, "the error index"}} {
		if v, pdu, err = berExpect(pdu, berInteger, f.what); err != nil {
			return err
		}
		if *f.to, err = berSigned(v); err != nil {
			return fmt.Errorf("%s: %w", f.what, err)
		}
	}
	if h.bindings, _, err = berExpect(pdu, berSequence, "the variable bindings"); err != nil {
		return err
	}
	return nil
}

// firstBinding reads the first variable binding: its OID, and its value's tag and content.
func firstBinding(b []byte) (oid string, tag byte, value []byte, err error) {
	if len(b) == 0 {
		return "", 0, nil, errors.New("none")
	}
	vb, _, err := berExpect(b, berSequence, "a binding")
	if err != nil {
		return "", 0, nil, err
	}
	o, vb, err := berExpect(vb, berOIDTag, "the OID")
	if err != nil {
		return "", 0, nil, err
	}
	if oid, err = berOIDText(o); err != nil {
		return "", 0, nil, err
	}
	if tag, value, _, err = berRead(vb); err != nil {
		return "", 0, nil, fmt.Errorf("the value: %w", err)
	}
	return oid, tag, value, nil
}
