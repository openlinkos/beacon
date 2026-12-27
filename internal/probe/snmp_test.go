package probe

import (
	"bytes"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/testutil/ports"
)

// The SNMP prober against a fake agent in the test: values of each kind, the conditions, the agent's
// errors and exceptions, a wrong community, silence, a closed port and answers that are not SNMP.

// snmpVar is what the fake agent answers for an OID: a value, or an error status.
type snmpVar struct {
	tag    byte
	value  []byte
	status int64
}

func snmpInt(n int64) snmpVar { return snmpVar{tag: berInteger, value: berInt(n)} }

func snmpUint(tag byte, n uint64) snmpVar {
	var b []byte
	for x := n; x > 0; x >>= 8 {
		b = append([]byte{byte(x)}, b...)
	}
	if len(b) == 0 || b[0]&0x80 != 0 {
		b = append([]byte{0}, b...)
	}
	return snmpVar{tag: tag, value: b}
}

func snmpOctets(s string) snmpVar { return snmpVar{tag: berOctets, value: []byte(s)} }

// snmpResponse is a GetResponse to request id for oid.
func snmpResponse(version int64, community string, id, status int64, oid string, tag byte, value []byte) []byte {
	arcs, _ := parseOID(oid)
	binding := berTLV(berSequence, berTLV(berOIDTag, berOID(arcs)), berTLV(tag, value))
	index := int64(0)
	if status != 0 {
		index = 1
	}
	pdu := berTLV(snmpRespPDU, berTLV(berInteger, berInt(id)), berTLV(berInteger, berInt(status)), berTLV(berInteger, berInt(index)),
		berTLV(berSequence, binding))
	return berTLV(berSequence, berTLV(berInteger, berInt(version)), berTLV(berOctets, []byte(community)), pdu)
}

// fakeSNMP answers a GetRequest in community with what values has for its OID, and noSuchName (v1) or
// noSuchObject (v2c) for one it lacks. It drops a request in another community without a word, as
// agents do.
func fakeSNMP(community string, values map[string]snmpVar) func([]byte) [][]byte {
	return func(req []byte) [][]byte {
		h, err := parseSNMP(req)
		if err != nil || h.pdu != snmpGetPDU || string(h.community) != community {
			return nil
		}
		oid, tag, _, err := firstBinding(h.bindings)
		if err != nil || tag != berNull {
			return nil
		}
		v, ok := values[oid]
		switch {
		case !ok && h.version == 0:
			v = snmpVar{tag: berNull, status: 2}
		case !ok:
			v = snmpVar{tag: snmpNoObject}
		}
		return [][]byte{snmpResponse(h.version, community, h.id, v.status, oid, v.tag, v.value)}
	}
}

// snmpAgent answers each request with what answer makes of it.
func snmpAgent(t *testing.T, answer func(h snmpHeader, oid string) [][]byte) string {
	t.Helper()
	return serveUDP(t, func(req []byte) [][]byte {
		h, err := parseSNMP(req)
		if err != nil {
			return nil
		}
		oid, _, _, _ := firstBinding(h.bindings)
		return answer(h, oid)
	})
}

func sampleOf(r Result, name string) (float64, bool) {
	for _, s := range r.Samples {
		if s.Name == name {
			return s.Value, true
		}
	}
	return 0, false
}

