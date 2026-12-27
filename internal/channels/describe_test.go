package channels

import (
	"slices"
	"strings"
	"testing"
)

// TestDescribe: a type's line names each of its fields, and what is asked beyond them is of a type there is.
func TestDescribe(t *testing.T) {
	for _, typ := range Types {
		line := Describe(typ)
		for _, f := range Providers[typ] {
			if !strings.Contains(line, f.Name) {
				t.Errorf("%s says nothing of %s: %s", typ, f.Name, line)
			}
		}
	}
	for typ := range alsoAsked {
		if Providers[typ] == nil {
			t.Errorf("there is no %s", typ)
		}
	}
	if got, want := Describe("telegram"), "settings: chat_id (required), api_url (url, https://api.telegram.org by default), actions (off or on, off by default); secrets: bot_token (required)"; got != want {
		t.Errorf("telegram: %s", got)
	}
	if Describe("pigeon") != "" {
		t.Error("a type there is not")
	}
	for text, want := range map[string][]string{"add a Telegram channel": {"telegram"}, "Google Chat, PagerDuty": {"google_chat", "pagerduty"}, "googlechat": {"google_chat"}, "add a channel": nil} {
		if got := Named(text); !slices.Equal(got, want) {
			t.Errorf("%q names %v", text, got)
		}
	}
}
