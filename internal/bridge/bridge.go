// Package bridge closes the loop between the alerts and the people who handle them.
//
// The router hands each alert group to the bridge. A new group becomes a Feishu card in the alert
// chat, or without one in each recipient's own chat with the app (or a plain message from the group's
// custom bot, for low severities or when the app's API quota runs low). Buttons on the card
// acknowledge the alert or silence it; the card changes in place, and turns green when the alert resolves. A critical alert nobody acknowledges is
// escalated: a buzz in the Feishu app, then a Pushover emergency alert that repeats on the phone until
// someone acknowledges it there (which also counts as an acknowledgement here).
//
// The same operations are offered to the REST API and the MCP server, so an agent can see and act on
// alerts; their writes are audited and echoed to the chat.
package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/metrics"
	"github.com/openlinkos/beacon/internal/notify"
	"github.com/openlinkos/beacon/internal/probenow"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
	"github.com/openlinkos/beacon/internal/vm"
	"github.com/openlinkos/beacon/internal/web/link"
)

// Silencer is what the bridge needs from the router: creating, ending and listing silences. One recorded
// (RecordSilence) is kept and listed, and mutes nothing. untilResolved is the id of the alert group whose end
// ends the silence (endWithAlert), if any.
type Silencer interface {
	CreateSilence(ctx context.Context, labels map[string]string, start, end time.Time, createdBy, kind, comment, untilResolved string) (string, error)
	RecordSilence(ctx context.Context, labels map[string]string, start, end time.Time, createdBy, comment, untilResolved string) (string, error)
	ExpireSilence(ctx context.Context, id string) error
	Silences(ctx context.Context) ([]alertmanager.Silence, error)
}

// Pusher is Pushover's emergency priority.
type Pusher interface {
	Send(ctx context.Context, m notify.Emergency) (string, error)
	Receipt(ctx context.Context, receipt string) (notify.Receipt, error)
	Cancel(ctx context.Context, receipt string) error
}

// Barker is a ringing iOS push.
type Barker interface {
	Send(ctx context.Context, title, body, link string) error
}

// Poster posts plain text to the alert chat.
type Poster interface {
	Send(ctx context.Context, text string) error
}

// Querier evaluates instant queries (for the per-location matrix on cards).
type Querier interface {
	Query(ctx context.Context, query string) ([]vm.Sample, error)
}

// Deps are the bridge's collaborators. Notification providers and VM may be nil.
type Deps struct {
	Config         *config.Config
	Store          *store.Store
	AM             Silencer
	Feishu         feishu.API
	Pushover       Pusher
	Bark           Barker
	Bot            Poster
	VM             Querier
	Catalog        func() *catalog.Catalog
	MonitorMachine func(scope targets.OutageScope, started time.Time) (store.MonitorMachine, bool)
	Metrics        *metrics.Metrics
	Log            *slog.Logger
	Now            func() time.Time
	// WSReady reports whether Feishu's long connection is up; nil when callbacks come over HTTP.
	WSReady func() bool
	// ProbeNow is the board of requests to probe on demand (probenow.go); nil without a gateway.
	ProbeNow *probenow.Board
	// Pages builds the signed links to the pages people open from the chat (pages.go); nil: no links.
	Pages *link.Pages
	// ShellCommands reads the commands run at an interactive shell's prompt with their exit statuses, from
	// the session's transcript, or as they were recorded so far when it is still open; nil without the SSH
	// channel.
	ShellCommands func(sessionID string) []ShellCommand
	// UpsideDown reports whether the monitor of this id is upside down, a passing check making it down,
	// for the evidence's probe results and the alert's page; nil without monitors.
	UpsideDown func(monitor string) bool
	// MonitorDescription is what the description of the monitor of this id says, for its alerts; nil without
	// monitors.
	MonitorDescription func(monitor string) string
	// SSHConfig is the ssh configuration (ssh_config blocks and the known_hosts line) for the principal with
	// this key (store.Principal.Key) and optional machine; nil without the SSH channel.
	SSHConfig func(key, machine string) string
	// Recheck closes what is open on the SSH channel for whoever may no longer reach it, after a
	// credential, an agent or an account changed (sshgate.Gate.Recheck); nil without the channel.
	Recheck func() int
	// Raise gives the router an alert that a person or an agent raised, and answers the key of its group
	// (raise.go); nil without a router.
	Raise func(sender string, a router.Postable) (string, error)
	// EndOwn ends the alert with these labels that Beacon raised about accounts or records (package watch), and
	// reports whether there is one; nil without a watch.
	EndOwn func(labels map[string]string) (bool, error)
	// Jobs runs saved jobs on machines, for the healing rules and from an alert by hand; nil without the SSH
	// channel.
	Jobs JobRunner
}

// RuntimeDeps holds the mutable collaborators swapped atomically by UpdateConfig.
type RuntimeDeps struct {
	Config   *config.Config
	Lang     i18n.Lang
	Feishu   feishu.API
	Pushover Pusher
	Bark     Barker
	Bot      Poster
	VM       Querier
	WSReady  func() bool
}

// Bridge is the alert bridge.
type Bridge struct {
	d       Deps
	lang    i18n.Lang
	started time.Time
	live    atomic.Pointer[RuntimeDeps]
	// onTransition, when set, is told of every new firing episode and recovery, when the group is saved
	// (transitions.go); untold, under mu, is what it is not told of yet, by group.
	onTransition atomic.Pointer[channelQueue]
	untold       map[string][]Transition
	// channelRoutes, when set, names the notification channels a service's alerts go to (transitions.go).
	channelRoutes atomic.Pointer[func(service string) []string]
	// notReady, when set, says why the notification channels may not reach people, or "".
	notReady atomic.Pointer[func() string]
	// vaultMayRead, when set, says who may read the details of the vault's audit entries (session_audit.go).
	vaultMayRead atomic.Pointer[mayRead]
	itemNames    atomic.Pointer[itemNames] // the names of the vault's items (session_audit.go)
	// personal, when set, says whether an agent opens somebody's own vault (SetPersonal).
	personal    atomic.Pointer[func(store.Agent) (bool, error)]
	jobsMayRead atomic.Pointer[mayRead] // the same of the entries about jobs

	mu             sync.Mutex // serialises every change to the groups
	watchdogAt     atomic.Int64
	feishuFail     atomic.Int64      // unix nanoseconds of the last failed Feishu call, 0 after a success
	hooks          hooks             // calls that wake agents, in flight (agents.go)
	healing        map[string]bool   // the runs of saved jobs this process follows, by delivery, protected by mu (healing.go)
	deliveryRoutes map[string]string // keyed identities of the configured notification destinations

	pushoverCancelCursor int // next group to check for cancellation, protected by mu
	chatRecoveryCursor   int // next group to check for a pending Feishu recovery, protected by mu

	activity callbacks // the activity callbacks of agents (activity.go)

	raising sync.Mutex // one alert is raised or ended at a time (raise.go)

	lanes lanes // what goes to the recipients' providers (lanes.go)

	mailer atomic.Pointer[mail.Service] // the system mailer (email.go); nil: none
}

const (
	escalationEvery = 2 * time.Second
	upkeepEvery     = 15 * time.Second
	patchEvery      = 5 * time.Minute
	receiptEvery    = 30 * time.Second
	keepResolved    = 7 * 24 * time.Hour
	watchdogMax     = 3 * time.Minute
	maxSilence      = 24 * time.Hour
)

// UntilResolved is how long to silence an alert for so that the silence ends when the alert resolves
// (endWithAlert). It is the latest such a silence lasts, should the alert fire on, and more than a timed one may.
const UntilResolved = 30 * 24 * time.Hour

// resolvedWord is what a caller writes for UntilResolved in place of a duration.
const resolvedWord = "resolved"

// SilenceTime reads how long a caller asks to silence an alert for: a duration such as 4h, at most 24 hours, or
// "resolved", until the alert resolves (UntilResolved).
func SilenceTime(s string) (time.Duration, error) {
	if s == resolvedWord {
		return UntilResolved, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%w: duration is like 30m or 4h, or resolved", ErrBadInput)
	}
	if d <= 0 || d > maxSilence {
		return 0, errSilenceTime
	}
	return d, nil
}

var errSilenceTime = fmt.Errorf("%w: a silence lasts between 1 second and 24 hours", ErrBadInput)

// silenceable reports whether an alert may be silenced for d.
func silenceable(d time.Duration) bool { return d > 0 && d <= maxSilence || d == UntilResolved }

