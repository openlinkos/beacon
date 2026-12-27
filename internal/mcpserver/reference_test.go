package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/overview"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

var update = flag.Bool("update", false, "write the tools the documentation shows (docs/.vitepress/reference/mcp.json) instead of comparing them")

// The page docs/reference/mcp.md is drawn from docs/.vitepress/reference/mcp.json: every tool and prompt as a client
// lists them. After a change to a tool, write it again:
//
//	go test ./internal/mcpserver -run TestToolReference -update
func TestToolReference(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	v, err := vault.Open(bytes.Repeat([]byte{0x42}, 32), vault.Deps{Store: e.Store, AnchorDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ms := &monitors.Service{Config: configdb.Open(configdb.Deps{Store: e.Store, Bot: e.Bot, Lang: i18n.EN}), Bridge: e.Bridge}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, &api.Auth{Store: e.Store}, slog.Default(), WithMonitors(ms), WithVault(v, true),
		WithOverview(func(context.Context, store.Principal, string, int) (overview.Overview, error) {
			return overview.Overview{}, nil
		}), WithAPI(&api.Server{Bridge: e.Bridge, Auth: &api.Auth{Store: e.Store}, Log: slog.Default()}), WithInputs(&api.Server{})))
	t.Cleanup(srv.Close)
	session := connect(t, srv.URL, e.Token(t, "reader", "status:read"))
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	prompts, err := session.ListPrompts(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	type tool struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Meta        map[string]any `json:"meta"`
		Input       any            `json:"input"`
	}
	type argument struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Required    bool   `json:"required,omitempty"`
	}
	type prompt struct {
		Name        string     `json:"name"`
		Description string     `json:"description"`
		Arguments   []argument `json:"arguments"`
	}
	var out struct {
		Tools   []tool   `json:"tools"`
		Prompts []prompt `json:"prompts"`
	}
	for _, x := range tools.Tools {
		out.Tools = append(out.Tools, tool{x.Name, x.Description, api.ToolMeta(x.Name), x.InputSchema})
	}
	for _, x := range prompts.Prompts {
		p := prompt{Name: x.Name, Description: x.Description}
		for _, a := range x.Arguments {
			p.Arguments = append(p.Arguments, argument{a.Name, a.Description, a.Required})
		}
		out.Prompts = append(out.Prompts, p)
	}
	// A line for each tool, so that a change to one is a change to its line.
	var want bytes.Buffer
	line := json.NewEncoder(&want)
	line.SetEscapeHTML(false)
	list := func(name, end string, n int, of func(int) any) {
		want.WriteString(`"` + name + "\":[\n")
		for i := range n {
			if i > 0 {
				want.WriteString(",")
			}
			if err := line.Encode(of(i)); err != nil {
				t.Fatal(err)
			}
		}
		want.WriteString("]" + end + "\n")
	}
	want.WriteString("{")
	list("tools", ",", len(out.Tools), func(i int) any { return out.Tools[i] })
	list("prompts", "}", len(out.Prompts), func(i int) any { return out.Prompts[i] })
	path := filepath.Join("..", "..", "docs", ".vitepress", "reference", "mcp.json")
	if *update {
		if err := os.WriteFile(path, want.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	have, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.ReplaceAll(have, []byte("\r\n"), []byte("\n")), want.Bytes()) {
		t.Errorf("%s is not what the tools are now: go test ./internal/mcpserver -run TestToolReference -update", path)
	}
}
