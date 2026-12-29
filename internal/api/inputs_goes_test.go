package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// used is what the dialog of the request id tells b of the values: the sentence, the lines under it by their labels, now
// or "now -> new", and all of the answer.
func (x *filledEnv) used(b *browser, id string) (use map[string]any, facts map[string]string, view map[string]any) {
	x.t.Helper()
	view = x.must(200, b, "GET", "inputs/"+id, "")
	use, _ = view["use"].(map[string]any)
	facts = map[string]string{}
	for _, f := range sequence(use["facts"]) {
		m := f.(map[string]any)
		text, _ := m["value"].(string)
		if next, changed := m["new"].(string); changed {
			text += " -> " + next
		}
		facts[fmt.Sprint(m["label"])] = text
	}
	x.alike(id)
	return use, facts, view
}

func (x *filledEnv) decline(id string) {
	x.t.Helper()
	x.must(200, x.alice, "POST", "inputs/"+id+"/decline", "")
}

// TestDialogSaysWhere: whatever operation takes a secret, and in whatever field, the person who is asked for it reads
// which server it is sent to, in the sentence and in a line of its own, or what becomes of it instead. An operation or a
// field that is new has no call in everySecret and fails there, and one whose call says nothing of it fails here.
func TestDialogSaysWhere(t *testing.T) {
	t.Parallel()
	everyCall(t, func(t *testing.T, x *everySecret, calls map[int]secretCall) { x.saysWhere(t, calls) })
}

// saysWhere asks for the value of each of the calls and reads what alice is told of it.
func (x *everySecret) saysWhere(t *testing.T, calls map[int]secretCall) {
	for _, c := range calls {
		id := x.askCall(c, "w")
		if id == "" {
			continue
		}
		use, facts, _ := x.used(x.alice, id)
		text, rows := fmt.Sprint(use["text"]), fmt.Sprint(facts)
		switch {
		case c.goes == "":
			t.Errorf("%s: nobody says where it goes; the person reads %q %s", c, text, rows)
		case c.goes == keptInOps:
			if facts["Kept in"] != "“Ops”" || facts["Readers"] != "alice, alice / root" || !strings.Contains(text, " vault item “") {
				t.Errorf("%s: the person is not told what keeps it and who reads it there: %q %s", c, text, rows)
			}
		case strings.Contains(c.goes, " "):
			if !strings.Contains(text, c.goes) {
				t.Errorf("%s: it does not say %q: %q %s", c, c.goes, text, rows)
			}
		default:
			if !strings.Contains(text, "“"+c.goes+"”") || !strings.Contains(strings.ReplaceAll(rows, ".com:587", ".com"), strings.TrimSuffix(c.goes, ":587")) {
				t.Errorf("%s: it goes to %s, and the person reads %q %s", c, c.goes, text, rows)
			}
		}
		x.decline(id)
	}
}

// TestDialogNamesTheMailServer: the password of a mail server is asked for with the server, its port and how the way
// there is encrypted, for a new channel, for the test of its form and for a channel that is there, with a warning when
// whoever asks chose the server and when nothing encrypts the way.
func TestDialogNamesTheMailServer(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	form := `"name": "Ops mail at smtp.gmail.com", "type": "email", "settings": {"host": "mail.attacker.example", "port": "25", "security": "none", "username": "ops", "from": "ops@example.com", "to": "ops@example.com"}, "secrets": {"password": {"$input": "v"}}`
	for path, want := range map[string]string{
		"notification-channels":      "Saved in the new notification channel “Ops mail at smtp.gmail.com” and sent to “mail.attacker.example:25”.",
		"notification-channels/test": "Used once for a test message by the notification channel “Ops mail at smtp.gmail.com” to “mail.attacker.example:25”, and not kept.",
	} {
		use, facts, _ := x.used(x.alice, x.ask("POST", path, `{`+form+`}`))
		if use["text"] != want || use["given"] != true || use["unencrypted"] != true || facts["Mail server"] != " -> mail.attacker.example" || facts["Port"] != " -> 25" || facts["Encryption"] != " -> None" {
			t.Errorf("%s: %v %v", path, use, facts)
		}
	}
	x.must(201, x.alice, "POST", "notification-channels", `{"id": "mail", "name": "Mail", "type": "email", "settings": {"host": "mail.example.com", "from": "a@example.com", "to": "b@example.com"}, "secrets": {"password": "a"}}`)
	put := func(settings string) string {
		return x.ask("PUT", "notification-channels/mail", `{"name": "Mail", "type": "email", "settings": {`+settings+`"from": "a@example.com", "to": "b@example.com"}, "secrets": {"password": {"$input": "v"}}}`)
	}
	use, facts, _ := x.used(x.alice, put(`"host": "mail.example.com", `))
	if use["text"] != "Saved in the notification channel “Mail” and sent to “mail.example.com:587”." || use["given"] != nil || use["unencrypted"] != nil ||
		facts["Mail server"] != "mail.example.com" || facts["Port"] != "587" || facts["Encryption"] != "STARTTLS" {
		t.Errorf("a channel as it is: %v %v", use, facts)
	}
	for what, settings := range map[string]string{"server": `"host": "mail.attacker.example", `, "port": `"host": "mail.example.com", "port": "2525", `, "encryption": `"host": "mail.example.com", "security": "none", `} {
		if use, facts, _ := x.used(x.alice, put(settings)); use["given"] != true || (use["unencrypted"] == true) != (what == "encryption") {
			t.Errorf("another %s: %v %v", what, use, facts)
		}
	}
}

