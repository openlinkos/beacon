package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// Inputs are the input requests and the access requests of the REST API (api.Server): asking for values and for
// access, and what became of them.
type Inputs interface {
	AskAccess(ctx context.Context, p store.Principal, who bridge.Actor, in api.AccessAsk) (v api.AccessRequestView, again bool, err error)
	AccessRequest(p store.Principal, id string) (api.AccessRequestView, error)
	AskInput(ctx context.Context, p store.Principal, who bridge.Actor, in api.InputAsk) (api.InputView, error)
	Input(p store.Principal, id string) (api.InputView, error)
}

// WithInputs adds request_input, which does what POST /api/v1/inputs does, and reads a request as GET
// /api/v1/inputs/{id} does; and request_access, which does so for /api/v1/access-requests.
func WithInputs(in Inputs) Option { return func(o *options) { o.inputs = in } }

type requestInputIn struct {
	ID     string            `json:"id,omitempty" jsonschema:"a request you made, to read its outcome; leave the rest out"`
	Method string            `json:"method,omitempty" jsonschema:"POST, PUT or PATCH"`
	Path   string            `json:"path,omitempty" jsonschema:"such as /api/v1/notification-channels, percent-encoded"`
	Body   map[string]any    `json:"body,omitempty" jsonschema:"the JSON body, with {\"$input\": \"NAME\"} for each value"`
	Inputs []api.InputAskFor `json:"inputs,omitempty" jsonschema:"the values to fill in, at most 10"`
	Reason string            `json:"reason,omitempty" jsonschema:"why, in one line of at most 200 characters; the person reads it"`
	To     string            `json:"to,omitempty" jsonschema:"the username of the one person who may fill it in: your owner by default, or a person with the owner role"`
	Run    string            `json:"run,omitempty" jsonschema:"as other tools take it"`
}

func addInputTool(s *mcp.Server, inputs Inputs) {
	registerTool(s, &mcp.Tool{Name: "request_input", Title: "Ask a person for a value", Annotations: &mcp.ToolAnnotations{OpenWorldHint: t(false), DestructiveHint: t(false)},
		Description: "Ask a person for a value you should not see (a password, a token, a webhook's address) for a call of the REST API that you prepare: its method, path and body, with " +
			"{\"$input\": \"NAME\"} where each value goes, and inputs, which says what each is. Read the operation with search_api first and ask for all its values at once; a call " +
			"that could not succeed is refused to you, with the reason. A secret goes only into a field the operation marks writeOnly or x-secret; ask for anything else with secret: " +
			"false. Write where a secret goes (an address, a server, a collection) in the body yourself. Give your person the answer's url. Once they fill it in, the call is made with your rights at that time, and succeeds once. Read the outcome with id, with the credential you " +
			"asked with: state is open (with code, when a value was refused and they may correct it), done (the call's status, the code of its error, and the id, name and version it answered), declined (with their note) or expired, after 7 " +
			"days. It is no approval: what needs no value, do yourself. It takes no call that runs a command or writes a file on a machine."},
		func(ctx context.Context, req *mcp.CallToolRequest, in requestInputIn) (*mcp.CallToolResult, api.InputView, error) {
			who, err := acting(ctx, runArgs{Run: in.Run, Reason: in.Reason})
			if err != nil {
				return nil, api.InputView{}, err
			}
			p, err := caller(ctx)
			if err != nil {
				return nil, api.InputView{}, err
			}
			var out api.InputView
			if in.ID != "" {
				out, err = inputs.Input(p, in.ID)
			} else {
				var raw struct { // the body as it was sent, in which a key given twice still is
					Body json.RawMessage `json:"body"`
				}
				_ = json.Unmarshal(req.Params.Arguments, &raw)
				out, err = inputs.AskInput(ctx, p, who, api.InputAsk{Method: in.Method, Path: in.Path, Body: in.Body, Raw: raw.Body, Inputs: in.Inputs, Reason: in.Reason, To: in.To})
			}
			return nil, out, inputError(err)
		})
}

