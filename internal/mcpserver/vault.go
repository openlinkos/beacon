package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/vault"
)

// WithVault offers the vault's agent tools; configured with a nil vault, they answer that it is
// unavailable.
func WithVault(v *vault.Service, configured bool) Option {
	return func(o *options) { o.vault, o.vaultConfigured = v, configured }
}

type listSecretsIn struct {
	Search string `json:"search,omitempty" jsonschema:"only items whose name, username or address contains this"`
	Type   string `json:"type,omitempty" jsonschema:"only items of this type: login, note, card, identity, ssh_key or api"`
	URI    string `json:"uri,omitempty" jsonschema:"a web page's address: only logins with an address that matches it, as a browser extension matches them"`
}

type secretsOut struct {
	Secrets []vault.Item `json:"secrets"`
}

type useSecretIn struct {
	ID          string `json:"id" jsonschema:"the item id from list_secrets; an API credential"`
	Path        string `json:"path,omitempty" jsonschema:"appended under the item's endpoint, starting with /"`
	Query       string `json:"query,omitempty" jsonschema:"the query string, without ?"`
	Body        string `json:"body,omitempty" jsonschema:"the request body, for an item whose method takes one"`
	ContentType string `json:"content_type,omitempty" jsonschema:"the body's media type"`
}

type readSecretIn struct {
	ID     string `json:"id" jsonschema:"the item id from list_secrets"`
	Reason string `json:"reason" jsonschema:"why you need the secret now; recorded in the audit log before it is unsealed"`
}

// vaultToolError says why a vault tool did nothing, its code first, as the API says it: what the agent's
// grant allows and what it would take, where that is the reason.
func vaultToolError(err error) error {
	if err == nil {
		return nil
	}
	_, code, msg := api.VaultErrorOf(err)
	return errors.New(code + ": " + msg)
}

func addVaultTools(s *mcp.Server, v *vault.Service) {
	registerTool(s, &mcp.Tool{Name: "list_secrets", Title: "List the secrets granted to you",
		Description: "List the vault items your grants give you, without their secrets: each with its type, what a list shows (username, addresses, an API credential's endpoint and method) and your grant's mode (use or read) and end.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: t(false)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listSecretsIn) (*mcp.CallToolResult, secretsOut, error) {
			if v == nil {
				return nil, secretsOut{}, vaultToolError(vault.ErrState)
			}
			p, _ := principal(ctx)
			list, err := v.List(p, vault.Filter{Search: in.Search, Type: in.Type, URI: in.URI})
			return nil, secretsOut{Secrets: list}, vaultToolError(err)
		})
	registerTool(s, &mcp.Tool{Name: "use_secret", Title: "Use an API credential without seeing it",
		Description: "Send an API credential's request: Beacon adds the secret in the item's header, sends the item's method to its endpoint (plus path and query) and returns the status and the answer's text with the secret taken out. You never see the secret. Needs a use or read grant; recorded.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(false), OpenWorldHint: t(true)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in useSecretIn) (*mcp.CallToolResult, vault.UseResult, error) {
			if v == nil {
				return nil, vault.UseResult{}, vaultToolError(vault.ErrState)
			}
			p, _ := principal(ctx)
			out, err := v.Use(ctx, p, "mcp", in.ID, vault.UseInput{Path: in.Path, Query: in.Query, Body: in.Body, ContentType: in.ContentType})
			return nil, out, vaultToolError(err)
		})
	registerTool(s, &mcp.Tool{Name: "read_secret", Title: "Read a secret granted for reading",
		Description: "Read a vault item whole: password, TOTP secret and the current code, card number, private key, API secret, hidden fields and password history. Needs a read grant and a reason, recorded in the audit log before the secret is unsealed. Prefer use_secret for API credentials.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(false), OpenWorldHint: t(false)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in readSecretIn) (*mcp.CallToolResult, vault.Item, error) {
			if v == nil {
				return nil, vault.Item{}, vaultToolError(vault.ErrState)
			}
			p, _ := principal(ctx)
			out, err := v.Reveal(ctx, p, "mcp", in.ID, vault.RevealInput{Reason: in.Reason})
			return nil, out, vaultToolError(err)
		})
}
