package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
)

// WithSettings enables the system settings MCP tools backed by m.
func WithSettings(m *config.Manager) Option {
	return func(o *options) { o.settings = m }
}

type enrollIn struct {
	Kind    string `json:"kind" jsonschema:"probe, host, heartbeat or rules"`
	Subject string `json:"subject" jsonschema:"the location id, host name, heartbeat sender name or rules identifier"`
	Rotate  bool   `json:"rotate,omitempty" jsonschema:"replace an already-enrolled subject's token"`
}

type rulesTokenOut struct {
	RulesToken string `json:"rules_token"`
}

func addSettingsTools(s *mcp.Server, b *bridge.Bridge, m *config.Manager) {
	read := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: t(false)}
	acts := &mcp.ToolAnnotations{DestructiveHint: t(true), OpenWorldHint: t(false)}

	registerTool(s, &mcp.Tool{
		Name:         "get_settings",
		Title:        "Get system settings",
		Annotations:  read,
		OutputSchema: object,
		Description:  "Read runtime system settings and redacted secret flags. Delegated agents are refused.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, config.SettingsView, error) {
		p, err := needPrincipal(ctx, "config:write", "accounts:write")
		if err != nil {
			return nil, config.SettingsView{}, err
		}
		if p.Agent != "" {
			return nil, config.SettingsView{}, errors.New("delegated agents cannot read system settings")
		}
		if m == nil {
			return nil, config.SettingsView{}, errors.New("system settings are unavailable on this instance")
		}
		return nil, m.View(), nil
	})

	registerTool(s, &mcp.Tool{
		Name:         "update_settings",
		Title:        "Update system settings",
		Annotations:  acts,
		OutputSchema: object,
		Description:  "Validate, persist and hot-reload runtime system settings and encrypted secrets. Requires accounts:write and config:write from a person or standalone admin credential.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in config.SettingsInput) (*mcp.CallToolResult, config.SettingsView, error) {
		p, err := needPrincipal(ctx, "accounts:write")
		if err != nil {
			return nil, config.SettingsView{}, err
		}
		if p.Agent != "" || !p.Has("config:write") {
			return nil, config.SettingsView{}, errors.New("updating system settings requires accounts:write and config:write on a non-agent credential")
		}
		if m == nil {
			return nil, config.SettingsView{}, errors.New("system settings are unavailable on this instance")
		}
		who := bridge.ActorOf(p, "mcp")
		_, view, err := m.Update(ctx, who.Name, "mcp", in)
		if err != nil {
			return nil, config.SettingsView{}, err
		}
		if b != nil {
			b.AnnounceSettingsChange(ctx, who, view.Version)
		}
		return nil, view, nil
	})

	registerTool(s, &mcp.Tool{
		Name:        "rotate_rules_token",
		Title:       "Rotate rule engine token",
		Annotations: acts,
		Description: "Rotate the rule engine gateway token and return the new secret once. Delegated agents are refused.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, rulesTokenOut, error) {
		p, err := needPrincipal(ctx, "accounts:write")
		if err != nil {
			return nil, rulesTokenOut{}, err
		}
		if p.Agent != "" {
			return nil, rulesTokenOut{}, errors.New("delegated agents cannot rotate the rule engine token")
		}
		if m == nil {
			return nil, rulesTokenOut{}, errors.New("system settings are unavailable on this instance")
		}
		who := bridge.ActorOf(p, "mcp")
		tok, err := m.RotateRulesToken(ctx, who.Name, "mcp")
		if err != nil {
			return nil, rulesTokenOut{}, err
		}
		if b != nil {
			b.AnnounceRulesTokenRotated(ctx, who)
		}
		return nil, rulesTokenOut{RulesToken: tok}, nil
	})
}

func addEnrollTool(s *mcp.Server, b *bridge.Bridge) {
	registerTool(s, &mcp.Tool{
		Name:        "enroll_node",
		Title:       "Enroll a gateway node",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: t(false), OpenWorldHint: t(false)},
		Description: "Issue or rotate a subject-bound gateway token for a probe location, host, heartbeat sender or rule engine. Requires machines:write and config:write on a person or standalone credential.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in enrollIn) (*mcp.CallToolResult, bridge.EnrolledNode, error) {
		p, err := needPrincipal(ctx, "machines:write")
		if err != nil {
			return nil, bridge.EnrolledNode{}, err
		}
		if p.Agent != "" || !p.Has("config:write") {
			return nil, bridge.EnrolledNode{}, errors.New("enrolling gateway nodes requires machines:write and config:write on a non-agent credential")
		}
		out, err := b.EnrollNode(ctx, bridge.ActorOf(p, "mcp"), in.Kind, in.Subject, in.Rotate)
		return nil, out, err
	})
}
