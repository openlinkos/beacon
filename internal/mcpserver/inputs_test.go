package mcpserver

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// ownerConsole is the console's session of an owner, for a request without a token.
type ownerConsole struct{ s *store.Store }

func (c ownerConsole) APISession(*http.Request) (api.ConsoleSession, bool) {
	p, ok := c.s.AccountPrincipal("olivia")
	return api.ConsoleSession{Principal: p, CSRF: "csrf"}, ok
}
func (ownerConsole) Language(*http.Request) i18n.Lang           { return i18n.EN }
func (ownerConsole) SetLanguage(http.ResponseWriter, i18n.Lang) {}

// request_input asks as POST /api/v1/inputs does and reads the outcome as GET /api/v1/inputs/{id} does, for
// the caller's own requests, and gives no tool to fill one in.
func TestRequestInputTool(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	code, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.Join(code, "olivia", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	blk, _ := aes.NewCipher(make([]byte, 32))
	aead, _ := cipher.NewGCM(blk)
	e.Store.SetInputKey(aead)
	rest := &api.Server{Bridge: e.Bridge, Auth: &api.Auth{Store: e.Store}, Log: slog.Default(), Console: ownerConsole{e.Store}}
	mux := http.NewServeMux()
	rest.Register(mux)
	mux.Handle("/mcp", Handler(e.Bridge, SSH{}, rest.Auth, slog.Default(), WithInputs(rest)))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := connect(t, srv.URL+"/mcp", e.Token(t, "duty", "status:read", "alerts:write"))
	other := connect(t, srv.URL+"/mcp", e.Token(t, "other", "status:read", "alerts:write"))

	ask := map[string]any{"method": "POST", "path": "/api/v1/alerts/" + testutil.GroupID() + "/notes", "body": map[string]any{"text": map[string]any{"$input": "words"}},
		"inputs": []any{map[string]any{"name": "words", "label": "What you saw", "secret": false}}, "reason": "The note is yours to write", "to": "olivia"}
	for what, change := range map[string]func(map[string]any){
		"auth.scope: ":                func(m map[string]any) { m["path"] = "/api/v1/groups" },
		"bad_input: reason":           func(m map[string]any) { delete(m, "reason") },
		"bad_input: path":             func(m map[string]any) { m["path"] = "https://example.com/" },
		"bad_input: an input request": func(m map[string]any) { m["path"] = "/api/v1/inputs" },
		"input.not_secret_field: ": func(m map[string]any) {
			m["inputs"] = []any{map[string]any{"name": "words", "label": "What you saw"}}
		},
		"input.ambiguous_key: ": func(m map[string]any) {
			m["body"] = json.RawMessage(`{"text": {"$input": "words"}, "text": "mine"}`)
		},
	} {
		in := map[string]any{}
		for k, v := range ask {
			in[k] = v
		}
		change(in)
		if res, text := call(t, s, "request_input", in); !res.IsError || !strings.HasPrefix(text, "null "+what) {
			t.Errorf("want %q: %s", what, text)
		}
	}
	read := func(text string) (v api.InputView) {
		t.Helper()
		if err := json.NewDecoder(strings.NewReader(text)).Decode(&v); err != nil {
			t.Fatalf("%v: %s", err, text)
		}
		return v
	}
	res, text := call(t, s, "request_input", ask)
	v := read(text)
	if res.IsError || v.State != "open" || v.Asker != "duty" || !strings.HasSuffix(v.URL, "/workspace/inputs/"+v.ID) {
		t.Fatalf("asking: %s", text)
	}
	if res, text := call(t, other, "request_input", map[string]any{"id": v.ID}); !res.IsError || !strings.HasPrefix(text, "null input.not_found: ") {
		t.Errorf("another token reads it: %s", text)
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/api/v1/inputs/"+v.ID+"/fill", strings.NewReader(`{"values": {"words": "Smoke-And-Mirrors"}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", "csrf")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("filling in: %d", resp.StatusCode)
	}
	res, text = call(t, s, "request_input", map[string]any{"id": v.ID})
	if v = read(text); res.IsError || v.State != "done" || v.Status != 201 || strings.Contains(text, "Smoke-And-Mirrors") || v.Error != "" {
		t.Errorf("the outcome: %s", text)
	}
}
