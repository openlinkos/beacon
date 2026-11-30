package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/sshgate"
)

func jsonResource(uri string, payload any) (*mcp.ReadResourceResult, error) {
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      uri,
			MIMEType: "application/json",
			Text:     string(b),
		}},
	}, nil
}

func parseTemplateSegment(uri, prefix, suffix string) (string, bool) {
	if !strings.HasPrefix(uri, prefix) || !strings.HasSuffix(uri, suffix) {
		return "", false
	}
	raw := strings.TrimSuffix(strings.TrimPrefix(uri, prefix), suffix)
	if raw == "" || strings.Contains(raw, "/") {
		return "", false
	}
	val, err := url.PathUnescape(raw)
	if err != nil || val == "" || strings.Contains(val, "/") {
		return "", false
	}
	return val, true
}

func addResources(s *mcp.Server, b *bridge.Bridge, g SSH, o options) {
	// Static live operational resources
	s.AddResource(&mcp.Resource{
		URI:         "beacon://capabilities",
		Name:        "capabilities",
		Title:       "Beacon capabilities & domain catalog",
		MIMEType:    "application/json",
		Description: "Structured six-domain operation matrix, enabled features, MCP resources/prompts and caller-scoped permissions.",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		p, err := caller(ctx)
		if err != nil {
			return nil, err
		}
		return jsonResource(req.Params.URI, api.BuildCapabilities(p, serverFeatures(b, g, o)))
	})

	s.AddResource(&mcp.Resource{
		URI:         "beacon://machines",
		Name:        "machines",
		Title:       "Enrolled machines & SSH config",
		MIMEType:    "application/json",
		Description: "Enrolled machines reachable through Beacon's SSH channel, reachability and ssh_config snippet.",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		who, err := gate(ctx, "status:read", "machines:ssh")
		if err != nil {
			return nil, err
		}
		if g.Gate == nil {
			return nil, fmt.Errorf("ssh.disabled: %w", sshgate.ErrDisabled)
		}
		list, err := g.Gate.List(who, g.Address)
		if err != nil {
			return nil, err
		}
		return jsonResource(req.Params.URI, list)
	})
	// Parameterised resource templates
	s.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "beacon://sessions/{id}",
		Name:        "session_transcript",
		Title:       "SSH session transcript",
		MIMEType:    "application/json",
		Description: "Retained evidence, transcript and indexed commands for one SSH session ID.",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		p, err := needPrincipal(ctx, "sessions:read", "machines:ssh")
		if err != nil {
			return nil, err
		}
		if g.Gate == nil {
			return nil, fmt.Errorf("ssh.disabled: %w", sshgate.ErrDisabled)
		}
		id, ok := parseTemplateSegment(req.Params.URI, "beacon://sessions/", "")
		if !ok {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		tr, err := g.Gate.SessionDetailFor(ctx, p, id)
		if err != nil {
			if errors.Is(err, sshgate.ErrNoSession) {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			return nil, err
		}
		return jsonResource(req.Params.URI, tr)
	})
}