// New creates a bridge.
func New(d Deps) *Bridge {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Catalog == nil {
		d.Catalog = func() *catalog.Catalog { return &catalog.Catalog{} }
	}
	lang := i18n.ZH
	if d.Config.Language == "en" {
		lang = i18n.EN
	}
	b := &Bridge{
		d:       d,
		lang:    lang,
		started: d.Now(),
		untold:  make(map[string][]Transition),
	}
	b.lanes.active, b.lanes.running, b.lanes.run = map[string]*delivery{}, map[string]bool{}, b.deliver
	b.deliveryRoutes = b.notificationRoutes()
	if d.Metrics != nil {
		d.Metrics.Register("beacon_bridge_ready", "1 when the bridge can deliver alerts", "gauge", func() []metrics.Sample {
			ok, _ := b.Ready()
			return []metrics.Sample{{Value: map[bool]float64{true: 1, false: 0}[ok]}}
		})
		d.Metrics.Register("beacon_feishu_api_calls", "Feishu app API calls this month", "gauge", func() []metrics.Sample {
			return []metrics.Sample{{Value: float64(b.d.Store.Counter(b.quotaKey()))}}
		})
		d.Metrics.Register("beacon_alert_groups_firing", "Alert groups firing, by severity", "gauge", func() []metrics.Sample {
			n := map[string]int{}
			for _, g := range b.d.Store.Groups() {
				if g.Firing() {
					n[g.Severity]++
				}
			}
			var out []metrics.Sample
			for _, s := range config.Severities {
				out = append(out, metrics.Sample{Labels: metrics.Labels("severity", s), Value: float64(n[s])})
			}
			return out
		})
	}
	return b
}

// GroupID is the short, stable id of a group key.
func GroupID(groupKey string) string {
	sum := sha256.Sum256([]byte(groupKey))
	return hex.EncodeToString(sum[:])[:12]
}

func (b *Bridge) now() time.Time { return b.d.Now() }

func (b *Bridge) rt() RuntimeDeps {
	if p := b.live.Load(); p != nil {
		return *p
	}
	return RuntimeDeps{
		Config:   b.d.Config,
		Lang:     b.lang,
		Feishu:   b.d.Feishu,
		Pushover: b.d.Pushover,
		Bark:     b.d.Bark,
		Bot:      b.d.Bot,
		VM:       b.d.VM,
		WSReady:  b.d.WSReady,
	}
}

// UpdateConfig atomically swaps runtime settings and notification senders without dropping active groups.
func (b *Bridge) UpdateConfig(rt RuntimeDeps) {
	if b == nil {
		return
	}
	if rt.Lang == "" {
		rt.Lang = i18n.ZH
		if rt.Config != nil && rt.Config.Language == "en" {
			rt.Lang = i18n.EN
		}
	}
	b.mu.Lock()
	b.d.Config = rt.Config
	b.lang = rt.Lang
	b.d.Feishu = rt.Feishu
	b.d.Pushover = rt.Pushover
	b.d.Bark = rt.Bark
	b.d.Bot = rt.Bot
	b.d.VM = rt.VM
	b.d.WSReady = rt.WSReady
	b.deliveryRoutes = b.notificationRoutes()
	snap := rt
	b.live.Store(&snap)
	b.mu.Unlock()
}

func (b *Bridge) count(channel, result string) {
	if b.d.Metrics != nil {
		b.d.Metrics.Inc("beacon_notifications_total", "Notifications sent, by channel and result", metrics.Labels("channel", channel, "result", result))
	}
}

// CountNotification counts a try of a notification channel, by the name it is counted under.
func (b *Bridge) CountNotification(channel string, err error) {
	b.count(channel, map[bool]string{true: "ok", false: "error"}[err == nil])
}

// CountFeishuCall records one Feishu API call against this month's budget.
func (b *Bridge) CountFeishuCall() { b.d.Store.Add(b.quotaKey(), 1) }

func (b *Bridge) quotaKey() string {
	loc := b.rt().Config.Location
	if loc == nil {
		loc = time.UTC
	}
	return "feishu-calls-" + b.now().In(loc).Format("2006-01")
}

// quota is the share of the month's Feishu API budget already used.
func (b *Bridge) quota() float64 {
	budget := b.rt().Config.Feishu.MonthlyBudget
	if budget <= 0 {
		budget = 10000
	}
	return float64(b.d.Store.Counter(b.quotaKey())) / float64(budget)
}

// appAllowed says whether a card for severity may use the app: above 70% of the budget only critical
// alerts do, and at 100% none.
func (b *Bridge) appAllowed(severity string) bool {
	if b.rt().Feishu == nil {
		return false
	}
	q := b.quota()
	switch {
	case q >= 1:
		return false
	case q >= 0.7:
		return severity == "critical"
	}
	return true
}

// patchAllowed says whether a card may be updated by an API call (a click updates the clicker's for free). What cannot
// wait, the alert's end and to the other recipients that one of them has it, may use the last of the budget.
func (b *Bridge) patchAllowed(g *store.Group, urgent bool) bool {
	if b.rt().Feishu == nil || g.Channel != "app" || len(cardsOf(g)) == 0 {
		return false
	}
	q := b.quota()
	if urgent {
		return q < 1
	}
	return q < 0.9 && len(b.patchable(g)) > 0
}

func (b *Bridge) feishuResult(err error) {
	if err != nil {
		b.feishuFail.Store(b.now().UnixNano())
		return
	}
	b.feishuFail.Store(0)
}

// ---- Webhook

// Watchdog records that the rules pipeline delivered its Watchdog alert.
func (b *Bridge) Watchdog() { b.watchdogAt.Store(b.now().UnixNano()) }

// HandleWebhook takes one alert group (from the router, in Alertmanager's webhook form).
func (b *Bridge) HandleWebhook(ctx context.Context, w alertmanager.Webhook) error {
	if w.GroupLabels["alertname"] == "Watchdog" || w.CommonLabels["alertname"] == "Watchdog" {
		b.watchdogAt.Store(b.now().UnixNano())
		return nil
	}
	if w.CommonLabels["severity"] == "none" {
		return nil
	}
	id := GroupID(w.GroupKey)
	exerciseRun := b.exerciseOrigin(ctx, id, w)
	b.mu.Lock()
	defer b.release(ctx)
	g, exists := b.d.Store.Group(id)
	wasFiring := exists && g.Firing()
	var previous *store.IncidentOutcome
	if w.Status == "firing" && exists && !wasFiring {
		now := b.now()
		previous = b.archiveOutcome(g, now, now.Add(-time.Nanosecond))
	}
	if wasFiring && w.Status == "firing" && g.Origin == store.ExerciseOrigin && !sameExerciseAlert(g, w) {
		g.Origin, g.ExerciseRun = "", ""
	}
	if wasFiring && w.Status == "firing" && len(g.MonitorMachines) > 0 && !sameMonitorMembers(g, w) {
		g.MonitorMachines = nil
	}
	var before *firingAlerts
	if wasFiring {
		before = firingOf(&g)
	}
	quiet := wasFiring && w.Status == "firing" && g.Quiet // it fired under a silence: people hear of it now
	if quiet {
		before = nil
	}
	was, fired := g.Severity, firingNow(&g)
	starts := b.describe(&g, w)
	var start []healCall // the healing rules' jobs, started once the group is saved
	var not []store.AgentCall
	switch w.Status {
	case "firing":
		g.Status = "firing"
		if !wasFiring {
			b.open(&g, exerciseRun, starts, w.TruncatedAlerts)
		}
		var n news
		if wasFiring {
			n = newsOf(&g, was, fired)
		}
		if quiet {
			g.Quiet = false
			b.keepNews(&g, n)
		}
		switch {
		case !wasFiring, quiet && b.unheld(&g, n):
			b.notifyNew(&g)
			not = b.wake(&g, "firing")
			b.transition(&g, "firing")
		case quiet: // a person has it already
			not = b.wake(&g, "firing")
		case !b.tellNews(&g, n):
			b.refresh(&g)
		}
		var idle []store.AgentCall
		start, idle = b.heal(&g, before)
		not = append(not, idle...)
	case "resolved":
		if !wasFiring {
			return nil
		}
		b.endSilencesOf(ctx, &g)
		g.Status = "resolved"
		g.ResolvedAt = b.now()
		b.queuePushoverCancellation(&g)
		queuedRecovery := b.queueChatRecovery(ctx, &g, cardsOf(&g))
		b.wake(&g, "resolved")
		b.transition(&g, "resolved")
		if err := b.keep(g, b.outcome(g, b.now(), time.Time{})); err != nil {
			return err
		}
		b.submitNewPushoverCancellation(&g)
		if queuedRecovery {
			b.sendChatRecovery(&g, g.ChatRecoveries[len(g.ChatRecoveries)-1], b.now())
		} else if g.Channel == "app" && chatRoute(&g) == "" && b.patchAllowed(&g, true) {
			// An older card has a concrete message ID but no verified route for durable retry.
			b.drawCard(&g)
		}
		return nil
	}
	err := b.keep(g, previous)
	if err == nil {
		b.startHealing(ctx, &g, start, not)
	}
	return err
}

// notifyNew has people told of g by the first of its routes: queued here, and sent once g is saved (lanes.go).
func (b *Bridge) notifyNew(g *store.Group) {
	g.NotifiedAt = b.now()
	pol := b.d.Config.Policy(g.Severity)
	g.Channel = "none"
	if pol.InitialPushover && b.d.Pushover != nil {
		b.push(g)
		return
	}
	if pol.Channel != "app" && pol.Channel != "webhook" {
		b.d.Log.Info("alert recorded without an initial human notification", "group", g.ID, "summary", b.recorded(g))
		return
	}
	if !b.tryChat(g, pol) {
		b.undelivered(g)
	}
}

