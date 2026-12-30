package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/store"
)

// ownChats is a Feishu app that talks to people in their own chats: message om_ALICE_1 is the first in Alice's.
// Whoever is in away cannot be reached (code 230013), and update and buzz fail for those named there.
type ownChats struct {
	mu                 sync.Mutex
	away, stuck, quiet map[string]bool
	count              func()
	sent               map[string]int
	keys               map[string]bool
	log                []string
}

func (f *ownChats) of(message string) string { return strings.Split(message, "_")[1] }

func shows(c feishu.Card) string {
	switch s := cardText(c); {
	case strings.Contains(s, "Open the current alert card to act."):
		return "outdated"
	case strings.Contains(s, "Resolved at"):
		return "resolved"
	case strings.Contains(s, "Acknowledged by"):
		return "acknowledged"
	case strings.Contains(s, "Buzzed in Feishu"):
		return "buzzed"
	}
	return "open"
}

func (f *ownChats) SendCard(_ context.Context, to string, c feishu.Card, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count()
	who, own := strings.CutPrefix(to, "ou_")
	if !own {
		return "", fmt.Errorf("sent to %q", to)
	}
	if len(key) > 50 || f.keys[key] {
		return "", fmt.Errorf("the key %q is too long, or was used", key)
	}
	if f.away[who] {
		f.log = append(f.log, "away "+who)
		return "", errors.New("feishu send: code 230013: Bot has NO availability to this user.")
	}
	f.keys[key] = true
	f.sent[who]++
	id := fmt.Sprintf("om_%s_%d", who, f.sent[who])
	f.log = append(f.log, "card "+id+" "+shows(c))
	return id, nil
}

func (f *ownChats) PatchCard(_ context.Context, id string, c feishu.Card) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count()
	if f.stuck[f.of(id)] {
		return errors.New("feishu patch: code 230013: Bot has NO availability to this user.")
	}
	f.log = append(f.log, "patch "+id+" "+shows(c))
	return nil
}

func (f *ownChats) UrgentApp(_ context.Context, id string, people []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count()
	if len(people) != 1 || people[0] != "ou_"+f.of(id) {
		return fmt.Errorf("%v are not in the chat of %s", people, id)
	}
	if f.quiet[f.of(id)] {
		return errors.New("feishu buzz: code 230024: Reach the upper limit of urgent message.")
	}
	f.log = append(f.log, "buzz "+id)
	return nil
}

// took gives what the app was asked since the last time, by recipient, whose calls go out together.
func (f *ownChats) took() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.log
	f.log = nil
	slices.Sort(out)
	return out
}

// withoutChat is an environment without an alert chat, whose recipients are Alice and Bob; Carol is one in
// Telegram alone.
func withoutChat(t *testing.T) (*env, *ownChats) {
	t.Helper()
	e := newEnv(t)
	f := &ownChats{away: map[string]bool{}, stuck: map[string]bool{}, quiet: map[string]bool{}, sent: map[string]int{}, keys: map[string]bool{}, count: e.b.CountFeishuCall}
	e.b.d.Feishu = f
	recipients(e.b, "ou_a:Alice", "ou_b:Bob", ":Carol")
	return e, f
}

// recipients makes these people the recipients, each OPEN_ID:NAME, and the app send to them.
func recipients(b *Bridge, people ...string) {
	cfg := *b.d.Config
	cfg.Feishu.ChatID, cfg.Feishu.OnCall, cfg.OnCallByID = "", nil, map[string]config.OnCaller{}
	for _, p := range people {
		id, name, _ := strings.Cut(p, ":")
		who := config.OnCaller{OpenID: id, Name: name, TelegramID: "1"}
		cfg.Feishu.OnCall = append(cfg.Feishu.OnCall, who)
		if id != "" {
			cfg.OnCallByID[id] = who
		}
	}
	b.d.Config = &cfg
	b.deliveryRoutes = b.notificationRoutes()
}

