package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

func TestMCPVaultTools(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	code, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	account, err := e.Store.Join(code, "alice", "Alice", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	owner, _ := e.Store.AccountPrincipal("alice")
	sessionID, _, err := e.Store.CreateAccountSession(account, time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	owner = owner.InConsoleSession(sessionID)
	if _, err := e.Store.CreateAgent(store.Agent{Name: "duty-agent", Owner: "alice", Preset: store.PresetCustom,
		Scopes: []string{"status:read", vault.UseScope}, CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	token, _, err := e.Store.CreateAgentToken("duty-agent", time.Hour, "alice")
	if err != nil {
		t.Fatal(err)
	}
	const secret = "fixture-credential-api"
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/plain")
		switch cookie := r.Header.Get("Cookie"); {
		case r.URL.Path == "/v1/session" && string(sent) == `{"key":"`+secret+`"}` && r.Header.Get("Authorization") == "":
			w.Header().Set("Set-Cookie", "session=s1")
			_, _ = w.Write([]byte("signed in"))
			return
		case r.URL.Path == "/v1/orders" && cookie == "session=s1" && r.Header.Get("Authorization") == "":
			_, _ = w.Write([]byte("3 orders"))
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1/me" {
			_, _ = w.Write([]byte("you sent " + secret))
			return
		}
		_, _ = w.Write([]byte("this is " + r.URL.Path))
	}))
	t.Cleanup(target.Close)
	uri, _ := url.Parse(target.URL)
	v, err := vault.Open(bytes.Repeat([]byte{0x42}, 32), vault.Deps{Store: e.Store, AnchorDir: t.TempDir(), AllowedHosts: []string{uri.Host},
		RootCAs: target.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	name, ep, sec := "Team API", target.URL+"/v1", secret
	coll, err := v.CreateCollection(ctx, owner, "console", vault.CollectionInput{Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	item, err := v.CreateItem(ctx, owner, "console", vault.ItemInput{Type: vault.TypeAPI, Name: &name, CollectionIDs: &[]string{coll.ID},
		Content: vault.Content{API: &vault.API{Endpoint: &ep, Secret: &sec, Methods: []string{"POST"}}}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, &api.Auth{Store: e.Store}, slog.Default(), WithVault(v, true)))
	t.Cleanup(srv.Close)
	session := connect(t, srv.URL, token)
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		if strings.Contains(tool.Name, "secret") || strings.Contains(tool.Name, "credential") || strings.Contains(tool.Name, "vault") {
			names = append(names, tool.Name)
		}
	}
	if strings.Join(names, ",") != "delete_secret,list_secrets,read_secret,save_secret,use_secret" {
		t.Fatalf("vault tools: %v", names)
	}
	in := map[string]any{"id": item.ID, "path": "/status"}
	answer, ungranted := call(t, session, "use_secret", in)
	if !answer.IsError || !strings.Contains(ungranted, "vault.not_found: ") || !strings.Contains(ungranted, "list_secrets") {
		t.Fatalf("an ungranted agent could use the secret, or is not told how to get it: %s", ungranted)
	}
	if _, none := call(t, session, "use_secret", map[string]any{"id": strings.Repeat("0", 32)}); none != ungranted {
		t.Fatalf("an item that is not there is told apart from one not granted: %s", none)
	}
	g, err := v.CreateGrant(ctx, owner, "console", vault.GrantInput{Agent: "duty-agent", ItemID: item.ID, Mode: vault.ModeUse, Until: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if answer, text := call(t, session, "list_secrets", map[string]any{}); answer.IsError || !strings.Contains(text, item.ID) || strings.Contains(text, secret) {
		t.Fatalf("list: %v %s", answer.IsError, text)
	}
	if answer, text := call(t, session, "use_secret", in); answer.IsError || !strings.Contains(text, "200") || !strings.Contains(text, "this is /v1/status") {
		t.Fatalf("use: %v %s", answer.IsError, text)
	}
	if answer, text := call(t, session, "use_secret", map[string]any{"id": item.ID, "path": "/status", "run": "not a run"}); !answer.IsError || !strings.Contains(text, "bad_input: run is") {
		t.Fatalf("a run that is none: %s", text)
	}
	if answer, text := call(t, session, "use_secret", map[string]any{"id": item.ID, "path": "/status", "run": "alert-1/delivery-1", "reason": "is it up"}); answer.IsError {
		t.Fatal(text)
	}
	uses, err := e.Store.AuditWhere(events.Filter{ActionPrefix: "vault.item.use", Limit: 10})
	if err != nil || len(uses) != 4 { // each use, and what it was answered
		t.Fatalf("%d entries of two uses: %v", len(uses), err)
	}
	for _, u := range uses {
		if want := u.Seq > uses[0].Seq-2; (u.Run == "alert-1/delivery-1" && u.Reason == "is it up") != want {
			t.Errorf("an entry's run and reason: %+v", u)
		}
	}
	// in the body where the agent marks it, as an object and as its text; the answer is a session to go on with
	for _, body := range []any{map[string]any{"key": map[string]any{"$secret": "secret"}}, `{"key": {"$secret": "secret"}}`} {
		if answer, text := call(t, session, "use_secret", map[string]any{"id": item.ID, "method": "POST", "path": "/session", "body": body}); answer.IsError ||
			!strings.Contains(text, "signed in") || !strings.Contains(text, `"set_cookie":["session=s1"]`) || strings.Contains(text, secret) {
			t.Fatalf("a sign-in: %v %s", answer.IsError, text)
		}
	}
	if answer, text := call(t, session, "use_secret", map[string]any{"id": item.ID, "path": "/orders", "headers": map[string]any{"Cookie": "session=s1"}, "without_secret": true}); answer.IsError ||
		!strings.Contains(text, "3 orders") {
		t.Fatalf("with the session: %v %s", answer.IsError, text)
	}
	// a service that says the secret back
	if answer, text := call(t, session, "use_secret", map[string]any{"id": item.ID, "path": "/me"}); answer.IsError || strings.Contains(text, "you sent") ||
		!strings.Contains(text, `"note":"the answer held the secret, so only its status is given`) {
		t.Fatalf("an answer with the secret: %v %s", answer.IsError, text)
	}
	if answer, text := call(t, session, "use_secret", in); !answer.IsError || !strings.Contains(text, "secret.reflected: ") {
		t.Fatalf("after an answer with the secret: %v %s", answer.IsError, text)
	}
	if answer, text := call(t, session, "read_secret", map[string]any{"id": item.ID, "reason": "check"}); !answer.IsError ||
		!strings.Contains(text, "vault.use_only: this item is granted to you for use only: use_secret") || !strings.Contains(text, "needs a read grant") {
		t.Fatalf("a use grant let the agent read, or it is not told what it may do: %s", text)
	}
	if err := v.RevokeGrant(ctx, owner, "console", g.ID); err != nil {
		t.Fatal(err)
	}
	if answer, _ := call(t, session, "use_secret", in); !answer.IsError {
		t.Fatal("the same MCP session could use a revoked grant")
	}
	if _, err := v.CreateGrant(ctx, owner, "console", vault.GrantInput{Agent: "duty-agent", CollectionID: coll.ID, Mode: vault.ModeRead, Until: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if answer, text := call(t, session, "read_secret", map[string]any{"id": item.ID, "reason": "rotate the key"}); answer.IsError || !strings.Contains(text, secret) {
		t.Fatalf("read: %v %s", answer.IsError, text)
	}
}

// TestMCPSecretWrites: save_secret and delete_secret do what an agent's grant allows and its owner may do
// themselves, and no answer, a refusal among them, has a secret.
func TestMCPSecretWrites(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	ctx := context.Background()
	code, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	account, err := e.Store.Join(code, "alice", "", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	sessionID, _, err := e.Store.CreateAccountSession(account, time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	alice, _ := e.Store.AccountPrincipal("alice")
	alice = alice.InConsoleSession(sessionID)
	invited, _, err := e.Store.CreateInvitation("oncall", "", store.LinkMaker{Name: "cli:root", Key: store.LinkCLI})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.Join(invited, "bob", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(bytes.Repeat([]byte{0x42}, 32), vault.Deps{Store: e.Store, AnchorDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, &api.Auth{Store: e.Store}, slog.Default(), WithVault(v, true)))
	t.Cleanup(srv.Close)
	agent := func(name, owner string) *mcp.ClientSession {
		if _, err := e.Store.CreateAgent(store.Agent{Name: name, Owner: owner, Preset: "readonly"}); err != nil {
			t.Fatal(err)
		}
		token, _, err := e.Store.CreateAgentToken(name, time.Hour, owner)
		if err != nil {
			t.Fatal(err)
		}
		return connect(t, srv.URL, token)
	}
	alices, bobs := agent("alices-agent", "alice"), agent("bobs-agent", "bob")
	name := "Ops"
	coll, err := v.CreateCollection(ctx, alice, "console", vault.CollectionInput{Name: &name,
		Members: &[]vault.Member{{Kind: vault.MemberPerson, Name: "bob", Permission: vault.PermEdit}}})
	if err != nil {
		t.Fatal(err)
	}
	grant := func(agent, collection, mode string) {
		t.Helper()
		if _, err := v.CreateGrant(ctx, alice, "console", vault.GrantInput{Agent: agent, CollectionID: collection, Personal: collection == "", Mode: mode,
			Until: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	// the last as a number, in digits and as %v writes it: so long that no time, count or id has it by chance
	secrets := []string{"Hunter-22-x", "Tr0ub4dor-33", "86753090004417", "8.6753090004417e+13"}
	// tool calls a tool, sees that it answers no secret, and that it is refused with code, or not ("").
	tool := func(s *mcp.ClientSession, name string, args map[string]any, code string) vault.Item {
		t.Helper()
		answer, text := call(t, s, name, args)
		for _, secret := range secrets {
			if strings.Contains(text, secret) {
				t.Errorf("%s answers a secret: %s", name, text)
			}
		}
		if answer.IsError != (code != "") || code != "" && !strings.Contains(text, code+": ") {
			t.Fatalf("%s: %s, want %q", name, text, code)
		}
		var it vault.Item
		if b, _ := json.Marshal(answer.StructuredContent); code == "" && json.Unmarshal(b, &it) != nil {
			t.Fatalf("%s: %s", name, text)
		}
		return it
	}
	db := map[string]any{"type": "login", "name": "DB", "collection_ids": []string{coll.ID}, "login": map[string]any{"username": "app", "password": secrets[0]}}

	// without a grant, or with one that reads
	tool(bobs, "save_secret", db, "vault.denied")
	grant("bobs-agent", coll.ID, vault.ModeRead)
	tool(bobs, "save_secret", db, "vault.denied")
	// with edit: added, changed at the revision read, moved to the trash
	grant("bobs-agent", coll.ID, vault.ModeEdit)
	made := tool(bobs, "save_secret", db, "")
	if made.CreatedBy != "bob / bobs-agent" || made.Revision != 1 || made.Permission != vault.PermEdit || made.Content != nil {
		t.Fatalf("made: %+v", made)
	}
	change := map[string]any{"id": made.ID, "login": map[string]any{"password": secrets[1]}}
	tool(bobs, "save_secret", change, "bad_input")
	change["if_version"] = 7
	tool(bobs, "save_secret", change, "vault.conflict")
	change["if_version"] = made.Revision
	if changed := tool(bobs, "save_secret", change, ""); changed.Revision != 2 || changed.Name != "DB" || changed.Summary.Username != "app" {
		t.Fatalf("changed: %+v", changed)
	}
	got, err := v.Reveal(ctx, alice, "console", made.ID, vault.RevealInput{})
	if err != nil || *got.Login.Password != secrets[1] || len(got.PasswordHistory) != 1 || got.PasswordHistory[0].Password != secrets[0] {
		t.Fatalf("what is kept: %+v %v", got, err)
	}
	tool(bobs, "save_secret", map[string]any{"if_version": 2, "type": "note", "name": "No id"}, "bad_input")

	// a key Beacon makes, and an API credential
	if key := tool(bobs, "save_secret", map[string]any{"type": "ssh_key", "name": "Deploy", "generate_key": true, "collection_ids": []string{coll.ID}}, ""); key.Summary.Fingerprint == "" {
		t.Fatalf("a generated key: %+v", key)
	}
	service := tool(bobs, "save_secret", map[string]any{"type": "api", "name": "Status", "collection_ids": []string{coll.ID},
		"api": map[string]any{"endpoint": "https://api.example.com/v1", "secret": secrets[0]}}, "")
	if service.Summary.Endpoint != "https://api.example.com/v1" || !service.Summary.HasPassword {
		t.Fatalf("an API credential: %+v", service)
	}

	// arguments of the wrong shape are refused by their names, never quoted
	for field, args := range map[string]map[string]any{
		"login.password": {"type": "login", "name": "DB", "login": map[string]any{"password": 86753090004417}},
		"login":          {"type": "login", "name": "DB", "login": `{"password": "Hunter-22-x"}`},
		"passwd":         {"type": "login", "name": "DB", "login": map[string]any{"passwd": secrets[0]}},
	} {
		tool(bobs, "save_secret", args, "bad_input")
		if _, text := call(t, bobs, "save_secret", args); !strings.Contains(text, field) {
			t.Errorf("the refusal does not name %s: %s", field, text)
		}
	}

	// the owner's personal vault, by a grant of its own
	mine := map[string]any{"type": "note", "name": "Mine", "notes": "n"}
	tool(alices, "save_secret", mine, "vault.denied")
	grant("alices-agent", "", vault.ModeEdit)
	if it := tool(alices, "save_secret", mine, ""); it.Owner != "alice" || it.CreatedBy != "alice / alices-agent" {
		t.Fatalf("mine: %+v", it)
	}

	// never beyond the owner: bob may only view now, and his agent's edit grant with him
	members, revision := []vault.Member{{Kind: vault.MemberPerson, Name: "bob", Permission: vault.PermView}}, coll.Revision
	if _, err := v.UpdateCollection(ctx, alice, "console", coll.ID, vault.CollectionInput{Members: &members, Revision: revision}); err != nil {
		t.Fatal(err)
	}
	change["if_version"] = 2
	tool(bobs, "save_secret", db, "vault.denied")
	tool(bobs, "save_secret", change, "vault.denied")
	tool(bobs, "delete_secret", map[string]any{"id": made.ID}, "vault.denied")
	if it, err := v.Get(alice, made.ID); err != nil || it.Revision != 2 || !it.DeletedAt.IsZero() {
		t.Fatalf("a refused change changed the item: %+v %v", it, err)
	}

	// bob may edit again: his agent moves it to the trash, and one that may only read does not
	members[0].Permission = vault.PermEdit
	if _, err := v.UpdateCollection(ctx, alice, "console", coll.ID, vault.CollectionInput{Members: &members, Revision: revision + 1}); err != nil {
		t.Fatal(err)
	}
	tool(alices, "delete_secret", map[string]any{"id": made.ID}, "vault.not_found")
	grant("alices-agent", coll.ID, vault.ModeRead)
	tool(alices, "delete_secret", map[string]any{"id": made.ID}, "vault.denied")
	if gone := tool(bobs, "delete_secret", map[string]any{"id": made.ID}, ""); gone.DeletedAt.IsZero() || gone.DeletedBy != "bob / bobs-agent" {
		t.Fatalf("in the trash: %+v", gone)
	}
	if _, text := call(t, bobs, "list_secrets", map[string]any{}); strings.Contains(text, made.ID) {
		t.Fatalf("the item is still listed: %s", text)
	}
	recorded := map[string]bool{}
	for _, a := range e.Store.AuditLog(100) {
		if a.Actor == "bob / bobs-agent" && a.Via == "mcp" && a.Target == made.ID {
			recorded[a.Action] = true
		}
	}
	if !recorded["vault.item.create"] || !recorded["vault.item.update"] || !recorded["vault.item.trash"] {
		t.Errorf("the operation log: %v", recorded)
	}
}

// TestAReflectedSecretIsResumedOverTheAPI: once a service said the secret back, every agent that may only use the item is
// refused and hears who can resume it; one that may manage it does so with call_api, as the console's button does.
func TestAReflectedSecretIsResumedOverTheAPI(t *testing.T) {
	t.Parallel()
	const secret = "fixture-credential-api"
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		if r.URL.Path == "/me" {
			_, _ = w.Write([]byte("you sent " + secret))
			return
		}
		_, _ = w.Write([]byte("fine"))
	}))
	t.Cleanup(target.Close)
	e, rest, url, _ := wholeMCPWith(t, vault.Deps{AllowedHosts: []string{strings.TrimPrefix(target.URL, "https://")},
		RootCAs: target.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs})
	alice, _ := e.Store.AccountPrincipal("alice")
	account, _ := e.Store.Account("alice")
	sessionID, _, err := e.Store.CreateAccountSession(account, time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	alice = alice.InConsoleSession(sessionID)
	name, ep, sec := "Team API", target.URL, secret
	item, err := rest.Vault.CreateItem(t.Context(), alice, "console", vault.ItemInput{Type: vault.TypeAPI, Name: &name, Content: vault.Content{API: &vault.API{Endpoint: &ep, Secret: &sec}}})
	if err != nil {
		t.Fatal(err)
	}
	sessions := map[string]*mcp.ClientSession{}
	for agent, mode := range map[string]string{"first": vault.ModeUse, "second": vault.ModeUse, "manager": vault.ModeManage} {
		sessions[agent] = connect(t, url+"/mcp", newAgent(t, e, agent, "operator"))
		if _, err := rest.Vault.CreateGrant(t.Context(), alice, "console", vault.GrantInput{Agent: agent, ItemID: item.ID, Mode: mode, Until: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	use := func(agent, path string) (bool, string) {
		t.Helper()
		res, text := call(t, sessions[agent], "use_secret", args{"id": item.ID, "path": path})
		return !res.IsError, text
	}
	resume := func(agent string) (called, bool, string) {
		t.Helper()
		return callAPIWith(t, sessions[agent], args{"method": "POST", "path": "/api/v1/vault/items/" + item.ID + "/use/resume"})
	}
	if ok, text := use("first", "/me"); !ok || !strings.Contains(text, "the answer held the secret") {
		t.Fatalf("the first: %s", text)
	}
	for _, agent := range []string{"first", "second"} {
		if ok, text := use(agent, "/x"); ok || !strings.Contains(text, "secret.reflected: ") || !strings.Contains(text, "your owner, alice, ") ||
			!strings.Contains(text, "/api/v1/vault/items/"+item.ID+"/use/resume") {
			t.Errorf("%s goes on: %s", agent, text)
		}
		if out, failed, text := resume(agent); out.Status != http.StatusForbidden && !failed || !strings.Contains(text, "vault.denied") {
			t.Errorf("%s resumes it: %s", agent, text)
		}
	}
	if ok, text := use("manager", "/x"); !ok || !strings.Contains(text, "fine") {
		t.Errorf("one that may read it: %s", text)
	}
	if out, failed, text := resume("manager"); failed || out.Status != http.StatusOK || strings.Contains(text, "use_suspended_at") || strings.Contains(text, secret) {
		t.Errorf("resumed: %s", text)
	}
	for _, agent := range []string{"first", "second"} {
		if ok, text := use(agent, "/x"); !ok || !strings.Contains(text, "fine") {
			t.Errorf("%s, once it is resumed: %s", agent, text)
		}
	}
	for _, entry := range e.Store.AuditLog(20) {
		if entry.Action == "vault.item.use_resumed" {
			if entry.Actor != "alice / manager" || entry.Target != item.ID {
				t.Errorf("recorded: %+v", entry)
			}
			return
		}
	}
	t.Error("it is not on record")
}
