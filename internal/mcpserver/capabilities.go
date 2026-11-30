package mcpserver

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
)

// registerTool registers an MCP tool with the metadata the tool registry gives it (api.ToolMeta): its
// area, whether it reads or changes, the REST route that does the same, and the scopes it needs.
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
	mcp.AddTool(s, tool, h)
}
