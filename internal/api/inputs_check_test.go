package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// asked is an input request for a call whose body has one blank, v, as JSON.
func asked(method, path, body string) string {
	return `{"method": "` + method + `", "path": "` + path + `", "reason": "r", "body": ` + body + `, "inputs": [{"name": "v", "label": "Value"}]}`
}

// plainly is a request like it for a value that is no secret.
func plainly(ask string) string {
	return strings.Replace(ask, `"label": "Value"`, `"label": "Value", "secret": false`, 1)
}

// kept is everything the database keeps: what a refused or a rehearsed call may not change.
func kept(t *testing.T, e *testutil.Env) string {
	t.Helper()
	db := e.Store.Storage().Handle()
	var out strings.Builder
	for _, q := range []string{"SELECT bucket || '/' || k, v FROM kv ORDER BY bucket, k", "SELECT action, object || detail FROM audit_events ORDER BY rowid"} {
		rows, err := db.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var k string
			var v []byte
			if err := rows.Scan(&k, &v); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&out, "%q %q\n", k, v)
		}
		_ = rows.Close()
	}
	return out.String()
}

// TestInputCheckedWhenAsked: a call that no value could make succeed is refused as the agent asks for the value,
// with what is wrong with it, and nobody is asked to fill it in.
func TestInputCheckedWhenAsked(t *testing.T) {
	t.Parallel()
	e, s, c := wholeServer(t)
	e.Store.SetInputKey(twoFactorKey(t))
	root, helper := agentOf(t, e, "root", "alice", store.PresetOwner), agentOf(t, e, "helper", "alice", "operator")
	const v = `{"$input": "v"}`
	for _, x := range []struct{ path, body string }{
		{"/api/v1/notification-channels", `{"name": "Ops", "id": "ops", "type": "discord", "secrets": {"webhook_url": "https://hook.example.com/a"}}`},
		{"/api/v1/monitors", `{"id": "shop", "name": "Shop", "type": "http", "target": "https://shop.example.com/"}`},
	} {
		if code, out := c.do("POST", x.path, root, x.body); code != 201 {
			t.Fatalf("%s: %d %v", x.path, code, out)
		}
	}
	before := kept(t, e)
	for what, x := range map[string]struct {
		token, method, path, body string
		status                    int
		says                      string
	}{
		"a field left out":            {root, "POST", "notification-channels", `{"type": "telegram", "secrets": {"bot_token": ` + v + `}}`, 400, "name is required"},
		"a field that is not there":   {root, "POST", "notification-channels", `{"name": "A", "type": "telegram", "token": ` + v + `}`, 400, "there is no token; the body has"},
		"text where there is none":    {root, "POST", "notification-channels", `{"name": "A", "type": "telegram", "default": ` + v + `}`, 400, "default is true or false, and what a person fills in is text"},
		"a type there is not":         {root, "POST", "notification-channels", `{"name": "A", "type": "pigeon", "secrets": {"bot_token": ` + v + `}}`, 400, "type is one of"},
		"a setting left out":          {root, "POST", "notification-channels", `{"name": "A", "type": "telegram", "secrets": {"bot_token": ` + v + `}}`, 400, "telegram needs chat_id"},
		"a setting that is not there": {root, "POST", "notification-channels", `{"name": "A", "type": "telegram", "settings": {"chat": "1"}, "secrets": {"bot_token": ` + v + `}}`, 400, "chat"},
		"a secret among the settings": {root, "POST", "notification-channels", `{"name": "A", "type": "telegram", "settings": {"chat_id": "1", "bot_token": ` + v + `}}`, 400, "bot_token"},
		"an id that is taken":         {root, "POST", "notification-channels", `{"name": "A", "id": "ops", "type": "telegram", "settings": {"chat_id": "1"}, "secrets": {"bot_token": ` + v + `}}`, 409, "has that id"},
		"a channel that is not there": {root, "PUT", "notification-channels/none", `{"name": "A", "type": "telegram", "settings": {"chat_id": "1"}, "secrets": {"bot_token": ` + v + `}}`, 404, "no such notification channel"},
		"a monitor's type":            {root, "POST", "monitors", `{"name": "B", "type": "htp", "target": ` + v + `}`, 400, "type is one of"},
		"a monitor without a target":  {root, "POST", "monitors", `{"name": "B", "type": "redis", "database": {"password": ` + v + `}}`, 400, ""},
		"a monitor that is not there": {root, "PATCH", "monitors/none", `{"http": {"password": ` + v + `}}`, 404, "none"},
		"a version that has passed":   {root, "PATCH", "monitors/shop?if_version=99", `{"description": ` + v + `}`, 409, ""},
		"a setting of elsewhere":      {root, "PATCH", "settings/alerting", `{"secrets": {"email_password": ` + v + `}}`, 400, "not in the alerting section"},
		"settings past the agent":     {helper, "PATCH", "settings/alerting", `{"secrets": {"pushover_token": ` + v + `}}`, 403, "accounts:write"},
		"a database that is not":      {root, "PUT", "databases/orders/accounts/ro/login", `{"user": "ro", "password": ` + v + `}`, 404, ""},
		"an item that is not there":   {root, "PUT", "vault/items/none/totp", `{"totp": ` + v + `}`, 404, ""},
		"a person who is not there":   {root, "PATCH", "users/zoe", `{"email": ` + v + `}`, 404, ""},
		"a call without a body":       {root, "POST", "monitors/shop/pause", `{"a": ` + v + `}`, 400, "takes no JSON body"},
	} {
		code, out := c.do("POST", "/api/v1/inputs", x.token, asked(x.method, "/api/v1/"+x.path, x.body))
		if code != x.status || !strings.Contains(fmt.Sprint(out["error"]), x.says) {
			t.Errorf("%s: %d %v, want %d %q", what, code, out, x.status, x.says)
		}
	}
	if now := kept(t, e); now != before {
		t.Errorf("a refused request left something:\n%s", now)
	}

	// what is right is asked for, though its value may still be wrong
	for _, x := range []struct{ method, path, body string }{
		{"POST", "notification-channels", `{"name": "A", "type": "telegram", "settings": {"chat_id": "1"}, "secrets": {"bot_token": ` + v + `}}`},
		{"PUT", "notification-channels/ops", `{"name": "Ops", "type": "discord", "secrets": {"webhook_url": ` + v + `}}`},
		{"POST", "monitors", `{"name": "B", "type": "http", "target": ` + v + `}`},
		{"PATCH", "monitors/shop", `{"target": ` + v + `}`},
		{"PATCH", "settings/alerting", `{"secrets": {"pushover_token": ` + v + `, "pushover_user_key": ` + v + `}}`},
	} {
		ask := asked(x.method, "/api/v1/"+x.path, x.body)
		if strings.HasPrefix(x.path, "monitors") {
			ask = plainly(ask)
		}
		if code, out := c.do("POST", "/api/v1/inputs", root, ask); code != 201 {
			t.Errorf("%s %s: %d %v", x.method, x.path, code, out)
		}
	}
	if n := len(s.Channels.List()); n != 1 || len(s.Monitors.Config.Monitors()) != 1 {
		t.Errorf("asking made something: %d channels", n)
	}
}

