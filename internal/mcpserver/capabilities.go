package mcpserver

import (
	"context"
	"time"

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

type sshStatusOut struct {
	Enabled          bool       `json:"enabled"`
	Paused           bool       `json:"paused"`
	PausedSince      *time.Time `json:"paused_since,omitempty"`
	Address          string     `json:"address,omitempty"`
	HostKey          string     `json:"host_key,omitempty"`
	TrustedUserCAKey string     `json:"trusted_user_ca_key,omitempty"`
}

func sshStatusView(g SSH) sshStatusOut {
	out := sshStatusOut{Enabled: g.Gate != nil}
	if g.Gate != nil {
		out.Paused = g.Gate.Paused()
		if ps := g.Gate.PausedSince(); !ps.IsZero() {
			out.PausedSince = &ps
		}
		out.Address = g.addr()
		out.HostKey = g.Gate.HostKey()
		out.TrustedUserCAKey = g.Gate.CAPublicKey()
	}
	return out
}

func addSSHStatusTool(s *mcp.Server, g SSH) {
	registerTool(s, &mcp.Tool{
		Name:        "get_ssh_status",
		Title:       "Get SSH channel status",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: t(false)},
		Description: "Check whether Beacon's SSH channel is enabled or paused, and retrieve its public address, server host key and certificate authority public key.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, sshStatusOut, error) {
		if _, err := need(ctx, "status:read", "machines:ssh"); err != nil {
			return nil, sshStatusOut{}, err
		}
		return nil, sshStatusView(g), nil
	})
}
