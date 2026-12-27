package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/overview"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

// objects calls visit with every object a schema describes field by field, and where it is.
func objects(at string, schema any, visit func(at string, o map[string]any)) {
	o, ok := schema.(map[string]any)
	if !ok {
		return
	}
	if o["properties"] != nil || o["additionalProperties"] == false {
		visit(at, o)
	}
	for _, word := range []string{"items", "additionalProperties", "contains", "not", "if", "then", "else"} {
		objects(at+"/"+word, o[word], visit)
	}
	for _, word := range []string{"properties", "patternProperties", "$defs", "definitions", "dependentSchemas"} {
		named, _ := o[word].(map[string]any)
		for _, name := range slices.Sorted(maps.Keys(named)) {
			objects(at+"/"+name, named[name], visit)
		}
	}
	for _, word := range []string{"allOf", "anyOf", "oneOf", "prefixItems"} {
		several, _ := o[word].([]any)
		for _, one := range several {
			objects(at+"/"+word, one, visit)
		}
	}
}

// maxToolList is how many bytes tools/list may have: a client puts all of it into the agent's context at the start
// of each conversation. What does not fit belongs in search_api, or in the documentation.
const maxToolList = 60_000

// TestToolSchemas: tools/list stays small, no tool puts the schema of its answer in it, against which a client would
// refuse a field added later, and every tool refuses an argument it does not know.
func TestToolSchemas(t *testing.T) {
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
	listed, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Tools) != 37 {
		t.Errorf("%d tools: this test is to see all 37 of them", len(listed.Tools))
	}
	list, err := json.Marshal(listed)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) > maxToolList {
		sizes := map[string]int{}
		for _, tool := range listed.Tools {
			one, _ := json.Marshal(tool)
			sizes[tool.Name] = len(one)
		}
		t.Errorf("tools/list has %d bytes, over the %d an agent's context has room for; shorten the longest: %v", len(list), maxToolList, sizes)
	}
	for _, tool := range listed.Tools {
		if tool.OutputSchema != nil {
			t.Errorf("%s has a schema of its answer: say in its description what it holds", tool.Name)
		}
		strict := 0
		objects("", tool.InputSchema, func(at string, o map[string]any) {
			strict++
			if o["additionalProperties"] != false {
				t.Errorf("%s: its arguments%s take fields it does not know", tool.Name, at)
			}
		})
		if fields := tool.InputSchema.(map[string]any)["properties"]; api.ToolMeta(tool.Name)["access"] != "read" {
			for _, arg := range []string{"run", "reason"} {
				if named, _ := fields.(map[string]any); named[arg] == nil {
					t.Errorf("%s changes something and takes no %s", tool.Name, arg)
				}
			}
		}
		if strict == 0 {
			t.Errorf("%s: its arguments are not described: %v", tool.Name, tool.InputSchema)
		}
	}

	for name, args := range map[string]map[string]any{
		"whoami": {}, "list_alerts": {}, "get_alert": {"id": testutil.GroupID()}, "list_monitors": {},
	} {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError || res.StructuredContent == nil {
			t.Fatalf("%s: %v %+v", name, err, res)
		}
	}

	if res, text := call(t, session, "list_alerts", map[string]any{"stat": "firing"}); !res.IsError || !strings.Contains(text, "stat") {
		t.Errorf("a misspelt argument went through: %s", text)
	}
}
