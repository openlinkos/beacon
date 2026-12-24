package notify

import (
	"encoding/json"
	"strings"
	"testing"
)

const slackFixtureURL = "https://hooks.slack.com/services/T_FIXTURE/B_FIXTURE/webhook-secret-marker"

func TestSlackWebhookURL(t *testing.T) {
	for _, raw := range []string{slackFixtureURL, strings.Replace(slackFixtureURL, "slack.com", "slack-gov.com", 1)} {
		if !ValidSlackWebhookURL(raw) {
			t.Error("a standard Slack webhook was rejected")
		}
	}
	for name, raw := range map[string]string{
		"cleartext": strings.Replace(slackFixtureURL, "https:", "http:", 1),
		"userinfo":  strings.Replace(slackFixtureURL, "hooks.", "alice@hooks.", 1),
		"lookalike": strings.Replace(slackFixtureURL, "slack.com", "slack.com.example.com", 1),
		"port":      strings.Replace(slackFixtureURL, "slack.com", "slack.com:8443", 1),
		"query":     slackFixtureURL + "?unexpected=1",
		"fragment":  slackFixtureURL + "#unexpected",
		"encoded":   strings.Replace(slackFixtureURL, "/T_", "/T%2f_", 1),
		"extra":     slackFixtureURL + "/extra",
	} {
		t.Run(name, func(t *testing.T) {
			if ValidSlackWebhookURL(raw) {
				t.Error("invalid Slack endpoint was accepted")
			}
		})
	}
}

func TestSlackMessageSeparatesAlertTextFromLinkMarkup(t *testing.T) {
	const title = "Firing · Critical\nrelay <@TECH> <!channel> & API"
	const incident = "https://beacon.example.com/workspace/sign-in?next=%2Fconsole%2Falerts%2Fdemo"
	for _, tc := range []struct {
		url   string
		count int
	}{{incident, 2}, {incident + "|<!channel", 1}, {"", 1}} {
		var msg struct {
			Text   string         `json:"text"`
			Blocks []slackSection `json:"blocks"`
			MD     bool           `json:"mrkdwn"`
			Unfurl bool           `json:"unfurl_links"`
		}
		if err := json.Unmarshal(SlackMessage(title, tc.url, "Open alert"), &msg); err != nil {
			t.Fatal(err)
		}
		if msg.Text != title || msg.MD || msg.Unfurl || len(msg.Blocks) != tc.count || msg.Blocks[0].Text != (slackText{Type: "plain_text", Text: title}) {
			t.Fatalf("alert title or fallback is not plain text: %+v", msg)
		}
		if tc.count == 2 && msg.Blocks[1].Text != (slackText{Type: "mrkdwn", Text: "<" + incident + "|Open alert>", Verbatim: true}) {
			t.Fatalf("wrong incident link: %+v", msg.Blocks[1])
		}
	}
}
