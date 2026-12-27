package api

import (
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

func TestGroupRoutes(t *testing.T) {
	t.Parallel()
	e, c := setup(t)
	agent := people(t, e) // alice (owner), bob (on call) and bob's agent codex
	admin := e.Token(t, "admin-script", "status:read", "accounts:write")
	reader := e.Token(t, "reader", "status:read")

	if code, out := c.do("GET", "/api/v1/groups", reader, ""); code != 200 || out["groups"] == nil {
		t.Fatalf("listing with status:read: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/groups", reader, `{"name":"ops"}`); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("making a group with status:read: %d %v", code, out)
	}
	// An agent never manages people, whatever its owner may do.
	if code, out := c.do("POST", "/api/v1/groups", agent, `{"name":"ops"}`); code != 403 {
		t.Errorf("an agent making a group: %d %v", code, out)
	}
	for body, want := range map[string]string{
		`{"name":"Ops Team"}`:                 "bad_input",
		`{"name":"ops","members":["nobody"]}`: "group.member_unknown",
	} {
		if code, out := c.do("POST", "/api/v1/groups", admin, body); out["code"] != want {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	code, out := c.do("POST", "/api/v1/groups", admin, `{"name":"ops","description":"On call for the edge","members":["bob","alice"]}`)
	if code != 201 || out["name"] != "ops" || len(out["members"].([]any)) != 2 || out["created_by"] != "admin-script" {
		t.Fatalf("making ops: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/groups", admin, `{"name":"ops"}`); code != 409 || out["code"] != "group.exists" {
		t.Errorf("a taken name: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/groups/ops", reader, ""); code != 200 || out["description"] != "On call for the edge" {
		t.Errorf("reading ops: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/groups/none", reader, ""); code != 404 || out["code"] != "group.not_found" {
		t.Errorf("a group that is not there: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/groups/ops/members/bob", admin, ""); code != 200 || len(out["members"].([]any)) != 1 {
		t.Errorf("taking bob out: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/groups/ops/members/bob", admin, ""); code != 404 || out["code"] != "group.not_member" {
		t.Errorf("taking bob out again: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/groups/ops/members", admin, `{"usernames":["bob"]}`); code != 200 || len(out["members"].([]any)) != 2 {
		t.Errorf("adding bob back: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/groups/ops", admin, `{"description":"Edge on call","members":["alice"]}`); code != 200 || out["description"] != "Edge on call" ||
		len(out["members"].([]any)) != 1 || out["updated_by"] != "admin-script" {
		t.Errorf("changing ops: %d %v", code, out)
	}
	if got := e.Store.UserGroupsOf("alice"); !slices.Equal(got, []string{"ops"}) {
		t.Errorf("alice's groups: %v", got)
	}
	if code, out := c.do("DELETE", "/api/v1/groups/ops", admin, ""); code != 200 || out["ok"] != true {
		t.Errorf("deleting ops: %d %v", code, out)
	}

	// Every change is audited and echoed to the chat.
	entries, _, err := e.Store.AuditQuery(store.AuditFilter{Actor: "admin-script", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, en := range entries {
		actions = append(actions, en.Action)
	}
	for _, want := range []string{"group_create", "group_member_remove", "group_member_add", "group_update", "group_delete"} {
		if !slices.Contains(actions, want) {
			t.Errorf("no %s in the audit log: %v", want, actions)
		}
	}
	echoed := strings.Join(e.Bot.Texts, "\n")
	if !strings.Contains(echoed, "admin-script created the group ops") || !strings.Contains(echoed, "admin-script deleted the group ops") {
		t.Errorf("the chat was not told: %s", echoed)
	}
}