var snmpValues = map[string]snmpVar{
	"1.3.6.1.2.1.1.1.0":             snmpOctets("Linux router 5.15.0 #1 SMP x86_64\x00"),
	"1.3.6.1.2.1.1.2.0":             {tag: berOIDTag, value: berOID([]uint32{1, 3, 6, 1, 4, 1, 8072, 3, 2, 10})},
	"1.3.6.1.2.1.1.3.0":             snmpUint(snmpTicks, 123456),
	"1.3.6.1.2.1.2.1.0":             snmpInt(12),
	"1.3.6.1.2.1.2.2.1.6.2":         snmpOctets("\x00\x1a\x2b\x3c\x4d\x5e"),
	"1.3.6.1.2.1.31.1.1.1.6.1":      snmpUint(snmpCounter6, 1<<40),
	"1.3.6.1.2.1.2.2.1.10.1":        snmpUint(snmpCounter, math.MaxUint32),
	"1.3.6.1.2.1.4.20.1.1.10.0.0.1": {tag: snmpIP, value: []byte{10, 0, 0, 1}},
	"1.3.6.1.4.1.9.3":               snmpInt(-5),
	"1.3.6.1.4.1.9.4":               {tag: berNull},
	"1.3.6.1.4.1.9.5":               {tag: snmpOpaque, value: []byte{0x9f, 0x78}},
	"1.3.6.1.4.1.9.1":               {tag: berNull, status: 5},  // genErr
	"1.3.6.1.4.1.9.2":               {tag: berNull, status: 16}, // authorizationError
	"1.3.6.1.4.1.9.6":               {tag: snmpNoInst},
	"1.3.6.1.4.1.9.7":               {tag: snmpEndOfMIB},
}

