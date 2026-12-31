package bridge

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/store"
)

// laidOut is a card as people read it: its title with the tag and the colour of the header, the lines of its text,
// "---" for a rule, and in brackets a row's links and its list with what there is to choose.
func laidOut(t *testing.T, c feishu.Card) []string {
	t.Helper()
	text := func(x any) string { return x.(map[string]any)["content"].(string) }
	h := c["header"].(map[string]any)
	head := text(h["title"])
	if tags, ok := h["text_tag_list"].([]any); ok {
		for _, tag := range tags {
			head += " [" + text(tag.(map[string]any)["text"]) + "]"
		}
	}
	if len(h) > 3 {
		t.Errorf("the header has more than a title, a colour and a tag: %v", h)
	}
	out := []string{head + " " + h["template"].(string)}
	for _, x := range c["body"].(map[string]any)["elements"].([]any) {
		el := x.(map[string]any)
		switch el["tag"] {
		case "markdown":
			out = append(out, strings.Split(el["content"].(string), "\n")...)
		case "hr":
			out = append(out, "---")
		case "column_set":
			var labels []string
			for _, col := range el["columns"].([]any) {
				b := col.(map[string]any)["elements"].([]any)[0].(map[string]any)
				if b["tag"] != "select_static" {
					labels = append(labels, text(b["text"]))
					continue
				}
				var options []string
				for _, o := range b["options"].([]any) {
					options = append(options, text(o.(map[string]any)["text"]))
				}
				labels = append(labels, text(b["placeholder"])+": "+strings.Join(options, ", "))
			}
			out = append(out, "["+strings.Join(labels, "] [")+"]")
		default:
			t.Fatalf("an element that no card has: %v", el)
		}
	}
	return out
}

