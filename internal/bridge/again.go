package bridge

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

// People are told of a firing group again when its severity rises, when another alert begins to fire in
// it and when a silence or an acknowledgement that held them ends. An acknowledgement holds for the severity it was made at and
// for the alerts that fired then, and one that a silence made only while the silence does.

const (
	keepRises = 20
	keepJoins = 20
	nameJoins = 3 // of the alerts that join at once, those told by name
)

// urgency orders severities: the most urgent is the lowest, and one the bridge does not know the least.
func urgency(severity string) int {
	if i := slices.Index(config.Severities, severity); i >= 0 {
		return i
	}
	return len(config.Severities)
}

// severityOf is the severity of a delivered group: the most urgent of the alerts firing in it. A
// resolved group has the one it was last told of (was), unless its alerts still agree on one.
func severityOf(w alertmanager.Webhook, was string) string {
	sev := ""
	for _, a := range w.Alerts {
		if s := a.Labels["severity"]; a.Status == "firing" && slices.Contains(config.Severities, s) && (sev == "" || urgency(s) < urgency(sev)) {
			sev = s
		}
	}
	for _, s := range []string{sev, w.CommonLabels["severity"], was} {
		if slices.Contains(config.Severities, s) {
			return s
		}
	}
	return "warning"
}

// news is what a delivery of a firing group changed that people are told of.
type news struct {
	was   string        // the severity before
	rose  bool          // it is more urgent now
	added []store.Alert // the alerts that fire now and did not
}

// newsOf compares a group as it was delivered with the severity it had and the alerts that fired in it
// (firingNow). An alert that only changed its severity is not a new one.
func newsOf(g *store.Group, was string, fired map[string]bool) news {
	n := news{was: was, rose: urgency(g.Severity) < urgency(was)}
	for _, a := range g.Alerts {
		if a.Status == "firing" && !fired[sameAlert(a)] {
			n.added = append(n.added, a)
		}
	}
	return n
}

func firingNow(g *store.Group) map[string]bool {
	out := map[string]bool{}
	for _, a := range g.Alerts {
		if a.Status == "firing" {
			out[sameAlert(a)] = true
		}
	}
	return out
}

// sameAlert identifies an alert whatever its severity.
func sameAlert(a store.Alert) string {
	if len(a.Labels) == 0 {
		return a.Fingerprint
	}
	labels := maps.Clone(a.Labels)
	delete(labels, "severity")
	return router.Fingerprint(labels)
}

// keepNews writes on the group what its record and the notices say of the news.
func (b *Bridge) keepNews(g *store.Group, n news) {
	now := b.now()
	if n.rose {
		g.Rises = append(g.Rises, store.Rise{At: now, From: n.was, To: g.Severity})
		g.Rises = g.Rises[max(0, len(g.Rises)-keepRises):]
	}
	if len(n.added) > 0 {
		j := store.Join{At: now, Count: len(n.added)}
		for _, a := range n.added[:min(len(n.added), nameJoins)] {
			j.Alerts = append(j.Alerts, cleanLine(b.alertTitle(g, a)))
		}
		g.Joins = append(g.Joins, j)
		g.Joins = g.Joins[max(0, len(g.Joins)-keepJoins):]
	}
}

// tellNews ends what held people back from a firing group before the news, and tells them unless one of
// them has it as it is now. It reports whether they were told. The router brings news of a group once in
// each group_interval at the most.
func (b *Bridge) tellNews(g *store.Group, n news) bool {
	b.keepNews(g, n)
	left := b.leftSilence(g)
	if !n.rose && len(n.added) == 0 && !left {
		return false
	}
	now := b.now()
	if g.Silence.Pauses(now) && b.coveredBy(g, g.Silence.ID) {
		return false // the end of the silence tells people, with what the alert is then
	}
	held := g.Ack.StopsEscalation() || g.Silence.Pauses(now)
	if !b.unheld(g, n) {
		return false
	}
	switch {
	case n.rose:
		b.severityRaised(g, n.was)
	case len(n.added) > 0:
		b.alertAdded(g)
	default:
		b.silenceEnded(g)
	}
	from := g.EscalatesFrom
	if from.IsZero() {
		from = g.NotifiedAt
	}
	b.tellAgain(g)
	if !held && !n.rose { // nobody has taken it on: alerts that keep joining must not put the phone off
		g.EscalatesFrom = from
	}
	return true
}