func (b *Bridge) undelivered(g *store.Group) {
	if g.Channel == "none" && g.Pushed.IsZero() {
		b.d.Log.Error("alert could not be delivered by its initial routes", "group", g.ID, "summary", b.recorded(g))
	}
}

// tryChat has the chat, or each recipient in their own, told by the first of the Feishu routes that is due, the app and then the group bot;
// when it refuses the message, the next one takes its turn (chatRefused). The same group and delivery
// identity are retained on retry, and NotifiedAt continues to govern scheduled phone escalation. It reports
// whether anything is to be tried.
func (b *Bridge) tryChat(g *store.Group, pol config.Policy) bool {
	if b.appDue(g, pol, b.now()) {
		b.dispatch(g, delivery{lane: laneApp, what: "app", make: b.makeCard})
		return true
	}
	return b.tryBot(g) || b.phoneFallback(g)
}

// appDue reports whether the Feishu app is to try and tell the chat, or a recipient, of g.
func (b *Bridge) appDue(g *store.Group, pol config.Policy, now time.Time) bool {
	return pol.Channel == "app" && b.appAllowed(g.Severity) && notificationDue(g, "app", now) && len(b.cardsDue(g, now)) > 0
}

func (b *Bridge) tryBot(g *store.Group) bool {
	if b.d.Bot == nil || !notificationDue(g, "webhook", b.now()) {
		return false
	}
	b.dispatch(g, delivery{lane: laneBot, what: "webhook", make: b.makePlain})
	return true
}

func (b *Bridge) phoneFallback(g *store.Group) bool {
	if g.Severity != "critical" || b.d.Pushover == nil || pushoverAccepted(g) || !notificationDue(g, "pushover", b.now()) {
		return false
	}
	b.push(g)
	return true
}

// catchUp has a message that was just sent, cards when they are cards, show what became of g meanwhile.
func (b *Bridge) catchUp(d *delivery, g *store.Group, cards []store.Card, firing bool) {
	switch {
	case firing && !g.Firing():
		if b.queueChatRecovery(context.Background(), g, cards) {
			b.sendChatRecovery(g, g.ChatRecoveries[len(g.ChatRecoveries)-1], b.now())
		}
	case d.again:
		b.showCard(g)
	}
}

func (b *Bridge) makePlain(_ context.Context, d *delivery, g *store.Group) (func(context.Context) error, func(*store.Group, error) bool) {
	bot := b.d.Bot
	if bot == nil || !d.tells(g) {
		return nil, nil
	}
	text, route := b.plainFiring(g), b.deliveryRoutes["webhook"]
	return func(ctx context.Context) error { return bot.Send(ctx, text) }, func(g *store.Group, err error) bool {
		b.recordDelivery(d, g, route, err)
		if err != nil {
			b.count("feishu-bot", "error")
			b.d.Log.Error("feishu group bot failed", "group", g.ID, "err", err)
			if d.tells(g) && g.Firing() && !b.phoneFallback(g) {
				b.undelivered(g)
			}
			return true
		}
		b.count("feishu-bot", "ok")
		at := b.now()
		if !d.tells(g) {
			if d.episode != g.Episode || g.Channel != "none" {
				return true
			}
			at = d.notified
		}
		for _, c := range cardsOf(g) {
			b.outdateCard(g, c)
		}
		g.MessageID, g.CardHash, g.Cards = "", "", nil
		g.Channel, g.ChannelAt, g.ChatRouteID = "webhook", at, route
		b.catchUp(d, g, nil, true)
		return true
	}
}

func (b *Bridge) chatRetryDue(g *store.Group, pol config.Policy, now time.Time) bool {
	if pol.InitialPushover || g.NotifiedAt.IsZero() ||
		now.Sub(g.NotifiedAt) < notificationRetry || (pol.Channel != "app" && pol.Channel != "webhook") {
		return false
	}
	if chatTold(g) { // a recipient whose own card did not arrive is tried again
		return g.Channel == "app" && len(g.Cards) > 0 && b.appDue(g, pol, now)
	}
	return b.appDue(g, pol, now) || (b.d.Bot != nil && notificationDue(g, "webhook", now))
}

// refresh updates the cards when the alerts in the group changed, each at most every five minutes.
func (b *Bridge) refresh(g *store.Group) {
	h, now := cardHash(g), b.now()
	if slices.ContainsFunc(cardsOf(g), func(c store.Card) bool { return c.Hash != h && now.Sub(c.At) >= patchEvery }) && b.patchAllowed(g, false) {
		b.drawCard(g)
	}
}

// drawCard has the alert's cards changed to what the alert is by then.
func (b *Bridge) drawCard(g *store.Group) {
	b.dispatch(g, delivery{lane: laneApp, what: "card", later: true, within: upkeepWithin, make: b.makePatch})
}

// push has the phone ring for g, unless it was tried just now or is about to.
func (b *Bridge) push(g *store.Group) {
	if notificationDue(g, "pushover", b.now()) && b.onItsWay(g, "pushover") == nil {
		b.dispatch(g, delivery{lane: lanePhone, what: "pushover", make: b.makePage})
	}
}

// rings reports whether the recipients are still to be called for g: it fires, and nobody has it.
func rings(g *store.Group) bool {
	return g.Firing() && !g.Ack.StopsEscalation() && (g.Silence == nil || !store.PausesPeople(g.Silence.Kind))
}

func (b *Bridge) makePage(_ context.Context, d *delivery, g *store.Group) (func(context.Context) error, func(*store.Group, error) bool) {
	phone := b.d.Pushover
	if phone == nil || !d.tells(g) || !rings(g) {
		return nil, nil
	}
	target, label := b.phoneLink(g)
	page := notify.Emergency{Title: b.t("%s: %s", b.severityName(g.Severity), b.title(g)), Message: b.plainBody(g), URL: target, URLTitle: label}
	route, lasts, receipt := b.deliveryRoutes["pushover"], pushoverLifetime(b.d.Config.Pushover.Expire.D()), ""
	call := func(ctx context.Context) (err error) {
		receipt, err = phone.Send(ctx, page)
		return err
	}
	return call, func(g *store.Group, err error) bool {
		at := b.recordDelivery(d, g, route, err)
		if err != nil {
			b.count("pushover", "error")
			b.d.Log.Error("pushover failed", "group", g.ID, "err", err)
			return true
		}
		b.count("pushover", "ok")
		if !d.tells(g) { // it rings for what people were told anew, or for an episode that is over
			b.cancelPage(g, d.episode, receipt, route, at.Add(lasts))
			b.submitNewPushoverCancellation(g)
			return true
		}
		g.Pushed, g.Receipt, g.ReceiptAt = at, receipt, b.now()
		g.ReceiptRouteID, g.ReceiptExpiresAt = route, at.Add(lasts)
		g.PushoverCancelID, g.PushoverCancelStatus = "", ""
		if !rings(g) { // somebody took it on, or it ended, while the page was on its way
			b.queuePushoverCancellation(g)
			b.submitNewPushoverCancellation(g)
		}
		return true
	}
}

func (b *Bridge) makeBark(_ context.Context, d *delivery, g *store.Group) (func(context.Context) error, func(*store.Group, error) bool) {
	bark := b.d.Bark
	if bark == nil || !d.tells(g) || !rings(g) {
		return nil, nil
	}
	target, _ := b.phoneLink(g)
	title, body, route := b.t("%s: %s", b.severityName(g.Severity), b.title(g)), b.plainBody(g), b.deliveryRoutes["bark"]
	return func(ctx context.Context) error { return bark.Send(ctx, title, body, target) }, func(g *store.Group, err error) bool {
		b.recordDelivery(d, g, route, err)
		if err != nil {
			b.count("bark", "error")
			b.d.Log.Warn("bark failed", "group", g.ID, "err", err)
			return true
		}
		b.count("bark", "ok")
		if d.tells(g) {
			g.Barked = b.now()
		}
		return true
	}
}

// askReceipt asks Pushover whether somebody acknowledged the page of g on their phone.
func (b *Bridge) askReceipt(g *store.Group) {
	receipt := g.Receipt
	b.dispatch(g, delivery{lane: laneReceipt, what: "receipt", within: upkeepWithin, make: func(_ context.Context, _ *delivery, g *store.Group) (func(context.Context) error, func(*store.Group, error) bool) {
		phone := b.d.Pushover
		if phone == nil || g.Receipt != receipt || !rings(g) {
			return nil, nil
		}
		var r notify.Receipt
		call := func(ctx context.Context) (err error) {
			r, err = phone.Receipt(ctx, receipt)
			return err
		}
		return call, func(g *store.Group, err error) bool {
			switch {
			case err != nil:
				b.d.Log.Warn("pushover receipt failed", "group", g.ID, "err", err)
				return false
			case g.Receipt != receipt || !rings(g):
				return false
			case r.Acknowledged:
				b.ackedOnPhone(g, r)
				return true
			case r.Expired:
				g.Receipt = ""
				return true
			}
			return false
		}
	}})
}

