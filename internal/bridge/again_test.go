package bridge

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

// routed is a bridge behind the router it has in a running Beacon, with what the notification channels
// were told of.
type routed struct {
	*env
	t    *testing.T
	r    *router.Router
	told []Transition
}

var alice = Actor{Name: "Alice", Via: "console", Key: "user:alice"}

func newRouted(t *testing.T) *routed {
	t.Helper()
	e := &routed{env: newEnv(t), t: t}
	e.st.SetClock(func() time.Time { return e.now }) // it forgets silences that ended a week ago
	e.r = router.New(router.Config{GroupBy: []string{"alertname", "service"}, GroupInterval: 2 * time.Minute, ResolveTimeout: 5 * time.Minute},
		e.st, e.b, func() time.Time { return e.now }, nil)
	e.b.d.AM = e.r
	e.b.OnTransition(func(tr Transition) store.ChannelQueue { e.told = append(e.told, tr); return store.ChannelQueue{} }, func() {})
	return e
}

// post sends the certificate's alert as the monitor does, firing or ended, and lets the router deliver.
func (e *routed) post(sev string, firing bool) {
	e.t.Helper()
	p := router.Postable{Labels: map[string]string{"alertname": "CertificateExpiring", "service": "shop", "severity": sev}, StartsAt: e.now, EndsAt: e.now}
	if firing {
		p.EndsAt, p.Annotations = e.now.Add(48*time.Hour), map[string]string{"summary": "The certificate of Shop expires (" + sev + ")"}
	}
	if err := e.r.Ingest("", []router.Postable{p}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *routed) after(d time.Duration) {
	e.now = e.now.Add(d)
	e.r.Flush(context.Background())
	e.b.Tick(context.Background())
}

func (e *routed) group() store.Group {
	e.t.Helper()
	gs := e.st.Groups()
	if len(gs) != 1 {
		e.t.Fatalf("one group expected, got %d", len(gs))
	}
	return gs[0]
}

// heard is what the channels were told since the last call, by event and severity.
func (e *routed) heard() string {
	var out []string
	for _, tr := range e.told {
		s := tr.Event + " " + tr.Severity
		if tr.Was != "" {
			s += " was " + tr.Was
		}
		out = append(out, s)
	}
	e.told = nil
	return strings.Join(out, ", ")
}

func (e *routed) kinds() []string {
	e.t.Helper()
	var out []string
	for _, ev := range recordOf(e.t, e.b, e.group().ID) {
		out = append(out, ev.Kind)
	}
	return out
}

func count(kinds []string, kind string) int {
	n := 0
	for _, k := range kinds {
		if k == kind {
			n++
		}
	}
	return n
}

// A severity that rises is told to channels and recipients, an acknowledgement of the lower one no
// longer holds, and escalation starts again. A fall says nothing.
func TestSeverityRises(t *testing.T) {
	e := newRouted(t)
	ctx := context.Background()
	e.post("warning", true)
	e.after(time.Second)
	if g := e.group(); g.Severity != "warning" || len(e.fs.sends) != 1 || e.heard() != "firing warning" {
		t.Fatalf("firing: %s, %d cards", g.Severity, len(e.fs.sends))
	}
	if _, err := e.b.Ack(ctx, e.group().ID, alice, "after lunch"); err != nil {
		t.Fatal(err)
	}

	e.now = e.now.Add(10 * time.Minute)
	e.post("warning", false)
	e.post("critical", true)
	e.after(time.Second)
	g := e.group()
	if g.Severity != "critical" || g.Ack != nil {
		t.Fatalf("a rise: %s, acknowledged %+v", g.Severity, g.Ack)
	}
	if got := e.heard(); got != "severity_raised critical was warning" {
		t.Errorf("channels were told %q", got)
	}
	if len(e.fs.sends) != 2 {
		t.Fatalf("a rise sends a new card, got %d", len(e.fs.sends))
	}
	if c := cardText(e.fs.sends[1]); !strings.Contains(c, `"template":"red"`) || !strings.Contains(c, "Severity raised from Warning to Critical") || !strings.Contains(c, "Acknowledge") {
		t.Errorf("card: %s", c)
	}
	e.after(5 * time.Second)
	if last := cardText(e.fs.patches[len(e.fs.patches)-1]); !strings.Contains(last, `"template":"grey"`) || strings.Contains(last, `"a":"handle"`) {
		t.Errorf("the first card is out of date: %s", last)
	}
	if k := e.kinds(); count(k, "severity_raised") != 1 || count(k, "acknowledged") != 1 {
		t.Errorf("record: %v", k)
	}
	e.after(11 * time.Minute)
	e.after(5 * time.Minute)
	if len(e.fs.buzzes) != 1 || len(e.push.sent) != 1 || !strings.Contains(e.push.sent[0].Title, "Critical") {
		t.Errorf("escalation after a rise: %d buzzes, %d pages", len(e.fs.buzzes), len(e.push.sent))
	}

	// acknowledged as critical, it falls and rises again: who has it knows
	if r := e.b.HandleAction(ctx, feishu.Action{OpenID: "ou_a", MessageID: "om_2", Value: map[string]any{"a": "ack", "g": g.ID, "e": g.Episode}}); r.ToastKind != "success" {
		t.Fatalf("the new card's button: %+v", r)
	}
	e.post("critical", false)
	e.post("warning", true)
	e.after(3 * time.Minute)
	if g := e.group(); g.Severity != "warning" || g.Ack == nil || e.heard() != "" || len(e.fs.sends) != 2 {
		t.Errorf("a fall: %s, %+v, %d cards", g.Severity, g.Ack, len(e.fs.sends))
	}
	e.post("critical", true)
	e.after(3 * time.Minute)
	if g := e.group(); g.Severity != "critical" || g.Ack == nil || e.heard() != "" || len(e.fs.sends) != 2 {
		t.Errorf("a rise to what was acknowledged: %s, %+v, %d cards", g.Severity, g.Ack, len(e.fs.sends))
	}
	e.post("critical", false)
	e.post("warning", false)
	e.after(3 * time.Minute)
	if g := e.group(); g.Firing() || g.Severity != "critical" || e.heard() != "resolved critical" {
		t.Errorf("resolved: %+v", g)
	}
}

// The severity of a group is the worst that fires in it.
func TestSeverityIsTheWorstFiring(t *testing.T) {
	e := newRouted(t)
	e.post("warning", true)
	e.post("critical", true)
	e.after(time.Second)
	if g := e.group(); g.Severity != "critical" || e.heard() != "firing critical" {
		t.Errorf("severity %s", g.Severity)
	}
}

// A phone that rings for the lower severity rings on for the higher one.
func TestSeverityRisesWhileThePhoneRings(t *testing.T) {
	e := newRouted(t)
	p := e.b.d.Config.Escalation["warning"]
	p.Pushover = config.Duration(5 * time.Minute)
	e.b.d.Config.Escalation["warning"] = p
	e.post("warning", true)
	e.after(time.Second)
	e.after(6 * time.Minute)
	if len(e.push.sent) != 1 {
		t.Fatalf("%d pages", len(e.push.sent))
	}
	e.post("critical", true)
	e.after(time.Second)
	if len(e.push.sent) != 2 || !strings.Contains(e.push.sent[1].Title, "Critical") || len(e.push.cancelled) != 1 {
		t.Errorf("pages %d, cancelled %v", len(e.push.sent), e.push.cancelled)
	}
}

// A rise that the chat did not take is sent again, and the earlier card stays the alert's until then.
func TestSeverityRiseIsRetried(t *testing.T) {
	e := newRouted(t)
	ctx := context.Background()
	e.b.d.Bot = nil
	e.post("warning", true)
	e.after(time.Second)
	e.fs.fail = true
	e.now = e.now.Add(10 * time.Minute)
	e.post("critical", true)
	e.after(time.Second)
	if g := e.group(); g.Channel != "app" || g.MessageID != "om_1" || len(e.fs.sends) != 1 {
		t.Fatalf("not taken: %s %s, %d cards", g.Channel, g.MessageID, len(e.fs.sends))
	}
	e.fs.fail = false
	e.after(30 * time.Second)
	if len(e.fs.sends) != 1 {
		t.Fatal("tried again too soon")
	}
	e.after(40 * time.Second)
	e.after(40 * time.Second)
	if g := e.group(); g.MessageID != "om_2" || len(e.fs.sends) != 2 || !strings.Contains(cardText(e.fs.sends[1]), "Severity raised from Warning to Critical") {
		t.Fatalf("tried again: %s, %d cards", g.MessageID, len(e.fs.sends))
	}
	e.after(5 * time.Minute)
	if len(e.fs.sends) != 2 || e.heard() != "firing warning, severity_raised critical was warning" {
		t.Errorf("told more than once: %d cards", len(e.fs.sends))
	}
	if _, err := e.b.Ack(ctx, e.group().ID, alice, ""); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(4*time.Hour + time.Minute)
	e.b.Tick(ctx) // the acknowledgement lapses: people are told, and escalation starts over
	e.b.Tick(ctx)
	if g := e.group(); g.Ack != nil || len(e.fs.sends) != 3 {
		t.Errorf("after ack_ttl: %+v, %d cards", g.Ack, len(e.fs.sends))
	}
}

// When a silence ends, by itself or by hand, and the alert still fires, the acknowledgement the silence
// made ends too: people are told once, and escalation starts again.
func TestSilenceEndsWhileFiring(t *testing.T) {
	for _, byHand := range []bool{false, true} {
		e := newRouted(t)
		ctx := context.Background()
		e.post("critical", true)
		e.after(time.Second)
		e.heard()
		v, err := e.b.Silence(ctx, e.group().ID, time.Hour, alice, "deploying")
		if err != nil {
			t.Fatal(err)
		}
		e.after(30 * time.Minute)
		if e.heard() != "" || len(e.fs.sends) != 1 || len(e.fs.buzzes) != 0 {
			t.Fatal("told while silenced")
		}
		if byHand {
			if err := e.b.ExpireSilence(ctx, v.Silence.ID, alice); err != nil {
				t.Fatal(err)
			}
		} else {
			e.after(30*time.Minute + time.Second)
		}
		g := e.group()
		if g.Silence != nil || g.Ack != nil {
			t.Errorf("by hand %v: silence %+v, acknowledged %+v", byHand, g.Silence, g.Ack)
		}
		if got := e.heard(); got != "silence_ended critical" {
			t.Errorf("by hand %v: channels were told %q", byHand, got)
		}
		if len(e.fs.sends) != 2 || !strings.Contains(cardText(e.fs.sends[len(e.fs.sends)-1]), "Silence ended") {
			t.Errorf("by hand %v: %d cards", byHand, len(e.fs.sends))
		}
		e.after(5 * time.Minute)
		if e.heard() != "" || len(e.fs.sends) != 2 {
			t.Errorf("by hand %v: told again", byHand)
		}
		e.after(6 * time.Minute)
		e.after(5 * time.Minute)
		if len(e.fs.buzzes) != 1 || len(e.push.sent) != 1 {
			t.Errorf("by hand %v: escalation: %d buzzes, %d pages", byHand, len(e.fs.buzzes), len(e.push.sent))
		}
		if k := e.kinds(); count(k, "silenced") != 1 || count(k, "silence_ended") != 1 {
			t.Errorf("by hand %v: record %v", byHand, k)
		}
	}
}

// What a person acknowledged apart from the silence stays acknowledged when the silence ends.
func TestAcknowledgementApartFromASilence(t *testing.T) {
	for _, first := range []string{"ack", "silence"} {
		e := newRouted(t)
		ctx := context.Background()
		e.post("critical", true)
		e.after(time.Second)
		e.heard()
		id := e.group().ID
		steps := []func() error{
			func() error { _, err := e.b.Ack(ctx, id, alice, "on it"); return err },
			func() error { _, err := e.b.Silence(ctx, id, time.Hour, alice, "deploying"); return err },
		}
		if first == "silence" {
			slices.Reverse(steps)
		}
		for _, step := range steps {
			if err := step(); err != nil {
				t.Fatal(err)
			}
		}
		e.after(time.Hour + time.Second)
		if g := e.group(); g.Silence != nil || g.Ack == nil || g.Ack.Note != "on it" || e.heard() != "" || len(e.fs.sends) != 1 {
			t.Errorf("%s first: silence %+v, acknowledged %+v, %d cards", first, g.Silence, g.Ack, len(e.fs.sends))
		}
	}
}

// A silence that ends while another person's covers the alert tells nobody until that one ends.
func TestSilenceEndsUnderAnother(t *testing.T) {
	e := newRouted(t)
	ctx := context.Background()
	e.post("critical", true)
	e.after(time.Second)
	e.heard()
	if _, err := e.b.Silence(ctx, e.group().ID, time.Hour, alice, "deploying"); err != nil {
		t.Fatal(err)
	}
	start := e.now
	if _, err := e.r.CreateSilence(ctx, map[string]string{"service": "shop"}, start, start.Add(3*time.Hour), "Bob", "person", "moving the shop", ""); err != nil {
		t.Fatal(err)
	}
	e.after(time.Hour + time.Second)
	if g := e.group(); !g.Silence.Pauses(e.now) || g.Silence.By != "Bob" || e.heard() != "" || len(e.fs.sends) != 1 {
		t.Fatalf("under another: %+v, %d cards", g.Silence, len(e.fs.sends))
	}
	e.after(2 * time.Hour)
	if g := e.group(); g.Silence != nil || g.Ack != nil || e.heard() != "silence_ended critical" || len(e.fs.sends) != 2 {
		t.Errorf("the last one ended: %+v, %d cards", g.Silence, len(e.fs.sends))
	}
}

// A silence that ends, by itself or by hand, while recurring maintenance covers the alert tells people
// when the maintenance is over.
func TestSilenceEndsDuringMaintenance(t *testing.T) {
	for _, byHand := range []bool{false, true} {
		e := newRouted(t)
		ctx := context.Background()
		e.post("critical", true)
		e.after(time.Second)
		e.heard()
		if _, err := e.b.ScheduleMaintenance(ctx, alice, MaintenanceInput{Title: "Nightly", Services: []string{"shop"}, StartsAt: e.now,
			Schedule: &store.MaintenanceSchedule{Strategy: store.MaintenanceInterval, IntervalDays: 1, StartTime: "02:30", Minutes: 90, TimeZone: "UTC"}}); err != nil {
			t.Fatal(err)
		}
		v, err := e.b.Silence(ctx, e.group().ID, time.Hour, alice, "deploying")
		if err != nil {
			t.Fatal(err)
		}
		e.after(45 * time.Minute) // 02:45
		if byHand {
			if err := e.b.ExpireSilence(ctx, v.Silence.ID, alice); err != nil {
				t.Fatal(err)
			}
		}
		e.after(30 * time.Minute)
		e.after(30 * time.Minute) // 03:45
		if got := e.heard(); got != "" || len(e.fs.sends) != 1 || len(e.fs.buzzes) != 0 {
			t.Fatalf("by hand %v: told during maintenance: %q, %d cards", byHand, got, len(e.fs.sends))
		}
		e.after(16 * time.Minute)
		if got := e.heard(); got != "silence_ended critical" || len(e.fs.sends) != 2 {
			t.Errorf("by hand %v: after maintenance: %q, %d cards", byHand, got, len(e.fs.sends))
		}
	}
}

// The end of an agent's silence tells people again, as a person's does. A token's paused nobody, so its end
// tells nobody.
func TestAgentAndTokenSilencesEnd(t *testing.T) {
	for _, tc := range []struct {
		key, heard string
		cards      int
	}{{"agent:bot", "silence_ended critical", 2}, {"token:bot", "", 1}} {
		e := newRouted(t)
		e.post("critical", true)
		e.after(time.Second)
		e.heard()
		if _, err := e.b.Silence(context.Background(), e.group().ID, time.Hour, Actor{Name: "bot", Via: "api", Key: tc.key}, "restarting"); err != nil {
			t.Fatal(err)
		}
		e.after(time.Hour + time.Second)
		g, heard := e.group(), e.heard()
		if g.Silence != nil || g.Ack != nil || heard != tc.heard || len(e.fs.sends) != tc.cards {
			t.Errorf("%s: silence %+v, acknowledged %+v, told %q, %d cards", tc.key, g.Silence, g.Ack, heard, len(e.fs.sends))
		}
	}
}

// An alert that fires while an agent's silence by labels covers it is silenced from the start, by the agent,
// and people are told of it when the silence ends.
func TestFiresUnderAnAgentsSilence(t *testing.T) {
	e := newRouted(t)
	bot := Actor{Name: "alice / bot", Via: "mcp", Key: "agent:bot"}
	if _, err := e.b.SilenceLabels(context.Background(), map[string]string{"service": "shop"}, time.Hour, bot, "renewing it"); err != nil {
		t.Fatal(err)
	}
	e.post("critical", true)
	e.after(10 * time.Minute)
	e.after(10 * time.Minute)
	if g := e.group(); g.Silence == nil || g.Silence.By != bot.Name || g.Silence.Kind != "agent" || !g.Quiet || e.heard() != "" || len(e.fs.sends) != 0 {
		t.Fatalf("silence %+v, quiet %v, %d cards", g.Silence, g.Quiet, len(e.fs.sends))
	}
	e.after(41 * time.Minute)
	e.after(time.Second)
	if g := e.group(); g.Silence != nil || g.Quiet || len(e.fs.sends) != 1 {
		t.Errorf("after it: silence %+v, quiet %v, %d cards", g.Silence, g.Quiet, len(e.fs.sends))
	}
}

// A silence of the lower severity alone does not hold a rise; one of the whole alert does, and its end
// tells the severity it has by then.
func TestSeverityRisesUnderASilence(t *testing.T) {
	for _, whole := range []bool{false, true} {
		e := newRouted(t)
		ctx := context.Background()
		e.post("warning", true)
		e.after(time.Second)
		e.heard()
		labels := map[string]string{"service": "shop"}
		if !whole {
			labels["severity"] = "warning"
		}
		if _, err := e.b.SilenceLabels(ctx, labels, time.Hour, alice, "known"); err != nil {
			t.Fatal(err)
		}
		e.after(10 * time.Minute)
		e.post("critical", true)
		e.after(time.Second)
		if whole {
			if e.heard() != "" || len(e.fs.sends) != 1 {
				t.Fatal("told while silenced")
			}
			e.after(time.Hour)
		}
		if g := e.group(); g.Severity != "critical" || g.Silence != nil || g.Ack != nil || e.heard() != "severity_raised critical was warning" || len(e.fs.sends) != 2 {
			t.Errorf("whole %v: %s, silence %+v, acknowledged %+v, %d cards", whole, g.Severity, g.Silence, g.Ack, len(e.fs.sends))
		}
	}
}

// An alert that fires while a person's silence covers it is listed as firing and silenced, and nobody is
// told. When the silence ends, people are told of it as of a new alert, and it stays the same incident.
func TestFiresAgainUnderASilence(t *testing.T) {
	e := newRouted(t)
	ctx := context.Background()
	e.post("critical", true)
	e.after(time.Second)
	if _, err := e.b.Silence(ctx, e.group().ID, time.Hour, alice, "deploying"); err != nil {
		t.Fatal(err)
	}
	first := e.group().Episode
	e.after(5 * time.Minute)
	e.post("critical", false)
	e.after(time.Second)
	if g := e.group(); g.Firing() || e.heard() != "firing critical, resolved critical" {
		t.Fatalf("resolved: %+v", g)
	}

	e.after(time.Minute)
	e.post("critical", true)
	e.after(time.Second)
	g := e.group()
	if !g.Firing() || !g.Silence.Pauses(e.now) || g.Silence.By != "Alice" || g.Episode == first {
		t.Fatalf("fires again under the silence: %s, silence %+v", g.Status, g.Silence)
	}
	if v := e.b.Groups(true); len(v) != 1 || v[0].Silence == nil {
		t.Errorf("listed: %+v", v)
	}
	if in := e.b.Incidents(); len(in) != 0 {
		t.Errorf("a status page shows what people were not told of: %+v", in)
	}
	if _, err := e.b.AddNote(ctx, g.ID, alice, "the deployment broke it"); err != nil {
		t.Fatal(err)
	}
	e.after(20 * time.Minute)
	if e.heard() != "" || len(e.fs.sends) != 1 || len(e.fs.buzzes)+len(e.push.sent) != 0 {
		t.Fatalf("told while silenced: %d cards, %d buzzes", len(e.fs.sends), len(e.fs.buzzes))
	}

	e.after(34*time.Minute + 30*time.Second) // the silence is over
	e.after(5 * time.Second)
	again := e.group()
	if again.Episode != g.Episode || len(again.Notes) != 1 || again.Silence != nil || !again.StartsAt.Equal(g.StartsAt) {
		t.Errorf("after the silence: %+v", again)
	}
	if got := e.heard(); got != "firing critical" || len(e.fs.sends) != 2 {
		t.Errorf("after the silence: told %q, %d cards", got, len(e.fs.sends))
	}
	e.after(11 * time.Minute)
	if e.heard() != "" || len(e.fs.sends) != 2 || len(e.fs.buzzes) != 1 {
		t.Errorf("escalation: %d cards, %d buzzes", len(e.fs.sends), len(e.fs.buzzes))
	}
}

// An alert that fires and recovers under a silence is an incident on record, of which nobody hears.
func TestRecoversUnderASilence(t *testing.T) {
	e := newRouted(t)
	ctx := context.Background()
	if _, err := e.r.CreateSilence(ctx, map[string]string{"service": "shop"}, e.now, e.now.Add(3*time.Hour), "Bob", "person", "moving the shop", ""); err != nil {
		t.Fatal(err)
	}
	e.post("warning", true)
	e.after(time.Second)
	if g := e.group(); !g.Firing() || g.Severity != "warning" || g.Silence.By != "Bob" {
		t.Fatalf("under a silence made before: %+v", g)
	}
	e.after(10 * time.Minute)
	e.post("critical", true)
	e.after(time.Second)
	if g := e.group(); g.Severity != "critical" || len(g.Rises) != 1 {
		t.Errorf("a rise: %s, %+v", g.Severity, g.Rises)
	}
	// a restart keeps it as it is
	e.r = router.New(router.Config{GroupBy: []string{"alertname", "service"}, GroupInterval: 2 * time.Minute, ResolveTimeout: 5 * time.Minute},
		e.st, e.b, func() time.Time { return e.now }, nil)
	e.b.d.AM = e.r
	e.r.Restore(e.st.Groups())
	e.after(time.Second)
	e.post("critical", false)
	e.post("warning", false)
	e.after(time.Second)
	if g := e.group(); g.Firing() || g.Severity != "critical" || e.heard() != "" || len(e.fs.sends)+len(e.fs.patches) != 0 {
		t.Errorf("recovered: %s %s, %d cards", g.Status, g.Severity, len(e.fs.sends))
	}
}

// What a person acknowledged while it was silenced is theirs when the silence ends.
func TestAcknowledgedUnderASilence(t *testing.T) {
	e := newRouted(t)
	ctx := context.Background()
	if _, err := e.r.CreateSilence(ctx, map[string]string{"service": "shop"}, e.now, e.now.Add(time.Hour), "Bob", "person", "moving the shop", ""); err != nil {
		t.Fatal(err)
	}
	e.post("critical", true)
	e.after(time.Second)
	if _, err := e.b.Ack(ctx, e.group().ID, alice, "on it"); err != nil {
		t.Fatal(err)
	}
	e.after(time.Hour)
	e.after(5 * time.Second)
	if g := e.group(); g.Ack == nil || g.Silence != nil || e.heard() != "" || len(e.fs.sends) != 0 {
		t.Errorf("acknowledged %+v, silence %+v, %d cards", g.Ack, g.Silence, len(e.fs.sends))
	}
}

// A silence until the alert resolves holds through a rise and for as long as the alert fires, ends when the alert
// does, and so mutes nothing when the same alert fires again: a person's and an agent's alike.
func TestSilenceUntilResolved(t *testing.T) {
	for _, who := range []Actor{alice, {Name: "alice / bot", Via: "mcp", Key: "agent:bot"}} {
		e := newRouted(t)
		ctx := t.Context()
		e.post("warning", true)
		e.after(time.Second)
		e.heard()
		id := e.group().ID
		v, err := e.b.Silence(ctx, id, UntilResolved, who, "the disk is being replaced")
		if err != nil || !v.Silence.UntilResolved || !v.Silence.Pauses(e.now) || !v.Ack.StopsEscalation() || v.Silence.By != who.Name {
			t.Fatalf("%s: %+v, acknowledged %+v, %v", who.Name, v.Silence, v.Ack, err)
		}
		if said, want := e.bot.texts[len(e.bot.texts)-1], `" until resolved via `; !strings.Contains(said, want) {
			t.Errorf("%s: the chat: %q lacks %q", who.Name, said, want)
		}
		if log := e.st.AuditLog(1); log[0].Action != "silence" || log[0].Target != id || log[0].Detail != "until resolved: the disk is being replaced" {
			t.Errorf("%s: audit %+v", who.Name, log)
		}
		if ss, _ := e.b.Silences(ctx); len(ss) != 1 || ss[0].UntilResolved != id || !ss[0].EndsAt.Equal(e.now.Add(30*24*time.Hour)) {
			t.Errorf("%s: listed %+v", who.Name, ss)
		}

		e.post("critical", true) // worse, and longer than a timed silence may last
		for range 5 {
			e.after(12 * time.Hour)
			e.post("critical", true)
		}
		if g := e.group(); !g.Firing() || !g.Silence.Pauses(e.now) || e.heard() != "" || len(e.fs.sends) != 1 || len(e.fs.buzzes)+len(e.push.sent) != 0 {
			t.Fatalf("%s: after days: silence %+v, %d cards", who.Name, g.Silence, len(e.fs.sends))
		}

		audited := len(e.st.AuditLog(100))
		e.post("critical", false)
		e.post("warning", false)
		e.after(time.Second)
		g := e.group()
		if heard := e.heard(); g.Firing() || g.Silence.Pauses(e.now) || heard != "resolved warning" || len(e.st.AuditLog(100)) != audited {
			t.Fatalf("%s: resolved: %s, silence %+v, told %q", who.Name, g.Status, g.Silence, heard)
		}
		if ss, _ := e.b.Silences(ctx); len(ss) != 1 || ss[0].Status.State != "expired" {
			t.Errorf("%s: the silence is left: %+v", who.Name, ss)
		}

		e.after(time.Minute)
		e.post("critical", true)
		e.after(time.Second)
		if g := e.group(); !g.Firing() || g.Silence != nil || g.Ack != nil || g.Quiet || e.heard() != "firing critical" || len(e.fs.sends) != 2 {
			t.Errorf("%s: fires again: silence %+v, quiet %v, %d cards", who.Name, g.Silence, g.Quiet, len(e.fs.sends))
		}
	}
}

// One whose alert never resolves ends after 30 days, and people are told.
func TestSilenceUntilResolvedHasAnEnd(t *testing.T) {
	e := newRouted(t)
	e.post("critical", true)
	e.after(time.Second)
	e.heard()
	if _, err := e.b.Silence(t.Context(), e.group().ID, UntilResolved, alice, "known"); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		e.post("critical", true)
		e.after(24*time.Hour - time.Second)
	}
	if g := e.group(); !g.Silence.Pauses(e.now) || e.heard() != "" {
		t.Fatalf("before 30 days: %+v", g.Silence)
	}
	e.after(time.Minute)
	if g := e.group(); g.Silence != nil || g.Ack != nil || e.heard() != "silence_ended critical" {
		t.Errorf("after 30 days: %+v", g.Silence)
	}
}

