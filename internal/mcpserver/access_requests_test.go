package mcpserver

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestRequestAccessTool: an agent that is refused hears of request_access, asks with it as POST /api/v1/access-requests
// does, and reads the outcome with it. It gives nothing: there is no tool for that, and the API refuses the asker; an
// agent that administers gives it through call_api.
func TestRequestAccessTool(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	code, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.Join(code, "olivia", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	agent := func(name, preset string) string {
		t.Helper()
		made, err := e.Bridge.CreateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: name, Owner: "olivia", Preset: preset, Machines: store.AllAccess(), TTL: 24 * time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		return made.Secret
	}
	rest := &api.Server{Bridge: e.Bridge, Auth: &api.Auth{Store: e.Store}, Log: slog.Default()}
	mux := http.NewServeMux()
	rest.Register(mux)
	mux.Handle("/mcp", Handler(e.Bridge, SSH{}, rest.Auth, slog.Default(), WithInputs(rest), WithAPI(rest)))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s, admin := connect(t, srv.URL+"/mcp", agent("reader", "readonly")), connect(t, srv.URL+"/mcp", agent("steward", store.PresetOwner))

	res, text := call(t, s, "ack_alert", map[string]any{"id": testutil.GroupID(), "note": "Mine"})
	if !res.IsError || !strings.Contains(text, "the role oncall gives it; ask for it with request_access") {
		t.Errorf("a refusal: %s", text)
	}
	for says, in := range map[string]map[string]any{
		"null bad_input: ask for one thing at a time":   {"reason": "x"},
		"null bad_input: role is one of":                {"role": "root", "reason": "x"},
		"null access_request.role: your role, readonly": {"machines": []any{}, "item": "Grafana", "reason": "x"},
		"null access_request.held: ":                    {"role": "readonly", "reason": "x"},
		"null access_request.not_found: ":               {"id": "nothing"},
	} {
		if res, text := call(t, s, "request_access", in); !res.IsError || !strings.HasPrefix(text, says) && !strings.HasPrefix(text, "null vault.unavailable: ") {
			t.Errorf("%v: %s, not %q", in, text, says)
		}
	}

	res, text = call(t, s, "request_access", map[string]any{"role": "oncall", "reason": "To take the alert over"})
	var v api.AccessRequestView
	if err := json.NewDecoder(strings.NewReader(text)).Decode(&v); err != nil || res.IsError || v.State != "open" || !v.Own || v.MayGrant || !strings.HasSuffix(v.URL, "/workspace/access-requests/"+v.ID) {
		t.Fatalf("asking: %v %s", err, text)
	}
	grant := map[string]any{"method": "POST", "path": "/api/v1/access-requests/" + v.ID + "/grant"}
	if _, text := call(t, s, "call_api", grant); !strings.Contains(text, "access_request.own") {
		t.Errorf("the asker gives it: %s", text)
	}
	if _, text := call(t, admin, "call_api", grant); !strings.Contains(text, `"granted"`) {
		t.Fatalf("an agent that administers gives it: %s", text)
	}
	if _, text := call(t, s, "request_access", map[string]any{"id": v.ID}); !strings.Contains(text, `"state":"granted"`) || !strings.Contains(text, "olivia / steward") {
		t.Errorf("the outcome: %s", text)
	}
	if res, text := call(t, s, "ack_alert", map[string]any{"id": testutil.GroupID(), "note": "Mine"}); res.IsError && strings.Contains(text, "auth.scope") {
		t.Errorf("with the role: %s", text)
	}
}