func (b *Bridge) ackedOnPhone(g *store.Group, r notify.Receipt) {
	g.Receipt = "" // Acknowledging on the phone already stops retries.
	by := "Pushover"
	if r.Device != "" {
		by += " (" + r.Device + ")"
	}
	if g.Ack != nil {
		rememberAck(g, *g.Ack)
	}
	g.Ack = &store.Ack{By: by, Via: "pushover", At: r.At, Kind: "person", Severity: g.Severity}
	if g.Ack.At.IsZero() {
		g.Ack.At = b.now()
	}
	recordParticipation(g, Actor{Name: by, Via: "pushover"}, "ack", g.Ack.At)
	_ = b.d.Store.Audit(store.AuditEntry{Actor: by, Via: "pushover", Action: "ack", Target: g.ID, Detail: b.recorded(g)})
	b.showCard(g)
}

// ---- Clicks

// HandleAction answers a choice from the list on a card, or a press on a card of before.
func (b *Bridge) HandleAction(ctx context.Context, a feishu.Action) feishu.Response {
	person, ok := b.d.Config.OnCallByID[a.OpenID]
	if !ok {
		return feishu.Response{Toast: b.t("Only recipients can act on alerts"), ToastKind: "error"}
	}
	act, _ := a.Value["a"].(string)
	id, _ := a.Value["g"].(string)
	ctx = b.withLocations(ctx, id)
	b.mu.Lock()
	defer b.release(ctx)
	g, ok := b.d.Store.Group(id)
	if !ok {
		return feishu.Response{Toast: b.t("Alert not found"), ToastKind: "warning"}
	}
	if !currentCardAction(&g, a) {
		return feishu.Response{Toast: b.t("Open the current alert card to act."), ToastKind: "warning"}
	}
	if !g.Firing() {
		return feishu.Response{Toast: b.t("This alert has already resolved"), ToastKind: "info", Card: b.card(ctx, &g)}
	}
	who := Actor{Name: person.Name, Via: "feishu"}
	note := ""
	if act == "note" {
		note, _ = a.Form["note"].(string)
		note = strings.TrimSpace(note)
	}
	chosen := fmt.Sprint(a.Value["d"])
	if act == "handle" { // the card's list (handleList); cards of before have a button or a list for each action
		if act = "silence"; chosen == "ack" {
			act = "ack"
		}
	}
	d, _ := SilenceTime(chosen) // a silence's; refused by act when it is not one
	toast, takenFrom, err := b.act(ctx, &g, who, act, note, d, "from the Feishu card")
	switch {
	case errors.Is(err, errUnknownAction):
		return feishu.Response{Toast: b.t("Unknown action"), ToastKind: "error"}
	case err != nil:
		b.d.Log.Error("silence failed", "group", g.ID, "err", err)
		return feishu.Response{Toast: b.t("Could not silence: %s", err.Error()), ToastKind: "error"}
	}
	card := b.card(ctx, &g)
	if c := ownCard(&g, a.OpenID); c != nil && c.MessageID != "" {
		b.drawn(&g, c.To, c.MessageID, cardHash(&g))
		if b.patchAllowed(&g, true) {
			b.drawCard(&g) // the other recipients'
		}
	} else {
		g.CardAt, g.CardHash = b.now(), cardHash(&g)
	}
	b.drawAgain(&g)
	if err := b.d.Store.PutGroup(g); err != nil {
		b.d.Log.Error("save group", "err", err)
	} else {
		b.submitNewPushoverCancellation(&g)
	}
	b.auditAct(&g, who, act, takenFrom)
	return feishu.Response{Toast: toast, ToastKind: "success", Card: card}
}

// errUnknownAction is a press that names no action a chat offers.
var errUnknownAction = errors.New("unknown action")

// act does to a firing group what a button pressed in a chat asks, as who: acknowledge (ack, or note
// with the note given) or silence for d (silenceable) with comment. It answers in a few words for whoever pressed,
// and names whoever an acknowledgement took the alert over from.
func (b *Bridge) act(ctx context.Context, g *store.Group, who Actor, act, note string, d time.Duration, comment string) (answer, takenFrom string, err error) {
	switch act {
	case "ack", "note":
		takenFrom = b.ack(g, who, note, false)
		recordParticipation(g, who, "ack", b.now())
		return b.t("Acknowledged"), takenFrom, nil
	case "silence":
		if !silenceable(d) {
			return "", "", errUnknownAction
		}
		if err := b.silence(ctx, g, d, who, comment); err != nil {
			return "", "", err
		}
		recordParticipation(g, who, "silence", b.now())
		if d == UntilResolved {
			return b.t("Silenced until resolved"), "", nil
		}
		return b.t("Silenced for %s", b.dur(d)), "", nil
	}
	return "", "", errUnknownAction
}

// auditAct records what a button pressed in a chat did: act, or the takeover an acknowledgement was.
func (b *Bridge) auditAct(g *store.Group, who Actor, act, takenFrom string) {
	audit := store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: act, Target: g.ID, Detail: b.recorded(g)}
	if takenFrom != "" {
		audit.Action, audit.Detail = "takeover", "from "+takenFrom+": "+b.recorded(g)
	}
	_ = b.d.Store.Audit(audit)
}

// ack records who's acknowledgement on the group. A person's and an agent's pause notifications to people and
// cancel a pending Pushover emergency, a token's does not (store.PausesPeople). A person's replaces whoever
// holds the alert; an agent's does when it asks to (takeOver), and is recorded beside the holder's otherwise,
// as a token's always is. One that replaces someone else's names the holder it replaced (From), which ack
// returns.
func (b *Bridge) ack(g *store.Group, who Actor, note string, takeOver bool) (from string) {
	a := store.Ack{By: who.Name, Via: who.Via, Note: note, At: b.now(), Kind: actorKind(who), Severity: g.Severity, Run: who.Run, Reason: who.Reason}
	if g.Ack.StopsEscalation() && a.Kind != "person" && !takeOver && !has(g, who) {
		rememberAck(g, a)
		return ""
	}
	if g.Ack != nil {
		if a.StopsEscalation() && !has(g, who) {
			a.From = g.Ack.By
		}
		rememberAck(g, *g.Ack)
	}
	g.Ack = &a
	if a.StopsEscalation() {
		b.queuePushoverCancellation(g)
	}
	return a.From
}

// has reports whether the group's acknowledgement is who's.
func has(g *store.Group, who Actor) bool {
	return g.Ack != nil && g.Ack.By == who.Name && g.Ack.Kind == actorKind(who)
}

func rememberAck(g *store.Group, a store.Ack) {
	a.Note = clean(a.Note, maxLong, true)
	g.PriorAcks = append(g.PriorAcks, a)
	if n := len(g.PriorAcks); n > 20 {
		g.PriorAcks = g.PriorAcks[n-20:]
	}
}

