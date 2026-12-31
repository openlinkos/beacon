package bridge

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/router"
)

// host posts one machine's HostDown, firing or ended; all of them are one group.
func (e *routed) host(machine, sev string, firing bool) {
	e.t.Helper()
	p := router.Postable{Labels: map[string]string{"alertname": "HostDown", "machine": machine, "severity": sev}, StartsAt: e.now, EndsAt: e.now}
	if firing {
		p.EndsAt, p.Annotations = e.now.Add(48*time.Hour), map[string]string{"summary": machine + " is down", "reason": "timeout"}
	}
	if err := e.r.Ingest("", []router.Postable{p}); err != nil {
		e.t.Fatal(err)
	}
}

// lastCard is the text of the newest card sent.
func (e *routed) lastCard() string { return cardText(e.fs.sends[len(e.fs.sends)-1]) }

// Another alert that joins a group is told as news of its own, whoever acknowledged the ones before it,
// and escalation starts over for it.
func TestAlertJoinsAnAcknowledgedGroup(t *testing.T) {
	e := newRouted(t)
	ctx := context.Background()
	e.host("web-1", "critical", true)
	e.after(time.Second)
	if _, err := e.b.Ack(ctx, e.group().ID, alice, "on it"); err != nil {
		t.Fatal(err)
	}
	if got := e.heard(); got != "firing critical" || len(e.fs.sends) != 1 {
		t.Fatalf("firing: %q, %d cards", got, len(e.fs.sends))
	}
	e.after(30 * time.Minute)
	e.host("db-1", "critical", true)
	e.after(time.Second)
	g := e.group()
	if g.Ack != nil || len(g.PriorAcks) != 1 {
		t.Errorf("the acknowledgement was of web-1 alone: %+v, before %+v", g.Ack, g.PriorAcks)
	}
	if len(e.told) != 1 || e.told[0].Added != "db-1 is down" {
		t.Errorf("channels are told what is new: %+v", e.told)
	}
	if got := e.heard(); got != "alert_added critical" || len(e.fs.sends) != 2 {
		t.Fatalf("db-1: told %q, %d cards", got, len(e.fs.sends))
	}
	if c := e.lastCard(); !strings.Contains(c, "New: db-1 is down") || !strings.Contains(c, `"value":"ack"`) {
		t.Errorf("card: %s", c)
	}
	e.after(11 * time.Minute)
	if len(e.fs.buzzes) != 1 {
		t.Errorf("escalation: %d buzzes", len(e.fs.buzzes))
	}
	if k := e.kinds(); count(k, "alert_added") != 1 || count(k, "acknowledged") != 1 {
		t.Errorf("record: %v", k)
	}

	// an alert that ended and fires again is news again; one that only ends, or only changes its severity, is none
	if _, err := e.b.Ack(ctx, g.ID, alice, "both"); err != nil {
		t.Fatal(err)
	}
	e.after(3 * time.Minute)
	e.host("db-1", "critical", false)
	e.after(time.Second)
	if got := e.heard(); got != "" || e.group().Ack == nil {
		t.Errorf("db-1 is back: told %q", got)
	}
	e.after(3 * time.Minute)
	e.host("db-1", "critical", true)
	e.after(time.Second)
	if got := e.heard(); got != "alert_added critical" || e.group().Ack != nil {
		t.Errorf("db-1 is down again: told %q", got)
	}
	if _, err := e.b.Ack(ctx, g.ID, alice, "both"); err != nil {
		t.Fatal(err)
	}
	e.after(3 * time.Minute)
	e.host("db-1", "critical", false)
	e.host("db-1", "warning", true)
	e.after(time.Second)
	if got := e.heard(); got != "" || e.group().Ack == nil {
		t.Errorf("db-1 is only a warning now: told %q", got)
	}
}

// A storm tells people once in each group_interval, not once for each machine, and does not put the
// phone off again and again.
func TestStormOfAlerts(t *testing.T) {
	e := newRouted(t)
	names := strings.Fields("a b c d e f g h i j k l m n o p q r s t u v w x y z aa ab ac ad ae af ag ah ai aj")
	for i := range 36 { // 12 minutes, one every 20 seconds
		e.host("web-"+names[i], "critical", true)
		e.after(20 * time.Second)
		if i == 28 && len(e.fs.buzzes) != 0 {
			t.Errorf("a phone rings before its time")
		}
	}
	if n := len(e.fs.sends); n < 5 || n > 7 {
		t.Errorf("%d cards in 12 minutes", n)
	}
	if n := len(e.fs.buzzes); n < 1 || n > 2 {
		t.Errorf("%d buzzes in 12 minutes", n)
	}
	if n := len(e.told); n != len(e.fs.sends) {
		t.Errorf("channels were told %d times", n)
	}
	if c := e.lastCard(); !strings.Contains(c, "and 3 more") {
		t.Errorf("a long list is cut: %s", c)
	}
}