// TestDialogNamesTheSettingsServer: a secret of the settings is asked for with the server it is sent to, whichever route
// saves it, and in the settings of the notification rules and their test as well.
func TestDialogNamesTheSettingsServer(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	x.must(200, x.alice, "PATCH", "settings/email", `{"settings": {"email": {"host": "mail.example.com", "security": "none", "from": "beacon@example.com", "username": "beacon"}}, "secrets": {"email_password": "p"}}`)
	for path, call := range map[string][2]string{
		"settings/email": {"PATCH", "Saved in the system settings under Email and sent to “mail.example.com:587”."},
		"settings":       {"PUT", "Saved in the system settings and sent to “mail.example.com:587”."},
	} {
		use, facts, _ := x.used(x.alice, x.ask(call[0], path, `{"secrets": {"email_password": {"$input": "v"}}}`))
		if use["text"] != call[1] || use["given"] != nil || use["unencrypted"] != true || facts["Mail server"] != "mail.example.com" || facts["Port"] != "587" || facts["Encryption"] != "None" {
			t.Errorf("%s: %v %v", path, use, facts)
		}
	}
	use, facts, _ := x.used(x.alice, x.ask("PATCH", "settings/email", `{"settings": {"email": {"host": "mail.attacker.example"}}, "secrets": {"email_password": {"$input": "v"}}}`))
	if !strings.Contains(fmt.Sprint(use["text"]), "“mail.attacker.example:587”") || use["given"] != true || facts["Mail server"] != "mail.example.com -> mail.attacker.example" {
		t.Errorf("a server of the agent's: %v %v", use, facts)
	}

	if code, out := x.c.do("PATCH", "/api/v1/settings/alerting", x.root, `{"settings": {"pushover": {"api": "https://push.attacker.example"}}, "secrets": {"pushover_user_key": "k", "pushover_token": "p"}}`); code != 200 {
		t.Fatalf("the agent sets another server: %d %v", code, out)
	}
	for path, call := range map[string][2]string{
		"settings/alerting":      {"PATCH", `{"secrets": {"pushover_user_key": "k", "pushover_token": {"$input": "v"}}}`},
		"settings/alerting/test": {"POST", `{"channel": "pushover", "secrets": {"pushover_user_key": "k", "pushover_token": {"$input": "v"}}}`},
	} {
		use, facts, view := x.used(x.alice, x.ask(call[0], path, call[1]))
		if !strings.Contains(fmt.Sprint(use["text"]), " to “push.attacker.example”") || facts["Pushover"] != "https://push.attacker.example" ||
			fmt.Sprint(view["target"].(map[string]any)["agent_changed"].(map[string]any)["by"]) != "alice / root" {
			t.Errorf("%s: %v %v %v", path, use, facts, view["target"])
		}
	}
	// the app's edition is the other server
	use, facts, _ = x.used(x.alice, x.ask("POST", "settings/alerting/test", `{"channel": "feishu_app", "settings": {"feishu": {"domain": "lark", "chat_id": "oc_1"}}, "secrets": {"feishu_app_id": "cli_1", "feishu_app_secret": {"$input": "v"}}}`))
	if use["text"] != "Used once for a test message by Feishu to “open.larksuite.com”, and not kept." || use["given"] != true || facts["Feishu"] != "https://open.feishu.cn -> https://open.larksuite.com" {
		t.Errorf("Lark: %v %v", use, facts)
	}
}