func ackVersion(g *store.Group) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%q %s", g.Episode, g.StartsAt.UTC().Format(time.RFC3339Nano))
	if a := g.Ack; a != nil {
		_, _ = fmt.Fprintf(h, " %q %q %q %q %s", a.By, a.Via, a.Note, a.Kind, a.At.UTC().Format(time.RFC3339Nano))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// silence silences a firing group for d, or until it resolves (UntilResolved). A silence made for the group
// before is replaced, so that whoever silences an alert again sets until when it stays silenced, sooner or
// later (endReplacedSilence).
func (b *Bridge) silence(ctx context.Context, g *store.Group, d time.Duration, who Actor, comment string) error {
	labels := g.Labels
	if len(labels) == 0 {
		labels = map[string]string{"alertname": g.Common["alertname"]}
	}
	now, until := b.now(), ""
	if d == UntilResolved {
		until = g.ID
	}
	id, err := b.createSilence(ctx, labels, now, now.Add(d), who, comment, until, pausesPeople(who))
	if err != nil {
		return err
	}
	previous := g.Silence
	b.markSilence(g, store.Silence{ID: id, By: who.Name, Until: now.Add(d), UntilResolved: until != ""}, who)
	b.endReplacedSilence(ctx, g, previous, labels, who)
	return nil
}

// endReplacedSilence ends the silence a group's new one took the place of, rather than leaving it to
// mute the alert beside the new one until it ends. Only a silence made for this group alone (its
// matchers are the group's labels, as silence makes them) is ended: one made by labels may cover other
// alerts too. A token's silence never takes the place of one that holds (markSilence).
func (b *Bridge) endReplacedSilence(ctx context.Context, g *store.Group, previous *store.Silence, labels map[string]string, who Actor) {
	if previous == nil || g.Silence == nil || g.Silence.ID == previous.ID || !b.now().Before(previous.Until) {
		return
	}
	ss, err := b.d.AM.Silences(ctx)
	if err != nil || !slices.ContainsFunc(ss, func(s alertmanager.Silence) bool { return s.ID == previous.ID && matchesExactly(s, labels) }) {
		return
	}
	if err := b.d.AM.ExpireSilence(ctx, previous.ID); err != nil {
		b.d.Log.Warn("cannot end the silence a new one replaced", "group", g.ID, "silence", previous.ID, "err", err)
		return
	}
	_ = b.d.Store.Audit(store.AuditEntry{Run: who.Run, Reason: who.Reason, Actor: who.Name, Via: who.Via, Action: "expire_silence", Target: previous.ID, Detail: "replaced by " + g.Silence.ID})
}

// endWithAlert ends the silences that were to last until the alert group id resolves, so that people hear of it
// when it fires again: those made for this group alone, a token's record too, and no other that covers it.
func (b *Bridge) endWithAlert(ctx context.Context, id string) error {
	for _, s := range b.d.Store.SilenceRecords() {
		if s.UntilResolved != id || !b.now().Before(s.EndsAt) {
			continue
		}
		if err := b.d.AM.ExpireSilence(ctx, s.ID); err != nil {
			return fmt.Errorf("end silence %s with its alert: %w", s.ID, err)
		}
	}
	return nil
}

// endSilencesOf is endWithAlert for a group that resolves. Its end is told all the same when that fails, as while
// the disk is full: a silence left over ends when the alert fires again (HandleSilenced).
func (b *Bridge) endSilencesOf(ctx context.Context, g *store.Group) {
	if err := b.endWithAlert(ctx, g.ID); err != nil {
		b.d.Log.Error("a silence did not end with its alert; it ends when the alert fires again", "group", g.ID, "err", err)
	}
	if s := g.Silence; s != nil && s.UntilResolved && b.now().Before(s.Until) {
		s.Until = b.now()
	}
}

// matchesExactly reports whether a silence's matchers are labels, each an equality, and nothing more.
func matchesExactly(s alertmanager.Silence, labels map[string]string) bool {
	if len(s.Matchers) != len(labels) {
		return false
	}
	for _, m := range s.Matchers {
		if v, ok := labels[m.Name]; !ok || !m.IsEqual || m.IsRegex || v != m.Value {
			return false
		}
	}
	return true
}

// createSilence makes a silence in the router, which mutes what it matches or is only recorded. untilResolved is
// the id of the alert group it ends with, if any.
func (b *Bridge) createSilence(ctx context.Context, labels map[string]string, start, end time.Time, who Actor, comment, untilResolved string, mutes bool) (string, error) {
	if !mutes {
		return b.d.AM.RecordSilence(ctx, labels, start, end, who.Name, comment, untilResolved)
	}
	return b.d.AM.CreateSilence(ctx, labels, start, end, who.Name, actorKind(who), comment, untilResolved)
}

// markSilence marks a group silenced. The silence pauses escalation and cancels a pending Pushover
// emergency; a token's does neither, as its acknowledgement does not, and is recorded beside one that
// holds without taking its place.
func (b *Bridge) markSilence(g *store.Group, silence store.Silence, who Actor) {
	silence.Kind = actorKind(who)
	if !store.PausesPeople(silence.Kind) && g.Silence.Pauses(b.now()) {
		return
	}
	switch {
	case g.Ack == nil:
		b.ack(g, who, "", false)
		g.Ack.Silence = silence.ID // it ends with the silence (endSilence)
	case g.Silence != nil && g.Ack.Silence == g.Silence.ID:
		g.Ack.Silence = silence.ID
	}
	g.Silence = &silence
	if !store.PausesPeople(silence.Kind) {
		return
	}
	b.queuePushoverCancellation(g)
	if !g.Ack.StopsEscalation() {
		g.Pushed, g.Receipt, g.ReceiptAt = time.Time{}, "", time.Time{}
		g.ReceiptRouteID, g.ReceiptExpiresAt = "", time.Time{}
	}
}

// ---- Escalation and upkeep

// Tick runs timed escalation and upkeep, including receipt polling and retaining incident history.
func (b *Bridge) Tick(ctx context.Context) {
	b.tick(ctx, true)
}

func (b *Bridge) tick(ctx context.Context, upkeep bool) {
	b.mu.Lock()
	defer b.release(ctx)
	if ctx.Err() != nil {
		return
	}
	ttl := b.d.Config.AckTTL.D()
	groups := b.d.Store.Groups()
	retryChat := -1
	var silences []store.SilenceRecord
	for i, g := range groups {
		if ctx.Err() != nil {
			return
		}
		now := b.now()
		if !g.Firing() {
			if upkeep && now.Sub(g.ResolvedAt) > keepResolved {
				if err := b.d.Store.DropResolvedGroup(g, b.archiveOutcome(g, now, now)); err != nil {
					b.d.Log.Error("archive resolved alert group", "group", g.ID, "err", err)
				}
			}
			continue
		}
		changed := false
		if g.Silence != nil {
			if silences == nil {
				silences = b.d.Store.SilenceRecords()
			}
			if silenceOver(&g, silences, now) {
				changed = b.endSilence(&g)
			}
		}
		pol := b.d.Config.Policy(g.Severity)
		silenced := g.Silence != nil && store.PausesPeople(g.Silence.Kind) // one that ended is off by now, unless maintenance puts it off
		if g.Ack != nil && now.Sub(g.Ack.At) > ttl && !silenced && !b.InMaintenance(b.service(&g), now) {
			resume := g.Ack.StopsEscalation()
			rememberAck(&g, *g.Ack)
			g.Ack, g.Silence = nil, nil
			if resume {
				b.d.Log.Info("acknowledgement lapsed; people are told again", "group", g.ID)
				b.ackEnded(&g)
				b.tellAgain(&g)
			} else {
				b.showCard(&g)
			}
			changed = true
		}
		canEscalate := !g.Ack.StopsEscalation() && !silenced
		if canEscalate && !g.NotifiedAt.IsZero() {
			since := now.Sub(g.NotifiedAt)
			if !g.EscalatesFrom.IsZero() {
				since = now.Sub(g.EscalatesFrom)
			}
			if pol.Buzz > 0 && b.d.Feishu != nil && len(b.toBuzz(&g, now)) > 0 && since >= pol.Buzz.D() && b.quota() < 1 &&
				notificationDue(&g, "feishu-buzz", now) && b.onItsWay(&g, "feishu-buzz") == nil {
				b.dispatch(&g, delivery{lane: laneApp, what: "feishu-buzz", make: b.makeBuzz})
			}
			lastPush := latestNotification(&g, "pushover")
			tried := !lastPush.At.Before(g.NotifiedAt)
			retryInitial := g.Severity == "critical" && (pol.Channel != "none" || pol.InitialPushover) && lastPush.Result == "failed" && tried ||
				pol.InitialPushover && !tried && !chatTold(&g) // Beacon stopped before the page was sent
			if b.d.Pushover != nil && !pushoverAccepted(&g) &&
				(retryInitial || b.chatWaits(&g, now) || (pol.Pushover > 0 && since >= pol.Pushover.D())) {
				b.push(&g)
			}
			if pol.Bark > 0 && g.Barked.IsZero() && b.d.Bark != nil && since >= pol.Bark.D() &&
				notificationDue(&g, "bark", now) && b.onItsWay(&g, "bark") == nil {
				b.dispatch(&g, delivery{lane: laneBark, what: "bark", make: b.makeBark})
			}
		}
		if upkeep && canEscalate && g.Receipt != "" && b.d.Pushover != nil && now.Sub(g.ReceiptAt) >= receiptEvery &&
			b.pushoverReceiptRouteMatches(&g) {
			g.ReceiptAt, changed = now, true
			b.askReceipt(&g)
		}
		if changed {
			if err := b.keep(g, nil); err != nil {
				b.d.Log.Error("save group", "err", err)
			}
			groups[i] = g
		}
		if !silenced && !g.Ack.StopsEscalation() && b.chatRetryDue(&g, pol, now) &&
			(retryChat < 0 || g.Severity == "critical" && groups[retryChat].Severity != "critical") {
			retryChat = i
		}
	}
	// Try one group after checking every scheduled phone route so chat retries cannot take their turn, and
	// only when no alert waits for the chat to be told of it.
	if retryChat >= 0 && ctx.Err() == nil &&
		b.lanes.find(func(d *delivery) bool { return d.what == "app" || d.what == "webhook" }) == nil {
		g := &groups[retryChat]
		b.tryChat(g, b.d.Config.Policy(g.Severity))
	}
	if upkeep {
		b.retryPushoverCancellation(ctx, groups, b.now())
		b.retryChatRecovery(ctx, groups, b.now())
	}
}

// chatWaits reports whether a critical alert has waited too long for the chat to take its message.
func (b *Bridge) chatWaits(g *store.Group, now time.Time) bool {
	if g.Severity != "critical" || chatTold(g) { // what is on its way then is one recipient's, whom it did not reach
		return false
	}
	for _, what := range []string{"app", "webhook"} {
		if d := b.onItsWay(g, what); d != nil && now.Sub(d.since) >= phoneAfter {
			return true
		}
	}
	return false
}

func (b *Bridge) onCallIDs() []string {
	ids := make([]string, 0, len(b.d.Config.Feishu.OnCall))
	for _, p := range b.d.Config.Feishu.OnCall {
		if p.OpenID != "" { // a recipient only in Telegram or Slack
			ids = append(ids, p.OpenID)
		}
	}
	return ids
}

// FeishuListening reports whether the Feishu app hears its cards' buttons over the long connection, and whether that
// is up; none for an app that is called over HTTP, and without an app.
func (b *Bridge) FeishuListening() (used, up bool) {
	rt := b.rt()
	if rt.Feishu == nil || rt.WSReady == nil {
		return false, false
	}
	return true, rt.WSReady()
}

// Ready checks the rule engine's Watchdog, where one is in use, and the configured notification providers.
// The console translates the reasons by their text (frontend/src/areas/overview/page.tsx): change both.
func (b *Bridge) Ready() (bool, []string) {
	var why []string
	now := b.now()
	rt := b.rt()
	wd := b.watchdogAt.Load()
	switch {
	case rt.Config != nil && !rt.Config.RuleEngine.InUse():
	case wd == 0 && now.Sub(b.started) > watchdogMax:
		why = append(why, "no Watchdog from the rule engine since start")
	case wd != 0 && now.Sub(time.Unix(0, wd)) > watchdogMax:
		why = append(why, "the Watchdog from the rule engine stopped")
	}
	if rt.Feishu != nil {
		if rt.WSReady != nil && !rt.WSReady() {
			why = append(why, "the Feishu long connection is down")
		}
		if f := b.feishuFail.Load(); f != 0 && now.Sub(time.Unix(0, f)) < 10*time.Minute {
			why = append(why, "a Feishu API call failed in the last 10 minutes")
		}
		if b.quota() >= 1 {
			why = append(why, "the Feishu API budget for this month is used up")
		}
	}
	if fn := b.notReady.Load(); fn != nil {
		if s := (*fn)(); s != "" {
			why = append(why, s)
		}
	}
	if b.d.Store.Unsaved() != nil {
		why = append(why, "the database takes no writes, its disk may be full")
	}
	return len(why) == 0, why
}

// Run ticks until ctx is done and pings the healthchecks.io check every minute when ready.
func (b *Bridge) Run(ctx context.Context, ping func(ctx context.Context, ok bool) error) {
	var background sync.WaitGroup
	defer background.Wait()
	b.lanes.begin(ctx)
	defer b.lanes.stop()
	b.resumeWakes(ctx)
	b.initOutcomes()
	if ping != nil {
		background.Go(func() { b.runHealthchecks(ctx, ping) })
	}
	tick := time.NewTicker(upkeepEvery)
	defer tick.Stop()
	escTicker := time.NewTicker(escalationEvery)
	defer escTicker.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-escTicker.C:
			if b.hasTimedEscalation() {
				b.tick(ctx, false)
			}
		case <-tick.C:
			b.Tick(ctx)
		case <-prune.C:
			b.pruneOutcomes()
		}
	}
}

