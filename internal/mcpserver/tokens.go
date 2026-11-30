package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/bridge"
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

func addWhoami(s *mcp.Server, b *bridge.Bridge) {
	registerTool(s, &mcp.Tool{Name: "whoami", Title: "Who you are to Beacon", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: t(false)},
		Description: "Who you are to Beacon and what you may do: the name the audit log gives you (the person you act for and your agent's name), your preset and the scopes it gives you now within that person's role, the machines you reach, your SSH keys, and your credential: a token (when it expires, its lifetime, whether and when it may renew itself) or an OAuth sign-in (which your client refreshes)."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, bridge.TokenView, error) {
			who, err := caller(ctx)
			if err != nil {
				return nil, bridge.TokenView{}, err
			}
			v, err := b.Whoami(who, "mcp")
			return nil, v, err
		})
}
