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
	Search string `json:"search,omitempty" jsonschema:"text in the name, username or address"`
	Type   string `json:"type,omitempty" jsonschema:"login, note, card, identity, ssh_key or api"`
	URI    string `json:"uri,omitempty" jsonschema:"a web page's address: only logins that match it, as in a browser extension"`

	Directory bool `json:"directory,omitempty" jsonschema:"also may_ask_for: what else your owner sees, by name; request_access takes its id"`
}

type secretsOut struct {
	Secrets []vault.Item `json:"secrets"`
	// MayAskFor are the items its person sees and it was not given, by name, when it asks for the directory.
	MayAskFor []vault.DirectoryEntry `json:"may_ask_for,omitzero"`
}

type useSecretIn struct {
	ID          string            `json:"id" jsonschema:"from list_secrets: an API credential, or a login with an https:// address"`
	Method      string            `json:"method,omitempty" jsonschema:"of an API credential, one it allows, its own when left out"`
	URI         string            `json:"uri,omitempty" jsonschema:"of a login with several addresses, the one to ask; left out, the first https:// one"`
	Path        string            `json:"path,omitempty" jsonschema:"starting with /: under the credential's endpoint, or on the login's host"`
	Query       string            `json:"query,omitempty" jsonschema:"without ?"`
	Headers     map[string]string `json:"headers,omitempty" jsonschema:"others, such as Accept or Cookie; not the one the secret goes in"`
	Body        any               `json:"body,omitempty" jsonschema:"a text, or a JSON object with {\"$secret\": \"password\"} where the password goes; so username, totp, secret or a custom field"`
	ContentType string            `json:"content_type,omitempty" jsonschema:"the body's; application/x-www-form-urlencoded sends the object as a form"`
	Without     bool              `json:"without_secret,omitempty" jsonschema:"send no secret, only your own headers"`
	runArgs
}

type readSecretIn struct {
	ID     string `json:"id" jsonschema:"from list_secrets"`
	Reason string `json:"reason" jsonschema:"why you need it now, on record before it is unsealed"`
	Run    string `json:"run,omitempty" jsonschema:"as other tools take it"`
}

// saveSecretIn is a new item, or a change of one: vault.ItemInput without what is a person's own (favourite,
// their password) and what the vault keeps by itself (passkeys, the password history).
type saveSecretIn struct {
	ID            string          `json:"id,omitempty" jsonschema:"the item to change, from list_secrets"`
	IfVersion     int64           `json:"if_version,omitempty" jsonschema:"required with id: the item's revision as you last read it"`
	Type          string          `json:"type,omitempty" jsonschema:"of a new item, for good: login, note, card, identity, ssh_key or api (a service's secret, for use_secret)"`
	Name          *string         `json:"name,omitempty" jsonschema:"what lists call it, never a secret; required for a new item"`
	CollectionIDs *[]string       `json:"collection_ids,omitempty" jsonschema:"all its collections (GET /api/v1/vault/collections); a new item without them goes to your owner's personal vault"`
	FolderID      *string         `json:"folder_id,omitempty" jsonschema:"your owner's folder for it, empty for none"`
	Notes         *string         `json:"notes,omitempty" jsonschema:"free text, and a note's content; whoever sees the item reads it"`
	Login         *secretLogin    `json:"login,omitempty"`
	API           *secretAPI      `json:"api,omitempty"`
	SSHKey        *secretSSHKey   `json:"ssh_key,omitempty" jsonschema:"or generate_key"`
	GenerateKey   bool            `json:"generate_key,omitempty" jsonschema:"of an ssh_key: Beacon makes an Ed25519 pair, so that no private key passes through you"`
	Card          *vault.Card     `json:"card,omitempty"`
	Identity      *vault.Identity `json:"identity,omitempty"`
	Fields        []vault.Field   `json:"fields,omitempty" jsonschema:"all its custom fields: name, type (text, hidden, boolean, or linked on a login) and value; a hidden one without its value keeps it"`
	runArgs
}

