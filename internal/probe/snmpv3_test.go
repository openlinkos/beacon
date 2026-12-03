package probe

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// SNMP v3 against a fake agent in the test that implements the User-based Security Model: discovery,
// each authentication protocol, each privacy protocol, time synchronisation, and the agent's Reports
// of a wrong password, an unknown user, a security level the user may not use and an unknown context.
// The agent checks the probe's HMACs and decrypts its requests with its own code and the standard
// library's ciphers; it shares with the probe only the BER framing and the password-to-key function,
// which RFC 3414's own vectors check.

// usmFakeUser is a user the fake agent knows.
type usmFakeUser struct{ auth, authPass, priv, privPass string }

// usmFakeHashes are the authentication protocols as the fake agent knows them.
var usmFakeHashes = map[string]struct {
	h   func() hash.Hash
	mac int
}{"MD5": {md5.New, 12}, "SHA": {sha1.New, 12}, "SHA224": {sha256.New224, 16}, "SHA256": {sha256.New, 24}, "SHA384": {sha512.New384, 32},
	"SHA512": {sha512.New, 48}}

type usmAgent struct {
	engineID         []byte
	boots, time      int64
	users            map[string]usmFakeUser
	contexts         []string // beside the default, ""
	values           map[string]snmpVar
	zeroDiscovery    bool // the discovery Report gives boots and time 0: the probe must learn them from a second Report
	reportDecryption bool // reports a request it cannot read, rather than dropping it
	forge            bool // signs its answers with a key of its own
	notInTime        atomic.Int32
}

func (a *usmAgent) keys(u usmFakeUser) (authKey, privKey []byte) {
	if u.auth == "" {
		return nil, nil
	}
	h := usmFakeHashes[u.auth].h
	authKey = usmLocalize(h, usmPasswordKey(h, u.authPass), a.engineID)
	if u.priv != "" {
		privKey = usmLocalize(h, usmPasswordKey(h, u.privPass), a.engineID)
	}
	return authKey, privKey
}

// send is the agent's message of pdu to msgID, at the level flags give, for user.
func (a *usmAgent) send(msgID int64, flags byte, userName string, u usmFakeUser, context string, pdu []byte, boots, t int64) []byte {
	authKey, privKey := a.keys(u)
	if a.forge {
		authKey = bytes.Repeat([]byte{7}, len(authKey))
	}
	scoped := berTLV(berSequence, berTLV(berOctets, a.engineID), berTLV(berOctets, []byte(context)), pdu)
	data, salt := scoped, []byte(nil)
	if flags&usmFlagPriv != 0 {
		salt = []byte{0, 0, 0, 7, 0, 0, 0, 42}
		data = berTLV(berOctets, fakeCrypt(u.priv, privKey, salt, boots, t, scoped, false))
	}
	var auth *usmHash
	if flags&usmFlagAuth != 0 {
		f := usmFakeHashes[u.auth]
		auth = &usmHash{f.h, f.mac}
	}
	return usmMessage(msgID, flags, a.engineID, boots, t, userName, auth, authKey, salt, data)
}

func (a *usmAgent) report(m usmMsg, oid string, flags byte, u usmFakeUser, boots, t int64) [][]byte {
	binding := berTLV(berSequence, berTLV(berOIDTag, berOID(mustOID(oid))), berTLV(snmpCounter, []byte{1}))
	pdu := berTLV(snmpReportPDU, berTLV(berInteger, berInt(0x7fffffff)), berTLV(berInteger, berInt(0)), berTLV(berInteger, berInt(0)),
		berTLV(berSequence, binding))
	return [][]byte{a.send(m.msgID, flags, string(m.user), u, "", pdu, boots, t)}
}

