package channels

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/bridge"
)

// request is what a provider's server was sent.
type request struct {
	method, path, query string
	header              http.Header
	body                []byte
}

func (r request) json(t *testing.T) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(r.body, &v); err != nil {
		t.Fatalf("%s %s: the body is not JSON: %v: %s", r.method, r.path, err, r.body)
	}
	return v
}

func (r request) form(t *testing.T) url.Values {
	t.Helper()
	if ct := r.header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
		t.Errorf("%s: Content-Type %q, want a form", r.path, ct)
	}
	v, err := url.ParseQuery(string(r.body))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// provider is a stand-in for a provider's server: it keeps what it is sent and answers with status and
// reply.
type provider struct {
	mu       sync.Mutex
	requests []request
	status   int
	reply    string
}

func newProvider(t *testing.T) (*provider, *httptest.Server) {
	p := &provider{status: http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.requests = append(p.requests, request{method: req.Method, path: req.URL.EscapedPath(), query: req.URL.RawQuery, header: req.Header.Clone(), body: b})
		w.WriteHeader(p.status)
		_, _ = io.WriteString(w, p.reply)
	}))
	t.Cleanup(srv.Close)
	return p, srv
}

func (p *provider) take() []request {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.requests
	p.requests = nil
	return out
}

// pointAt sends the services whose address is not a setting to base, their EU regions to base/eu.
func pointAt(t *testing.T, base string) {
	saved := apiURLs
	apiURLs = map[string]string{}
	for k := range saved {
		apiURLs[k] = base
		if strings.HasSuffix(k, ".eu") {
			apiURLs[k] = base + "/eu"
		}
	}
	t.Cleanup(func() { apiURLs = saved })
}

var sampleFiring = Message{Event: "firing", Title: "[Firing] Shop is down", Text: "Critical · timeout", Severity: "critical", Alert: "a1b2c3d4e5f6",
	Episode: "0011223344556677", Monitor: "shop", Service: "shop", Reason: "timeout", URL: "https://beacon.example.com/alerts/a1b2c3d4e5f6",
	At: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC), Delivery: "d1"}

const sampleKey = "beacon-a1b2c3d4e5f6-0011223344556677"

