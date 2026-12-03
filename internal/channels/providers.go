package channels

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/notify"
	"github.com/openlinkos/beacon/internal/version"
)

// Message is what a channel is told.
type Message struct {
	Event    string    `json:"event"` // firing, resolved, reminder or test
	Title    string    `json:"title"` // one line
	Text     string    `json:"text"`  // a few lines for people
	Severity string    `json:"severity,omitempty"`
	Alert    string    `json:"alert,omitempty"`
	Episode  string    `json:"episode,omitempty"`
	Monitor  string    `json:"monitor,omitempty"`
	Service  string    `json:"service,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	URL      string    `json:"url,omitempty"`
	At       time.Time `json:"at"`
	Delivery string    `json:"delivery"`
	// Templated says the text is the channel's own body template's, which says where the link goes:
	// plain-text bodies then add no link of their own.
	Templated bool `json:"templated,omitempty"`
}

// Field is one field of a provider's form: a setting, or a secret kept sealed.
type Field struct {
	Name     string   `json:"name"`
	Secret   bool     `json:"secret,omitempty"`
	Required bool     `json:"required,omitempty"`
	Kind     string   `json:"kind,omitempty"` // url, email, number, choice
	Choices  []string `json:"choices,omitempty"`
	Default  string   `json:"default,omitempty"`
}

// Providers are the kinds of channel and their fields.
var Providers = map[string][]Field{
	"webhook":  {{Name: "url", Secret: true, Required: true, Kind: "url"}, {Name: "signing_secret", Secret: true, Required: true}},
	"slack":    {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}},
	"discord":  {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}},
	"telegram": {{Name: "bot_token", Secret: true, Required: true}, {Name: "chat_id", Required: true}, {Name: "api_url", Kind: "url", Default: "https://api.telegram.org"}},
	"teams":    {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}},
	"email": {{Name: "host", Required: true}, {Name: "port", Kind: "number", Default: "587"}, {Name: "security", Kind: "choice", Choices: []string{"starttls", "tls", "none"}, Default: "starttls"},
		{Name: "username"}, {Name: "password", Secret: true}, {Name: "from", Required: true, Kind: "email"}, {Name: "to", Required: true}},
	"feishu":   {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}, {Name: "sign_secret", Secret: true}},
	"dingtalk": {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}, {Name: "sign_secret", Secret: true}},
	"wecom":    {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}},
	"pushover": {{Name: "user_key", Secret: true, Required: true}, {Name: "app_token", Secret: true, Required: true},
		{Name: "priority", Kind: "choice", Choices: []string{"-2", "-1", "0", "1"}, Default: "0"}, {Name: "api_url", Kind: "url", Default: "https://api.pushover.net"}},
	"bark":   {{Name: "device_url", Secret: true, Required: true, Kind: "url"}},
	"ntfy":   {{Name: "server_url", Kind: "url", Default: "https://ntfy.sh"}, {Name: "topic", Required: true}, {Name: "token", Secret: true}, {Name: "priority", Kind: "choice", Choices: []string{"1", "2", "3", "4", "5"}, Default: "4"}},
	"gotify": {{Name: "server_url", Required: true, Kind: "url"}, {Name: "app_token", Secret: true, Required: true}, {Name: "priority", Kind: "number", Default: "8"}},
	"matrix": {{Name: "homeserver_url", Required: true, Kind: "url"}, {Name: "room_id", Required: true}, {Name: "access_token", Secret: true, Required: true}},

	"google_chat":    {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}},
	"mattermost":     {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}, {Name: "channel"}, {Name: "username"}},
	"rocket_chat":    {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}},
	"pagerduty":      {{Name: "routing_key", Secret: true, Required: true}, {Name: "region", Kind: "choice", Choices: []string{"us", "eu"}, Default: "us"}},
	"opsgenie":       {{Name: "api_key", Secret: true, Required: true}, {Name: "region", Kind: "choice", Choices: []string{"us", "eu"}, Default: "us"}},
	"signal":         {{Name: "server_url", Required: true, Kind: "url"}, {Name: "number", Required: true}, {Name: "recipients", Required: true}},
	"pushbullet":     {{Name: "access_token", Secret: true, Required: true}},
	"twilio":         {{Name: "account_sid", Required: true}, {Name: "auth_token", Secret: true, Required: true}, {Name: "from", Required: true}, {Name: "to", Required: true}},
	"serverchan":     {{Name: "send_key", Secret: true, Required: true}},
	"pushplus":       {{Name: "token", Secret: true, Required: true}},
	"pushdeer":       {{Name: "push_key", Secret: true, Required: true}, {Name: "server_url", Kind: "url", Default: "https://api2.pushdeer.com"}},
	"home_assistant": {{Name: "server_url", Required: true, Kind: "url"}, {Name: "access_token", Secret: true, Required: true}, {Name: "service", Required: true}},
	"splunk_oncall":  {{Name: "rest_url", Secret: true, Required: true, Kind: "url"}},
	"line":           {{Name: "channel_access_token", Secret: true, Required: true}, {Name: "to", Required: true}},

	"zulip": {{Name: "site_url", Required: true, Kind: "url"}, {Name: "bot_email", Required: true, Kind: "email"}, {Name: "api_key", Secret: true, Required: true},
		{Name: "channel"}, {Name: "topic"}, {Name: "recipients"}},
	"webex":     {{Name: "bot_token", Secret: true, Required: true}, {Name: "room_id", Required: true}},
	"flock":     {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}},
	"kook":      {{Name: "bot_token", Secret: true, Required: true}, {Name: "channel_id", Required: true}},
	"pushsafer": {{Name: "private_key", Secret: true, Required: true}, {Name: "device", Default: "a"}},
	"gorush": {{Name: "server_url", Required: true, Kind: "url"}, {Name: "device_tokens", Required: true},
		{Name: "platform", Kind: "choice", Choices: []string{"ios", "android"}, Default: "ios"}, {Name: "topic"}},
	"threema":        {{Name: "from", Required: true}, {Name: "to", Required: true}, {Name: "secret", Secret: true, Required: true}},
	"grafana_oncall": {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}},
	"goalert":        {{Name: "integration_url", Secret: true, Required: true, Kind: "url"}},
	"pagertree":      {{Name: "integration_url", Secret: true, Required: true, Kind: "url"}},
	"signl4":         {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}},
	"squadcast":      {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}},
	"alerta":         {{Name: "api_url", Required: true, Kind: "url"}, {Name: "api_key", Secret: true, Required: true}, {Name: "environment", Default: "Production"}},
}

// Types lists the kinds of channel, in the order the console offers them: the signed webhook; chat;
// email; the services of mainland China; push to phones and homes; other messengers; incident tools; SMS.
var Types = []string{"webhook", "slack", "discord", "telegram", "teams", "google_chat", "mattermost", "rocket_chat", "zulip", "webex", "flock",
	"email", "feishu", "dingtalk", "wecom", "kook", "serverchan", "pushplus", "pushdeer", "pushover", "pushbullet", "pushsafer", "bark", "ntfy",
	"gotify", "gorush", "home_assistant", "matrix", "signal", "threema", "line", "pagerduty", "opsgenie", "splunk_oncall", "grafana_oncall",
	"goalert", "pagertree", "signl4", "squadcast", "alerta", "twilio"}

// apiURLs are the addresses of the services whose address is not a setting, by service (and region);
// tests point them at a server of their own.
var apiURLs = map[string]string{
	"pagerduty":    "https://events.pagerduty.com",
	"pagerduty.eu": "https://events.eu.pagerduty.com",
	"opsgenie":     "https://api.opsgenie.com",
	"opsgenie.eu":  "https://api.eu.opsgenie.com",
	"pushbullet":   "https://api.pushbullet.com",
	"twilio":       "https://api.twilio.com",
	"serverchan":   "https://sctapi.ftqq.com",
	"pushplus":     "https://www.pushplus.plus",
	"line":         "https://api.line.me",
	"webex":        "https://webexapis.com",
	"kook":         "https://www.kookapp.cn",
	"pushsafer":    "https://www.pushsafer.com",
	"threema":      "https://msgapi.threema.ch",
}

// regional is a service's address in the region a channel names.
func regional(service, region string) string {
	if u, ok := apiURLs[service+"."+region]; ok {
		return u
	}
	return apiURLs[service]
}

var client = &http.Client{
	Timeout:       15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// errSend is a provider's refusal, said without anything it answered or any address (which may hold a
// token).
type errSend struct {
	provider string
	status   int
	reason   string
}

func (e *errSend) Error() string {
	if e.status > 0 {
		return e.provider + ": HTTP " + strconv.Itoa(e.status)
	}
	return e.provider + ": " + e.reason
}

func get(m map[string]string, name, def string) string {
	if v := strings.TrimSpace(m[name]); v != "" {
		return v
	}
	return def
}

// post sends a body and wants a 2xx; ok, when set, also reads the answer.
func post(ctx context.Context, provider, method, u, contentType string, body []byte, headers map[string]string, ok func([]byte) bool) error {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return &errSend{provider: provider, reason: "invalid endpoint"}
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", version.UserAgent())
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return &errSend{provider: provider, reason: "timed out"}
		}
		return &errSend{provider: provider, reason: "request failed"}
	}
	defer func() { _ = resp.Body.Close() }()
	reply, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return &errSend{provider: provider, status: resp.StatusCode}
	}
	if ok != nil && !ok(reply) {
		return &errSend{provider: provider, reason: "the answer says it was not sent"}
	}
	return nil
}

func jsonOK(field string, want any) func([]byte) bool {
	return func(b []byte) bool {
		var v map[string]any
		return json.Unmarshal(b, &v) == nil && fmt.Sprint(v[field]) == fmt.Sprint(want)
	}
}

func asJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func hmacBase64(secret, text string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(text))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// line is the message as one block of plain text.
func line(m Message) string {
	out := m.Title
	if m.Text != "" {
		out += "\n" + m.Text
	}
	if m.URL != "" && !m.Templated {
		out += "\n" + m.URL
	}
	return out
}

// body is the message's text with the link to the incident, unless the channel's own template placed it.
func body(m Message) string {
	if m.URL == "" || m.Templated {
		return m.Text
	}
	return m.Text + "\n" + m.URL
}

// Send delivers a message through a channel of type with its settings and secrets.
func Send(ctx context.Context, typ string, settings, secrets map[string]string, m Message) error {
	all := map[string]string{}
	for k, v := range settings {
		all[k] = v
	}
	for k, v := range secrets {
		all[k] = v
	}
	text := line(m)
	switch typ {
	case "webhook":
		body := asJSON(map[string]any{"version": 2, "delivery": m.Delivery, "event": m.Event, "at": m.At, "title": m.Title, "text": m.Text,
			"alert": map[string]any{"id": m.Alert, "episode": m.Episode, "severity": m.Severity, "monitor": m.Monitor, "service": m.Service,
				"reason": m.Reason, "url": m.URL}})
		if !notify.ValidWebhookURL(all["url"]) {
			return &errSend{provider: "webhook", reason: "invalid endpoint"}
		}
		return post(ctx, "webhook", http.MethodPost, all["url"], "application/json", body,
			map[string]string{"X-Beacon-Signature": notify.SignWebhook(all["signing_secret"], body), "X-Beacon-Delivery": m.Delivery}, nil)
	case "slack":
		return post(ctx, "slack", http.MethodPost, all["webhook_url"], "application/json", notify.SlackMessage(m.Title+"\n"+m.Text, m.URL, "Open"), nil, nil)
	case "discord":
		return post(ctx, "discord", http.MethodPost, all["webhook_url"], "application/json",
			asJSON(map[string]any{"content": trunc(text, 1900), "allowed_mentions": map[string]any{"parse": []string{}}}), nil, nil)
	case "telegram":
		u := strings.TrimSuffix(get(all, "api_url", "https://api.telegram.org"), "/") + "/bot" + all["bot_token"] + "/sendMessage"
		return post(ctx, "telegram", http.MethodPost, u, "application/json",
			asJSON(map[string]any{"chat_id": all["chat_id"], "text": trunc(text, 4000), "disable_web_page_preview": true}), nil, jsonOK("ok", true))
	case "teams":
		return post(ctx, "teams", http.MethodPost, all["webhook_url"], "application/json", asJSON(map[string]any{"text": trunc(text, 20000)}), nil, nil)
	case "feishu":
		body := map[string]any{"msg_type": "text", "content": map[string]any{"text": trunc(text, 4000)}}
		if s := all["sign_secret"]; s != "" {
			ts := strconv.FormatInt(m.At.Unix(), 10)
			body["timestamp"], body["sign"] = ts, hmacBase64(ts+"\n"+s, "")
		}
		return post(ctx, "feishu", http.MethodPost, all["webhook_url"], "application/json", asJSON(body), nil, func(b []byte) bool {
			var v struct {
				Code int `json:"code"`
			}
			return json.Unmarshal(b, &v) == nil && v.Code == 0
		})
	case "dingtalk":
		u := all["webhook_url"]
		if s := all["sign_secret"]; s != "" {
			ts := strconv.FormatInt(m.At.UnixMilli(), 10)
			sep := "?"
			if strings.Contains(u, "?") {
				sep = "&"
			}
			u += sep + "timestamp=" + ts + "&sign=" + url.QueryEscape(hmacBase64(s, ts+"\n"+s))
		}
		return post(ctx, "dingtalk", http.MethodPost, u, "application/json",
			asJSON(map[string]any{"msgtype": "text", "text": map[string]any{"content": trunc(text, 4000)}}), nil, jsonOK("errcode", 0))
	case "wecom":
		return post(ctx, "wecom", http.MethodPost, all["webhook_url"], "application/json",
			asJSON(map[string]any{"msgtype": "text", "text": map[string]any{"content": trunc(text, 2000)}}), nil, jsonOK("errcode", 0))
	case "pushover":
		form := url.Values{"token": {all["app_token"]}, "user": {all["user_key"]}, "title": {trunc(m.Title, 250)},
			"message": {trunc(m.Text, 1000)}, "priority": {get(all, "priority", "0")}}
		if m.URL != "" {
			form.Set("url", m.URL)
		}
		if form.Get("message") == "" {
			form.Set("message", trunc(m.Title, 1000))
		}
		return post(ctx, "pushover", http.MethodPost, strings.TrimSuffix(get(all, "api_url", "https://api.pushover.net"), "/")+"/1/messages.json",
			"application/x-www-form-urlencoded", []byte(form.Encode()), nil, jsonOK("status", 1))
	case "bark":
		return post(ctx, "bark", http.MethodPost, all["device_url"], "application/json",
			asJSON(map[string]any{"title": trunc(m.Title, 200), "body": trunc(m.Text, 1000), "url": m.URL}), nil, nil)
	case "ntfy":
		h := map[string]string{"Title": encodeHeader(m.Title), "Priority": get(all, "priority", "4"), "Tags": m.Event}
		if m.URL != "" {
			h["Click"] = m.URL
		}
		if t := all["token"]; t != "" {
			h["Authorization"] = "Bearer " + t
		}
		u := strings.TrimSuffix(get(all, "server_url", "https://ntfy.sh"), "/") + "/" + url.PathEscape(all["topic"])
		return post(ctx, "ntfy", http.MethodPost, u, "text/plain; charset=utf-8", []byte(trunc(body(m), 4000)), h, nil)
	case "gotify":
		prio, _ := strconv.Atoi(get(all, "priority", "8"))
		u := strings.TrimSuffix(all["server_url"], "/") + "/message"
		return post(ctx, "gotify", http.MethodPost, u, "application/json",
			asJSON(map[string]any{"title": m.Title, "message": trunc(body(m), 4000), "priority": prio}), map[string]string{"X-Gotify-Key": all["app_token"]}, nil)
	case "matrix":
		var txn [8]byte
		_, _ = rand.Read(txn[:])
		u := strings.TrimSuffix(all["homeserver_url"], "/") + "/_matrix/client/v3/rooms/" + url.PathEscape(all["room_id"]) +
			"/send/m.room.message/" + hex.EncodeToString(txn[:])
		return post(ctx, "matrix", http.MethodPut, u, "application/json", asJSON(map[string]any{"msgtype": "m.text", "body": trunc(text, 8000)}),
			map[string]string{"Authorization": "Bearer " + all["access_token"]}, nil)
	case "google_chat":
		return post(ctx, "google_chat", http.MethodPost, all["webhook_url"], "application/json; charset=UTF-8",
			asJSON(map[string]any{"text": trunc(text, 4000)}), nil, nil)
	case "mattermost":
		msg := map[string]any{"text": trunc(text, 16000)}
		if c := all["channel"]; c != "" {
			msg["channel"] = c
		}
		if u := all["username"]; u != "" {
			msg["username"] = u
		}
		return post(ctx, "mattermost", http.MethodPost, all["webhook_url"], "application/json", asJSON(msg), nil, nil)
	case "rocket_chat":
		return post(ctx, "rocket_chat", http.MethodPost, all["webhook_url"], "application/json", asJSON(map[string]any{"text": trunc(text, 4000)}),
			nil, jsonOK("success", true))
	case "pagerduty":
		return post(ctx, "pagerduty", http.MethodPost, regional("pagerduty", get(all, "region", "us"))+"/v2/enqueue", "application/json",
			asJSON(pagerDutyEvent(all["routing_key"], m)), nil, nil)
	case "opsgenie":
		return sendOpsgenie(ctx, all, m)
	case "signal":
		u := strings.TrimSuffix(all["server_url"], "/") + "/v2/send"
		return post(ctx, "signal", http.MethodPost, u, "application/json",
			asJSON(map[string]any{"message": trunc(text, 4000), "number": all["number"], "recipients": list(all["recipients"])}), nil, nil)
	case "pushbullet":
		push := map[string]any{"type": "note", "title": trunc(m.Title, 250), "body": trunc(m.Text, 4000)}
		if m.URL != "" {
			push["type"], push["url"] = "link", m.URL
		}
		return post(ctx, "pushbullet", http.MethodPost, apiURLs["pushbullet"]+"/v2/pushes", "application/json", asJSON(push),
			map[string]string{"Access-Token": all["access_token"]}, nil)
	case "twilio":
		form := url.Values{"To": {all["to"]}, "From": {all["from"]}, "Body": {trunc(text, 1500)}}
		u := apiURLs["twilio"] + "/2010-04-01/Accounts/" + url.PathEscape(all["account_sid"]) + "/Messages.json"
		auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(all["account_sid"]+":"+all["auth_token"]))
		return post(ctx, "twilio", http.MethodPost, u, "application/x-www-form-urlencoded", []byte(form.Encode()),
			map[string]string{"Authorization": auth}, nil)
	case "serverchan":
		form := url.Values{"title": {clip(m.Title, 32)}, "desp": {paragraphs(trunc(body(m), 30000))}}
		u := apiURLs["serverchan"] + "/" + url.PathEscape(all["send_key"]) + ".send"
		return post(ctx, "serverchan", http.MethodPost, u, "application/x-www-form-urlencoded", []byte(form.Encode()), nil, jsonOK("code", 0))
	case "pushplus":
		return post(ctx, "pushplus", http.MethodPost, apiURLs["pushplus"]+"/send", "application/json",
			asJSON(map[string]any{"token": all["token"], "title": clip(m.Title, 100), "content": trunc(body(m), 4000), "template": "txt"}), nil,
			jsonOK("code", 200))
	case "pushdeer":
		form := url.Values{"pushkey": {all["push_key"]}, "text": {trunc(m.Title, 250)}, "desp": {paragraphs(trunc(body(m), 4000))}, "type": {"markdown"}}
		u := strings.TrimSuffix(get(all, "server_url", "https://api2.pushdeer.com"), "/") + "/message/push"
		return post(ctx, "pushdeer", http.MethodPost, u, "application/x-www-form-urlencoded", []byte(form.Encode()), nil, pushDeerOK)
	case "home_assistant":
		u := strings.TrimSuffix(all["server_url"], "/") + "/api/services/notify/" + url.PathEscape(strings.TrimPrefix(all["service"], "notify."))
		return post(ctx, "home_assistant", http.MethodPost, u, "application/json",
			asJSON(map[string]any{"title": m.Title, "message": trunc(body(m), 4000)}), map[string]string{"Authorization": "Bearer " + all["access_token"]}, nil)
	case "splunk_oncall":
		kind := "CRITICAL"
		switch m.Event {
		case "resolved":
			kind = "RECOVERY"
		case "test":
			kind = "INFO" // on the timeline, without an incident
		}
		return post(ctx, "splunk_oncall", http.MethodPost, all["rest_url"], "application/json",
			asJSON(map[string]any{"message_type": kind, "entity_id": incidentKey(m), "entity_display_name": trunc(m.Title, 250),
				"state_message": trunc(body(m), 4000), "state_start_time": m.At.Unix(), "monitoring_tool": "Beacon"}), nil, jsonOK("result", "success"))
	case "line":
		return post(ctx, "line", http.MethodPost, apiURLs["line"]+"/v2/bot/message/push", "application/json",
			asJSON(map[string]any{"to": all["to"], "messages": []map[string]any{{"type": "text", "text": trunc(text, 4900)}}}),
			map[string]string{"Authorization": "Bearer " + all["channel_access_token"]}, nil)
	case "zulip":
		return sendZulip(ctx, all, m)
	case "webex":
		return post(ctx, "webex", http.MethodPost, apiURLs["webex"]+"/v1/messages", "application/json",
			asJSON(map[string]any{"roomId": all["room_id"], "text": trunc(text, 7000)}), map[string]string{"Authorization": "Bearer " + all["bot_token"]}, nil)
	case "flock":
		return post(ctx, "flock", http.MethodPost, all["webhook_url"], "application/json", asJSON(map[string]any{"text": trunc(text, 4000)}), nil, nil)
	case "kook":
		// type 1 is plain text: the default, KMarkdown, would read the text as markup
		return post(ctx, "kook", http.MethodPost, apiURLs["kook"]+"/api/v3/message/create", "application/json",
			asJSON(map[string]any{"type": 1, "target_id": all["channel_id"], "content": trunc(text, 4000)}),
			map[string]string{"Authorization": "Bot " + all["bot_token"]}, jsonOK("code", 0))
	case "pushsafer":
		form := url.Values{"k": {all["private_key"]}, "d": {get(all, "device", "a")}, "t": {trunc(m.Title, 250)}, "m": {trunc(m.Text, 4000)}}
		if m.URL != "" {
			form.Set("u", m.URL)
		}
		if form.Get("m") == "" {
			form.Set("m", trunc(m.Title, 4000))
		}
		// status 1 is a message sent; Pushsafer refuses with status lines of its own (250 and up), which look like a 2xx
		return post(ctx, "pushsafer", http.MethodPost, apiURLs["pushsafer"]+"/api", "application/x-www-form-urlencoded", []byte(form.Encode()), nil,
			jsonOK("status", 1))
	case "gorush":
		platform := 1 // iOS
		if get(all, "platform", "ios") == "android" {
			platform = 2
		}
		push := map[string]any{"tokens": list(all["device_tokens"]), "platform": platform, "title": trunc(m.Title, 250), "message": trunc(body(m), 2000),
			"priority": "high"}
		if m.Text == "" {
			push["message"] = trunc(m.Title, 2000)
		}
		if t := all["topic"]; t != "" {
			push["topic"] = t
		}
		return post(ctx, "gorush", http.MethodPost, strings.TrimSuffix(all["server_url"], "/")+"/api/push", "application/json",
			asJSON(map[string]any{"notifications": []any{push}}), nil, jsonOK("success", "ok"))
	case "threema":
		form := url.Values{"from": {strings.ToUpper(all["from"])}, "to": {strings.ToUpper(all["to"])}, "text": {trunc(text, 3400)}, "secret": {all["secret"]}}
		return post(ctx, "threema", http.MethodPost, apiURLs["threema"]+"/send_simple", "application/x-www-form-urlencoded", []byte(form.Encode()), nil, nil)
	case "grafana_oncall":
		state := "alerting"
		if m.Event == "resolved" {
			state = "ok"
		}
		alert := map[string]any{"alert_uid": incidentKey(m), "title": trunc(m.Title, 500), "state": state, "message": trunc(body(m), 4000)}
		if m.URL != "" {
			alert["link_to_upstream_details"] = m.URL
		}
		return post(ctx, "grafana_oncall", http.MethodPost, all["webhook_url"], "application/json", asJSON(alert), nil, nil)
	case "goalert":
		alert := map[string]any{"summary": trunc(m.Title, 1000), "details": trunc(body(m), 4000), "dedup": incidentKey(m)}
		if m.Event == "resolved" {
			alert["action"] = "close"
		}
		return post(ctx, "goalert", http.MethodPost, all["integration_url"], "application/json", asJSON(alert), nil, nil)
	case "pagertree":
		if m.Event == "reminder" {
			return nil // another create would open a second alert
		}
		ev := map[string]any{"event_type": "resolve", "Id": incidentKey(m)}
		if m.Event != "resolved" {
			ev["event_type"], ev["Title"], ev["Description"] = "create", trunc(m.Title, 500), trunc(orTitle(body(m), m), 4000)
		}
		return post(ctx, "pagertree", http.MethodPost, all["integration_url"], "application/json", asJSON(ev), nil, nil)
	case "signl4":
		if m.Event == "reminder" {
			return nil // another "new" would open a second alert
		}
		ev := map[string]any{"X-S4-ExternalID": incidentKey(m), "X-S4-Status": "resolved"}
		if m.Event != "resolved" {
			ev["X-S4-Status"], ev["Title"], ev["Message"] = "new", trunc(m.Title, 500), trunc(orTitle(body(m), m), 4000)
		}
		return post(ctx, "signl4", http.MethodPost, all["webhook_url"], "application/json", asJSON(ev), nil, nil)
	case "squadcast":
		if m.Event == "reminder" {
			return nil // another trigger would open a second incident
		}
		ev := map[string]any{"status": "resolve", "event_id": incidentKey(m)}
		if m.Event != "resolved" {
			priority := "P3"
			switch {
			case m.Event == "test" || m.Severity == "info":
				priority = "P5"
			case m.Severity == "critical":
				priority = "P1"
			}
			ev["status"], ev["message"], ev["description"], ev["priority"] = "trigger", trunc(m.Title, 500), trunc(body(m), 4000), priority
		}
		return post(ctx, "squadcast", http.MethodPost, all["webhook_url"], "application/json", asJSON(ev), nil, nil)
	case "alerta":
		return sendAlerta(ctx, all, m)
	case "email":
		return sendMail(ctx, all, m)
	}
	return &errSend{provider: typ, reason: "unknown channel type"}
}

// incidentKey names an alert's incident in an incident tool (PagerDuty's dedup_key, Opsgenie's alias,
// Splunk On-Call's entity_id, Grafana OnCall's alert_uid, GoAlert's dedup, PagerTree's Id, SIGNL4's
// X-S4-ExternalID, Squadcast's event_id, Alerta's event): the same for an episode's firing, reminders and
// recovery, so that the recovery closes what the firing opened, and new for the alert's next episode. A
// test has its own.
func incidentKey(m Message) string {
	if m.Alert == "" {
		return "beacon-test-" + m.Delivery
	}
	key := "beacon-" + m.Alert
	if m.Episode != "" {
		key += "-" + m.Episode
	}
	if len(key) > 200 {
		sum := sha256.Sum256([]byte(key))
		key = "beacon-" + hex.EncodeToString(sum[:])
	}
	return key
}

// pagerDutyEvent is an Events API v2 event: a trigger, or the resolve of the same dedup_key.
func pagerDutyEvent(routingKey string, m Message) map[string]any {
	ev := map[string]any{"routing_key": routingKey, "dedup_key": incidentKey(m)}
	if m.Event == "resolved" {
		ev["event_action"] = "resolve"
		return ev
	}
	severity := "error"
	switch {
	case m.Event == "test":
		severity = "info"
	case m.Severity == "critical", m.Severity == "warning", m.Severity == "info":
		severity = m.Severity
	}
	source := "Beacon"
	if m.Service != "" {
		source = m.Service
	} else if m.Monitor != "" {
		source = m.Monitor
	}
	details := map[string]any{"text": trunc(body(m), 4000), "event": m.Event}
	if m.Reason != "" {
		details["reason"] = m.Reason
	}
	payload := map[string]any{"summary": trunc(m.Title, 1000), "source": trunc(source, 250), "severity": severity,
		"timestamp": m.At.UTC().Format(time.RFC3339), "custom_details": details}
	if m.Monitor != "" {
		payload["component"] = m.Monitor
	}
	ev["event_action"], ev["payload"], ev["client"] = "trigger", payload, "Beacon"
	if m.URL != "" {
		ev["client_url"] = m.URL
	}
	return ev
}

// sendOpsgenie creates an alert on firing, reminders and tests, and closes it by its alias on recovery.
func sendOpsgenie(ctx context.Context, all map[string]string, m Message) error {
	base := regional("opsgenie", get(all, "region", "us")) + "/v2/alerts"
	auth := map[string]string{"Authorization": "GenieKey " + all["api_key"]}
	alias := incidentKey(m)
	if m.Event == "resolved" {
		return post(ctx, "opsgenie", http.MethodPost, base+"/"+url.PathEscape(alias)+"/close?identifierType=alias", "application/json",
			asJSON(map[string]any{"source": "Beacon", "note": trunc(line(m), 4000)}), auth, nil)
	}
	priority := "P3"
	switch {
	case m.Event == "test" || m.Severity == "info":
		priority = "P5"
	case m.Severity == "critical":
		priority = "P1"
	}
	details := map[string]string{"event": m.Event}
	for k, v := range map[string]string{"reason": m.Reason, "url": m.URL, "service": m.Service} {
		if v != "" {
			details[k] = trunc(v, 1000)
		}
	}
	alert := map[string]any{"message": clip(m.Title, 130), "alias": alias, "description": trunc(body(m), 10000), "priority": priority,
		"source": "Beacon", "details": details, "tags": []string{"beacon"}}
	if m.Monitor != "" {
		alert["entity"] = trunc(m.Monitor, 500)
	}
	return post(ctx, "opsgenie", http.MethodPost, base, "application/json", asJSON(alert), auth, nil)
}

// sendAlerta sends an alert keyed by its resource (the monitor) and event (the incident's key), so that
// the recovery, at severity normal and status closed, closes what the firing opened.
func sendAlerta(ctx context.Context, all map[string]string, m Message) error {
	alert := map[string]any{"resource": trunc(about(m), 250), "event": incidentKey(m), "environment": get(all, "environment", "Production"),
		"origin": "Beacon", "text": trunc(line(m), 4000)}
	switch {
	case m.Event == "resolved":
		alert["severity"], alert["status"] = "normal", "closed"
	case m.Event == "test" || m.Severity == "info":
		alert["severity"] = "informational"
	case m.Severity == "critical":
		alert["severity"] = "critical"
	default:
		alert["severity"] = "warning"
	}
	if m.Service != "" {
		alert["service"] = []string{trunc(m.Service, 250)}
	}
	if m.Reason != "" {
		alert["value"] = trunc(m.Reason, 250)
	}
	return post(ctx, "alerta", http.MethodPost, strings.TrimSuffix(all["api_url"], "/")+"/alert", "application/json", asJSON(alert),
		map[string]string{"Authorization": "Key " + all["api_key"]}, nil)
}

// sendZulip posts to a channel's topic (the monitor's when none is set) or, with recipients, as a direct
// message.
func sendZulip(ctx context.Context, all map[string]string, m Message) error {
	form := url.Values{"content": {trunc(line(m), 9000)}}
	if to := list(all["recipients"]); len(to) > 0 {
		form.Set("type", "direct")
		form.Set("to", string(asJSON(to)))
	} else {
		form.Set("type", "stream")
		form.Set("to", string(asJSON(all["channel"])))
		form.Set("topic", clip(get(all, "topic", about(m)), 60))
	}
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(all["bot_email"]+":"+all["api_key"]))
	return post(ctx, "zulip", http.MethodPost, strings.TrimSuffix(all["site_url"], "/")+"/api/v1/messages", "application/x-www-form-urlencoded",
		[]byte(form.Encode()), map[string]string{"Authorization": auth}, jsonOK("result", "success"))
}

// about is what an alert is about: its monitor, else its service, else Beacon.
func about(m Message) string {
	switch {
	case m.Monitor != "":
		return m.Monitor
	case m.Service != "":
		return m.Service
	}
	return "Beacon"
}

// orTitle is s, or the message's title when s is empty: for services that refuse an empty description.
func orTitle(s string, m Message) string {
	if s == "" {
		return m.Title
	}
	return s
}

// pushDeerOK says whether PushDeer took a message: code 0 and a result for at least one device.
func pushDeerOK(b []byte) bool {
	var v struct {
		Code    *int `json:"code"`
		Content struct {
			Result []json.RawMessage `json:"result"`
		} `json:"content"`
	}
	return json.Unmarshal(b, &v) == nil && v.Code != nil && *v.Code == 0 && len(v.Content.Result) > 0
}

// list is a comma-separated setting as its items.
func list(s string) []string {
	out := []string{}
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// paragraphs keeps a plain message's lines apart where it is read as Markdown.
func paragraphs(s string) string {
	return strings.ReplaceAll(s, "\n", "\n\n")
}

// trunc cuts s to at most n bytes and an ellipsis, never inside a character. A service's limit in
// characters, or in UTF-16 units, holds too.
func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// clip cuts s to at most n characters, the last an ellipsis when it was cut.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// encodeHeader keeps a header's value to printable ASCII (RFC 2047 when it is not).
func encodeHeader(s string) string {
	for _, r := range s {
		if r > 126 || r < 32 {
			return mime.QEncoding.Encode("utf-8", s)
		}
	}
	return s
}

// sendMail sends the message by SMTP, with STARTTLS, implicit TLS or neither.
func sendMail(ctx context.Context, f map[string]string, m Message) error {
	host, port := f["host"], get(f, "port", "587")
	addr := net.JoinHostPort(host, port)
	security := get(f, "security", "starttls")
	d := net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	var err error
	if security == "tls" {
		conn, err = (&tls.Dialer{NetDialer: &d, Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return &errSend{provider: "email", reason: "cannot connect to the mail server"}
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return &errSend{provider: "email", reason: "the mail server did not greet"}
	}
	defer func() { _ = c.Close() }()
	if security == "starttls" {
		if err := c.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return &errSend{provider: "email", reason: "STARTTLS failed"}
		}
	}
	if u := f["username"]; u != "" {
		if err := c.Auth(smtp.PlainAuth("", u, f["password"], host)); err != nil {
			return &errSend{provider: "email", reason: "the mail server refused the sign-in"}
		}
	}
	from := f["from"]
	var to []string
	for _, a := range strings.Split(f["to"], ",") {
		if a = strings.TrimSpace(a); a != "" {
			to = append(to, a)
		}
	}
	if err := c.Mail(from); err != nil {
		return &errSend{provider: "email", reason: "the mail server refused the sender"}
	}
	for _, a := range to {
		if err := c.Rcpt(a); err != nil {
			return &errSend{provider: "email", reason: "the mail server refused a recipient"}
		}
	}
	w, err := c.Data()
	if err != nil {
		return &errSend{provider: "email", reason: "the mail server refused the message"}
	}
	msg := "From: " + from + "\r\nTo: " + strings.Join(to, ", ") + "\r\nSubject: " + mime.QEncoding.Encode("utf-8", m.Title) +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\nDate: " +
		m.At.UTC().Format(time.RFC1123Z) + "\r\n\r\n" + strings.ReplaceAll(body(m), "\n", "\r\n") + "\r\n"
	if _, err := io.WriteString(w, msg); err != nil {
		return &errSend{provider: "email", reason: "the message could not be written"}
	}
	if err := w.Close(); err != nil {
		return &errSend{provider: "email", reason: "the mail server refused the message"}
	}
	_ = c.Quit()
	return nil
}