// TestInputOfEveryChannel: whatever a channel's secrets have to look like, a person is asked for them, and never
// refused before they answered.
func TestInputOfEveryChannel(t *testing.T) {
	t.Parallel()
	e, _, c := wholeServer(t)
	e.Store.SetInputKey(twoFactorKey(t))
	for i, typ := range channels.Types {
		in := map[string]any{"name": typ, "type": typ}
		settings, secrets := map[string]any{}, map[string]any{}
		blank, plain := map[string]any{"$input": "v"}, map[string]any{"$input": "w"}
		for _, f := range channels.Providers[typ] {
			switch {
			case !f.Required:
			case f.Secret:
				secrets[f.Name] = blank
			case f.Kind == "choice":
				settings[f.Name] = f.Choices[0]
			case f.Kind == "url": // where the secret goes, which no person is asked for
				settings[f.Name] = "https://provider.example.com"
			default:
				settings[f.Name] = plain
			}
		}
		switch typ { // what the fields that are not marked required say between them
		case "slack":
			secrets["webhook_url"] = blank
		case "zulip":
			settings["recipients"] = plain
		case "apprise_api":
			secrets["config_key"] = blank
		}
		if len(settings)+len(secrets) == 0 {
			continue
		}
		in["settings"], in["secrets"] = settings, secrets
		body, _ := json.Marshal(in)
		token := agentOf(t, e, fmt.Sprintf("root-%d", i), "alice", store.PresetOwner) // each may have a few requests open
		var fields []string
		for name, secret := range map[string]string{"v": "true", "w": "false"} {
			if strings.Contains(string(body), `{"$input":"`+name+`"}`) {
				fields = append(fields, `{"name": "`+name+`", "label": "Value", "secret": `+secret+`}`)
			}
		}
		ask := `{"method": "POST", "path": "/api/v1/notification-channels", "reason": "r", "body": ` + string(body) + `, "inputs": [` + strings.Join(fields, ", ") + `]}`
		if code, out := c.do("POST", "/api/v1/inputs", token, ask); code != 201 {
			t.Errorf("%s: %d %v: %s", typ, code, out, body)
		}
	}
}

