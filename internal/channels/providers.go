package channels

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	netmail "net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/bridge"
	beaconmail "github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/notify"
	"github.com/openlinkos/beacon/internal/slack"
	"github.com/openlinkos/beacon/internal/version"
)

// Message is what a channel is told.
type Message struct {
	Event    string `json:"event"`               // firing, severity_raised, alert_added, silence_ended, ack_ended, reminder, resolved or test
	Title    string `json:"title"`               // one line
	Subject  string `json:"subject,omitempty"`   // the alert's own title, without what happened to it
	RaisedBy string `json:"raised_by,omitempty"` // who raised or sent it, when Beacon did not judge it: the text says so
	Text     string `json:"text"`                // a few lines for people
	Severity string `json:"severity,omitempty"`
	Was      string `json:"was,omitempty"`   // the severity before, for severity_raised
	First    bool   `json:"first,omitempty"` // its channel was told nothing of the episode before
	Alert    string `json:"alert,omitempty"`
	Episode  string `json:"episode,omitempty"`
	// Incident is which of the episode's incidents in an incident tool the message is about, from 1; of a
	// recovery, the newest that is still to be closed. 0 until it is sent (Service.incident).
	Incident int       `json:"incident,omitempty"`
	Monitor  string    `json:"monitor,omitempty"`
	Service  string    `json:"service,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	Seen     string    `json:"seen,omitempty"`     // what the check saw and expected, where the reason alone
	Expected string    `json:"expected,omitempty"` // hides it: an HTTP status and those accepted
	URL      string    `json:"url,omitempty"`
	At       time.Time `json:"at"`
	Delivery string    `json:"delivery"`
	// Templated says the text is the channel's own body template's, which says where the link goes:
	// plain-text bodies then add no link of their own.
	Templated bool `json:"templated,omitempty"`
	// Buttons are the alert's buttons for the channels that take actions from the chat, as the alert is
	// when the message is sent (Deliver); never kept in the queue.
	Buttons []bridge.ChatButton `json:"-"`
}

// Field is one field of a provider's form: a setting, or a secret kept sealed.
type Field struct {
	Name   string `json:"name"`
	Secret bool   `json:"secret,omitempty"`
	// Signs marks a secret that only signs what is sent (an HMAC key), never sent itself: a change of the
	// channel's address keeps it, as no receiver learns it from a signature.
	Signs    bool     `json:"signs,omitempty"`
	Required bool     `json:"required,omitempty"`
	Kind     string   `json:"kind,omitempty"` // url, email, number, choice
	Choices  []string `json:"choices,omitempty"`
	Default  string   `json:"default,omitempty"`
}

// Providers are the kinds of channel and their fields. Slack posts through an incoming webhook, or with
// actions from the chat on through a bot (its token and the channel's id), and takes presses over Socket
// Mode with an app-level token (actions.go).
var Providers = map[string][]Field{
	"webhook": {{Name: "url", Secret: true, Required: true, Kind: "url"}, {Name: "signing_secret", Secret: true, Signs: true, Required: true},
		{Name: "version", Kind: "choice", Choices: []string{"1", "2"}, Default: "2"}},
	"slack":    {{Name: "webhook_url", Secret: true, Kind: "url"}, actionsField, {Name: "bot_token", Secret: true}, {Name: "channel_id"}, {Name: "app_token", Secret: true}},
	"discord":  {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}},
	"telegram": {{Name: "bot_token", Secret: true, Required: true}, {Name: "chat_id", Required: true}, {Name: "api_url", Kind: "url", Default: "https://api.telegram.org"}, actionsField},
	"teams":    {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}},
	"email": {{Name: "host", Required: true}, {Name: "port", Kind: "number", Default: "587"}, {Name: "security", Kind: "choice", Choices: []string{"starttls", "tls", "none"}, Default: "starttls"},
		{Name: "username"}, {Name: "password", Secret: true}, {Name: "from", Required: true, Kind: "email"}, {Name: "to", Required: true}},
	"feishu":   {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}, {Name: "sign_secret", Secret: true, Signs: true}},
	"dingtalk": {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}, {Name: "sign_secret", Secret: true, Signs: true}},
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

	"mailgun": {{Name: "api_key", Secret: true, Required: true}, {Name: "domain", Required: true}, {Name: "from", Required: true}, {Name: "to", Required: true},
		{Name: "region", Kind: "choice", Choices: []string{"us", "eu"}, Default: "us"}},
	"sendgrid": {{Name: "api_key", Secret: true, Required: true}, {Name: "from", Required: true}, {Name: "to", Required: true},
		{Name: "region", Kind: "choice", Choices: []string{"us", "eu"}, Default: "us"}},
	"resend":  {{Name: "api_key", Secret: true, Required: true}, {Name: "from", Required: true}, {Name: "to", Required: true}},
	"brevo":   {{Name: "api_key", Secret: true, Required: true}, {Name: "from", Required: true}, {Name: "to", Required: true}},
	"sevenio": {{Name: "api_key", Secret: true, Required: true}, {Name: "to", Required: true}, {Name: "from"}},
	"46elks":  {{Name: "username", Required: true}, {Name: "password", Secret: true, Required: true}, {Name: "from", Required: true}, {Name: "to", Required: true}},
	"octopush": {{Name: "api_login", Required: true, Kind: "email"}, {Name: "api_key", Secret: true, Required: true}, {Name: "to", Required: true}, {Name: "sender"},
		{Name: "sms_type", Kind: "choice", Choices: []string{"sms_premium", "sms_low_cost"}, Default: "sms_premium"}},
	"smsc": {{Name: "login", Required: true}, {Name: "password", Secret: true, Required: true}, {Name: "to", Required: true}, {Name: "sender"},
		{Name: "server_url", Kind: "url", Default: "https://smsc.ru"}},
	"smseagle":      {{Name: "server_url", Required: true, Kind: "url"}, {Name: "access_token", Secret: true, Required: true}, {Name: "to", Required: true}},
	"techulus_push": {{Name: "api_key", Secret: true, Required: true}, {Name: "channel"}},
	"stackfield":    {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}},
	"bitrix24":      {{Name: "webhook_url", Secret: true, Required: true, Kind: "url"}, {Name: "dialog_id", Required: true}},
	"apprise_api": {{Name: "server_url", Required: true, Kind: "url"}, {Name: "config_key", Secret: true}, {Name: "urls", Secret: true}, {Name: "tag"},
		{Name: "username"}, {Name: "password", Secret: true}},
	"keep": {{Name: "api_url", Kind: "url", Default: "https://api.keephq.dev"}, {Name: "api_key", Secret: true, Required: true}},
	"onebot": {{Name: "server_url", Required: true, Kind: "url"}, {Name: "access_token", Secret: true},
		{Name: "message_type", Kind: "choice", Choices: []string{"private", "group"}, Default: "private"}, {Name: "target_id", Required: true}},
	"whapi": {{Name: "token", Secret: true, Required: true}, {Name: "to", Required: true}, {Name: "api_url", Kind: "url", Default: "https://gate.whapi.cloud"}},
	"waha":  {{Name: "server_url", Required: true, Kind: "url"}, {Name: "api_key", Secret: true}, {Name: "session", Default: "default"}, {Name: "chat_id", Required: true}},
}

// Types lists the kinds of channel, in the order the console offers them: the signed webhook; chat;
// email and the email services; the services of mainland China; push to phones and homes; other
// messengers; incident tools; SMS.
var Types = []string{"webhook", "slack", "discord", "telegram", "teams", "google_chat", "mattermost", "rocket_chat", "zulip", "webex", "flock",
	"stackfield", "bitrix24", "email", "mailgun", "sendgrid", "resend", "brevo", "feishu", "dingtalk", "wecom", "kook", "serverchan", "pushplus",
	"pushdeer", "pushover", "pushbullet", "pushsafer", "bark", "ntfy", "gotify", "gorush", "techulus_push", "apprise_api", "home_assistant", "matrix",
	"signal", "threema", "line", "onebot", "whapi", "waha", "pagerduty", "opsgenie", "splunk_oncall", "grafana_oncall", "goalert", "pagertree",
	"signl4", "squadcast", "alerta", "keep", "twilio", "sevenio", "46elks", "octopush", "smsc", "smseagle"}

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
	// the third batch: email services, SMS gateways and push
	"mailgun":       "https://api.mailgun.net",
	"mailgun.eu":    "https://api.eu.mailgun.net",
	"sendgrid":      "https://api.sendgrid.com",
	"sendgrid.eu":   "https://api.eu.sendgrid.com",
	"resend":        "https://api.resend.com",
	"brevo":         "https://api.brevo.com",
	"sevenio":       "https://gateway.seven.io",
	"46elks":        "https://api.46elks.com",
	"octopush":      "https://api.octopush.com",
	"techulus_push": "https://push.techulus.com",
	// Slack's Web API, for the channels that take actions from the chat (actions.go)
	"slack": slack.DefaultAPI,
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
	after    time.Duration // how long it asks to wait (HTTP 429), when it says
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
		return &errSend{provider: provider, status: resp.StatusCode, after: retryAfter(resp, reply)}
	}
	if ok != nil && !ok(reply) {
		return &errSend{provider: provider, reason: "the answer says it was not sent"}
	}
	return nil
}

// retryAfter is how long a provider that had too many requests asks to wait: in the header, or as Telegram
// and Discord say it in the answer.
func retryAfter(resp *http.Response, reply []byte) time.Duration {
	if resp.StatusCode != http.StatusTooManyRequests {
		return 0
	}
	h := resp.Header.Get("Retry-After")
	if at, err := http.ParseTime(h); err == nil {
		return max(time.Until(at), 0)
	}
	seconds, _ := strconv.ParseFloat(h, 64)
	if seconds <= 0 {
		var says struct {
			RetryAfter float64 `json:"retry_after"`
			Parameters struct {
				RetryAfter float64 `json:"retry_after"`
			} `json:"parameters"`
		}
		_ = json.Unmarshal(reply, &says)
		seconds = max(says.RetryAfter, says.Parameters.RetryAfter)
	}
	return time.Duration(min(max(seconds, 0), maxRetry.Seconds()) * float64(time.Second))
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
		if get(all, "version", "2") == "1" {
			return sendWebhook(ctx, all, m, asJSON(webhookV1(m)))
		}
		alert := map[string]any{"id": m.Alert, "episode": m.Episode, "severity": m.Severity, "monitor": m.Monitor, "service": m.Service,
			"reason": m.Reason, "url": m.URL}
		if m.Seen != "" {
			alert["seen"] = m.Seen
		}
		if m.Expected != "" {
			alert["expected"] = m.Expected
		}
		if m.Was != "" {
			alert["previous_severity"] = m.Was
		}
		if m.RaisedBy != "" {
			alert["raised_by"] = m.RaisedBy
		}
		body := asJSON(map[string]any{"version": 2, "delivery": m.Delivery, "event": m.Event, "at": m.At, "title": m.Title, "text": m.Text, "alert": alert})
		return sendWebhook(ctx, all, m, body)
	case "slack":
		if actionsOn(all) {
			return sendSlackBot(ctx, all, m)
		}
		return sendSlackWebhook(ctx, all["webhook_url"], m)
	case "discord":
		return post(ctx, "discord", http.MethodPost, all["webhook_url"], "application/json",
			asJSON(map[string]any{"content": trunc(text, 1900), "allowed_mentions": map[string]any{"parse": []string{}}}), nil, nil)
	case "telegram":
		if actionsOn(all) && len(m.Buttons) > 0 {
			return sendTelegramButtons(ctx, all, text, m)
		}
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
		h := map[string]string{"Title": beaconmail.EncodeWord(m.Title), "Priority": get(all, "priority", "4"), "Tags": m.Event}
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
		if remindsOfOpen(m) {
			return errOpenAlready // another create would open a second alert
		}
		ev := map[string]any{"event_type": "resolve", "Id": incidentKey(m)}
		if m.Event != "resolved" {
			ev["event_type"], ev["Title"], ev["Description"] = "create", trunc(m.Title, 500), trunc(orTitle(body(m), m), 4000)
		}
		return post(ctx, "pagertree", http.MethodPost, all["integration_url"], "application/json", asJSON(ev), nil, nil)
	case "signl4":
		if remindsOfOpen(m) {
			return errOpenAlready // another "new" would open a second alert
		}
		ev := map[string]any{"X-S4-ExternalID": incidentKey(m), "X-S4-Status": "resolved"}
		if m.Event != "resolved" {
			ev["X-S4-Status"], ev["Title"], ev["Message"] = "new", trunc(m.Title, 500), trunc(orTitle(body(m), m), 4000)
		}
		return post(ctx, "signl4", http.MethodPost, all["webhook_url"], "application/json", asJSON(ev), nil, nil)
	case "squadcast":
		if remindsOfOpen(m) {
			return errOpenAlready // another trigger would open a second incident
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
	case "mailgun", "sendgrid", "resend", "brevo":
		return sendEmailService(ctx, typ, all, m)
	case "sevenio", "46elks", "octopush", "smsc", "smseagle":
		return sendSMS(ctx, typ, all, text)
	case "techulus_push":
		push := map[string]any{"title": clip(m.Title, 250), "body": trunc(orTitle(m.Text, m), 4000), "timeSensitive": m.Event != "resolved" && m.Event != "test"}
		if m.URL != "" {
			push["link"] = m.URL
		}
		if c := all["channel"]; c != "" {
			push["channel"] = c
		}
		return post(ctx, "techulus_push", http.MethodPost, apiURLs["techulus_push"]+"/api/v1/notify", "application/json", asJSON(push),
			map[string]string{"x-api-key": all["api_key"]}, jsonOK("success", true))
	case "stackfield":
		return post(ctx, "stackfield", http.MethodPost, all["webhook_url"], "application/json", asJSON(map[string]any{"Title": trunc(text, 4000)}), nil, nil)
	case "bitrix24":
		u := strings.TrimSuffix(all["webhook_url"], "/") + "/im.message.add.json"
		return post(ctx, "bitrix24", http.MethodPost, u, "application/json",
			asJSON(map[string]any{"DIALOG_ID": all["dialog_id"], "MESSAGE": trunc(text, 20000), "URL_PREVIEW": "N"}), nil, bitrixOK)
	case "apprise_api":
		return sendAppriseAPI(ctx, all, m)
	case "keep":
		return sendKeep(ctx, all, m)
	case "onebot":
		return sendOneBot(ctx, all, text)
	case "whapi":
		u := strings.TrimSuffix(get(all, "api_url", "https://gate.whapi.cloud"), "/") + "/messages/text"
		return post(ctx, "whapi", http.MethodPost, u, "application/json", asJSON(map[string]any{"to": all["to"], "body": trunc(text, 4000)}),
			map[string]string{"Authorization": "Bearer " + all["token"]}, jsonOK("sent", true))
	case "waha":
		var h map[string]string
		if k := all["api_key"]; k != "" {
			h = map[string]string{"X-Api-Key": k}
		}
		return post(ctx, "waha", http.MethodPost, strings.TrimSuffix(all["server_url"], "/")+"/api/sendText", "application/json",
			asJSON(map[string]any{"session": get(all, "session", "default"), "chatId": all["chat_id"], "text": trunc(text, 4000)}), h, nil)
	}
	return &errSend{provider: typ, reason: "unknown channel type"}
}

// errOpenAlready is a reminder of an alert that an incident tool has open already, and takes only as a new
// one: nothing is sent, and the tool goes on calling people by its own rules.
var errOpenAlready = errors.New("the alert is open there already")

// remindsOfOpen reports whether a message only reminds of an alert that its channel was told of before.
func remindsOfOpen(m Message) bool { return !m.First && m.Event == bridge.EventReminder }

// incidentTools are the channels that keep an incident for each key. What comes with the key of one that is
// open is added to it, and calls nobody who has acknowledged it there. So a notice that must call people
// again opens an incident of its own (Service.incident), and a recovery closes them all (Service.send).
//
// Two of them can call people again for an incident they have. Alerta opens an acknowledged alert again
// when its severity rises, which a rise makes use of. Opsgenie's unacknowledge starts the notifications
// over, but only of an alert that is acknowledged, and it answers 202 whether it did or not.
var incidentTools = map[string]bool{"pagerduty": true, "opsgenie": true, "splunk_oncall": true, "grafana_oncall": true, "goalert": true, "pagertree": true,
	"signl4": true, "squadcast": true, "alerta": true, "keep": true}

// incidentKey names an alert's incident in an incident tool (PagerDuty's dedup_key, Opsgenie's alias,
// Splunk On-Call's entity_id, Grafana OnCall's alert_uid, GoAlert's dedup, PagerTree's Id, SIGNL4's
// X-S4-ExternalID, Squadcast's event_id, Alerta's event, Keep's fingerprint): that of an episode's first
// incident, with a number for each after it, so that a recovery closes what was opened, and new for the
// alert's next episode. A test has its own.
func incidentKey(m Message) string {
	if m.Alert == "" {
		return "beacon-test-" + m.Delivery
	}
	key := "beacon-" + m.Alert
	if m.Episode != "" {
		key += "-" + m.Episode
	}
	if m.Incident > 1 {
		key += "-" + strconv.Itoa(m.Incident)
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

// webhookNotice is version 1 of the webhook's payload: a firing or a recovery, by the alert's own title.
type webhookNotice struct {
	Version  int          `json:"version"`
	Delivery string       `json:"delivery"`
	Event    string       `json:"event"`
	At       time.Time    `json:"at"`
	Alert    webhookAlert `json:"alert"`
}

type webhookAlert struct {
	ID       string `json:"id"`
	Episode  string `json:"episode"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	RaisedBy string `json:"raised_by,omitempty"`
	URL      string `json:"url,omitempty"`
}