func TestSNMP(t *testing.T) {
	p := &Prober{SecretsDir: secretsWith(t, "s3cret")}
	public := serveUDP(t, fakeSNMP("public", snmpValues))
	private := serveUDP(t, fakeSNMP("s3cret", snmpValues))
	get := func(oid string, f func(*SNMPModule)) Module {
		m := Module{Prober: "snmp", SNMP: SNMPModule{OID: oid}}
		if f != nil {
			f(&m.SNMP)
		}
		return m
	}
	cond := func(op, want string) func(*SNMPModule) {
		return func(s *SNMPModule) { s.Operator, s.Expect = op, want }
	}
	v1 := func(f func(*SNMPModule)) func(*SNMPModule) {
		return func(s *SNMPModule) {
			s.Version = "1"
			if f != nil {
				f(s)
			}
		}
	}
	for _, c := range []struct {
		what   string
		m      Module
		reason string
	}{
		{"v2c integer", get("1.3.6.1.2.1.2.1.0", nil), ""},
		{"v1 integer", get("1.3.6.1.2.1.2.1.0", v1(nil)), ""},
		{"leading dot", get(".1.3.6.1.2.1.2.1.0", nil), ""},
		{"ticks >", get("1.3.6.1.2.1.1.3.0", v1(cond(">", "1000"))), ""},
		{"ticks <", get("1.3.6.1.2.1.1.3.0", v1(cond("<", "1000"))), ReasonValue},
		{"integer >=", get("1.3.6.1.2.1.2.1.0", cond(">=", "12")), ""},
		{"integer <=", get("1.3.6.1.2.1.2.1.0", cond("<=", "11")), ReasonValue},
		{"integer == as a number", get("1.3.6.1.2.1.2.1.0", cond("==", "12.0")), ""},
		{"negative", get("1.3.6.1.4.1.9.3", cond("<", "0")), ""},
		{"counter64", get("1.3.6.1.2.1.31.1.1.1.6.1", cond(">", "1000000000000")), ""},
		{"counter32", get("1.3.6.1.2.1.2.2.1.10.1", cond("==", "4294967295")), ""},
		{"text contains", get("1.3.6.1.2.1.1.1.0", cond("contains", "Linux")), ""},
		{"text lacks", get("1.3.6.1.2.1.1.1.0", cond("contains", "BSD")), ReasonValue},
		{"text equal", get("1.3.6.1.2.1.1.1.0", cond("==", "Linux router 5.15.0 #1 SMP x86_64")), ""},
		{"expect alone", get("1.3.6.1.2.1.1.1.0", cond("", "Linux router 5.15.0 #1 SMP x86_64")), ""},
		{"expect alone, other", get("1.3.6.1.2.1.1.1.0", cond("", "other")), ReasonValue},
		{"not equal", get("1.3.6.1.2.1.1.1.0", cond("!=", "other")), ""},
		{"binary as hex", get("1.3.6.1.2.1.2.2.1.6.2", cond("==", "00:1a:2b:3c:4d:5e")), ""},
		{"address", get("1.3.6.1.2.1.4.20.1.1.10.0.0.1", cond("==", "10.0.0.1")), ""},
		{"oid", get("1.3.6.1.2.1.1.2.0", cond("==", "1.3.6.1.4.1.8072.3.2.10")), ""},
		{"null", get("1.3.6.1.4.1.9.4", cond("==", "")), ""},
		{"opaque", get("1.3.6.1.4.1.9.5", cond("==", "9f:78")), ""},
		{"v2c noSuchObject", get("1.3.6.1.2.1.99.0", nil), ReasonNoSuch},
		{"v2c noSuchInstance", get("1.3.6.1.4.1.9.6", nil), ReasonNoSuch},
		{"v2c endOfMibView", get("1.3.6.1.4.1.9.7", nil), ReasonNoSuch},
		{"v1 noSuchName", get("1.3.6.1.2.1.99.0", v1(nil)), ReasonNoSuch},
		{"genErr", get("1.3.6.1.4.1.9.1", nil), ReasonBanner},
		{"authorizationError", get("1.3.6.1.4.1.9.2", nil), ReasonAuth},
		{"a community with a path", get("1.3.6.1.2.1.2.1.0", func(s *SNMPModule) { s.CommunityFile = "../pw" }), ReasonConfig},
		{"a community file missing", get("1.3.6.1.2.1.2.1.0", func(s *SNMPModule) { s.CommunityFile = "none" }), ReasonConfig},
	} {
		wantReason(t, c.what, runService(t, p, c.m, public), c.reason)
	}

	r := runService(t, p, get("1.3.6.1.2.1.2.1.0", nil), public)
	if v, ok := sampleOf(r, "probe_snmp_value"); !ok || v != 12 {
		t.Errorf("a number is a result: %+v", r.Samples)
	}
	r = runService(t, p, get("1.3.6.1.2.1.1.3.0", cond("<", "1000")), public)
	if v, ok := sampleOf(r, "probe_snmp_value"); !ok || v != 123456 || !strings.Contains(r.Detail, "123456") {
		t.Errorf("a number is a result when the condition fails too: %+v %q", r.Samples, r.Detail)
	}
	if r := runService(t, p, get("1.3.6.1.2.1.1.1.0", nil), public); len(r.Samples) != 0 {
		t.Errorf("text is no result: %+v", r.Samples)
	}

	// the community from the secrets directory; the wrong one is dropped, and times out
	withFile := get("1.3.6.1.2.1.2.1.0", func(s *SNMPModule) { s.CommunityFile = "pw" })
	wantReason(t, "community file", runService(t, p, withFile, private), "")
	short := get("1.3.6.1.2.1.2.1.0", nil)
	short.Timeout = Duration(300 * time.Millisecond)
	r = runService(t, p, short, private)
	wantReason(t, "wrong community", r, ReasonTimeout)
	if strings.Contains(r.Detail, "s3cret") {
		t.Errorf("the community is in the detail: %q", r.Detail)
	}
	withFile.Timeout = Duration(300 * time.Millisecond)
	if r := runService(t, p, withFile, public); strings.Contains(r.Detail, "s3cret") || r.Reason != ReasonTimeout {
		t.Errorf("the secret community: %+v", r)
	}

	// silence, a closed port
	silent := serveUDP(t, func([]byte) [][]byte { return nil })
	wantReason(t, "silent", runService(t, p, short, silent), ReasonTimeout)
	wantReason(t, "closed", runService(t, p, get("1.3.6.1.2.1.2.1.0", nil), ports.RefusingUDP(t)), closedUDPReason())
}

