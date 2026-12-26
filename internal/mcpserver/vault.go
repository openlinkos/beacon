package mcpserver

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/store"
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
	ID          string            `json:"id" jsonschema:"the item id from list_secrets: an API credential, or a login with an https:// address"`
	Method      string            `json:"method,omitempty" jsonschema:"GET, HEAD, POST, PUT, PATCH or DELETE; for an API credential one it allows (its method, the default, or one of its methods)"`
	URI         string            `json:"uri,omitempty" jsonschema:"for a login with several addresses, the one to ask; the first https:// one when left out"`
	Path        string            `json:"path,omitempty" jsonschema:"starting with /: under an API credential's endpoint, or on a login's host"`
	Query       string            `json:"query,omitempty" jsonschema:"the query string, without ?"`
	Headers     map[string]string `json:"headers,omitempty" jsonschema:"other request headers, such as Accept; not the one the secret goes in"`
	Body        string            `json:"body,omitempty" jsonschema:"the request body, for a method that takes one"`
	ContentType string            `json:"content_type,omitempty" jsonschema:"the body's media type"`
	runArgs
}

type readSecretIn struct {
	ID     string `json:"id" jsonschema:"the item id from list_secrets"`
	Reason string `json:"reason" jsonschema:"why you need the secret now; recorded in the audit log before it is unsealed"`
	Run    string `json:"run,omitempty" jsonschema:"the agent run this call is for, as on the other tools"`
}

// saveSecretIn is a new item, or a change of one: vault.ItemInput without what is a person's own (favourite,
// their password) and what the vault keeps by itself (passkeys, the password history).
type saveSecretIn struct {
	ID            string          `json:"id,omitempty" jsonschema:"change this item (its id from list_secrets), where what you leave out stays as it is; without it a new item is added"`
	IfVersion     int64           `json:"if_version,omitempty" jsonschema:"with id, and required then: the item's revision as you last read it (list_secrets gives it); refused with vault.conflict when it has changed since"`
	Type          string          `json:"type,omitempty" jsonschema:"for a new item: login, note, card, identity, ssh_key or api (a service's secret with the HTTPS request use_secret sends); it never changes"`
	Name          *string         `json:"name,omitempty" jsonschema:"what lists call it; required for a new item, and never a secret"`
	CollectionIDs *[]string       `json:"collection_ids,omitempty" jsonschema:"the collections it is in, all of them (an item of list_secrets names its own; GET /api/v1/vault/collections lists yours); left out for a new item, it goes to your owner's personal vault"`
	FolderID      *string         `json:"folder_id,omitempty" jsonschema:"your owner's folder for it, empty for none; needs an edit grant on their personal vault"`
	Notes         *string         `json:"notes,omitempty" jsonschema:"free text, and a note's content; whoever sees the item reads it, with a use grant too"`
	Login         *secretLogin    `json:"login,omitempty" jsonschema:"for type login"`
	API           *secretAPI      `json:"api,omitempty" jsonschema:"for type api"`
	SSHKey        *secretSSHKey   `json:"ssh_key,omitempty" jsonschema:"for type ssh_key; or generate_key"`
	GenerateKey   bool            `json:"generate_key,omitempty" jsonschema:"for type ssh_key: Beacon makes a new Ed25519 pair, so that no private key passes through you"`
	Card          *vault.Card     `json:"card,omitempty" jsonschema:"for type card"`
	Identity      *vault.Identity `json:"identity,omitempty" jsonschema:"for type identity"`
	Fields        []vault.Field   `json:"fields,omitempty" jsonschema:"custom fields, in place of all it has: name, type (text, hidden, boolean or, on a login, linked) and value; a hidden one sent without its value keeps it"`
	runArgs
}

type secretLogin struct {
	Username *string     `json:"username,omitempty"`
	Password *string     `json:"password,omitempty" jsonschema:"one it replaces goes to the item's history"`
	TOTP     *string     `json:"totp,omitempty" jsonschema:"the two-step secret, in base32 or as an otpauth:// address"`
	URIs     []vault.URI `json:"uris,omitempty" jsonschema:"the sites it is for, in place of all it has: uri, and match (domain, the default, host, starts_with, exact, regex or never)"`
}