func want(t *testing.T, what string, got, wanted any) {
	t.Helper()
	if !jsonEqual(got, wanted) {
		t.Errorf("%s: %v, want %v", what, got, wanted)
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// Each kind sends what its service's documentation asks for: the method, the path, the headers and
// the body's fields.
func TestProvidersSend(t *testing.T) {
	p, srv := newProvider(t)
	pointAt(t, srv.URL)
	for _, c := range []struct {
		typ      string
		settings map[string]string
		secrets  map[string]string
		reply    string
		status   int
		check    func(t *testing.T, r request)
	}{
		{typ: "google_chat", secrets: map[string]string{"webhook_url": srv.URL + "/v1/spaces/AAA/messages?key=k1&token=t0ken"},
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/v1/spaces/AAA/messages")
				want(t, "query", r.query, "key=k1&token=t0ken")
				want(t, "Content-Type", r.header.Get("Content-Type"), "application/json; charset=UTF-8")
				want(t, "text", r.json(t)["text"], "[Firing] Shop is down\nCritical · timeout\n"+sampleFiring.URL)
			}},
		{typ: "mattermost", settings: map[string]string{"channel": "town-square", "username": "beacon"},
			secrets: map[string]string{"webhook_url": srv.URL + "/hooks/xyz"}, reply: "ok",
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/hooks/xyz")
				b := r.json(t)
				want(t, "text", b["text"], "[Firing] Shop is down\nCritical · timeout\n"+sampleFiring.URL)
				want(t, "channel", b["channel"], "town-square")
				want(t, "username", b["username"], "beacon")
			}},
		{typ: "rocket_chat", secrets: map[string]string{"webhook_url": srv.URL + "/hooks/id1/tok1"}, reply: `{"success":true}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/hooks/id1/tok1")
				want(t, "text", r.json(t)["text"], "[Firing] Shop is down\nCritical · timeout\n"+sampleFiring.URL)
			}},
		{typ: "pagerduty", secrets: map[string]string{"routing_key": "R0UT1NG"}, status: http.StatusAccepted,
			reply: `{"status":"success","message":"Event processed","dedup_key":"x"}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/v2/enqueue")
				want(t, "Content-Type", r.header.Get("Content-Type"), "application/json")
				b := r.json(t)
				want(t, "routing_key", b["routing_key"], "R0UT1NG")
				want(t, "event_action", b["event_action"], "trigger")
				want(t, "dedup_key", b["dedup_key"], sampleKey)
				want(t, "client_url", b["client_url"], sampleFiring.URL)
				pl, _ := b["payload"].(map[string]any)
				want(t, "summary", pl["summary"], "[Firing] Shop is down")
				want(t, "severity", pl["severity"], "critical")
				want(t, "source", pl["source"], "shop")
				want(t, "timestamp", pl["timestamp"], "2026-12-01T08:00:00Z")
			}},
		{typ: "pagerduty", settings: map[string]string{"region": "eu"}, secrets: map[string]string{"routing_key": "R0UT1NG"}, status: http.StatusAccepted,
			check: func(t *testing.T, r request) { want(t, "EU path", r.path, "/eu/v2/enqueue") }},
		{typ: "opsgenie", secrets: map[string]string{"api_key": "g3n1e"}, status: http.StatusAccepted, reply: `{"result":"Request will be processed"}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/v2/alerts")
				want(t, "Authorization", r.header.Get("Authorization"), "GenieKey g3n1e")
				b := r.json(t)
				want(t, "message", b["message"], "[Firing] Shop is down")
				want(t, "alias", b["alias"], sampleKey)
				want(t, "priority", b["priority"], "P1")
				want(t, "description", b["description"], "Critical · timeout\n"+sampleFiring.URL)
				want(t, "entity", b["entity"], "shop")
			}},
		{typ: "opsgenie", settings: map[string]string{"region": "eu"}, secrets: map[string]string{"api_key": "g3n1e"}, status: http.StatusAccepted,
			check: func(t *testing.T, r request) { want(t, "EU path", r.path, "/eu/v2/alerts") }},
		{typ: "signal", settings: map[string]string{"server_url": srv.URL + "/", "number": "+15550000001", "recipients": "+15550000002, group.abc"},
			status: http.StatusCreated,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/v2/send")
				b := r.json(t)
				want(t, "number", b["number"], "+15550000001")
				want(t, "recipients", b["recipients"], []string{"+15550000002", "group.abc"})
				want(t, "message", b["message"], "[Firing] Shop is down\nCritical · timeout\n"+sampleFiring.URL)
			}},
		{typ: "pushbullet", secrets: map[string]string{"access_token": "o.pb"},
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/v2/pushes")
				want(t, "Access-Token", r.header.Get("Access-Token"), "o.pb")
				b := r.json(t)
				want(t, "type", b["type"], "link")
				want(t, "title", b["title"], "[Firing] Shop is down")
				want(t, "body", b["body"], "Critical · timeout")
				want(t, "url", b["url"], sampleFiring.URL)
			}},
		{typ: "twilio", settings: map[string]string{"account_sid": "AC123", "from": "+15550000001", "to": "+15550000002"},
			secrets: map[string]string{"auth_token": "tw1l1o"}, status: http.StatusCreated,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/2010-04-01/Accounts/AC123/Messages.json")
				want(t, "Authorization", r.header.Get("Authorization"), "Basic "+base64.StdEncoding.EncodeToString([]byte("AC123:tw1l1o")))
				f := r.form(t)
				want(t, "To", f.Get("To"), "+15550000002")
				want(t, "From", f.Get("From"), "+15550000001")
				want(t, "Body", f.Get("Body"), "[Firing] Shop is down\nCritical · timeout\n"+sampleFiring.URL)
			}},
		{typ: "serverchan", secrets: map[string]string{"send_key": "SCT123abc"}, reply: `{"code":0,"message":"","data":{"pushid":"1"}}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/SCT123abc.send")
				f := r.form(t)
				want(t, "title", f.Get("title"), "[Firing] Shop is down")
				want(t, "desp", f.Get("desp"), "Critical · timeout\n\n"+sampleFiring.URL)
			}},
		{typ: "pushplus", secrets: map[string]string{"token": "pp-t0ken"}, reply: `{"code":200,"msg":"ok","data":"1"}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/send")
				b := r.json(t)
				want(t, "token", b["token"], "pp-t0ken")
				want(t, "title", b["title"], "[Firing] Shop is down")
				want(t, "content", b["content"], "Critical · timeout\n"+sampleFiring.URL)
				want(t, "template", b["template"], "txt")
			}},
		{typ: "pushdeer", settings: map[string]string{"server_url": srv.URL + "/pd"}, secrets: map[string]string{"push_key": "PDU1"},
			reply: `{"code":0,"content":{"result":["{\"counts\":1,\"logs\":[],\"success\":\"ok\"}"]}}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/pd/message/push")
				f := r.form(t)
				want(t, "pushkey", f.Get("pushkey"), "PDU1")
				want(t, "text", f.Get("text"), "[Firing] Shop is down")
				want(t, "desp", f.Get("desp"), "Critical · timeout\n\n"+sampleFiring.URL)
				want(t, "type", f.Get("type"), "markdown")
			}},
		{typ: "home_assistant", settings: map[string]string{"server_url": srv.URL, "service": "notify.mobile_app_phone"},
			secrets: map[string]string{"access_token": "ha-t0ken"}, reply: `[]`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/api/services/notify/mobile_app_phone")
				want(t, "Authorization", r.header.Get("Authorization"), "Bearer ha-t0ken")
				b := r.json(t)
				want(t, "title", b["title"], "[Firing] Shop is down")
				want(t, "message", b["message"], "Critical · timeout\n"+sampleFiring.URL)
			}},
		{typ: "splunk_oncall", secrets: map[string]string{"rest_url": srv.URL + "/integrations/generic/20131114/alert/api1/routing1"},
			reply: `{"result":"success","entity_id":"x"}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/integrations/generic/20131114/alert/api1/routing1")
				b := r.json(t)
				want(t, "message_type", b["message_type"], "CRITICAL")
				want(t, "entity_id", b["entity_id"], sampleKey)
				want(t, "entity_display_name", b["entity_display_name"], "[Firing] Shop is down")
				want(t, "state_message", b["state_message"], "Critical · timeout\n"+sampleFiring.URL)
				want(t, "state_start_time", b["state_start_time"], sampleFiring.At.Unix())
				want(t, "monitoring_tool", b["monitoring_tool"], "Beacon")
			}},
		{typ: "line", settings: map[string]string{"to": "U0123456789abcdef0123456789abcdef"}, secrets: map[string]string{"channel_access_token": "l1ne"},
			reply: `{"sentMessages":[{"id":"1"}]}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/v2/bot/message/push")
				want(t, "Authorization", r.header.Get("Authorization"), "Bearer l1ne")
				b := r.json(t)
				want(t, "to", b["to"], "U0123456789abcdef0123456789abcdef")
				want(t, "messages", b["messages"], []map[string]string{{"type": "text", "text": "[Firing] Shop is down\nCritical · timeout\n" + sampleFiring.URL}})
			}},
		// Lark, Feishu's international edition, has the same custom bot: a feishu channel takes its webhook
		{typ: "feishu", secrets: map[string]string{"webhook_url": srv.URL + "/open-apis/bot/v2/hook/abc", "sign_secret": "l4rk"},
			reply: `{"code":0,"data":{},"msg":"success"}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/open-apis/bot/v2/hook/abc")
				b := r.json(t)
				ts := strconv.FormatInt(sampleFiring.At.Unix(), 10)
				mac := hmac.New(sha256.New, []byte(ts+"\nl4rk"))
				want(t, "timestamp", b["timestamp"], ts)
				want(t, "sign", b["sign"], base64.StdEncoding.EncodeToString(mac.Sum(nil)))
				want(t, "msg_type", b["msg_type"], "text")
			}},
		{typ: "zulip", settings: map[string]string{"site_url": srv.URL + "/", "bot_email": "beacon-bot@example.com", "channel": "ops"},
			secrets: map[string]string{"api_key": "zul1p"}, reply: `{"result":"success","msg":"","id":42}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/api/v1/messages")
				want(t, "Authorization", r.header.Get("Authorization"), "Basic "+base64.StdEncoding.EncodeToString([]byte("beacon-bot@example.com:zul1p")))
				f := r.form(t)
				want(t, "type", f.Get("type"), "stream")
				want(t, "to", f.Get("to"), `"ops"`)
				want(t, "topic", f.Get("topic"), "shop") // the monitor's, when none is set
				want(t, "content", f.Get("content"), "[Firing] Shop is down\nCritical · timeout\n"+sampleFiring.URL)
			}},
		{typ: "zulip", settings: map[string]string{"site_url": srv.URL, "bot_email": "beacon-bot@example.com", "recipients": "alice@example.com, bob@example.com"},
			secrets: map[string]string{"api_key": "zul1p"}, reply: `{"result":"success","msg":"","id":43}`,
			check: func(t *testing.T, r request) {
				f := r.form(t)
				want(t, "type", f.Get("type"), "direct")
				want(t, "to", f.Get("to"), `["alice@example.com","bob@example.com"]`)
				want(t, "topic", f.Has("topic"), false)
			}},
		{typ: "webex", settings: map[string]string{"room_id": "Y2lzY29zcGFyazovL3VzL1JPT00vYWJj"}, secrets: map[string]string{"bot_token": "w3bex"},
			reply: `{"id":"m1"}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/v1/messages")
				want(t, "Authorization", r.header.Get("Authorization"), "Bearer w3bex")
				b := r.json(t)
				want(t, "roomId", b["roomId"], "Y2lzY29zcGFyazovL3VzL1JPT00vYWJj")
				want(t, "text", b["text"], "[Firing] Shop is down\nCritical · timeout\n"+sampleFiring.URL)
			}},
		{typ: "flock", secrets: map[string]string{"webhook_url": srv.URL + "/hooks/sendMessage/abc-123"},
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/hooks/sendMessage/abc-123")
				want(t, "Content-Type", r.header.Get("Content-Type"), "application/json")
				want(t, "text", r.json(t)["text"], "[Firing] Shop is down\nCritical · timeout\n"+sampleFiring.URL)
			}},
		{typ: "kook", settings: map[string]string{"channel_id": "1234567890"}, secrets: map[string]string{"bot_token": "k00k"},
			reply: `{"code":0,"message":"ok","data":{"msg_id":"x"}}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/api/v3/message/create")
				want(t, "Authorization", r.header.Get("Authorization"), "Bot k00k")
				b := r.json(t)
				want(t, "type", b["type"], 1)
				want(t, "target_id", b["target_id"], "1234567890")
				want(t, "content", b["content"], "[Firing] Shop is down\nCritical · timeout\n"+sampleFiring.URL)
			}},
		{typ: "pushsafer", settings: map[string]string{"device": "52|65"}, secrets: map[string]string{"private_key": "ps4fer"},
			reply: `{"status":1,"success":"message transmitted","available":10,"message_ids":"1:52"}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/api")
				f := r.form(t)
				want(t, "k", f.Get("k"), "ps4fer")
				want(t, "d", f.Get("d"), "52|65")
				want(t, "t", f.Get("t"), "[Firing] Shop is down")
				want(t, "m", f.Get("m"), "Critical · timeout")
				want(t, "u", f.Get("u"), sampleFiring.URL)
			}},
		{typ: "gorush", settings: map[string]string{"server_url": srv.URL + "/gorush", "device_tokens": "tok1, tok2", "platform": "android"},
			reply: `{"counts":2,"logs":[],"success":"ok"}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/gorush/api/push")
				ns, _ := r.json(t)["notifications"].([]any)
				if len(ns) != 1 {
					t.Fatalf("notifications: %v", ns)
				}
				n, _ := ns[0].(map[string]any)
				want(t, "tokens", n["tokens"], []string{"tok1", "tok2"})
				want(t, "platform", n["platform"], 2)
				want(t, "title", n["title"], "[Firing] Shop is down")
				want(t, "message", n["message"], "Critical · timeout\n"+sampleFiring.URL)
				want(t, "priority", n["priority"], "high")
				if _, ok := n["topic"]; ok {
					t.Error("gorush: no topic was set")
				}
			}},
		{typ: "threema", settings: map[string]string{"from": "*beacon1", "to": "abcd1234"}, secrets: map[string]string{"secret": "thr33ma"},
			reply: "0a1b2c3d4e5f6071",
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/send_simple")
				f := r.form(t)
				want(t, "from", f.Get("from"), "*BEACON1")
				want(t, "to", f.Get("to"), "ABCD1234")
				want(t, "secret", f.Get("secret"), "thr33ma")
				want(t, "text", f.Get("text"), "[Firing] Shop is down\nCritical · timeout\n"+sampleFiring.URL)
			}},
		{typ: "grafana_oncall", secrets: map[string]string{"webhook_url": srv.URL + "/integrations/v1/formatted_webhook/abc/"}, reply: "Ok.",
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/integrations/v1/formatted_webhook/abc/")
				b := r.json(t)
				want(t, "alert_uid", b["alert_uid"], sampleKey)
				want(t, "title", b["title"], "[Firing] Shop is down")
				want(t, "state", b["state"], "alerting")
				want(t, "message", b["message"], "Critical · timeout\n"+sampleFiring.URL)
				want(t, "link_to_upstream_details", b["link_to_upstream_details"], sampleFiring.URL)
			}},
		{typ: "goalert", secrets: map[string]string{"integration_url": srv.URL + "/api/v2/generic/incoming?token=g0alert"}, status: http.StatusNoContent,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/api/v2/generic/incoming")
				want(t, "query", r.query, "token=g0alert")
				want(t, "Content-Type", r.header.Get("Content-Type"), "application/json")
				b := r.json(t)
				want(t, "summary", b["summary"], "[Firing] Shop is down")
				want(t, "details", b["details"], "Critical · timeout\n"+sampleFiring.URL)
				want(t, "dedup", b["dedup"], sampleKey)
				if _, ok := b["action"]; ok {
					t.Error("goalert: a firing has no action")
				}
			}},
		{typ: "pagertree", secrets: map[string]string{"integration_url": srv.URL + "/integration/int_ODCWagoG9"},
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/integration/int_ODCWagoG9")
				want(t, "Content-Type", r.header.Get("Content-Type"), "application/json")
				b := r.json(t)
				want(t, "event_type", b["event_type"], "create")
				want(t, "Id", b["Id"], sampleKey)
				want(t, "Title", b["Title"], "[Firing] Shop is down")
				want(t, "Description", b["Description"], "Critical · timeout\n"+sampleFiring.URL)
			}},
		{typ: "signl4", secrets: map[string]string{"webhook_url": srv.URL + "/webhook/t3amsecret"}, status: http.StatusCreated,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/webhook/t3amsecret")
				b := r.json(t)
				want(t, "X-S4-ExternalID", b["X-S4-ExternalID"], sampleKey)
				want(t, "X-S4-Status", b["X-S4-Status"], "new")
				want(t, "Title", b["Title"], "[Firing] Shop is down")
				want(t, "Message", b["Message"], "Critical · timeout\n"+sampleFiring.URL)
			}},
		{typ: "squadcast", secrets: map[string]string{"webhook_url": srv.URL + "/v2/incidents/api/abc"}, status: http.StatusAccepted,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/v2/incidents/api/abc")
				b := r.json(t)
				want(t, "status", b["status"], "trigger")
				want(t, "event_id", b["event_id"], sampleKey)
				want(t, "message", b["message"], "[Firing] Shop is down")
				want(t, "description", b["description"], "Critical · timeout\n"+sampleFiring.URL)
				want(t, "priority", b["priority"], "P1")
			}},
		{typ: "alerta", settings: map[string]string{"api_url": srv.URL + "/api/"}, secrets: map[string]string{"api_key": "al3rta"}, status: http.StatusCreated,
			reply: `{"status":"ok","id":"x"}`,
			check: func(t *testing.T, r request) {
				want(t, "path", r.path, "/api/alert")
				want(t, "Authorization", r.header.Get("Authorization"), "Key al3rta")
				b := r.json(t)
				want(t, "resource", b["resource"], "shop")
				want(t, "event", b["event"], sampleKey)
				want(t, "environment", b["environment"], "Production")
				want(t, "severity", b["severity"], "critical")
				want(t, "service", b["service"], []string{"shop"})
				want(t, "value", b["value"], "timeout")
				want(t, "origin", b["origin"], "Beacon")
				want(t, "text", b["text"], "[Firing] Shop is down\nCritical · timeout\n"+sampleFiring.URL)
				if _, ok := b["status"]; ok {
					t.Error("alerta: a firing leaves the status to Alerta")
				}
			}},
	} {
		t.Run(c.typ, func(t *testing.T) {
			all := map[string]string{}
			for k, v := range c.settings {
				all[k] = v
			}
			for k, v := range c.secrets {
				all[k] = v
			}
			if err := check(c.typ, c.settings, all); err != nil {
				t.Fatalf("the fields are refused: %v", err)
			}
			p.status, p.reply = http.StatusOK, c.reply
			if c.status != 0 {
				p.status = c.status
			}
			if err := Send(context.Background(), c.typ, c.settings, c.secrets, sampleFiring); err != nil {
				t.Fatalf("send: %v", err)
			}
			rs := p.take()
			if len(rs) != 1 || rs[0].method != http.MethodPost {
				t.Fatalf("one POST: %+v", rs)
			}
			if !strings.HasPrefix(rs[0].header.Get("User-Agent"), "beacon") && !strings.HasPrefix(rs[0].header.Get("User-Agent"), "Beacon") {
				t.Errorf("User-Agent: %q", rs[0].header.Get("User-Agent"))
			}
			c.check(t, rs[0])
		})
	}
}

