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

	"github.com/google/jsonschema-go/jsonschema"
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

// grown is an answer with one more field in every object. It has the value of another of its fields, which
// a map, whose values are all of a kind, takes too.
func grown(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v)+1)
		for _, k := range slices.Sorted(maps.Keys(v)) {
			out[k] = grown(v[k])
			out["added_later"] = out[k]
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = grown(x)
		}
		return out
	}
	return v
}

// A client keeps the schemas it listed when it connected, and checks each answer against them. An answer of
// a newer Beacon, with fields added since, must still pass; an argument that is not one must not.
func TestSchemasOpenToNewFields(t *testing.T) {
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
	described := 0
	outputs := map[string]*mcp.Tool{}
	for _, tool := range listed.Tools {
		outputs[tool.Name] = tool
		objects("", tool.OutputSchema, func(at string, o map[string]any) {
			described++
			if rest, set := o["additionalProperties"]; set && rest != true {
				t.Errorf("%s: its answer%s takes no other fields: a client would refuse one added later", tool.Name, at)
			}
		})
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
	if described < 30 {
		t.Errorf("only %d objects of answers are described", described)
	}

	for name, args := range map[string]map[string]any{
		"whoami": {}, "list_alerts": {}, "get_alert": {"id": testutil.GroupID()}, "list_monitors": {},
	} {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError || res.StructuredContent == nil {
			t.Fatalf("%s: %v %+v", name, err, res)
		}
		// The answer as any client reads it from the wire: the SDK's own client keeps numbers as
		// json.Number, which the validator takes for strings.
		wire, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var answer any
		if err := json.Unmarshal(wire, &answer); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(outputs[name].OutputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema jsonschema.Schema
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		resolved, err := schema.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := resolved.Validate(answer); err != nil {
			t.Errorf("%s: its own answer does not match its schema: %v", name, err)
		}
		if err := resolved.Validate(grown(answer)); err != nil {
			t.Errorf("%s: an answer with fields added later is refused: %v", name, err)
		}
	}

	if res, text := call(t, session, "list_alerts", map[string]any{"stat": "firing"}); !res.IsError || !strings.Contains(text, "stat") {
		t.Errorf("a misspelt argument went through: %s", text)
	}
}
