package feishu

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	lark "github.com/larksuite/oapi-sdk-go/v3"
)

func TestCardJSON(t *testing.T) {
	c := NewCard(Header("git.linkos.io is down", "since 10:00", Red, Tag("critical", "red")),
		Markdown("**Service** git"),
		nil, // skipped
		Row(Button("Ack", "primary_filled", map[string]any{"a": "ack", "g": "abc"}), LinkButton("Runbook", "https://example.com"), nil),
		NoteForm("ack_note", "Note", "Ack with note", map[string]any{"a": "note", "g": "abc"}),
	)
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		`"schema":"2.0"`, `"update_multi":true`, `"template":"red"`, `"text_tag_list"`,
		`"behaviors":[{"type":"callback","value":{"a":"ack","g":"abc"}}]`,
		`"default_url":"https://example.com"`, `"form_action_type":"submit"`, `"name":"note"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
	els := c["body"].(map[string]any)["elements"].([]any)
	if len(els) != 3 {
		t.Errorf("nil elements should be dropped: %d", len(els))
	}
	if Row(nil) != nil {
		t.Error("an empty row should be nil")
	}
}

func TestToSDK(t *testing.T) {
	r := toSDK(Response{Toast: "done", Card: Card{"schema": "2.0"}})
	if r.Toast.Type != "info" || r.Toast.Content != "done" || r.Card.Type != "raw" {
		t.Errorf("%+v", r)
	}
	if r := toSDK(Response{}); r.Toast != nil || r.Card != nil {
		t.Errorf("empty response: %+v", r)
	}
}

// TestSendCard: a card goes to a group by its chat_id and to a person by their open_id, each send is counted, and an
// error says Feishu's code.
func TestSendCard(t *testing.T) {
	var got []string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/tenant_access_token/internal") {
			fmt.Fprint(w, `{"code": 0, "msg": "ok", "tenant_access_token": "t-1", "expire": 7200}`)
			return
		}
		var in struct {
			ReceiveID string `json:"receive_id"`
			MsgType   string `json:"msg_type"`
			UUID      string `json:"uuid"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		got = append(got, fmt.Sprint(r.Method, " ", r.URL.Path, " ", r.URL.Query().Get("receive_id_type"), " ", in.ReceiveID, " ", in.MsgType, " ", in.UUID))
		if in.ReceiveID == "ou_gone" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"code": 230013, "msg": "Bot has NO availability to this user."}`)
			return
		}
		fmt.Fprint(w, `{"code": 0, "msg": "success", "data": {"message_id": "om_1"}}`)
	}))
	t.Cleanup(hs.Close)
	calls := 0
	c := &Client{c: lark.NewClient("cli_send_card", "s", lark.WithOpenBaseUrl(hs.URL)), count: func() { calls++ }}
	for _, to := range []string{"oc_1", "ou_a"} {
		if id, err := c.SendCard(context.Background(), to, Card{"schema": "2.0"}, "key-"+to); err != nil || id != "om_1" {
			t.Errorf("to %s: %q %v", to, id, err)
		}
	}
	if _, err := c.SendCard(context.Background(), "ou_gone", Card{}, ""); err == nil || !strings.Contains(err.Error(), "code 230013") {
		t.Errorf("outside the app's availability: %v", err)
	}
	want := []string{
		"POST /open-apis/im/v1/messages chat_id oc_1 interactive key-oc_1",
		"POST /open-apis/im/v1/messages open_id ou_a interactive key-ou_a",
		"POST /open-apis/im/v1/messages open_id ou_gone interactive ",
	}
	if !slices.Equal(got, want) || calls != 3 {
		t.Errorf("%d calls: %q", calls, got)
	}
}
