package mcpserver

import (
	"fmt"
	"reflect"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
)

// registerTool registers an MCP tool with the metadata the tool registry gives it (api.ToolMeta): its
// area, whether it reads or changes, the REST route that does the same, and the scopes it needs. What a tool
// takes is checked strictly, so a misspelt argument is refused; what it answers is described openly.
func registerTool[In, Out any](s *mcp.Server, tool *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	if meta := api.ToolMeta(tool.Name); meta != nil {
		if tool.Meta == nil {
			tool.Meta = mcp.Meta(meta)
		} else {
			for k, v := range meta {
				if _, exists := tool.Meta[k]; !exists {
					tool.Meta[k] = v
				}
			}
		}
	}
	if tool.OutputSchema == nil {
		tool.OutputSchema = openOutput[Out](tool.Name)
	}
	mcp.AddTool(s, tool, h)
}

// openOutput is the schema of what a tool answers, as the SDK infers it but open to fields it does not name:
// the SDK closes every object, and a client that listed the tools before Beacon was updated would then
// refuse each answer with a field added since. It is nil for a tool that says nothing of its answer.
func openOutput[Out any](tool string) any {
	t := reflect.TypeFor[Out]()
	if t == reflect.TypeFor[any]() {
		return nil
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	schema, err := jsonschema.ForType(t, &jsonschema.ForOptions{})
	if err != nil {
		panic(fmt.Sprintf("the output schema of %s: %v", tool, err)) // as mcp.AddTool does: a mistake in the code
	}
	openObjects(schema)
	return schema
}

// openObjects takes "no other fields" off every object s describes; what a map's values are stays.
func openObjects(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if rest := s.AdditionalProperties; rest != nil && rest.Not != nil && reflect.ValueOf(*rest.Not).IsZero() {
		s.AdditionalProperties = nil
	}
	openObjects(s.AdditionalProperties)
	openObjects(s.Items)
	for _, p := range s.Properties {
		openObjects(p)
	}
}
