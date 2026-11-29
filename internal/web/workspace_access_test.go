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