func (e *env) hears(t *testing.T, w ...string) {
	t.Helper()
	status, severity := w[0], w[1]
	if err := e.b.HandleWebhook(context.Background(), hook(status, severity, w[2:]...)); err != nil {
		t.Fatal(err)
	}
}

func (e *env) after(d time.Duration) {
	e.now = e.now.Add(d)
	e.b.Tick(context.Background())
}

func (e *env) press(who, message, action string) feishu.Response {
	g, _ := e.st.Group(theGroup)
	return e.b.HandleAction(context.Background(), feishu.Action{OpenID: "ou_" + who, MessageID: message, Value: map[string]any{"a": action, "g": g.ID, "e": g.Episode, "d": "1h"}, Form: map[string]any{"note": "On it."}})
}

var theGroup = GroupID(hook("firing", "critical").GroupKey)

// TestEachRecipientHasACard: without an alert chat each recipient has the card in their own chat with the app,
// which is buzzed about by itself; what one of them does shows on all, and all of them see it end.
func TestEachRecipientHasACard(t *testing.T) {
	t.Parallel()
	e, f := withoutChat(t)
	e.hears(t, "firing", "critical", "f1")
	sameNotices(t, "it fires", f.took(), "card om_a_1 open", "card om_b_1 open")
	if len(e.bot.texts) != 0 || len(e.push.sent) != 0 {
		t.Errorf("told by another way too: %v %v", e.bot.texts, e.push.sent)
	}
	g, _ := e.st.Group(theGroup)
	if g.Channel != "app" || !chatTold(&g) || len(g.Cards) != 2 || g.MessageID != "" {
		t.Fatalf("the alert: %+v", g)
	}
	p, _ := e.b.NotificationRecords(theGroup, "", "", 0)
	var rows []string
	for _, r := range p.Notifications {
		rows = append(rows, strings.Join(r.Names, ",")+" "+r.Channel+" "+r.Result)
	}
	slices.Sort(rows)
	sameNotices(t, "the record", rows, "Alice app delivered", "Bob app delivered")

	e.after(11 * time.Minute)
	sameNotices(t, "nobody took it", f.took(), "buzz om_a_1", "buzz om_b_1", "patch om_a_1 buzzed", "patch om_b_1 buzzed")
	e.after(time.Minute)
	sameNotices(t, "buzzed once", f.took())

	if r := e.press("x", "om_a_1", "ack"); r.ToastKind != "error" || r.Card != nil {
		t.Errorf("a stranger: %+v", r)
	}
	if r := e.press("b", "om_c_1", "ack"); r.ToastKind != "warning" {
		t.Errorf("a card that is nobody's: %+v", r)
	}
	r := e.press("b", "om_b_1", "note")
	if r.ToastKind != "success" || !strings.Contains(cardText(r.Card), "Acknowledged by Bob") {
		t.Fatalf("Bob acknowledges: %+v", r)
	}
	sameNotices(t, "Bob's answer is his card, and Alice's follows", f.took(), "patch om_a_1 acknowledged")
	if _, err := e.b.AddNote(context.Background(), theGroup, Actor{Name: "bot", Via: "api"}, "Restarted it."); err != nil {
		t.Fatal(err)
	}
	sameNotices(t, "a note", f.took(), "patch om_a_1 acknowledged", "patch om_b_1 acknowledged")
	e.after(20 * time.Minute)
	if got := f.took(); len(got) != 0 || len(e.push.sent) != 0 {
		t.Errorf("escalated though Bob has it: %v %v", got, e.push.sent)
	}

	e.hears(t, "resolved", "critical", "f1")
	sameNotices(t, "it ends", f.took(), "patch om_a_1 resolved", "patch om_b_1 resolved")
	if g, _ = e.st.Group(theGroup); len(g.ChatRecoveries) != 0 {
		t.Errorf("still to be shown: %d", len(g.ChatRecoveries))
	}
	e.after(time.Hour)
	sameNotices(t, "nothing after", f.took())
	if r := e.press("a", "om_a_1", "ack"); r.Toast != "This alert has already resolved" {
		t.Errorf("a press after: %+v", r)
	}
	if n := e.b.Summarize().FeishuCalls; n != 2+2+2+1+2+2 {
		t.Errorf("%d calls counted", n)
	}
}

