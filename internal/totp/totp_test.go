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
}

// TestTenDigits: a code of ten digits is the whole 31-bit value, padded, whose last eight are the
// eight-digit code: 10^10 does not fit in 32 bits.
func TestTenDigits(t *testing.T) {
	k := Key{Secret: []byte("12345678901234567890"), Algorithm: "SHA1", Period: 30 * time.Second}
	for _, unix := range []int64{59, 1111111109, 1234567890, 2000000000} {
		k.Digits = 10
		ten := k.Code(time.Unix(unix, 0))
		k.Digits = 8
		if eight := k.Code(time.Unix(unix, 0)); len(ten) != 10 || !strings.HasSuffix(ten, eight) {
			t.Errorf("at %d: %s, eight digits %s", unix, ten, eight)
		}
	}
}
