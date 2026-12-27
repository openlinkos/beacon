package mcpserver

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/testutil"
)

// get_overview answers what GET /api/v1/overview does, to each caller as that route would.
func TestOverviewTool(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	rest := &api.Server{Bridge: e.Bridge, SSH: gate, Auth: &api.Auth{Store: e.Store}, Log: slog.Default()}
	mux := http.NewServeMux()
	rest.Register(mux)
	mux.Handle("/mcp", Handler(e.Bridge, SSH{Gate: gate}, rest.Auth, slog.Default(), WithOverview(rest.Overview)))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	parts := func(body []byte) string {
		var m, f map[string]json.RawMessage
		if err := json.NewDecoder(bytes.NewReader(body)).Decode(&m); err != nil { // a tool's text comes twice
			t.Fatalf("%v: %s", err, body)
		}
		if err := json.Unmarshal(m["figures"], &f); err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, k := range []string{"changes", "attention", "machines", "people", "online"} {
			if _, ok := m[k]; ok {
				out += k + " "
			}
		}
		for _, k := range []string{"sessions", "commands", "sign_in_failures"} {
			if _, ok := f[k]; ok {
				out += k + " "
			}
		}
		return out + string(m["bucket_seconds"])
	}
	for _, c := range []struct {
		token string
		want  string
	}{
		{e.Token(t, "reader", "status:read"), "changes attention machines people online sessions "},
		{e.Token(t, "admin", "accounts:write"), "attention sign_in_failures "},
		{e.Token(t, "commands", "sessions:read"), "attention people commands "},
	} {
		s := connect(t, srv.URL+"/mcp", c.token)
		for days, width := range map[int]string{0: "1800", 1: "1800", 7: "10800", 30: "43200"} {
			in, query := map[string]any{"days": days}, "?days="+map[int]string{1: "1", 7: "7", 30: "30"}[days]
			if days == 0 {
				in, query = map[string]any{}, ""
			}
			res, text := call(t, s, "get_overview", in)
			if res.IsError || parts([]byte(text)) != c.want+width {
				t.Errorf("get_overview over %d days: %s", days, text)
			}
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/api/v1/overview"+query, nil)
			req.Header.Set("Authorization", "Bearer "+c.token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			var body json.RawMessage
			err = json.NewDecoder(resp.Body).Decode(&body)
			_ = resp.Body.Close()
			if err != nil || parts(body) != c.want+width {
				t.Errorf("the route over %d days: %s %v", days, body, err)
			}
		}
		if res, text := call(t, s, "get_overview", map[string]any{"days": 2}); !res.IsError || !strings.Contains(text, "days is 1, 7 or 30") {
			t.Errorf("two days: %s", text)
		}
	}
}
