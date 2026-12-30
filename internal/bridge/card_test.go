package bridge

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/store"
)

// laidOut is a card's elements in order: a block's text, "---" for a rule, and a row's labels in brackets.
func laidOut(t *testing.T, c feishu.Card) []string {
	t.Helper()
	var out []string
	for _, x := range c["body"].(map[string]any)["elements"].([]any) {
		el := x.(map[string]any)
		switch el["tag"] {
		case "markdown":
			out = append(out, el["content"].(string))
		case "hr":
			out = append(out, "---")
		case "column_set":
			var labels []string
			for _, col := range el["columns"].([]any) {
				b := col.(map[string]any)["elements"].([]any)[0].(map[string]any)
				label, ok := b["text"].(map[string]any)
				if !ok {
					label = b["placeholder"].(map[string]any)
				}
				labels = append(labels, label["content"].(string))
			}
			out = append(out, "["+strings.Join(labels, "] [")+"]")
		default:
			t.Fatalf("an element that no card has: %v", el)
		}
	}
	return out
}

// TestCardIsShort: a card says what is wrong, who has it, what became of telling the agents and the latest note, then
// what to do about it. How people were told, earlier notes and sessions are on the alert's page.
func TestCardIsShort(t *testing.T) {
	e := newEnv(t)
	withPages(t, e)
	w := hook("firing", "critical", "f1")
	w.GroupLabels["service"], w.CommonLabels["service"] = "git.example.com", "git.example.com" // as the title has it
	if err := e.b.HandleWebhook(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	g, _ := e.st.Group(GroupID(w.GroupKey))
	const (
		body  = "No answer from 2 locations\n**Locations**: ✅ cn-shanghai-bgp  ❌ us-los-angeles"
		links = "[Open alert] [Open runbook] [Open dashboard]"
	)
	check := func(what string, want ...string) {
		t.Helper()
		if got := laidOut(t, e.b.card(t.Context(), &g)); !slices.Equal(got, want) {
			t.Errorf("%s:\n%s\nwant:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	check("it fires", body, "---", "[Acknowledge] [Silence]", links)

	at := e.now
	g.Buzzed, g.Pushed, g.ReceiptAt, g.Receipt = at, at, at, "rc1"
	g.Agents = []store.AgentCall{{Hook: "claude-oncall", Kind: "webhook", Event: "firing", Status: "ok", At: at, Done: at}}
	g.Notes = []store.Note{{By: "alice", Via: "api", At: at, Text: "one"}, {By: "claude", Via: "mcp", At: at, Text: "two\nlines"}}
	s := store.SessionRecord{ID: at.UTC().Format("20060102-150405") + "-aaaaaa-1", Agent: "claude", Via: "ssh", Machine: "edge-1", Kind: "exec", Command: "uptime",
		Run: g.ID + "/d-1", Started: at, Ended: at.Add(time.Second)}
	if err := e.st.PutSession(s); err != nil {
		t.Fatal(err)
	}
	const (
		agents = "**Agents**\nAlert delivered to callback claude-oncall at 10-30 10:00"
		note   = "**Notes**\nclaude (MCP, 10-30 10:00): two lines"
	)
	check("people and an agent were told", body, agents, note, "---", "[Acknowledge] [Silence]", links)

	g.Ack = &store.Ack{By: "Alice", Via: "feishu", At: at, Kind: "person", Severity: "critical", Note: "restarting it"}
	check("Alice has it", body, "<font color='grey'>Acknowledged by Alice at 10-30 10:00 via Feishu\nNote: restarting it</font>",
		agents, note, "---", "[Silence]", links)

	g.Labels["service"], g.Common["service"] = "forge", "forge"
	g.Ack, g.Agents, g.Notes = nil, nil, nil
	check("the title does not name the service", "No answer from 2 locations\n**Service**: forge\n**Locations**: ✅ cn-shanghai-bgp  ❌ us-los-angeles",
		"---", "[Acknowledge] [Silence]", links)

	g.Labels["service"], g.Common["service"] = "git.example.com", "git.example.com"
	g.Status, g.ResolvedAt = "resolved", at.Add(time.Minute)
	check("it is over", "No answer from 2 locations", "---", links)
}
