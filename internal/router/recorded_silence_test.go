package router

import (
	"context"
	"testing"
	"time"
)

// TestRecordedSilenceMutesNothing checks that a silence that is only recorded, as a token's is, is kept and
// listed but lets what it matches through, so that people are still notified of it.
func TestRecordedSilenceMutesNothing(t *testing.T) {
	e := newEnv(t, base)
	id, err := e.r.RecordSilence(context.Background(), map[string]string{"service": "git"}, e.now, e.now.Add(time.Hour), "ci", "expected", "")
	if err != nil {
		t.Fatal(err)
	}
	e.fire(down("git"), down("hub"))
	e.tick(31 * time.Second)
	if hooks := e.s.take(); len(hooks) != 2 {
		t.Fatalf("a recorded silence muted alerts: %+v", hooks)
	}
	ss, _ := e.r.Silences(context.Background())
	if len(ss) != 1 || ss[0].ID != id || ss[0].Status.State != "active" || ss[0].CreatedBy != "ci" {
		t.Fatalf("the recorded silence is not listed: %+v", ss)
	}
	if err := e.r.ExpireSilence(context.Background(), id); err != nil {
		t.Errorf("ending a recorded silence: %v", err)
	}
}
