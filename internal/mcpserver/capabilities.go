package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	describe[Out](tool)
	mcp.AddTool(s, tool, h)
}

// registerSecretTool is registerTool for a tool whose arguments carry secrets. The SDK quotes an argument of
// the wrong type in its refusal, a password sent as a number or a whole item sent as text among them; here
// the arguments are checked as strictly, and a refusal names the field alone.
func registerSecretTool[In, Out any](s *mcp.Server, tool *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	describe[Out](tool)
	schema, err := jsonschema.ForType(reflect.TypeFor[In](), &jsonschema.ForOptions{})
	if err != nil {
		panic(fmt.Sprintf("the input schema of %s: %v", tool.Name, err)) // a mistake in the code, as in openOutput
	}
	tool.InputSchema = schema
	s.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var in In
		res, err := &mcp.CallToolResult{}, decodeArguments(req.Params.Arguments, &in)
		if err == nil {
			var out Out
			var said *mcp.CallToolResult
			if said, out, err = h(ctx, req, in); err == nil {
				res.IsError = said != nil && said.IsError
				var answer []byte
				if answer, err = json.Marshal(out); err == nil {
					res.StructuredContent, res.Content = json.RawMessage(answer), []mcp.Content{&mcp.TextContent{Text: string(answer)}}
				}
			}
		}
		if err != nil {
			res.SetError(err)
		}
		return res, nil
	})
}

// decodeArguments reads a tool's arguments into in, refusing a field it does not have and one of another
// type, by its name and never with its value.
func decodeArguments(args json.RawMessage, in any) error {
	if len(args) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	err := dec.Decode(in)
	if wrong, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		return fmt.Errorf("bad_input: %s is of the wrong type: see the tool's input schema", wrong.Field)
	}
	if err != nil {
		return fmt.Errorf("bad_input: the arguments are not the tool's: %w", err) // an unknown field, by its name
	}
	return nil
}

// describe gives a tool its metadata and the schema of its answer.
func describe[Out any](tool *mcp.Tool) {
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