// TestSilencingOnOnesOwnCard: a silence made on one card is on the others.
func TestSilencingOnOnesOwnCard(t *testing.T) {
	t.Parallel()
	e, f := withoutChat(t)
	e.hears(t, "firing", "warning", "f1")
	f.took()
	if r := e.press("a", "om_a_1", "silence"); r.ToastKind != "success" {
		t.Fatalf("%+v", r)
	}
	sameNotices(t, "Bob's card", f.took(), "patch om_b_1 acknowledged")
	g, _ := e.st.Group(theGroup)
	if g.Silence == nil || g.Silence.By != "Alice" {
		t.Errorf("the silence: %+v", g.Silence)
	}
}

// TestOneRecipientAway: whoever cannot be reached holds up nobody and is not forgotten: they are tried again, less
// and less often, their row says why, and Beacon names them until a card arrives.
func TestOneRecipientAway(t *testing.T) {
	t.Parallel()
	e, f := withoutChat(t)
	f.away["b"] = true
	e.hears(t, "firing", "warning", "f1")
	sameNotices(t, "it fires", f.took(), "away b", "card om_a_1 open")
	if len(e.bot.texts) != 0 {
		t.Errorf("the group bot stood in though Alice has it: %v", e.bot.texts)
	}
	row := func(name string) store.NotificationRecord {
		t.Helper()
		p, err := e.b.NotificationRecords(theGroup, "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(p.Notifications, func(r store.NotificationRecord) bool {
			return slices.Equal(r.Names, []string{name}) && r.Channel == "app"
		})
		if i < 0 {
			t.Fatalf("no row of %s: %+v", name, p.Notifications)
		}
		return p.Notifications[i]
	}
	if r := row("Bob"); r.Result != store.NoticeRetrying || !strings.Contains(r.Error, "230013") || !r.NextAt.Equal(e.now.Add(time.Minute)) {
		t.Errorf("Bob's: %+v", r)
	}
	if r := row("Alice"); r.Result != store.NoticeDelivered {
		t.Errorf("Alice's: %+v", r)
	}
	if ok, why := e.b.Ready(); !ok {
		t.Errorf("alerts reach Alice: %v", why)
	}

	tries := 0
	for range 4 * 60 { // each minute of four hours
		e.after(time.Minute)
		for _, x := range f.took() {
			if x != "away b" {
				t.Fatalf("Alice was troubled: %s", x)
			}
			tries++
		}
	}
	if tries != 8 { // after 1, 2, 4, 8, 16, 32 and then each 60 minutes
		t.Errorf("Bob was tried %d times in four hours", tries)
	}
	if who := e.b.Summarize().Unreached; !slices.Equal(who, []string{"Bob"}) {
		t.Errorf("not reached: %v", who)
	}
	if _, all := e.b.Unreached(); all {
		t.Error("Alice is reached")
	}
	if g, _ := e.st.Group(theGroup); len(g.Notifications) != 1 || g.Notifications[0].Result != "ok" {
		t.Errorf("the alert's own note of whether people were told: %+v", g.Notifications)
	}

	f.away["b"] = false
	e.after(time.Hour)
	sameNotices(t, "Bob is back", f.took(), "card om_b_1 open")
	if r := row("Bob"); r.Result != store.NoticeDelivered || r.Error != "" {
		t.Errorf("Bob's: %+v", r)
	}
	if who := e.b.Summarize().Unreached; len(who) != 0 {
		t.Errorf("still not reached: %v", who)
	}
	if r := e.press("b", "om_b_1", "ack"); r.ToastKind != "success" {
		t.Errorf("Bob acts: %+v", r)
	}
	sameNotices(t, "Alice sees it", f.took(), "patch om_a_1 acknowledged")
}