// A token's silence until the alert resolves is a record alone, as its timed ones are: it pauses nobody, and it too is
// over with the alert.
func TestTokenSilenceUntilResolved(t *testing.T) {
	e := newRouted(t)
	e.post("critical", true)
	e.after(time.Second)
	e.heard()
	v, err := e.b.Silence(t.Context(), e.group().ID, UntilResolved, Actor{Name: "ci", Via: "api", Key: "token:ci"}, "deploying")
	if err != nil || !v.Silence.UntilResolved || v.Silence.Pauses(e.now) || v.Ack.StopsEscalation() {
		t.Fatalf("%+v, acknowledged %+v, %v", v.Silence, v.Ack, err)
	}
	if s := e.st.SilenceRecords(); len(s) != 1 || !s[0].RecordOnly || s[0].UntilResolved != v.ID {
		t.Fatalf("records %+v", s)
	}
	g := e.group()
	if got := e.b.handling(&g, e.now, asIs); len(got) != 1 || !strings.HasSuffix(got[0], "Token ci recorded a silence until resolved") {
		t.Errorf("handling: %q", got)
	}
	e.after(11 * time.Minute)
	if len(e.fs.buzzes) != 1 {
		t.Errorf("%d buzzes: a token's silence held people back", len(e.fs.buzzes))
	}
	e.post("critical", false)
	e.after(time.Second)
	if s := e.st.SilenceRecords(); e.now.Before(s[0].EndsAt) {
		t.Errorf("the record lasts beyond the alert: %+v", s)
	}
}

