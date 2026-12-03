package webauthn

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/testutil/softkey"
)

var rp = RelyingParty{ID: "beacon.example.com", Origin: "https://beacon.example.com", Name: "Beacon"}

func ceremony(challenge []byte) softkey.Ceremony {
	return softkey.Ceremony{RPID: rp.ID, Origin: rp.Origin, Challenge: challenge}
}

func challengeOf(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func register(t *testing.T, k *softkey.Key, c softkey.Ceremony) Registration {
	t.Helper()
	reg, err := ParseRegistration(k.Register(c, []byte("user-handle-0123456789")))
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func assertion(t *testing.T, k *softkey.Key, c softkey.Ceremony) Assertion {
	t.Helper()
	as, err := ParseAssertion(k.Assert(c))
	if err != nil {
		t.Fatal(err)
	}
	return as
}

func TestRelyingPartyFromPublicURL(t *testing.T) {
	good := map[string]RelyingParty{
		"https://beacon.example.com":           {ID: "beacon.example.com", Origin: "https://beacon.example.com"},
		"https://Beacon.Example.com:443/":      {ID: "beacon.example.com", Origin: "https://beacon.example.com"},
		"https://beacon.example.com:8443/base": {ID: "beacon.example.com", Origin: "https://beacon.example.com:8443"},
		"http://localhost:17001":               {ID: "localhost", Origin: "http://localhost:17001"},
	}
	for in, want := range good {
		got, err := NewRelyingParty(in)
		if err != nil || got.ID != want.ID || got.Origin != want.Origin {
			t.Errorf("%s: %+v %v", in, got, err)
		}
	}
	for _, in := range []string{"", "beacon.example.com", "http://beacon.example.com", "https://192.0.2.10", "https://[2001:db8::1]", "ftp://beacon.example.com", "https://user@beacon.example.com"} {
		if got, err := NewRelyingParty(in); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%q: %+v %v", in, got, err)
		}
	}
}

func TestRegisterAndAssertEachAlgorithm(t *testing.T) {
	for _, alg := range []int64{softkey.ES256, softkey.EdDSA, softkey.RS256} {
		k := softkey.New(alg)
		yes := true
		c := ceremony(challengeOf(1))
		c.UV, c.Discoverable, c.Transports = true, &yes, []string{"internal", "hybrid", "carrier-pigeon"}
		cred, err := rp.VerifyRegistration(register(t, k, c), challengeOf(1), true)
		if err != nil {
			t.Fatalf("alg %d: registering: %v", alg, err)
		}
		if !bytes.Equal(cred.ID, k.ID) || cred.Alg != alg || cred.Discoverable == nil || !*cred.Discoverable || !cred.UserVerified ||
			len(cred.Transports) != 2 || cred.Format != "none" || len(cred.AAGUID) != 16 {
			t.Errorf("alg %d: the credential: %+v", alg, cred)
		}
		a := ceremony(challengeOf(2))
		a.UV = true
		got, err := rp.VerifyAssertion(assertion(t, k, a), challengeOf(2), cred.PublicKey, true)
		if err != nil || got.SignCount != 1 || !got.UserVerified {
			t.Errorf("alg %d: asserting: %+v %v", alg, got, err)
		}
	}
}

func TestPackedSelfAttestation(t *testing.T) {
	k := softkey.New(softkey.ES256)
	c := ceremony(challengeOf(1))
	c.Packed = true
	cred, err := rp.VerifyRegistration(register(t, k, c), challengeOf(1), false)
	if err != nil || cred.Format != "packed" || cred.Discoverable != nil {
		t.Fatalf("packed self-attestation: %+v %v", cred, err)
	}
	c.BadSignature = true
	if _, err := rp.VerifyRegistration(register(t, k, c), challengeOf(1), false); !errors.Is(err, ErrAttestation) {
		t.Errorf("a packed self-attestation that does not verify: %v", err)
	}
}

func TestRegistrationRefusals(t *testing.T) {
	k := softkey.New(softkey.ES256)
	cases := map[string]struct {
		change    func(*softkey.Ceremony)
		requireUV bool
		want      error
	}{
		"another origin":           {func(c *softkey.Ceremony) { c.Origin = "https://beacon.example.com.evil.example" }, false, ErrOrigin},
		"another port":             {func(c *softkey.Ceremony) { c.Origin = "https://beacon.example.com:8443" }, false, ErrOrigin},
		"a frame of another site":  {func(c *softkey.Ceremony) { c.CrossOrigin = true }, false, ErrOrigin},
		"another relying party ID": {func(c *softkey.Ceremony) { c.RPID = "example.com" }, false, ErrRPID},
		"another challenge":        {func(c *softkey.Ceremony) { c.Challenge = challengeOf(9) }, false, ErrChallenge},
		"an assertion's type":      {func(c *softkey.Ceremony) { c.Type = "webauthn.get" }, false, ErrType},
		"nobody present":           {func(c *softkey.Ceremony) { c.Absent = true }, false, ErrUserPresence},
		"not verified, required":   {func(*softkey.Ceremony) {}, true, ErrUserVerification},
	}
	for name, tc := range cases {
		c := ceremony(challengeOf(1))
		tc.change(&c)
		if _, err := rp.VerifyRegistration(register(t, k, c), challengeOf(1), tc.requireUV); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	// a security key need not verify the person
	if _, err := rp.VerifyRegistration(register(t, k, ceremony(challengeOf(1))), challengeOf(1), false); err != nil {
		t.Errorf("without user verification, not required: %v", err)
	}
	// no challenge to compare with is never a match
	if _, err := rp.VerifyRegistration(register(t, k, ceremony(challengeOf(1))), nil, false); !errors.Is(err, ErrChallenge) {
		t.Errorf("no challenge: %v", err)
	}
}

func TestRegistrationMalformed(t *testing.T) {
	k := softkey.New(softkey.ES256)
	good := k.Register(ceremony(challengeOf(1)), []byte("u"))
	edit := func(change func(map[string]any)) []byte {
		var d map[string]any
		_ = json.Unmarshal(good, &d)
		change(d)
		b, _ := json.Marshal(d)
		return b
	}
	for name, raw := range map[string][]byte{
		"not JSON":           []byte("{"),
		"another type":       edit(func(d map[string]any) { d["type"] = "password" }),
		"id and rawId apart": edit(func(d map[string]any) { d["id"] = "AAAA" }),
		"rawId not base64":   edit(func(d map[string]any) { d["rawId"] = "!!" }),
		"no attestation":     edit(func(d map[string]any) { delete(d["response"].(map[string]any), "attestationObject") }),
	} {
		if _, err := ParseRegistration(raw); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// an attestation object that is not one, and a credential ID that differs from rawId
	reg := register(t, k, ceremony(challengeOf(1)))
	reg.Response.AttestationObject = []byte{0xa0}
	if _, err := rp.VerifyRegistration(reg, challengeOf(1), false); !errors.Is(err, ErrMalformed) {
		t.Errorf("an empty attestation object: %v", err)
	}
	reg = register(t, k, ceremony(challengeOf(1)))
	reg.RawID = []byte("another credential")
	if _, err := rp.VerifyRegistration(reg, challengeOf(1), false); !errors.Is(err, ErrMalformed) {
		t.Errorf("rawId differs from the attested ID: %v", err)
	}
	// the attestation object cut short at every byte: refused, never a panic
	reg = register(t, k, ceremony(challengeOf(1)))
	full := reg.Response.AttestationObject
	for n := range len(full) {
		reg.Response.AttestationObject = full[:n]
		if _, err := rp.VerifyRegistration(reg, challengeOf(1), false); err == nil {
			t.Fatalf("cut at %d: accepted", n)
		}
	}
}

func TestAssertionRefusals(t *testing.T) {
	k := softkey.New(softkey.EdDSA)
	cred, err := rp.VerifyRegistration(register(t, k, ceremony(challengeOf(1))), challengeOf(1), false)
	if err != nil {
		t.Fatal(err)
	}
	other := softkey.New(softkey.EdDSA)
	cases := map[string]struct {
		change    func(*softkey.Ceremony)
		requireUV bool
		want      error
	}{
		"another origin":           {func(c *softkey.Ceremony) { c.Origin = "https://evil.example.com" }, false, ErrOrigin},
		"another relying party ID": {func(c *softkey.Ceremony) { c.RPID = "evil.example.com" }, false, ErrRPID},
		"another challenge":        {func(c *softkey.Ceremony) { c.Challenge = challengeOf(7) }, false, ErrChallenge},
		"a registration's type":    {func(c *softkey.Ceremony) { c.Type = "webauthn.create" }, false, ErrType},
		"nobody present":           {func(c *softkey.Ceremony) { c.Absent = true }, false, ErrUserPresence},
		"not verified, required":   {func(*softkey.Ceremony) {}, true, ErrUserVerification},
		"a spoilt signature":       {func(c *softkey.Ceremony) { c.BadSignature = true }, false, ErrSignature},
	}
	for name, tc := range cases {
		c := ceremony(challengeOf(2))
		tc.change(&c)
		if _, err := rp.VerifyAssertion(assertion(t, k, c), challengeOf(2), cred.PublicKey, tc.requireUV); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	// signed by another key than the one stored
	if _, err := rp.VerifyAssertion(assertion(t, other, ceremony(challengeOf(2))), challengeOf(2), cred.PublicKey, false); !errors.Is(err, ErrSignature) {
		t.Errorf("another key: %v", err)
	}
	// the counter is reported, not judged here
	zero := uint32(0)
	c := ceremony(challengeOf(2))
	c.Count = &zero
	if got, err := rp.VerifyAssertion(assertion(t, k, c), challengeOf(2), cred.PublicKey, false); err != nil || got.SignCount != 0 {
		t.Errorf("a zero counter: %+v %v", got, err)
	}
	// authenticator data cut short at every byte
	as := assertion(t, k, ceremony(challengeOf(2)))
	full := as.Response.AuthenticatorData
	for n := range len(full) {
		as.Response.AuthenticatorData = full[:n]
		if _, err := rp.VerifyAssertion(as, challengeOf(2), cred.PublicKey, false); err == nil {
			t.Fatalf("cut at %d: accepted", n)
		}
	}
}

func TestOptions(t *testing.T) {
	c := rp.Creation(challengeOf(1), []byte("handle"), "alice", "Alice", nil, true, 5*time.Minute)
	b, _ := json.Marshal(c)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	sel := out["authenticatorSelection"].(map[string]any)
	if out["challenge"] != Encode(challengeOf(1)) || out["timeout"] != float64(300000) || out["attestation"] != "none" ||
		sel["residentKey"] != "required" || sel["userVerification"] != "required" || len(out["pubKeyCredParams"].([]any)) != 3 ||
		out["excludeCredentials"] == nil || out["rp"].(map[string]any)["id"] != "beacon.example.com" {
		t.Errorf("creation options: %s", b)
	}
	r := rp.Request(challengeOf(2), nil, "required", time.Minute)
	b, _ = json.Marshal(r)
	_ = json.Unmarshal(b, &out)
	if out["rpId"] != "beacon.example.com" || out["userVerification"] != "required" || out["allowCredentials"] == nil {
		t.Errorf("request options: %s", b)
	}
	if got, err := ClientChallenge([]byte(`{"type":"webauthn.get","challenge":"` + Encode(challengeOf(3)) + `"}`)); err != nil || !bytes.Equal(got, challengeOf(3)) {
		t.Errorf("the client data's challenge: %x %v", got, err)
	}
	if _, err := ClientChallenge([]byte(`{"challenge":"short"}`)); !errors.Is(err, ErrMalformed) {
		t.Errorf("a short challenge: %v", err)
	}
}