// The agent's answers that are not what was asked: the request is sent again when the first goes
// unanswered, an answer to another request is passed over, and anything else that is not a
// GetResponse for the OID is a protocol failure.
func TestSNMPAnswers(t *testing.T) {
	p := &Prober{}
	m := Module{Prober: "snmp", SNMP: SNMPModule{OID: "1.3.6.1.2.1.2.1.0"}}
	var seen atomic.Int32
	secondTime := snmpAgent(t, func(h snmpHeader, oid string) [][]byte {
		if seen.Add(1) == 1 {
			return nil
		}
		return [][]byte{snmpResponse(h.version, "public", h.id, 0, oid, berInteger, berInt(1))}
	})
	wantReason(t, "sent again", runService(t, p, m, secondTime), "")
	if seen.Load() < 2 {
		t.Errorf("the request was sent %d times", seen.Load())
	}

	stale := snmpAgent(t, func(h snmpHeader, oid string) [][]byte {
		return [][]byte{
			snmpResponse(h.version, "public", h.id+1, 5, oid, berNull, nil),
			snmpResponse(h.version, "public", h.id, 0, oid, berInteger, berInt(1)),
		}
	})
	wantReason(t, "an earlier answer passed over", runService(t, p, m, stale), "")

	for what, answer := range map[string]func(h snmpHeader, oid string) []byte{
		"not snmp": func(snmpHeader, string) []byte { return []byte("HTTP/1.1 400 Bad Request\r\n\r\n") },
		"another oid": func(h snmpHeader, _ string) []byte {
			return snmpResponse(h.version, "public", h.id, 0, "1.3.6.1.2.1.2.2.0", berInteger, berInt(1))
		},
		"another pdu": func(h snmpHeader, oid string) []byte {
			b := snmpResponse(h.version, "public", h.id, 0, oid, berInteger, berInt(1))
			b[bytes.IndexByte(b, snmpRespPDU)] = snmpGetPDU
			return b
		},
		"another version": func(h snmpHeader, oid string) []byte {
			return snmpResponse(0, "public", h.id, 0, oid, berInteger, berInt(1))
		},
		"a bad integer": func(h snmpHeader, oid string) []byte {
			return snmpResponse(h.version, "public", h.id, 0, oid, berInteger, nil)
		},
		"a bad address": func(h snmpHeader, oid string) []byte {
			return snmpResponse(h.version, "public", h.id, 0, oid, snmpIP, []byte{10, 0, 1})
		},
		"cut short": func(h snmpHeader, oid string) []byte {
			b := snmpResponse(h.version, "public", h.id, 0, oid, berInteger, berInt(1))
			return b[:len(b)-2]
		},
		"no bindings": func(h snmpHeader, _ string) []byte {
			pdu := berTLV(snmpRespPDU, berTLV(berInteger, berInt(h.id)), berTLV(berInteger, berInt(0)), berTLV(berInteger, berInt(0)),
				berTLV(berSequence))
			return berTLV(berSequence, berTLV(berInteger, berInt(h.version)), berTLV(berOctets, []byte("public")), pdu)
		},
	} {
		addr := snmpAgent(t, func(h snmpHeader, oid string) [][]byte { return [][]byte{answer(h, oid)} })
		wantReason(t, what, runService(t, p, m, addr), ReasonProtocol)
	}
	other := snmpAgent(t, func(h snmpHeader, oid string) [][]byte {
		return [][]byte{snmpResponse(h.version, "public", h.id, 99, oid, berNull, nil)}
	})
	wantReason(t, "an error status SNMP does not define", runService(t, p, m, other), ReasonBanner)
}