// webhookV1 is a message in version 1, in which an alert that still fires is told as firing again.
func webhookV1(m Message) webhookNotice {
	n := webhookNotice{Version: 1, Delivery: m.Delivery, Event: bridge.EventFiring, At: m.At.UTC(),
		Alert: webhookAlert{ID: m.Alert, Episode: m.Episode, Severity: m.Severity, Title: cmp.Or(m.Subject, m.Title), RaisedBy: m.RaisedBy, URL: m.URL}}
	if m.Event == bridge.EventResolved || m.Event == "test" {
		n.Event = m.Event
	}
	return n
}

func sendWebhook(ctx context.Context, all map[string]string, m Message, body []byte) error {
	if !notify.ValidWebhookURL(all["url"]) {
		return &errSend{provider: "webhook", reason: "invalid endpoint"}
	}
	return post(ctx, "webhook", http.MethodPost, all["url"], "application/json", body,
		map[string]string{"X-Beacon-Signature": notify.SignWebhook(all["signing_secret"], body), "X-Beacon-Delivery": m.Delivery}, nil)
}

// sendSlackWebhook posts to an incoming webhook. Slack's own says ok when it took the message: any other
// answer comes from something in between. What only speaks its format may say what it likes.
func sendSlackWebhook(ctx context.Context, u string, m Message) error {
	took := func(reply []byte) bool { return string(bytes.TrimSpace(reply)) == "ok" }
	if !notify.ValidSlackWebhookURL(u) {
		took = nil
	}
	return post(ctx, "slack", http.MethodPost, u, "application/json", notify.SlackMessage(trunc(m.Title+"\n"+m.Text, slackText), m.URL, "Open"), nil, took)
}