type secretAPI struct {
	Endpoint   *string  `json:"endpoint,omitempty" jsonschema:"the HTTPS address use_secret sends to"`
	Method     *string  `json:"method,omitempty" jsonschema:"what it is used with when a use names no method; GET when left out"`
	Methods    []string `json:"methods,omitempty" jsonschema:"the other methods it may be used with, in place of all it has"`
	HeaderName *string  `json:"header_name,omitempty" jsonschema:"the header the secret goes in; left out, Authorization: Bearer"`
	Secret     *string  `json:"secret,omitempty"`
}

type secretSSHKey struct {
	PrivateKey *string `json:"private_key,omitempty"`
	PublicKey  *string `json:"public_key,omitempty" jsonschema:"worked out from the private key when left out"`
}

func (in saveSecretIn) item() vault.ItemInput {
	out := vault.ItemInput{Type: in.Type, Name: in.Name, CollectionIDs: in.CollectionIDs, FolderID: in.FolderID, GenerateKey: in.GenerateKey, Revision: in.IfVersion,
		Content: vault.Content{Notes: in.Notes, Fields: in.Fields, Card: in.Card, Identity: in.Identity}}
	if l := in.Login; l != nil {
		out.Login = &vault.Login{Username: l.Username, Password: l.Password, TOTP: l.TOTP, URIs: l.URIs}
	}
	if a := in.API; a != nil {
		out.API = &vault.API{Endpoint: a.Endpoint, Method: a.Method, Methods: a.Methods, HeaderName: a.HeaderName, Secret: a.Secret}
	}
	if k := in.SSHKey; k != nil {
		out.SSHKey = &vault.SSHKey{PrivateKey: k.PrivateKey, PublicKey: k.PublicKey}
	}
	return out
}

type deleteSecretIn struct {
	ID string `json:"id" jsonschema:"the item id from list_secrets"`
	runArgs
}