func (a *usmAgent) handle(req []byte) [][]byte {
	m, err := parseV3(req)
	if err != nil {
		return nil
	}
	none := usmFakeUser{}
	if !bytes.Equal(m.engineID, a.engineID) {
		if a.zeroDiscovery {
			return a.report(m, "1.3.6.1.6.3.15.1.1.4.0", 0, none, 0, 0)
		}
		return a.report(m, "1.3.6.1.6.3.15.1.1.4.0", 0, none, a.boots, a.time)
	}
	u, ok := a.users[string(m.user)]
	if !ok {
		return a.report(m, "1.3.6.1.6.3.15.1.1.3.0", 0, none, a.boots, a.time)
	}
	level := byte(0)
	if u.auth != "" {
		level |= usmFlagAuth
	}
	if u.priv != "" {
		level |= usmFlagPriv
	}
	if m.flags&(usmFlagAuth|usmFlagPriv) != level {
		return a.report(m, "1.3.6.1.6.3.15.1.1.1.0", 0, none, a.boots, a.time)
	}
	authKey, privKey := a.keys(u)
	if u.auth != "" {
		f := usmFakeHashes[u.auth]
		zeroed := bytes.Clone(m.raw)
		clear(zeroed[m.authAt : m.authAt+len(m.authParams)])
		mac := hmac.New(f.h, authKey)
		mac.Write(zeroed)
		if !hmac.Equal(mac.Sum(nil)[:f.mac], m.authParams) {
			return a.report(m, "1.3.6.1.6.3.15.1.1.5.0", 0, none, a.boots, a.time)
		}
		if m.boots != a.boots || m.time < a.time-150 || m.time > a.time+150 {
			a.notInTime.Add(1)
			return a.report(m, usmNotInTime, usmFlagAuth, u, a.boots, a.time)
		}
	}
	data := m.data
	if u.priv != "" {
		data = fakeCrypt(u.priv, privKey, m.privParams, m.boots, m.time, m.data, true)
	}
	fields := berFields{}
	fields.b, _, fields.err = berExpect(data, berSequence, "the scoped PDU")
	fields.next(berOctets, "the context engine ID")
	context := string(fields.next(berOctets, "the context name"))
	var h snmpHeader
	if fields.err != nil || parsePDU(fields.b, &h) != nil {
		if a.reportDecryption {
			return a.report(m, "1.3.6.1.6.3.15.1.1.6.0", 0, none, a.boots, a.time)
		}
		return nil // as most agents do with what they cannot parse
	}
	if context != "" && !slices.Contains(a.contexts, context) {
		return a.report(m, "1.3.6.1.6.3.12.1.5.0", level&usmFlagAuth, u, a.boots, a.time)
	}
	oid, _, _, _ := firstBinding(h.bindings)
	v, found := a.values[oid]
	if !found {
		v = snmpVar{tag: snmpNoObject}
	}
	binding := berTLV(berSequence, berTLV(berOIDTag, berOID(mustOID(oid))), berTLV(v.tag, v.value))
	pdu := berTLV(snmpRespPDU, berTLV(berInteger, berInt(h.id)), berTLV(berInteger, berInt(v.status)), berTLV(berInteger, berInt(0)),
		berTLV(berSequence, binding))
	return [][]byte{a.send(m.msgID, level, string(m.user), u, context, pdu, a.boots, a.time)}
}

// fakeCrypt is the agent's privacy, with the standard library's modes: CBC-DES (RFC 3414) and
// CFB128-AES-128 (RFC 3826).
func fakeCrypt(priv string, key, salt []byte, boots, t int64, in []byte, decrypt bool) []byte {
	if priv == "DES" {
		block, _ := des.NewCipher(key[:8])
		iv := make([]byte, 8)
		for i := range iv {
			iv[i] = key[8+i] ^ salt[i]
		}
		if decrypt {
			if len(in)%8 != 0 {
				return nil
			}
			out := make([]byte, len(in))
			cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, in)
			return out
		}
		out := make([]byte, (len(in)+7)/8*8)
		copy(out, in)
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, out)
		return out
	}
	block, _ := aes.NewCipher(key[:16])
	iv := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, uint32(boots)), uint32(t))
	iv = append(iv, salt...)
	out := make([]byte, len(in))
	if decrypt {
		cipher.NewCFBDecrypter(block, iv).XORKeyStream(out, in) //nolint:staticcheck // SA1019: the standard library's CFB, to check the probe's against
	} else {
		cipher.NewCFBEncrypter(block, iv).XORKeyStream(out, in) //nolint:staticcheck // SA1019: as above
	}
	return out
}

func mustOID(s string) []uint32 {
	arcs, err := parseOID(s)
	if err != nil {
		panic(err)
	}
	return arcs
}

