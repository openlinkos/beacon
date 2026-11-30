package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Until a status page is published the console's link to the public site is Beacon's home page, and
// every way to connect a client shows the same commands.
func TestWorkspacePublicHomeAndConnectCommands(t *testing.T) {
	e := newEnv(t, i18n.EN)
	alice := e.owner()
	var session struct {
		HomeHref string            `json:"homeHref"`
		Labels   map[string]string `json:"labels"`
	}
	if err := json.Unmarshal([]byte(alice.get("/console/api/v1/session").body), &session); err != nil {
		t.Fatal(err)
	}
	if session.HomeHref != "/" || session.Labels["backHome"] != "Beacon home" {
		t.Errorf("home link without a status page: %q %q", session.HomeHref, session.Labels["backHome"])
	}
	if _, err := e.st.CreateAgent(store.Agent{Name: "codex", Owner: "alice", Preset: "oncall"}); err != nil {
		t.Fatal(err)
	}
	var caps struct{ ClaudeCmd, CodexCmd string }
	if err := json.Unmarshal([]byte(alice.get("/console/api/v1/capabilities").body), &caps); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(caps.ClaudeCmd, "claude mcp add --transport http --scope user beacon ") {
		t.Errorf("the MCP page's command: %+v", caps)
	}
	if landing := e.browser().get("/"); !strings.Contains(landing.body, caps.ClaudeCmd) || !strings.Contains(landing.body, caps.CodexCmd) {
		t.Error("the landing page shows other commands")
	}

	s := newStatusEnv(t)
	label, href := s.srv.publicHome()
	if label != "Public status" || href != "https://uptime.example.com/" {
		t.Errorf("home link with a status page: %q %q", label, href)
	}
}
