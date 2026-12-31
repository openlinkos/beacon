package bridge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/notify"
)

// slow is a provider that answers nothing while it hangs, as one behind a broken network does: a call ends
// after ten seconds, or takes as long as it is told to.
type slow struct {
	mu   sync.Mutex
	hang bool
	took time.Duration // how long an answer takes while it does not hang
	log  []string      // what arrived, in order
}

func (s *slow) call(ctx context.Context, what string) error {
	s.mu.Lock()
	hang, took := s.hang, s.took
	s.mu.Unlock()
	if hang {
		took = 10 * time.Second
	}
	if took > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(took):
		}
	}
	if hang {
		return errors.New("no answer")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, what)
	return nil
}

func (s *slow) set(hang bool, took time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hang, s.took = hang, took
}

func (s *slow) got() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.log)
}

func (s *slow) times(what string) int {
	n := 0
	for _, x := range s.got() {
		if x == what {
			n++
		}
	}
	return n
}

type slowFeishu struct{ *slow }

func (f slowFeishu) SendCard(ctx context.Context, _ string, c feishu.Card, _ string) (string, error) {
	title := cardTitle(c)
	err := f.call(ctx, "card "+title)
	return fmt.Sprintf("om_%s%d", title, f.times("card "+title)), err
}

func (f slowFeishu) PatchCard(ctx context.Context, id string, c feishu.Card) error {
	text := "open"
	switch s := cardText(c); {
	case strings.Contains(s, "Resolved at"):
		text = "resolved"
	case strings.Contains(s, `"template":"yellow"`):
		text = "acknowledged"
	case strings.Contains(s, "Open the current alert card to act."):
		text = "outdated"
	}
	return f.call(ctx, "patch "+id+" "+text)
}

func (f slowFeishu) UrgentApp(ctx context.Context, id string, _ []string) error {
	return f.call(ctx, "buzz "+id)
}

type slowPush struct{ *slow }

func (p slowPush) Send(ctx context.Context, m notify.Emergency) (string, error) {
	err := p.call(ctx, "ring "+m.Title)
	return fmt.Sprintf("%s, %d", m.Title, p.times("ring "+m.Title)), err
}

func (p slowPush) Receipt(context.Context, string) (notify.Receipt, error) {
	return notify.Receipt{}, nil
}

func (p slowPush) Cancel(ctx context.Context, receipt string) error {
	return p.call(ctx, "cancel "+receipt)
}

type slowBot struct{ *slow }

func (b slowBot) Send(ctx context.Context, text string) error {
	first, _, _ := strings.Cut(text, "\n")
	return b.call(ctx, first)
}

func cardTitle(c feishu.Card) string {
	header, _ := c["header"].(map[string]any)
	title, _ := header["title"].(map[string]any)
	s, _ := title["content"].(string)
	return s
}

func firedAlert(name, severity, status string, at time.Time) alertmanager.Webhook {
	labels := map[string]string{"alertname": name, "severity": severity}
	return alertmanager.Webhook{Version: "4", GroupKey: `{}:{alertname="` + name + `"}`, Status: status,
		GroupLabels: map[string]string{"alertname": name}, CommonLabels: labels, CommonAnnotations: map[string]string{"summary": name},
		Alerts: []alertmanager.Alert{{Status: status, Labels: labels, Fingerprint: name, StartsAt: at}}}
}

type hanging struct {
	*env
	t                  *testing.T
	feishu, phone, bot *slow
	stop               func() // ends the lead
}

// running is a bridge that runs, with providers that may hang, and the clock of the test's bubble. What a test has
// otherwise it sets in before: once the bridge runs, it reads its settings on its own ticks, without a lock.
func running(t *testing.T, before ...func(*hanging)) *hanging {
	t.Helper()
	e := &hanging{env: newEnv(t), t: t, feishu: &slow{}, phone: &slow{}, bot: &slow{}}
	start := time.Now()
	e.b.d.Now = func() time.Time { return e.now.Add(time.Since(start)) }
	e.b.d.Feishu, e.b.d.Pushover, e.b.d.Bot = slowFeishu{e.feishu}, slowPush{e.phone}, slowBot{e.bot}
	for _, set := range before {
		set(e)
	}
	e.b.deliveryRoutes = e.b.notificationRoutes()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.b.Run(ctx, nil)
	}()
	e.stop = func() { cancel(); <-done }
	t.Cleanup(e.stop)
	synctest.Wait()
	return e
}