// TestNoLateCard: a recipient who had no card gets none once somebody has the alert or it is over, and the row says
// that it was given up.
func TestNoLateCard(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"acknowledged", "resolved"} {
		e, f := withoutChat(t)
		f.away["b"] = true
		e.hears(t, "firing", "warning", "f1")
		if how == "resolved" {
			e.now = e.now.Add(time.Minute)
			e.hears(t, "resolved", "warning", "f1")
		} else {
			e.press("a", "om_a_1", "ack")
		}
		f.took()
		f.away["b"] = false
		e.after(2 * time.Minute)
		sameNotices(t, how, f.took())
		p, _ := e.b.NotificationRecords(theGroup, "", "", 0)
		if i := slices.IndexFunc(p.Notifications, func(r store.NotificationRecord) bool { return r.Names[0] == "Bob" }); p.Notifications[i].Result != store.NoticeGivenUp {
			t.Errorf("%s: %+v", how, p.Notifications[i])
		}
	}
}

// TestNobodyReached: when no recipient has the card the next way takes over as it does for an alert chat, Beacon is
// not ready, and they are tried again about as often as the chat would be.
func TestNobodyReached(t *testing.T) {
	t.Parallel()
	e, f := withoutChat(t)
	e.b.d.Bot = nil
	f.away["a"], f.away["b"] = true, true
	e.hears(t, "firing", "critical", "f1")
	if len(e.push.sent) != 1 {
		t.Errorf("the phone: %v", e.push.sent)
	}
	if ok, why := e.b.Ready(); ok || !strings.Contains(strings.Join(why, ";"), "a Feishu API call failed") {
		t.Errorf("ready: %v %v", ok, why)
	}
	g, _ := e.st.Group(theGroup)
	if g.Channel != "none" {
		t.Errorf("told by %q", g.Channel)
	}
	f.took()
	calls := 0
	for range 60 {
		e.after(time.Minute)
		calls += len(f.took())
	}
	if calls < 50 || calls > 62 {
		t.Errorf("%d calls in an hour", calls)
	}
	if who, all := e.b.Unreached(); !all || len(who) != 2 {
		t.Errorf("not reached: %v %v", who, all)
	}
	f.away["a"] = false
	e.after(2 * time.Minute)
	if got := f.took(); !slices.Contains(got, "card om_a_1 open") {
		t.Errorf("Alice is back: %v", got)
	}
	e.b.Watchdog()
	if ok, why := e.b.Ready(); !ok {
		t.Errorf("Alice has it: %v", why)
	}
}

// TestBuzzOfOneFails: a recipient whose buzz fails is tried again without buzzing the others twice.
func TestBuzzOfOneFails(t *testing.T) {
	t.Parallel()
	e, f := withoutChat(t)
	e.push.fail = true
	f.quiet["a"] = true
	e.hears(t, "firing", "critical", "f1")
	f.took()
	e.after(10 * time.Minute)
	sameNotices(t, "Bob is buzzed", f.took(), "buzz om_b_1", "patch om_a_1 buzzed", "patch om_b_1 buzzed")
	f.quiet["a"] = false
	e.after(time.Minute)
	sameNotices(t, "and Alice then", f.took(), "buzz om_a_1")
	e.after(time.Minute)
	sameNotices(t, "once each", f.took())
}

