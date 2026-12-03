package probe

import (
	"bytes"
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/des" //nolint:gosec // G502: SNMP v3's CBC-DES privacy (RFC 3414); the probe speaks what the agent is set to, it does not choose it
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // G501: HMAC-MD5-96 (RFC 3414), as above
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // G505: HMAC-SHA-96 (RFC 3414), as above
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"net"
	"slices"
	"strings"
	"time"
)

// ---- SNMP v3

// SNMP v3 (RFC 3412) with the User-based Security Model (RFC 3414). The probe first learns the agent's
// engine ID, boots and time from the Report that a request without them draws (discovery, RFC 3414
// section 4), then localises the user's keys to that engine: each password is stretched to a key (a
// megabyte of it hashed) and hashed again with the engine ID. It then sends the GetRequest, at the
// security level the module asks for: authenticated with HMAC-MD5-96 or HMAC-SHA-96 (RFC 3414) or
// HMAC-SHA-2 (RFC 7860), and encrypted with CBC-DES (RFC 3414) or CFB128-AES-128 (RFC 3826). An agent
// whose time window the request misses answers with a Report of its boots and time, and the probe
// sends the request once more with them. The answer must be authenticated and encrypted as the request
// was, and is checked with the same keys.
//
// Failures, beside those of v1 and v2c: auth when the agent reports an unknown user, a wrong digest (a
// wrong authentication password or protocol), a security level the user may not use, a request it
// could not decrypt, or a time window the probe could not meet, and when its answer does not
// authenticate; protocol when the agent gives no engine ID or answers in another way than asked; banner
// for a context it does not know. A wrong privacy password garbles the request, which most agents drop
// without a word: a timeout. The passwords and keys are never in an error or a result.

// SNMP v3's own values.
const (
	snmpReportPDU     = 0xa8
	snmpV3MaxSize     = 65507 // the largest message the probe takes, as it says in each request
	usmFlagAuth       = 0x01
	usmFlagPriv       = 0x02
	usmFlagReportable = 0x04
	usmSecurityModel  = 3
	usmMinPassword    = 8 // RFC 3414, 11.2: shorter passwords are refused, as agents refuse them
	usmMaxName        = 32
	usmNotInTime      = "1.3.6.1.6.3.15.1.1.2.0"
)

// usmHash is an authentication protocol: its hash, and how many bytes of the HMAC a message carries.
type usmHash struct {
	hash func() hash.Hash
	mac  int
}

var usmHashes = map[string]usmHash{
	"MD5": {md5.New, 12}, "SHA": {sha1.New, 12}, "SHA224": {sha256.New224, 16}, "SHA256": {sha256.New, 24},
	"SHA384": {sha512.New384, 32}, "SHA512": {sha512.New, 48},
}

// usmReports are what an agent's Report says went wrong, by the counter it names.
var usmReports = map[string]struct{ reason, what string }{
	"1.3.6.1.6.3.15.1.1.1.0": {ReasonAuth, "the user may not use this security level (usmStatsUnsupportedSecLevels)"},
	usmNotInTime:             {ReasonAuth, "the request missed the agent's time window (usmStatsNotInTimeWindows)"},
	"1.3.6.1.6.3.15.1.1.3.0": {ReasonAuth, "the agent knows no such user (usmStatsUnknownUserNames)"},
	"1.3.6.1.6.3.15.1.1.4.0": {ReasonProtocol, "the agent does not know the engine ID it gave (usmStatsUnknownEngineIDs)"},
	"1.3.6.1.6.3.15.1.1.5.0": {ReasonAuth, "the request does not authenticate: a wrong authentication password or protocol (usmStatsWrongDigests)"},
	"1.3.6.1.6.3.15.1.1.6.0": {ReasonAuth, "the agent could not decrypt the request: a wrong privacy password or protocol (usmStatsDecryptionErrors)"},
	"1.3.6.1.6.3.12.1.4.0":   {ReasonBanner, "the context is not available (snmpUnavailableContexts)"},
	"1.3.6.1.6.3.12.1.5.0":   {ReasonBanner, "the agent knows no such context (snmpUnknownContexts)"},
}

