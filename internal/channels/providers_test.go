package channels

import (
	"bytes"
	"context"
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
}

// The incident tools open an incident on firing and close the same one on recovery, keyed by the alert
// and its episode; reminders land on it, and the alert's next episode is another incident. A test
// opens nothing that a recovery would close.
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
	} {
		if _, err := s.Save(ctx, who, in, false); err != nil {
			t.Fatalf("%s: %v", in.Type, err)
		}
	}
	p.status, p.reply = http.StatusAccepted, `{"result":"success"}`
	byService := func() map[string][]request {
		out := map[string][]request{}
		for _, r := range p.take() {
			switch {
			case strings.HasPrefix(r.path, "/so/"):
				out["so"] = append(out["so"], r)
			case strings.HasPrefix(r.path, "/v2/alerts"):
				out["og"] = append(out["og"], r)
			case r.path == "/v2/enqueue":
				out["pd"] = append(out["pd"], r)
			}
		}
		return out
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
	s.Deliver(ctx)
	s.Deliver(ctx) // a round sends eight at most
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

	// the alert's next episode is another incident
	next := firing
	next.Episode, next.StartsAt = "e2", now.Add(time.Hour)
	s.Notify(next)
	s.Deliver(ctx)
	for svc, rs := range byService() {
		for _, r := range rs {
			var k any
			switch svc {
			case "pd":
				k = r.json(t)["dedup_key"]
			case "og":
				k = r.json(t)["alias"]
			case "so":
				k = r.json(t)["entity_id"]
			}
			want(t, svc+" next episode", k, "beacon-a1b2c3d4e5f6-e2")
		}
	}

	// a test: PagerDuty and Opsgenie at their lowest, Splunk On-Call on the timeline only
	for _, id := range []string{"pd", "og", "so"} {
		if res, err := s.Test(ctx, who, id); err != nil || !res.OK {
			t.Fatalf("test %s: %+v %v", id, res, err)
		}
	}
	got = byService()
	pd, og, so := got["pd"][0].json(t), got["og"][0].json(t), got["so"][0].json(t)
	if !strings.HasPrefix(pd["dedup_key"].(string), "beacon-test-") || pd["payload"].(map[string]any)["severity"] != "info" {
		t.Errorf("PagerDuty test: %v", pd)
	}
	if !strings.HasPrefix(og["alias"].(string), "beacon-test-") || og["priority"] != "P5" {
		t.Errorf("Opsgenie test: %v", og)
	}
	if so["message_type"] != "INFO" {
		t.Errorf("Splunk On-Call test: %v", so)
	}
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
			case f.Name == "service":
				v = "mobile_app_phone"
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
