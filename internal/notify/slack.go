package notify

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

var slackWebhookPath = regexp.MustCompile(`^/services/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+$`)

// ValidSlackWebhookURL accepts the official Slack and GovSlack incoming webhook endpoints.
func ValidSlackWebhookURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || !validWebhookURL(raw, u) || u.Scheme != "https" || u.Port() != "" || u.ForceQuery || u.RawQuery != "" || u.RawPath != "" {
		return false
	}
	switch strings.ToLower(u.Host) {
	case "hooks.slack.com", "hooks.slack-gov.com":
	default:
		return false
	}
	return slackWebhookPath.MatchString(u.Path)
}

type slackText struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	Verbatim bool   `json:"verbatim,omitempty"`
}

type slackSection struct {
	Type string    `json:"type"`
	Text slackText `json:"text"`
}

// SlackMessage renders a plain-text incident title with an optional, generated link. Only the
// link section uses Slack markup, and it contains no text from the alert itself.
func SlackMessage(heading, incidentURL, openLabel string) []byte {
	msg := struct {
		Text        string         `json:"text"`
		Markdown    bool           `json:"mrkdwn"`
		UnfurlLinks bool           `json:"unfurl_links"`
		UnfurlMedia bool           `json:"unfurl_media"`
		Blocks      []slackSection `json:"blocks"`
	}{
		Text:   heading,
		Blocks: []slackSection{{Type: "section", Text: slackText{Type: "plain_text", Text: heading}}},
	}
	if ValidWebhookURL(incidentURL) && !strings.ContainsAny(incidentURL, "<>|") {
		msg.Blocks = append(msg.Blocks, slackSection{Type: "section", Text: slackText{
			Type: "mrkdwn", Text: "<" + incidentURL + "|" + openLabel + ">", Verbatim: true,
		}})
	}
	body, _ := json.Marshal(msg)
	return body
}
