package channels

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
)

// Delivery: a transition becomes one notice per channel of its monitor (or the default channels), in
// the queue in the database; the leading instance sends what is due every few seconds, each channel by
// itself and in order, and a notice that fails is tried again after a minute, then after growing pauses,
// until a day has passed. A channel that took over from an older setting (older.go) tries for a week, as
// that did, and what is new goes before what is tried again.

const (
	giveUpAfter = 24 * time.Hour
	firstRetry  = time.Minute
	maxRetry    = time.Hour
	lanesAtOnce = 32 // channels that send at the same time
	// maxReminder is the longest pause between two reminders, unless the monitor asks for a longer one.
	maxReminder = 24 * time.Hour
	// afterHold is how soon after an acknowledgement or a silence ends a reminder may follow: the end of
	// a silence is told by a notice of its own, which comes first.
	afterHold = time.Minute
)

// What a channel that took over from an older setting has instead of giveUpAfter and maxRetry.
const (
	olderGiveUpAfter = 7 * 24 * time.Hour
	olderMaxRetry    = 10 * time.Minute
)

// patience is how long a channel's notices are tried, and pause how long after a number of tries the next is.
func patience(c store.NotificationChannel) time.Duration {
	if c.TookOver {
		return olderGiveUpAfter
	}
	return giveUpAfter
}

func pause(c store.NotificationChannel, tries int) time.Duration {
	longest := maxRetry
	if c.TookOver {
		longest = olderMaxRetry
	}
	return min(firstRetry<<min(tries-1, 6), longest)
}

// newFirst has what is tried for the first time go before what is tried again, but for a notice whose alert
// has an earlier one that waits: it stays behind that. It says how many are new.
func newFirst(ns []store.ChannelNotice) ([]store.ChannelNotice, int) {
	var again []store.ChannelNotice
	fresh, behind := make([]store.ChannelNotice, 0, len(ns)), map[string]bool{}
	for _, n := range ns {
		if n.Attempts > 0 || behind[n.Group] {
			behind[n.Group] = true
			again = append(again, n)
		} else {
			fresh = append(fresh, n)
		}
	}
	return append(fresh, again...), len(fresh)
}

// perMinute is how many messages a minute a provider takes from one channel, by the channel's kind.
// DingTalk takes nothing for ten minutes once it had more.
var perMinute = map[string]int{"dingtalk": 20, "wecom": 20, "telegram": 20, "discord": 30, "slack": 60, "feishu": 100}

const perMinuteOther = 90

func most(typ string) int {
	if n := perMinute[typ]; n > 0 {
		return n
	}
	return perMinuteOther
}

// routes are the channels a transition goes to: its monitor's, or the default ones, and those that take
// every monitor's; never a disabled one.
func (s *Service) routes(t bridge.Transition) []store.NotificationChannel {
	var named []string
	m, ok := s.monitor(t)
	if ok {
		named = m.Channels
	}
	var out []store.NotificationChannel
	for _, c := range s.speaking() {
		if c.Every || (len(named) > 0 && slices.Contains(named, c.ID)) || (len(named) == 0 && c.Default) {
			out = append(out, c)
		}
	}
	return out
}

// speaking are the channels that send at all: those not disabled.
func speaking(chs []store.NotificationChannel) []store.NotificationChannel {
	return slices.DeleteFunc(chs, func(c store.NotificationChannel) bool { return c.Disabled })
}

func (s *Service) speaking() []store.NotificationChannel { return speaking(s.d.Store.Channels()) }

// Behind reports whether a channel that took over from an older setting has failed an alert that still
// waits, for which that setting had Beacon not ready.
func (s *Service) Behind() bool {
	older := map[string]bool{}
	for _, c := range s.speaking() {
		if c.TookOver {
			older[c.ID] = true
		}
	}
	return len(older) > 0 && slices.ContainsFunc(s.d.Store.Notices(), func(n store.ChannelNotice) bool { return n.Attempts > 0 && older[n.Channel] })
}

// RouteNames names the channels a service's critical alerts go to: its monitor's, or with "" (or a
// service whose monitor names none) the default ones, and those that take every monitor's.
func (s *Service) RouteNames(service string) []string {
	var names []string
	for _, c := range s.routes(bridge.Transition{Service: service}) {
		if len(c.Severities) == 0 || slices.Contains(c.Severities, "critical") {
			names = append(names, c.Name)
		}
	}
	return names
}

