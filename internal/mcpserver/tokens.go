package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/store"
)

// whoami: who the caller is to Beacon. Everything else about credentials (renewing, revoking, agents,
// people) is administration, on the console, the REST API and the command line.

// caller is who is calling, whatever it may do.
func caller(ctx context.Context) (store.Principal, error) {
	p, ok := principal(ctx)
	if !ok {
		return store.Principal{}, errors.New("no credential")
	}
	return p, nil
}

func addWhoami(s *mcp.Server, me func(store.Principal) api.Me) {
	registerTool(s, &mcp.Tool{Name: "whoami", Title: "Who you are to Beacon", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: t(false)},
		Description: "Who you are to Beacon and what you may do, as GET /api/v1/me says it: the name the audit log gives you (the person you act for and your agent's name), whether you are a person, an agent or a token, the scopes you may use now within that person's role, the machines you reach, the person's groups, when your credential expires, and which of Beacon's features are on."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, api.Me, error) {
			who, err := caller(ctx)
			if err != nil {
				return nil, api.Me{}, err
			}
			if me == nil {
				return nil, api.Me{}, errors.New("whoami is not available on this server")
			}
			return nil, me(who), nil
		})
}
