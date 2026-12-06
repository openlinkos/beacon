package webauthn

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"testing"
)

// What the encoder writes, the decoder reads back the same, with maps in CTAP2's canonical order.
func TestEncodeCBOR(t *testing.T) {
	v := MapOf(
		Pair{TextString("authData"), ByteString([]byte{1, 2, 3})},
		Pair{TextString("fmt"), TextString("none")},
		Pair{Int(-3), Int(-1000000)},
		Pair{Int(1), Int(65536)},
		Pair{TextString("attStmt"), MapOf()},
		Pair{Int(-1), Value{Kind: KindArray, Array: []Value{Int(0), {Kind: KindBool, Bool: true}, {Kind: KindNull}}}},
	)
	raw := EncodeCBOR(v)
	got, err := DecodeAll(raw)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, p := range got.Map {
		k, _ := p.Key.key()
		keys = append(keys, k)
	}
	// the keys by their encoding: 1 (0x01), -1 (0x20), -3 (0x22), then the texts, shorter first
	want := []string{"i1", "i-1", "i-3", "tfmt", "tattStmt", "tauthData"}
	if len(keys) != len(want) {
		t.Fatalf("keys %v", keys)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("keys in the order %v, want %v", keys, want)
		}
	}
	if n, _ := got.Get(1); n.Int != 65536 {
		t.Errorf("1: %+v", n)
	}
	if n, _ := got.Get(-3); n.Int != -1000000 {
		t.Errorf("-3: %+v", n)
	}
	if b, _ := got.GetText("authData"); !bytes.Equal(b.Bytes, []byte{1, 2, 3}) {
		t.Errorf("authData: %+v", b)
	}
	for _, c := range []struct {
		v    Value
		want string
	}{
		{Int(0), "00"}, {Int(23), "17"}, {Int(24), "1818"}, {Int(255), "18ff"}, {Int(256), "190100"},
		{Int(-1), "20"}, {Int(-25), "3818"}, {Int(-7), "26"}, {Int(-257), "390100"},
		{TextString("a"), "6161"}, {ByteString(nil), "40"}, {MapOf(), "a0"},
	} {
		if got := hex.EncodeToString(EncodeCBOR(c.v)); got != c.want {
			t.Errorf("%+v: %s, want %s", c.v, got, c.want)
		}
	}
}

// The client data is valid JSON in the order the limited verification algorithm expects, with only
// the quote and the backslash escaped by a backslash.
func TestClientDataJSON(t *testing.T) {
	raw := ClientDataJSON("webauthn.get", []byte{0xfb, 0xff, 0x01}, "https://example.com", false, "")
	if string(raw) != `{"type":"webauthn.get","challenge":"-_8B","origin":"https://example.com","crossOrigin":false}` {
		t.Fatalf("%s", raw)
	}
	raw = ClientDataJSON("webauthn.create", []byte("x"), "https://a\"b\\c\x01ü", true, "https://top.example.com")
	var c map[string]any
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if c["origin"] != "https://a\"b\\c\x01ü" || c["crossOrigin"] != true || c["topOrigin"] != "https://top.example.com" {
		t.Fatalf("%v", c)
	}
	if !bytes.Contains(raw, []byte(`\u0001ü`)) {
		t.Fatalf("%s", raw)
	}
}

// A registration and an assertion made with these parts pass the relying party's own checks.
func TestAuthenticatorRoundTrip(t *testing.T) {
	rp, err := NewRelyingParty("https://beacon.example.com")
	if err != nil {
		t.Fatal(err)
	}
	key, err := NewES256Key()
	if err != nil {
		t.Fatal(err)
	}
	cose, err := ES256COSE(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	id := []byte("credential-0001")
	challenge := bytes.Repeat([]byte{7}, 32)
	flags := FlagUserPresent | FlagUserVerified | FlagBackupEligible | FlagBackedUp
	auth := AuthenticatorData(rp.ID, flags, 0, &AttestedCredential{AAGUID: [16]byte{1}, ID: id, PublicKey: cose})
	reg := map[string]any{"id": Encode(id), "rawId": Encode(id), "type": "public-key", "response": map[string]any{
		"clientDataJSON":    Encode(ClientDataJSON("webauthn.create", challenge, rp.Origin, false, "")),
		"attestationObject": Encode(NoneAttestation(auth)),
	}}
	b, _ := json.Marshal(reg)
	parsed, err := ParseRegistration(b)
	if err != nil {
		t.Fatal(err)
	}
	cred, err := rp.VerifyRegistration(parsed, challenge, true)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cred.ID, id) || !bytes.Equal(cred.PublicKey, cose) || cred.Alg != AlgES256 || !cred.BackupEligible || cred.Format != "none" {
		t.Fatalf("%+v", cred)
	}

	challenge = bytes.Repeat([]byte{9}, 32)
	auth = AuthenticatorData(rp.ID, flags, 1, nil)
	cd := ClientDataJSON("webauthn.get", challenge, rp.Origin, false, "")
	sig, err := SignES256(key, auth, cd)
	if err != nil {
		t.Fatal(err)
	}
	as := map[string]any{"id": Encode(id), "rawId": Encode(id), "type": "public-key", "response": map[string]any{
		"clientDataJSON": Encode(cd), "authenticatorData": Encode(auth), "signature": Encode(sig)}}
	b, _ = json.Marshal(as)
	pa, err := ParseAssertion(b)
	if err != nil {
		t.Fatal(err)
	}
	got, err := rp.VerifyAssertion(pa, challenge, cred.PublicKey, true)
	if err != nil || got.SignCount != 1 || !got.UserVerified {
		t.Fatalf("%+v %v", got, err)
	}
}
