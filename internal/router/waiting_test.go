package router

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// restarted is the environment after Beacon stopped, however it did, and started again down later: a new
// router over the same store.
func (e *env) restarted(down time.Duration) {
	e.now = e.now.Add(down)
	e.r = New(e.r.cfg, e.st, e.s, func() time.Time { return e.now }, nil)
	e.r.Restore(e.st.Groups())
}

func once(alertname string, ends time.Time) []Postable {
	return []Postable{{Labels: map[string]string{"alertname": alertname, "severity": "critical"},
		Annotations: map[string]string{"summary": "the deploy failed"}, EndsAt: ends}}
}

// TestAcceptedAlertSurvivesRestart: an alert that a sender posts once and that was accepted is told after a
// restart, however long that took, and once.
func TestAcceptedAlertSurvivesRestart(t *testing.T) {
	for _, down := range []time.Duration{0, time.Hour} {
		e := newEnv(t, Config{GroupBy: []string{"alertname"}, GroupWait: 30 * time.Second, ResolveTimeout: 5 * time.Minute})
		e.r.Restore(nil)
		if err := e.r.Ingest("ci", once("DeployFailed", time.Time{})); err != nil {
			t.Fatal(err)
		}
		e.tick(20 * time.Second)
		e.restarted(down)
		e.tick(5 * time.Second)
		if hooks := e.s.take(); down == 0 && len(hooks) != 0 {
			t.Fatalf("told before group_wait passed: %v", hooks)
		} else if down > 0 && len(hooks) != 1 {
			t.Fatalf("after %s: %d told at the first flush", down, len(hooks))
		} else {
			e.tick(5 * time.Second)
			hooks = append(hooks, e.s.take()...)
			if len(hooks) != 1 || hooks[0].Status != "firing" || hooks[0].Alerts[0].Labels[SenderLabel] != "ci" ||
				hooks[0].Alerts[0].Annotations["summary"] != "the deploy failed" {
				t.Fatalf("after %s: %v", down, hooks)
			}
		}
		if left := e.st.WaitingAlerts(); len(left) != 0 {
			t.Errorf("still waiting after it was told: %v", left)
		}
		e.tick(6 * time.Minute)
		if hooks := e.s.take(); len(hooks) != 1 || hooks[0].Status != "resolved" {
			t.Errorf("its end: %v", hooks)
		}
	}
}

// TestWaitingAlerts: what waits is an alert of a sender that nobody was told of, for as long as it fires.
func TestWaitingAlerts(t *testing.T) {
	e := newEnv(t, Config{GroupBy: []string{"severity"}, GroupWait: 30 * time.Second, GroupInterval: 2 * time.Minute, ResolveTimeout: 5 * time.Minute})
	e.r.Restore(nil)
	waiting := func(want ...string) {
		t.Helper()
		got := map[string]bool{}
		for _, a := range e.st.WaitingAlerts() {
			got[a.Labels["alertname"]] = true
		}
		if len(got) != len(want) {
			t.Fatalf("waiting: %v, not %v", got, want)
		}
		for _, w := range want {
			if !got[w] {
				t.Fatalf("waiting: %v, not %v", got, want)
			}
		}
	}
	post := func(name string, ends time.Time) {
		t.Helper()
		if err := e.r.Ingest("ci", once(name, ends)); err != nil {
			t.Fatal(err)
		}
	}
	e.fire(down("web")) // the rule engine sends it again
	waiting()
	post("One", time.Time{})
	waiting("One")
	post("One", e.now) // the sender takes it back
	waiting()
	post("One", time.Time{})
	e.tick(30 * time.Second)
	waiting()
	post("One", time.Time{}) // told already
	waiting()
	post("Two", time.Time{}) // joins the group, told after group_interval
	waiting("Two")

	// Told of One, not of Two: after a restart only Two is news, though the bridge keeps the group.
	e.s.take()
	e.restarted(time.Minute)
	waiting("Two")
	e.tick(time.Second)
	if hooks := e.s.take(); len(hooks) != 1 || len(hooks[0].Alerts) != 1 || hooks[0].Alerts[0].Labels["alertname"] != "Two" {
		t.Fatalf("after the restart: %v", hooks)
	}
	waiting()

	// An alert that ends before anybody could be told, as a silence covers it, waits no longer.
	e.r.SetConfig(Config{GroupBy: []string{"severity"}, ResolveTimeout: 5 * time.Minute,
		Maintenance: func(service string, _ time.Time) bool { return service == "ci" }})
	ps := once("Three", time.Time{})
	ps[0].Labels["service"], ps[0].Labels["severity"] = "ci", "warning"
	if err := e.r.Ingest("ci", ps); err != nil {
		t.Fatal(err)
	}
	e.tick(time.Minute)
	waiting("Three")
	e.tick(5 * time.Minute)
	waiting()
}

// TestAlertIsKeptBeforeTheAnswer: when an alert cannot be kept, its sender hears so and sends it again.
func TestAlertIsKeptBeforeTheAnswer(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	r := New(Config{GroupBy: []string{"alertname"}}, st, &sink{}, nil, nil)
	r.Restore(nil)
	_ = st.Close()
	if err := r.Ingest("ci", once("DeployFailed", time.Time{})); err == nil {
		t.Error("accepted without being kept")
	}
	if err := r.Ingest("", once("DeployFailed", time.Time{})); err != nil {
		t.Errorf("the rule engine's, which it sends again: %v", err)
	}
}
