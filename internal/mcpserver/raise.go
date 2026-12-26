package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/bridge"
)

type raiseIn struct {
	Name     string            `json:"name" jsonschema:"what kind of thing it is, one word such as UnusualCommands; the same name with the same machine and labels is the same alert"`
	Severity string            `json:"severity,omitempty" jsonschema:"critical, warning (the default) or info: it decides who is told and how"`
	Summary  string            `json:"summary,omitempty" jsonschema:"what is wrong, in one line of at most 300 characters; required unless resolved"`
	Details  string            `json:"details,omitempty" jsonschema:"what you saw and where to look, at most 2000 characters; no secrets"`
	Machine  string            `json:"machine,omitempty" jsonschema:"the machine it is about, by its name"`
	Labels   map[string]string `json:"labels,omitempty" jsonschema:"more labels to group and route it by, at most 20"`
	For      string            `json:"for,omitempty" jsonschema:"how long it stands unless you end it, from 1m to 7d; default 4h"`
	Resolved bool              `json:"resolved,omitempty" jsonschema:"end the alert you raised under this name, on this machine and with these labels where you give them; with the owner role, anyone's where you raised none"`
	runArgs
}

func addRaiseTool(s *mcp.Server, b *bridge.Bridge) {
	registerTool(s, &mcp.Tool{Name: "raise_alert", Title: "Raise an alert",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(false), IdempotentHint: true, OpenWorldHint: t(false)},
		Description: "Tell the people who handle alerts of something you found that no monitor watches. The alert goes the way of every alert: grouped, silenced, sent by the notification rules to the recipients, and escalated when it is critical and nobody takes it. " +
			"It is recorded as raised by you. Raised again under the same name, machine and labels it stays one alert and takes the new text, severity and end. " +
			"It ends after for, or when you send resolved: true with the same name. alert_id is its group: people are told, and get_alert and add_note take it, within the routing's group_wait (30 seconds by default)."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in raiseIn) (*mcp.CallToolResult, bridge.Raised, error) {
			who, err := acting(ctx, in.runArgs, "alerts:write", "alerts:raise")
			if err != nil {
				return nil, bridge.Raised{}, err
			}
			out, err := b.RaiseAlert(ctx, who, bridge.RaiseInput{Name: in.Name, Severity: in.Severity, Summary: in.Summary, Details: in.Details,
				Machine: in.Machine, Labels: in.Labels, For: in.For, Resolved: in.Resolved})
			switch {
			case errors.Is(err, bridge.ErrNotRaised):
				err = fmt.Errorf("alert.not_raised: %w", err)
			case errors.Is(err, bridge.ErrRaisedFull):
				err = fmt.Errorf("alert.sender_full: %w", err)
			}
			return nil, out, err
		})
}