// checkV3 checks the settings of SNMP v3, which no other version takes.
func (s *SNMPModule) checkV3() error {
	if s.Version != "3" {
		if s.Username != "" || s.AuthProtocol != "" || s.AuthPasswordFile != "" || s.PrivProtocol != "" || s.PrivPasswordFile != "" ||
			s.ContextName != "" {
			return errors.New("snmp: username, auth_protocol, auth_password_file, priv_protocol, priv_password_file and context_name " +
				"are for SNMP v3 (version 3)")
		}
		return nil
	}
	switch {
	case s.Username == "" || !oneLine(s.Username, usmMaxName):
		return errors.New("snmp.username: the SNMP v3 user, 1 to 32 bytes on one line")
	case s.CommunityFile != "":
		return errors.New("snmp.community_file is for v1 and v2c; SNMP v3 signs in as snmp.username")
	case s.AuthProtocol != "" && !slices.Contains(SNMPAuthProtocols, s.AuthProtocol):
		return fmt.Errorf("snmp.auth_protocol: one of %s, not %q", strings.Join(SNMPAuthProtocols, ", "), s.AuthProtocol)
	case s.PrivProtocol != "" && !slices.Contains(SNMPPrivProtocols, s.PrivProtocol):
		return fmt.Errorf("snmp.priv_protocol: one of %s, not %q", strings.Join(SNMPPrivProtocols, ", "), s.PrivProtocol)
	case s.PrivProtocol != "" && s.AuthProtocol == "":
		return errors.New("snmp.priv_protocol needs an auth_protocol: SNMP v3 encrypts only what it authenticates (authPriv)")
	case (s.AuthProtocol == "") != (s.AuthPasswordFile == ""):
		return errors.New("snmp.auth_protocol and snmp.auth_password_file go together")
	case (s.PrivProtocol == "") != (s.PrivPasswordFile == ""):
		return errors.New("snmp.priv_protocol and snmp.priv_password_file go together")
	case !oneLine(s.ContextName, usmMaxName):
		return errors.New("snmp.context_name: at most 32 bytes, on one line")
	}
	return nil
}

// usmUser is an SNMP v3 user, its keys, and what the probe learns of the agent's engine.
type usmUser struct {
	name, context    string
	auth             *usmHash // nil: noAuthNoPriv
	priv             string   // DES or AES; "": no privacy
	authKu, privKu   []byte   // the passwords' keys
	authKey, privKey []byte   // the keys localised to the engine
	engineID         []byte
	boots, time      int64
	timeAt           time.Time // when the agent's time was time
	salt             uint64    // the privacy salt, a counter from a random start
}