// A message's own wording (a template) reaches the new kinds too, and the link is not added twice.
func TestProvidersUseTemplates(t *testing.T) {
	p, srv := newProvider(t)
	pointAt(t, srv.URL)
	m := sampleFiring
	m.Title, m.Text, m.Templated = "Shop: DOWN", "From Frankfurt\nSee "+m.URL, true
	if err := Send(context.Background(), "line", map[string]string{"to": "U1"}, map[string]string{"channel_access_token": "l1ne"}, m); err != nil {
		t.Fatal(err)
	}
	if err := Send(context.Background(), "pushbullet", nil, map[string]string{"access_token": "o.pb"}, m); err != nil {
		t.Fatal(err)
	}
	rs := p.take()
	want(t, "line", rs[0].json(t)["messages"], []map[string]string{{"type": "text", "text": "Shop: DOWN\nFrom Frankfurt\nSee " + m.URL}})
	want(t, "pushbullet title", rs[1].json(t)["title"], "Shop: DOWN")
	want(t, "pushbullet body", rs[1].json(t)["body"], "From Frankfurt\nSee "+m.URL)
}

// An answer that says the message was not sent is a failure, though its status is 200.
func TestProvidersReadTheAnswer(t *testing.T) {
	p, srv := newProvider(t)
	pointAt(t, srv.URL)
	for _, c := range []struct {
		typ            string
		settings       map[string]string
		secrets        map[string]string
		refuse, accept string
	}{
		{"rocket_chat", nil, map[string]string{"webhook_url": srv.URL + "/hooks/a/b"}, `{"success":false}`, `{"success":true}`},
		{"serverchan", nil, map[string]string{"send_key": "SCT1"}, `{"code":40001,"message":"bad key"}`, `{"code":0}`},
		{"pushplus", nil, map[string]string{"token": "t"}, `{"code":900,"msg":"bad token"}`, `{"code":200}`},
		{"pushdeer", nil, map[string]string{"push_key": "k"}, `{"code":0,"content":{"result":[]}}`, `{"code":0,"content":{"result":["ok"]}}`},
		{"pushdeer", nil, map[string]string{"push_key": "k"}, `{"error":"bad key"}`, `{"code":0,"content":{"result":["ok"]}}`},
		{"splunk_oncall", nil, map[string]string{"rest_url": srv.URL + "/alert/a/r"}, `{"result":"failure","message":"Missing fields"}`, `{"result":"success"}`},
		{"kook", map[string]string{"channel_id": "1"}, map[string]string{"bot_token": "k"}, `{"code":40100,"message":"bad token","data":[]}`, `{"code":0}`},
		{"pushsafer", nil, map[string]string{"private_key": "k"}, `{"status":0,"error":"invalid key"}`, `{"status":1,"success":"message transmitted"}`},
		{"gorush", map[string]string{"server_url": srv.URL, "device_tokens": "t"}, nil, `{"error":"bad request"}`, `{"counts":1,"logs":[],"success":"ok"}`},
		{"zulip", map[string]string{"site_url": srv.URL, "bot_email": "b@example.com", "channel": "ops"}, map[string]string{"api_key": "k"},
			`{"result":"error","msg":"Channel 'ops' does not exist","code":"STREAM_DOES_NOT_EXIST"}`, `{"result":"success","id":1}`},
	} {
		p.status, p.reply = http.StatusOK, c.refuse
		if c.typ == "pushdeer" {
			c.settings = map[string]string{"server_url": srv.URL}
		}
		err := Send(context.Background(), c.typ, c.settings, c.secrets, sampleFiring)
		if err == nil || err.Error() != c.typ+": the answer says it was not sent" {
			t.Errorf("%s refused: %v", c.typ, err)
		}
		p.reply = c.accept
		if err := Send(context.Background(), c.typ, c.settings, c.secrets, sampleFiring); err != nil {
			t.Errorf("%s accepted: %v", c.typ, err)
		}
		p.take()
	}
	// Pushsafer refuses with status lines of its own, such as 250 for a bad key, which look like a 2xx
	p.status, p.reply = 250, "invalid key"
	if err := Send(context.Background(), "pushsafer", nil, map[string]string{"private_key": "k"}, sampleFiring); err == nil {
		t.Error("pushsafer: a 250 was taken for a message sent")
	}
	p.take()
}

