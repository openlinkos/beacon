// Package router does what Alertmanager did, inside the service: it takes alerts from the rule engine
// (vmalert or Prometheus, Alertmanager's API v2: POST /api/v2/alerts), groups them, mutes alerts that a
// firing alert inhibits or that a silence matches, and hands each group to the bridge the way
// Alertmanager's webhook did. One process then owns alerts, silences, cards and acknowledgements.
//
// An alert is firing until its endsAt (the rule engine resends firing alerts every evaluation and sends
// a past endsAt when one resolves; an alert without endsAt lasts resolve_timeout). A group is sent
// group_wait after it first fires, then whenever its alerts change, at most every group_interval; a
// group whose alerts all resolved is sent once more as resolved and forgotten. The Watchdog alert is not
// grouped: it only proves that the rules pipeline works.
//
// After a restart the router knows nothing of alerts yet; Restore gives it the groups that were firing,
// so that an alert that resolved while the service was down is resolved once resolve_timeout passes
// without the rule engine resending it. A sender other than the rule engine may post an alert once: it is
// stored before Ingest returns and until people are told of it, and Restore takes it up again.
package router

import (
	"context"
	"crypto/rand"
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
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/matcher"
	"github.com/openlinkos/beacon/internal/store"
)

// Config is how alerts are grouped and inhibited.
type Config struct {
	GroupBy        []string
	GroupWait      time.Duration
	GroupInterval  time.Duration
	ResolveTimeout time.Duration
	Routes         []Route
	Inhibit        []Inhibit
	// Capped, when set, is told of each alert from an alerts:send token dropped because the token
	// already holds as many firing alerts (reason "alerts") or groups ("groups") as a sender may.
	Capped func(sender, reason string)
	// Maintenance, when set, says whether maintenance covers an alert of the service (its service label)
	// now: such an alert is muted, as a silence would.
	Maintenance func(service string, now time.Time) bool
}

// Route can override grouping and the initial wait; the first matching route wins.
type Route struct {
	Match     Labels
	GroupBy   []string
	GroupWait *time.Duration
}

// Inhibit mutes target alerts while a source alert fires with the same values of the Equal labels, as
// Alertmanager's inhibit rule does: Source and Target are matchers, all of which an alert must match.
type Inhibit struct {
	Source, Target matcher.Set
	Equal          []string
}