// leftSilence reports whether the group's silence, though it lasts, does not cover every alert that fires
// in it now. A token's, which holds nobody back, is taken off at once.
func (b *Bridge) leftSilence(g *store.Group) bool {
	if g.Silence == nil || !slices.ContainsFunc(b.d.Store.SilenceRecords(), func(s store.SilenceRecord) bool { return s.ID == g.Silence.ID && !coversAll(s, g) }) {
		return false
	}
	if store.PausesPeople(g.Silence.Kind) {
		return true
	}
	b.dropSilenceAck(g)
	g.Silence = nil
	return false
}

// unheld takes a silence that covers the group no longer off it, and an acknowledgement of a lower
// severity (one that names none was made at the one before) or of fewer alerts. It reports whether nobody
// has the alert then.
func (b *Bridge) unheld(g *store.Group, n news) bool {
	if g.Silence != nil && store.PausesPeople(g.Silence.Kind) {
		b.dropSilenceAck(g)
		g.Silence = nil
	}
	if g.Ack != nil {
		at := g.Ack.Severity
		if at == "" {
			at = n.was
		}
		if urgency(at) > urgency(g.Severity) || len(n.added) > 0 {
			rememberAck(g, *g.Ack)
			g.Ack = nil
		}
	}
	return !g.Ack.StopsEscalation()
}

// HandleSilenced takes a group that a silence keeps from people (router.Sink): it is listed as firing and
// silenced, and its end is recorded, without telling anyone.
func (b *Bridge) HandleSilenced(ctx context.Context, w alertmanager.Webhook, by store.SilenceRecord) error {
	if w.CommonLabels["severity"] == "none" {
		return nil
	}
	id := GroupID(w.GroupKey)
	run := b.exerciseOrigin(ctx, id, w)
	b.mu.Lock()
	defer b.mu.Unlock()
	g, exists := b.d.Store.Group(id)
	wasFiring := exists && g.Firing()
	if w.Status == "resolved" {
		if !wasFiring || !g.Quiet {
			return nil
		}
		b.endSilencesOf(ctx, &g)
		b.describe(&g, w)
		g.Status, g.ResolvedAt = "resolved", b.now()
		return b.keep(g, b.outcome(g, b.now(), time.Time{}))
	}
	if wasFiring && !g.Quiet {
		return nil // people were told of it before the silence
	}
	if !wasFiring && by.UntilResolved == id { // the alert resolved, and the silence could not be ended then
		return b.endWithAlert(ctx, id) // the router delivers the group next, as a new one
	}
	var previous *store.IncidentOutcome
	if exists && !wasFiring {
		now := b.now()
		previous = b.archiveOutcome(g, now, now.Add(-time.Nanosecond))
	}
	was, fired := g.Severity, firingNow(&g)
	starts := b.describe(&g, w)
	g.Status = "firing"
	if !wasFiring {
		b.open(&g, run, starts, w.TruncatedAlerts)
		g.Quiet, g.Channel = true, "none"
	} else {
		n := newsOf(&g, was, fired)
		b.keepNews(&g, n)
		if len(n.added) > 0 && g.Ack != nil && g.Ack.Silence == "" { // it was not of these
			rememberAck(&g, *g.Ack)
			g.Ack = nil
		}
	}
	if g.Silence == nil || g.Silence.ID != by.ID {
		if g.Ack != nil && g.Silence != nil && g.Ack.Silence == g.Silence.ID {
			g.Ack.Silence = by.ID
		}
		g.Silence = groupSilence(by)
	}
	return b.keep(g, previous)
}