func (s *Service) monitor(t bridge.Transition) (monitor.Monitor, bool) {
	if s.d.Monitors == nil {
		return monitor.Monitor{}, false
	}
	id := t.Monitor
	if id == "" {
		id = t.Service
	}
	for _, m := range s.d.Monitors() {
		if m.ID == id {
			return m, true
		}
	}
	return monitor.Monitor{}, false
}

// message is what channels are told of a transition, in the chat's language.
func (s *Service) message(t bridge.Transition) Message {
	m := Message{Event: t.Event, Subject: t.Title, RaisedBy: t.RaisedBy, Severity: t.Severity, Alert: t.Group, Episode: t.Episode, Monitor: t.Monitor, Service: t.Service,
		Reason: t.Reason, Seen: t.Seen, Expected: t.Expected, URL: t.URL, At: s.d.Now(), Delivery: newID()}
	severity := s.severity(t.Severity)
	switch t.Event {
	case bridge.EventResolved:
		m.Title = i18n.T(s.lang(), "[Resolved] %s", t.Title)
		m.Text = i18n.T(s.lang(), "Resolved after %s.", bridge.Roughly(s.lang(), t.ResolvedAt.Sub(t.StartsAt)))
	case bridge.EventReminder, bridge.EventSilenceEnded, bridge.EventAckEnded:
		m.Title = i18n.T(s.lang(), "[Still firing] %s", t.Title)
		m.Text = i18n.T(s.lang(), "%s since %s.", severity, t.StartsAt.UTC().Format("2006-01-02 15:04 UTC"))
		switch t.Event {
		case bridge.EventSilenceEnded:
			m.Text = i18n.T(s.lang(), "Silence ended") + " · " + m.Text
		case bridge.EventAckEnded:
			m.Text = i18n.T(s.lang(), "Acknowledgement ended") + " · " + m.Text
		}
	default:
		// what fails and where, in words: Critical · HTTP 502, expected 2xx · from Frankfurt, Tokyo; for a
		// group, its monitors failing by name and why: Critical · Shop API: Connection failed, Shop web: …
		m.Title = i18n.T(s.lang(), "[Firing] %s", t.Title)
		m.Text = severity
		switch t.Event {
		case bridge.EventSeverityRaised:
			m.Title, m.Was = i18n.T(s.lang(), "[Severity raised] %s", t.Title), t.Was
			if t.Was != "" {
				m.Text = i18n.T(s.lang(), "%s to %s", s.severity(t.Was), severity)
			}
		case bridge.EventAlertAdded:
			m.Title = i18n.T(s.lang(), "[Alert added] %s", t.Title)
		}
		if t.Added != "" && t.Event != bridge.EventFiring {
			m.Text += " · " + i18n.T(s.lang(), "New: %s", t.Added)
		}
		switch members := s.memberWords(t); {
		case members != "":
			m.Text += " · " + members
		case t.Reason != "":
			m.Text += " · " + monitor.Why(s.lang(), t.Reason, t.Facts)
		}
		if where := s.locationNames(t); where != "" {
			m.Text += " · " + i18n.T(s.lang(), "from %s", where)
		}
	}
	if t.RaisedBy != "" { // first: some services cut the end
		m.Text = s.raisedBy(t.RaisedBy) + " · " + m.Text
	}
	return m
}

func (s *Service) raisedBy(who string) string { return i18n.T(s.lang(), "Raised by %s", who) }

// memberWords are a group's monitors failing in a transition, by name with why in words, or "".
func (s *Service) memberWords(t bridge.Transition) string {
	list, statuses := "", map[string]string{}
	for _, x := range strings.Split(t.MembersHTTP, ", ") {
		id, status, _ := strings.Cut(x, ": ")
		statuses[id] = status
	}
	for _, x := range strings.Split(t.Members, ", ") {
		id, reason, _ := strings.Cut(x, ": ")
		if id == "" {
			continue
		}
		name := id
		if m, ok := s.monitor(bridge.Transition{Monitor: id}); ok && m.Name != "" {
			name = m.Name
		}
		if reason != "" {
			name = i18n.T(s.lang(), "%s: %s", name, monitor.Why(s.lang(), reason, monitor.Facts{Seen: statuses[id]}))
		}
		if list == "" {
			list = name
		} else {
			list = i18n.T(s.lang(), "%s, %s", list, name)
		}
	}
	return list
}