// usmSecrets is a secrets directory with the passwords the tests use.
func usmSecrets(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, pw := range map[string]string{"auth": "maplesyrup", "priv": "privacy-please", "wrong": "not-the-password", "short": "abc"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(pw+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func newUSMAgent() *usmAgent {
	users := map[string]usmFakeUser{"plain": {}}
	for _, a := range SNMPAuthProtocols {
		users["auth-"+a] = usmFakeUser{auth: a, authPass: "maplesyrup"}
		for _, p := range SNMPPrivProtocols {
			users["priv-"+a+"-"+p] = usmFakeUser{auth: a, authPass: "maplesyrup", priv: p, privPass: "privacy-please"}
		}
	}
	return &usmAgent{engineID: []byte{0x80, 0, 0x1f, 0x88, 0x80, 0xde, 0xad, 0xbe, 0xef, 1, 2, 3}, boots: 7, time: 86400, users: users,
		contexts: []string{"vlan-10"}, values: snmpValues}
}

// v3Module is a v3 module getting the interface count (12 at the fake agent) as user.
func v3Module(user, auth, priv string) Module {
	s := SNMPModule{Version: "3", OID: "1.3.6.1.2.1.2.1.0", Username: user, Operator: "==", Expect: "12", AuthProtocol: auth, PrivProtocol: priv}
	if auth != "" {
		s.AuthPasswordFile = "auth"
	}
	if priv != "" {
		s.PrivPasswordFile = "priv"
	}
	return Module{Prober: "snmp", SNMP: s}
}

func TestSNMPv3(t *testing.T) {
	p := &Prober{SecretsDir: usmSecrets(t)}
	agent := newUSMAgent()
	addr := serveUDP(t, agent.handle)

	wantReason(t, "noAuthNoPriv", runService(t, p, v3Module("plain", "", ""), addr), "")
	for _, a := range SNMPAuthProtocols {
		wantReason(t, "authNoPriv "+a, runService(t, p, v3Module("auth-"+a, a, ""), addr), "")
		for _, pr := range SNMPPrivProtocols {
			r := runService(t, p, v3Module("priv-"+a+"-"+pr, a, pr), addr)
			wantReason(t, "authPriv "+a+" "+pr, r, "")
			if v, ok := sampleOf(r, "probe_snmp_value"); !ok || v != 12 {
				t.Errorf("authPriv %s %s: the value: %+v", a, pr, r.Samples)
			}
		}
	}
	text := v3Module("priv-SHA256-AES", "SHA256", "AES")
	text.SNMP.OID, text.SNMP.Operator, text.SNMP.Expect = "1.3.6.1.2.1.1.1.0", "contains", "Linux router"
	wantReason(t, "a text value, decrypted", runService(t, p, text, addr), "")
	missing := v3Module("priv-SHA-DES", "SHA", "DES")
	missing.SNMP.OID = "1.3.6.1.2.1.99.0"
	wantReason(t, "noSuchObject", runService(t, p, missing, addr), ReasonNoSuch)
	ctx := v3Module("auth-SHA", "SHA", "")
	ctx.SNMP.ContextName = "vlan-10"
	wantReason(t, "a context", runService(t, p, ctx, addr), "")
	ctx.SNMP.ContextName = "vlan-99"
	r := runService(t, p, ctx, addr)
	wantReason(t, "an unknown context", r, ReasonBanner)
	if !strings.Contains(r.Detail, "vlan-99") {
		t.Errorf("the detail names the context: %s", r.Detail)
	}

	// what an agent refuses
	wrongAuth := v3Module("priv-SHA-AES", "SHA", "AES")
	wrongAuth.SNMP.AuthPasswordFile = "wrong"
	r = runService(t, p, wrongAuth, addr)
	wantReason(t, "a wrong authentication password", r, ReasonAuth)
	if !strings.Contains(r.Detail, "usmStatsWrongDigests") || strings.Contains(r.Detail, "maplesyrup") || strings.Contains(r.Detail, "not-the-password") {
		t.Errorf("the detail: %s", r.Detail)
	}
	wantReason(t, "another authentication protocol", runService(t, p, v3Module("auth-SHA", "MD5", ""), addr), ReasonAuth)
	r = runService(t, p, v3Module("nobody", "SHA", ""), addr)
	wantReason(t, "an unknown user", r, ReasonAuth)
	if !strings.Contains(r.Detail, "usmStatsUnknownUserNames") {
		t.Errorf("the detail: %s", r.Detail)
	}
	wantReason(t, "a security level the user may not use", runService(t, p, v3Module("priv-SHA-AES", "SHA", ""), addr), ReasonAuth)
	wrongPriv := v3Module("priv-SHA-AES", "SHA", "AES")
	wrongPriv.SNMP.PrivPasswordFile = "wrong"
	wrongPriv.Timeout = Duration(500 * time.Millisecond)
	r = runService(t, p, wrongPriv, addr)
	wantReason(t, "a wrong privacy password, dropped", r, ReasonTimeout)
	if strings.Contains(r.Detail, "privacy-please") || strings.Contains(r.Detail, "not-the-password") {
		t.Errorf("a password in the detail: %s", r.Detail)
	}
	reporting := newUSMAgent()
	reporting.reportDecryption = true
	wrongPriv.SNMP.PrivProtocol = "DES"
	wrongPriv.SNMP.Username = "priv-SHA-DES"
	wantReason(t, "a wrong privacy password, reported", runService(t, p, wrongPriv, serveUDP(t, reporting.handle)), ReasonAuth)

	// time: an agent whose discovery says nothing of its clock tells it when the request misses it
	unsynced := newUSMAgent()
	unsynced.zeroDiscovery = true
	wantReason(t, "time synchronisation", runService(t, p, v3Module("priv-SHA512-AES", "SHA512", "AES"), serveUDP(t, unsynced.handle)), "")
	if unsynced.notInTime.Load() != 1 {
		t.Errorf("the request missed the window %d times", unsynced.notInTime.Load())
	}

	// an answer that does not authenticate is not taken
	forger := newUSMAgent()
	forger.forge = true
	r = runService(t, p, v3Module("auth-SHA256", "SHA256", ""), serveUDP(t, forger.handle))
	wantReason(t, "a forged answer", r, ReasonAuth)
	if !strings.Contains(r.Detail, "does not authenticate") {
		t.Errorf("the detail: %s", r.Detail)
	}

	// the module's own faults
	short := v3Module("auth-SHA", "SHA", "")
	short.SNMP.AuthPasswordFile = "short"
	wantReason(t, "a short password", runService(t, p, short, addr), ReasonConfig)
	none := v3Module("auth-SHA", "SHA", "")
	none.SNMP.AuthPasswordFile = "none"
	wantReason(t, "a missing password file", runService(t, p, none, addr), ReasonConfig)

	// an agent that gives no engine ID, and one that does not speak v3
	noEngine := serveUDP(t, func(req []byte) [][]byte {
		m, err := parseV3(req)
		if err != nil {
			return nil
		}
		return [][]byte{usmMessage(m.msgID, 0, nil, 0, 0, "", nil, nil, nil, berTLV(berSequence, berTLV(berOctets), berTLV(berOctets),
			berTLV(snmpReportPDU, berTLV(berInteger, berInt(1)), berTLV(berInteger, berInt(0)), berTLV(berInteger, berInt(0)), berTLV(berSequence))))}
	})
	wantReason(t, "no engine ID", runService(t, p, v3Module("plain", "", ""), noEngine), ReasonProtocol)
	v2c := serveUDP(t, func([]byte) [][]byte {
		return [][]byte{snmpResponse(1, "public", 1, 0, "1.3.6.1.2.1.2.1.0", berInteger, berInt(12))}
	})
	wantReason(t, "a v2c answer", runService(t, p, v3Module("plain", "", ""), v2c), ReasonProtocol)
}

// RFC 3414, A.3: the keys of the password maplesyrup, localised to engine 00…02.
func TestUSMKeys(t *testing.T) {
	engine, _ := hex.DecodeString("000000000000000000000002")
	for _, c := range []struct {
		h       func() hash.Hash
		ku, kul string
	}{
		{md5.New, "9faf3283884e92834ebc9847d8edd963", "526f5eed9fcce26f8964c2930787d82b"},
		{sha1.New, "9fb5cc0381497b3793528939ff788d5d79145211", "6695febc9288e36282235fc7151f128497b38f3f"},
	} {
		ku := usmPasswordKey(c.h, "maplesyrup")
		if hex.EncodeToString(ku) != c.ku {
			t.Errorf("Ku: %x", ku)
		}
		if kul := usmLocalize(c.h, ku, engine); hex.EncodeToString(kul) != c.kul {
			t.Errorf("Kul: %x", kul)
		}
	}
	// a password shorter than the 64 bytes hashed at a time wraps; a longer one is cut at the megabyte
	if a, b := usmPasswordKey(sha256.New, "abcdefgh"), usmPasswordKey(sha256.New, strings.Repeat("abcdefgh", 8)); !bytes.Equal(a, b) {
		t.Error("a password and itself repeated give other keys")
	}
}

// A message reads back as it was made, and its authentication parameters are where the HMAC goes.
func TestUSMMessage(t *testing.T) {
	auth := &usmHash{sha256.New, 24}
	key := bytes.Repeat([]byte{3}, 32)
	for _, user := range []string{"", "u", strings.Repeat("u", 32)} {
		for _, data := range [][]byte{berTLV(berSequence), berTLV(berOctets, make([]byte, 300))} {
			flags := byte(usmFlagAuth | usmFlagReportable)
			salt := []byte(nil)
			if data[0] == berOctets {
				flags |= usmFlagPriv
				salt = []byte{1, 2, 3, 4, 5, 6, 7, 8}
			}
			b := usmMessage(1234567, flags, []byte("engine-id"), 3, 70000, user, auth, key, salt, data)
			m, err := parseV3(b)
			if err != nil {
				t.Fatal(err)
			}
			if m.msgID != 1234567 || m.flags != flags || string(m.engineID) != "engine-id" || m.boots != 3 || m.time != 70000 ||
				string(m.user) != user || !bytes.Equal(m.privParams, salt) || len(m.authParams) != 24 {
				t.Errorf("read back: %+v", m)
			}
			if data[0] == berOctets && !bytes.Equal(m.data, data[4:]) { // past the tag and a length of three bytes
				t.Errorf("the encrypted data: %d bytes", len(m.data))
			}
			zeroed := bytes.Clone(b)
			clear(zeroed[m.authAt : m.authAt+24])
			mac := hmac.New(sha256.New, key)
			mac.Write(zeroed)
			if !bytes.Equal(mac.Sum(nil)[:24], m.authParams) {
				t.Errorf("user %q: the HMAC is not where the authentication parameters are", user)
			}
		}
	}
	for _, bad := range [][]byte{nil, berTLV(berSequence), snmpGet(1, "public", 1, mustOID("1.3.6.1")),
		berTLV(berSequence, berTLV(berInteger, berInt(3)), berTLV(berSequence, berTLV(berInteger, berInt(1)), berTLV(berInteger, berInt(484)),
			berTLV(berOctets, []byte{0, 0}), berTLV(berInteger, berInt(3))))} {
		if _, err := parseV3(bad); err == nil {
			t.Errorf("parseV3(% x) reads", bad)
		}
	}
}

// The probe's CFB is the standard library's.
func TestCFB128(t *testing.T) {
	block, _ := aes.NewCipher([]byte("0123456789abcdef"))
	iv := []byte("fedcba9876543210")
	for n := range 50 {
		plain := bytes.Repeat([]byte{byte(n)}, n)
		want := make([]byte, n)
		cipher.NewCFBEncrypter(block, iv).XORKeyStream(want, plain) //nolint:staticcheck // SA1019: the standard library's CFB, to check the probe's against
		got := bytes.Clone(plain)
		cfb128(block, iv, got, false)
		if !bytes.Equal(got, want) {
			t.Fatalf("%d bytes: % x, want % x", n, got, want)
		}
		cfb128(block, iv, got, true)
		if !bytes.Equal(got, plain) {
			t.Fatalf("%d bytes do not decrypt", n)
		}
	}
}

func TestSNMPv3Check(t *testing.T) {
	good := []SNMPModule{
		{Version: "3", OID: "1.3.6.1", Username: "probe"},
		{Version: "3", OID: "1.3.6.1", Username: "probe", AuthProtocol: "SHA512", AuthPasswordFile: "a", ContextName: "vlan-10"},
		{Version: "3", OID: "1.3.6.1", Username: strings.Repeat("u", 32), AuthProtocol: "MD5", AuthPasswordFile: "a", PrivProtocol: "DES",
			PrivPasswordFile: "p"},
	}
	for _, s := range good {
		m := Module{Prober: "snmp", SNMP: s}
		if err := m.check(); err != nil || m.Protocol() != 5 {
			t.Errorf("%+v: %v", s, err)
		}
		if err := CheckSecretFiles(&Modules{Modules: map[string]*Module{"m": &m}}); err != nil {
			t.Error(err)
		}
	}
	v3 := func(f func(*SNMPModule)) SNMPModule {
		s := SNMPModule{Version: "3", OID: "1.3.6.1", Username: "u"}
		f(&s)
		return s
	}
	for _, c := range []struct {
		want string
		s    SNMPModule
	}{
		{"are for SNMP v3", SNMPModule{OID: "1.3.6.1", Username: "probe"}},
		{"context_name are for", SNMPModule{Version: "1", OID: "1.3.6.1", ContextName: "x"}},
		{"snmp.username: the", v3(func(s *SNMPModule) { s.Username = "" })},
		{"1 to 32 bytes", v3(func(s *SNMPModule) { s.Username = strings.Repeat("u", 33) })},
		{"1 to 32 bytes", v3(func(s *SNMPModule) { s.Username = "a\tb" })},
		{"community_file is for", v3(func(s *SNMPModule) { s.CommunityFile = "c" })},
		{"snmp.auth_protocol: one", v3(func(s *SNMPModule) { s.AuthProtocol, s.AuthPasswordFile = "sha", "a" })},
		{"snmp.priv_protocol: one", v3(func(s *SNMPModule) {
			s.AuthProtocol, s.AuthPasswordFile, s.PrivProtocol, s.PrivPasswordFile = "SHA", "a", "AES256", "p"
		})},
		{"needs an auth_protocol", v3(func(s *SNMPModule) { s.PrivProtocol, s.PrivPasswordFile = "AES", "p" })},
		{"auth_password_file go", v3(func(s *SNMPModule) { s.AuthProtocol = "SHA" })},
		{"auth_password_file go", v3(func(s *SNMPModule) { s.AuthPasswordFile = "a" })},
		{"priv_password_file go", v3(func(s *SNMPModule) { s.AuthProtocol, s.AuthPasswordFile, s.PrivProtocol = "SHA", "a", "DES" })},
		{"priv_password_file go", v3(func(s *SNMPModule) { s.AuthProtocol, s.AuthPasswordFile, s.PrivPasswordFile = "SHA", "a", "p" })},
		{"snmp.context_name: at", v3(func(s *SNMPModule) { s.ContextName = "a\nb" })},
	} {
		if err := c.s.check(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.want, err)
		}
	}
	m := Module{Prober: "snmp", SNMP: SNMPModule{Version: "3", OID: "1.3.6.1", Username: "u", AuthProtocol: "SHA", AuthPasswordFile: "/etc/pw"}}
	if err := CheckSecretFiles(&Modules{Modules: map[string]*Module{"m": &m}}); err == nil || !strings.Contains(err.Error(), "snmp.auth_password_file") {
		t.Errorf("a password file with a path: %v", err)
	}
}

// Whatever an agent sends back, reading it does not panic: among the seeds, every prefix of an answer
// and the answer with each of its bytes changed.
func FuzzSNMPv3Answer(f *testing.F) {
	agent := newUSMAgent()
	u := &usmUser{name: "priv-SHA-AES", auth: &usmHash{sha1.New, 12}, priv: "AES", engineID: agent.engineID}
	u.authKey, u.privKey = agent.keys(agent.users["priv-SHA-AES"])
	pdu := berTLV(snmpRespPDU, berTLV(berInteger, berInt(1)), berTLV(berInteger, berInt(0)), berTLV(berInteger, berInt(0)),
		berTLV(berSequence, berTLV(berSequence, berTLV(berOIDTag, berOID(mustOID("1.3.6.1"))), berTLV(berInteger, berInt(5)))))
	answer := agent.send(9, usmFlagAuth|usmFlagPriv, u.name, agent.users[u.name], "", pdu, 7, 100)
	if _, _, err := u.open(answer); err != nil {
		f.Fatal(err)
	}
	for i := range answer {
		f.Add(answer[:i])
		for _, x := range []byte{0x00, 0x7f, 0x80, 0x84, 0xff} {
			b := bytes.Clone(answer)
			b[i] = x
			f.Add(b)
		}
	}
	f.Fuzz(func(_ *testing.T, b []byte) {
		_, _, _ = u.open(b)
		_, _ = parseV3(b)
	})
}