// Silences other than the one made for the alert outlast it: one by labels and another alert's, though both cover it.
// And an alert that only another's covers has that one until its own end, without ending it.
func TestResolvingEndsOnlyItsOwnSilence(t *testing.T) {
	e := newRouted(t)
	ctx := t.Context()
	e.post("critical", true)
	e.after(time.Second)
	id := e.group().ID
	if _, err := e.b.SilenceLabels(ctx, map[string]string{"alertname": "CertificateExpiring"}, 24*time.Hour, alice, "by its labels"); err != nil {
		t.Fatal(err)
	}
	if err := e.st.PutSilence(store.SilenceRecord{ID: "other", Matchers: []store.Matcher{{Name: "service", Value: "shop", IsEqual: true}}, StartsAt: e.now,
		EndsAt: e.now.Add(UntilResolved), CreatedBy: "Bob", Kind: "person", UntilResolved: "another"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.Silence(ctx, id, UntilResolved, alice, "this one"); err != nil {
		t.Fatal(err)
	}
	e.post("critical", false)
	e.after(time.Second)
	left := map[string]bool{}
	for _, s := range e.st.SilenceRecords() {
		left[s.Comment+s.UntilResolved] = e.now.Before(s.EndsAt)
	}
	if len(left) != 3 || !left["by its labels"] || !left["another"] || left["this one"+id] {
		t.Errorf("which silences still last: %v", left)
	}

	e.after(time.Minute)
	e.post("critical", true)
	e.after(time.Second)
	if g := e.group(); !g.Quiet || g.Silence.ID != "other" || !g.Silence.UntilResolved {
		t.Fatalf("under another alert's: %+v", g.Silence)
	}
	e.post("critical", false)
	e.after(time.Second)
	if g := e.group(); g.Firing() || g.Silence.Pauses(e.now) || !slices.ContainsFunc(e.st.SilenceRecords(), func(s store.SilenceRecord) bool { return s.ID == "other" && e.now.Before(s.EndsAt) }) {
		t.Errorf("%s, silence %+v, records %+v", g.Status, g.Silence, e.st.SilenceRecords())
	}
}

// failingAM is the router while its silences cannot be written, as on a full disk.
type failingAM struct {
	Silencer
	fails bool
}

func (a *failingAM) ExpireSilence(ctx context.Context, id string) error {
	if a.fails {
		return errors.New("database or disk is full")
	}
	return a.Silencer.ExpireSilence(ctx, id)
}

// When the silence cannot be ended with its alert, people hear of the recovery all the same, and of the alert when it
// fires again.
func TestSilenceLeftOverEndsOnTheNextFailure(t *testing.T) {
	e := newRouted(t)
	am := &failingAM{Silencer: e.r}
	e.b.d.AM = am
	e.post("critical", true)
	e.after(time.Second)
	if _, err := e.b.Silence(t.Context(), e.group().ID, UntilResolved, alice, "known"); err != nil {
		t.Fatal(err)
	}
	e.heard()
	am.fails = true
	e.post("critical", false)
	e.after(time.Second)
	if g := e.group(); g.Firing() || e.heard() != "resolved critical" {
		t.Fatalf("resolved: %+v", g)
	}
	am.fails = false
	e.after(time.Minute)
	e.post("critical", true)
	e.after(time.Second)
	e.after(time.Second)
	if g := e.group(); !g.Firing() || g.Silence != nil || g.Quiet || e.heard() != "firing critical" || len(e.fs.sends) != 2 {
		t.Errorf("fires again: silence %+v, quiet %v, %d cards", g.Silence, g.Quiet, len(e.fs.sends))
	}
}

// How long an alert is silenced for, as callers write it. A timed silence still lasts 24 hours at most, and only
// "resolved" asks for more; a silence by labels is timed.
func TestSilenceTime(t *testing.T) {
	for in, want := range map[string]time.Duration{"30m": 30 * time.Minute, "24h": 24 * time.Hour, "resolved": UntilResolved} {
		if d, err := SilenceTime(in); err != nil || d != want {
			t.Errorf("%q: %v %v", in, d, err)
		}
	}
	for _, in := range []string{"", "0s", "-1h", "24h1s", "720h", "Resolved", "soon"} {
		if d, err := SilenceTime(in); !errors.Is(err, ErrBadInput) {
			t.Errorf("%q: %v %v", in, d, err)
		}
	}
	e := newRouted(t)
	e.post("critical", true)
	e.after(time.Second)
	if _, err := e.b.Silence(t.Context(), e.group().ID, 25*time.Hour, alice, "too long"); !errors.Is(err, ErrBadInput) {
		t.Errorf("25 hours: %v", err)
	}
	// by labels a person's lasts as long as they say; a standalone token's is recorded for 24 hours at most
	if s, err := e.b.SilenceLabels(t.Context(), map[string]string{"service": "shop"}, 30*24*time.Hour, alice, "every alert"); err != nil || s.EndsAt.Sub(s.StartsAt) != 30*24*time.Hour {
		t.Errorf("by labels for 30 days: %+v %v", s, err)
	}
	if _, err := e.b.SilenceLabels(t.Context(), map[string]string{"service": "shop"}, 25*time.Hour, Actor{Name: "ci", Via: "api", Key: "token:ci"}, "every alert"); !errors.Is(err, ErrBadInput) {
		t.Errorf("a token's by labels for 25 hours: %v", err)
	}
}