// HandleInhibited takes a group of which nobody is told, since other firing alerts inhibit all that fires in
// it (router.Sink): it is listed as firing and inhibited, with the alerts that inhibit it, and nobody is
// notified. When those end, the router delivers it as a new alert (HandleWebhook), and its own end comes by
// HandleSilenced. Of a group people were told of before, it only marks what inhibits it now, or nothing any more.
func (b *Bridge) HandleInhibited(ctx context.Context, w alertmanager.Webhook) error {
	if w.CommonLabels["severity"] == "none" || w.Status != "firing" {
		return nil
	}
	id := GroupID(w.GroupKey)
	run := b.exerciseOrigin(ctx, id, w)
	b.mu.Lock()
	defer b.mu.Unlock()
	g, exists := b.d.Store.Group(id)
	wasFiring := exists && g.Firing()
	if wasFiring && !g.Quiet { // people were told of it
		was := g.Inhibited
		g.Inhibited = inhibitedOf(w)
		if slices.EqualFunc(was, g.Inhibited, func(a, b store.Inhibited) bool { return a.Fingerprint == b.Fingerprint && a.By == b.By }) {
			return nil
		}
		return b.keep(g, nil)
	}
	if len(w.Inhibited) == 0 {
		return nil
	}
	var previous *store.IncidentOutcome
	if exists && !wasFiring {
		now := b.now()
		previous = b.archiveOutcome(g, now, now.Add(-time.Nanosecond))
	}
	was, fired := g.Severity, firingNow(&g)
	starts := b.describe(&g, w)
	g.Status = "firing"
	if !wasFiring {
		b.open(&g, run, starts, w.TruncatedAlerts)
		g.Quiet, g.Channel = true, "none"
	} else {
		b.keepNews(&g, newsOf(&g, was, fired))
	}
	return b.keep(g, previous)
}

// inhibitedOf are the alerts of a delivered group that other alerts inhibit.
func inhibitedOf(w alertmanager.Webhook) []store.Inhibited {
	var out []store.Inhibited
	for _, in := range w.Inhibited {
		x := store.Inhibited{Fingerprint: in.Alert.Fingerprint, Labels: in.Alert.Labels, StartsAt: in.Alert.StartsAt, By: in.By.Fingerprint, ByLabels: in.By.Labels}
		if in.ByGroup != "" {
			x.ByGroup = GroupID(in.ByGroup)
		}
		out = append(out, x)
	}
	return out
}

// allInhibited reports whether other alerts inhibit every alert that fires in the group, as the router last said.
func allInhibited(g *store.Group) bool {
	if len(g.Inhibited) == 0 {
		return false
	}
	for _, a := range g.Alerts {
		if a.Status == "firing" && !slices.ContainsFunc(g.Inhibited, func(in store.Inhibited) bool { return in.Fingerprint == a.Fingerprint }) {
			return false
		}
	}
	return true
}

// groupSilence is a silence that mutes, as a group it covers names it.
func groupSilence(s store.SilenceRecord) *store.Silence {
	return &store.Silence{ID: s.ID, By: s.CreatedBy, Until: s.EndsAt, UntilResolved: s.UntilResolved != "", Kind: cmp.Or(s.Kind, "person")}
}

// describe writes on a group what was delivered of it, and returns when the first of its firing alerts
// started.
func (b *Bridge) describe(g *store.Group, w alertmanager.Webhook) (starts time.Time) {
	g.ID, g.Key, g.Severity = GroupID(w.GroupKey), w.GroupKey, severityOf(w, g.Severity)
	g.Labels, g.Common, g.Annotations = w.GroupLabels, w.CommonLabels, w.CommonAnnotations
	g.Alerts, g.Inhibited = g.Alerts[:0], inhibitedOf(w)
	for _, a := range w.Alerts {
		g.Alerts = append(g.Alerts, store.Alert{Fingerprint: a.Fingerprint, Status: a.Status, Labels: a.Labels, Annotations: a.Annotations, StartsAt: a.StartsAt, GeneratorURL: a.GeneratorURL})
		if a.Status == "firing" && (starts.IsZero() || a.StartsAt.Before(starts)) {
			starts = a.StartsAt
		}
	}
	return starts
}

// open begins a new episode of a group.
func (b *Bridge) open(g *store.Group, exerciseRun string, starts time.Time, truncated int) {
	g.OpeningSeverity = g.Severity
	g.Origin, g.ExerciseRun = "", exerciseRun
	if exerciseRun != "" {
		g.Origin = store.ExerciseOrigin
	}
	g.Ack, g.Silence, g.Notes, g.Agents = nil, nil, nil, nil
	g.ProbeRuns, g.PassingCheck, g.PriorAcks, g.Notifications = nil, nil, nil, nil
	g.Telling, g.Rises, g.Joins, g.Quiet = "", nil, nil, false
	g.Repeats, g.RepeatedAt = 0, time.Time{}
	g.EscalatesFrom = time.Time{}
	g.Episode, g.Participation = newDelivery(), nil
	g.HumanAcknowledgement = nil
	g.MonitorMachines = b.incidentMonitorMachines(g, truncated)
	g.NotifiedAt, g.Buzzed, g.Pushed, g.Barked, g.ReceiptAt, g.ResolvedAt = time.Time{}, time.Time{}, time.Time{}, time.Time{}, time.Time{}, time.Time{}
	g.ChannelAt = time.Time{}
	g.Receipt, g.MessageID, g.CardHash, g.Channel, g.ChatRouteID = "", "", "", "", ""
	g.ReceiptRouteID, g.ReceiptExpiresAt = "", time.Time{}
	g.PushoverCancelID, g.PushoverCancelStatus = "", ""
	g.Cards = nil
	g.StartsAt = starts
	g.Opened = b.now()
	if g.StartsAt.IsZero() {
		g.StartsAt = g.Opened
	}
}