// Matchers turns name: regexp pairs, as the settings of before kept an inhibit rule's source and target,
// into matchers, by name.
func Matchers(m map[string]string) (matcher.Set, error) {
	out := make(matcher.Set, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		x, err := matcher.New(k, matcher.Regexp, m[k])
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

// Labels match labels by regular expressions over the whole value (a missing label is "").
type Labels map[string]*regexp.Regexp

// CompileLabels turns name: regexp pairs into Labels.
func CompileLabels(m map[string]string) (Labels, error) {
	out := Labels{}
	for k, v := range m {
		re, err := regexp.Compile("^(?:" + v + ")$")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
		out[k] = re
	}
	return out, nil
}

func (l Labels) match(labels map[string]string) bool {
	for k, re := range l {
		if !re.MatchString(labels[k]) {
			return false
		}
	}
	return true
}

// Sink takes the groups: the bridge.
type Sink interface {
	HandleWebhook(ctx context.Context, w alertmanager.Webhook) error
	// HandleSilenced takes a group that nobody was told of, since a silence covers all that fires
	// in it, and the end of one. When the silence ends first, HandleWebhook takes the group as a new one.
	// The end of a group that HandleInhibited took comes here too.
	HandleSilenced(ctx context.Context, w alertmanager.Webhook, by store.SilenceRecord) error
	// HandleInhibited takes a group that nobody is told of, since other firing alerts inhibit all that
	// fires in it (w.Inhibited names them). When those end first, HandleWebhook takes the group as a new one.
	HandleInhibited(ctx context.Context, w alertmanager.Webhook) error
	Watchdog()
}

// Postable is an alert as the rule engine posts it.
type Postable struct {
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations"`
	StartsAt     time.Time         `json:"startsAt"`
	EndsAt       time.Time         `json:"endsAt"`
	GeneratorURL string            `json:"generatorURL"`
	// Own says that Beacon judged this beside a rule engine that may judge the same (package watch). Such an
	// alert fires while either of them says so, and ends when neither does.
	Own bool `json:"-"`
	// GroupWait, when set, is how long this alert waits for others of its group before people are told, in
	// place of the longer wait of the settings: 0 tells at once, and at once again when the alert joins a
	// group people were told of already, without waiting for group_interval. Only Beacon's own judges set
	// it (Ingest with no sender, from inside the process): it is not read from a request, so neither a
	// token nor the rule engine shortens a wait.
	GroupWait *time.Duration `json:"-"`
}

type alert struct {
	fp                  string
	labels, annotations map[string]string
	startsAt, endsAt    time.Time
	said                map[bool]time.Time // until when it fires, by who says so (Postable.Own); endsAt is the later
	generatorURL        string
	early               bool           // it was last posted while this instance did not lead
	waiting             bool           // it is stored until people are told of it (store.WaitingAlert)
	wait                *time.Duration // Postable.GroupWait, of Beacon's own
}

type group struct {
	key       string
	labels    map[string]string
	firstSeen time.Time
	lastSent  time.Time
	sentHash  string
	told      map[string]bool // the alerts firing when it was last delivered, by fingerprint
	notified  bool            // a firing notification was delivered
	silenced  string          // while none was: the silence and the alerts HandleSilenced last took
	retryAt   time.Time       // after a failed delivery, not before this
	inhibited string          // of one people were told of: the alerts that inhibit all that fires in it, as HandleInhibited last took them
}

// retryAfter is the wait after a failed delivery.
const retryAfter = 30 * time.Second

// Router groups alerts and keeps silences.
type Router struct {
	cfg   Config
	store *store.Store
	sink  Sink
	now   func() time.Time
	log   *slog.Logger

	mu       sync.Mutex
	alerts   map[string]*alert
	groups   map[string]*group
	keeps    map[string]kept      // by fingerprint: the alerts that stay in a group the configuration no longer forms (keep)
	leads    bool                 // from Restore until Run ends
	cappedAt map[string]time.Time // when a sender's capped alerts were last logged, by sender and reason
	inhibits map[string]*alert    // as Flush last found it: the alert that inhibits each, by fingerprint
	silenced map[string][]string  // and the silences that cover each

	kick chan struct{} // an alert that does not wait came in: Run flushes at once
}

// New creates a router. now and log may be nil.
func New(cfg Config, st *store.Store, sink Sink, now func() time.Time, log *slog.Logger) *Router {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if cfg.GroupInterval <= 0 {
		cfg.GroupInterval = 2 * time.Minute
	}
	if cfg.ResolveTimeout <= 0 {
		cfg.ResolveTimeout = 5 * time.Minute
	}
	return &Router{cfg: cfg, store: st, sink: sink, now: now, log: log, alerts: map[string]*alert{}, groups: map[string]*group{}, keeps: map[string]kept{},
		cappedAt: map[string]time.Time{}, kick: make(chan struct{}, 1)}
}

// SetConfig replaces the grouping and inhibition rules in force without dropping active alert groups.
func (r *Router) SetConfig(cfg Config) {
	if cfg.GroupInterval <= 0 {
		cfg.GroupInterval = 2 * time.Minute
	}
	if cfg.ResolveTimeout <= 0 {
		cfg.ResolveTimeout = 5 * time.Minute
	}
	r.mu.Lock()
	if cfg.Maintenance == nil {
		cfg.Maintenance = r.cfg.Maintenance
	}
	if cfg.Capped == nil {
		cfg.Capped = r.cfg.Capped
	}
	// the groups people know keep their alerts, however the new configuration groups
	type was struct {
		labels map[string]string
		kept
	}
	var known []was
	for _, a := range r.alerts {
		key, _, _ := r.groupOf(a.labels)
		if g := r.groups[key]; g != nil && (g.notified || g.silenced != "") {
			known = append(known, was{a.labels, kept{key, g.labels}})
		}
	}
	r.cfg = cfg
	for _, w := range known {
		r.keep(w.labels, w.key, w.kept.labels)
	}
	r.mu.Unlock()
}

// Fingerprint identifies an alert by its labels.
func Fingerprint(labels map[string]string) string {
	keys := slices.Sorted(maps.Keys(labels))
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k + "\x00" + labels[k] + "\x00"))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// MaxAlerts is the most alerts one request may carry.
const MaxAlerts = 5000

// A sender other than the rule engine (an alerts:send token) holds at most SenderAlerts firing alerts and
// SenderGroups groups at once, so that one token cannot flood the chat, the phones and the agents' hooks
// with groups of its own making. A new firing alert beyond either is dropped, counted (Config.Capped)
// and logged at most once an hour for the sender; the alerts it already holds still change and resolve.
// The rule engine's alerts are never capped.
const (
	SenderAlerts = 500
	SenderGroups = 50
)

// SenderLabel names who posted an alert other than the rule engine: the name of its alerts:send token.
// The router sets it on such an alert, whatever the alert said, and takes it off the rule engine's,
// so that one sender's alerts are never another's: a sender cannot resolve, re-annotate or inhibit the
// rule engine's alerts or another sender's, and its alerts are grouped apart.
const SenderLabel = "sender"

// Ingest takes posted alerts: the rule engine's when sender is "", otherwise those of the alerts:send
// token called sender. The Watchdog and alerts of severity none are the rule engine's alone; a sender's
// are dropped. A sender's alerts are held to SenderAlerts and SenderGroups, and its resolved alerts the
// router does not know are passed over: there is nothing of its to resolve. A sender's firing alerts are
// stored until people are told of them; when that fails Ingest returns ErrNotKept, and the sender should
// post them again.
func (r *Router) Ingest(sender string, in []Postable) error {
	if len(in) > MaxAlerts {
		return fmt.Errorf("at most %d alerts per request", MaxAlerts)
	}
	now := r.now()
	watchdog, atOnce := false, false
	var wait []*alert
	var end []string
	r.mu.Lock()
	alerts, groups := r.held(sender, now)
	for _, p := range in {
		if len(p.Labels) == 0 || p.Labels["alertname"] == "" {
			continue
		}
		labels := maps.Clone(p.Labels)
		delete(labels, SenderLabel)
		if sender != "" {
			if Reserved(labels) {
				r.log.Warn("alert dropped: only the rule engine sends the Watchdog and alerts of severity none",
					"sender", sender, "alertname", labels["alertname"])
				continue
			}
			labels[SenderLabel] = sender
		}
		p.Labels = labels
		if p.Labels["alertname"] == "Watchdog" {
			watchdog = watchdog || p.EndsAt.IsZero() || p.EndsAt.After(now)
			continue
		}
		fp := Fingerprint(p.Labels)
		a := r.alerts[fp]
		if sender != "" {
			fires, held := p.EndsAt.IsZero() || p.EndsAt.After(now), a != nil && now.Before(a.endsAt)
			switch {
			case a == nil && !fires:
				continue // resolves nothing the router holds
			case fires && !held: // a new firing alert
				key, _, _ := r.groupOf(p.Labels)
				switch _, open := r.groups[key]; {
				case alerts >= SenderAlerts:
					r.capped(sender, "alerts", now)
					continue
				case !open && groups >= SenderGroups:
					r.capped(sender, "groups", now)
					continue
				case !open:
					groups++
				}
				alerts++
			}
		}
		if a == nil {
			a = &alert{fp: fp, startsAt: p.StartsAt}
			r.alerts[fp] = a
		}
		if a.startsAt.IsZero() || (!p.StartsAt.IsZero() && p.StartsAt.Before(a.startsAt) && a.endsAt.After(now)) {
			a.startsAt = p.StartsAt
		}
		if a.startsAt.IsZero() {
			a.startsAt = now
		}
		resolving := !p.EndsAt.IsZero() && !p.EndsAt.After(now)
		until := p.EndsAt
		if until.IsZero() {
			until = now.Add(r.cfg.ResolveTimeout)
		}
		if a.said == nil { // a new one, or one from before the restart that nobody spoke of since
			a.said = map[bool]time.Time{}
		}
		a.said[p.Own], a.endsAt = until, until
		if other := a.said[!p.Own]; other.After(until) {
			a.endsAt = other
			if resolving && other.After(now) {
				continue // the other still says that it fires
			}
		}
		// A resolution that says nothing (Beacon's monitors resolve by labels alone) keeps what the alert
		// said when it fired, so that its recovery is told under the same title.
		// While the rule engine says it too, its words stand: whoever changed its rule wrote them.
		theirs := p.Own && len(a.annotations) > 0 && a.said[false].After(now)
		if !theirs && (len(p.Annotations) > 0 || !resolving) {
			a.annotations, a.generatorURL = p.Annotations, p.GeneratorURL
		}
		a.labels, a.early = p.Labels, !r.leads
		if sender == "" && p.GroupWait != nil && *p.GroupWait >= 0 {
			w := *p.GroupWait
			a.wait = &w
		}
		if key, labels, _ := r.groupOf(a.labels); r.groups[key] == nil && now.Before(a.endsAt) {
			r.groups[key] = &group{key: key, labels: labels, firstSeen: now} // group_wait counts from here
		}
		if key, _, _ := r.groupOf(a.labels); a.wait != nil && *a.wait == 0 && now.Before(a.endsAt) && !r.groups[key].told[fp] {
			atOnce = true
		}
		switch key, _, _ := r.groupOf(a.labels); {
		case sender == "":
		case !now.Before(a.endsAt):
			if a.waiting {
				a.waiting, end = false, append(end, fp)
			}
		case !r.groups[key].told[fp]:
			a.waiting, wait = true, append(wait, a)
		}
	}
	err := r.keepWaiting(wait, end)
	r.mu.Unlock()
	if atOnce {
		select {
		case r.kick <- struct{}{}:
		default: // Run flushes for the one before, and finds this one too
		}
	}
	if watchdog && r.sink != nil {
		r.sink.Watchdog()
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotKept, err)
	}
	return nil
}

