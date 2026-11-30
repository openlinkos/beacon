package mcpserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/status"
	"github.com/openlinkos/beacon/internal/testutil"
)

func TestMCPToolMetadataAndPrompts(t *testing.T) {
	e := testutil.New(t)
	cfg := configdb.Open(configdb.Deps{Store: e.Store, Bot: e.Bot, Lang: i18n.EN})
	if _, err := cfg.Put(context.Background(), configdb.Actor{Name: "test", Via: "cli"},
		"locations", "edge-1", json.RawMessage(`{"name":"Frankfurt","region":"overseas"}`), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Put(context.Background(), configdb.Actor{Name: "test", Via: "cli"},
		"status_pages", "public", json.RawMessage(`{"title":"Example Status","components":[{"name":"hub","title":"Hub","services":["hub-example-com"]}]}`), ""); err != nil {
		t.Fatal(err)
	}
	pages := status.New(status.Deps{Config: cfg, Bridge: e.Bridge, Store: e.Store})
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, &api.Auth{Store: e.Store}, slog.Default(), WithConfig(cfg), WithStatus(pages)))
	defer srv.Close()

	// An owner and a delegated agent.
	setupCode, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Bridge.Join(context.Background(), setupCode, "alice", "Alice", "correct horse battery staple"); err != nil {
		t.Fatal(err)
	}
	cli := bridge.Actor{Name: "cli:root", Via: "cli"}
	agent, err := e.Bridge.CreateAgent(context.Background(), cli, bridge.AgentInput{
		Name: "triage-bot", Owner: "alice", Preset: "oncall", TTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}

	admin := connect(t, srv.URL, e.Token(t, "admin", "status:read", "accounts:write", "machines:ssh"))
	ctx := context.Background()

	// 1. Every tool exposes canonical domain/access/rest metadata.
	tools, err := admin.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	for _, tool := range tools.Tools {
		if tool.Meta == nil || tool.Meta["domain"] == "" || tool.Meta["rest"] == "" || tool.Meta["access"] == "" {
			t.Errorf("tool %q missing structured domain metadata: %+v", tool.Name, tool.Meta)
		}
	}

	// 2. get_ssh_status; no capability discovery tool, no resources: whoami and the tools' metadata say it.
	res, text := call(t, admin, "get_ssh_status", nil)
	if res.IsError || !strings.Contains(text, `"enabled":false`) {
		t.Fatalf("get_ssh_status: %v %s", res.IsError, text)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "describe_capabilities" || tool.Name == "list_agents" || tool.Name == "get_agent" {
			t.Errorf("administration over MCP: %s", tool.Name)
		}
	}
	if resources, err := admin.ListResources(ctx, nil); err == nil && len(resources.Resources) != 0 {
		t.Errorf("resources: %+v", resources.Resources)
	}

	// 3. The prompts that earn their place.
	prompts, err := admin.ListPrompts(ctx, nil)
	if err != nil || len(prompts.Prompts) != 2 {
		t.Fatalf("ListPrompts: %v %+v", err, prompts)
	}
	for _, tc := range []struct {
		name string
		args map[string]string
		want string
	}{
		{"triage_alert", map[string]string{"alert_id": testutil.GroupID()}, "get_alert"},
		{"verify_recovery", map[string]string{"alert_id": testutil.GroupID(), "expected_episode": "ep-1"}, "probe_now"},
	} {
		got, err := admin.GetPrompt(ctx, &mcp.GetPromptParams{Name: tc.name, Arguments: tc.args})
		if err != nil || len(got.Messages) == 0 {
			t.Fatalf("GetPrompt(%s): err=%v", tc.name, err)
		}
		txt, _ := got.Messages[0].Content.(*mcp.TextContent)
		if txt == nil || !strings.Contains(txt.Text, tc.want) {
			t.Errorf("GetPrompt(%s): missing %q in %+v", tc.name, tc.want, txt)
		}
	}
	if _, err := admin.GetPrompt(ctx, &mcp.GetPromptParams{Name: "triage_alert"}); err == nil {
		t.Error("triage_alert without alert_id should fail")
	}

	// Ensure store.Principal fields still match expectations when created via agent.
	if p, ok := e.Store.Authenticate(agent.Secret); !ok || p.Agent != "triage-bot" || p.Preset != "oncall" {
		t.Errorf("unexpected agent principal: %+v", p)
	}
}