// TestToldAnewInTheirOwnChats: what people are told anew is a new card for each, and the ones before say that they
// are out of date; whoever does not get the new one keeps theirs, on which they can still act.
func TestToldAnewInTheirOwnChats(t *testing.T) {
	t.Parallel()
	e, f := withoutChat(t)
	e.hears(t, "firing", "warning", "f1")
	f.took()
	e.now = e.now.Add(time.Minute)
	f.away["b"] = true
	e.hears(t, "firing", "warning", "f1", "f2")
	e.after(time.Second)
	sameNotices(t, "another alert joins", f.took(), "away b", "card om_a_2 open", "patch om_a_1 outdated")
	if r := e.press("a", "om_a_1", "ack"); r.Toast != "Open the current alert card to act." {
		t.Errorf("Alice's old card: %+v", r)
	}
	if r := e.press("b", "om_b_1", "ack"); r.ToastKind != "success" {
		t.Errorf("Bob's, the only one he has: %+v", r)
	}
	sameNotices(t, "Alice's new card shows it", f.took(), "patch om_a_2 acknowledged")
	e.now = e.now.Add(time.Minute)
	e.hears(t, "resolved", "warning", "f1", "f2")
	sameNotices(t, "it ends", f.took(), "patch om_a_2 resolved", "patch om_b_1 resolved")
}

// TestOneEndIsShownLater: an update that fails for one recipient when an alert ends is tried again for them alone.
func TestOneEndIsShownLater(t *testing.T) {
	t.Parallel()
	e, f := withoutChat(t)
	e.hears(t, "firing", "warning", "f1")
	f.took()
	f.stuck["b"] = true
	e.now = e.now.Add(time.Minute)
	e.hears(t, "resolved", "warning", "f1")
	sameNotices(t, "Alice sees it end", f.took(), "patch om_a_1 resolved")
	g, _ := e.st.Group(theGroup)
	if len(g.ChatRecoveries) != 1 || g.ChatRecoveries[0].To != "ou_b" || len(g.Notifications) != 2 || g.Notifications[1].Result != "ok" {
		t.Fatalf("what is left: %+v %+v", g.ChatRecoveries, g.Notifications)
	}
	p, _ := e.b.NotificationRecords(theGroup, "", "", 0)
	var ends []string
	for _, r := range p.Notifications {
		if r.Event == EventResolved {
			ends = append(ends, r.Names[0]+" "+r.Result)
		}
	}
	slices.Sort(ends)
	sameNotices(t, "the record", ends, "Alice delivered", "Bob retrying")

	// the next episode does not take his place: his old card still learns of the end of its own
	e.now = e.now.Add(10 * time.Second)
	e.hears(t, "firing", "warning", "f1")
	sameNotices(t, "it fires again", f.took(), "card om_a_2 open", "card om_b_2 open")
	f.stuck["b"] = false
	e.after(time.Minute)
	sameNotices(t, "Bob's of before", f.took(), "patch om_b_1 resolved")
}

// TestRecipientsChange: whoever is taken off the list learns nothing more by the card they have, which is put out of
// date with the alert's next message, and a new recipient is told of what people are told from then on.
func TestRecipientsChange(t *testing.T) {
	t.Parallel()
	e, f := withoutChat(t)
	e.hears(t, "firing", "warning", "f1")
	f.took()
	recipients(e.b, "ou_a:Alice", "ou_c:Carol")
	if r := e.press("b", "om_b_1", "ack"); r.ToastKind != "error" {
		t.Errorf("Bob acts: %+v", r)
	}
	if _, err := e.b.AddNote(context.Background(), theGroup, Actor{Name: "bot", Via: "api"}, "The password is on the desk."); err != nil {
		t.Fatal(err)
	}
	sameNotices(t, "a note", f.took(), "patch om_a_1 open")
	e.after(2 * time.Minute)
	sameNotices(t, "nothing of before", f.took())
	e.hears(t, "resolved", "warning", "f1")
	e.after(time.Second)
	sameNotices(t, "it ends", f.took(), "patch om_a_1 resolved", "patch om_b_1 outdated")
	e.hears(t, "firing", "warning", "f1")
	sameNotices(t, "the next", f.took(), "card om_a_2 open", "card om_c_1 open")
}