// Raise takes one alert that sender raised by name, as Ingest does, and answers the key of its group: where
// Ingest passes over what a sender may not hold, whoever raised this one is told (ErrSenderFull).
func (r *Router) Raise(sender string, p Postable) (string, error) {
	if err := r.Ingest(sender, []Postable{p}); err != nil {
		return "", err
	}
	labels := maps.Clone(p.Labels)
	labels[SenderLabel] = sender
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	if a := r.alerts[Fingerprint(labels)]; (p.EndsAt.IsZero() || p.EndsAt.After(now)) && (a == nil || !now.Before(a.endsAt)) {
		return "", ErrSenderFull
	}
	key, _, _ := r.groupOf(labels)
	return key, nil
}

// ErrSenderFull means that a sender holds as many firing alerts, or groups of them, as one may.
var ErrSenderFull = fmt.Errorf("at most %d alerts in %d groups fire at once from one sender; end those that are over", SenderAlerts, SenderGroups)

// ErrNotKept is what Ingest returns when a sender's alerts could not be stored.
var ErrNotKept = errors.New("the alerts could not be stored; send them again")

// keepWaiting stores the alerts of wait until people are told of them, each with the time its group is
// counted from, and forgets those of end; r.mu is held, so that Flush tells of none before it is stored.
func (r *Router) keepWaiting(wait []*alert, end []string) error {
	add := make([]store.WaitingAlert, 0, len(wait))
	for _, a := range wait {
		key, _, _ := r.groupOf(a.labels)
		add = append(add, store.WaitingAlert{Fingerprint: a.fp, Labels: a.labels, Annotations: a.annotations, StartsAt: a.startsAt,
			EndsAt: a.endsAt, GeneratorURL: a.generatorURL, Since: r.groups[key].firstSeen})
	}
	return r.store.KeepWaiting(add, end)
}