// criticalRings has a critical alert ring the phone and nothing else.
func criticalRings(e *hanging) {
	e.b.d.Config.Escalation["critical"] = config.Policy{Channel: "none", InitialPushover: true}
}

// alert delivers an alert as the router does, which must not wait for any provider.
func (e *hanging) alert(name, severity, status string) {
	e.t.Helper()
	was := time.Now()
	if err := e.b.HandleWebhook(e.t.Context(), firedAlert(name, severity, status, e.b.now())); err != nil {
		e.t.Fatal(err)
	}
	if took := time.Since(was); took > 0 {
		e.t.Fatalf("the router waited %s with %q", took, name)
	}
}

func (e *hanging) want(what string, got []string, want ...string) {
	e.t.Helper()
	if !slices.Equal(got, want) {
		e.t.Fatalf("%s:\n got %q\nwant %q", what, got, want)
	}
}

// TestHangingFeishuHoldsNobodyUp: while Feishu does not answer, an alert for another route is told at once,
// a critical one rings the phone though its card waits behind others, and people can act. When Feishu
// answers again, every card arrives, in the order of the alerts.
func TestHangingFeishuHoldsNobodyUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := running(t, func(e *hanging) {
			e.b.d.Bot = nil // a card that is refused stays Feishu's
			e.b.d.Config.Escalation["info"] = config.Policy{Channel: "none", InitialPushover: true}
		})
		e.feishu.set(true, 0)
		for _, name := range []string{"one", "two", "three"} {
			e.alert(name, "warning", "firing")
		}
		e.alert("urgent", "critical", "firing")
		e.alert("other route", "info", "firing")
		synctest.Wait()
		e.want("the phone at once", e.phone.got(), "ring Info: other route")
		if _, err := e.b.Ack(t.Context(), GroupID(`{}:{alertname="one"}`), alice, ""); err != nil {
			t.Fatal(err)
		}
		synctest.Sleep(14 * time.Second)
		e.want("the phone", e.phone.got(), "ring Info: other route", "ring Critical: urgent")
		synctest.Sleep(26 * time.Second)
		e.feishu.set(false, 0)
		synctest.Sleep(5 * time.Minute)
		var cards []string
		for _, s := range e.feishu.got() {
			if title, ok := strings.CutPrefix(s, "card "); ok {
				cards = append(cards, title)
			}
		}
		slices.Sort(cards)
		e.want("the cards", cards, "three", "two", "urgent") // Alice has the first, whose card was refused
	})
}

// TestCardsArriveInOrder: what waits for a slow provider goes to it in the order of the alerts; an alert
// that ends while its card is on the way is resolved on it, and one whose turn has not come is told of too.
func TestCardsArriveInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := running(t)
		e.feishu.set(false, 4*time.Second)
		e.alert("one", "warning", "firing")
		e.alert("two", "warning", "firing")
		e.alert("three", "warning", "firing")
		synctest.Sleep(2 * time.Second)
		e.alert("one", "warning", "resolved")
		e.alert("two", "warning", "resolved")
		if _, err := e.b.Ack(t.Context(), GroupID(`{}:{alertname="three"}`), alice, ""); err != nil {
			t.Fatal(err)
		}
		synctest.Sleep(time.Minute)
		e.want("Feishu", e.feishu.got(), "card one", "card two", "card three", "patch om_one1 resolved")
		e.want("the bot", e.bot.got(), `Alice acknowledged "three" via the console`)
		for _, g := range e.st.Groups() {
			if g.Channel != "app" || g.MessageID == "" || len(g.ChatRecoveries) != 0 {
				t.Errorf("%s: channel %q, message %q, %d recoveries", g.Common["alertname"], g.Channel, g.MessageID, len(g.ChatRecoveries))
			}
		}
	})
}

