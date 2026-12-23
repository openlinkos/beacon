// Package bridge closes the loop between the alerts and the people who handle them.
//
// The router hands each alert group to the bridge. A new group becomes a Feishu card in the alert
// chat (or a plain message from the group's custom bot, for low severities or when the app's API
// quota runs low). Buttons on the card acknowledge the alert or silence it; the card
// changes in place, and turns green when the alert resolves. A critical alert nobody acknowledges is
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
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
	"github.com/openlinkos/beacon/internal/vm"
	"github.com/openlinkos/beacon/internal/web/link"
)

// Silencer is what the bridge needs from the router: creating, ending and listing silences.
type Silencer interface {
	CreateSilence(ctx context.Context, labels map[string]string, start, end time.Time, createdBy, comment string) (string, error)
	ExpireSilence(ctx context.Context, id string) error
	Silences(ctx context.Context) ([]alertmanager.Silence, error)
}

// AgentSilencer is a Silencer that keeps agents' silences apart: recorded and listed, muting nothing.
// An agent cannot silence through a Silencer without it.
type AgentSilencer interface {
	CreateAgentSilence(ctx context.Context, labels map[string]string, start, end time.Time, createdBy, comment string) (string, error)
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
	Config              *config.Config
	Store               *store.Store
	AM                  Silencer
	Feishu              feishu.API
	Pushover            Pusher
	Bark                Barker
	Bot                 Poster
	NotificationWebhook WebhookSender
	Slack               WebhookSender
	VM                  Querier
	Catalog             func() *catalog.Catalog
	MonitorMachine      func(scope targets.OutageScope, started time.Time) (store.MonitorMachine, bool)
	Metrics             *metrics.Metrics
	Log                 *slog.Logger
	Now                 func() time.Time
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
	// MonitorEvents are the monitors' changes of state between from and to, for the timeline; nil
	// without monitors.
	MonitorEvents func(from, to time.Time) []MonitorChange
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
	// Jobs runs saved jobs on machines, for the healing rules and from an alert by hand; nil without the SSH
	// channel.
	Jobs JobRunner
}

// RuntimeDeps holds the mutable collaborators swapped atomically by UpdateConfig.
type RuntimeDeps struct {
	Config              *config.Config
	Lang                i18n.Lang
	Feishu              feishu.API
	Pushover            Pusher
	Bark                Barker
	Bot                 Poster
	NotificationWebhook WebhookSender
	Slack               WebhookSender
	VM                  Querier
	WSReady             func() bool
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
	// vaultMayRead, when set, says who may read the details of the vault's audit entries (session_audit.go).
	vaultMayRead atomic.Pointer[mayRead]
	jobsMayRead  atomic.Pointer[mayRead] // the same of the entries about jobs

	mu             sync.Mutex // serialises every change to the groups
	watchdogAt     atomic.Int64
	feishuFail     atomic.Int64    // unix nanoseconds of the last failed Feishu call, 0 after a success
	hooks          hooks           // calls that wake agents, in flight (agents.go)
	healing        map[string]bool // the runs of saved jobs this process follows, by delivery, protected by mu (healing.go)
	webhookWake    chan struct{}
	webhookActive  map[string]bool   // one in-flight notice per group, protected by mu
	slackActive    bool              // one request at a time to the Slack channel, protected by mu
	deliveryRoutes map[string]string // keyed identities of the configured notification destinations

	pushoverCancelCursor int // next group to check for cancellation, protected by mu
	chatRecoveryCursor   int // next group to check for a pending Feishu recovery, protected by mu
	sessionCardCursor    int // next group to check for session changes, protected by mu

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
		d:             d,
		lang:          lang,
		started:       d.Now(),
		webhookWake:   make(chan struct{}, 1),
		webhookActive: make(map[string]bool),
		untold:        make(map[string][]Transition),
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
		Config:              b.d.Config,
		Lang:                b.lang,
		Feishu:              b.d.Feishu,
		Pushover:            b.d.Pushover,
		Bark:                b.d.Bark,
		Bot:                 b.d.Bot,
		NotificationWebhook: b.d.NotificationWebhook,
		Slack:               b.d.Slack,
		VM:                  b.d.VM,
		WSReady:             b.d.WSReady,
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
	b.d.NotificationWebhook = rt.NotificationWebhook
	b.d.Slack = rt.Slack
	b.d.VM = rt.VM
	b.d.WSReady = rt.WSReady
	b.deliveryRoutes = b.notificationRoutes()
	snap := rt
	b.live.Store(&snap)
	b.mu.Unlock()
	if rt.NotificationWebhook != nil || rt.Slack != nil {
		b.wakeWebhooks()
	}
}