// TestChatComesAndGoes: an alert that is open when the alert chat is set or taken away has its cards where they
// were, until people are told anew.
func TestChatComesAndGoes(t *testing.T) {
	t.Parallel()
	e, f := withoutChat(t)
	e.hears(t, "firing", "warning", "f1")
	f.took()
	own := e.b.d.Config
	chat := *own
	chat.Feishu.ChatID = "oc_1"
	e.b.d.Config, e.b.d.Feishu = &chat, e.fs
	e.b.deliveryRoutes = e.b.notificationRoutes()
	e.now = e.now.Add(time.Minute)
	e.hears(t, "firing", "warning", "f1", "f2")
	g, _ := e.st.Group(theGroup)
	if len(e.fs.sends) != 1 || g.MessageID != "om_1" || len(g.Cards) != 0 {
		t.Fatalf("with a chat: %d sent, %q, %v", len(e.fs.sends), g.MessageID, g.Cards)
	}
	e.b.d.Config, e.b.d.Feishu = own, f
	e.b.deliveryRoutes = e.b.notificationRoutes()
	e.now = e.now.Add(time.Minute)
	e.hears(t, "firing", "warning", "f1", "f2", "f3")
	if g, _ = e.st.Group(theGroup); g.MessageID != "" || len(g.Cards) != 2 {
		t.Fatalf("without one again: %q %v", g.MessageID, g.Cards)
	}
	if got := f.took(); !slices.Contains(got, "card om_a_2 open") || !slices.Contains(got, "card om_b_2 open") {
		t.Errorf("without one again: %v", got)
	}
}

// TestRecipientsBudget: each recipient's card counts, and what the budget allows is asked as for a chat. That one of
// them has the alert shows on the others' cards for as long as anything may be sent.
func TestRecipientsBudget(t *testing.T) {
	t.Parallel()
	e, f := withoutChat(t)
	budget := func(calls int) {
		cfg := *e.b.d.Config
		cfg.Feishu.MonthlyBudget = calls
		e.b.d.Config = &cfg
	}
	another := func(name string) {
		t.Helper()
		if err := e.b.HandleWebhook(context.Background(), firedAlert(name, "warning", "firing", e.now)); err != nil {
			t.Fatal(err)
		}
	}
	budget(10)
	for i := range 4 { // two calls each
		another(fmt.Sprintf("a%d", i))
	}
	if got := f.took(); len(got) != 8 || len(e.bot.texts) != 0 {
		t.Fatalf("within the budget: %v %v", got, e.bot.texts)
	}
	another("a4") // above 70% only critical alerts
	if got := f.took(); len(got) != 0 || len(e.bot.texts) != 1 {
		t.Errorf("a warning above 70%%: %v %v", got, e.bot.texts)
	}
	e.hears(t, "firing", "critical", "f1")
	sameNotices(t, "a critical one", f.took(), "card om_a_5 open", "card om_b_5 open")
	if ok, why := e.b.Ready(); ok || !strings.Contains(strings.Join(why, ";"), "budget for this month is used up") {
		t.Errorf("used up: %v", why)
	}
	if r := e.press("a", "om_a_5", "ack"); r.ToastKind != "success" || shows(r.Card) != "acknowledged" {
		t.Errorf("a press costs nothing: %+v", r)
	}
	sameNotices(t, "used up", f.took())
	budget(11) // above 90%
	e.after(6 * time.Minute)
	sameNotices(t, "an update can wait", f.took())
	if r := e.press("b", "om_b_5", "silence"); r.ToastKind != "success" {
		t.Errorf("a press above 90%%: %+v", r)
	}
	sameNotices(t, "what one of them does cannot", f.took(), "patch om_a_5 acknowledged")
}