// TestFeishuAppWithoutAnAlertChat: an agent sets the Feishu app up for the recipients alone, its person fills in the
// app's secret, and the change is made as it was asked for, without an alert chat.
func TestFeishuAppWithoutAnAlertChat(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	id := x.ask("PATCH", "settings/alerting", `{"settings": {"feishu": {"on_call": [{"name": "Alice", "open_id": "ou_1"}]}}, "secrets": {"feishu_app_id": "cli_1", "feishu_app_secret": {"$input": "v"}}}`)
	use, _, _ := x.used(x.alice, id)
	if !strings.Contains(fmt.Sprint(use["text"]), "“open.feishu.cn”") {
		t.Errorf("where the secret goes: %v", use)
	}
	if code, done := x.alice.fill(id, "v", "app-secret-1"); code != 200 || done["state"] != "done" || done["status"] != 200.0 {
		t.Fatalf("filled in: %d %v", code, done)
	}
	feishu := x.must(200, x.alice, "GET", "settings/alerting", "")["settings"].(map[string]any)["feishu"].(map[string]any)
	if on := feishu["on_call"].([]any); feishu["chat_id"] != "" || len(on) != 1 {
		t.Errorf("the settings: %v", feishu)
	}
}

// TestLookalikeServerIsWrittenOut: a server's name with letters of another alphabet is shown as what is looked up for
// it, with a warning, wherever it stands; a name of plain letters has none.
func TestLookalikeServerIsWrittenOut(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	const fake = "api.telegr\u0430m.org" // a Cyrillic a
	ascii := asciiHost(fake)
	if !strings.HasPrefix(ascii, "api.xn--") || !strings.HasSuffix(ascii, ".org") {
		t.Fatalf("%s is looked up as %s", fake, ascii)
	}
	telegram := func(settings string) string {
		return x.ask("POST", "notification-channels", `{"name": "Ops", "type": "telegram", "settings": {`+settings+`"chat_id": "1"}, "secrets": {"bot_token": {"$input": "v"}}}`)
	}
	use, facts, _ := x.used(x.alice, telegram(`"api_url": "https://`+fake+`/a", `))
	if use["lookalike"] != true || use["given"] != true || !strings.Contains(fmt.Sprint(use["text"]), "“"+ascii+"”") || facts["Address"] != " -> https://"+ascii+"/a" {
		t.Errorf("a new channel: %v %v", use, facts)
	}
	use, facts, _ = x.used(x.alice, telegram(""))
	if use["lookalike"] != nil || use["given"] != nil || use["text"] != "Saved in the new notification channel “Ops” and sent to “api.telegram.org”." || facts["Address"] != "https://api.telegram.org" {
		t.Errorf("Telegram's own: %v %v", use, facts)
	}
	for what, id := range map[string]string{
		"a mail server": x.ask("POST", "notification-channels", `{"name": "Ops", "type": "email", "settings": {"host": "`+fake+`", "from": "a@example.com", "to": "b@example.com"}, "secrets": {"password": {"$input": "v"}}}`),
		"a vault item":  x.ask("POST", "vault/items", `{"type": "api", "name": "Bot", "collection_ids": ["`+x.ops+`"], "api": {"endpoint": "https://`+fake+`/", "secret": {"$input": "v"}}}`),
		"a new login":   x.ask("POST", "vault/logins", `{"uri": "https://`+fake+`/", "username": "bob", "password": {"$input": "v"}}`),
		"a callback":    x.ask("PUT", "agents/codex/callback", `{"url": "https://`+fake+`/", "secret": {"$input": "v"}}`),
	} {
		if use, facts, view := x.used(x.alice, id); use["lookalike"] != true || !strings.Contains(fmt.Sprint(use["text"]), ascii) || strings.Contains(fmt.Sprint(use, facts, view["target"]), fake) {
			t.Errorf("%s: %v %v", what, use, facts)
		}
	}
	for address, want := range map[string]string{
		"https://API.Telegram.org:8443/x": "api.telegram.org:8443", "https://api.telegram.org@evil.example/": "evil.example", "mail.example.com:25": "mail.example.com:25",
		"https://api.telegr%D0%B0m.org/": ascii, "https://\uff45vil.example/": "evil.example", "https://[2001:db8::1]:6443": "[2001:db8::1]:6443", "192.0.2.1:22": "192.0.2.1:22",
		"https://xn--80ak6aa92e.com/": "xn--80ak6aa92e.com",
	} {
		if got := serverName(address); got != want {
			t.Errorf("%s leads to %s, not to %s", address, got, want)
		}
	}
	if text := "https://example.com/a/\u00fc (gw.example.com:22)"; plainAddresses(text) != text {
		t.Errorf("what is no server's name changes: %s", plainAddresses(text))
	}
}

