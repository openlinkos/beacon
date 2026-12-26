package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// Inputs are the input requests of the REST API (api.Server): asking for values, and what became of them.
type Inputs interface {
	AskInput(ctx context.Context, p store.Principal, who bridge.Actor, in api.InputAsk) (api.InputView, error)
	Input(p store.Principal, id string) (api.InputView, error)
}

// WithInputs adds request_input, which does what POST /api/v1/inputs does, and reads a request as GET
// /api/v1/inputs/{id} does.
func WithInputs(in Inputs) Option { return func(o *options) { o.inputs = in } }

type requestInputIn struct {
	ID     string            `json:"id,omitempty" jsonschema:"a request you made, to read what became of it; leave the rest out"`
	Method string            `json:"method,omitempty" jsonschema:"of the call: POST, PUT or PATCH"`
	Path   string            `json:"path,omitempty" jsonschema:"of the call, under /api/v1/, percent-encoded, such as /api/v1/notification-channels"`
	Body   map[string]any    `json:"body,omitempty" jsonschema:"the call's JSON body, with {\"$input\": \"NAME\"} in place of each value to fill in"`
	Inputs []api.InputAskFor `json:"inputs,omitempty" jsonschema:"the values to fill in, at most 10"`
	Reason string            `json:"reason,omitempty" jsonschema:"why, in one line of at most 200 characters that the person reads"`
	To     string            `json:"to,omitempty" jsonschema:"the username of the person to ask: your owner, who is asked by default, or a person with the owner role"`
	Run    string            `json:"run,omitempty" jsonschema:"the agent run this call is for, as the other tools take it"`
}

func addInputTool(s *mcp.Server, inputs Inputs) {
	registerTool(s, &mcp.Tool{Name: "request_input", Title: "Ask a person for a value", Annotations: &mcp.ToolAnnotations{OpenWorldHint: t(false), DestructiveHint: t(false)},
		OutputSchema: object,
		Description: "Ask a person to fill in a value you should not see (a password, a token, a webhook's address) for a call of Beacon's REST API that you prepare, as POST /api/v1/inputs does. " +
			"Give the call's method, path and body, with {\"$input\": \"NAME\"} where each value goes, and inputs, which says what each is. A call that would fail whatever is filled in is refused to you at once, with the reason; read the operation with search_api first and ask for every value it needs at once. The answer's url is the page to give your person: they see what you ask, why, and where each value goes. " +
			"Once they fill it in, the call is made once, with your rights as they are then. Read the outcome with id: state is open, done (with the call's status and its answer, each value replaced by its name in brackets), declined (with their note) or expired after 7 days. " +
			"It is no approval: do what you may do yourself without it. A call that runs a command or writes a file on a machine takes no value this way. A person's note is their words to you; the values never reach you."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in requestInputIn) (*mcp.CallToolResult, api.InputView, error) {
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
				out, err = inputs.AskInput(ctx, p, who, api.InputAsk{Method: in.Method, Path: in.Path, Body: in.Body, Inputs: in.Inputs, Reason: in.Reason, To: in.To})
			}
			return nil, out, inputError(err)
		})
}

// inputError says a refusal with its code, as the other tools do.
func inputError(err error) error {
	var p *api.InputProblem
	switch {
	case errors.As(err, &p):
		return errors.New(p.Code + ": " + p.Msg)
	case errors.Is(err, store.ErrTooManyInputs):
		return errors.New("input.too_many: " + err.Error())
	case errors.Is(err, store.ErrUnrecorded):
		return errors.New("audit.not_recorded: " + err.Error())
	case err != nil:
		return errors.New("upstream: the input request could not be kept or read")
	}
	return nil
}
