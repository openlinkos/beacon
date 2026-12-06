package monitor

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/probe"
)

// reasons are every reason a check can fail for: the probes', and those Beacon's judgement and the
// gateway add (a job that missed its interval or reported down, an upside-down monitor's pass).
var reasons = append([]string{"no_push", "failed", "push_down", "upside_down"}, probe.Reasons...)

// TestReasonWords: every reason is said in words in each language, as the console says it; one it does
// not know is said as it is.
func TestReasonWords(t *testing.T) {
	for _, r := range reasons {
		en, zh := ReasonWords(i18n.EN, r), ReasonWords(i18n.ZH, r)
		if en == r || zh == r || zh == en {
			t.Errorf("%s: %q, %q", r, en, zh)
		}
	}
	if got := ReasonWords(i18n.EN, "grpc_unavailable"); got != "gRPC status UNAVAILABLE" {
		t.Errorf("a gRPC status: %q", got)
	}
	if got := ReasonWords(i18n.ZH, "body"); got != i18n.T(i18n.ZH, "Keyword not found") {
		t.Errorf("in Chinese: %q", got)
	}
	if got := ReasonWords(i18n.EN, "something_new"); got != "something_new" {
		t.Errorf("an unknown reason: %q", got)
	}
}

// TestConsoleReasonWords: the console says every reason (but a gRPC status, which it says from its
// name) with the words Beacon's messages use.
func TestConsoleReasonWords(t *testing.T) {
	src, err := os.ReadFile("../../frontend/src/areas/monitoring/shared.tsx")
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)const reasonWords: Record<string, string> = \{(.*?)\n\}`).FindSubmatch(src)
	if block == nil {
		t.Fatal("no reasonWords in the console")
	}
	console := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s*([a-z_0-9]+): msg\('([^']*)'\),$`).FindAllSubmatch(block[1], -1) {
		console[string(m[1])] = string(m[2])
	}
	for _, r := range reasons {
		if strings.HasPrefix(r, "grpc_") {
			continue
		}
		if got, want := console[r], ReasonWords(i18n.EN, r); got != want {
			t.Errorf("%s: the console says %q, Beacon %q", r, got, want)
		}
	}
}