// The incident tools open an incident on firing and close the same one on recovery, keyed by the alert
// and its episode; reminders land on it (or, where another create would open a second incident, are
// not sent), and the alert's next episode is another incident. A test opens nothing that a recovery
// would close.
func TestIncidentToolsCloseWhatTheyOpened(t *testing.T) {
	p, srv := newProvider(t)
	pointAt(t, srv.URL)
	s, _, now := newService(t, nil, map[string]bool{})
	ctx := context.Background()
	who := Actor{Name: "alice", Via: "api"}
	for _, in := range []Input{
		{ID: "pd", Name: "PagerDuty", Type: "pagerduty", Default: true, Secrets: map[string]string{"routing_key": "R0UT1NG"}},
		{ID: "og", Name: "Opsgenie", Type: "opsgenie", Default: true, Secrets: map[string]string{"api_key": "g3n1e"}},
		{ID: "so", Name: "Splunk On-Call", Type: "splunk_oncall", Default: true, Secrets: map[string]string{"rest_url": srv.URL + "/so/alert/api1/routing1"}},
		{ID: "oncall", Name: "Grafana OnCall", Type: "grafana_oncall", Default: true,
			Secrets: map[string]string{"webhook_url": srv.URL + "/oncall/integrations/v1/formatted_webhook/abc/"}},
		{ID: "goalert", Name: "GoAlert", Type: "goalert", Default: true,
			Secrets: map[string]string{"integration_url": srv.URL + "/goalert/api/v2/generic/incoming?token=t0ken"}},
		{ID: "pagertree", Name: "PagerTree", Type: "pagertree", Default: true, Secrets: map[string]string{"integration_url": srv.URL + "/pagertree/integration/int_1"}},
		{ID: "signl4", Name: "SIGNL4", Type: "signl4", Default: true, Secrets: map[string]string{"webhook_url": srv.URL + "/signl4/webhook/team1"}},
		{ID: "squadcast", Name: "Squadcast", Type: "squadcast", Default: true, Secrets: map[string]string{"webhook_url": srv.URL + "/squadcast/v2/incidents/api/k1"}},
		{ID: "alerta", Name: "Alerta", Type: "alerta", Default: true, Settings: map[string]string{"api_url": srv.URL + "/alerta/api", "environment": "Staging"},
			Secrets: map[string]string{"api_key": "al3rta"}},
	} {
		if _, err := s.Save(ctx, who, in, false); err != nil {
			t.Fatalf("%s: %v", in.Type, err)
		}
	}
	// keyField is where each tool is told the incident's key
	keyField := map[string]string{"pd": "dedup_key", "og": "alias", "so": "entity_id", "oncall": "alert_uid", "goalert": "dedup", "pagertree": "Id",
		"signl4": "X-S4-ExternalID", "squadcast": "event_id", "alerta": "event"}
	p.status, p.reply = http.StatusAccepted, `{"result":"success"}`
	byService := func() map[string][]request {
		out := map[string][]request{}
		for _, r := range p.take() {
			first, _, _ := strings.Cut(strings.TrimPrefix(r.path, "/"), "/")
			switch {
			case keyField[first] != "":
				out[first] = append(out[first], r)
			case strings.HasPrefix(r.path, "/v2/alerts"):
				out["og"] = append(out["og"], r)
			case r.path == "/v2/enqueue":
				out["pd"] = append(out["pd"], r)
			}
		}
		return out
	}
	deliver := func() {
		for range 4 {
			s.Deliver(ctx) // a round sends eight at most
		}
	}
	start := *now
	firing := bridge.Transition{Event: "firing", Group: "a1b2c3d4e5f6", Episode: "e1", Severity: "warning", Title: "Shop is down", Monitor: "shop",
		Reason: "timeout", URL: "https://beacon.example.com/alerts/a1b2c3d4e5f6", StartsAt: start}
	s.Notify(firing)
	reminder := firing
	reminder.Event = "reminder"
	s.Notify(reminder)
	*now = start.Add(5 * time.Minute)
	resolved := firing
	resolved.Event, resolved.ResolvedAt = "resolved", *now
	s.Notify(resolved)
	deliver()
	got := byService()
	key := "beacon-a1b2c3d4e5f6-e1"

	if pd := got["pd"]; len(pd) != 3 {
		t.Fatalf("PagerDuty: %d events", len(pd))
	} else {
		for i, action := range []string{"trigger", "trigger", "resolve"} {
			b := pd[i].json(t)
			want(t, "PagerDuty event_action", b["event_action"], action)
			want(t, "PagerDuty dedup_key", b["dedup_key"], key)
			want(t, "PagerDuty routing_key", b["routing_key"], "R0UT1NG")
		}
		want(t, "PagerDuty severity", pd[0].json(t)["payload"].(map[string]any)["severity"], "warning")
		if _, ok := pd[2].json(t)["payload"]; ok {
			t.Error("PagerDuty: a resolve needs no payload")
		}
	}

	if og := got["og"]; len(og) != 3 {
		t.Fatalf("Opsgenie: %d requests", len(og))
	} else {
		want(t, "Opsgenie create", og[0].path, "/v2/alerts")
		want(t, "Opsgenie alias", og[0].json(t)["alias"], key)
		want(t, "Opsgenie priority", og[0].json(t)["priority"], "P3")
		want(t, "Opsgenie reminder alias", og[1].json(t)["alias"], key)
		want(t, "Opsgenie close", og[2].path, "/v2/alerts/"+key+"/close")
		want(t, "Opsgenie close by", og[2].query, "identifierType=alias")
		want(t, "Opsgenie close source", og[2].json(t)["source"], "Beacon")
		for _, r := range og {
			want(t, "Opsgenie Authorization", r.header.Get("Authorization"), "GenieKey g3n1e")
		}
	}

	if so := got["so"]; len(so) != 3 {
		t.Fatalf("Splunk On-Call: %d requests", len(so))
	} else {
		for i, kind := range []string{"CRITICAL", "CRITICAL", "RECOVERY"} {
			b := so[i].json(t)
			want(t, "Splunk On-Call message_type", b["message_type"], kind)
			want(t, "Splunk On-Call entity_id", b["entity_id"], key)
		}
	}

	// each tool's own words for open and close, on the same key: firing, reminder (where sent) and recovery
	for _, c := range []struct {
		svc, field string
		values     []any
	}{
		{"oncall", "state", []any{"alerting", "alerting", "ok"}},
		{"goalert", "action", []any{nil, nil, "close"}},
		{"pagertree", "event_type", []any{"create", "resolve"}},
		{"signl4", "X-S4-Status", []any{"new", "resolved"}},
		{"squadcast", "status", []any{"trigger", "resolve"}},
		{"alerta", "severity", []any{"warning", "warning", "normal"}},
	} {
		rs := got[c.svc]
		if len(rs) != len(c.values) {
			t.Errorf("%s: %d requests, want %d", c.svc, len(rs), len(c.values))
			continue
		}
		for i, v := range c.values {
			b := rs[i].json(t)
			want(t, c.svc+" "+c.field, b[c.field], v)
			want(t, c.svc+" "+keyField[c.svc], b[keyField[c.svc]], key)
		}
	}
	if rs := got["goalert"]; len(rs) == 3 {
		want(t, "GoAlert token", rs[2].query, "token=t0ken")
		want(t, "GoAlert close summary", rs[2].json(t)["summary"], "[Resolved] Shop is down")
	}
	if rs := got["squadcast"]; len(rs) == 2 {
		want(t, "Squadcast priority", rs[0].json(t)["priority"], "P3")
	}
	if rs := got["alerta"]; len(rs) == 3 {
		for _, r := range rs {
			want(t, "Alerta path", r.path, "/alerta/api/alert")
			want(t, "Alerta Authorization", r.header.Get("Authorization"), "Key al3rta")
			want(t, "Alerta resource", r.json(t)["resource"], "shop")
			want(t, "Alerta environment", r.json(t)["environment"], "Staging")
		}
		want(t, "Alerta close", rs[2].json(t)["status"], "closed")
	}

	// the alert's next episode is another incident
	next := firing
	next.Episode, next.StartsAt = "e2", now.Add(time.Hour)
	s.Notify(next)
	deliver()
	got = byService()
	for svc, field := range keyField {
		if len(got[svc]) != 1 {
			t.Errorf("%s next episode: %d requests", svc, len(got[svc]))
		}
		for _, r := range got[svc] {
			want(t, svc+" next episode", r.json(t)[field], "beacon-a1b2c3d4e5f6-e2")
		}
	}

	// a test: PagerDuty and Opsgenie at their lowest, Splunk On-Call on the timeline only; the others open
	// an incident of its own
	for id := range keyField {
		if res, err := s.Test(ctx, who, id); err != nil || !res.OK {
			t.Fatalf("test %s: %+v %v", id, res, err)
		}
	}
	got = byService()
	for svc, field := range keyField {
		if len(got[svc]) != 1 {
			t.Fatalf("test %s: %d requests", svc, len(got[svc]))
		}
		if k, _ := got[svc][0].json(t)[field].(string); !strings.HasPrefix(k, "beacon-test-") {
			t.Errorf("%s test: key %q", svc, k)
		}
	}
	pd, og, so := got["pd"][0].json(t), got["og"][0].json(t), got["so"][0].json(t)
	if pd["payload"].(map[string]any)["severity"] != "info" {
		t.Errorf("PagerDuty test: %v", pd)
	}
	if og["priority"] != "P5" {
		t.Errorf("Opsgenie test: %v", og)
	}
	if so["message_type"] != "INFO" {
		t.Errorf("Splunk On-Call test: %v", so)
	}
	want(t, "Squadcast test priority", got["squadcast"][0].json(t)["priority"], "P5")
	want(t, "Alerta test severity", got["alerta"][0].json(t)["severity"], "informational")
	want(t, "PagerTree test", got["pagertree"][0].json(t)["event_type"], "create")
	want(t, "SIGNL4 test", got["signl4"][0].json(t)["X-S4-Status"], "new")
}

