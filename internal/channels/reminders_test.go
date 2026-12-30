package channels

import (
	"context"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// remindEnv is a firing alert of a monitor that asks for a reminder every 5 minutes, told to one channel,
// with a clock of its own.
func remindEnv(t *testing.T) (s *Service, e *testutil.Env, g store.Group, now *time.Time) {
	t.Helper()
	at := time.Now().UTC().Truncate(time.Second)
	now = &at
	e = testutil.NewWith(t, func(d *bridge.Deps) {
		d.Config.AckTTL = config.Duration(4 * time.Hour)
		d.Now = func() time.Time { return *now }
	})
	g, ok := e.Store.Group(testutil.GroupID())
	if !ok {
		t.Fatal("no alert firing")
	}
	m := monitor.Monitor{ID: g.Labels["service"], Interval: 60, ResendInterval: 5, Channels: []string{"ops"}}
	s, err := New(Deps{Store: e.Store, Bridge: e.Bridge, Key: make([]byte, 32), Now: func() time.Time { return *now },
		Monitors: func() []monitor.Monitor { return []monitor.Monitor{m} }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(context.Background(), Actor{Name: "alice", Via: "api"}, Input{ID: "ops", Name: "Ops", Type: "discord",
		Secrets: map[string]string{"webhook_url": (&receiver{}).server(t).URL}}, false); err != nil {
		t.Fatal(err)
	}
	s.Notify(bridge.Transition{Event: "firing", Group: g.ID, Episode: g.Episode, Severity: "critical", Service: m.ID, Title: "down", StartsAt: g.StartsAt})
	return s, e, g, now
}

// reminders runs the clock on, a minute at a time as the leader's loop does more often, and answers after
// how many minutes each reminder was queued.
func reminders(t *testing.T, s *Service, e *testutil.Env, group string, now *time.Time, minutes int) []int {
	t.Helper()
	count := func() (n int) {
		rows, _ := e.Store.Notifications(group, "", "", 0)
		for _, r := range rows {
			if r.Event == "reminder" {
				n++
			}
		}
		return n
	}
	var out []int
	had := count()
	for i := 1; i <= minutes; i++ {
		*now = now.Add(time.Minute)
		s.remind()
		s.Deliver(context.Background())
		if n := count(); n != had {
			had = n
			out = append(out, i)
		}
	}
	return out
}

func sameMinutes(t *testing.T, what string, got []int, want ...int) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %v, want %v", what, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s: %v, want %v", what, got, want)
		}
	}
}

// TestRemindersDouble: the pause after each reminder is twice the one before, up to a day. They used to
// come at the same pause for as long as the alert fired.
func TestRemindersDouble(t *testing.T) {
	s, e, g, now := remindEnv(t)
	sameMinutes(t, "reminders", reminders(t, s, e, g.ID, now, 200), 5, 15, 35, 75, 155)
	if p := reminderPause(5*time.Minute, 40); p != 24*time.Hour {
		t.Errorf("the longest pause: %v", p)
	}
	if p := reminderPause(48*time.Hour, 3); p != 48*time.Hour {
		t.Errorf("a monitor that asks for a longer pause: %v", p)
	}
}

// TestNoRemindersWhileHeld: an acknowledgement, a person's or an agent's, stops the reminders, and they go
// on when it lapses, soon and then from the first pause again; a token's stops none.
func TestNoRemindersWhileHeld(t *testing.T) {
	ctx := context.Background()
	s, e, g, now := remindEnv(t)
	if _, err := e.Bridge.Ack(ctx, g.ID, bridge.Actor{Name: "ci", Via: "api", Key: "token:ci"}, ""); err != nil {
		t.Fatal(err)
	}
	sameMinutes(t, "a token's acknowledgement", reminders(t, s, e, g.ID, now, 20), 5, 15)
	for _, who := range []bridge.Actor{{Name: "alice", Via: "console", Key: "user:alice"}, {Name: "alice / helper", Via: "mcp", Key: "agent:helper"}} {
		if _, err := e.Bridge.Ack(ctx, g.ID, who, ""); err != nil {
			t.Fatal(err)
		}
		sameMinutes(t, who.Name+"'s acknowledgement", reminders(t, s, e, g.ID, now, 240))
		*now = now.Add(time.Minute)
		e.Bridge.Tick(ctx) // the acknowledgement lapses after four hours
		sameMinutes(t, "after it lapsed", reminders(t, s, e, g.ID, now, 40), 2, 12, 32)
	}
}

// TestReminderNotSentOnceHeld: a reminder that waits for a provider that is down says nothing any more
// once someone has the alert.
func TestReminderNotSentOnceHeld(t *testing.T) {
	ctx := context.Background()
	s, e, g, now := remindEnv(t)
	s.Deliver(ctx)
	*now = now.Add(5 * time.Minute)
	s.remind()
	if _, err := e.Bridge.Silence(ctx, g.ID, time.Hour, bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}, "on it"); err != nil {
		t.Fatal(err)
	}
	s.Deliver(ctx)
	same(t, "the record", told(t, e.Store, g.ID, ""), "ops firing delivered 1", "ops reminder withdrawn 0")
}
