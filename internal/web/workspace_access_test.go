package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// The Tokens page lists API and service tokens only: an agent's tokens are on its page, and probes',
// hosts' and heartbeats' write credentials never leave the server through it.
func TestWorkspaceTokensLeaveOutEnrolments(t *testing.T) {
	e := newEnv(t, i18n.EN)
	owner := e.owner()
	for _, tc := range []struct {
		name, subject string
		scopes        []string
	}{
		{"probe-edge-1", "edge-1", []string{"probe:write"}},
		{"host-edge-1", "edge-1", []string{"host:write"}},
		{"heartbeat-nightly", "nightly", []string{"heartbeat:write"}},
	} {
		if _, _, err := e.st.CreateSubjectToken(tc.name, tc.subject, tc.scopes, time.Hour, "fixture"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := e.st.CreateToken("ci-sender", []string{"alerts:send"}, time.Hour, "fixture"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.CreateToken("old-duty", []string{"status:read", "alerts:write", "machines:ssh", "sessions:read"}, time.Hour, "fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateAgent(store.Agent{Name: "codex", Owner: "alice", Preset: "oncall"}); err != nil {
		t.Fatal(err)
	}
	_, agentToken, err := e.st.CreateAgentToken("codex", time.Hour, "alice")
	if err != nil {
		t.Fatal(err)
	}

	const root = "/console/api/v1"
	a := owner.get(root + "/tokens")
	if a.code != http.StatusOK {
		t.Fatalf("tokens: %d %s", a.code, a.body)
	}
	for _, hidden := range []string{"probe-edge-1", "host-edge-1", "heartbeat-nightly", "probe:write", "host:write", "heartbeat:write", `"name":"` + agentToken.Name + `"`} {
		if strings.Contains(a.body, hidden) {
			t.Errorf("the tokens page data names %q", hidden)
		}
	}
	var tokens struct {
		Tokens []struct {
			Name, Purpose         string
			CanConvert, CanRevoke bool
		} `json:"tokens"`
	}
	if err := json.Unmarshal([]byte(a.body), &tokens); err != nil {
		t.Fatal(err)
	}
	purpose := map[string]string{}
	for _, tok := range tokens.Tokens {
		purpose[tok.Name] = tok.Purpose
		if tok.Name == "old-duty" && (!tok.CanConvert || !tok.CanRevoke) {
			t.Errorf("an owner cannot convert or revoke %s", tok.Name)
		}
	}
	if purpose["ci-sender"] != "Sending alerts" || purpose["old-duty"] != "SSH and alerts" {
		t.Errorf("purposes: %v", purpose)
	}

	// The agent's page has its token, which its owner revokes there.
	var session struct{ CSRF string }
	if err := json.Unmarshal([]byte(owner.get(root+"/session").body), &session); err != nil {
		t.Fatal(err)
	}
	detail := owner.get(root + "/agents/codex")
	if detail.code != http.StatusOK || !strings.Contains(detail.body, `"tokens":[{"name":"`+agentToken.Name+`"`) || !strings.Contains(detail.body, `"connects":"1 token"`) {
		t.Fatalf("agent page: %d %s", detail.code, detail.body)
	}
	req := httptest.NewRequest(http.MethodDelete, root+"/agents/codex/tokens/"+agentToken.Name, nil)
	req.Header.Set("X-CSRF-Token", session.CSRF)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	for _, c := range owner.cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("revoke the agent's token: %d %s", rec.Code, rec.Body.String())
	}
	if detail := owner.get(root + "/agents/codex"); !strings.Contains(detail.body, `"tokens":[]`) {
		t.Fatal("the revoked token is still the agent's")
	}

	// People: an invitation says what it is, for whom and until when.
	owner.get("/console/people")
	if a := owner.post("/console/people/invite", url.Values{"role": {"oncall"}}); a.code != http.StatusCreated {
		t.Fatalf("invite: %d", a.code)
	}
	people := owner.get(root + "/members")
	var links struct {
		Links []struct{ KindLabel, For, Expires string } `json:"links"`
	}
	if err := json.Unmarshal([]byte(people.body), &links); err != nil || len(links.Links) != 1 {
		t.Fatalf("people: %d %s", people.code, people.body)
	}
	if l := links.Links[0]; l.KindLabel != "Invitation" || !strings.HasPrefix(l.For, "New person (") || l.Expires == "" {
		t.Errorf("invitation row: %+v", l)
	}
}

// The tokens page has two kinds: service tokens, revoked at the command line, and tokens no agent
// holds; each says the command that revokes it on the host.
func TestWorkspaceTokenKinds(t *testing.T) {
	e := newEnv(t, i18n.EN)
	owner := e.owner()
	if _, _, err := e.st.CreateToken("ci-sender", []string{"alerts:send"}, time.Hour, "cli:alice"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.CreateToken("old-duty", []string{"status:read", "alerts:write"}, time.Hour, "cli:alice"); err != nil {
		t.Fatal(err)
	}
	var tokens struct {
		Tokens []struct {
			Name, RevokeCmd    string
			Service, CanRevoke bool
		} `json:"tokens"`
	}
	if err := json.Unmarshal([]byte(owner.get("/console/api/v1/tokens").body), &tokens); err != nil || len(tokens.Tokens) != 2 {
		t.Fatalf("tokens: %v %+v", err, tokens)
	}
	for _, tok := range tokens.Tokens {
		if tok.Service != (tok.Name == "ci-sender") || tok.RevokeCmd != "beacon token revoke "+tok.Name {
			t.Errorf("token %s: %+v", tok.Name, tok)
		}
		if tok.Name == "ci-sender" && tok.CanRevoke {
			t.Error("a service token is revocable from the console")
		}
	}
}

// A person has a page of their own: an owner opens anyone's, anyone else only their own. An agent's
// permissions are named as permissions, not as a role.
func TestWorkspacePersonPage(t *testing.T) {
	e := newEnv(t, i18n.EN)
	alice := e.owner()
	bob := e.invite(alice, "bob", "oncall")
	if _, err := e.st.CreateAgent(store.Agent{Name: "bob-claude", Owner: "bob", Preset: "oncall"}); err != nil {
		t.Fatal(err)
	}
	const root = "/console/api/v1/members/"
	var page struct {
		Person struct{ Username, RoleLabel, CreatedBy string } `json:"person"`
		Agents []struct{ Name, PresetLabel string }            `json:"agents"`
	}
	a := alice.get(root + "bob")
	if err := json.Unmarshal([]byte(a.body), &page); a.code != http.StatusOK || err != nil {
		t.Fatalf("bob's page for alice: %d %s", a.code, a.body)
	}
	if page.Person.Username != "bob" || page.Person.RoleLabel != "On call" || page.Person.CreatedBy != "alice" ||
		len(page.Agents) != 1 || page.Agents[0].PresetLabel != "On-call access" {
		t.Errorf("bob's page: %+v", page)
	}
	if a := bob.get(root + "bob"); a.code != http.StatusOK {
		t.Errorf("bob's own page: %d", a.code)
	}
	for _, name := range []string{"alice", "nobody"} {
		if a := bob.get(root + name); a.code != http.StatusNotFound {
			t.Errorf("bob opens %s's page: %d", name, a.code)
		}
	}
}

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
	if session.HomeHref != "/" || session.Labels["publicHome"] != "Beacon home" {
		t.Errorf("home link without a status page: %q %q", session.HomeHref, session.Labels["publicHome"])
	}
	if _, err := e.st.CreateAgent(store.Agent{Name: "codex", Owner: "alice", Preset: "oncall"}); err != nil {
		t.Fatal(err)
	}
	var caps, agent struct{ ClaudeCmd, CodexCmd string }
	if err := json.Unmarshal([]byte(alice.get("/console/api/v1/capabilities").body), &caps); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(alice.get("/console/api/v1/agents/codex").body), &agent); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(caps.ClaudeCmd, "claude mcp add --transport http --scope user beacon ") || caps != agent {
		t.Errorf("the MCP page and the agent's page differ: %+v %+v", caps, agent)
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