func (b *Bridge) hasTimedEscalation() bool {
	rt := b.rt()
	if rt.Pushover != nil {
		return true // even an initial push can need a retry
	}
	for _, p := range rt.Config.Escalation {
		if (rt.Feishu != nil && p.Buzz > 0) || (rt.Bark != nil && p.Bark > 0) {
			return true
		}
	}
	return false
}

func (b *Bridge) runHealthchecks(ctx context.Context, ping func(context.Context, bool) error) {
	beat := time.NewTicker(time.Minute)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-beat.C:
			if ctx.Err() != nil {
				return
			}
			ok, why := b.Ready()
			if !ok {
				b.d.Log.Warn("bridge not ready", "why", strings.Join(why, "; "))
			}
			if err := ping(ctx, ok); err != nil && ctx.Err() == nil {
				b.d.Log.Warn("healthchecks ping failed", "err", err)
			}
		}
	}
}

// ---- Operations for the API and MCP

// ErrNotFound and ErrNotFiring are returned for unknown or finished alert groups.
var (
	ErrNotFound       = errors.New("no such alert group")
	ErrNotFiring      = errors.New("the alert group is not firing")
	ErrBadInput       = errors.New("bad input")
	ErrAckChanged     = errors.New("the alert acknowledgement changed")
	ErrTakeOverDenied = errors.New("only a person or an agent can take over an alert, not a token of its own")
	ErrEpisodeChanged = errors.New("the alert incident changed")
)

// Actor is who performs an operation: Name as the audit log and the chat name it (a person, "person /
// agent" for an agent, or a token's name), Via how (api, mcp, console, cli), and Key the principal
// (store.Principal.Key), for checks made later; none for the command line.
type Actor struct {
	Name string
	Via  string
	Key  string
	Cred string // the credential it came with (store.Principal.Cred), for the SSH channel's later checks
	// Recent says that a person signed in, or entered their password again, within the window of the
	// security settings (api.Auth.Recent): what gives an agent a way in asks for it (ErrRecentSignIn).
	Recent bool
	// Run and Reason are the agent run the caller said it acts for and why (store.ValidRun,
	// store.CleanReason); what it writes keeps them.
	Run    string
	Reason string
	// Address is the IP the request came from, for the sessions it opens; empty where none is known.
	Address string
	// Lang is the language of who is answered (store.Principal.Lang); empty: Beacon's own.
	Lang i18n.Lang
	// As is the principal as it came with the request, for what the vault checks itself; nil for others.
	As *store.Principal
}

// ActorOf is the actor a principal is when it comes through via.
func ActorOf(p store.Principal, via string) Actor {
	return Actor{Name: p.Name(), Via: via, Key: p.Key(), Cred: p.Cred(), Lang: p.Lang, As: &p}
}

// GroupView is an alert group as the API shows it.
type GroupView struct {
	ID          string            `json:"id"`
	Status      string            `json:"status"`
	Severity    string            `json:"severity"`
	Title       string            `json:"title"`                 // in the reader's language, for Beacon's own alerts (own_alerts.go)
	Description string            `json:"description,omitempty"` // the same: what to do, or what its rule says
	Annotations map[string]string `json:"annotations,omitempty"` // the summary and the description as the rule wrote them, where those differ
	RaisedBy    string            `json:"raised_by,omitempty"`   // the person, agent or token that raised or sent it; none on what Beacon judged
	About       []About           `json:"about,omitempty"`       // the people and agents it is about; the addresses and accounts whose sign-ins fail, for whoever may read the sign-in log
	Service     string            `json:"service,omitempty"`
	Labels      map[string]string `json:"labels"`
	Alerts      int               `json:"alerts"`
	StartsAt    time.Time         `json:"starts_at"`
	ResolvedAt  *time.Time        `json:"resolved_at,omitempty"`
	Channel     string            `json:"channel"`
	Ack         *store.Ack        `json:"ack,omitempty"`
	AckVersion  string            `json:"ack_version"`       // the acknowledgement as read, for AckOptions.Expected
	Episode     string            `json:"episode,omitempty"` // the current incident within the group
	Silence     *store.Silence    `json:"silence,omitempty"`
	Buzzed      *time.Time        `json:"buzzed_at,omitempty"`
	Pushed      *time.Time        `json:"pushover_at,omitempty"`
	Machines    []string          `json:"machines,omitempty"` // in a list: the machines it is about that the reader reaches
	Runbook     string            `json:"runbook,omitempty"`
	Dashboard   string            `json:"dashboard,omitempty"`
	Notes       []store.Note      `json:"notes,omitempty"`
	Agents      []store.AgentCall `json:"agents,omitempty"` // what the healing rules did, and jobs run by hand, and how that went
	Page        string            `json:"page,omitempty"`   // the signed link to the alert's page, for people

	PushoverCancellation string `json:"pushover_cancellation,omitempty"`
	Quiet                bool   `json:"-"` // people were not told of it: it began to fire under a silence
}