// locationNames are the probe locations failing a transition, by name, comma-separated.
func (s *Service) locationNames(t bridge.Transition) string {
	var locs []string
	for _, id := range strings.Split(t.Locations, ",") {
		if id = strings.TrimSpace(id); id == "" {
			continue
		}
		if s.d.LocationName != nil {
			if name := s.d.LocationName(id); name != "" {
				id = name
			}
		}
		locs = append(locs, id)
	}
	return strings.Join(locs, ", ")
}

// templateData is what a channel's templates say of a transition.
func (s *Service) templateData(t bridge.Transition, m Message) TemplateData {
	d := TemplateData{Monitor: t.Title, Status: statusWord(s.lang(), t.Event), Event: t.Event, Reason: t.Reason, URL: t.URL,
		Severity: s.severity(t.Severity), Title: m.Title}
	if mon, ok := s.monitor(t); ok && mon.Name != "" {
		d.Monitor = mon.Name
	}
	d.Locations = s.locationNames(t)
	at := s.d.Now()
	switch {
	case t.Event == "resolved" && !t.ResolvedAt.IsZero():
		at = t.ResolvedAt
	case t.Event == "firing" && !t.StartsAt.IsZero():
		at = t.StartsAt
	}
	d.Time = at.UTC().Format("2006-01-02 15:04 UTC")
	return d
}

// Prepare is what a transition's channels are to be told, each with its row in the record of notifications;
// the bridge stores it with the alert (Bridge.OnTransition), and then calls Wake.
func (s *Service) Prepare(t bridge.Transition) store.ChannelQueue {
	h := s.heard(t.Group, t.Episode)
	q := s.prepare(t, s.told(t, h), h)
	switch {
	case t.Event == bridge.EventResolved:
		q.Reminders = map[string]store.Reminders{t.Group: {}}
	case len(q.Notices) > 0:
		q.Reminders = map[string]store.Reminders{t.Group: {Last: s.d.Now()}}
	}
	return q
}

// Wake has what waits sent at once.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Notify queues a transition for its channels, on its own.
func (s *Service) Notify(t bridge.Transition) { s.queue(s.Prepare(t)) }

// queue stores what channels are to be told, and says whether anything is.
func (s *Service) queue(q store.ChannelQueue) bool {
	if err := s.d.Store.QueueNotices(q); err != nil {
		s.d.Log.Error("notification channel notices could not be queued", "err", err)
		return false
	}
	if len(q.Notices) > 0 {
		s.Wake()
	}
	return len(q.Notices) > 0
}

// prepare is what channels are to be told of a transition. One that does not take it, by its severities or
// its hours, has a row that says so and nothing to send, and of a reminder not even that. A recovery goes
// to all of them.
func (s *Service) prepare(t bridge.Transition, chs []store.NotificationChannel, h heard) (q store.ChannelQueue) {
	now := s.d.Now()
	msg := s.message(t)
	for _, c := range chs {
		n := store.ChannelNotice{ID: store.NoticeID(now, newID()), Channel: c.ID, Event: t.Event, Group: t.Group, Created: now, NextAt: now}
		if t.Event != bridge.EventResolved {
			if n.LastErr = s.limit(c, t.Severity, now); n.LastErr != "" {
				if t.Event != bridge.EventReminder {
					q.Rows = append(q.Rows, record(n, c, msg, store.NoticeSkipped))
				}
				continue
			}
		}
		m := msg
		if c.TitleTemplate != "" || c.BodyTemplate != "" {
			var err error
			if m, err = apply(msg, c.TitleTemplate, c.BodyTemplate, s.templateData(t, msg)); err != nil {
				s.d.Log.Warn("a notification channel's template failed; its usual words are sent", "channel", c.ID, "err", err)
			}
			if m.Templated && m.RaisedBy != "" { // whatever words the channel has
				m.Text = s.raisedBy(m.RaisedBy) + "\n" + m.Text
			}
		}
		m.First = !h.told[c.ID]
		n.Body, _ = json.Marshal(m)
		q.Notices = append(q.Notices, n)
		q.Rows = append(q.Rows, record(n, c, m, store.NoticeWaiting))
	}
	return q
}