// TestRehearsalsChangeNothing: a rehearsal of each rehearsed route is answered as the call is and changes nothing;
// the call itself then does.
func TestRehearsalsChangeNothing(t *testing.T) {
	t.Parallel()
	e, s, c := wholeServer(t)
	token := agentOf(t, e, "root", "alice", store.PresetOwner)
	p, _ := e.Store.Authenticate(token)
	calls := []struct{ route, path, body string }{
		{"POST /api/v1/notification-channels", "notification-channels", `{"name": "Ops", "id": "ops", "type": "discord", "secrets": {"webhook_url": "https://hook.example.com/a"}, "apply_to_all": true}`},
		{"PUT /api/v1/notification-channels/{id}", "notification-channels/ops", `{"name": "Ops chat", "type": "discord", "secrets": {"webhook_url": "https://hook.example.com/b"}}`},
		{"POST /api/v1/monitors", "monitors", `{"id": "nightly", "name": "Nightly", "type": "push"}`},
		{"PUT /api/v1/monitors/{id}", "monitors/nightly", `{"name": "Nightly job", "type": "push", "tags": [{"name": "team"}]}`},
		{"PATCH /api/v1/monitors/{id}", "monitors/nightly", `{"description": "The backup"}`},
		{"PUT /api/v1/config/docker_hosts/{name}", "config/docker_hosts/builder", `{"address": "tcp://docker.example.com:2375"}`},
		{"PATCH /api/v1/settings/{section}", "settings/alerting", `{"secrets": {"pushover_token": "a-token", "pushover_user_key": "a-key"}}`},
	}
	seen := map[string]bool{}
	for _, x := range calls {
		seen[x.route] = true
		method, _, _ := strings.Cut(x.route, " ")
		before, told := kept(t, e), len(e.Bot.Texts)
		a, err := s.Call(store.Rehearsal(t.Context()), Call{Method: method, Path: "/api/v1/" + x.path, Body: []byte(x.body), As: &p, Via: store.ViaInput})
		if err != nil || a.Status >= 300 {
			t.Fatalf("%s: %d %s %v", x.route, a.Status, a.Body, err)
		}
		if now := kept(t, e); now != before || len(e.Bot.Texts) != told {
			t.Errorf("a rehearsal of %s changed something:\n%s", x.route, now)
		}
		if code, out := c.do(method, "/api/v1/"+x.path, token, x.body); code >= 300 || kept(t, e) == before {
			t.Errorf("%s: %d %v", x.route, code, out)
		}
	}
	for route := range rehearsed {
		if !seen[route] {
			t.Errorf("%s is rehearsed and not tried here", route)
		}
	}
}

// TestOpenAPIChannelTypes keeps the types of notification channel the description lists in step with those there are.
func TestOpenAPIChannelTypes(t *testing.T) {
	t.Parallel()
	_, s, _ := wholeServer(t)
	op, err := s.Operation("POST", "/api/v1/notification-channels")
	if err != nil {
		t.Fatal(err)
	}
	fields, _ := op.Body.(map[string]any)["properties"].(map[string]any)
	listed, _ := fields["type"].(map[string]any)
	if got, want := fmt.Sprint(listed["enum"]), fmt.Sprint(channels.Types); got != want {
		t.Errorf("the description lists %s, and there are %s", got, want)
	}
}