// slackText is how long a message to Slack may be: a block of text has at most 3000 characters.
const slackText = 2900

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

// sendMail sends the message by SMTP with Beacon's mailer code (package mail), with STARTTLS, implicit
// TLS or neither: one message to every address in to.
func sendMail(ctx context.Context, f map[string]string, m Message) error {
	port, _ := strconv.Atoi(get(f, "port", "587"))
	srv := beaconmail.Server{Host: f["host"], Port: port, Security: get(f, "security", beaconmail.StartTLS), Username: f["username"], Password: f["password"]}
	from, err := netmail.ParseAddress(f["from"])
	if err != nil {
		return &errSend{provider: "email", reason: "the sender is not an email address"}
	}
	var to []netmail.Address
	var rcpt []string
	for _, a := range strings.Split(f["to"], ",") {
		if a = strings.TrimSpace(a); a == "" {
			continue
		}
		addr, err := netmail.ParseAddress(a)
		if err != nil {
			return &errSend{provider: "email", reason: "a recipient is not an email address"}
		}
		to, rcpt = append(to, *addr), append(rcpt, addr.Address)
	}
	msg, err := beaconmail.Message{From: *from, To: to, Subject: m.Title, Date: m.At.UTC(), Text: body(m)}.Bytes()
	if err != nil {
		return &errSend{provider: "email", reason: "the message could not be written"}
	}
	if err := beaconmail.Send(ctx, srv, from.Address, rcpt, msg); err != nil {
		var me *beaconmail.Error
		if errors.As(err, &me) {
			return &errSend{provider: "email", reason: me.Reason}
		}
		return &errSend{provider: "email", reason: "the message could not be sent"}
	}
	return nil
}

