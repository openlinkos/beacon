package slack

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBlocksAndTheirReplacement(t *testing.T) {
	buttons := []Button{{Text: "Acknowledge", ActionID: "beacon_ack", Value: "beacon:ack:g:e", Primary: true}, {Text: "Silence 1h", ActionID: "beacon_silence_1h", Value: "beacon:silence:g:e:1h"}}
	blocks := Blocks("<!channel> [Firing] Shop is down", "https://beacon.example.com/alerts/g", "Open", nil, buttons)
	raw := []byte(mustJSON(blocks))
	if len(blocks) != 3 || !strings.Contains(string(raw), `"text":"<!channel> [Firing] Shop is down","type":"plain_text"`) ||
		!strings.Contains(string(raw), `<https://beacon.example.com/alerts/g|Open>`) || !strings.Contains(string(raw), `"style":"primary"`) {
		t.Fatalf("blocks: %s", raw)
	}
	if got := Blocks("x", "javascript:alert(1)", "Open", nil, nil); len(got) != 1 {
		t.Errorf("a link that is not http(s): %v", got)
	}
	var sent []json.RawMessage
	_ = json.Unmarshal(raw, &sent)
	after := Replace(sent, []string{"Acknowledged by Alice at 12-07 10:00 via Slack"}, buttons[1:])
	out, _ := json.Marshal(after)
	if len(after) != 4 || strings.Count(string(out), ActionsBlock) != 1 || strings.Contains(string(out), "beacon_ack") || !strings.Contains(string(out), "Acknowledged by Alice") {
		t.Fatalf("replaced: %s", out)
	}
	var again []json.RawMessage
	_ = json.Unmarshal(out, &again)
	if final := Replace(again, []string{"Silenced until 12-07 11:00 by Alice"}, nil); len(final) != 3 || strings.Contains(mustJSON(final), "Acknowledged by Alice") {
		t.Errorf("replaced again: %s", mustJSON(final))
	}
	if Escape("<@U1> & <!here>") != "&lt;@U1&gt; &amp; &lt;!here&gt;" {
		t.Error(Escape("<@U1> & <!here>"))
	}
}

func mustJSON(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSpace(b.String())
}

func TestWebAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Authorization") != "Bearer xoxb-secret":
			_, _ = io.WriteString(w, `{"ok":false,"error":"invalid_auth"}`)
		case r.URL.Path == "/api/chat.postMessage":
			_, _ = io.WriteString(w, `{"ok":true,"channel":"C1","ts":"1.2"}`)
		case r.URL.Path == "/api/chat.update":
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			_, _ = io.WriteString(w, `{"ok":false,"error":"channel_not_found"}`)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c := &Client{API: srv.URL + "/api", Token: "xoxb-secret"}
	if ts, err := c.PostMessage(ctx, "C1", "x", nil); err != nil || ts != "1.2" {
		t.Errorf("post: %q %v", ts, err)
	}
	var e *Error
	if err := c.Update(ctx, "C1", "1.2", "x", nil); !errors.As(err, &e) || e.Code != "ratelimited" || e.RetryAfter.Seconds() != 7 {
		t.Errorf("rate limited: %v", err)
	}
	if err := c.PostEphemeral(ctx, "C9", "U1", "x"); !errors.As(err, &e) || e.Code != "channel_not_found" {
		t.Errorf("refused: %v", err)
	}
	if _, err := (&Client{API: srv.URL + "/api", Token: "xapp-wrong"}).Open(ctx); !errors.As(err, &e) || e.Code != "invalid_auth" || strings.Contains(err.Error(), "xapp") {
		t.Errorf("open: %v", err)
	}
}
