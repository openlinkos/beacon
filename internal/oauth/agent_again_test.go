package oauth_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// TestCodeOfAnAgentMadeAgain: a code is for the agent the person allowed, not for another made under its
// name before the client exchanges it.
func TestCodeOfAnAgentMadeAgain(t *testing.T) {
	b := start(t)
	redirect := "http://127.0.0.1:41000/callback"
	_, reg := register(t, b, `{"redirect_uris": ["`+redirect+`"], "client_name": "Client"}`)
	client := reg["client_id"].(string)
	verifier := strings.Repeat("v", 50)
	br := b.browser()
	br.signIn("bob")
	to, _ := br.consent("/oauth/authorize?"+authorizeQuery(client, redirect, "s", challenge(verifier), "").Encode(), url.Values{"agent": {"helper"}})
	code := to.Query().Get("code")
	if code == "" {
		t.Fatalf("no code: %s", to)
	}
	agents := b.env.Store.Agents("")
	if len(agents) != 1 {
		t.Fatalf("agents: %+v", agents)
	}
	name := agents[0].Name
	if err := b.env.Store.DeleteAgent(name); err != nil {
		t.Fatal(err)
	}
	if _, err := b.env.Store.CreateAgent(store.Agent{Name: name, Owner: "alice", Preset: "operator", CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	res, err := http.PostForm(b.url+"/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {client},
		"redirect_uri": {redirect}, "code_verifier": {verifier}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("bob's client has a token for alice's agent: %s", res.Status)
	}
}