func tp(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// view is the group as whoever reads l sees it (empty: Beacon's own language).
func (b *Bridge) view(l i18n.Lang, g *store.Group) GroupView {
	cfg := b.rt().Config
	firing := 0
	for _, a := range g.Alerts {
		if a.Status == "firing" {
			firing++
		}
	}
	title, description := b.titleIn(l, g), b.descriptionIn(l, g)
	return GroupView{
		ID: g.ID, Status: g.Status, Severity: g.Severity, Title: title, Description: description, Annotations: rulesWords(g, title, description),
		RaisedBy: raisedBy(g), Service: b.service(g), Labels: g.Labels, Alerts: firing, StartsAt: g.StartsAt, ResolvedAt: tp(g.ResolvedAt),
		Channel: g.Channel, Ack: g.Ack, AckVersion: ackVersion(g), Episode: g.Episode, Silence: g.Silence, Buzzed: tp(g.Buzzed), Pushed: acceptedPushoverAt(g),
		Runbook: b.link(cfg.Links.Runbook, g), Dashboard: b.link(cfg.Links.GrafanaService, g),
		Notes: g.Notes, Agents: g.Agents, Page: b.incidentPage(g), PushoverCancellation: g.PushoverCancelStatus,
		Quiet: g.Quiet,
	}
}

// Groups lists alert groups; with firingOnly, only those firing.
func (b *Bridge) Groups(firingOnly bool) []GroupView {
	var out []GroupView
	for _, g := range b.d.Store.Groups() {
		if firingOnly && !g.Firing() {
			continue
		}
		out = append(out, b.view("", &g))
	}
	return out
}

// Group returns one alert group, in Beacon's own language.
func (b *Bridge) Group(id string) (GroupView, error) { return b.groupIn("", id) }

func (b *Bridge) groupIn(l i18n.Lang, id string) (GroupView, error) {
	g, ok := b.d.Store.Group(id)
	if !ok {
		return GroupView{}, ErrNotFound
	}
	return b.view(l, &g), nil
}

// Summary is the bridge's state at a glance.
type Summary struct {
	Ready        bool           `json:"ready"`
	NotReady     []string       `json:"not_ready,omitempty"`
	Firing       map[string]int `json:"firing"`
	Acknowledged int            `json:"acknowledged"`
	FeishuCalls  int64          `json:"feishu_api_calls_this_month"`
	FeishuBudget int            `json:"feishu_api_budget"`
	Delivery     DeliverySetup  `json:"delivery"`
	// Unreached names the recipients whose last cards the Feishu app could not deliver to their own chats.
	Unreached []string `json:"recipients_unreached,omitempty"`
}

// DeliverySetup describes configuration, independently of Watchdog and of any delivery attempt.
type DeliverySetup struct {
	CriticalToPeople bool            `json:"critical_to_people"`
	FeishuApp        bool            `json:"feishu_app"`
	GroupBot         bool            `json:"group_bot"`
	Pushover         bool            `json:"pushover"`
	Bark             bool            `json:"bark"`
	CriticalChat     string          `json:"critical_chat"`
	CriticalPhone    []string        `json:"critical_phone_escalation,omitempty"`
	CriticalRoutes   []DeliveryRoute `json:"critical_routes,omitempty"`
}

// DeliveryRoute is when a provider is called for a critical alert.
type DeliveryRoute struct {
	Channel string          `json:"channel"`
	Initial string          `json:"initial,omitempty"` // primary or fallback
	After   config.Duration `json:"after,omitempty"`   // escalation for an unacknowledged alert
}

// Delivery reports the configured routes for a new critical alert.
func (b *Bridge) Delivery() DeliverySetup {
	rt := b.rt()
	d := DeliverySetup{FeishuApp: rt.Feishu != nil, GroupBot: rt.Bot != nil, Pushover: rt.Pushover != nil,
		Bark: rt.Bark != nil, CriticalChat: "none"}
	pol := rt.Config.Policy("critical")
	chatSelected := pol.Channel == "app" || pol.Channel == "webhook"
	switch {
	case pol.Channel == "app" && d.FeishuApp:
		d.CriticalChat = "app"
		d.CriticalRoutes = append(d.CriticalRoutes, DeliveryRoute{Channel: "app", Initial: "primary"})
		if d.GroupBot {
			d.CriticalRoutes = append(d.CriticalRoutes, DeliveryRoute{Channel: "webhook", Initial: "fallback"})
		}
		if pol.Buzz > 0 {
			d.CriticalRoutes = append(d.CriticalRoutes, DeliveryRoute{Channel: "feishu-buzz", After: pol.Buzz})
		}
	case chatSelected && d.GroupBot:
		d.CriticalChat = "webhook"
		d.CriticalRoutes = append(d.CriticalRoutes, DeliveryRoute{Channel: "webhook", Initial: "primary"})
	}
	if pol.Pushover > 0 && d.Pushover {
		d.CriticalPhone = append(d.CriticalPhone, "Pushover")
	}
	if d.Pushover {
		p := DeliveryRoute{Channel: "pushover", After: pol.Pushover}
		switch {
		case pol.InitialPushover || (chatSelected && d.CriticalChat == "none"):
			p.Initial = "primary"
		case chatSelected:
			p.Initial = "fallback"
		}
		if p.Initial != "" || p.After > 0 {
			d.CriticalRoutes = append(d.CriticalRoutes, p)
		}
	}
	if pol.Bark > 0 && d.Bark {
		d.CriticalPhone = append(d.CriticalPhone, "Bark")
		d.CriticalRoutes = append(d.CriticalRoutes, DeliveryRoute{Channel: "bark", After: pol.Bark})
	}
	if d.CriticalChat == "none" {
		// Without a chat route, the default notification channels are the way to people.
		if names := b.channelsFor(""); len(names) > 0 {
			d.CriticalChat = "channels"
			for _, n := range names {
				d.CriticalRoutes = append(d.CriticalRoutes, DeliveryRoute{Channel: "channel:" + n, Initial: "primary"})
			}
		}
	}
	d.CriticalToPeople = len(d.CriticalRoutes) > 0
	return d
}

// Summarize returns the summary.
func (b *Bridge) Summarize() Summary {
	ok, why := b.Ready()
	rt := b.rt()
	s := Summary{Ready: ok, NotReady: why, Firing: map[string]int{}, FeishuCalls: b.d.Store.Counter(b.quotaKey()),
		FeishuBudget: rt.Config.Feishu.MonthlyBudget, Delivery: b.Delivery()}
	unreached, _ := b.Unreached()
	s.Unreached = names(unreached)
	for _, sev := range config.Severities {
		s.Firing[sev] = 0
	}
	for _, g := range b.d.Store.Groups() {
		if g.Firing() {
			s.Firing[g.Severity]++
			if g.Ack.StopsEscalation() {
				s.Acknowledged++
			}
		}
	}
	return s
}

// echo tells the alert chat what someone did, in a plain message that mentions nobody whatever it
// quotes: titles, notes, comments and names are text from outside Beacon or from people (chatSafe).
func (b *Bridge) echo(ctx context.Context, text string) {
	if kept, ok := ctx.Value(echoesKey{}).(*[]string); ok { // one message for several alerts (alerts_bulk.go)
		*kept = append(*kept, text)
		return
	}
	if b.rt().Bot == nil {
		return
	}
	if text = chatSafe(b.d.Store.CalledIn(text)); !b.queueEcho(text) {
		b.sendEcho(ctx, text)
	}
}

func (b *Bridge) viaName(via string) string {
	switch via {
	case "feishu":
		return b.t("Feishu")
	case "telegram":
		return "Telegram"
	case "slack":
		return "Slack"
	case "pushover":
		return "Pushover"
	case "mcp":
		return "MCP"
	case "cli":
		return b.t("the command line")
	case "console":
		return b.t("the console")
	case store.ViaInput:
		return b.t("an input request")
	}
	return "API"
}

// AckOptions are what an acknowledgement may also ask. TakeOver says the caller means to take the alert
// over from whoever holds it now, as a person or an agent may, and a token of its own not
// (ErrTakeOverDenied); a person's acknowledgement always does, and an agent's that does not ask is recorded
// beside the holder's. Expected is the ack_version the caller read; when the acknowledgement has changed since
// (someone else acknowledged, or the alert fired anew), it is refused with ErrAckChanged, so that nobody
// takes over from someone they did not see.
type AckOptions struct {
	TakeOver bool
	Expected string
}

// Ack acknowledges a firing group for an API or MCP caller.
func (b *Bridge) Ack(ctx context.Context, id string, who Actor, note string) (GroupView, error) {
	return b.acknowledge(ctx, id, who, note, AckOptions{})
}

// AckWith acknowledges a firing group with options: taking it over, and only as it was read.
func (b *Bridge) AckWith(ctx context.Context, id string, who Actor, note string, o AckOptions) (GroupView, error) {
	return b.acknowledge(ctx, id, who, note, o)
}

func (b *Bridge) acknowledge(ctx context.Context, id string, who Actor, note string, o AckOptions) (GroupView, error) {
	b.mu.Lock()
	defer b.release(ctx)
	g, ok := b.d.Store.Group(id)
	if !ok {
		return GroupView{}, ErrNotFound
	}
	if o.TakeOver && actorKind(who) == "unattributed" {
		return b.view(who.Lang, &g), ErrTakeOverDenied
	}
	if !g.Firing() {
		return b.view(who.Lang, &g), ErrNotFiring
	}
	if o.Expected != "" && o.Expected != ackVersion(&g) {
		return b.view(who.Lang, &g), ErrAckChanged
	}
	note = strings.TrimSpace(note)
	from := b.ack(&g, who, note, o.TakeOver)
	recordParticipation(&g, who, "ack", b.now())
	b.showCard(&g)
	if err := b.d.Store.PutGroup(g); err != nil {
		return GroupView{}, err
	}
	audit := store.AuditEntry{Run: who.Run, Reason: who.Reason, Actor: who.Name, Via: who.Via, Action: "ack", Target: g.ID, Detail: note}
	text := b.t("%s acknowledged \"%s\" via %s", who.Name, b.title(&g), b.viaName(who.Via))
	switch {
	case from != "":
		audit.Action, audit.Detail = "takeover", strings.TrimSuffix("from "+from+": "+note, ": ")
		text = b.t("%s took over \"%s\" from %s via %s", who.Name, b.title(&g), from, b.viaName(who.Via))
	case !has(&g, who): // recorded beside the holder's
		text = b.t("%s also acknowledged \"%s\" via %s; %s has it", who.Name, b.title(&g), b.viaName(who.Via), g.Ack.By)
	case !pausesPeople(who):
		text = b.t("%s acknowledged \"%s\" via %s (people still notified)", who.Name, b.title(&g), b.viaName(who.Via))
	}
	_ = b.d.Store.Audit(audit)
	b.submitNewPushoverCancellation(&g)
	b.echo(ctx, text+noteSuffix(b, note))
	return b.view(who.Lang, &g), nil
}

func noteSuffix(b *Bridge, note string) string {
	if note == "" {
		return ""
	}
	return "\n" + b.t("Note: %s", note)
}

// Silence silences a firing group for d (at most 24 hours), or until it resolves (UntilResolved), with a comment.
func (b *Bridge) Silence(ctx context.Context, id string, d time.Duration, who Actor, comment string) (GroupView, error) {
	return b.silenceAlert(ctx, id, d, who, comment, nil)
}

func (b *Bridge) silenceAlert(ctx context.Context, id string, d time.Duration, who Actor, comment string, episode *string) (GroupView, error) {
	comment = strings.TrimSpace(comment)
	if !silenceable(d) {
		return GroupView{}, errSilenceTime
	}
	if comment == "" {
		return GroupView{}, fmt.Errorf("%w: say why in the comment", ErrBadInput)
	}
	b.mu.Lock()
	defer b.release(ctx)
	g, ok := b.d.Store.Group(id)
	if !ok {
		return GroupView{}, ErrNotFound
	}
	if episode != nil && g.Episode != *episode {
		return GroupView{}, ErrEpisodeChanged
	}
	if !g.Firing() {
		return b.view(who.Lang, &g), ErrNotFiring
	}
	if err := b.silence(ctx, &g, d, who, comment); err != nil {
		return GroupView{}, err
	}
	recordParticipation(&g, who, "silence", b.now())
	b.showCard(&g)
	if err := b.d.Store.PutGroup(g); err != nil {
		return GroupView{}, err
	}
	detail, said := d.String()+": "+comment, b.t("%s silenced \"%s\" for %s via %s: %s", who.Name, b.title(&g), b.dur(d), b.viaName(who.Via), comment)
	if d == UntilResolved {
		detail, said = "until resolved: "+comment, b.t("%s silenced \"%s\" until resolved via %s: %s", who.Name, b.title(&g), b.viaName(who.Via), comment)
	}
	_ = b.d.Store.Audit(store.AuditEntry{Run: who.Run, Reason: who.Reason, Actor: who.Name, Via: who.Via, Action: "silence", Target: g.ID, Detail: detail})
	b.submitNewPushoverCancellation(&g)
	b.echo(ctx, said)
	return b.view(who.Lang, &g), nil
}

// labelNameRe is a label's name, and maxMatchers how many labels a silence matches at most.
var labelNameRe = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]*$")