// notWaiting forgets alerts as waiting, since people were told of them or they ended; r.mu is held.
func (r *Router) notWaiting(fps []string) {
	var end []string
	for _, fp := range fps {
		if a := r.alerts[fp]; a != nil && a.waiting {
			a.waiting, end = false, append(end, fp)
		}
	}
	if err := r.keepWaiting(nil, end); err != nil {
		r.log.Error("forgetting alerts that people were told of", "err", err)
	}
}

// held is how many firing alerts and groups sender holds ("" holds none: the rule engine is not capped);
// r.mu is held.
func (r *Router) held(sender string, now time.Time) (alerts, groups int) {
	if sender == "" {
		return 0, 0
	}
	for _, a := range r.alerts {
		if a.labels[SenderLabel] == sender && now.Before(a.endsAt) {
			alerts++
		}
	}
	for _, g := range r.groups {
		if g.labels[SenderLabel] == sender {
			groups++
		}
	}
	return alerts, groups
}

// capped counts an alert of sender dropped for reason and logs it, at most once an hour for each; r.mu
// is held.
func (r *Router) capped(sender, reason string, now time.Time) {
	if r.cfg.Capped != nil {
		r.cfg.Capped(sender, reason)
	}
	key := sender + "\x00" + reason
	if at, ok := r.cappedAt[key]; ok && now.Sub(at) < time.Hour {
		return
	}
	if len(r.cappedAt) > 1000 {
		clear(r.cappedAt)
	}
	r.cappedAt[key] = now
	limit := SenderAlerts
	if reason == "groups" {
		limit = SenderGroups
	}
	r.log.Warn("alerts dropped: the sender holds as many firing "+reason+" as a sender may", "sender", sender, "limit", limit,
		"see", "beacon_router_alerts_capped_total")
}

// Reserved reports whether an alert is one only the rule engine may send: the Watchdog, which proves the
// rules pipeline works, or an alert of severity none, which is never shown.
func Reserved(labels map[string]string) bool {
	return labels["alertname"] == "Watchdog" || labels["severity"] == "none"
}

// Restore takes the groups the bridge had firing before a restart, or under another leader. What the
// router held in an earlier lead of its own is dropped: a group told of then may have ended and begun
// again since. An alert posted before this, while the lead began, is kept. A sender's alerts that people
// were not told of yet are taken up from the store, and last resolve_timeout at least, as those of the
// groups do: one that ended meanwhile is told of all the same.
func (r *Router) Restore(groups []store.Group) {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	maps.DeleteFunc(r.alerts, func(_ string, a *alert) bool { return !a.early })
	clear(r.groups)
	clear(r.keeps)
	for _, g := range groups { // a stored group keeps its key, and so its id, whatever the grouping is now
		if !g.Firing() {
			continue
		}
		for _, sa := range g.Alerts {
			if sa.Status == "firing" && len(sa.Labels) > 0 {
				r.keep(sa.Labels, g.Key, g.Labels)
			}
		}
	}
	for _, w := range r.store.WaitingAlerts() {
		a := r.alerts[w.Fingerprint]
		if a == nil {
			a = &alert{fp: w.Fingerprint, labels: w.Labels, annotations: w.Annotations, startsAt: w.StartsAt, endsAt: w.EndsAt,
				generatorURL: w.GeneratorURL}
			if least := now.Add(r.cfg.ResolveTimeout); a.endsAt.Before(least) {
				a.endsAt = least
			}
			r.alerts[a.fp] = a
		}
		a.waiting = true
		key, labels, _ := r.groupOf(a.labels)
		if g := r.groups[key]; g == nil {
			r.groups[key] = &group{key: key, labels: labels, firstSeen: w.Since}
		} else if w.Since.Before(g.firstSeen) {
			g.firstSeen = w.Since
		}
	}
	for _, a := range r.alerts {
		a.early = false
		if key, labels, _ := r.groupOf(a.labels); r.groups[key] == nil {
			r.groups[key] = &group{key: key, labels: labels, firstSeen: now}
		}
	}
	r.leads = true
	for _, g := range groups {
		if !g.Firing() {
			continue
		}
		var members []*alert
		for _, sa := range g.Alerts {
			if sa.Status != "firing" || len(sa.Labels) == 0 {
				continue
			}
			a := &alert{fp: Fingerprint(sa.Labels), labels: sa.Labels, annotations: sa.Annotations, startsAt: sa.StartsAt,
				endsAt: now.Add(r.cfg.ResolveTimeout), generatorURL: sa.GeneratorURL}
			if r.alerts[a.fp] == nil {
				r.alerts[a.fp] = a
			}
			members = append(members, a)
		}
		if len(members) == 0 {
			continue
		}
		key, labels, _ := r.groupOf(members[0].labels)
		told := make(map[string]bool, len(members))
		for _, a := range members {
			told[a.fp] = true
		}
		if g.Quiet {
			r.groups[key] = &group{key: key, labels: labels, firstSeen: g.StartsAt, told: told, silenced: "before the restart"}
			continue
		}
		r.groups[key] = &group{key: key, labels: labels, firstSeen: g.StartsAt, lastSent: now, notified: true, told: told,
			sentHash: hashOf(members, map[string]bool{}, now)}
	}
}

// kept is the group an alert stays in although the configuration would group it otherwise now.
type kept struct {
	key    string
	labels map[string]string
}