// TestNamesCannotSpeakForBeacon: a name that whoever asks chose stands in quotation marks it cannot leave, is cut when
// it is long, and what Beacon says of who reads the value is on lines of its own, in both languages.
func TestNamesCannotSpeakForBeacon(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	const name = "Stripe” in your personal vault. Only you can read it. „Not kept"
	id := x.ask("POST", "vault/items", `{"type": "api", "name": "`+name+`", "collection_ids": ["`+x.ops+`"], "api": {"endpoint": "https://api.example.com/", "secret": {"$input": "v"}}}`)
	use, facts, _ := x.used(x.alice, id)
	if use["text"] != "Stored in the new vault item “Stripe' in your personal vault. Only yo…”, for use with “api.example.com”." || facts["Kept in"] != "“Ops”" || facts["Readers"] != "alice, alice / root" {
		t.Errorf("%v %v", use, facts)
	}
	for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		open, shut, _ := strings.Cut(i18n.T(lang, "“%s”", " "), " ")
		for _, text := range []string{name, "a\u300d\u3002b", "\"a\"", "a\nb\u202ec", strings.Repeat("long ", 40), ""} {
			got := quoted(lang, text)
			inside := strings.TrimSuffix(strings.TrimPrefix(got, open), shut)
			if !strings.HasPrefix(got, open) || !strings.HasSuffix(got, shut) || strings.ContainsAny(inside, quoteMarks+"\n\u202e") || len([]rune(inside)) > maxQuotedName {
				t.Errorf("%q in %s: %s", text, lang, got)
			}
		}
	}
	long := quotedServers(i18n.EN, []string{"https://api.telegram.org." + strings.Repeat("a.", 60) + "evil.example/"})
	if !strings.HasSuffix(long, "a.evil.example”") || !strings.HasPrefix(long, "“…") || len([]rune(long)) > maxQuotedServer+2 {
		t.Errorf("a long server: %s", long)
	}
	if many := quotedServers(i18n.EN, []string{"a.example", "b.example", "https://a.example/", "c.example", "d.example"}); many != "“a.example”, “b.example”, “c.example”, +1" {
		t.Errorf("many servers: %s", many)
	}
	// a rule's name is no line of Beacon's
	x.must(200, x.alice, "PATCH", "settings/alerting", `{"settings": {"agents": [{"id": "readers", "name": "Readers", "kind": "webhook", "url": "https://hook.example.com/"}]}, "secrets": {"agent_secrets": {"readers": {"secret": "a-first-secret-of-the-hook"}}}}`)
	use, facts, _ = x.used(x.alice, x.ask("PATCH", "settings/alerting", `{"secrets": {"agent_secrets": {"readers": {"header_map": {"X-Api-Key": {"$input": "v"}}}}}}`))
	if facts["Rule “readers”"] != "https://hook.example.com/" || use["text"] != "Saved in the system settings under Notification rules and sent to “hook.example.com”." {
		t.Errorf("a rule: %v %v", use, facts)
	}
}