// sendEmailService sends the message as an email through an email service's HTTP API, in place of SMTP:
// the title as the subject and the text, with the link, as the body, from the sender to every recipient.
func sendEmailService(ctx context.Context, typ string, all map[string]string, m Message) error {
	from, err := netmail.ParseAddress(all["from"])
	if err != nil {
		return &errSend{provider: typ, reason: "the sender is not an email address"}
	}
	to := emailAddresses(all["to"])
	text := orTitle(body(m), m)
	switch typ {
	case "mailgun":
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		_ = w.WriteField("from", addressText(from))
		for _, a := range to {
			_ = w.WriteField("to", addressText(a))
		}
		_ = w.WriteField("subject", m.Title)
		_ = w.WriteField("text", text)
		_ = w.Close()
		u := regional("mailgun", get(all, "region", "us")) + "/v3/" + url.PathEscape(all["domain"]) + "/messages"
		return post(ctx, "mailgun", http.MethodPost, u, w.FormDataContentType(), b.Bytes(), map[string]string{"Authorization": basicAuth("api", all["api_key"])}, nil)
	case "sendgrid":
		mail := map[string]any{"personalizations": []any{map[string]any{"to": emailObjects(to)}}, "from": emailObjects([]*netmail.Address{from})[0],
			"subject": m.Title, "content": []any{map[string]string{"type": "text/plain", "value": text}}}
		return post(ctx, "sendgrid", http.MethodPost, regional("sendgrid", get(all, "region", "us"))+"/v3/mail/send", "application/json", asJSON(mail),
			map[string]string{"Authorization": "Bearer " + all["api_key"]}, nil)
	case "resend":
		rcpt := []string{}
		for _, a := range to {
			rcpt = append(rcpt, addressText(a))
		}
		return post(ctx, "resend", http.MethodPost, apiURLs["resend"]+"/emails", "application/json",
			asJSON(map[string]any{"from": addressText(from), "to": rcpt, "subject": m.Title, "text": text}), map[string]string{"Authorization": "Bearer " + all["api_key"]}, nil)
	case "brevo":
		// Brevo wants an HTML body even beside plain text: the text, escaped, its lines kept apart
		page := "<p>" + strings.ReplaceAll(html.EscapeString(text), "\n", "<br>\n") + "</p>"
		mail := map[string]any{"sender": emailObjects([]*netmail.Address{from})[0], "to": emailObjects(to), "subject": m.Title, "textContent": text,
			"htmlContent": page}
		return post(ctx, "brevo", http.MethodPost, apiURLs["brevo"]+"/v3/smtp/email", "application/json", asJSON(mail), map[string]string{"api-key": all["api_key"]}, nil)
	}
	return &errSend{provider: typ, reason: "unknown channel type"}
}