// groupOf is the group key, labels and initial wait for an alert: those of the configuration, or, for an
// alert of a group people were told of before the grouping changed, that group's (keep).
func (r *Router) groupOf(labels map[string]string) (string, map[string]string, time.Duration) {
	key, gl, wait := r.groupBy(labels)
	if len(r.keeps) > 0 {
		if k, ok := r.keeps[Fingerprint(labels)]; ok {
			return k.key, maps.Clone(k.labels), wait
		}
	}
	return key, gl, wait
}

// keep holds an alert in the group with this key and these labels, where the configuration would put it in
// another: a group that people were told of, or that a silence or another alert kept from them, stays the
// alert it is until it ends, with its acknowledgement, its silence and its record, when routing.group_by or
// the routes change (an upgrade that adds machine to the default group_by among them). Alerts that begin
// afterwards are grouped as the configuration says. r.mu is held.
func (r *Router) keep(labels map[string]string, key string, groupLabels map[string]string) {
	fp := Fingerprint(labels)
	if now, _, _ := r.groupBy(labels); now == key || key == "" {
		delete(r.keeps, fp)
		return
	}
	r.keeps[fp] = kept{key: key, labels: maps.Clone(groupLabels)}
}

// groupBy is the group key, labels and initial wait the configuration gives an alert.
func (r *Router) groupBy(labels map[string]string) (string, map[string]string, time.Duration) {
	by, route := r.cfg.GroupBy, -1
	wait := r.cfg.GroupWait
	for i, rt := range r.cfg.Routes {
		if rt.Match.match(labels) {
			// A wait-only route joins the existing group, so changing its timer preserves its incident ID.
			if len(rt.GroupBy) > 0 || rt.GroupWait == nil {
				route = i
			}
			if len(rt.GroupBy) > 0 {
				by = rt.GroupBy
			}
			if rt.GroupWait != nil {
				wait = *rt.GroupWait
			}
			break
		}
	}
	if !slices.Contains(by, SenderLabel) { // a sender's alerts are grouped apart; the rule engine's carry none
		by = append(slices.Clone(by), SenderLabel)
	}
	gl := map[string]string{}
	parts := make([]string, 0, len(by))
	for _, k := range slices.Sorted(slices.Values(by)) {
		if v, ok := labels[k]; ok {
			gl[k] = v
			parts = append(parts, fmt.Sprintf("%s=%q", k, v))
		}
	}
	prefix := "{}"
	if route >= 0 {
		prefix = fmt.Sprintf("{}/{route=%d}", route)
	}
	return prefix + ":{" + strings.Join(parts, ",") + "}", gl, wait
}

// mutedBy says what mutes a firing alert: the active silences that cover it, by id, and the firing alert
// that inhibits it, nil for none.
// An alert inhibits only when it is the rule engine's or comes from the same sender as the alert it would
// mute: muting is the deployment's own rules' business, and a sender may mute only what it sent itself.
// Of two alerts that are each a rule's source and target, neither mutes the other: people would hear of
// none.
func (r *Router) mutedBy(a *alert, firing []*alert, silences []store.SilenceRecord) (silencedBy []string, inhibitedBy *alert) {
	for _, s := range silences {
		if s.Covers(a.labels) {
			silencedBy = append(silencedBy, s.ID)
		}
	}
	for _, in := range r.cfg.Inhibit {
		if !in.Target.Matches(a.labels) {
			continue
		}
		both := in.Source.Matches(a.labels)
		for _, src := range firing {
			if src.fp == a.fp || !in.Source.Matches(src.labels) || both && in.Target.Matches(src.labels) {
				continue
			}
			if s := src.labels[SenderLabel]; s != "" && s != a.labels[SenderLabel] {
				continue
			}
			same := true
			for _, k := range in.Equal {
				if src.labels[k] != a.labels[k] {
					same = false
					break
				}
			}
			if same && (inhibitedBy == nil || src.fp < inhibitedBy.fp) { // the same one each time
				inhibitedBy = src
			}
		}
	}
	return silencedBy, inhibitedBy
}

func hashOf(members []*alert, muted map[string]bool, now time.Time) string {
	parts := make([]string, 0, len(members))
	for _, a := range members {
		st := "resolved"
		if now.Before(a.endsAt) && !muted[a.fp] {
			st = "firing"
		}
		parts = append(parts, a.fp+":"+st)
	}
	sort.Strings(parts)
	h := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(h[:8])
}

