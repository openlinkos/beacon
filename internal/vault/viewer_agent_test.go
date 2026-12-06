package vault

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// An agent of any role may hold vault grants, capped by its owner's own permission: a viewer's
// read-only agent granted read on a collection where the viewer sees no secrets only uses.
func TestAgentOfAViewer(t *testing.T) {
	e := newEnv(t)
	if _, err := e.db.CreateAgent(store.Agent{Name: "carol-bot", Owner: "carol", Preset: "readonly", CreatedBy: "carol"}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := e.db.CreateAgentToken("carol-bot", time.Hour, "carol")
	if err != nil {
		t.Fatal(err)
	}
	bot, ok := e.db.Authenticate(secret)
	if !ok || !bot.Has(UseScope) {
		t.Fatalf("a viewer's agent: %v", bot.Scopes)
	}
	c := e.collection("Support", Member{Kind: MemberPerson, Name: "carol", Permission: PermViewWithoutSecrets})
	it := e.login(e.alice, "Helpdesk", c.ID)
	if _, err := e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "carol-bot", CollectionID: c.ID, Mode: ModeRead,
		Until: e.clock().Add(time.Hour)}); !errors.Is(err, ErrInput) {
		t.Fatalf("read beyond what the owner sees: %v", err)
	}
	if _, err := e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "carol-bot", CollectionID: c.ID, Mode: ModeUse,
		Until: e.clock().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	list, err := e.v.List(bot, Filter{})
	if err != nil || len(list) != 1 || list[0].Grant.Mode != ModeUse {
		t.Fatalf("list: %+v %v", list, err)
	}
	_, err = e.v.Reveal(e.ctx, bot, "mcp", it.ID, RevealInput{Reason: "x"})
	want(t, err, ErrUseOnly, "read with a use grant")
	if !strings.Contains(err.Error(), "for use only") || !strings.Contains(err.Error(), "your owner, carol, to see them") {
		t.Fatalf("the agent is told its owner sees no secrets there: %v", err)
	}
	// carol leaves the collection: her agent loses it at once
	cur, _ := e.v.Collection(e.alice, c.ID)
	if _, err := e.v.UpdateCollection(e.ctx, e.alice, "console", c.ID, CollectionInput{Revision: cur.Revision, Members: &[]Member{}}); err != nil {
		t.Fatal(err)
	}
	if list, _ := e.v.List(bot, Filter{}); len(list) != 0 {
		t.Fatalf("after its owner left: %+v", list)
	}
}

// An agent without the vault's scope is told which it needs.
func TestAgentWithoutTheScope(t *testing.T) {
	e := newEnv(t)
	if _, err := e.db.CreateAgent(store.Agent{Name: "status-bot", Owner: "alice", Preset: store.PresetCustom, Scopes: []string{"status:read"},
		CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := e.db.CreateAgentToken("status-bot", time.Hour, "alice")
	if err != nil {
		t.Fatal(err)
	}
	bot, _ := e.db.Authenticate(secret)
	_, err = e.v.List(bot, Filter{})
	want(t, err, ErrDenied, "a list without secrets:use")
	if !strings.Contains(err.Error(), "secrets:use scope") {
		t.Fatalf("the agent is not told which scope it needs: %v", err)
	}
	_, err = e.v.ItemTOTP(e.ctx, e.agent, "mcp", strings.Repeat("0", 32), "")
	want(t, err, ErrDenied, "an agent's TOTP code")
	if !strings.Contains(err.Error(), "read_secret") {
		t.Fatalf("the agent is not told how to read a code: %v", err)
	}
}