func (b *Bridge) count(channel, result string) {
	if b.d.Metrics != nil {
		b.d.Metrics.Inc("beacon_notifications_total", "Notifications sent, by channel and result", metrics.Labels("channel", channel, "result", result))
	}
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

// patchAllowed says whether a card may be updated by an API call (clicks update it for free).
func (b *Bridge) patchAllowed(g *store.Group, resolving bool) bool {
	if b.rt().Feishu == nil || g.Channel != "app" || g.MessageID == "" {
		return false
	}
	q := b.quota()
	if resolving {
		return q < 1
	}
	return q < 0.9 && !hasCurrentChatRecovery(g)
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
			b.wake(&g, "firing")
			b.transition(&g, "firing")
		case quiet: // a person has it already
			b.wake(&g, "firing")
		case !b.tellNews(&g, n):
			b.refresh(&g)
		}
		start, not = b.heal(&g, before)
	case "resolved":
		if !wasFiring {
			return nil
		}
		g.Status = "resolved"
		g.ResolvedAt = b.now()
		b.queuePushoverCancellation(&g)
		queuedRecovery := b.queueChatRecovery(ctx, &g)
		if g.NotifyWebhook {
			b.queueWebhook(&g, config.NotificationWebhookChannel, "resolved")
		}
		if g.NotifySlack {
			b.queueWebhook(&g, config.SlackChannel, "resolved")
		}
		b.wake(&g, "resolved")
		b.transition(&g, "resolved")
		if err := b.keep(g, b.outcome(g, b.now(), time.Time{})); err != nil {
			return err
		}
		if len(g.WebhookNotices) > 0 || len(g.SlackNotices) > 0 {
			b.wakeWebhooks()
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
	if err == nil && (len(g.WebhookNotices) > 0 || len(g.SlackNotices) > 0) {
		b.wakeWebhooks()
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
	if pol.Channel == config.NotificationWebhookChannel || pol.Channel == config.SlackChannel {
		g.NotifyWebhook = g.NotifyWebhook || pol.Channel == config.NotificationWebhookChannel
		g.NotifySlack = g.NotifySlack || pol.Channel == config.SlackChannel
		b.queueWebhook(g, pol.Channel, "firing")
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

// tryChat has the chat told by the first of the Feishu routes that is due, the app and then the group bot;
// when it refuses the message, the next one takes its turn (chatRefused). The same group and delivery
// identity are retained on retry, and NotifiedAt continues to govern scheduled phone escalation. It reports
// whether anything is to be tried.
func (b *Bridge) tryChat(g *store.Group, pol config.Policy) bool {
	if pol.Channel == "app" && b.appAllowed(g.Severity) && notificationDue(g, "app", b.now()) {
		b.dispatch(g, delivery{lane: laneApp, what: "app", make: b.makeCard})
		return true
	}
	return b.tryBot(g) || b.phoneFallback(g)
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

func (b *Bridge) makeCard(ctx context.Context, d *delivery, g *store.Group) (func(context.Context) error, func(*store.Group, error) bool) {
	api := b.d.Feishu
	if api == nil || !d.tells(g) {
		return nil, nil
	}
	key := g.Episode
	if key == "" {
		key = g.StartsAt.UTC().Format("20060102T150405")
	}
	if g.Telling != "" { // Feishu drops a second message with the key of the first
		key += fmt.Sprintf("-%d", g.NotifiedAt.Unix())
	}
	sessions, hash, firing := b.sessionSummary(g), cardHash(g), g.Firing()
	card, chat, route, id := b.cardWithSessions(ctx, g, sessions), b.d.Config.Feishu.ChatID, b.deliveryRoutes["app"], ""
	call := func(ctx context.Context) (err error) {
		id, err = api.SendCard(ctx, chat, card, d.group+"-"+key)
		if err == nil && id == "" {
			err = errors.New("feishu send: response did not confirm acceptance")
		}
		return err
	}
	return call, func(g *store.Group, err error) bool {
		b.feishuResult(err)
		b.recordDelivery(d, g, route, err)
		if err != nil {
			b.count("feishu", "error")
			b.d.Log.Error("feishu card failed; falling back", "group", g.ID, "err", err)
			if d.tells(g) && g.Firing() {
				phone := b.phoneFallback(g)
				if !b.tryBot(g) && !phone {
					b.undelivered(g)
				}
			}
			return true
		}
		b.count("feishu", "ok")
		if d.episode != g.Episode || !d.tells(g) && g.ChannelAt.After(d.notified) {
			b.outdateCard(g, id, route) // people have a newer message already
			return true
		}
		earlier, was := g.MessageID, chatRoute(g)
		g.Channel, g.MessageID, g.CardAt, g.CardHash = "app", id, b.now(), hash
		g.ChannelAt, g.ChatRouteID, g.CardSessionHash = g.CardAt, route, sessions.fingerprint()
		if !d.tells(g) {
			g.ChannelAt = d.notified // the message of what they are told now is still to come
		}
		b.outdateCard(g, earlier, was)
		b.catchUp(d, g, firing)
		return true
	}
}

// catchUp has a message that was just sent show what became of g meanwhile.
func (b *Bridge) catchUp(d *delivery, g *store.Group, firing bool) {
	switch {
	case firing && !g.Firing():
		if b.queueChatRecovery(context.Background(), g) {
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
		if g.MessageID != "" {
			b.outdateCard(g, g.MessageID, chatRoute(g))
			g.MessageID, g.CardHash = "", ""
		}
		g.Channel, g.ChannelAt, g.ChatRouteID = "webhook", at, route
		b.catchUp(d, g, true)
		return true
	}
}

func (b *Bridge) chatRetryDue(g *store.Group, pol config.Policy, now time.Time) bool {
	if chatTold(g) || pol.InitialPushover || g.NotifiedAt.IsZero() ||
		now.Sub(g.NotifiedAt) < notificationRetry || (pol.Channel != "app" && pol.Channel != "webhook") {
		return false
	}
	return (pol.Channel == "app" && b.appAllowed(g.Severity) && notificationDue(g, "app", now)) ||
		(b.d.Bot != nil && notificationDue(g, "webhook", now))
}

// refresh updates the card when the alerts in the group changed, at most every five minutes.
func (b *Bridge) refresh(g *store.Group) {
	h := cardHash(g)
	if h == g.CardHash || b.now().Sub(g.CardAt) < patchEvery || !b.patchAllowed(g, false) {
		return
	}
	b.drawCard(g)
}

// drawCard has the alert's card changed to what the alert is by then.
func (b *Bridge) drawCard(g *store.Group) {
	b.dispatch(g, delivery{lane: laneApp, what: "card", later: true, within: upkeepWithin, make: b.makePatch})
}

func (b *Bridge) makePatch(ctx context.Context, d *delivery, g *store.Group) (func(context.Context) error, func(*store.Group, error) bool) {
	api := b.d.Feishu
	if api == nil || g.Channel != "app" || g.MessageID == "" || hasCurrentChatRecovery(g) {
		return nil, nil
	}
	sessions, hash, id := b.sessionSummary(g), cardHash(g), g.MessageID
	card := b.cardWithSessions(ctx, g, sessions)
	return func(ctx context.Context) error { return api.PatchCard(ctx, id, card) }, func(g *store.Group, err error) bool {
		b.feishuResult(err)
		if err != nil {
			b.count("feishu-patch", "error")
			b.d.Log.Warn("feishu card update failed", "group", g.ID, "err", err)
			return false
		}
		b.count("feishu-patch", "ok")
		if g.MessageID != id {
			return false
		}
		g.CardAt, g.CardHash, g.CardSessionHash = b.now(), hash, sessions.fingerprint()
		b.catchUp(d, g, false)
		return true
	}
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

func (b *Bridge) makeBuzz(_ context.Context, d *delivery, g *store.Group) (func(context.Context) error, func(*store.Group, error) bool) {
	api, id := b.d.Feishu, g.MessageID
	if api == nil || id == "" || !d.tells(g) || !rings(g) {
		return nil, nil
	}
	people, route := b.onCallIDs(), b.deliveryRoutes["feishu-buzz"]
	return func(ctx context.Context) error { return api.UrgentApp(ctx, id, people) }, func(g *store.Group, err error) bool {
		b.recordDelivery(d, g, route, err)
		b.feishuResult(err)
		if err != nil {
			b.count("feishu-buzz", "error")
			b.d.Log.Warn("feishu buzz failed", "group", g.ID, "err", err)
			return true
		}
		b.count("feishu-buzz", "ok")
		if d.tells(g) {
			g.Buzzed = b.now()
			b.showCard(g)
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
	b.recordPushoverDeviceAcknowledgement(g, g.Ack.At)
	recordParticipation(g, Actor{Name: by, Via: "pushover"}, "ack", g.Ack.At)
	_ = b.d.Store.Audit(store.AuditEntry{Actor: by, Via: "pushover", Action: "ack", Target: g.ID, Detail: b.recorded(g)})
	b.showCard(g)
}

// ---- Clicks

// HandleAction answers a click on a card.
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
	d, _ := time.ParseDuration(fmt.Sprint(a.Value["d"])) // a silence's; refused by act when it is not one
	toast, takenFrom, err := b.act(ctx, &g, who, act, note, d, "from the Feishu card")
	switch {
	case errors.Is(err, errUnknownAction):
		return feishu.Response{Toast: b.t("Unknown action"), ToastKind: "error"}
	case err != nil:
		b.d.Log.Error("silence failed", "group", g.ID, "err", err)
		return feishu.Response{Toast: b.t("Could not silence: %s", err.Error()), ToastKind: "error"}
	}
	sessions := b.sessionSummary(&g)
	card := b.cardWithSessions(ctx, &g, sessions)
	g.CardAt, g.CardHash = b.now(), cardHash(&g)
	g.CardSessionHash = sessions.fingerprint()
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
// with the note given) or silence for d with comment. It answers in a few words for whoever pressed,
// and names whoever an acknowledgement took the alert over from.
func (b *Bridge) act(ctx context.Context, g *store.Group, who Actor, act, note string, d time.Duration, comment string) (answer, takenFrom string, err error) {
	switch act {
	case "ack", "note":
		takenFrom = b.ack(g, who, note)
		recordParticipation(g, who, "ack", b.now())
		return b.t("Acknowledged"), takenFrom, nil
	case "silence":
		if d <= 0 || d > maxSilence {
			return "", "", errUnknownAction
		}
		if err := b.silence(ctx, g, d, who, comment); err != nil {
			return "", "", err
		}
		recordParticipation(g, who, "silence", b.now())
		return b.t("Silenced for %s", b.dur(d)), "", nil
	}
	return "", "", errUnknownAction
}

// auditAct records what a button pressed in a chat did: act, or the takeover an acknowledgement was.
func (b *Bridge) auditAct(g *store.Group, who Actor, act, takenFrom string) {
	audit := store.AuditEntry{Actor: who.Name, Via: who.Via, Action: act, Target: g.ID, Detail: b.recorded(g)}
	if takenFrom != "" {
		audit.Action, audit.Detail = "takeover", "from "+takenFrom+": "+b.recorded(g)
	}
	_ = b.d.Store.Audit(audit)
}

// ack records who's acknowledgement on the group. Only a person's pauses notifications to people and
// cancels a pending Pushover emergency (store.PausesPeople); an agent's or a token's is recorded beside a
// person's without replacing it. A person's that replaces someone else's takes the alert over: it names
// the holder it replaced (From), which ack returns.
func (b *Bridge) ack(g *store.Group, who Actor, note string) (from string) {
	a := store.Ack{By: who.Name, Via: who.Via, Note: note, At: b.now(), Kind: actorKind(who), Severity: g.Severity, Run: who.Run, Reason: who.Reason}
	if !a.StopsEscalation() && g.Ack.StopsEscalation() {
		rememberAck(g, a)
		return ""
	}
	if g.Ack != nil {
		if a.StopsEscalation() && g.Ack.By != a.By {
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

// silence silences a firing group for d. A silence made for the group before is replaced, so that
// whoever silences an alert again sets until when it stays silenced, sooner or later
// (endReplacedSilence).
func (b *Bridge) silence(ctx context.Context, g *store.Group, d time.Duration, who Actor, comment string) error {
	labels := g.Labels
	if len(labels) == 0 {
		labels = map[string]string{"alertname": g.Common["alertname"]}
	}
	now := b.now()
	id, err := b.createSilence(ctx, labels, now, now.Add(d), who, comment)
	if err != nil {
		return err
	}
	previous := g.Silence
	b.markSilence(g, store.Silence{ID: id, By: who.Name, Until: now.Add(d)}, who)
	b.endReplacedSilence(ctx, g, previous, labels, who)
	return nil
}

// endReplacedSilence ends the silence a group's new one took the place of, rather than leaving it to
// mute the alert beside the new one until it ends. Only a silence made for this group alone (its
// matchers are the group's labels, as silence makes them) is ended: one made by labels may cover other
// alerts too. An agent's or a token's silence never takes a person's place (markSilence).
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

// createSilence makes a silence in the router: a person's mutes what it matches, an agent's or a token's
// is only recorded, so that people are still notified.
func (b *Bridge) createSilence(ctx context.Context, labels map[string]string, start, end time.Time, who Actor, comment string) (string, error) {
	if pausesPeople(who) {
		return b.d.AM.CreateSilence(ctx, labels, start, end, who.Name, comment)
	}
	as, ok := b.d.AM.(AgentSilencer)
	if !ok {
		return "", fmt.Errorf("%w: an agent's silence cannot be recorded here; acknowledge the alert instead", ErrBadInput)
	}
	return as.CreateAgentSilence(ctx, labels, start, end, who.Name, comment)
}

// markSilence marks a group silenced. A person's silence pauses escalation and cancels a pending
// Pushover emergency; an agent's or a token's does neither, as its acknowledgement does not, and is
// recorded beside a person's that holds without taking its place, as its acknowledgement is.
func (b *Bridge) markSilence(g *store.Group, silence store.Silence, who Actor) {
	silence.Kind = actorKind(who)
	if !store.PausesPeople(silence.Kind) && g.Silence.Pauses(b.now()) {
		return
	}
	switch {
	case g.Ack == nil:
		b.ack(g, who, "")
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
				} else {
					b.auditExpiredWebhooks(g.ID, config.NotificationWebhookChannel, len(g.WebhookNotices))
					b.auditExpiredWebhooks(g.ID, config.SlackChannel, len(g.SlackNotices))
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
			if pol.Buzz > 0 && g.Buzzed.IsZero() && g.MessageID != "" && b.d.Feishu != nil && since >= pol.Buzz.D() && b.quota() < 1 &&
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
			} else if len(g.WebhookNotices) > 0 || len(g.SlackNotices) > 0 {
				b.wakeWebhooks()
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
		if !b.retryChatRecovery(ctx, groups, b.now()) {
			b.refreshSessionCards(ctx, groups, b.now())
		}
	}
}

// chatWaits reports whether a critical alert has waited too long for the chat to take its message.
func (b *Bridge) chatWaits(g *store.Group, now time.Time) bool {
	if g.Severity != "critical" {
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
	if rt.NotificationWebhook != nil || rt.Slack != nil {
		failedWebhook, failedSlack := b.failedWebhookDeliveries(now)
		if failedWebhook {
			why = append(why, "the notification webhook has a failed delivery waiting to retry")
		}
		if failedSlack {
			why = append(why, "Slack has a failed delivery waiting to retry")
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
	b.sendWebhooks(ctx, &background)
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
			b.sendWebhooks(ctx, &background)
		case <-b.webhookWake:
			b.sendWebhooks(ctx, &background)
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
	ErrTakeOverDenied = errors.New("only a person can take over an alert")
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
	// Run and Reason are the agent run the caller said it acts for and why (store.ValidRun,
	// store.CleanReason); what it writes keeps them.
	Run    string
	Reason string
	// Address is the IP the request came from, for the sessions it opens; empty where none is known.
	Address string
	// Lang is the language of who is answered (store.Principal.Lang); empty: Beacon's own.
	Lang i18n.Lang
}

// ActorOf is the actor a principal is when it comes through via.
func ActorOf(p store.Principal, via string) Actor {
	return Actor{Name: p.Name(), Via: via, Key: p.Key(), Cred: p.Cred(), Lang: p.Lang}
}

// GroupView is an alert group as the API shows it.
type GroupView struct {
	ID          string            `json:"id"`
	Status      string            `json:"status"`
	Severity    string            `json:"severity"`
	Title       string            `json:"title"`                 // in the reader's language, for Beacon's own alerts (own_alerts.go)
	Description string            `json:"description,omitempty"` // the same: what to do, or what its rule says
	Annotations map[string]string `json:"annotations,omitempty"` // the summary and the description as the rule wrote them, where those differ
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
		Service: b.service(g), Labels: g.Labels, Alerts: firing, StartsAt: g.StartsAt, ResolvedAt: tp(g.ResolvedAt),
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
}

// DeliverySetup describes configuration, independently of Watchdog and of any delivery attempt.
type DeliverySetup struct {
	CriticalToPeople    bool            `json:"critical_to_people"`
	FeishuApp           bool            `json:"feishu_app"`
	GroupBot            bool            `json:"group_bot"`
	Pushover            bool            `json:"pushover"`
	Bark                bool            `json:"bark"`
	NotificationWebhook bool            `json:"notification_webhook,omitempty"`
	Slack               bool            `json:"slack,omitempty"`
	CriticalChat        string          `json:"critical_chat"`
	CriticalPhone       []string        `json:"critical_phone_escalation,omitempty"`
	CriticalRoutes      []DeliveryRoute `json:"critical_routes,omitempty"`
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
		NotificationWebhook: rt.NotificationWebhook != nil,
		Slack:               rt.Slack != nil,
		Bark:                rt.Bark != nil, CriticalChat: "none"}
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
	case pol.Channel == config.NotificationWebhookChannel && d.NotificationWebhook:
		d.CriticalChat = config.NotificationWebhookChannel
		d.CriticalRoutes = append(d.CriticalRoutes, DeliveryRoute{Channel: config.NotificationWebhookChannel, Initial: "primary"})
	case pol.Channel == config.SlackChannel && d.Slack:
		d.CriticalChat = config.SlackChannel
		d.CriticalRoutes = append(d.CriticalRoutes, DeliveryRoute{Channel: config.SlackChannel, Initial: "primary"})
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
	if text = chatSafe(text); !b.queueEcho(text) {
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
	}
	return "API"
}

// AckOptions are what an acknowledgement may also ask. TakeOver says the caller means to take the alert
// over from whoever holds it now, which only a person may (ErrTakeOverDenied): an agent's or a token's
// acknowledgement is only ever recorded beside a person's. Expected is the ack_version the caller read;
// when the acknowledgement has changed since (someone else acknowledged, or the alert fired anew), it is
// refused with ErrAckChanged, so that nobody takes over from someone they did not see.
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
	if o.TakeOver && !pausesPeople(who) {
		return b.view(who.Lang, &g), ErrTakeOverDenied
	}
	if !g.Firing() {
		return b.view(who.Lang, &g), ErrNotFiring
	}
	if o.Expected != "" && o.Expected != ackVersion(&g) {
		return b.view(who.Lang, &g), ErrAckChanged
	}
	note = strings.TrimSpace(note)
	from := b.ack(&g, who, note)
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
	case !pausesPeople(who): // recorded as an agent's is: people are still notified
		text = b.t("%s recorded an Agent acknowledgement for \"%s\" via %s", who.Name, b.title(&g), b.viaName(who.Via))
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

// Silence silences a firing group for d (at most 24 hours) with a comment.
func (b *Bridge) Silence(ctx context.Context, id string, d time.Duration, who Actor, comment string) (GroupView, error) {
	return b.silenceAlert(ctx, id, d, who, comment, nil)
}

func (b *Bridge) silenceAlert(ctx context.Context, id string, d time.Duration, who Actor, comment string, episode *string) (GroupView, error) {
	comment = strings.TrimSpace(comment)
	if d <= 0 || d > maxSilence {
		return GroupView{}, fmt.Errorf("%w: a silence lasts between 1 second and 24 hours", ErrBadInput)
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
	_ = b.d.Store.Audit(store.AuditEntry{Run: who.Run, Reason: who.Reason, Actor: who.Name, Via: who.Via, Action: "silence", Target: g.ID, Detail: d.String() + ": " + comment})
	b.submitNewPushoverCancellation(&g)
	b.echo(ctx, b.t("%s silenced \"%s\" for %s via %s: %s", who.Name, b.title(&g), b.dur(d), b.viaName(who.Via), comment))
	return b.view(who.Lang, &g), nil
}

// SilenceLabels silences every alert whose labels equal all of labels for d (at most 24 hours) with a
// comment, as `beacon silence create -matchers` does; the router stops delivering what matches.
// A firing group every alert of which matches is marked silenced (and acknowledged, as Silence does),
// so that its card shows it.
func (b *Bridge) SilenceLabels(ctx context.Context, labels map[string]string, d time.Duration, who Actor, comment string) (alertmanager.Silence, error) {
	comment = strings.TrimSpace(comment)
	if d <= 0 || d > maxSilence {
		return alertmanager.Silence{}, fmt.Errorf("%w: a silence lasts between 1 second and 24 hours", ErrBadInput)
	}
	if comment == "" {
		return alertmanager.Silence{}, fmt.Errorf("%w: say why in the comment", ErrBadInput)
	}
	if len(labels) == 0 {
		return alertmanager.Silence{}, fmt.Errorf("%w: a silence needs at least one matcher, such as alertname=ServiceDown", ErrBadInput)
	}
	for k, v := range labels {
		if k == "" || v == "" {
			return alertmanager.Silence{}, fmt.Errorf("%w: a matcher is label=value, such as service=example.com", ErrBadInput)
		}
	}
	b.mu.Lock()
	defer b.release(ctx)
	now := b.now()
	id, err := b.createSilence(ctx, labels, now, now.Add(d), who, comment)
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
		} else if len(g.WebhookNotices) > 0 || len(g.SlackNotices) > 0 {
			b.wakeWebhooks()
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