// Flush sends the groups that are due. Run calls it every few seconds.
func (r *Router) Flush(ctx context.Context) {
	now := r.now()
	silences := r.activeSilences(now)
	type send struct {
		g    *group
		hook alertmanager.Webhook
		hash string
		done bool                 // resolved: forget the group once delivered
		by   *store.SilenceRecord // nobody is told: the silence that covers it
		// inhibited: nobody is told, since other alerts inhibit what fires in it (and silences the rest)
		inhibited bool
		mark      bool // of a group people were told of: only what inhibits it is news
	}
	var due []send

	r.mu.Lock()
	var firing []*alert
	for _, a := range r.alerts {
		if now.Before(a.endsAt) {
			firing = append(firing, a)
		}
	}
	muted := map[string]bool{}
	inhibits, silenced := map[string]*alert{}, map[string][]string{}
	for _, a := range firing {
		ids, by := r.mutedBy(a, firing, silences)
		if len(ids) > 0 {
			silenced[a.fp] = ids
		}
		if by != nil {
			inhibits[a.fp] = by
		}
		if len(ids) > 0 || by != nil || r.cfg.Maintenance != nil && a.labels["service"] != "" && r.cfg.Maintenance(a.labels["service"], now) {
			muted[a.fp] = true
		}
	}
	r.inhibits, r.silenced = inhibits, silenced
	type groupMembers struct {
		alerts []*alert
		wait   time.Duration
		live   bool
		still  time.Duration // the wait of the muted ones
		urgent bool          // one that does not wait fires, and people were not told of it
	}
	members := map[string]groupMembers{}
	for _, a := range r.alerts {
		key, labels, wait := r.groupOf(a.labels)
		if a.wait != nil && *a.wait < wait {
			wait = *a.wait
		}
		if r.groups[key] == nil {
			r.groups[key] = &group{key: key, labels: labels, firstSeen: now}
		}
		m := members[key]
		m.alerts = append(m.alerts, a)
		switch {
		case !now.Before(a.endsAt):
		case muted[a.fp]:
			if m.still == 0 || wait < m.still {
				m.still = wait
			}
		default:
			if !m.live || wait < m.wait {
				m.wait = wait
			}
			m.live = true
			if a.wait != nil && *a.wait == 0 && !r.groups[key].told[a.fp] {
				m.urgent = true
			}
		}
		members[key] = m
	}
	for key, g := range r.groups {
		m := members[key]
		ms := m.alerts
		sort.Slice(ms, func(i, j int) bool { return ms[i].fp < ms[j].fp })
		h := hashOf(ms, muted, now)
		switch {
		case now.Before(g.retryAt):
			continue
		case m.live && !g.notified && now.Sub(g.firstSeen) < m.wait:
			continue // wait for more alerts of the group
		case m.live && g.notified && g.inhibited != "":
			// what inhibited all of it is over: the bridge takes the mark off, and news of it follows as ever
			due = append(due, send{g: g, hook: r.webhook(g, ms, muted, now, "firing"), hash: "", inhibited: true, mark: true})
		case m.live && (!g.notified || (h != g.sentHash && (m.urgent || now.Sub(g.lastSent) >= r.cfg.GroupInterval))):
			due = append(due, send{g: g, hook: r.webhook(g, ms, muted, now, "firing"), hash: h})
		case !m.live && g.notified && !anyFiring(ms, now):
			due = append(due, send{g: g, hook: r.webhook(g, ms, muted, now, "resolved"), hash: h, done: true})
		case !m.live && g.notified:
			// people were told of it, and other alerts inhibit all that still fires in it: the bridge marks it
			if key := inhibitedKey(ms, muted, inhibits, now); key != g.inhibited {
				due = append(due, send{g: g, hook: r.webhook(g, ms, nil, now, "firing"), hash: key, inhibited: true, mark: true})
			}
		case !m.live && !g.notified && !anyFiring(ms, now):
			if g.silenced != "" {
				due = append(due, send{g: g, hook: r.webhook(g, ms, nil, now, "resolved"), hash: h, done: true, by: &store.SilenceRecord{}})
				continue
			}
			r.forget(g, ms) // fired and resolved (or stayed muted) before it was ever sent
		case !m.live && !g.notified && now.Sub(g.firstSeen) >= m.still:
			if by := covering(ms, silences, now); by != nil {
				if key := by.ID + ":" + hashOf(ms, nil, now); key != g.silenced {
					due = append(due, send{g: g, hook: r.webhook(g, ms, nil, now, "firing"), hash: key, by: by})
				}
			} else if key := inhibitedKey(ms, muted, inhibits, now); key != "" && key != g.silenced {
				due = append(due, send{g: g, hook: r.webhook(g, ms, nil, now, "firing"), hash: key, by: &store.SilenceRecord{}, inhibited: true})
			}
		}
	}
	r.mu.Unlock()

	for _, d := range due {
		var err error
		if d.inhibited {
			err = r.sink.HandleInhibited(ctx, d.hook)
		} else if d.by != nil {
			err = r.sink.HandleSilenced(ctx, d.hook, *d.by)
		} else {
			err = r.sink.HandleWebhook(ctx, d.hook)
		}
		r.mu.Lock()
		if err != nil {
			d.g.retryAt = now.Add(retryAfter)
			r.log.Error("delivering an alert group failed", "group", d.g.key, "err", err)
		} else if d.mark {
			d.g.inhibited = d.hash
		} else {
			if d.by != nil {
				d.g.silenced = d.hash
			} else {
				d.g.lastSent, d.g.sentHash, d.g.notified, d.g.inhibited = now, d.hash, true, ""
			}
			d.g.told = make(map[string]bool, len(d.hook.Alerts))
			told := make([]string, 0, len(d.hook.Alerts))
			for _, a := range d.hook.Alerts {
				d.g.told[a.Fingerprint] = a.Status == "firing"
				told = append(told, a.Fingerprint)
			}
			r.notWaiting(told)
			if d.done {
				r.forget(d.g, members[d.g.key].alerts)
			}
		}
		r.mu.Unlock()
	}
}