// vaultRun is the caller of a vault tool that acts, and ctx with the run and the reason the call is for,
// which the vault keeps on what it records.
func vaultRun(ctx context.Context, args runArgs) (context.Context, store.Principal, error) {
	p, _ := principal(ctx)
	who, err := actorOf(ctx, p)
	if err == nil {
		who, err = withRun(who, args)
	}
	if err != nil {
		return ctx, p, err
	}
	return vault.WithRun(ctx, who.Run, who.Reason), p, nil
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
		Description: "List the vault items you hold, without their secrets: each with its type, what a list shows (username, addresses, an API credential's endpoint and method), its collections, its revision, and the mode and end of the grant that gives it to you, on the item, on a collection or on your owner's personal vault. " +
			"Each mode gives what the one before it gives, and never more than your owner may do there: use (use_secret, and secrets on run_command and write_file), read (read_secret), edit (save_secret, delete_secret), manage (delete for good, change the collection, give other agents grants, over the REST API).",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: t(false)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listSecretsIn) (*mcp.CallToolResult, secretsOut, error) {
			if v == nil {
				return nil, secretsOut{}, vaultToolError(vault.ErrState)
			}
			p, _ := principal(ctx)
			list, err := v.List(p, vault.Filter{Search: in.Search, Type: in.Type, URI: in.URI})
			return nil, secretsOut{Secrets: list}, vaultToolError(err)
		})
	registerTool(s, &mcp.Tool{Name: "use_secret", Title: "Use a secret in a request without seeing it",
		Description: "Send an HTTPS request with a secret you never see: an API credential's in its header, to its endpoint (plus path and query); a login's username and password as HTTP Basic, to one of its own addresses. It goes nowhere else. " +
			"Answers the status, the headers to go on from (Link, Location, Retry-After, rate limits) and the text, with the secret taken out. Any grant on the item is enough; the request and its status are recorded. For a command or a file on a machine, use secrets on run_command and write_file.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(true), OpenWorldHint: t(true)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in useSecretIn) (*mcp.CallToolResult, vault.UseResult, error) {
			if v == nil {
				return nil, vault.UseResult{}, vaultToolError(vault.ErrState)
			}
			ctx, p, err := vaultRun(ctx, in.runArgs)
			if err != nil {
				return nil, vault.UseResult{}, err
			}
			out, err := v.Use(ctx, p, "mcp", in.ID, vault.UseInput{Method: in.Method, URI: in.URI, Path: in.Path, Query: in.Query, Headers: in.Headers, Body: in.Body, ContentType: in.ContentType})
			return nil, out, vaultToolError(err)
		})
	registerTool(s, &mcp.Tool{Name: "read_secret", Title: "Read a secret",
		Description: "Read a vault item whole: password, TOTP secret and the current code, card number, private key, API secret, hidden fields and password history. Needs a read grant or a stronger one, and a reason, recorded in the audit log before the secret is unsealed. Prefer use_secret, or secrets on run_command and write_file: with them the secret never passes through you.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(false), OpenWorldHint: t(false)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in readSecretIn) (*mcp.CallToolResult, vault.Item, error) {
			if v == nil {
				return nil, vault.Item{}, vaultToolError(vault.ErrState)
			}
			ctx, p, err := vaultRun(ctx, runArgs{Run: in.Run, Reason: in.Reason})
			if err != nil {
				return nil, vault.Item{}, err
			}
			out, err := v.Reveal(ctx, p, "mcp", in.ID, vault.RevealInput{Reason: in.Reason})
			return nil, out, vaultToolError(err)
		})
	registerSecretTool(s, &mcp.Tool{Name: "save_secret", Title: "Add or change a secret",
		Description: "Add a vault item, or with id and if_version change one, where what you leave out stays as it is. Needs an edit grant or a stronger one: on the item to change it, on the collections it joins or leaves, on your owner's personal vault for an item in no collection. " +
			"The answer is the item as list_secrets shows it, with its new revision and never a secret. Recorded, with you as who made or changed it. To bring in many, send the file to POST /api/v1/vault/import from disk, so that its secrets do not pass through you.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(true), OpenWorldHint: t(false)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in saveSecretIn) (*mcp.CallToolResult, vault.Item, error) {
			if v == nil {
				return nil, vault.Item{}, vaultToolError(vault.ErrState)
			}
			ctx, p, err := vaultRun(ctx, in.runArgs)
			if err != nil {
				return nil, vault.Item{}, err
			}
			in.ID = strings.TrimSpace(in.ID)
			switch {
			case in.ID == "" && in.IfVersion != 0:
				return nil, vault.Item{}, errors.New("bad_input: if_version is of the item to change: give its id too")
			case in.ID == "":
				out, err := v.CreateItem(ctx, p, "mcp", in.item())
				return nil, out, vaultToolError(err)
			case in.IfVersion == 0:
				return nil, vault.Item{}, errors.New("bad_input: to change an item give if_version, its revision as list_secrets gives it")
			}
			out, err := v.UpdateItem(ctx, p, "mcp", in.ID, in.item())
			return nil, out, vaultToolError(err)
		})
	registerTool(s, &mcp.Tool{Name: "delete_secret", Title: "Move a secret to the trash",
		Description: "Move a vault item to the trash. Needs an edit grant or a stronger one. Agents that may not edit it lose it at once; it can be restored for 30 days (POST /api/v1/vault/items/{id}/restore), then it is deleted for good. Recorded.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(true), IdempotentHint: true, OpenWorldHint: t(false)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in deleteSecretIn) (*mcp.CallToolResult, vault.Item, error) {
			if v == nil {
				return nil, vault.Item{}, vaultToolError(vault.ErrState)
			}
			ctx, p, err := vaultRun(ctx, in.runArgs)
			if err != nil {
				return nil, vault.Item{}, err
			}
			out, err := v.Trash(ctx, p, "mcp", in.ID)
			return nil, out, vaultToolError(err)
		})
}
