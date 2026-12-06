package monitor

import (
	"testing"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/probe"
)

// TestReasonWords: every reason a probe gives, and those Beacon's judgement adds, is said in words in
// each language, as the console says it; one it does not know is said as it is.
func TestReasonWords(t *testing.T) {
	for _, r := range append([]string{"no_push", "failed"}, probe.Reasons...) {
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