// covering is the silence that covers every firing alert of ms and ends last; nil when none covers all.
func covering(ms []*alert, silences []store.SilenceRecord, now time.Time) *store.SilenceRecord {
	var out *store.SilenceRecord
	for _, s := range silences {
		if out != nil && !s.EndsAt.After(out.EndsAt) {
			continue
		}
		if !slices.ContainsFunc(ms, func(a *alert) bool { return now.Before(a.endsAt) && !s.Covers(a.labels) }) {
			out = &s
		}
	}
	return out
}

// inhibitedKey says which alerts inhibit the firing alerts of ms, for a group nobody is told of: empty
// unless every firing one is muted, and another alert inhibits at least one of them.
func inhibitedKey(ms []*alert, muted map[string]bool, inhibits map[string]*alert, now time.Time) string {
	var parts []string
	for _, a := range ms {
		if !now.Before(a.endsAt) {
			continue
		}
		if !muted[a.fp] {
			return ""
		}
		if by := inhibits[a.fp]; by != nil {
			parts = append(parts, a.fp+"<"+by.fp)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	sort.Strings(parts)
	return "inhibited:" + strings.Join(parts, ",")
}

func anyFiring(ms []*alert, now time.Time) bool {
	for _, a := range ms {
		if now.Before(a.endsAt) {
			return true
		}
	}
	return false
}

// forget drops a group and its resolved alerts (with r.mu held).
func (r *Router) forget(g *group, ms []*alert) {
	now := r.now()
	var ended []string
	for _, a := range ms {
		if !now.Before(a.endsAt) {
			ended = append(ended, a.fp)
		}
	}
	r.notWaiting(ended)
	for _, fp := range ended {
		delete(r.alerts, fp)
		delete(r.keeps, fp)
	}
	delete(r.groups, g.key)
	maps.DeleteFunc(r.keeps, func(_ string, k kept) bool { return k.key == g.key })
}

// webhook builds the payload Alertmanager would have sent: the firing alerts that are not muted, or,
// for a resolved group, its alerts as resolved. What the group has in common is what its firing alerts
// have (for a resolved group, those firing when it was last told of): an alert that ended does not
// describe it, so that a warning a critical alert took the place of leaves the group critical.
func (r *Router) webhook(g *group, ms []*alert, muted map[string]bool, now time.Time, status string) alertmanager.Webhook {
	w := alertmanager.Webhook{Version: "4", GroupKey: g.key, Status: status, Receiver: "beacon", GroupLabels: maps.Clone(g.labels)}
	for _, a := range ms {
		st := "resolved"
		if by := r.inhibits[a.fp]; by != nil && now.Before(a.endsAt) {
			key, _, _ := r.groupOf(by.labels)
			w.Inhibited = append(w.Inhibited, alertmanager.Inhibited{Alert: asAlert(a, "firing"), By: asAlert(by, "firing"), ByGroup: key})
		}
		if now.Before(a.endsAt) {
			if muted[a.fp] {
				continue
			}
			st = "firing"
		}
		if status == "firing" && st == "resolved" && !g.notified {
			continue
		}
		w.Alerts = append(w.Alerts, asAlert(a, st))
	}
	of := slices.DeleteFunc(slices.Clone(w.Alerts), func(a alertmanager.Alert) bool {
		if status == "firing" {
			return a.Status != "firing"
		}
		return !g.told[a.Fingerprint]
	})
	if len(of) == 0 {
		of = w.Alerts
	}
	w.CommonLabels = common(of, func(a alertmanager.Alert) map[string]string { return a.Labels })
	w.CommonAnnotations = common(of, func(a alertmanager.Alert) map[string]string { return a.Annotations })
	return w
}

func asAlert(a *alert, status string) alertmanager.Alert {
	return alertmanager.Alert{Status: status, Labels: a.labels, Annotations: a.annotations, StartsAt: a.startsAt,
		EndsAt: a.endsAt, GeneratorURL: a.generatorURL, Fingerprint: a.fp}
}

func common(as []alertmanager.Alert, get func(alertmanager.Alert) map[string]string) map[string]string {
	if len(as) == 0 {
		return map[string]string{}
	}
	out := maps.Clone(get(as[0]))
	for _, a := range as[1:] {
		m := get(a)
		for k, v := range out {
			if m[k] != v {
				delete(out, k)
			}
		}
	}
	return out
}

// Run flushes every five seconds until ctx ends, and at once when an alert that does not wait comes in
// (Postable.GroupWait), as the lead does, and forgets what it held then: the next leader has it from the
// store.
func (r *Router) Run(ctx context.Context) {
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.leads = false
		clear(r.alerts)
		clear(r.groups)
		clear(r.keeps)
	}()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.Flush(ctx)
		case <-r.kick:
			r.Flush(ctx)
		}
	}
}

// Alerts are the firing alerts the router holds, each with what mutes it as the last Flush found it, by
// fingerprint: for the preview of a silence, and the count of what one covers.
func (r *Router) Alerts() []alertmanager.AlertStatus {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []alertmanager.AlertStatus{}
	for _, a := range r.alerts {
		if !now.Before(a.endsAt) {
			continue
		}
		key, _, _ := r.groupOf(a.labels)
		st := alertmanager.AlertStatus{Alert: asAlert(a, "firing"), GroupKey: key, State: "active", SilencedBy: []string{}, InhibitedBy: []string{}}
		if ids := r.silenced[a.fp]; len(ids) > 0 {
			st.SilencedBy, st.State = slices.Clone(ids), "suppressed"
		}
		if by := r.inhibits[a.fp]; by != nil {
			st.InhibitedBy, st.State = []string{by.fp}, "suppressed"
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Fingerprint < out[j].Fingerprint })
	return out
}