// heard is what an alert's episode has in the record of notifications for its channels.
type heard struct {
	kept   bool                                // it has rows of channels
	told   map[string]bool                     // the channels that were told, or are being told
	last   map[string]store.NotificationRecord // each channel's newest row
	caught map[string]time.Time                // the channels told last because their hours began, and when
}

func (s *Service) heard(alert, episode string) heard {
	h := heard{told: map[string]bool{}, last: map[string]store.NotificationRecord{}, caught: map[string]time.Time{}}
	rows, err := s.d.Store.ChannelNotifications(alert, episode)
	if err != nil {
		s.d.Log.Error("cannot read which channels were told of an alert; it goes to all of its channels", "group", alert, "err", err)
	}
	seen := map[string]int{}
	for _, r := range rows { // the newest first
		h.kept = true
		h.told[r.Channel] = h.told[r.Channel] || r.Result != store.NoticeSkipped
		switch seen[r.Channel]++; {
		case seen[r.Channel] == 1:
			h.last[r.Channel] = r
		case seen[r.Channel] == 2 && notInHours(r) && !notInHours(h.last[r.Channel]):
			h.caught[r.Channel] = h.last[r.Channel].At
		}
	}
	return h
}

// notInHours reports whether a row says that its channel was not told because of its hours.
func notInHours(r store.NotificationRecord) bool {
	return r.Result == store.NoticeSkipped && r.Error == notItsHours
}

// told are the channels that hear of a transition: its routes, or for a recovery those that were told of
// the episode it ends, whatever the monitor names and the channels take since.
func (s *Service) told(t bridge.Transition, h heard) []store.NotificationChannel {
	if t.Event != bridge.EventResolved || !h.kept { // or it fired before Beacon kept the record
		return s.routes(t)
	}
	return slices.DeleteFunc(s.speaking(), func(c store.NotificationChannel) bool { return !h.told[c.ID] })
}

// catchUp tells the channels whose hours have begun of an alert that fires since before them, unless
// they were told of all there was to tell, and reports whether any was told.
func (s *Service) catchUp(t bridge.Transition) bool {
	now := s.d.Now()
	chs := slices.DeleteFunc(s.routes(t), func(c store.NotificationChannel) bool { return len(c.Hours) == 0 || s.limit(c, t.Severity, now) != "" })
	if len(chs) == 0 {
		return false
	}
	h := s.heard(t.Group, t.Episode)
	queued := false
	for _, c := range chs {
		if last := h.last[c.ID]; notInHours(last) {
			t.Event = last.Event
			if !h.told[c.ID] {
				t.Event = bridge.EventFiring
			}
			queued = s.queue(s.prepare(t, []store.NotificationChannel{c}, h)) || queued
		}
	}
	return queued
}

// record is a notice's row in the record of notifications.
func record(n store.ChannelNotice, c store.NotificationChannel, m Message, result string) store.NotificationRecord {
	r := store.NotificationRecord{ID: n.ID, Alert: n.Group, Episode: m.Episode, Event: n.Event, To: store.NoticeToChannel, Channel: n.Channel,
		Name: c.Name, Type: c.Type, At: n.Created, Severity: m.Severity, Result: result, Attempts: n.Attempts, TriedAt: n.TriedAt, Error: n.LastErr}
	if n.Event != bridge.EventResolved {
		r.Incident = m.Incident
	}
	if result == store.NoticeRetrying {
		r.NextAt = n.NextAt
	}
	return r
}

