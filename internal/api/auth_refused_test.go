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
)

// TestAuthRefusedHasItsCode: a machine that refuses the account's certificate answers 503 with a code of
// its own (not machine.unreachable, and no 502 that a proxy in front would take for its own), and the
// browser terminal says what to check, in the person's language.
func TestAuthRefusedHasItsCode(t *testing.T) {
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
