package mcpserver

import (
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

func TestWhoami(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	apiSrv := &api.Server{Bridge: e.Bridge, Auth: &api.Auth{Store: e.Store}, Log: slog.Default()}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, &api.Auth{Store: e.Store}, slog.Default(), WithMe(func(p store.Principal) api.Me { return apiSrv.MeOf(p, "") })))
	defer srv.Close()

	cs := connect(t, srv.URL, e.Token(t, "codex", "status:read"))
	if res, text := call(t, cs, "whoami", nil); res.IsError || !strings.Contains(text, `"name":"codex"`) || !strings.Contains(text, `"kind":"token"`) ||
		!strings.Contains(text, `"scopes":["status:read"]`) || strings.Contains(text, `"hash"`) || strings.Contains(text, `"csrf"`) {
		t.Fatalf("whoami: %s", text)
	}
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		switch tool.Name {
		case "renew_token", "revoke_token", "list_users", "invite_user", "create_agent", "list_audit", "get_settings", "describe_capabilities", "create_share_link":
			t.Errorf("administration over MCP: %s", tool.Name)
		}
	}
}
