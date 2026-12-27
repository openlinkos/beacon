package api

import (
	"context"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

func TestAgentReadRoutes(t *testing.T) {
	t.Parallel()
	e, c := setup(t)
	people(t, e)
	cli := bridge.Actor{Name: "cli:root", Via: "cli"}
	created, err := e.Bridge.CreateAgent(context.Background(), cli, bridge.AgentInput{
		Name: "oncall-bot", Owner: "alice", Preset: "oncall", Machines: store.NamedAccess("edge-1"), TTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Standalone admin can list and inspect agents; delegated agent cannot.
	admin := e.Token(t, "admin", "status:read", "accounts:write")
	code, out := c.do("GET", "/api/v1/agents", created.Secret, "")
	if code != http.StatusForbidden || out["code"] != "auth.scope" {
		t.Fatalf("delegated agent listing agents: %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/agents/oncall-bot", created.Secret, "")
	if code != http.StatusForbidden || out["code"] != "auth.scope" {
		t.Fatalf("delegated agent reading agent: %d %v", code, out)
	}

	code, out = c.do("GET", "/api/v1/agents?owner=alice", admin, "")
	agents, _ := out["agents"].([]any)
	if code != http.StatusOK || len(agents) != 1 {
		t.Fatalf("admin list agents: %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/agents/oncall-bot", admin, "")
	if code != http.StatusOK || out["name"] != "oncall-bot" || out["owner"] != "alice" {
		t.Fatalf("admin get agent: %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/agents/missing", admin, "")
	if code != http.StatusNotFound || out["code"] != "agent.not_found" {
		t.Fatalf("missing agent: %d %v", code, out)
	}

	// machines:ssh alone can inspect /api/v1/ssh status.
	sshOnly := e.Token(t, "ssh-only", "machines:ssh")
	code, out = c.do("GET", "/api/v1/ssh", sshOnly, "")
	if code != http.StatusOK || out["enabled"] != false {
		t.Fatalf("ssh-only status: %d %v", code, out)
	}
}

func TestOpenAPIAllOperationsTagged(t *testing.T) {
	t.Parallel()
	var doc struct {
		Tags []struct {
			Name string `yaml:"name"`
		} `yaml:"tags"`
		Paths map[string]map[string]struct {
			Tags []string `yaml:"tags"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(openAPI, &doc); err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, tag := range doc.Tags {
		known[tag.Name] = true
	}
	if len(known) != 6 {
		t.Fatalf("expected 6 top-level domain tags, got %d", len(known))
	}
	for path, methods := range doc.Paths {
		for method, op := range methods {
			if len(op.Tags) == 0 {
				t.Errorf("%s %s has no domain tag", strings.ToUpper(method), path)
				continue
			}
			for _, tag := range op.Tags {
				if !known[tag] {
					t.Errorf("%s %s uses undeclared tag %q", strings.ToUpper(method), path, tag)
				}
			}
		}
	}
}

// TestToolsInStep: the console's MCP and API pages list the tools of the registry, no more and no
// fewer, each with the registry's REST route, and every route is one the API serves.
func TestToolsInStep(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("../../frontend/src/areas/platform/connect.tsx")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]string{}
	for _, m := range regexp.MustCompile(`(?:name: |machine\()'([a-z_]+)', (?:rest: )?'([A-Z]+ /api/v1/[^']*)'`).FindAllStringSubmatch(string(b), -1) {
		listed[m[1]] = m[2]
	}
	served := map[string]bool{}
	for _, r := range slices.Concat(Routes, PublicRoutes) {
		served[r] = true
	}
	for name, tool := range tools {
		if listed[name] != tool.rest {
			t.Errorf("%s: the console lists %q, the registry %q", name, listed[name], tool.rest)
		}
		if !served[tool.rest] {
			t.Errorf("%s: %s is not a route the API serves", name, tool.rest)
		}
		if ToolMeta(name) == nil {
			t.Errorf("ToolMeta(%q) returned nil", name)
		}
	}
	for name := range listed {
		if _, ok := tools[name]; !ok {
			t.Errorf("the console lists %s, which is not in the registry", name)
		}
	}
}