// No secret reaches an error, the test's result, the queue's last error or the log when a provider
// refuses: not a token, not a key, not an address with a token in it.
func TestNoSecretInErrors(t *testing.T) {
	p, srv := newProvider(t)
	pointAt(t, srv.URL)
	var logs bytes.Buffer
	s, st, now := newService(t, nil, map[string]bool{})
	s.d.Log = slog.New(slog.NewTextHandler(&logs, nil))
	ctx := context.Background()
	who := Actor{Name: "alice", Via: "api"}
	const secret = "s3cretvalue"
	for _, typ := range Types {
		if typ == "email" {
			continue // SMTP, not HTTP
		}
		in := Input{ID: strings.ReplaceAll(typ, "_", "-"), Name: typ, Type: typ, Default: true, Settings: map[string]string{}, Secrets: map[string]string{}}
		for _, f := range Providers[typ] {
			v := f.Default
			switch {
			case f.Kind == "url" && f.Secret:
				v = srv.URL + "/" + typ + "/" + secret
			case f.Kind == "url":
				v = srv.URL + "/" + typ
			case f.Secret && f.Name == "send_key":
				v = "SCT" + secret
			case f.Secret:
				v = secret
			case f.Kind == "email":
				v = "beacon-bot@example.com"
			case f.Name == "service":
				v = "mobile_app_phone"
			case typ == "zulip" && f.Name == "recipients":
				v = "" // a channel, not both
			case typ == "threema" && f.Name == "from":
				v = "*BEACON1"
			case typ == "threema" && f.Name == "to":
				v = "ECHOECHO"
			case f.Name == "recipients", f.Name == "number", f.Name == "from", f.Name == "to":
				v = "+15550000001"
			case v == "":
				v = "x"
			}
			if f.Secret {
				in.Secrets[f.Name] = v
			} else {
				in.Settings[f.Name] = v
			}
		}
		if _, err := s.Save(ctx, who, in, false); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	for _, status := range []int{http.StatusUnauthorized, http.StatusInternalServerError} {
		p.status, p.reply = status, `{"error":"denied for `+secret+`","code":1}`
		for _, c := range s.List() {
			res, err := s.Test(ctx, who, c.ID)
			if err != nil || res.OK || strings.Contains(res.Error, secret) || strings.Contains(res.Error, srv.URL) {
				t.Errorf("%s answered %d: %+v %v", c.Type, status, res, err)
			}
			if want := c.Type + ": HTTP " + strconv.Itoa(status); res.Error != want {
				t.Errorf("%s: %q, want %q", c.Type, res.Error, want)
			}
		}
		s.Notify(bridge.Transition{Event: "firing", Group: "g" + strconv.Itoa(status), Episode: "e", Severity: "critical", Title: "Shop is down", StartsAt: *now})
		for range len(Types) {
			s.Deliver(ctx) // eight a round; one that fails waits, so the next round takes others
		}
	}
	for _, n := range st.Notices() {
		if n.LastErr == "" || strings.Contains(n.LastErr, secret) || strings.Contains(n.LastErr, srv.URL) {
			t.Errorf("%s: last error %q", n.Channel, n.LastErr)
		}
	}
	if logs.Len() == 0 || strings.Contains(logs.String(), secret) {
		t.Errorf("the log: %s", logs.String())
	}
	raw, _ := json.Marshal(s.List())
	if strings.Contains(string(raw), secret) {
		t.Errorf("the list: %s", raw)
	}
	// a provider that cannot be reached says so, without its address
	srv.Close()
	err := Send(ctx, "splunk_oncall", nil, map[string]string{"rest_url": srv.URL + "/alert/" + secret}, sampleFiring)
	if err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("unreachable: %v", err)
	}
}