// TestCardIsShort: a card is a list of lines, each with its label: what is wrong and since when, who has it and how
// the jobs run for it went, then what to do about it. How people and agents were told, the notes and the sessions are
// on the alert's page.
func TestCardIsShort(t *testing.T) {
	e := newEnv(t)
	withPages(t, e)
	w := hook("firing", "critical", "f1")
	w.GroupLabels["service"], w.CommonLabels["service"] = "git.example.com", "git.example.com" // as the title has it
	if err := e.b.HandleWebhook(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	fired, _ := e.st.Group(GroupID(w.GroupKey))
	at := e.now
	s := store.SessionRecord{ID: at.UTC().Format("20060102-150405") + "-aaaaaa-1", Agent: "claude", Via: "ssh", Machine: "edge-1", Kind: "exec", Command: "uptime",
		Run: fired.ID + "/d-1", Started: at, Ended: at.Add(time.Second)}
	if err := e.st.PutSession(s); err != nil {
		t.Fatal(err)
	}
	const (
		title       = "git.example.com is down [Critical] "
		started     = "**Started**: 10-30 09:58"
		object      = "**Object**: git.example.com"
		locations   = "**Locations**: ✅ cn-shanghai-bgp  ❌ us-los-angeles"
		description = "**Description**: No answer from 2 locations"
		silences    = "[Handle: Silence 1 hour, Silence 4 hours, Silence 24 hours]"
		all         = "[Handle: Acknowledge, Silence 1 hour, Silence 4 hours, Silence 24 hours]"
		links       = "[Open alert] [Open runbook] [Open dashboard]"
	)
	about := []string{started, object, locations, description}
	firing := func(colour, list string, lines ...string) []string {
		out := append(append([]string{title + colour}, about...), lines...)
		if out = append(out, "---"); list != "" {
			out = append(out, list)
		}
		return append(out, links)
	}
	agentAck := store.Ack{By: "alice / claude", Via: "mcp", At: at, Kind: "agent", Severity: "critical", Note: "restarting it"}
	silence := func(by, kind string, d time.Duration) *store.Silence {
		return &store.Silence{ID: "s1", By: by, Kind: kind, Until: at.Add(d)}
	}
	ackOf := func(a store.Ack) *store.Ack { return &a }

	for _, x := range []struct {
		what string
		is   func(g *store.Group)
		want []string
	}{
		{"nobody has it", func(*store.Group) {}, firing("red", all, "**Handling**: Unacknowledged")},
		{"people and an agent were told, and wrote notes", func(g *store.Group) {
			g.Buzzed, g.Pushed, g.ReceiptAt, g.Receipt = at, at, at, "rc1"
			g.Agents = []store.AgentCall{{Hook: "claude-oncall", Kind: "webhook", Event: "firing", Status: "ok", At: at, Done: at},
				{Hook: "flow", Kind: "github", Event: "firing", Status: "failed", At: at, Done: at}}
			g.Notes = []store.Note{{By: "alice", Via: "api", At: at, Text: "one"}, {By: "claude", Via: "mcp", At: at, Text: "two\nlines"}}
		}, firing("red", all, "**Handling**: Unacknowledged", "**Note**: <text_tag color='neutral'>10:00</text_tag> **claude**", "two", "lines")},
		{"a note is long, mentions and links", func(g *store.Group) {
			g.Notes = []store.Note{{By: "<at id=all></at>", Via: "api", At: at.Add(-24 * time.Hour), Text: "*see* [this](https://evil.example) " + strings.Repeat("é", 700)}}
		}, firing("red", all, "**Handling**: Unacknowledged", "**Note**: <text_tag color='neutral'>10-29 10:00</text_tag> **&#60;at id=all&#62;&#60;/at&#62;**",
			"&#42;see&#42; &#91;this&#93;(https://evil.example) "+strings.Repeat("é", 600-35-1)+"…")},

		{"a person has it", func(g *store.Group) { g.Ack = &store.Ack{By: "Alice", Via: "feishu", At: at, Kind: "person"} },
			firing("yellow", silences, "**Handling**: Acknowledged by Alice at 10:00")},
		{"an agent has it, with a note", func(g *store.Group) { g.Ack = ackOf(agentAck) },
			firing("yellow", silences, "**Handling**: Acknowledged by alice / claude at 10:00: restarting it")},
		{"the note is long", func(g *store.Group) {
			g.Ack = &store.Ack{By: "Alice", At: at, Kind: "person", Note: "first line\nand " + strings.Repeat("é", 200)}
		}, firing("yellow", silences, "**Handling**: Acknowledged by Alice at 10:00: first line and "+strings.Repeat("é", 44)+"…")},
		{"since yesterday", func(g *store.Group) { g.Ack = &store.Ack{By: "Alice", At: at.Add(-12 * time.Hour), Kind: "person"} },
			firing("yellow", silences, "**Handling**: Acknowledged by Alice at 10-29 22:00")},
		{"the note mentions and links", func(g *store.Group) {
			g.Ack = &store.Ack{By: "Alice", At: at, Kind: "person", Note: "<at id=all></at> *down*,\nsee [this](https://evil.example)"}
		}, firing("yellow", silences, "**Handling**: Acknowledged by Alice at 10:00: &#60;at id=all&#62;&#60;/at&#62; &#42;down&#42;, see &#91;this&#93;(https://evil.example)")},

		{"silenced, which acknowledges it", func(g *store.Group) {
			g.Ack, g.Silence = &store.Ack{By: "Alice", At: at, Kind: "person", Silence: "s1"}, silence("Alice", "person", 4*time.Hour)
		}, firing("yellow", "", "**Handling**: Silenced until 14:00 by Alice")},
		{"acknowledged, and silenced by another", func(g *store.Group) { g.Ack, g.Silence = ackOf(agentAck), silence("Bob", "person", 24*time.Hour) },
			firing("yellow", "", "**Handling**: Acknowledged by alice / claude at 10:00: restarting it · Silenced until 10-31 10:00 by Bob")},

		{"a token acknowledged it", func(g *store.Group) { g.Ack = &store.Ack{By: "ci", At: at, Kind: "unattributed"} },
			firing("red", all, "**Handling**: Unacknowledged · Token ci recorded an acknowledgement")},
		{"a token silenced it", func(g *store.Group) {
			g.Ack, g.Silence = &store.Ack{By: "ci", At: at, Kind: "unattributed", Silence: "s1"}, silence("ci", "unattributed", time.Hour)
		}, firing("red", all, "**Handling**: Unacknowledged · Token ci recorded a silence until 11:00")},
		{"a person silenced it after a token acknowledged it", func(g *store.Group) {
			g.Ack, g.Silence = &store.Ack{By: "ci", At: at, Kind: "unattributed"}, silence("Bob", "person", time.Hour)
		}, firing("yellow", "[Handle: Acknowledge]", "**Handling**: Silenced until 11:00 by Bob")},

		{"the silence ended", func(g *store.Group) { g.Telling = EventSilenceEnded },
			firing("red", all, "**Handling**: Unacknowledged · Silence ended")},
		{"the acknowledgement ended", func(g *store.Group) { g.Telling = EventAckEnded },
			firing("red", all, "**Handling**: Unacknowledged · Acknowledgement ended")},
		{"the severity rose", func(g *store.Group) {
			g.Telling, g.Rises = EventSeverityRaised, []store.Rise{{At: at, From: "warning", To: "critical"}}
		}, firing("red", all, "**Handling**: Unacknowledged · Severity raised from Warning to Critical")},
		{"another alert joined", func(g *store.Group) {
			g.Telling, g.Joins = EventAlertAdded, []store.Join{{At: at, Alerts: []string{"*db-1* is down"}, Count: 3}}
		}, firing("red", all, "**Handling**: Unacknowledged · New: &#42;db-1&#42; is down and 2 more")},
		{"somebody has it since they were told again", func(g *store.Group) { g.Telling, g.Ack = EventSilenceEnded, ackOf(agentAck) },
			firing("yellow", silences, "**Handling**: Acknowledged by alice / claude at 10:00: restarting it")},

		{"jobs ran, and one did not", func(g *store.Group) {
			g.Agents = []store.AgentCall{
				{Hook: "r1", HookName: "Restart git", Kind: store.KindJob, JobName: "restart-git", Event: "firing", Status: "ok", Machines: []string{"web-1"}},
				{Hook: "r2", HookName: "Free disk", Kind: store.KindJob, JobName: "clean", Event: "firing", Status: "failed", Machines: []string{"web-1"}, Error: "exit *1*"},
				{Hook: "r3", HookName: "Call out", Kind: "webhook", Event: "firing", Status: store.CallRefused, Reason: reasonExternal},
			}
		}, firing("red", all, "**Handling**: Unacknowledged",
			"**Self-healing**: Healing rule Restart git ran job restart-git · Succeeded · web-1",
			"**Self-healing**: Healing rule Free disk ran job clean · Failed · web-1 · exit &#42;1&#42;",
			"**Self-healing**: Healing rule Call out did not run · The alert came from outside")},

		{"it is over", func(g *store.Group) {
			g.Status, g.ResolvedAt, g.Telling = "resolved", at.Add(time.Minute), EventSilenceEnded
		}, []string{"git.example.com is down [Resolved] green", "**Started**: 10-30 09:58", "**Resolved**: 10-30 10:01 (after 3 min)", object, "---", links}},
		{"it is over, and an agent had it", func(g *store.Group) {
			g.Status, g.StartsAt, g.ResolvedAt, g.Ack = "resolved", at.Add(-27*24*time.Hour-5*time.Hour), at, ackOf(agentAck)
		}, []string{"git.example.com is down [Resolved] green", "**Started**: 10-03 05:00", "**Resolved**: 10-30 10:00 (after 27 d)", object,
			"**Handling**: Acknowledged by alice / claude at 10:00: restarting it", "---", links}},
	} {
		g := fired
		x.is(&g)
		if got := laidOut(t, e.b.card(t.Context(), &g)); !slices.Equal(got, x.want) {
			t.Errorf("%s:\n%s\nwant:\n%s", x.what, strings.Join(got, "\n"), strings.Join(x.want, "\n"))
		}
	}
}

// TestCardOfSeveral: a group of several services names the first ten, and how many alerts fire.
func TestCardOfSeveral(t *testing.T) {
	e := newEnv(t)
	g := store.Group{ID: "g", Status: "firing", Severity: "warning", Labels: map[string]string{"alertname": "PathSlow"}, Common: map[string]string{"alertname": "PathSlow"}, StartsAt: e.now}
	for i := range 12 {
		g.Alerts = append(g.Alerts, store.Alert{Status: "firing", Labels: map[string]string{"service": fmt.Sprintf("shop_%02d", i)}})
	}
	want := []string{"PathSlow [Warning] orange", "**Started**: 10-30 10:00",
		"**Object**: shop&#95;00, shop&#95;01, shop&#95;02, shop&#95;03, shop&#95;04, shop&#95;05, shop&#95;06, shop&#95;07, shop&#95;08, shop&#95;09 and 2 more",
		"**Alerts**: 12 firing", "**Handling**: Unacknowledged"}
	if got := laidOut(t, e.b.card(t.Context(), &g)); len(got) < len(want) || !slices.Equal(got[:len(want)], want) {
		t.Errorf("%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestCardHash: a card is behind when who has the alert, how a job went or its last note changed, not for what it leaves to the
// alert's page.
func TestCardHash(t *testing.T) {
	at := time.Date(2026, 10, 30, 2, 0, 0, 0, time.UTC)
	of := func(change func(*store.Group)) string {
		g := store.Group{Status: "firing", Alerts: []store.Alert{{Fingerprint: "f1", Status: "firing"}},
			Agents: []store.AgentCall{{Hook: "heal", Kind: store.KindJob, Event: "firing", Status: store.CallRunning}, {Hook: "oncall", Kind: "webhook", Event: "firing", Status: "pending"}}}
		change(&g)
		return cardHash(&g)
	}
	was := of(func(*store.Group) {})
	for what, change := range map[string]func(*store.Group){
		"an acknowledgement": func(g *store.Group) { g.Ack = &store.Ack{By: "Alice", At: at} },
		"a silence":          func(g *store.Group) { g.Silence = &store.Silence{ID: "s1", By: "Alice", Until: at} },
		"a job's outcome":    func(g *store.Group) { g.Agents[0].Status = "ok" },
		"a note":             func(g *store.Group) { g.Notes = []store.Note{{By: "alice", At: at, Text: "looking"}} },
	} {
		if of(change) == was {
			t.Errorf("%s leaves the card as it is", what)
		}
	}
	for what, change := range map[string]func(*store.Group){
		"a callback's call": func(g *store.Group) { g.Agents[1].Status = "ok" },
	} {
		if of(change) != was {
			t.Errorf("%s changes the card", what)
		}
	}
}