// silenceOver reports whether the group's silence has ended: its time has passed, or its record says
// that it was ended before (records are the silences kept).
func silenceOver(g *store.Group, records []store.SilenceRecord, now time.Time) bool {
	if g.Silence == nil {
		return false
	}
	if !now.Before(g.Silence.Until) {
		return true
	}
	i := slices.IndexFunc(records, func(s store.SilenceRecord) bool { return s.ID == g.Silence.ID })
	return i >= 0 && !now.Before(records[i].EndsAt)
}

// endSilence takes an ended silence off a firing group, with the acknowledgement it made. Another
// silence that covers the whole group takes its place, and maintenance puts its end off. Otherwise, when
// the silence held people back and nobody has acknowledged the alert, they are told of it again, once. It
// reports whether the group changed. The caller holds b.mu and saves the group.
func (b *Bridge) endSilence(g *store.Group) bool {
	held := store.PausesPeople(g.Silence.Kind)
	if now := b.now(); held && b.InMaintenance(b.service(g), now) {
		if !now.Before(g.Silence.Until) {
			return false
		}
		g.Silence.Until = now
		return true
	}
	if held {
		if next := b.otherSilence(g); next != nil {
			if g.Ack != nil && g.Ack.Silence == g.Silence.ID {
				g.Ack.Silence = next.ID
			}
			g.Silence = groupSilence(*next)
			b.showCard(g)
			return true
		}
	}
	b.dropSilenceAck(g)
	g.Silence = nil
	if !held || g.Quiet || g.Ack.StopsEscalation() { // the router delivers a quiet group next, as a new one
		b.showCard(g)
		return true
	}
	b.silenceEnded(g)
	b.tellAgain(g)
	return true
}

func (b *Bridge) dropSilenceAck(g *store.Group) {
	if g.Ack != nil && g.Ack.Silence != "" && g.Ack.Silence == g.Silence.ID {
		rememberAck(g, *g.Ack)
		g.Ack = nil
	}
}

// showCard has the cards show what g is now, if g has any or is about to.
func (b *Bridge) showCard(g *store.Group) {
	b.drawAgain(g)
	if b.patchAllowed(g, false) {
		b.drawCard(g)
	}
}

// drawAgain has a card of g that was made before and is being sent drawn once more after it.
func (b *Bridge) drawAgain(g *store.Group) {
	if d := b.lanes.sending(laneApp); d != nil && d.group == g.ID {
		d.again = true
	}
}

// otherSilence is the silence that mutes, other than the group's own, that covers all of the group now and
// ends last; nil when none does.
func (b *Bridge) otherSilence(g *store.Group) *store.SilenceRecord {
	now := b.now()
	var out *store.SilenceRecord
	for _, s := range b.d.Store.SilenceRecords() {
		if s.ID == g.Silence.ID || s.RecordOnly || now.Before(s.StartsAt) || !now.Before(s.EndsAt) || !coversAll(s, g) {
			continue
		}
		if out == nil || s.EndsAt.After(out.EndsAt) {
			out = &s
		}
	}
	return out
}

func (b *Bridge) coveredBy(g *store.Group, silence string) bool {
	return slices.ContainsFunc(b.d.Store.SilenceRecords(), func(s store.SilenceRecord) bool { return s.ID == silence && coversAll(s, g) })
}