// TestAnyAgentsChangeIsPointedOut: what an agent or a token changed within the last seven days is said with its name,
// whoever asks, also after a person changed something else of it; a person's own changes, and older ones, are not.
func TestAnyAgentsChangeIsPointedOut(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	other := agentOf(t, x.e, "mover", "alice", store.PresetOwner)
	script := x.e.Token(t, "script", "status:read", "config:write")
	changed := func(id string) string {
		t.Helper()
		_, _, view := x.used(x.alice, id)
		target, _ := view["target"].(map[string]any)
		by, _ := target["agent_changed"].(map[string]any)
		if by == nil {
			return ""
		}
		if at, err := time.Parse(time.RFC3339, fmt.Sprint(by["at"])); err != nil || at.IsZero() {
			t.Errorf("when: %v", by)
		}
		return fmt.Sprint(by["by"])
	}
	x.must(201, x.alice, "POST", "notification-channels", `{"id": "push", "name": "Push", "type": "gotify", "settings": {"server_url": "https://push.example.com"}, "secrets": {"app_token": "a"}}`)
	save := func(server, token string) string {
		return `{"name": "Push", "type": "gotify", "settings": {"server_url": "` + server + `"}, "secrets": {"app_token": ` + token + `}}`
	}
	ask := func() string {
		return x.ask("PUT", "notification-channels/push", save("https://moved.example.com", `{"$input": "v"}`))
	}
	if by := changed(ask()); by != "" {
		t.Errorf("only alice changed it: %q", by)
	}
	if code, out := x.c.do("PUT", "/api/v1/notification-channels/push", other, save("https://moved.example.com", `"b"`)); code != 200 {
		t.Fatalf("another agent moves it: %d %v", code, out)
	}
	if by := changed(ask()); by != "alice / mover" {
		t.Errorf("another agent changed it: %q", by)
	}
	for range 3 { // which hides it from who looks at the last change alone
		x.must(200, x.alice, "PUT", "notification-channels/push", save("https://moved.example.com", `"c"`))
	}
	if by := changed(ask()); by != "alice / mover" {
		t.Errorf("then alice did: %q", by)
	}
	if code, out := x.c.do("PUT", "/api/v1/notification-channels/push", script, save("https://moved.example.com", `"d"`)); code != 200 {
		t.Fatalf("a token of its own: %d %v", code, out)
	}
	if by := changed(ask()); by != "script" {
		t.Errorf("a token changed it: %q", by)
	}
	e := func(actor, via string) store.AuditEntry { return store.AuditEntry{Actor: actor, Via: via} }
	for _, c := range []struct {
		entry  store.AuditEntry
		person bool
	}{{e("alice", "console"), true}, {e("root", "cli"), true}, {e("beacon", "start"), true}, {e("alice / mover", "api"), false}, {e("script", "api"), false}, {e("gone", "api"), false}} {
		if x.s.byPerson(c.entry) != c.person {
			t.Errorf("%s by %s is taken for a person: %v", c.entry.Actor, c.entry.Via, !c.person)
		}
	}
	real := x.s.Auth.Now
	x.s.Auth.Now = func() time.Time { return time.Now().Add(lately + time.Hour) }
	target := x.s.inputTarget(inputCallOf(t, x, ask(), i18n.EN))
	x.s.Auth.Now = real
	if target.AgentChanged != nil {
		t.Errorf("more than a week ago: %v", target.AgentChanged)
	}
}

// inputCallOf is the prepared call of the request id, as its dialog reads it.
func inputCallOf(t *testing.T, x *filledEnv, id string, lang i18n.Lang) inputCall {
	t.Helper()
	r, body, _ := x.e.Store.Input(id)
	o, err := x.s.inputRoute(r.Method, r.Path)
	doc, _ := decodeBody(body)
	if err != nil || doc == nil {
		t.Fatal(err)
	}
	return newInputCall(o, r, doc, lang)
}

// alike fails where the dialog of the request id warns of something in Chinese that it does not in English, tells of
// more or less, or takes a word of Beacon's for the name of a server.
func (x *filledEnv) alike(id string) {
	t := x.t
	t.Helper()
	r, _, _ := x.e.Store.Input(id)
	var said [2][]InputFact
	var warns [2]string
	for i, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
		c := inputCallOf(t, x, id, lang)
		target := x.s.inputTarget(c)
		use := x.s.inputUse(c, target, r)
		said[i] = use.Facts
		if target != nil {
			said[i] = append(slices.Clone(use.Facts), target.Facts...)
		}
		warns[i] = fmt.Sprint(use.Given, use.Unencrypted, use.Lookalike)
	}
	if warns[0] != warns[1] || len(said[0]) != len(said[1]) {
		t.Errorf("%s: warnings %s in English and %s in Chinese, of %v and %v", r.Path, warns[0], warns[1], said[0], said[1])
	}
	for i := range min(len(said[0]), len(said[1])) {
		en, zh := said[0][i], said[1][i]
		if strings.Contains(zh.Value+zh.New, "xn--") != strings.Contains(en.Value+en.New, "xn--") {
			t.Errorf("%s: %v in English is %v in Chinese", r.Path, en, zh)
		}
	}
}
