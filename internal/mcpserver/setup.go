package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
)

func addSetupTool(s *mcp.Server, rest *api.Server) {
	registerTool(s, &mcp.Tool{Name: "get_setup", Title: "What Beacon still needs", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: t(false)},
		Description: "What this Beacon still needs before it is of use: an agent, a public address, a probe location, a monitor, a channel that delivered a test and that critical alerts take, " +
			"a machine, a secret, email, a status page. Only the steps you may take, each done or not, with its page under /workspace and its operations. Each operation names " +
			"the tool to make it with: one of its own; call_api, after search_api described it; or request_input where person is true, since a person gives a value, such as an " +
			"address or a secret, that you never see."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, api.Setup, error) {
			p, err := caller(ctx)
			if err != nil {
				return nil, api.Setup{}, err
			}
			return nil, rest.Setup(p), nil
		})
}