// TestActsWhileACardIsOnTheWay: a card that was made before somebody acted shows it soon after.
func TestActsWhileACardIsOnTheWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := running(t)
		e.feishu.set(false, 4*time.Second)
		e.alert("one", "warning", "firing")
		synctest.Sleep(2 * time.Second)
		if _, err := e.b.Ack(t.Context(), GroupID(`{}:{alertname="one"}`), alice, ""); err != nil {
			t.Fatal(err)
		}
		synctest.Sleep(time.Minute)
		e.want("Feishu", e.feishu.got(), "card one", "patch om_one1 acknowledged")
	})
}

// TestHangingPhoneHoldsNobodyUp: while Pushover does not answer, cards go out; a phone that is made to ring
// after somebody took the alert on is made to stop, and one whose turn comes then does not ring.
func TestHangingPhoneHoldsNobodyUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := running(t, criticalRings)
		e.phone.set(false, 8*time.Second)
		e.alert("one", "critical", "firing")
		e.alert("two", "critical", "firing")
		e.alert("card", "warning", "firing")
		synctest.Sleep(2 * time.Second)
		e.want("Feishu", e.feishu.got(), "card card")
		for _, name := range []string{"one", "two"} {
			if _, err := e.b.Ack(t.Context(), GroupID(`{}:{alertname="`+name+`"}`), alice, ""); err != nil {
				t.Fatal(err)
			}
		}
		e.phone.set(false, 0)
		synctest.Sleep(time.Minute)
		e.want("the phone", e.phone.got(), "ring Critical: one", "cancel Critical: one, 1")
	})
}

// TestToldAnewWhileOnTheWay: what people are told anew follows what is still on its way to them, whose card
// says then that it is out of date and whose page stops ringing.
func TestToldAnewWhileOnTheWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := running(t, criticalRings)
		e.phone.set(false, 4*time.Second)
		e.feishu.set(false, 4*time.Second)
		e.alert("page", "critical", "firing")
		e.alert("card", "warning", "firing")
		synctest.Sleep(2 * time.Second)
		for name, severity := range map[string]string{"page": "critical", "card": "warning"} {
			w := firedAlert(name, severity, "firing", e.b.now())
			more := w.Alerts[0]
			more.Fingerprint, more.Labels = "more", map[string]string{"alertname": name, "severity": severity, "instance": "b"}
			w.Alerts = append(w.Alerts, more)
			if err := e.b.HandleWebhook(t.Context(), w); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Sleep(time.Minute)
		e.want("the phone", e.phone.got(), "ring Critical: page", "ring Critical: page", "cancel Critical: page, 1")
		e.want("Feishu", e.feishu.got(), "card card", "card card", "patch om_card1 outdated")
		if g, _ := e.st.Group(GroupID(`{}:{alertname="card"}`)); g.MessageID != "om_card2" || !chatTold(&g) {
			t.Errorf("the alert's card is %q", g.MessageID)
		}

		// It ends and begins again while the card of the episode before is on its way.
		e.alert("again", "warning", "firing")
		synctest.Sleep(2 * time.Second)
		e.alert("again", "warning", "resolved")
		e.alert("again", "warning", "firing")
		synctest.Sleep(time.Minute)
		e.want("Feishu", e.feishu.got()[3:], "card again", "card again", "patch om_again1 outdated")
	})
}

// TestToldAfterACrashInBetween: an alert that was saved, and whose provider was not reached before Beacon
// stopped, is told by the next one.
func TestToldAfterACrashInBetween(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := running(t, criticalRings)
		e.phone.set(true, 0)
		e.feishu.set(true, 0)
		e.alert("ring", "critical", "firing")
		e.alert("card", "warning", "firing")
		synctest.Sleep(time.Second)
		e.stop()

		next := New(e.b.d)
		phone, chat := &slow{}, &slow{}
		next.d.Feishu, next.d.Pushover, next.d.Bot = slowFeishu{chat}, slowPush{phone}, nil
		next.deliveryRoutes = next.notificationRoutes()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); next.Run(ctx, nil) }()
		defer func() { cancel(); <-done }()
		synctest.Sleep(3 * time.Second)
		e.want("the phone", phone.got(), "ring Critical: ring")
		synctest.Sleep(2 * time.Minute)
		e.want("Feishu", chat.got(), "card card")
	})
}