// inputError says a refusal with its code, as the other tools do.
func inputError(err error) error {
	var p *api.InputProblem
	switch {
	case errors.As(err, &p):
		return errors.New(p.Code + ": " + strings.TrimPrefix(p.Msg, "bad input: "))
	case errors.Is(err, store.ErrTooManyInputs):
		return errors.New("input.too_many: " + err.Error())
	case errors.Is(err, store.ErrUnrecorded):
		return errors.New("audit.not_recorded: " + err.Error())
	case err != nil:
		return errors.New("upstream: the input request could not be kept or read")
	}
	return nil
}

// requestAccessIn is api.AccessAsk in few words, as the list of tools goes into every conversation.
type requestAccessIn struct {
	ID         string   `json:"id,omitempty" jsonschema:"a request you made, to read its outcome"`
	Role       string   `json:"role,omitempty" jsonschema:"readonly, auditor, oncall, operator or owner"`
	Scopes     []string `json:"scopes,omitempty" jsonschema:"a custom agent's, instead of a role"`
	All        bool     `json:"all,omitempty" jsonschema:"all machines, clusters and databases"`
	Machines   []string `json:"machines,omitempty"`
	Clusters   []string `json:"clusters,omitempty"`
	Databases  []string `json:"databases,omitempty"`
	Accounts   []string `json:"accounts,omitempty" jsonschema:"the machines'; every one by default"`
	Item       string   `json:"item,omitempty" jsonschema:"a vault item's id or name"`
	Collection string   `json:"collection,omitempty" jsonschema:"likewise"`
	Personal   bool     `json:"personal,omitempty" jsonschema:"your person's own vault"`
	Mode       string   `json:"mode,omitempty" jsonschema:"in the vault: use, read, edit or manage"`
	Directory  bool     `json:"directory,omitempty" jsonschema:"to be shown the names of all your person sees"`
	Days       int      `json:"days,omitempty"`
	Reason     string   `json:"reason,omitempty" jsonschema:"what for, in one line"`
	Run        string   `json:"run,omitempty"`
}

func (in requestAccessIn) ask() api.AccessAsk {
	return api.AccessAsk{Role: in.Role, Scopes: in.Scopes, All: in.All, Machines: in.Machines, Clusters: in.Clusters, Databases: in.Databases, Accounts: in.Accounts,
		Item: in.Item, Collection: in.Collection, Personal: in.Personal, Mode: in.Mode, Directory: in.Directory, Days: in.Days, Reason: in.Reason}
}

func addAccessTool(s *mcp.Server, inputs Inputs) {
	registerTool(s, &mcp.Tool{Name: "request_access", Title: "Ask for access", Annotations: &mcp.ToolAnnotations{OpenWorldHint: t(false), DestructiveHint: t(false)},
		Description: "Ask for what you were refused, one at a time: a role; machines, clusters and databases; or something in the vault. Whoever may give it is told; give your person the answer's url. " +
			"You get no more than your person has. With id: open, granted (from your next call on), refused (with their note), withdrawn or expired after 7 days."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in requestAccessIn) (*mcp.CallToolResult, api.AccessRequestView, error) {
			who, err := acting(ctx, runArgs{Run: in.Run, Reason: in.Reason})
			if err != nil {
				return nil, api.AccessRequestView{}, err
			}
			p, err := caller(ctx)
			if err != nil {
				return nil, api.AccessRequestView{}, err
			}
			var out api.AccessRequestView
			if in.ID != "" {
				out, err = inputs.AccessRequest(p, in.ID)
			} else {
				out, _, err = inputs.AskAccess(ctx, p, who, in.ask())
			}
			return nil, out, accessError(err)
		})
}

// accessError says a refusal with its code, as the other tools do.
func accessError(err error) error {
	if err == nil {
		return nil
	}
	if p := api.AccessProblemOf(err); p != nil {
		return errors.New(p.Code + ": " + p.Msg)
	}
	return errors.New("upstream: the access request could not be kept or read")
}