// Run delivers what is due, sends reminders and receives the presses of the buttons on alert messages
// (actions.go), until ctx ends. The leading instance runs it.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	defer s.stopListening()
	defer s.sending.Wait()
	for {
		s.listen(ctx)
		s.dispatch(ctx)
		s.remind()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

// Deliver sends the notices that are due, and waits until it is done.
func (s *Service) Deliver(ctx context.Context) {
	s.dispatch(ctx)
	s.sending.Wait()
}

// dispatch has each channel that has notices waiting send them, several channels at once and each by
// itself, so that a provider that does not answer keeps no other channel waiting.
func (s *Service) dispatch(ctx context.Context) {
	s.saveKept()
	s.mu.Lock() // before the notices are read, or one that a channel just sent would go to it again
	defer s.mu.Unlock()
	byChannel := map[string][]store.ChannelNotice{}
	for _, n := range s.d.Store.Notices() {
		byChannel[n.Channel] = append(byChannel[n.Channel], n)
	}
	for id, ns := range byChannel {
		l := s.lanes[id]
		if l == nil {
			l = &lane{}
			s.lanes[id] = l
		}
		if l.busy {
			l.again = true
			continue
		}
		l.busy = true
		s.sending.Add(1)
		go func() {
			defer s.sending.Done()
			select {
			case s.slots <- struct{}{}:
				s.deliver(ctx, id, ns, l)
				<-s.slots
			case <-ctx.Done():
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if l.again {
				s.Wake()
			}
			l.busy, l.again = false, false
		}()
	}
}

// saveKept has the alerts and notices that the database refused saved once it takes them.
func (s *Service) saveKept() {
	err := s.d.Store.SaveKept()
	switch was := s.unsaved.Swap(err != nil); {
	case err != nil && !was:
		s.d.Log.Error("the database takes no writes; alerts and notices are kept in memory until it does", "err", err)
	case err == nil && was:
		s.d.Log.Info("the database takes writes again; the alerts and notices kept in memory are in it")
	}
}

// lane is a channel's deliveries. Only the one under way reads and writes sent and until.
type lane struct {
	busy  bool        // one is under way
	again bool        // more may have come since it began
	sent  []time.Time // when the messages of the last minute were sent
	until time.Time   // the provider asked for a pause until then
}

// free reports whether the channel's provider takes another message now.
func (l *lane) free(typ string, now time.Time) bool {
	l.sent = slices.DeleteFunc(l.sent, func(at time.Time) bool { return now.Sub(at) >= time.Minute })
	return !now.Before(l.until) && len(l.sent) < most(typ)
}

// spare reports whether the provider takes another message now and half of what it takes in a minute is left.
func (l *lane) spare(typ string, now time.Time) bool {
	return l.free(typ, now) && len(l.sent) < most(typ)/2
}

// incident is which of an episode's incidents in an incident tool a message is about, as the record of
// notifications has them: the newest, or one more for what must call people again. It is chosen when the
// message is first sent: a channel sends one at a time, so no two take the same number, and one whose
// result was lost asks for the same incident once more.
func (s *Service) incident(n store.ChannelNotice, typ string, m Message) (int, error) {
	rows, err := s.d.Store.ChannelNotifications(n.Group, m.Episode)
	if err != nil {
		return 0, err
	}
	newest, higher := 0, false // higher: the severity is above all that the newest was told
	for _, r := range rows {
		number := r.Incident
		if number == 0 && r.Attempts > 0 {
			number = 1 // from before the numbers were kept, when an episode had one incident
		}
		if r.Channel != n.Channel || r.ID == n.ID || number == 0 || number < newest {
			continue
		}
		above := slices.Contains(config.Severities, r.Severity) && slices.Index(config.Severities, m.Severity) < slices.Index(config.Severities, r.Severity)
		higher = above && (higher || number > newest)
		newest = number
	}
	switch m.Event {
	case bridge.EventAlertAdded, bridge.EventSilenceEnded, bridge.EventAckEnded:
		return newest + 1, nil
	case bridge.EventSeverityRaised:
		if typ == "alerta" && higher {
			return newest, nil
		}
		return newest + 1, nil
	}
	return max(newest, 1), nil
}

// send sends a message. A recovery closes each of the episode's incidents in an incident tool, the newest
// first, as long as half of what the tool takes in a minute is left for other alerts. It reports whether
// all is sent; m.Incident is then the next to close.
func (s *Service) send(ctx context.Context, c store.NotificationChannel, sec map[string]string, m *Message, l *lane) (bool, error) {
	for {
		sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := Send(sctx, c.Type, c.Settings, sec, *m)
		cancel()
		if err != nil || m.Event != bridge.EventResolved || m.Incident <= 1 {
			return true, err
		}
		m.Incident--
		now := s.d.Now()
		if l.sent = append(l.sent, now); !l.spare(c.Type, now) {
			return false, nil
		}
	}
}

// deliver sends a channel's notices that are due, one after the other in the order they were queued: one
// waits behind an earlier one of the same alert, so that a channel never hears of a recovery before the
// firing it ends.
func (s *Service) deliver(ctx context.Context, id string, ns []store.ChannelNotice, l *lane) {
	waiting := map[string]bool{} // the alerts with an earlier notice not delivered yet
	fresh := len(ns)             // the first of them that are new, or all where their order is that of their coming
	if c, _ := s.d.Store.Channel(id); c.TookOver {
		ns, fresh = newFirst(ns)
	}
	for i, n := range ns {
		if i >= fresh && s.moreCame(l) {
			return // it goes first
		}
		now := s.d.Now()
		if waiting[n.Group] {
			continue
		}
		if n.NextAt.After(now) {
			waiting[n.Group] = true
			continue
		}
		c, ok := s.d.Store.Channel(id)
		if !ok {
			s.finish(n, true, store.NotificationRecord{})
			continue
		}
		var m Message
		_ = json.Unmarshal(n.Body, &m)
		if limit := patience(c); now.Sub(n.Created) > limit {
			s.d.Log.Warn("a notification channel notice was given up", "after", limit, "channel", n.Channel, "event", n.Event, "last_error", n.LastErr)
			_ = s.d.Store.Audit(store.AuditEntry{Time: now, Actor: "beacon", Via: "channel", Action: "channel_give_up", Target: n.Channel,
				Detail: n.Event + " " + n.Group + ": " + n.LastErr})
			s.finish(n, true, record(n, c, m, store.NoticeGivenUp))
			continue
		}
		if n.Event == bridge.EventReminder && !s.reminds(n.Group, now) {
			s.finish(n, true, record(n, c, m, store.NoticeWithdrawn))
			continue
		}
		if !l.free(c.Type, now) || i >= fresh && !l.spare(c.Type, now) { // half is left for what comes
			return
		}
		if channelActionsOn(c) && s.d.Bridge != nil && m.Event != bridge.EventResolved && m.Event != "test" {
			m.Buttons = s.d.Bridge.ChatButtons(m.Alert, m.Episode) // as the alert is now
		}
		if incidentTools[c.Type] && m.Incident == 0 {
			var err error
			if m.Incident, err = s.incident(n, c.Type, m); err != nil {
				s.d.Log.Error("cannot read which incidents an alert has open; its message waits", "channel", n.Channel, "group", n.Group, "err", err)
				waiting[n.Group] = true
				continue
			}
		}
		sec, err := s.unseal(c)
		all := true
		if err == nil {
			all, err = s.send(ctx, c, sec, &m, l)
		}
		if err != nil && ctx.Err() != nil {
			return // this instance stops or leads no more, and does not know whether it arrived
		}
		if errors.Is(err, errOpenAlready) {
			n.LastErr = "open_already"
			s.finish(n, true, record(n, c, m, store.NoticeSkipped))
			continue
		}
		if m.Incident > 0 {
			n.Body, _ = json.Marshal(m)
		}
		if !all {
			waiting[n.Group] = true
			s.finish(n, false, record(n, c, m, store.NoticeWaiting))
			continue
		}
		l.sent = append(l.sent, now)
		s.count(c, err)
		n.Attempts++
		n.TriedAt = now
		if err == nil {
			n.LastErr = ""
			s.finish(n, true, record(n, c, m, store.NoticeDelivered))
			continue
		}
		waiting[n.Group] = true
		n.LastErr = bridge.NoticeError(err, slices.Collect(maps.Values(sec))...)
		wait := pause(c, n.Attempts)
		if refused := (*errSend)(nil); errors.As(err, &refused) && refused.status == http.StatusTooManyRequests {
			if refused.after > 0 {
				wait = min(refused.after, maxRetry)
			}
			l.until = now.Add(wait)
		}
		n.NextAt = now.Add(wait)
		s.finish(n, false, record(n, c, m, store.NoticeRetrying))
		s.d.Log.Warn("a notification channel did not take a notice; trying again", "channel", n.Channel, "event", n.Event,
			"attempts", n.Attempts, "err", n.LastErr)
	}
}

// moreCame reports whether something may have been queued since the lane's delivery began.
func (s *Service) moreCame(l *lane) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return l.again
}

// count counts a try among the notifications Beacon sent: a channel that took over from an older setting
// under that setting's name, as before.
func (s *Service) count(c store.NotificationChannel, err error) {
	if s.d.Bridge == nil {
		return
	}
	name := "channel:" + c.ID
	if c.TookOver {
		name = c.Twin
	}
	s.d.Bridge.CountNotification(name, err)
}

func (s *Service) finish(n store.ChannelNotice, done bool, row store.NotificationRecord) {
	if err := s.d.Store.FinishNotice(n, done, row); err != nil {
		s.d.Log.Error("the result of a notification could not be kept; it may be sent again", "channel", n.Channel, "event", n.Event, "group", n.Group, "err", err)
	}
}

func (s *Service) severity(sev string) string {
	switch sev {
	case "critical":
		return i18n.T(s.lang(), "Critical")
	case "warning":
		return i18n.T(s.lang(), "Warning")
	case "info":
		return i18n.T(s.lang(), "Info")
	}
	return sev
}

// held reports whether a person's acknowledgement or silence holds an alert, so that nobody is reminded
// of it. An agent's or a token's holds nothing back.
func held(g bridge.GroupView, now time.Time) bool {
	return g.Ack.StopsEscalation() || g.Silence.Pauses(now)
}

// reminds reports whether a reminder that waits to be sent still says something: the alert fires and
// nobody holds it.
func (s *Service) reminds(group string, now time.Time) bool {
	if s.d.Bridge == nil {
		return true
	}
	g, err := s.d.Bridge.Group(group)
	return err != nil || g.Status == "firing" && !held(g, now)
}

// reminderPause is how long after a channel was last told of an alert a reminder follows, once it had
// sent reminders: every, and twice as long after each, up to a day.
func reminderPause(every time.Duration, sent int) time.Duration {
	for ; sent > 0 && every < maxReminder; sent-- {
		every = min(2*every, maxReminder)
	}
	return every
}

// remind queues a reminder for each firing alert of a monitor that asks for reminders (every so many
// checks while it is down) once that long has passed since its channels were last told, and twice as long
// after each reminder. While a person's acknowledgement or silence holds the alert there are none; when
// it ends they go on, from the first pause again.
//
// Before that it tells the channels whose hours have begun of what fires (catchUp).
func (s *Service) remind() {
	if s.d.Bridge == nil || s.d.Monitors == nil {
		return
	}
	now := s.d.Now()
	for _, g := range s.d.Bridge.Groups(true) {
		if g.Quiet {
			continue // nobody was told of it yet
		}
		t := s.d.Bridge.TransitionOf(g)
		if !held(g, now) && s.catchUp(t) && s.d.Store.Reminded(g.ID).Last.IsZero() {
			_ = s.d.Store.SetReminded(g.ID, store.Reminders{Last: now})
		}
		m, ok := s.monitor(t)
		if !ok || m.ResendInterval <= 0 || m.Paused {
			continue
		}
		every := time.Duration(m.ResendInterval*m.Interval) * time.Second
		r := s.d.Store.Reminded(g.ID)
		if r.Last.IsZero() {
			r.Last = g.StartsAt
		}
		switch hold := held(g, now); {
		case hold && !r.Held:
			r.Held = true
			_ = s.d.Store.SetReminded(g.ID, r)
		case hold:
		case r.Held:
			r.Held, r.Sent = false, 0
			if soonest := now.Add(afterHold - every); r.Last.Before(soonest) {
				r.Last = soonest
			}
			_ = s.d.Store.SetReminded(g.ID, r)
		case now.Sub(r.Last) >= reminderPause(every, r.Sent):
			// one that no channel takes now goes out as soon as one does; a channel whose hours just began was
			// told then, and is reminded a pause after that; one that took over from an older setting has no
			// reminders, as that had none
			h := s.heard(t.Group, t.Episode)
			chs := slices.DeleteFunc(s.told(t, h), func(c store.NotificationChannel) bool { return c.TookOver || now.Sub(h.caught[c.ID]) < every })
			if q := s.prepare(t, chs, h); len(q.Notices) > 0 {
				q.Reminders = map[string]store.Reminders{g.ID: {Last: now, Sent: r.Sent + 1}}
				s.queue(q)
			}
		}
	}
}