const maxMatchers = 20

// SilenceLabels silences every alert whose labels equal all of labels for d (at most 24 hours) with a
// comment, as POST /api/v1/silences and `beacon silence create -matchers` do; the router stops delivering
// what matches. A firing group every alert of which matches is marked silenced (and acknowledged, as Silence
// does), so that its card shows it.
func (b *Bridge) SilenceLabels(ctx context.Context, labels map[string]string, d time.Duration, who Actor, comment string) (alertmanager.Silence, error) {
	comment = strings.TrimSpace(comment)
	if d <= 0 || d > maxSilence {
		return alertmanager.Silence{}, errSilenceTime
	}
	if comment == "" {
		return alertmanager.Silence{}, fmt.Errorf("%w: say why in the comment", ErrBadInput)
	}
	if len(labels) == 0 {
		return alertmanager.Silence{}, fmt.Errorf("%w: a silence needs at least one matcher, such as alertname=ServiceDown", ErrBadInput)
	}
	if len(labels) > maxMatchers {
		return alertmanager.Silence{}, fmt.Errorf("%w: a silence has at most %d matchers", ErrBadInput, maxMatchers)
	}
	for k, v := range labels {
		if !labelNameRe.MatchString(k) || v == "" || cleanLine(v) != v {
			return alertmanager.Silence{}, fmt.Errorf("%w: a matcher is label=value, such as service=example.com", ErrBadInput)
		}
	}
	b.mu.Lock()
	defer b.release(ctx)
	now := b.now()
	id, err := b.createSilence(ctx, labels, now, now.Add(d), who, comment, "", pausesPeople(who))
	if err != nil {
		return alertmanager.Silence{}, err
	}
	for _, g := range b.d.Store.Groups() {
		if !g.Firing() || !everyAlertHas(&g, labels) {
			continue
		}
		b.markSilence(&g, store.Silence{ID: id, By: who.Name, Until: now.Add(d)}, who)
		recordParticipation(&g, who, "silence", now)
		b.showCard(&g)
		_ = b.d.Store.PutGroup(g)
	}
	s := alertmanager.Silence{ID: id, StartsAt: now, EndsAt: now.Add(d), CreatedBy: who.Name, Comment: comment}
	keys := slices.Sorted(maps.Keys(labels))
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		s.Matchers = append(s.Matchers, alertmanager.Matcher{Name: k, Value: labels[k], IsEqual: true})
		parts = append(parts, k+"="+labels[k])
	}
	s.Status.State = "active"
	matchers := strings.Join(parts, ",")
	_ = b.d.Store.Audit(store.AuditEntry{Run: who.Run, Reason: who.Reason, Actor: who.Name, Via: who.Via, Action: "silence", Target: matchers, Detail: d.String() + ": " + comment})
	b.echo(ctx, b.t("%s silenced \"%s\" for %s via %s: %s", who.Name, matchers, b.dur(d), b.viaName(who.Via), comment))
	return s, nil
}

// everyAlertHas reports whether each firing alert of the group carries all of labels; a group without
// alerts of its own is judged by its common labels.
func everyAlertHas(g *store.Group, labels map[string]string) bool {
	has := func(l map[string]string) bool {
		for k, v := range labels {
			if l[k] != v {
				return false
			}
		}
		return true
	}
	seen := false
	for _, a := range g.Alerts {
		if a.Status != "firing" {
			continue
		}
		seen = true
		if !has(a.Labels) {
			return false
		}
	}
	if !seen {
		return has(g.Common)
	}
	return true
}

// ExpireSilence ends a silence, and tells people again of what it held back (endSilence).
func (b *Bridge) ExpireSilence(ctx context.Context, silenceID string, who Actor) error {
	if silenceID == "" {
		return fmt.Errorf("%w: no silence id", ErrBadInput)
	}
	b.mu.Lock()
	defer b.release(ctx)
	if err := b.d.AM.ExpireSilence(ctx, silenceID); err != nil {
		return err
	}
	for _, g := range b.d.Store.Groups() {
		if g.Silence == nil || g.Silence.ID != silenceID {
			continue
		}
		if g.Firing() {
			b.endSilence(&g)
		} else {
			g.Silence = nil
		}
		if err := b.keep(g, nil); err != nil {
			b.d.Log.Error("save group", "err", err)
		}
	}
	_ = b.d.Store.Audit(store.AuditEntry{Run: who.Run, Reason: who.Reason, Actor: who.Name, Via: who.Via, Action: "expire_silence", Target: silenceID})
	b.echo(ctx, b.t("%s ended silence %s via %s", who.Name, silenceID, b.viaName(who.Via)))
	return nil
}

// Silences lists the active and pending silences.
func (b *Bridge) Silences(ctx context.Context) ([]alertmanager.Silence, error) {
	ss, err := b.d.AM.Silences(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(ss, func(i, j int) bool { return ss[i].EndsAt.Before(ss[j].EndsAt) })
	return ss, nil
}

// Audit returns the latest audit entries.
func (b *Bridge) Audit(limit int) []store.AuditEntry { return b.d.Store.AuditLog(limit) }

// AuditTargets returns the targets of the audit entries f selects with one of actions, each once with
// each action.
func (b *Bridge) AuditTargets(ctx context.Context, f store.AuditFilter, actions []string) ([]store.AuditEntry, error) {
	return b.d.Store.AuditTargets(ctx, f, actions)
}

// AlertTitle is the title of an alert group in l, empty when there is none with this id any more.
func (b *Bridge) AlertTitle(l i18n.Lang, id string) string {
	g, ok := b.d.Store.Group(id)
	if !ok {
		return ""
	}
	return cleanLine(b.titleIn(l, &g))
}

// SessionMachine is what a session was on, empty when it is gone or p may not see it.
func (b *Bridge) SessionMachine(p store.Principal, id string) string {
	r, ok := b.d.Store.Session(id)
	if !ok || !b.d.Store.SessionAccess(p).Visible(r) {
		return ""
	}
	return r.Machine
}