// TestRecipientsAfterARestart: the next Beacon, or the standby, goes on with every recipient's card: with the one
// that did not arrive, with what one of them does, and with the end.
func TestRecipientsAfterARestart(t *testing.T) {
	t.Parallel()
	e, f := withoutChat(t)
	f.away["b"] = true
	e.hears(t, "firing", "warning", "f1")
	f.took()
	restart := func() {
		deps := e.b.d
		e.b = New(deps)
	}
	restart()
	f.away["b"] = false
	e.after(time.Minute)
	sameNotices(t, "Bob's, after the restart", f.took(), "card om_b_1 open")
	restart()
	if r := e.press("a", "om_a_1", "ack"); r.ToastKind != "success" {
		t.Fatalf("%+v", r)
	}
	sameNotices(t, "Alice acts", f.took(), "patch om_b_1 acknowledged")
	f.stuck["a"], f.stuck["b"] = true, true
	e.now = e.now.Add(time.Minute)
	e.hears(t, "resolved", "warning", "f1")
	restart()
	f.stuck["a"], f.stuck["b"] = false, false
	e.after(time.Minute)
	sameNotices(t, "it ended", f.took(), "patch om_a_1 resolved", "patch om_b_1 resolved")
}

// TestOlderGroupsGoOn: an alert that was stored before there were recipients' cards loads, with its one card in the
// alert chat, and whoever takes the chat away meanwhile leaves that card as it is until people are told anew.
func TestOlderGroupsGoOn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.hears(t, "firing", "critical", "f1")
	g, _ := e.st.Group(theGroup)
	stored, _ := json.Marshal(g)
	for _, field := range []string{`"cards"`, `"to"`} { // as rc.70 wrote it
		if strings.Contains(string(stored), field+":[") {
			t.Fatalf("a group with an alert chat has %s: %s", field, stored)
		}
	}
	var old store.Group
	if err := json.Unmarshal(stored, &old); err != nil {
		t.Fatal(err)
	}
	if err := e.st.PutGroup(old); err != nil {
		t.Fatal(err)
	}
	e.b = New(e.b.d)
	if r := e.press("a", "om_1", "ack"); r.ToastKind != "success" {
		t.Fatalf("the card of before: %+v", r)
	}
	if len(e.fs.patches) != 0 {
		t.Error("the answer to the press is the card's update")
	}
	recipients(e.b, "ou_a:Alice", "ou_b:Bob")
	e.now = e.now.Add(time.Minute)
	if _, err := e.b.AddNote(context.Background(), theGroup, Actor{Name: "bot", Via: "api"}, "Restarted it."); err != nil {
		t.Fatal(err)
	}
	if len(e.fs.patches) != 1 || len(e.fs.sends) != 1 {
		t.Errorf("%d updates, %d cards", len(e.fs.patches), len(e.fs.sends))
	}
}

// TestPressInOnesOwnChat: a press that Feishu posts from a recipient's own chat goes the way one in a group does.
func TestPressInOnesOwnChat(t *testing.T) {
	t.Parallel()
	e, f := withoutChat(t)
	e.hears(t, "firing", "critical", "f1")
	f.took()
	g, _ := e.st.Group(theGroup)
	r := feishuCardCallback(t, e.b, "om_a_1", map[string]any{"a": "ack", "g": g.ID, "e": g.Episode})
	if r.ToastKind != "success" || shows(r.Card) != "acknowledged" {
		t.Fatalf("%+v", r)
	}
	sameNotices(t, "Bob's card", f.took(), "patch om_b_1 acknowledged")
}

