package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
)

func addSetupTool(s *mcp.Server, rest *api.Server) {
	registerTool(s, &mcp.Tool{Name: "get_setup", Title: "What Beacon still needs", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: t(false)},
		Description: "What this Beacon still needs before it is of use, as GET /api/v1/setup answers: an agent, a public address, a probe location, a monitor, a notification channel that has delivered a test, recipients, a machine, a secret, email, a status page. " +
			"Only the steps you may take, each done or not, with the console's page under /workspace and the operations that do it, each with the tool to use: its own; call_api, for which search_api describes the operation; " +
			"or request_input where person is true, since a person gives a value such as an address or a secret and you never see it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, api.Setup, error) {
			p, err := caller(ctx)
			if err != nil {
				return nil, api.Setup{}, err
			}
			return nil, rest.Setup(p), nil
		})
}