// usmUser reads the module's v3 user and its passwords from the secrets directory, and stretches them
// to keys.
func (p *Prober) usmUser(m SNMPModule) (*usmUser, error) {
	u := &usmUser{name: m.Username, context: m.ContextName}
	if m.AuthProtocol != "" {
		h, ok := usmHashes[m.AuthProtocol]
		if !ok {
			return nil, configError("snmp.auth_protocol: one of %s", strings.Join(SNMPAuthProtocols, ", "))
		}
		pw, err := p.secret("snmp.auth_password_file", m.AuthPasswordFile)
		if err != nil {
			return nil, err
		}
		if len(pw) < usmMinPassword {
			return nil, configError("snmp.auth_password_file: a password of at least %d characters, as SNMP v3 asks", usmMinPassword)
		}
		u.auth, u.authKu = &h, usmPasswordKey(h.hash, pw)
	}
	if m.PrivProtocol != "" {
		if u.auth == nil || !slices.Contains(SNMPPrivProtocols, m.PrivProtocol) {
			return nil, configError("snmp.priv_protocol: one of %s, with an auth_protocol", strings.Join(SNMPPrivProtocols, ", "))
		}
		pw, err := p.secret("snmp.priv_password_file", m.PrivPasswordFile)
		if err != nil {
			return nil, err
		}
		if len(pw) < usmMinPassword {
			return nil, configError("snmp.priv_password_file: a password of at least %d characters, as SNMP v3 asks", usmMinPassword)
		}
		u.priv, u.privKu = m.PrivProtocol, usmPasswordKey(u.auth.hash, pw)
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	u.salt = binary.BigEndian.Uint64(b[:])
	return u, nil
}

// usmPasswordKey is a password stretched to a key (RFC 3414, A.2): the hash of the password repeated
// to a megabyte.
func usmPasswordKey(h func() hash.Hash, password string) []byte {
	d := h()
	var buf [64]byte
	for i, n := 0, 0; n < 1<<20; n += len(buf) {
		for j := range buf {
			buf[j] = password[i]
			if i++; i == len(password) {
				i = 0
			}
		}
		d.Write(buf[:])
	}
	return d.Sum(nil)
}

// usmLocalize is a key localised to an engine (RFC 3414, A.2): the hash of the key, the engine ID and
// the key again.
func usmLocalize(h func() hash.Hash, key, engineID []byte) []byte {
	d := h()
	d.Write(key)
	d.Write(engineID)
	d.Write(key)
	return d.Sum(nil)
}

// get discovers the agent's engine and gets arcs' value with request id, in the user's security
// level: the PDU of the agent's answer.
func (u *usmUser) get(ctx context.Context, conn net.Conn, id int64, arcs []uint32) (snmpHeader, error) {
	if err := u.discover(ctx, conn); err != nil {
		return snmpHeader{}, err
	}
	binding := berTLV(berSequence, berTLV(berOIDTag, berOID(arcs)), berTLV(berNull))
	pdu := berTLV(snmpGetPDU, berTLV(berInteger, berInt(id)), berTLV(berInteger, berInt(0)), berTLV(berInteger, berInt(0)),
		berTLV(berSequence, binding))
	for synced := false; ; synced = true {
		msgID := snmpRandomID()
		req, err := u.request(msgID, pdu)
		if err != nil {
			return snmpHeader{}, err
		}
		ans, err := exchangeUDP(ctx, conn, req, usmAccept(msgID))
		if err != nil {
			return snmpHeader{}, err
		}
		h, m, err := u.open(ans)
		if err != nil || h.pdu != snmpReportPDU {
			return h, err
		}
		oid, _, _, _ := firstBinding(h.bindings)
		if oid == usmNotInTime && !synced {
			u.boots, u.time, u.timeAt = m.boots, m.time, time.Now()
			continue
		}
		return h, usmReport(oid, u.context)
	}
}

// discover asks the agent for its engine ID, boots and time with a request that carries none, and
// localises the user's keys to the engine.
func (u *usmUser) discover(ctx context.Context, conn net.Conn) error {
	msgID := snmpRandomID()
	pdu := berTLV(snmpGetPDU, berTLV(berInteger, berInt(snmpRandomID())), berTLV(berInteger, berInt(0)), berTLV(berInteger, berInt(0)),
		berTLV(berSequence))
	req := usmMessage(msgID, usmFlagReportable, nil, 0, 0, "", nil, nil, nil, berTLV(berSequence, berTLV(berOctets), berTLV(berOctets), pdu))
	ans, err := exchangeUDP(ctx, conn, req, usmAccept(msgID))
	if err != nil {
		return err
	}
	m, err := parseV3(ans)
	switch {
	case err != nil:
		return protocolError("not an SNMP v3 message: %v", err)
	case len(m.engineID) < 5 || len(m.engineID) > 32:
		return protocolError("the agent gave no engine ID (%d bytes, not 5 to 32)", len(m.engineID))
	case m.boots < 0 || m.time < 0:
		return protocolError("the agent gave a negative engine boots or time")
	}
	u.engineID, u.boots, u.time, u.timeAt = bytes.Clone(m.engineID), m.boots, m.time, time.Now()
	if u.auth != nil {
		u.authKey = usmLocalize(u.auth.hash, u.authKu, u.engineID)
	}
	if u.priv != "" {
		u.privKey = usmLocalize(u.auth.hash, u.privKu, u.engineID)
	}
	return nil
}

// usmAccept takes the datagrams that answer message msgID, and anything that is not SNMP v3 (to fail).
func usmAccept(msgID int64) func([]byte) bool {
	return func(b []byte) bool {
		m, err := parseV3(b)
		return err != nil || m.msgID == msgID
	}
}

// usmReport is the failure an agent's Report names.
func usmReport(oid, context string) error {
	r, ok := usmReports[oid]
	switch {
	case !ok:
		return answerError("the agent reported %.80s", oid)
	case r.reason == ReasonBanner:
		return answerError("context %q: %s", context, r.what)
	}
	return &stepError{r.reason, errors.New(r.what)}
}

// request is the message holding pdu, scoped to the engine and the context, authenticated and
// encrypted as the user's security level asks.
func (u *usmUser) request(msgID int64, pdu []byte) ([]byte, error) {
	scoped := berTLV(berSequence, berTLV(berOctets, u.engineID), berTLV(berOctets, []byte(u.context)), pdu)
	t := u.time + int64(time.Since(u.timeAt)/time.Second)
	flags := byte(usmFlagReportable)
	data, salt := scoped, []byte(nil)
	if u.auth != nil {
		flags |= usmFlagAuth
	}
	if u.priv != "" {
		flags |= usmFlagPriv
		u.salt++
		salt = binary.BigEndian.AppendUint64(nil, u.salt)
		enc, err := u.crypt(scoped, salt, u.boots, t, false)
		if err != nil {
			return nil, err
		}
		data = berTLV(berOctets, enc)
	}
	return usmMessage(msgID, flags, u.engineID, u.boots, t, u.name, u.auth, u.authKey, salt, data), nil
}

// usmMessage is an SNMP v3 message of data (a scoped PDU, or one encrypted, as an OCTET STRING), with
// the user's security parameters, authenticated with key when flags say so.
func usmMessage(msgID int64, flags byte, engineID []byte, boots, t int64, user string, auth *usmHash, key, salt, data []byte) []byte {
	var authParams []byte
	if flags&usmFlagAuth != 0 {
		authParams = make([]byte, auth.mac) // zeros while the HMAC is computed
	}
	pre := slices.Concat(berTLV(berOctets, engineID), berTLV(berInteger, berInt(boots)), berTLV(berInteger, berInt(t)),
		berTLV(berOctets, []byte(user)))
	authTLV, privTLV := berTLV(berOctets, authParams), berTLV(berOctets, salt)
	sec := berTLV(berSequence, pre, authTLV, privTLV)
	// The authentication parameters end where the privacy parameters begin, at the end of sec, which
	// ends where the data begin, at the end of the message.
	at := len(sec) - len(privTLV) - len(authParams)

	version := berTLV(berInteger, berInt(3))
	header := berTLV(berSequence, berTLV(berInteger, berInt(msgID)), berTLV(berInteger, berInt(snmpV3MaxSize)), berTLV(berOctets, []byte{flags}),
		berTLV(berInteger, berInt(usmSecurityModel)))
	secOctets := berTLV(berOctets, sec)
	msg := berTLV(berSequence, version, header, secOctets, data)
	at += len(msg) - len(data) - len(sec)
	if authParams != nil {
		copy(msg[at:], usmMAC(auth, key, msg))
	}
	return msg
}

// usmMAC is a message's HMAC, cut to what the protocol carries.
func usmMAC(auth *usmHash, key, msg []byte) []byte {
	m := hmac.New(auth.hash, key)
	m.Write(msg)
	return m.Sum(nil)[:auth.mac]
}

// usmMsg is an SNMP v3 message as read: its header, its security parameters and its data, still
// encrypted when its flags say so.
type usmMsg struct {
	raw                    []byte // the message
	msgID                  int64
	flags                  byte
	engineID, user         []byte
	boots, time            int64
	authParams, privParams []byte
	authAt                 int    // where authParams are in raw
	data                   []byte // the scoped PDU's encoding, or its encryption
}

// parseV3 reads an SNMP v3 message with the User-based Security Model, up to its data.
func parseV3(b []byte) (usmMsg, error) {
	var m usmMsg
	content, rest, err := berExpect(b, berSequence, "the message")
	if err != nil {
		return m, err
	}
	m.raw = b[:len(b)-len(rest)]
	msg := berFields{b: content}
	if v := msg.int("the version"); msg.err == nil && v != 3 {
		return m, fmt.Errorf("version %d, not 3", v)
	}
	header := berFields{b: msg.next(berSequence, "the header")}
	m.msgID = header.int("the message id")
	header.int("the largest size")
	flags := header.next(berOctets, "the flags")
	model := header.int("the security model")
	sec := berFields{b: msg.next(berOctets, "the security parameters")}
	usm := berFields{b: sec.next(berSequence, "the security parameters")}
	m.engineID = usm.next(berOctets, "the engine ID")
	m.boots, m.time = usm.int("the engine boots"), usm.int("the engine time")
	m.user = usm.next(berOctets, "the user name")
	m.authParams = usm.next(berOctets, "the authentication parameters")
	m.privParams = usm.next(berOctets, "the privacy parameters")
	switch err := cmp.Or(msg.err, header.err, sec.err, usm.err); {
	case err != nil:
		return m, err
	case len(flags) != 1:
		return m, errors.New("flags of other than one byte")
	case model != usmSecurityModel:
		return m, fmt.Errorf("security model %d, not the User-based one", model)
	}
	m.flags = flags[0]
	// Each slice read off b runs to the end of b's array, so that capacities give offsets.
	if m.authAt = cap(m.raw) - cap(m.authParams); m.authAt < 0 || m.authAt+len(m.authParams) > len(m.raw) {
		return m, errors.New("the authentication parameters outside the message")
	}
	if m.flags&usmFlagPriv != 0 {
		m.data = msg.next(berOctets, "the encrypted PDU")
		return m, msg.err
	}
	tag, _, after, err := berRead(msg.b)
	if err != nil || tag != berSequence {
		return m, errors.New("the scoped PDU: not a SEQUENCE")
	}
	m.data = msg.b[:len(msg.b)-len(after)]
	return m, nil
}

// berFields reads the values of a SEQUENCE in turn; after the first that fails, err says why and each
// later read is empty.
type berFields struct {
	b   []byte
	err error
}

func (f *berFields) next(tag byte, what string) []byte {
	if f.err != nil {
		return nil
	}
	var c []byte
	c, f.b, f.err = berExpect(f.b, tag, what)
	return c
}

func (f *berFields) int(what string) int64 {
	v := f.next(berInteger, what)
	if f.err != nil {
		return 0
	}
	n, err := berSigned(v)
	if err != nil {
		f.err = fmt.Errorf("%s: %w", what, err)
	}
	return n
}

// open reads the agent's answer: an answer must be authenticated and encrypted as the request was,
// and a Report, which may not be, is the PDU its caller reads.
func (u *usmUser) open(b []byte) (snmpHeader, usmMsg, error) {
	var h snmpHeader
	m, err := parseV3(b)
	if err != nil {
		return h, m, protocolError("not an SNMP v3 message: %v", err)
	}
	if m.flags&usmFlagAuth != 0 {
		if u.auth == nil {
			return h, m, protocolError("an authenticated answer to a request without authentication")
		}
		signed := bytes.Clone(m.raw)
		clear(signed[m.authAt : m.authAt+len(m.authParams)])
		if len(m.authParams) != u.auth.mac || !bytes.Equal(m.engineID, u.engineID) || !hmac.Equal(usmMAC(u.auth, u.authKey, signed), m.authParams) {
			return h, m, authError("the agent's answer does not authenticate with the user's key")
		}
	}
	data := m.data
	if m.flags&usmFlagPriv != 0 {
		if m.flags&usmFlagAuth == 0 || u.priv == "" {
			return h, m, protocolError("an encrypted answer to a request without privacy")
		}
		if data, err = u.crypt(m.data, m.privParams, m.boots, m.time, true); err != nil {
			return h, m, protocolError("the agent's answer: %v", err)
		}
	}
	scoped, _, err := berExpect(data, berSequence, "the scoped PDU") // DES's padding follows
	if err == nil {
		_, scoped, err = berExpect(scoped, berOctets, "the context engine ID")
	}
	if err == nil {
		_, scoped, err = berExpect(scoped, berOctets, "the context name")
	}
	if err == nil {
		err = parsePDU(scoped, &h)
	}
	if err != nil {
		return h, m, protocolError("the agent's answer: %v", err)
	}
	h.version = 3
	want := byte(0)
	if u.auth != nil {
		want |= usmFlagAuth
	}
	if u.priv != "" {
		want |= usmFlagPriv
	}
	if h.pdu != snmpReportPDU && m.flags&(usmFlagAuth|usmFlagPriv) != want {
		return h, m, protocolError("an answer less protected than the request (flags 0x%02x)", m.flags)
	}
	return h, m, nil
}

// crypt encrypts a scoped PDU, or decrypts one, with the privacy key and the message's salt: CBC-DES,
// its IV the key's last eight bytes and the salt (RFC 3414, 8.1.1), or CFB128-AES-128, its IV the
// engine's boots and time and the salt (RFC 3826, 3.1.2).
func (u *usmUser) crypt(in, salt []byte, boots, t int64, decrypt bool) ([]byte, error) {
	if len(salt) != 8 {
		return nil, errors.New("privacy parameters of other than 8 bytes")
	}
	if u.priv == "DES" {
		block, err := des.NewCipher(u.privKey[:8]) //nolint:gosec // G405: SNMP v3's DES privacy, as above
		if err != nil {
			return nil, err
		}
		iv := make([]byte, 8)
		for i := range iv {
			iv[i] = u.privKey[8+i] ^ salt[i]
		}
		if decrypt {
			if len(in) == 0 || len(in)%8 != 0 {
				return nil, errors.New("DES ciphertext of other than whole blocks")
			}
			out := make([]byte, len(in))
			cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, in)
			return out, nil
		}
		out := make([]byte, (len(in)+7)/8*8) // padded with zeros, which the BER length leaves out
		copy(out, in)
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, out)
		return out, nil
	}
	block, err := aes.NewCipher(u.privKey[:16])
	if err != nil {
		return nil, err
	}
	iv := binary.BigEndian.AppendUint32(nil, uint32(boots))
	iv = binary.BigEndian.AppendUint32(iv, uint32(t))
	out := bytes.Clone(in)
	cfb128(block, append(iv, salt...), out, decrypt)
	return out, nil
}

// cfb128 encrypts or decrypts b in place in 128-bit cipher feedback mode, as RFC 3826 has AES used:
// each block is XORed with the encryption of the ciphertext before it, the IV first.
func cfb128(block cipher.Block, iv, b []byte, decrypt bool) {
	var reg, stream [16]byte
	copy(reg[:], iv)
	for i := 0; i < len(b); i += 16 {
		block.Encrypt(stream[:], reg[:])
		for j := 0; j < 16 && i+j < len(b); j++ {
			c := b[i+j]
			b[i+j] ^= stream[j]
			if decrypt {
				reg[j] = c
			} else {
				reg[j] = b[i+j]
			}
		}
	}
}