type secretLogin struct {
	Username *string     `json:"username,omitempty"`
	Password *string     `json:"password,omitempty"`
	TOTP     *string     `json:"totp,omitempty" jsonschema:"the two-step secret, in base32 or as an otpauth:// address"`
	URIs     []vault.URI `json:"uris,omitempty" jsonschema:"all the sites it is for: uri, and match (domain, the default, host, starts_with, exact, regex or never)"`
}

type secretAPI struct {
	Endpoint   *string  `json:"endpoint,omitempty" jsonschema:"the HTTPS address use_secret sends to"`
	Method     *string  `json:"method,omitempty" jsonschema:"its default method; GET when left out"`
	Methods    []string `json:"methods,omitempty" jsonschema:"all the other methods it may be used with"`
	HeaderName *string  `json:"header_name,omitempty" jsonschema:"the header the secret goes in; Authorization: Bearer when left out"`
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
	ID string `json:"id" jsonschema:"from list_secrets"`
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
	registerTool(s, &mcp.Tool{Name: "list_secrets", Title: "List secrets",
		Description: "The vault items you were granted, without their secrets: type, username, addresses, an API credential's endpoint and method, collections, revision, and your grant's mode and " +
			"end. Each mode includes the one before, within what your owner may do: use (use_secret, secrets on run_command and " +
			"write_file, beacon vault run in your own shell), read (read_secret), edit (save_secret, delete_secret), manage (delete for good, change the collection, give other agents grants, over the REST API).",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: t(false)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in listSecretsIn) (*mcp.CallToolResult, secretsOut, error) {
			if v == nil {
				return nil, secretsOut{}, vaultToolError(vault.ErrState)
			}
			p, _ := principal(ctx)
			f := vault.Filter{Search: in.Search, Type: in.Type, URI: in.URI}
			var out secretsOut
			var err error
			if out.Secrets, err = v.List(p, f); err == nil && in.Directory {
				out.MayAskFor, err = v.Directory(p, f)
			}
			return nil, out, vaultToolError(err)
		})
	registerTool(s, &mcp.Tool{Name: "use_secret", Title: "Send a request with a secret",
		Description: "Send an HTTPS request with a secret that Beacon puts in: an API credential's in its header, to its endpoint; a login's as HTTP Basic, to one of its " +
			"own addresses; or in the body where you mark it, as a sign-in takes it. It goes nowhere else. Answers the status, headers, set_cookie and the text. " +
			"To go on after a sign-in, send its cookie or token in headers with without_secret. An answer that holds the secret is withheld and people are told: " +
			"who may only use the item is then refused until its manager resumes it. Any grant is enough. On a machine: secrets on run_command and write_file.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(true), OpenWorldHint: t(true)}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in useSecretIn) (*mcp.CallToolResult, vault.UseResult, error) {
			if v == nil {
				return nil, vault.UseResult{}, vaultToolError(vault.ErrState)
			}
			ctx, p, err := vaultRun(ctx, in.runArgs)
			if err != nil {
				return nil, vault.UseResult{}, err
			}
			out, err := v.Use(ctx, p, "mcp", in.ID, vault.UseInput{Method: in.Method, URI: in.URI, Path: in.Path, Query: in.Query, Headers: in.Headers, Body: in.Body, ContentType: in.ContentType, WithoutSecret: in.Without})
			return nil, out, vaultToolError(err)
		})
	registerTool(s, &mcp.Tool{Name: "read_secret", Title: "Read a secret",
		Description: "Read a vault item whole: password, TOTP secret and current code, card number, private key, API secret, hidden fields, password history. Needs a read grant or " +
			"stronger, for the content itself, such as recovery codes. To sign in or run something, prefer use_secret, or secrets on run_command and write_file.",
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
		Description: "Add a vault item, or with id and if_version change one, where what you leave out stays as it is. Needs an edit grant or stronger: on the item, on the " +
			"collections it joins or leaves, or on your owner's personal vault for an item in no collection. Answers the item as list_secrets shows it, never a secret. " +
			"Many at once: send a file to POST /api/v1/vault/import, so that no secret passes through you.",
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
		Description: "Move a vault item to the trash. Needs an edit grant or stronger. It can be restored for 30 days (POST /api/v1/vault/items/{id}/restore), then it is deleted " +
			"for good.",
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