// emailAddresses are a comma-separated setting's email addresses, as check accepts them.
func emailAddresses(s string) []*netmail.Address {
	var out []*netmail.Address
	for _, a := range list(s) {
		if addr, err := netmail.ParseAddress(a); err == nil {
			out = append(out, addr)
		}
	}
	return out
}

// emailObjects are addresses as JSON APIs take them: the address, and the name when there is one.
func emailObjects(as []*netmail.Address) []map[string]string {
	out := []map[string]string{}
	for _, a := range as {
		o := map[string]string{"email": a.Address}
		if a.Name != "" {
			o["name"] = clip(a.Name, 70)
		}
		out = append(out, o)
	}
	return out
}

// addressText is an address as a header has it: the address alone, or the name and the address, the name
// quoted (and encoded, beyond ASCII) as RFC 5322 asks.
func addressText(a *netmail.Address) string {
	if a.Name == "" {
		return a.Address
	}
	return a.String()
}

func basicAuth(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

// sendSMS sends text (the title, the text and the link, on lines of their own) as a text message through
// an SMS gateway, to every number in to.
func sendSMS(ctx context.Context, typ string, all map[string]string, text string) error {
	to := list(all["to"])
	switch typ {
	case "sevenio":
		form := url.Values{"to": {strings.Join(to, ",")}, "text": {trunc(text, 1500)}}
		if f := all["from"]; f != "" {
			form.Set("from", f)
		}
		// seven.io says in its answer whether it sent: success 100, or a code of its own
		return post(ctx, "sevenio", http.MethodPost, apiURLs["sevenio"]+"/api/sms", "application/x-www-form-urlencoded", []byte(form.Encode()),
			map[string]string{"X-Api-Key": all["api_key"], "Accept": "application/json"}, jsonOK("success", "100"))
	case "46elks":
		form := url.Values{"from": {all["from"]}, "to": {strings.TrimSpace(all["to"])}, "message": {trunc(text, 1500)}}
		return post(ctx, "46elks", http.MethodPost, apiURLs["46elks"]+"/a1/sms", "application/x-www-form-urlencoded", []byte(form.Encode()),
			map[string]string{"Authorization": basicAuth(all["username"], all["password"])}, nil)
	case "octopush":
		rcpt := []map[string]string{}
		for _, n := range to {
			rcpt = append(rcpt, map[string]string{"phone_number": n})
		}
		// purpose alert: a transactional message, which needs no STOP mention
		msg := map[string]any{"recipients": rcpt, "text": clip(text, 1224), "type": get(all, "sms_type", "sms_premium"), "purpose": "alert"}
		if s := all["sender"]; s != "" {
			msg["sender"] = s
		}
		return post(ctx, "octopush", http.MethodPost, apiURLs["octopush"]+"/v1/public/sms-campaign/send", "application/json", asJSON(msg),
			map[string]string{"api-key": all["api_key"], "api-login": all["api_login"]}, nil)
	case "smsc":
		form := url.Values{"login": {all["login"]}, "psw": {all["password"]}, "phones": {strings.Join(to, ",")}, "mes": {clip(text, 1000)},
			"charset": {"utf-8"}, "fmt": {"3"}}
		if s := all["sender"]; s != "" {
			form.Set("sender", s)
		}
		u := strings.TrimSuffix(get(all, "server_url", "https://smsc.ru"), "/") + "/sys/send.php"
		return post(ctx, "smsc", http.MethodPost, u, "application/x-www-form-urlencoded", []byte(form.Encode()), nil, smscOK)
	case "smseagle":
		u := strings.TrimSuffix(all["server_url"], "/") + "/api/v2/messages/sms"
		return post(ctx, "smseagle", http.MethodPost, u, "application/json", asJSON(map[string]any{"to": to, "text": trunc(text, 1500)}),
			map[string]string{"access-token": all["access_token"]}, smsEagleOK)
	}
	return &errSend{provider: typ, reason: "unknown channel type"}
}

// smscOK says whether SMSC took a message: an id and no error, since some errors come with an id too.
func smscOK(b []byte) bool {
	var v struct {
		ID        json.RawMessage `json:"id"`
		Error     string          `json:"error"`
		ErrorCode json.RawMessage `json:"error_code"`
	}
	return json.Unmarshal(b, &v) == nil && len(v.ID) > 0 && v.Error == "" && v.ErrorCode == nil
}

// smsEagleOK says whether an SMSEagle device took a message: an answer per recipient, one of them at
// least queued.
func smsEagleOK(b []byte) bool {
	var v []struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(b, &v) != nil {
		return false
	}
	for _, m := range v {
		if m.Status == "queued" {
			return true
		}
	}
	return false
}

// sendAppriseAPI asks an Apprise API server to notify the services of a saved configuration (by its key)
// or the URLs given, of the tags when set; Apprise's type follows the alert.
func sendAppriseAPI(ctx context.Context, all map[string]string, m Message) error {
	kind := "warning"
	switch {
	case m.Event == "resolved":
		kind = "success"
	case m.Event == "test" || m.Severity == "info":
		kind = "info"
	case m.Severity == "critical":
		kind = "failure"
	}
	n := map[string]any{"title": clip(m.Title, 250), "body": trunc(orTitle(body(m), m), 32000), "type": kind, "format": "text"}
	if t := all["tag"]; t != "" {
		n["tag"] = t
	}
	u := strings.TrimSuffix(all["server_url"], "/") + "/notify"
	if k := all["config_key"]; k != "" {
		u += "/" + url.PathEscape(k)
	} else {
		n["urls"] = all["urls"]
	}
	h := map[string]string{"Accept": "application/json"}
	if all["username"] != "" || all["password"] != "" {
		h["Authorization"] = basicAuth(all["username"], all["password"])
	}
	return post(ctx, "apprise_api", http.MethodPost, u, "application/json", asJSON(n), h, nil)
}

// sendKeep sends an alert to Keep's alerts API, keyed by its fingerprint, so that the recovery, with
// status resolved, resolves what the firing opened.
func sendKeep(ctx context.Context, all map[string]string, m Message) error {
	severity := "warning"
	switch {
	case m.Event == "test" || m.Severity == "info":
		severity = "info"
	case m.Severity == "critical":
		severity = "critical"
	}
	status := "firing"
	if m.Event == "resolved" {
		status = "resolved"
	}
	alert := map[string]any{"name": clip(m.Title, 250), "status": status, "severity": severity, "fingerprint": incidentKey(m),
		"description": trunc(orTitle(body(m), m), 4000), "source": []string{"beacon"}, "lastReceived": m.At.UTC().Format(time.RFC3339)}
	if m.URL != "" {
		alert["url"] = m.URL
	}
	if m.Service != "" {
		alert["service"] = trunc(m.Service, 250)
	}
	u := strings.TrimSuffix(get(all, "api_url", "https://api.keephq.dev"), "/") + "/alerts/event"
	return post(ctx, "keep", http.MethodPost, u, "application/json", asJSON(alert), map[string]string{"X-API-KEY": all["api_key"]}, nil)
}

// sendOneBot sends text, as plain text, to a QQ user or group through a OneBot v11 server's send_msg.
func sendOneBot(ctx context.Context, all map[string]string, text string) error {
	id, _ := strconv.ParseInt(all["target_id"], 10, 64)
	typ := get(all, "message_type", "private")
	msg := map[string]any{"message_type": typ, "message": trunc(text, 4000), "auto_escape": true}
	if typ == "group" {
		msg["group_id"] = id
	} else {
		msg["user_id"] = id
	}
	var h map[string]string
	if t := all["access_token"]; t != "" {
		h = map[string]string{"Authorization": "Bearer " + t}
	}
	// OneBot answers 200 whether it sent or not: status ok and retcode 0 say it did
	return post(ctx, "onebot", http.MethodPost, strings.TrimSuffix(all["server_url"], "/")+"/send_msg", "application/json", asJSON(msg), h,
		func(b []byte) bool {
			var v struct {
				Status  string `json:"status"`
				Retcode *int   `json:"retcode"`
			}
			return json.Unmarshal(b, &v) == nil && v.Status == "ok" && v.Retcode != nil && *v.Retcode == 0
		})
}

// bitrixOK says whether Bitrix24 took a message: a result that is not false, and no error.
func bitrixOK(b []byte) bool {
	var v struct {
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	return json.Unmarshal(b, &v) == nil && len(v.Result) > 0 && string(v.Result) != "false" && string(v.Result) != "null" && v.Error == ""
}