func TestSNMPBER(t *testing.T) {
	for _, n := range []int{0, 1, 127, 128, 255, 256, 65535, 65536, 70000} {
		content := bytes.Repeat([]byte{'x'}, n)
		tag, got, rest, err := berRead(berTLV(berOctets, content))
		if err != nil || tag != berOctets || !bytes.Equal(got, content) || len(rest) != 0 {
			t.Errorf("length %d: %v", n, err)
		}
	}
	for n, want := range map[int][]byte{5: {5}, 127: {0x7f}, 128: {0x81, 0x80}, 256: {0x82, 1, 0}, 70000: {0x83, 1, 0x11, 0x70}} {
		if got := berLength(n); !bytes.Equal(got, want) {
			t.Errorf("berLength(%d) = % x, want % x", n, got, want)
		}
	}
	for _, bad := range [][]byte{{}, {0x02}, {0x02, 0x05, 1}, {0x1f, 0x01, 0}, {0x04, 0x80, 0, 0}, {0x04, 0x85, 1, 1, 1, 1, 1},
		{0x04, 0x84, 0xff, 0xff, 0xff, 0xff, 0}} {
		if _, _, _, err := berRead(bad); err == nil {
			t.Errorf("berRead(% x) reads", bad)
		}
	}

	for v, want := range map[int64][]byte{0: {0}, 127: {0x7f}, 128: {0, 0x80}, -128: {0x80}, -129: {0xff, 0x7f}, 256: {1, 0}, -1: {0xff}} {
		if got := berInt(v); !bytes.Equal(got, want) {
			t.Errorf("berInt(%d) = % x, want % x", v, got, want)
		}
	}
	for _, v := range []int64{0, 1, -1, 127, 128, -128, -129, 255, 256, 32767, -32768, 1 << 31, math.MaxInt64, math.MinInt64} {
		if got, err := berSigned(berInt(v)); err != nil || got != v {
			t.Errorf("INTEGER %d: %d %v", v, got, err)
		}
	}
	if _, err := berSigned(make([]byte, 9)); err == nil {
		t.Error("an INTEGER of nine bytes")
	}
	for b, want := range map[string]uint64{"\x00\xff\xff\xff\xff\xff\xff\xff\xff": math.MaxUint64, "\xff\xff\xff\xff": math.MaxUint32, "\x00": 0} {
		if got, err := berUnsigned([]byte(b)); err != nil || got != want {
			t.Errorf("unsigned % x: %d %v", b, got, err)
		}
	}
	if _, err := berUnsigned([]byte("\x01\x00\x00\x00\x00\x00\x00\x00\x00")); err == nil {
		t.Error("an unsigned number beyond 64 bits")
	}

	for oid, enc := range map[string][]byte{"1.3.6.1": {0x2b, 6, 1}, "2.999.3": {0x88, 0x37, 3}, "0.39": {0x27}} {
		arcs, err := parseOID(oid)
		if err != nil {
			t.Fatal(err)
		}
		if got := berOID(arcs); !bytes.Equal(got, enc) {
			t.Errorf("berOID(%s) = % x, want % x", oid, got, enc)
		}
	}
	for _, oid := range []string{"1.3.6.1.2.1.1.3.0", "2.999.3", "0.39", "1.3.6.1.4.1.4294967295.0", "2.4294967295", "1.39.128.16383.16384"} {
		arcs, err := parseOID(oid)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := berOIDText(berOID(arcs)); err != nil || got != oid || oidText(arcs) != oid {
			t.Errorf("OID %s: %s %v", oid, got, err)
		}
	}
	for _, bad := range [][]byte{{}, {0x2b, 0x86}, bytes.Repeat([]byte{0xff}, 10)} {
		if _, err := berOIDText(bad); err == nil {
			t.Errorf("berOIDText(% x) reads", bad)
		}
	}

	// a request reads back as it was made
	arcs, _ := parseOID("1.3.6.1.2.1.1.3.0")
	h, err := parseSNMP(snmpGet(1, "public", 4242, arcs))
	if err != nil || h.version != 1 || string(h.community) != "public" || h.pdu != snmpGetPDU || h.id != 4242 || h.status != 0 {
		t.Fatalf("request: %+v %v", h, err)
	}
	if oid, tag, value, err := firstBinding(h.bindings); err != nil || oid != "1.3.6.1.2.1.1.3.0" || tag != berNull || len(value) != 0 {
		t.Errorf("binding: %s %x %v", oid, tag, err)
	}
	long := strings.Repeat("c", 300)
	if h, err := parseSNMP(snmpGet(0, long, 1, arcs)); err != nil || string(h.community) != long {
		t.Errorf("a long community: %v", err)
	}

	if octetText([]byte("a\tb\r\n")) != "a\tb\r\n" || octetText([]byte{0xff, 0}) != "ff:00" || octetText(nil) != "" ||
		octetText([]byte("\x01x")) != "01:78" {
		t.Error("octetText")
	}
}