// TestSessionsOnEveryCard: a session that ended on the alert's machine shows on every recipient's card, once.
func TestSessionsOnEveryCard(t *testing.T) {
	t.Parallel()
	e, f := withoutChat(t)
	withPages(t, e)
	w := hook("firing", "warning", "f1")
	w.GroupLabels["machine"] = "edge-1"
	if err := e.b.HandleWebhook(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	f.took()
	done := sessionCardRecord(e, "-a", GroupID(w.GroupKey))
	done.Ended = e.now
	putCardSession(t, e, done)
	e.after(patchEvery)
	sameNotices(t, "a session ended", f.took(), "patch om_a_1 open", "patch om_b_1 open")
	e.after(patchEvery)
	sameNotices(t, "shown", f.took())
}

// chatApp keeps whom cards and buzzes went to.
type chatApp struct {
	fakeFeishu
	to []string
}

func (a *chatApp) SendCard(ctx context.Context, to string, c feishu.Card, key string) (string, error) {
	a.to = append(a.to, to)
	return a.fakeFeishu.SendCard(ctx, to, c, key)
}

// TestAlertChatHasOneCard: with an alert chat there is one card however many recipients there are, which are buzzed
// about it together.
func TestAlertChatHasOneCard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	app := &chatApp{fakeFeishu: fakeFeishu{count: e.b.CountFeishuCall}}
	e.b.d.Feishu = app
	recipients(e.b, "ou_a:Alice", "ou_b:Bob")
	e.b.d.Config.Feishu.ChatID = "oc_1"
	e.b.deliveryRoutes = e.b.notificationRoutes()
	e.hears(t, "firing", "critical", "f1")
	e.after(10 * time.Minute)
	if !slices.Equal(app.to, []string{"oc_1"}) || len(app.buzzes) != 1 || !slices.Equal(app.buzzes[0], []string{"ou_a", "ou_b"}) {
		t.Fatalf("sent to %v, buzzed %v", app.to, app.buzzes)
	}
	updates := len(app.patches)
	if r := e.press("b", "om_1", "ack"); r.ToastKind != "success" || len(app.patches) != updates {
		t.Errorf("a press updates the card with its answer: %+v, %d updates more", r, len(app.patches)-updates)
	}
	g, _ := e.st.Group(theGroup)
	if g.MessageID != "om_1" || len(g.Cards) != 0 {
		t.Errorf("the alert: %q %v", g.MessageID, g.Cards)
	}
	if who, _ := e.b.Unreached(); len(who) != 0 {
		t.Errorf("not reached: %v", who)
	}
	p, _ := e.b.NotificationRecords(theGroup, "", "", 0)
	if len(p.Notifications) != 2 || p.Notifications[1].Names != nil || !slices.Equal(p.Notifications[0].Names, []string{"Alice", "Bob"}) {
		t.Errorf("the record: %+v", p.Notifications)
	}
}

// slowChats is an app whose answers to one recipient hang.
type slowChats struct {
	*slow
	hangs string
}

func (f slowChats) SendCard(ctx context.Context, to string, c feishu.Card, _ string) (string, error) {
	if to == f.hangs {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return "om_" + to, f.call(ctx, "card "+to+" "+cardTitle(c))
}

func (f slowChats) PatchCard(ctx context.Context, id string, c feishu.Card) error {
	return f.call(ctx, "patch "+id+" "+shows(c))
}

func (f slowChats) UrgentApp(ctx context.Context, id string, _ []string) error {
	return f.call(ctx, "buzz "+id)
}

// TestOneRecipientHangs: while Feishu does not answer for one recipient, the others have the card at once, and what
// happens meanwhile shows on it.
func TestOneRecipientHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := running(t, func(e *hanging) {
			recipients(e.b, "ou_a:Alice", "ou_b:Bob")
			e.b.d.Feishu = slowChats{e.feishu, "ou_b"}
		})
		e.alert("one", "critical", "firing")
		synctest.Sleep(time.Second)
		e.want("Alice", e.feishu.got(), "card ou_a one")
		synctest.Sleep(5 * time.Minute)
		e.want("the phone, which Alice's card is enough for", e.phone.got())
		if g, _ := e.st.Group(GroupID(`{}:{alertname="one"}`)); !chatTold(&g) || ownCard(&g, "ou_b").Failed < 2 {
			t.Errorf("the alert: %+v", g.Cards)
		}
		if _, err := e.b.Ack(t.Context(), GroupID(`{}:{alertname="one"}`), Actor{Name: "alice", Via: "console", Key: "user:alice"}, ""); err != nil {
			t.Fatal(err)
		}
		synctest.Sleep(time.Minute)
		e.want("Alice's card shows it", e.feishu.got(), "card ou_a one", "patch om_ou_a acknowledged")
	})
}
