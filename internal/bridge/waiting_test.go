package bridge

import (
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/router"
)

// TestAlertPostedOnceIsToldOnce: an alert of an alerts:send token is told once, whether Beacon restarts
// before people were told of it or right after.
func TestAlertPostedOnceIsToldOnce(t *testing.T) {
	e := newRouted(t)
	cfg := router.Config{GroupBy: []string{"alertname"}, GroupWait: 30 * time.Second, ResolveTimeout: 5 * time.Minute}
	restart := func() {
		e.r = router.New(cfg, e.st, e.b, func() time.Time { return e.now }, nil)
		e.b.d.AM = e.r
		e.r.Restore(e.st.Groups())
	}
	restart()
	post := router.Postable{Labels: map[string]string{"alertname": "DeployFailed", "severity": "critical"}}
	if err := e.r.Ingest("ci", []router.Postable{post}); err != nil {
		t.Fatal(err)
	}
	restart()
	if len(e.st.Groups()) != 0 || len(e.st.WaitingAlerts()) != 1 {
		t.Fatalf("before group_wait: %d groups, %d waiting", len(e.st.Groups()), len(e.st.WaitingAlerts()))
	}
	e.after(31 * time.Second)
	if e.group(); len(e.fs.sends) != 1 || len(e.told) != 1 || len(e.st.WaitingAlerts()) != 0 {
		t.Fatalf("after the restart: %d cards, %d transitions, %d waiting", len(e.fs.sends), len(e.told), len(e.st.WaitingAlerts()))
	}
	restart()
	e.after(time.Minute)
	e.after(3 * time.Minute)
	if len(e.fs.sends) != 1 || len(e.told) != 1 {
		t.Fatalf("told again after another restart: %d cards, %d transitions", len(e.fs.sends), len(e.told))
	}
	e.after(2 * time.Minute)
	if g := e.group(); g.Firing() || len(e.told) != 2 {
		t.Fatalf("its end: %s, %d transitions", g.Status, len(e.told))
	}
	restart()
	e.after(time.Minute)
	if len(e.fs.sends) != 1 || len(e.told) != 2 {
		t.Fatalf("told again after its end: %d cards, %d transitions", len(e.fs.sends), len(e.told))
	}
}