// A silence by labels holds what it covers: an alert it does not cover ends its hold on the group, at
// the same severity too.
func TestAlertJoinsOutsideTheSilence(t *testing.T) {
	e := newRouted(t)
	ctx := context.Background()
	e.host("web-1", "critical", true)
	e.after(time.Second)
	if _, err := e.b.SilenceLabels(ctx, map[string]string{"machine": "web-1"}, 4*time.Hour, alice, "new disk"); err != nil {
		t.Fatal(err)
	}
	if g := e.group(); !g.Silence.Pauses(e.now) {
		t.Fatalf("silenced: %+v", g.Silence)
	}
	e.heard()
	e.after(10 * time.Minute)
	e.host("db-1", "critical", true)
	e.after(time.Second)
	if g := e.group(); g.Silence != nil || g.Ack != nil {
		t.Errorf("the silence is of web-1 alone: %+v, %+v", g.Silence, g.Ack)
	}
	if got := e.heard(); got != "alert_added critical" || len(e.fs.sends) != 2 || !strings.Contains(e.lastCard(), "New: db-1 is down") {
		t.Fatalf("db-1: told %q, %d cards", got, len(e.fs.sends))
	}
	e.after(11 * time.Minute)
	if len(e.fs.buzzes) != 1 {
		t.Errorf("escalation: %d buzzes", len(e.fs.buzzes))
	}
	if _, err := e.b.Ack(ctx, e.group().ID, alice, "db-1 too"); err != nil {
		t.Fatal(err)
	}
	e.after(4 * time.Hour) // the silence is over, and web-1 still down
	e.after(time.Second)
	if got := e.heard(); got != "alert_added critical" || !strings.Contains(e.lastCard(), "New: web-1 is down") {
		t.Errorf("web-1 after its silence: told %q", got)
	}
}

// Whoever acknowledged a silenced alert has not acknowledged one that joined it later.
func TestAlertJoinsUnderASilence(t *testing.T) {
	e := newRouted(t)
	ctx := context.Background()
	if _, err := e.r.CreateSilence(ctx, map[string]string{"alertname": "HostDown"}, e.now, e.now.Add(time.Hour), "Bob", "person", "moving the rack", ""); err != nil {
		t.Fatal(err)
	}
	e.host("web-1", "critical", true)
	e.after(time.Second)
	if _, err := e.b.Ack(ctx, e.group().ID, alice, "expected"); err != nil {
		t.Fatal(err)
	}
	e.after(10 * time.Minute)
	e.host("db-1", "critical", true)
	e.after(time.Second)
	if g := e.group(); g.Ack != nil || len(g.Alerts) != 2 || e.heard() != "" {
		t.Errorf("listed under the silence: %d alerts, %+v", len(g.Alerts), g.Ack)
	}
	e.after(50 * time.Minute)
	e.after(5 * time.Second)
	if got := e.heard(); got != "firing critical" || len(e.fs.sends) != 1 {
		t.Errorf("after the silence: told %q, %d cards", got, len(e.fs.sends))
	}
}

// A notice made from the list of alerts, such as a reminder, says why and from where as the first did.
func TestTransitionOfSaysWhy(t *testing.T) {
	e := newRouted(t)
	p := router.Postable{Labels: map[string]string{"alertname": "MonitorDown", "service": "shop", "monitor": "shop-api", "severity": "critical"},
		StartsAt: e.now, EndsAt: e.now.Add(time.Hour), Annotations: map[string]string{"summary": "Shop API is down", "reason": "http_status", "locations": "fra, nrt",
			"members": "shop-api: http_status"}}
	if err := e.r.Ingest("", []router.Postable{p}); err != nil {
		t.Fatal(err)
	}
	e.after(time.Second)
	first := e.told[0]
	again := e.b.TransitionOf(e.b.Groups(true)[0])
	if again.Event != EventReminder {
		t.Errorf("event %s", again.Event)
	}
	if again.Event = first.Event; again != first || again.Reason != "http_status" || again.Locations != "fra, nrt" {
		t.Errorf("a later notice says\n%+v, the first said\n%+v", again, first)
	}
}

// An acknowledgement that runs out while the alert still fires is told as the end of a silence is: an
// install whose alerts go to channels alone has no phone that would ring later.
func TestAcknowledgementRunsOut(t *testing.T) {
	e := newRouted(t)
	ctx := context.Background()
	e.host("web-1", "critical", true)
	e.after(time.Second)
	if _, err := e.b.Ack(ctx, e.group().ID, alice, "on it"); err != nil {
		t.Fatal(err)
	}
	e.heard()
	e.after(3 * time.Hour)
	if got := e.heard(); got != "" {
		t.Fatalf("told while it holds: %q", got)
	}
	e.after(61 * time.Minute)
	if got := e.heard(); got != "ack_ended critical" || e.group().Ack != nil {
		t.Errorf("told %q", got)
	}
	if len(e.fs.sends) != 2 || !strings.Contains(e.lastCard(), "Acknowledgement ended") || !strings.Contains(e.lastCard(), `"value":"ack"`) {
		t.Errorf("%d cards: %s", len(e.fs.sends), e.lastCard())
	}
	e.after(9 * time.Minute)
	if len(e.fs.buzzes) != 0 || e.heard() != "" {
		t.Errorf("escalation starts over: %d buzzes", len(e.fs.buzzes))
	}
	e.after(2 * time.Minute)
	if len(e.fs.buzzes) != 1 {
		t.Errorf("escalation: %d buzzes", len(e.fs.buzzes))
	}
	// an agent's is no different
	if _, err := e.b.Ack(ctx, e.group().ID, Actor{Name: "bot", Via: "mcp", Key: "agent:bot"}, "looking"); err != nil {
		t.Fatal(err)
	}
	e.after(4 * time.Hour)
	if got := e.heard(); got != "" || len(e.fs.buzzes) != 1 {
		t.Errorf("told %q, %d buzzes", got, len(e.fs.buzzes))
	}
	e.after(time.Minute)
	if got := e.heard(); got != "ack_ended critical" || len(e.fs.sends) != 3 {
		t.Errorf("told %q, %d cards", got, len(e.fs.sends))
	}
	// a token's holds nobody back, and its end is no news
	if _, err := e.b.Ack(ctx, e.group().ID, Actor{Name: "ci", Via: "api", Key: "token:ci"}, "looking"); err != nil {
		t.Fatal(err)
	}
	e.after(5 * time.Hour)
	if got := e.heard(); got != "" {
		t.Errorf("told %q", got)
	}
}