// The new kinds' own checks: what their services would refuse is refused when the channel is saved.
func TestProviderChecks(t *testing.T) {
	for _, c := range []struct {
		typ      string
		settings map[string]string
		secrets  map[string]string
		want     string
	}{
		{"signal", map[string]string{"server_url": "https://signal.example.com", "number": "+15550000001", "recipients": " , "}, nil, "recipients"},
		{"home_assistant", map[string]string{"server_url": "https://ha.example.com", "service": "../states"}, map[string]string{"access_token": "t"}, "notify action"},
		{"serverchan", nil, map[string]string{"send_key": "sctp123tabc"}, "not supported"},
		{"pagerduty", map[string]string{"region": "ap"}, map[string]string{"routing_key": "k"}, "region is one of us, eu"},
		{"opsgenie", nil, nil, "opsgenie needs api_key"},
		{"twilio", map[string]string{"account_sid": "AC1", "from": "+1"}, map[string]string{"auth_token": "t"}, "twilio needs to"},
		{"line", map[string]string{"to": "U1"}, nil, "line needs channel_access_token"},
		{"zulip", map[string]string{"site_url": "https://zulip.example.com", "bot_email": "bot@example.com"}, map[string]string{"api_key": "k"}, "zulip needs a channel"},
		{"zulip", map[string]string{"site_url": "https://zulip.example.com", "bot_email": "bot@example.com", "channel": "ops", "recipients": "a@example.com"},
			map[string]string{"api_key": "k"}, "not both"},
		{"zulip", map[string]string{"site_url": "https://zulip.example.com", "bot_email": "bot@example.com", "recipients": "alice"},
			map[string]string{"api_key": "k"}, "email addresses"},
		{"zulip", map[string]string{"site_url": "https://zulip.example.com", "bot_email": "bot", "channel": "ops"}, map[string]string{"api_key": "k"},
			"bot_email is an email address"},
		{"gorush", map[string]string{"server_url": "https://push.example.com", "device_tokens": " , "}, nil, "device_tokens"},
		{"gorush", map[string]string{"server_url": "https://push.example.com", "device_tokens": "t", "platform": "huawei"}, nil, "platform is one of ios, android"},
		{"threema", map[string]string{"from": "BEACON01", "to": "ECHOECHO"}, map[string]string{"secret": "s"}, "Threema Gateway ID"},
		{"threema", map[string]string{"from": "*BEACON1", "to": "ECHO"}, map[string]string{"secret": "s"}, "Threema ID of eight"},
		{"alerta", map[string]string{"api_url": "https://alerta.example.com/api"}, nil, "alerta needs api_key"},
		{"kook", map[string]string{"channel_id": "1"}, nil, "kook needs bot_token"},
		{"signl4", nil, map[string]string{"webhook_url": "connect.signl4.com/webhook/x"}, "webhook_url is an http:// or https:// address"},
	} {
		all := map[string]string{}
		for k, v := range c.settings {
			all[k] = v
		}
		for k, v := range c.secrets {
			all[k] = v
		}
		if err := check(c.typ, c.settings, all); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.typ, err, c.want)
		}
	}
	for _, typ := range Types {
		if _, ok := Providers[typ]; !ok {
			t.Errorf("%s has no fields", typ)
		}
	}
	if len(Types) != len(Providers) {
		t.Errorf("%d types, %d providers", len(Types), len(Providers))
	}
}

func TestTruncKeepsCharactersWhole(t *testing.T) {
	if got := trunc("ééééé", 5); got != "éé…" || !utf8.ValidString(got) {
		t.Errorf("trunc: %q", got)
	}
	if got := clip("ééééé", 4); got != "ééé…" {
		t.Errorf("clip: %q", got)
	}
	if got := clip("short", 32); got != "short" {
		t.Errorf("clip: %q", got)
	}
}