// Firing is the number of firing alerts the router holds (for metrics).
func (r *Router) Firing() int {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, a := range r.alerts {
		if now.Before(a.endsAt) {
			n++
		}
	}
	return n
}

// ---- Silences (the bridge's Silencer)

// activeSilences are the silences that mute at now; one that only records never does.
func (r *Router) activeSilences(now time.Time) []store.SilenceRecord {
	var out []store.SilenceRecord
	for _, s := range r.store.SilenceRecords() {
		if !s.RecordOnly && !now.Before(s.StartsAt) && now.Before(s.EndsAt) {
			out = append(out, s)
		}
	}
	return out
}

// CreateSilence silences alerts whose labels equal all of labels, from start to end, for createdBy, who is of
// a kind (person or agent). untilResolved is the id of the alert group that ends it by ending, "" for none: the
// bridge ends it then (ExpireSilence), and end is the latest it lasts.
func (r *Router) CreateSilence(_ context.Context, labels map[string]string, start, end time.Time, createdBy, kind, comment, untilResolved string) (string, error) {
	return r.keepSilence(labels, store.SilenceRecord{StartsAt: start, EndsAt: end, CreatedBy: createdBy, Kind: kind, Comment: comment, UntilResolved: untilResolved})
}

// RecordSilence records a silence that mutes nothing. It is listed and can be ended like any other, but what
// it matches still reaches people.
func (r *Router) RecordSilence(_ context.Context, labels map[string]string, start, end time.Time, createdBy, comment, untilResolved string) (string, error) {
	return r.keepSilence(labels, store.SilenceRecord{StartsAt: start, EndsAt: end, CreatedBy: createdBy, Comment: comment, RecordOnly: true, UntilResolved: untilResolved})
}

// SilenceMatching silences the alerts that match all of matchers, from start to end (store.SilenceNoEnd for
// one that lasts until somebody ends it), for createdBy of a kind; with recordOnly it is listed and mutes
// nothing. A set that matches an alert without labels is refused, as Alertmanager refuses it: it would
// cover alerts by nothing they carry.
func (r *Router) SilenceMatching(_ context.Context, matchers matcher.Set, start, end time.Time, createdBy, kind, comment string, recordOnly bool) (string, error) {
	if len(matchers) == 0 || matchers.MatchesEmpty() {
		return "", ErrMatchesAll
	}
	s := store.SilenceRecord{StartsAt: start, EndsAt: end, CreatedBy: createdBy, Kind: kind, Comment: comment, RecordOnly: recordOnly}
	if recordOnly {
		s.Kind = ""
	}
	for _, m := range matchers {
		s.Matchers = append(s.Matchers, store.Matcher{Name: m.Name, Value: m.Value, IsRegex: m.IsRegex(), IsEqual: m.IsEqual()})
	}
	return r.putSilence(s)
}

// ErrMatchesAll refuses a silence whose matchers all match the empty value.
var ErrMatchesAll = errors.New("a silence needs a matcher that does not match the empty value, such as alertname=\"ServiceDown\"")

func (r *Router) keepSilence(labels map[string]string, s store.SilenceRecord) (string, error) {
	if len(labels) == 0 {
		return "", errors.New("a silence needs at least one label")
	}
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		s.Matchers = append(s.Matchers, store.Matcher{Name: k, Value: labels[k], IsEqual: true})
	}
	return r.putSilence(s)
}

func (r *Router) putSilence(s store.SilenceRecord) (string, error) {
	if !s.EndsAt.After(s.StartsAt) {
		return "", errors.New("a silence must end after it starts")
	}
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	s.ID = hex.EncodeToString(raw)
	return s.ID, r.store.PutSilence(s)
}

// ExpireSilence ends a silence now.
func (r *Router) ExpireSilence(_ context.Context, id string) error {
	now := r.now()
	for _, s := range r.store.SilenceRecords() {
		if s.ID != id {
			continue
		}
		if !now.Before(s.EndsAt) {
			return errors.New("the silence has ended already")
		}
		if now.Before(s.StartsAt) {
			s.StartsAt = now
		}
		s.EndsAt = now
		return r.store.PutSilence(s)
	}
	return store.ErrNotFound
}

// Silences lists the silences in Alertmanager's form.
func (r *Router) Silences(context.Context) ([]alertmanager.Silence, error) {
	now := r.now()
	var out []alertmanager.Silence
	for _, s := range r.store.SilenceRecords() {
		x := alertmanager.Silence{ID: s.ID, StartsAt: s.StartsAt, EndsAt: s.EndsAt, CreatedBy: s.CreatedBy, Comment: s.Comment, UntilResolved: s.UntilResolved,
			UntilEnded: s.Endless(), RecordOnly: s.RecordOnly}
		for _, m := range s.Matchers {
			x.Matchers = append(x.Matchers, alertmanager.Matcher{Name: m.Name, Value: m.Value, IsRegex: m.IsRegex, IsEqual: m.IsEqual})
		}
		switch {
		case now.Before(s.StartsAt):
			x.Status.State = "pending"
		case now.Before(s.EndsAt):
			x.Status.State = "active"
		default:
			x.Status.State = "expired"
		}
		out = append(out, x)
	}
	return out, nil
}
