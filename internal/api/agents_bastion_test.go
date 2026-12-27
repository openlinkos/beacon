package api

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// TestAgentsAdministerTheBastion: over REST an agent administers the bastion as its preset and its owner's role
// allow: rules, critical machines, kept logins, saved jobs, who reaches a machine. The same requests are
// refused to an agent without the scope and to one whose owner has it not, and no answer shows a login.
func TestAgentsAdministerTheBastion(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	people(t, e) // alice is an owner, bob on call
	key, err := secrets.DeriveAEAD(bytes.Repeat([]byte{9}, 32), "beacon/machine-logins/v1")
	if err != nil {
		t.Fatal(err)
	}
	e.Store.SetMachineLoginKey(key)
	admin := agentToken(t, e, "admin", "alice", store.PresetOwner, store.AllAccess())
	reader := agentToken(t, e, "reader", "alice", "readonly", store.AllAccess())
	bobs := agentToken(t, e, "bobs", "bob", store.PresetOwner, store.AllAccess())
	const secret = "pa55-Wd-for-orders"

	var rule, job string
	for _, step := range []struct {
		name, method, path, body string
		code                     int
		keep                     *string // the id of what it made
	}{
		{"adds a rule", "POST", "/access-rules", `{"name": "web for bob", "subjects": [{"kind": "person", "name": "bob"}], "machines": {"names": ["web"]}}`, 201, &rule},
		{"changes a rule", "PATCH", "/access-rules/RULE", `{"enabled": false}`, 200, nil},
		{"asks what another reaches", "GET", "/access?subject=user:bob", "", 200, nil},
		{"removes a rule", "DELETE", "/access-rules/RULE", "", 204, nil},
		{"asks who reaches a machine", "GET", "/machines/web/access", "", 200, nil},
		{"marks a machine critical", "PATCH", "/machines/web", `{"critical": true}`, 200, nil},
		{"gives a machine another account", "PATCH", "/machines/web", `{"accounts": [{"name": "deploy"}, {"name": "ops"}]}`, 200, nil},
		{"adds a database", "POST", "/databases", `{"name": "orders", "engine": "postgres", "address": "db.example.com", "accounts": [{"name": "ro"}]}`, 201, nil},
		{"keeps its login", "PUT", "/databases/orders/accounts/ro/login", `{"user": "orders_ro", "password": "` + secret + `"}`, 200, nil},
		{"saves a job", "POST", "/job-schedules", `{"name": "Restart nginx", "command": "systemctl restart nginx", "machines": ["web"], "every": 30}`, 201, &job},
		{"switches a job off", "PATCH", "/job-schedules/JOB", `{"enabled": false}`, 200, nil},
		{"removes a job", "DELETE", "/job-schedules/JOB", "", 204, nil},
	} {
		path := "/api/v1" + strings.NewReplacer("RULE", rule, "JOB", job).Replace(step.path)
		for who, tok := range map[string]string{"an agent without the scope": reader, "an agent whose owner has it not": bobs} {
			// what anyone may read, and bob's own agent runs jobs as bob does
			if step.name == "asks who reaches a machine" || who != "an agent without the scope" && strings.HasSuffix(step.name, " a job") {
				continue
			}
			if code, out := c.do(step.method, path, tok, step.body); code != 403 && code != 404 {
				t.Errorf("%s %s: %d %v", who, step.name, code, out)
			}
		}
		code, out := c.do(step.method, path, admin, step.body)
		if code != step.code {
			t.Fatalf("an agent %s: %d %s", step.name, code, out)
		}
		if strings.Contains(fmt.Sprint(out), secret) {
			t.Errorf("the answer to %s shows the login: %v", step.name, out)
		}
		if step.keep != nil {
			*step.keep = asString(out["id"])
		}
	}
	did := 0
	for _, a := range e.Store.AuditLog(200) {
		if strings.Contains(a.Detail, secret) || strings.Contains(a.Detail, "orders_ro") {
			t.Errorf("the operation log shows the login: %+v", a)
		}
		if a.Actor == "alice / admin" {
			did++
		}
		if strings.HasSuffix(a.Actor, "/ reader") || strings.HasSuffix(a.Actor, "/ bobs") {
			t.Errorf("a refused agent did something: %+v", a)
		}
	}
	if did < 9 {
		t.Errorf("the operation log has %d of what the agent did", did)
	}

	// what is done in a browser stays a person's
	for path, method := range map[string]string{
		"/machines/web/favourite":                 "PUT",
		"/shared-sessions":                        "GET",
		"/connection-tokens":                      "GET",
		"/machines/web/terminal":                  "GET",
		"/kubernetes/clusters/prod/proxy/version": "GET",
	} {
		if code, out := c.do(method, "/api/v1"+path, admin, ""); code != 403 || out["code"] != "auth.person_required" {
			t.Errorf("an agent, %s %s: %d %v", method, path, code, out)
		}
	}
}