func TestSNMPCheck(t *testing.T) {
	var zero SNMPModule
	if err := zero.check(); err != nil {
		t.Errorf("the zero value: %v", err)
	}
	good := SNMPModule{Version: "1", OID: ".1.3.6.1.2.1.1.3.0", Operator: "contains", Expect: "x"}
	if err := good.check(); err != nil || good.OID != "1.3.6.1.2.1.1.3.0" {
		t.Errorf("good: %v %q", err, good.OID)
	}
	for want, s := range map[string]SNMPModule{
		"snmp.version":  {Version: "4"},
		"snmp.oid: two": {OID: "1"},
		"first number":  {OID: "3.1"},
		"second number": {OID: "1.40"},
		"numbers":       {OID: "1.3.x"},
		"4294967295":    {OID: "1.3.6.4294967296"},
		"two to 128":    {OID: "1" + strings.Repeat(".1", 128)},
		"at most 128":   {OID: "1" + strings.Repeat(".1", 800)},
		"empty":         {OID: "1..3"},
		"snmp.operator": {OID: "1.3", Operator: "~"},
		"snmp.expect":   {Expect: "a\nb"},
	} {
		if err := s.check(); err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(want, "empty")) {
			t.Errorf("%s: %v", want, err)
		}
	}
	for oid, ok := range map[string]bool{"1.3.6.1": true, ".1.3": true, "2.999": true, "0.0": true, "1.3.": false, "-1.3": false,
		"1.3.+6": false, " 1.3": false, "": false, "1.3.6.1.2.1.1.3.0 ": false} {
		if _, err := parseOID(oid); (err == nil) != ok {
			t.Errorf("parseOID(%q): %v", oid, err)
		}
	}
	for _, m := range []Module{{Prober: "snmp"}, {Prober: "snmp", SNMP: SNMPModule{Version: "2"}}} {
		if err := m.check(); err == nil {
			t.Errorf("module %+v: no error", m.SNMP)
		}
	}
	m := Module{Prober: "snmp", SNMP: SNMPModule{OID: "1.3.6.1.2.1.1.3.0", CommunityFile: "community"}}
	if err := m.check(); err != nil || m.Protocol() != 5 || CheckSecretFiles(&Modules{Modules: map[string]*Module{"m": &m}}) != nil {
		t.Errorf("module: %v, protocol %d", err, m.Protocol())
	}
	m.SNMP.CommunityFile = "/etc/snmp/community"
	if err := CheckSecretFiles(&Modules{Modules: map[string]*Module{"m": &m}}); err == nil || !strings.Contains(err.Error(), "snmp.community_file") {
		t.Errorf("a community file with a path: %v", err)
	}
}

// Whatever comes back, reading it does not panic: among the seeds, every prefix of an answer, and the
// answer with each of its bytes changed.
func FuzzSNMPAnswer(f *testing.F) {
	answer := snmpResponse(1, "public", 7, 0, "1.3.6.1.2.1.1.3.0", berOctets, []byte("Linux router"))
	for i := range answer {
		f.Add(answer[:i])
		for _, x := range []byte{0x00, 0x7f, 0x80, 0x84, 0xff} {
			b := bytes.Clone(answer)
			b[i] = x
			f.Add(b)
		}
	}
	f.Add(snmpResponse(1, "public", 7, 0, "1.3.6.1.2.1.1.3.0", snmpTicks, []byte{1, 0xe2, 0x40}))
	f.Add(snmpResponse(0, "public", 7, 2, "1.3.6.1.2.1.1.3.0", berNull, nil))
	f.Add(snmpResponse(1, "public", 7, 0, "2.999.3", snmpNoObject, nil))
	f.Add([]byte{0x30, 0x84, 0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(_ *testing.T, b []byte) {
		_, _, _, _ = snmpAnswer(b, 1, 7, "1.3.6.1.2.1.1.3.0")
	})
}
