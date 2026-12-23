package channels

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
)

const secretURLPath = "/hook/T0K3N-in-the-address"

// told are an alert's rows for its channels, the oldest first, as "channel event result attempts error".
func told(t *testing.T, st *store.Store, alert, episode string) []string {
	t.Helper()
	rows, err := st.Notifications(alert, episode, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		if r.To != store.NoticeToChannel {
			continue
		}
		out = append(out, strings.TrimSpace(strings.Join([]string{r.Channel, r.Event, r.Result, string(rune('0' + r.Attempts)), r.Error}, " ")))
	}
	return out
}

func same(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

// TestNotificationsAreRecorded: every notice of a channel leaves a row on the alert: delivered, tried
// again and why, given up after a day, or withdrawn with its channel. A delivered one used to leave no
// trace, and a given-up one only a line of the operation log under the channel.
func TestNotificationsAreRecorded(t *testing.T) {
	s, st, now := newService(t, []monitor.Monitor{{ID: "web", Channels: []string{"works", "fails", "goes"}}}, map[string]bool{})
	ctx, who := context.Background(), Actor{Name: "alice", Via: "api"}
	good, bad := &receiver{}, &receiver{fail: true}
	for name, url := range map[string]string{"Works": good.server(t).URL, "Fails": bad.server(t).URL, "Goes": bad.server(t).URL} {
		if _, err := s.Save(ctx, who, Input{Name: name, Type: "discord", Secrets: map[string]string{"webhook_url": url + secretURLPath}}, false); err != nil {
			t.Fatal(err)
		}
	}
	started := *now
	tr := bridge.Transition{Event: "firing", Group: "g1", Episode: "e1", Severity: "critical", Title: "Website is down", Monitor: "web", StartsAt: started}
	s.Notify(tr)
	sorted := func() map[string]string {
		out := map[string]string{}
		for _, l := range told(t, st, "g1", "e1") {
			c, rest, _ := strings.Cut(l, " ")
			out[c] = rest
		}
		return out
	}
	if got := sorted(); got["works"] != "firing waiting 0" || got["fails"] != "firing waiting 0" || len(got) != 3 {
		t.Fatalf("queued: %q", got)
	}
	s.Deliver(ctx)
	if got := sorted(); got["works"] != "firing delivered 1" || got["fails"] != "firing retrying 1 discord: HTTP 502" {
		t.Fatalf("after a try: %q", got)
	}
	rows, _ := st.Notifications("g1", "e1", "", 0)
	for _, r := range rows {
		if r.To != store.NoticeToChannel || r.Type != "discord" || r.Name == "" || !r.At.Equal(started) || !r.TriedAt.Equal(started) ||
			(r.Result == store.NoticeRetrying) != r.NextAt.After(started) {
			t.Errorf("row: %+v", r)
		}
	}
	if _, err := s.Delete(ctx, who, "goes"); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Minute)
	s.Deliver(ctx)
	if got := sorted(); got["fails"] != "firing retrying 2 discord: HTTP 502" || got["goes"] != "firing withdrawn 1 discord: HTTP 502" || got["works"] != "firing delivered 1" {
		t.Fatalf("after another try: %q", got)
	}
	*now = started.Add(giveUpAfter + time.Minute)
	s.Deliver(ctx)
	if got := sorted(); got["fails"] != "firing given_up 2 discord: HTTP 502" || len(st.Notices()) != 0 {
		t.Fatalf("after a day: %q", got)
	}

	// Kept for as long as asked, whether delivered or not.
	if n, err := st.PruneNotifications(started); err != nil || n != 0 {
		t.Errorf("nothing is older: %d %v", n, err)
	}
	if n, err := st.PruneNotifications(started.Add(time.Second)); err != nil || n != 3 || len(told(t, st, "g1", "")) != 0 {
		t.Errorf("pruned: %d %v", n, err)
	}
}

// TestRecoveryFollowsItsNotice: a recovery goes to the channels that were told of the episode, whatever
// the monitor names since; one of an alert from before the record goes where it went.
func TestRecoveryFollowsItsNotice(t *testing.T) {
	ms := []monitor.Monitor{{ID: "web", Channels: []string{"first"}}}
	s, st, now := newService(t, ms, map[string]bool{})
	ctx, who := context.Background(), Actor{Name: "alice", Via: "api"}
	rcv := &receiver{}
	srv := rcv.server(t)
	for _, name := range []string{"First", "Second"} {
		if _, err := s.Save(ctx, who, Input{Name: name, Type: "discord", Secrets: map[string]string{"webhook_url": srv.URL}}, false); err != nil {
			t.Fatal(err)
		}
	}
	at := func(event, group, episode string) bridge.Transition {
		return bridge.Transition{Event: event, Group: group, Episode: episode, Severity: "critical", Title: "Website is down", Monitor: "web", StartsAt: *now, ResolvedAt: *now}
	}
	s.Notify(at("firing", "g1", "e1"))
	ms[0].Channels = []string{"second"}
	*now = now.Add(time.Minute)
	s.Notify(at("resolved", "g1", "e1"))
	s.Notify(at("resolved", "g2", "e1"))
	same(t, "the recovery", told(t, st, "g1", "e1"), "first firing waiting 0", "first resolved waiting 0")
	same(t, "the recovery of an alert without a record", told(t, st, "g2", "e1"), "second resolved waiting 0")
}

// TestNoSecretInARecord: whatever a delivery's error quotes, the row holds no address and none of the
// channel's secrets.
func TestNoSecretInARecord(t *testing.T) {
	err := errors.New(`telegram: Post "https://api.telegram.org/bot12:AbCd-ef/sendMessage": dial tcp 192.0.2.1:443: refused; key p@ss/word (p%40ss%2Fword)` + "\nmore")
	got := bridge.NoticeError(err, "12:AbCd-ef", "p@ss/word", "")
	for _, bad := range []string{"AbCd", "https://", "p@ss", "p%40ss", "\n"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q is in %q", bad, got)
		}
	}
	if !strings.HasPrefix(got, "telegram: Post") || !strings.Contains(got, "refused") {
		t.Errorf("the reason is gone: %q", got)
	}
}
