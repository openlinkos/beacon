package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/secrets"
)

func WithTeamCredentials(c *secrets.Service, configured bool) Option {
	return func(o *options) { o.credentials, o.credentialsConfigured = c, configured }
}

type credentialsOut struct {
	Credentials []secrets.Credential `json:"credentials"`
}

type credentialID struct {
	ID string `json:"id" jsonschema:"the credential id from list_team_credentials"`
}

type readCredentialIn struct {
	ID     string `json:"id" jsonschema:"the credential id from list_team_credentials"`
	Reason string `json:"reason" jsonschema:"why the secret value is needed right now; recorded in the audit log"`
}

func addCredentialTools(s *mcp.Server, c *secrets.Service) {
	read := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: t(false)}
	outbound := &mcp.ToolAnnotations{DestructiveHint: t(false), OpenWorldHint: t(true)}
	registerTool(s, &mcp.Tool{Name: "list_team_credentials", Title: "List team credentials",
		Description: "List credential metadata. An agent sees only its live grants.", Annotations: read},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, credentialsOut, error) {
			if c == nil {
				return nil, credentialsOut{}, secrets.ErrState
			}
			p, _ := principal(ctx)
			list, err := c.List(p)
			return nil, credentialsOut{Credentials: list}, err
		})
	registerTool(s, &mcp.Tool{Name: "use_team_credential", Title: "Use an authorised team credential",
		Description: "Make the owner's configured HTTPS request. Returns its status code without disclosing the value.", Annotations: outbound},
		func(ctx context.Context, _ *mcp.CallToolRequest, in credentialID) (*mcp.CallToolResult, secrets.Result, error) {
			if c == nil {
				return nil, secrets.Result{}, secrets.ErrState
			}
			p, _ := principal(ctx)
			out, err := c.Use(ctx, p, "mcp", in.ID)
			return nil, out, err
		})
	registerTool(s, &mcp.Tool{Name: "read_team_credential", Title: "Read an explicitly granted credential",
		Description: "Read a credential's value when its owner policy and your live grant explicitly permit read mode. Requires a reason, recorded in audit before unsealing.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(false), OpenWorldHint: t(false)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in readCredentialIn) (*mcp.CallToolResult, secrets.RevealedCredential, error) {
			if c == nil {
				return nil, secrets.RevealedCredential{}, secrets.ErrState
			}
			p, _ := principal(ctx)
			out, err := c.ReadSecret(ctx, p, "mcp", in.ID, in.Reason)
			return nil, out, err
		})
}
