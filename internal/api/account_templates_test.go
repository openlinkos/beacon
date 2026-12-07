package api

import "testing"

// TestAccountTemplateRoutes checks the account templates' routes: listed by whoever reads machines,
// changed with machines:write, applied machine by machine (a token's refused for each, as only a person
// changes accounts), removed saying which machines keep the account.
func TestAccountTemplateRoutes(t *testing.T) {
	e, c, _ := bastionSetup(t)
	op := e.Token(t, "op", "status:read", "machines:ssh", "machines:write")
	reader := e.Token(t, "reader", "status:read", "machines:ssh")

	if code, _ := c.do("POST", "/api/v1/account-templates", reader, `{"name": "deploy"}`); code != 403 {
		t.Errorf("added without machines:write: %d", code)
	}
	code, out := c.do("POST", "/api/v1/account-templates", op, `{"name": "deploy", "note": "deploys"}`)
	if code != 201 || out["name"] != "deploy" || out["note"] != "deploys" {
		t.Fatalf("added: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/account-templates", op, `{"name": "deploy"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("added twice: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/account-templates/deploy", op, `{"note": "releases"}`); code != 200 || out["note"] != "releases" {
		t.Errorf("its note: %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/account-templates", reader, "")
	list, _ := out["templates"].([]any)
	if code != 200 || len(list) != 1 {
		t.Fatalf("listed: %d %v", code, out)
	}
	if ms := list[0].(map[string]any)["machines"].([]any); len(ms) != 1 || ms[0] != "web" { // web has deploy already
		t.Errorf("its machines: %v", ms)
	}

	code, out = c.do("POST", "/api/v1/account-templates/deploy/apply", op, `{"names": ["db", "web"]}`)
	results, _ := out["results"].([]any)
	if code != 200 || len(results) != 2 {
		t.Fatalf("applied: %d %v", code, out)
	}
	if db, web := results[0].(map[string]any), results[1].(map[string]any); db["code"] != "machine.forbidden" || web["ok"] != true || web["changed"] == true {
		t.Errorf("each machine: %v", results)
	}
	for path, want := range map[string]string{
		"/api/v1/account-templates/ghost/apply":  "account_template.not_found",
		"/api/v1/account-templates/deploy/apply": "bad_input",
	} {
		if code, out := c.do("POST", path, op, `{}`); out["code"] != want {
			t.Errorf("%s: %d %v", path, code, out)
		}
	}
	if code, out := c.do("POST", "/api/v1/account-templates/deploy/apply", op, `{"groups": ["nowhere"]}`); code != 404 || out["code"] != "group.not_found" {
		t.Errorf("a group that is none: %d %v", code, out)
	}

	code, out = c.do("DELETE", "/api/v1/account-templates/deploy", op, "")
	if kept, _ := out["kept"].([]any); code != 200 || len(kept) != 1 || kept[0] != "web" {
		t.Errorf("removed: %d %v", code, out)
	}
	if code, out := c.do("DELETE", "/api/v1/account-templates/deploy", op, ""); code != 404 || out["code"] != "account_template.not_found" {
		t.Errorf("removed twice: %d %v", code, out)
	}
}