// coversAll reports whether a silence covers every firing alert of the group.
func coversAll(s store.SilenceRecord, g *store.Group) bool {
	seen := false
	for _, a := range g.Alerts {
		if a.Status != "firing" || len(a.Labels) == 0 {
			continue
		}
		if seen = true; !s.Covers(a.Labels) {
			return false
		}
	}
	return seen || s.Covers(g.Common)
}

// tellAgain tells people of a firing group as of a new alert and starts escalation over. The chat's
// earlier message stays the alert's until the new one is accepted (tryChat). A phone that rings for what
// people were told before is not left to wait for its turn again: it rings on for this.
func (b *Bridge) tellAgain(g *store.Group) {
	rang := g.Receipt != "" && pushoverAccepted(g) && g.PushoverCancelStatus == "" || b.onItsWay(g, "pushover") != nil
	channel := g.Channel
	b.restartEscalation(g)
	b.notifyNew(g)
	if g.Channel == "none" {
		g.Channel = channel
	}
	if rang && b.d.Pushover != nil && !pushoverAccepted(g) {
		b.push(g)
	}
}

// restartEscalation starts the clock of escalation over, and cancels an emergency that still rings.
func (b *Bridge) restartEscalation(g *store.Group) {
	b.queuePushoverCancellation(g)
	if g.ChannelAt.IsZero() && (g.Channel == "app" || g.Channel == "webhook") {
		g.ChannelAt = g.NotifiedAt
	}
	g.NotifiedAt, g.Buzzed, g.Pushed, g.Barked, g.Receipt = b.now(), time.Time{}, time.Time{}, time.Time{}, ""
	g.ReceiptAt, g.ReceiptExpiresAt, g.ReceiptRouteID = time.Time{}, time.Time{}, ""
	g.EscalatesFrom = time.Time{}
	for i := range g.Cards {
		g.Cards[i].Buzzed, g.Cards[i].RetryAt = time.Time{}, time.Time{}
	}
}

// chatTold reports whether the chat has a message of what people are told now.
func chatTold(g *store.Group) bool {
	return g.Channel != "none" && (g.Telling == "" || !g.ChannelAt.Before(g.NotifiedAt))
}

// telling says in one line why people are told of a firing group again; empty for a new alert. quote
// makes the names of alerts safe for where the line is shown.
func (b *Bridge) telling(g *store.Group, quote func(string) string) string {
	if !g.Firing() {
		return ""
	}
	added := ""
	if n := len(g.Joins); n > 0 {
		added = b.t("New: %s", b.addedWords(g.Joins[n-1], quote))
	}
	switch g.Telling {
	case EventSeverityRaised:
		if n := len(g.Rises); n > 0 {
			s := b.t("Severity raised from %s to %s", b.severityName(g.Rises[n-1].From), b.severityName(g.Rises[n-1].To))
			if added != "" && g.Joins[len(g.Joins)-1].At.Equal(g.Rises[n-1].At) { // the alert that joined raised it
				s = b.joined(s, added)
			}
			return s
		}
	case EventAlertAdded:
		return added
	case EventSilenceEnded:
		return b.t("Silence ended")
	case EventAckEnded:
		return b.t("Acknowledgement ended")
	case EventReminder:
		return b.t("Still firing")
	}
	return ""
}

func asIs(s string) string { return s }

// addedWords names alerts that joined a group: a, b and c, or how many more there are.
func (b *Bridge) addedWords(j store.Join, quote func(string) string) string {
	list := ""
	for i, name := range j.Alerts {
		if i == 0 {
			list = quote(name)
		} else {
			list = b.t("%s, %s", list, quote(name))
		}
	}
	if more := j.Count - len(j.Alerts); more > 0 {
		list = b.t("%s and %d more", list, more)
	}
	return list
}

// outdateCard queues the change of a card that a newer message took the place of: it says so, and has no
// buttons. The queue of recoveries carries it, with its retries.
func (b *Bridge) outdateCard(g *store.Group, c store.Card) {
	if c.MessageID == "" || c.RouteID == "" {
		return
	}
	card, err := json.Marshal(feishu.NewCard(feishu.Header(b.title(g), feishu.Grey),
		feishu.Markdown(b.startedLine(g)+"\n"+b.t("Open the current alert card to act."))))
	if err != nil {
		return
	}
	b.keepChatRecovery(g, store.ChatRecovery{At: b.now(), Episode: g.Episode, Channel: "app", RouteID: c.RouteID, To: c.To, MessageID: c.MessageID, Card: card})
}
