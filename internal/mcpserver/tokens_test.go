package mcpserver

import (
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/testutil"
)

func TestWhoami(t *testing.T) {
	e := testutil.New(t)
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, &api.Auth{Store: e.Store}, slog.Default()))
	defer srv.Close()

	cs := connect(t, srv.URL, e.Token(t, "codex", "status:read"))
	if res, text := call(t, cs, "whoami", nil); res.IsError || !strings.Contains(text, `"name":"codex"`) || !strings.Contains(text, `"via":"mcp"`) ||
		!strings.Contains(text, `"renewable":true`) || strings.Contains(text, `"hash"`) {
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
