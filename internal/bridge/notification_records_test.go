package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/notify"
	"github.com/openlinkos/beacon/internal/store"
)

type brokenPush struct{ fakePush }

func (p *brokenPush) Send(context.Context, notify.Emergency) (string, error) {
	return "", errors.New(`pushover: Post "https://api.pushover.net/1/messages.json?token=app-token-1": timed out`)
}

// noticesOf are an alert's rows, the oldest first, as "provider event result attempts".
func noticesOf(t *testing.T, e *env, id, episode string) []string {
	t.Helper()
	p, err := e.b.NotificationRecords(id, episode, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for i := len(p.Notifications) - 1; i >= 0; i-- {
		r := p.Notifications[i]
		if r.To != store.NoticeToRecipients || r.Alert != id {
			t.Errorf("row: %+v", r)
		}
		out = append(out, r.Channel+" "+r.Event+" "+r.Result+" "+string(rune('0'+r.Attempts)))
	}
	return out
}

func sameNotices(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

// TestRecipientsAreRecorded: what the recipients were told by each provider is a row on the alert, one
// however many tries it took, with why the last failed and whether another follows. The bridge used to
// keep that a try failed, not why.
func TestRecipientsAreRecorded(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	push := &brokenPush{}
	e.b.d.Pushover = push
	e.b.d.Config.Secrets.PushoverToken = "app-token-1"
	if err := e.b.HandleWebhook(ctx, hook("firing", "critical", "f1")); err != nil {
		t.Fatal(err)
	}
	id := GroupID(hook("firing", "critical").GroupKey)
	sameNotices(t, "at first", noticesOf(t, e, id, ""), "app firing delivered 1")
	e.now = e.now.Add(15 * time.Minute)
	e.b.Tick(ctx)
	e.now = e.now.Add(time.Minute)
	e.b.Tick(ctx)
	sameNotices(t, "escalated", noticesOf(t, e, id, ""), "app firing delivered 1", "feishu-buzz firing delivered 1", "pushover firing retrying 2")
	p, _ := e.b.NotificationRecords(id, "", "", 0)
	last := p.Notifications[0]
	if !strings.HasPrefix(last.Error, "pushover: ") || !strings.Contains(last.Error, "timed out") || strings.Contains(last.Error, "https") || strings.Contains(last.Error, "app-token-1") ||
		!last.TriedAt.Equal(e.now) || !last.NextAt.After(e.now) {
		t.Errorf("the failed one: %+v", last)
	}
	if names := p.Notifications[1].Names; len(names) != 1 || names[0] != "Alice" {
		t.Errorf("whom Feishu rang: %v", names)
	}

	// once someone has the alert nothing is tried again
	if _, err := e.b.Ack(ctx, id, Actor{Name: "alice", Via: "console", Key: "user:alice"}, ""); err != nil {
		t.Fatal(err)
	}
	if got := noticesOf(t, e, id, ""); got[2] != "pushover firing given_up 2" {
		t.Errorf("acknowledged: %q", got)
	}
	e.now = e.now.Add(time.Minute)
	if err := e.b.HandleWebhook(ctx, hook("resolved", "critical", "f1")); err != nil {
		t.Fatal(err)
	}
	if got := noticesOf(t, e, id, ""); len(got) != 4 || got[3] != "app resolved delivered 1" {
		t.Errorf("resolved: %q", got)
	}

	// the next episode has rows of its own, and those of the one before stay
	first := p.Notifications[0].Episode
	e.now = e.now.Add(time.Hour)
	if err := e.b.HandleWebhook(ctx, hook("firing", "critical", "f2")); err != nil {
		t.Fatal(err)
	}
	g, _ := e.st.Group(id)
	sameNotices(t, "the next episode", noticesOf(t, e, id, g.Episode), "app firing delivered 1")
	if got := noticesOf(t, e, id, first); len(got) != 4 {
		t.Errorf("the first episode: %q", got)
	}
	page, err := e.b.NotificationRecords(id, "", "", 2)
	if err != nil || len(page.Notifications) != 2 || page.Before == "" {
		t.Fatalf("a page: %+v %v", page, err)
	}
	rest, err := e.b.NotificationRecords(id, "", page.Before, 0)
	if err != nil || len(rest.Notifications) != 3 || rest.Before != "" {
		t.Errorf("the rest: %+v %v", rest, err)
	}
	if _, err := e.b.NotificationRecords("0123456789ab", "", "", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown alert: %v", err)
	}

	// history goes with the incidents'
	e.now = e.now.Add(config.DefaultIncidentRetention + time.Hour)
	e.b.pruneOutcomes()
	if left, err := e.st.Notifications(id, "", "", 0); err != nil || len(left) != 0 {
		t.Errorf("kept too long: %v %v", left, err)
	}
}

type flakyWebhook struct{ err error }

func (f *flakyWebhook) Send(context.Context, []byte) error { return f.err }

// TestQueuedRecipientsAreRecorded: the notification webhook has a queue of its own, and its rows go by it.
func TestQueuedRecipientsAreRecorded(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	hookTo := &flakyWebhook{err: errors.New("notification webhook: HTTP 500")}
	e.b.d.NotificationWebhook = hookTo
	e.b.d.Config.Escalation["critical"] = config.Policy{Channel: config.NotificationWebhookChannel}
	if err := e.b.HandleWebhook(ctx, hook("firing", "critical", "f1")); err != nil {
		t.Fatal(err)
	}
	id := GroupID(hook("firing", "critical").GroupKey)
	sameNotices(t, "queued", noticesOf(t, e, id, ""), "notification_webhook firing waiting 0")
	try := func() {
		t.Helper()
		g, _ := e.st.Group(id)
		e.b.finishWebhook(ctx, id, config.NotificationWebhookChannel, g.WebhookNotices[0], hookTo.err)
	}
	try()
	sameNotices(t, "failed", noticesOf(t, e, id, ""), "notification_webhook firing retrying 1")
	hookTo.err = nil
	try()
	sameNotices(t, "delivered", noticesOf(t, e, id, ""), "notification_webhook firing delivered 2")
	raw, _ := json.Marshal(mustDetail(t, e, id))
	if !strings.Contains(string(raw), `"notifications":[{"id":`) {
		t.Errorf("the alert does not carry its record: %s", raw)
	}
}

func mustDetail(t *testing.T, e *env, id string) AlertDetail {
	t.Helper()
	d, err := e.b.AlertDetail(context.Background(), store.Principal{User: "alice", Scopes: []string{"status:read"}}, id, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return d
}
