package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// TestAuthRefusedHasItsCode: a machine that refuses the account's certificate answers 503 with a code of
// its own (not machine.unreachable, and no 502 that a proxy in front would take for its own), and the
// browser terminal says what to check, in the person's language.
func TestAuthRefusedHasItsCode(t *testing.T) {
	t.Parallel()
	refused := fmt.Errorf("%w: web-1 did not accept it for deploy", sshgate.ErrAuthRefused)
	w := httptest.NewRecorder()
	(&Server{}).gateError(w, refused)
	var body struct{ Code, Error string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusServiceUnavailable || body.Code != "machine.auth_refused" || !strings.Contains(body.Error, "for deploy") {
		t.Fatalf("%d %+v", w.Code, body)
	}
	_, english := terminalFailure(i18n.EN, refused)
	if code, message := terminalFailure(i18n.EN, refused); code != "machine.auth_refused" || !strings.Contains(message, "refused Beacon's certificate for this account") {
		t.Errorf("the terminal says %s: %s", code, message)
	}
	if code, message := terminalFailure(i18n.ZH, refused); code != "machine.auth_refused" || message != i18n.T(i18n.ZH, english) || message == english {
		t.Errorf("the terminal says %s: %s", code, message)
	}
	if code, _ := terminalFailure(i18n.EN, fmt.Errorf("%w: web-1: connection refused", sshgate.ErrUnreachable)); code != "machine.unreachable" {
		t.Errorf("an unreachable machine: %s", code)
	}
}

// TestTerminatedSaysWho: a browser terminal whose session a person ended says who ended it and why, as
// the session's record has them, in the person's language; without a name on record, that a person did.
func TestTerminatedSaysWho(t *testing.T) {
	t.Parallel()
	rec := store.SessionRecord{StoppedBy: "alice", StopReason: "maintenance window"}
	if got := terminatedMessage(i18n.EN, rec); got != "alice ended this session: maintenance window" {
		t.Errorf("English: %q", got)
	}
	if got := terminatedMessage(i18n.ZH, rec); got == terminatedMessage(i18n.EN, rec) || !strings.Contains(got, "alice") || !strings.Contains(got, "maintenance window") {
		t.Errorf("Chinese: %q", got)
	}
	if got := terminatedMessage(i18n.EN, store.SessionRecord{}); got != "Someone ended this session" {
		t.Errorf("no name on record: %q", got)
	}
}
