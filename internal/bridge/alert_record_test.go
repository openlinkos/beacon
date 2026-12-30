package bridge

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// recordOf is the whole record of the alert group id.
func recordOf(t *testing.T, b *Bridge, id string) []Event {
	t.Helper()
	g, ok := b.d.Store.Group(id)
	if !ok {
		t.Fatalf("no alert group %s", id)
	}
	return b.record(&g)
}

// An alert's record has what happened to the alert itself, in time order, and none of what was done meanwhile:
// neither a change or a session on its machine, nor its monitor's changes of state.
func TestAlertRecord(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	start := time.Date(2026, 10, 30, 1, 58, 0, 0, time.UTC)
	w := outage("firing")
	w.CommonLabels["monitor"] = "git-example-com"
	if err := e.b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	id := GroupID(w.GroupKey)
	e.b.d.MonitorEvents = func(from, to time.Time) []MonitorChange {
		return []MonitorChange{{At: start, Seq: 1, Monitor: "git-example-com", Status: "down", Previous: "up", Reason: "connect"}}
	}
	if _, err := e.b.RecordChange(ctx, store.Change{Source: "ci", Kind: "deploy", Machine: "pve-us1", Summary: "relay 1.4.2", Time: start.Add(-5 * time.Minute)}, "ci"); err != nil {
		t.Fatal(err)
	}
	if err := e.st.PutSession(store.SessionRecord{ID: "20261030-020500-aaaaaa-1", Agent: "codex", Via: "ssh", Machine: "pve-us1", Kind: "shell",
		Run: id + "/d-1", Started: e.now.Add(5 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(11 * time.Minute)
	e.b.Tick(ctx) // buzz
	e.now = e.now.Add(time.Minute)
	who := Actor{Name: "codex", Via: "mcp", Run: id + "/d-1", Reason: "the relay is down"}
	if _, err := e.b.Ack(ctx, id, who, "on it"); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	if _, err := e.b.AddNote(ctx, id, who, "restarted relay"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.Silence(ctx, id, time.Hour, who, "watching"); err != nil {
		t.Fatal(err)
	}
	// what the router keeps of the silence it made (the fake here keeps nothing)
	if err := e.st.PutSilence(store.SilenceRecord{ID: "sil-1", Matchers: []store.Matcher{{Name: "alertname", Value: "ServiceDown", IsEqual: true}},
		StartsAt: e.now, EndsAt: e.now.Add(time.Hour), CreatedBy: "codex", Comment: "watching"}); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	if err := e.b.HandleWebhook(ctx, outage("resolved")); err != nil {
		t.Fatal(err)
	}

	p := everyMachine()
	d, err := e.b.AlertDetail(ctx, p, id, "")
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for i, ev := range d.Record {
		kinds = append(kinds, ev.Kind)
		if i > 0 && ev.At.Before(d.Record[i-1].At) {
			t.Errorf("out of order at %d: %+v", i, d.Record)
		}
		if ev.Summary == "" {
			t.Errorf("no summary: %+v", ev)
		}
	}
	const want = "started notified buzzed acknowledged note silenced resolved notification"
	if strings.Join(kinds, " ") != want || d.RecordTruncated {
		t.Fatalf("kinds:\n %s\nwant\n %s", strings.Join(kinds, " "), want)
	}
	if a, n, s := d.Record[3], d.Record[4], d.Record[5]; a.Run != who.Run || a.Reason != who.Reason || n.Text != "restarted relay" || s.Until == nil {
		t.Errorf("acknowledgement %+v, note %+v, silence %+v", a, n, s)
	}
	for _, f := range []string{"record[].text", "record[].by", "record[].reason"} {
		if !strings.Contains(strings.Join(d.Untrusted.Fields, " "), f) {
			t.Errorf("untrusted lacks %s", f)
		}
	}
	// however far back its evidence looks, the record is the same
	if wide, err := e.b.AlertDetail(ctx, p, id, "2h"); err != nil || len(wide.Record) != len(d.Record) {
		t.Errorf("the record over a wider window: %+v %v", wide.Record, err)
	}
}

// The latest of a long record is answered, and that there is more.
func TestLatestOfRecord(t *testing.T) {
	evs := make([]Event, recordLimit+2)
	for i := range evs {
		evs[i].Text = fmt.Sprint(i)
	}
	if got, more := LatestOfRecord(evs); len(got) != recordLimit || got[0].Text != "2" || !more {
		t.Errorf("%d events from %q, more: %v", len(got), got[0].Text, more)
	}
	if got, more := LatestOfRecord(evs[:recordLimit]); len(got) != recordLimit || more {
		t.Errorf("%d events, more: %v", len(got), more)
	}
	if got, _ := LatestOfRecord(nil); got == nil {
		t.Error("an empty record is null")
	}
}
