package totp

import (
	"strings"
	"testing"
	"time"
)

// RFC 6238 appendix B: the test vectors, with the seeds for each algorithm.
func TestRFC6238(t *testing.T) {
	seeds := map[string][]byte{
		"SHA1":   []byte("12345678901234567890"),
		"SHA256": []byte("12345678901234567890123456789012"),
		"SHA512": []byte("1234567890123456789012345678901234567890123456789012345678901234"),
	}
	vectors := []struct {
		unix int64
		alg  string
		code string
	}{
		{59, "SHA1", "94287082"}, {59, "SHA256", "46119246"}, {59, "SHA512", "90693936"},
		{1111111109, "SHA1", "07081804"}, {1111111109, "SHA256", "68084774"}, {1111111109, "SHA512", "25091201"},
		{1111111111, "SHA1", "14050471"}, {1234567890, "SHA1", "89005924"}, {2000000000, "SHA1", "69279037"},
		{20000000000, "SHA1", "65353130"}, {20000000000, "SHA256", "77737706"}, {20000000000, "SHA512", "47863826"},
	}
	for _, v := range vectors {
		k := Key{Secret: seeds[v.alg], Algorithm: v.alg, Digits: 8, Period: 30 * time.Second}
		if got := k.Code(time.Unix(v.unix, 0)); got != v.code {
			t.Errorf("%s at %d: %s, want %s", v.alg, v.unix, got, v.code)
		}
	}
}

func TestVerify(t *testing.T) {
	secret, err := NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	k := New(secret, "Beacon", "alice")
	now := time.Unix(1_800_000_000, 0)
	code := k.Code(now)
	if step, ok := k.Verify(code, now, 1); !ok || step != k.Step(now) {
		t.Fatalf("the current code: %v %d", ok, step)
	}
	if _, ok := k.Verify(code[:3]+" "+code[3:], now, 1); !ok {
		t.Error("a code with a space in it")
	}
	if _, ok := k.Verify(k.Code(now.Add(-30*time.Second)), now, 1); !ok {
		t.Error("the step before is within the skew")
	}
	if _, ok := k.Verify(k.Code(now.Add(-90*time.Second)), now, 1); ok {
		t.Error("three steps back is not")
	}
	if _, ok := k.Verify("12345", now, 1); ok {
		t.Error("a short code")
	}
	if r := k.Remaining(now.Add(10 * time.Second)); r != 20*time.Second {
		t.Errorf("remaining %v", r)
	}
}

func TestURI(t *testing.T) {
	secret := []byte("12345678901234567890")
	k := New(secret, "Beacon (status.example.com)", "alice")
	u := k.URI()
	if !strings.HasPrefix(u, "otpauth://totp/Beacon%20%28status.example.com%29:alice?") || !strings.Contains(u, "secret="+Encode(secret)) {
		t.Fatalf("uri %s", u)
	}
	back, err := Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	if string(back.Secret) != string(secret) || back.Account != "alice" || back.Issuer != "Beacon (status.example.com)" || back.Digits != 6 || back.Period != 30*time.Second {
		t.Fatalf("parsed %+v", back)
	}
	bare, err := Parse(strings.ToLower(Encode(secret)[:8]) + " " + Encode(secret)[8:])
	if err != nil || string(bare.Secret) != string(secret) {
		t.Fatalf("bare secret: %v", err)
	}
	for _, bad := range []string{"otpauth://hotp/x?secret=GEZDGNBVGY3TQOJQ", "otpauth://totp/x?secret=GEZDGNBVGY3TQOJQ&digits=4", "not base32!", "otpauth://totp/x?secret=AB"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}
