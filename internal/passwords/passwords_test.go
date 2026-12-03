package passwords

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWords(t *testing.T) {
	if len(Words()) != 7776 {
		t.Fatalf("the EFF list has %d words", len(Words()))
	}
}

func TestStrength(t *testing.T) {
	for _, c := range []struct {
		pw   string
		max  int
		min  int
		hint string
	}{
		{"password", 0, 0, ""}, {"123456", 0, 0, ""}, {"Summer2024", 2, 0, ""}, {"aaaaaaaa", 1, 0, ""},
		{"alice2024", 1, 0, "alice"}, {"abcdefgh", 1, 0, ""},
		{"x7#Kq9!vR2$mPz", 4, 4, ""}, {"correct-horse-battery-staple", 4, 3, ""},
	} {
		got := Strength(c.pw, c.hint)
		if got > c.max || got < c.min {
			t.Errorf("%q: %d, want %d..%d", c.pw, got, c.min, c.max)
		}
	}
}

func TestRules(t *testing.T) {
	if !(Rules{}).IsDefault() || !Default.IsDefault() || (Rules{MinLength: 12}).IsDefault() || (Rules{RefuseBreached: true}).IsDefault() {
		t.Fatal("the default rules")
	}
	if n := (Rules{MinLength: 4, MinKinds: 9, MinStrength: -1}).Normal(); n != (Rules{MinLength: 10, MinKinds: 4}) {
		t.Errorf("normal: %+v", n)
	}
	if (Rules{MinLength: 12}).Fingerprint() == (Rules{MinLength: 14}).Fingerprint() || (Rules{}).Fingerprint() != Default.Fingerprint() {
		t.Error("fingerprints")
	}
	for _, c := range []struct {
		pw    string
		kinds int
	}{{"abcdef", 1}, {"abcDEF", 2}, {"abc DEF 12", 4}, {"ÄÖü123", 3}, {"שלום", 1}} {
		if got := Kinds(c.pw); got != c.kinds {
			t.Errorf("Kinds(%q) = %d, want %d", c.pw, got, c.kinds)
		}
	}
	rule := func(err error) string {
		var re *RuleError
		if !errors.As(err, &re) {
			return fmt.Sprint(err)
		}
		return fmt.Sprintf("%s %d/%d", re.Rule, re.Got, re.Want)
	}
	r := Rules{MinLength: 14, MinKinds: 3, MinStrength: 3}
	for _, c := range []struct{ pw, hint, want string }{
		{"short-Pass1", "", "length 11/14"},
		{"a very long passphrase", "", "kinds 2/3"},
		{"Password12345!", "", "strength 0/3"},
		{"Alice-Alice-2024", "alice", "strength 2/3"},
		{"Tumble-Orbit-Velvet-41", "", "<nil>"},
	} {
		if got := rule(r.Check(c.pw, c.hint)); got != c.want {
			t.Errorf("%q: %s, want %s", c.pw, got, c.want)
		}
	}
	if err := Default.Check("ten chars!"); err != nil {
		t.Errorf("the default rules ask nothing more: %v", err)
	}
	for _, rr := range []string{RuleLength, RuleKinds, RuleStrength, RuleBreached} {
		if msg := (&RuleError{Rule: rr, Want: 3, Got: 1}).Error(); !strings.Contains(msg, "password") {
			t.Errorf("%s: %q", rr, msg)
		}
	}
}

// TestBreaches: only five hex digits of the SHA-1 leave, with padding asked for; a password in the
// answer is counted, padding (count 0) is not, answers are kept as asked, and a failure is said.
func TestBreaches(t *testing.T) {
	sum := sha1.Sum([]byte("hunter2-but-longer"))
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	var mu sync.Mutex
	var asked []string
	var padding []string
	down := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		padding = append(padding, r.Header.Get("Add-Padding"))
		off := down
		mu.Unlock()
		if off {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		_, _ = fmt.Fprintf(w, "0018A45C4D1DEF81644B54AB7F969B88D65:1\r\n%s:42\r\n%s:0\r\n", h[5:], strings.Repeat("F", 35))
	}))
	defer srv.Close()
	b := &Breaches{Base: srv.URL, Client: srv.Client(), Keep: time.Hour}
	ctx := context.Background()
	if n, err := b.Count(ctx, "hunter2-but-longer"); err != nil || n != 42 {
		t.Fatalf("a breached password: %d %v", n, err)
	}
	if n, err := b.Count(ctx, "hunter2-but-longer"); err != nil || n != 42 {
		t.Fatalf("kept: %d %v", n, err)
	}
	mu.Lock()
	if len(asked) != 1 || asked[0] != "/range/"+h[:5] || padding[0] != "true" {
		t.Errorf("asked %v with padding %v", asked, padding)
	}
	mu.Unlock()
	// another password under another prefix
	fresh := &Breaches{Base: srv.URL, Client: srv.Client()}
	if n, err := fresh.Count(ctx, "not in the answer at all"); err != nil || n != 0 {
		t.Errorf("a password not breached: %d %v", n, err)
	}
	mu.Lock()
	down = true
	for _, a := range asked {
		if len(strings.TrimPrefix(a, "/range/")) != 5 {
			t.Errorf("more than five hex digits left: %s", a)
		}
	}
	mu.Unlock()
	if _, err := fresh.Count(ctx, "hunter2-but-longer"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("the API down: %v", err)
	}
}
