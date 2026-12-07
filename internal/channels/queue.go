package channels

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
)

// Delivery: a transition becomes one notice per channel of its monitor (or the default channels), in
// the queue in the database; the leading instance sends what is due every few seconds, and a notice
// that fails is tried again after a minute, then after growing pauses, until a day has passed.

const (
	giveUpAfter = 24 * time.Hour
	firstRetry  = time.Minute
	maxRetry    = time.Hour
	atOnce      = 8
)

// routes are the channels a transition goes to: its monitor's, or the default ones; never a disabled
// channel or a twin whose setting is still in force.
func (s *Service) routes(t bridge.Transition) []store.NotificationChannel {
	var named []string
	m, ok := s.monitor(t)
	if ok {
		named = m.Channels
	}
	twins := s.twins()
	var out []store.NotificationChannel
	for _, c := range s.d.Store.Channels() {
		if c.Disabled || (c.Twin != "" && twins[c.Twin]) {
			continue
		}
		if (len(named) > 0 && slices.Contains(named, c.ID)) || (len(named) == 0 && c.Default) {
			out = append(out, c)
		}
	}
	return out
}

// RouteNames names the channels a service's alerts go to: its monitor's, or with "" (or a service whose
// monitor names none) the default ones.
func (s *Service) RouteNames(service string) []string {
	var names []string
	for _, c := range s.routes(bridge.Transition{Service: service}) {
		names = append(names, c.Name)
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
	m := Message{Event: t.Event, Severity: t.Severity, Alert: t.Group, Episode: t.Episode, Monitor: t.Monitor, Service: t.Service,
		Reason: t.Reason, URL: t.URL, At: s.d.Now(), Delivery: newID()}
	severity := s.severity(t.Severity)
	switch t.Event {
	case "resolved":
		m.Title = i18n.T(s.lang(), "[Resolved] %s", t.Title)
		m.Text = i18n.T(s.lang(), "Resolved after %s.", (t.ResolvedAt.Sub(t.StartsAt)).Round(time.Second).String())
	case "reminder":
		m.Title = i18n.T(s.lang(), "[Still firing] %s", t.Title)
		m.Text = i18n.T(s.lang(), "%s since %s.", severity, t.StartsAt.UTC().Format("2006-01-02 15:04 UTC"))
	default:
		// what fails and where, in words: Critical · Unexpected HTTP status · from Frankfurt, Tokyo; for a
		// group, its monitors failing by name and why: Critical · Shop API: Connection failed, Shop web: …
		m.Title = i18n.T(s.lang(), "[Firing] %s", t.Title)
		m.Text = severity
		switch members := s.memberWords(t); {
		case members != "":
			m.Text += " · " + members
		case t.Reason != "":
			m.Text += " · " + monitor.ReasonWords(s.lang(), t.Reason)
		}
		if where := s.locationNames(t); where != "" {
			m.Text += " · " + i18n.T(s.lang(), "from %s", where)
		}
	}
	return m
}

// memberWords are a group's monitors failing in a transition, by name with why in words, or "".
func (s *Service) memberWords(t bridge.Transition) string {
	list := ""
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
			name = i18n.T(s.lang(), "%s: %s", name, monitor.ReasonWords(s.lang(), reason))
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

// Notify queues a transition for its channels; the bridge calls it (Bridge.OnTransition).
func (s *Service) Notify(t bridge.Transition) {
	chs := s.routes(t)
	if len(chs) == 0 {
		return
	}
	msg := s.message(t)
	plain, _ := json.Marshal(msg)
	now := s.d.Now()
	ns := make([]store.ChannelNotice, 0, len(chs))
	for _, c := range chs {
		body := plain
		if c.TitleTemplate != "" || c.BodyTemplate != "" {
			m, err := apply(msg, c.TitleTemplate, c.BodyTemplate, s.templateData(t, msg))
			if err != nil {
				s.d.Log.Warn("a notification channel's template failed; its usual words are sent", "channel", c.ID, "err", err)
			}
			body, _ = json.Marshal(m)
		}
		ns = append(ns, store.ChannelNotice{ID: now.UTC().Format("20060102T150405.000000000") + "-" + newID(), Channel: c.ID, Event: t.Event,
			Group: t.Group, Body: body, Created: now, NextAt: now})
	}
	if err := s.d.Store.QueueNotices(ns); err != nil {
		s.d.Log.Error("notification channel notices could not be queued", "group", t.Group, "err", err)
		return
	}
	switch t.Event {
	case "firing":
		_ = s.d.Store.SetReminded(t.Group, now)
	case "resolved":
		_ = s.d.Store.SetReminded(t.Group, time.Time{})
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run delivers what is due, sends reminders and receives the presses of the buttons on alert messages
// (actions.go), until ctx ends. The leading instance runs it.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	defer s.stopListening()
	for {
		s.listen(ctx)
		s.Deliver(ctx)
		s.remind()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

// Deliver sends the notices that are due, a few at a time, in the order they were queued: a notice
// waits behind an earlier one of the same alert to the same channel, so that a channel never hears of
// a recovery before the firing it ends.
func (s *Service) Deliver(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.d.Now()
	sent := 0
	channels := map[string]store.NotificationChannel{}
	for _, c := range s.d.Store.Channels() {
		channels[c.ID] = c
	}
	waiting := map[string]bool{} // channel and group with an earlier notice not delivered yet
	for _, n := range s.d.Store.Notices() {
		if sent >= atOnce || ctx.Err() != nil {
			return
		}
		key := n.Channel + "\x00" + n.Group
		if waiting[key] {
			continue
		}
		if n.NextAt.After(now) {
			waiting[key] = true
			continue
		}
		c, ok := channels[n.Channel]
		if !ok || now.Sub(n.Created) > giveUpAfter {
			if ok {
				s.d.Log.Warn("a notification channel notice was given up after a day", "channel", n.Channel, "event", n.Event, "last_error", n.LastErr)
				_ = s.d.Store.Audit(store.AuditEntry{Time: now, Actor: "beacon", Via: "channel", Action: "channel_give_up", Target: n.Channel,
					Detail: n.Event + " " + n.Group + ": " + n.LastErr})
			}
			_ = s.d.Store.FinishNotice(n, true)
			continue
		}
		var m Message
		_ = json.Unmarshal(n.Body, &m)
		if channelActionsOn(c) && s.d.Bridge != nil && (m.Event == "firing" || m.Event == "reminder") {
			m.Buttons = s.d.Bridge.ChatButtons(m.Alert, m.Episode) // as the alert is now
		}
		sec, err := s.unseal(c)
		if err == nil {
			sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			err = Send(sctx, c.Type, c.Settings, sec, m)
			cancel()
		}
		sent++
		if err == nil {
			_ = s.d.Store.FinishNotice(n, true)
			continue
		}
		waiting[key] = true
		n.Attempts++
		n.LastErr = err.Error()
		wait := firstRetry << min(n.Attempts-1, 6)
		n.NextAt = now.Add(min(wait, maxRetry))
		_ = s.d.Store.FinishNotice(n, false)
		s.d.Log.Warn("a notification channel did not take a notice; trying again", "channel", n.Channel, "event", n.Event,
			"attempts", n.Attempts, "err", err)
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

// remind queues a reminder for each firing alert of a monitor that asks for reminders (every so many
// checks while it is down) once that long has passed since its channels were last told.
func (s *Service) remind() {
	if s.d.Bridge == nil || s.d.Monitors == nil {
		return
	}
	now := s.d.Now()
	for _, g := range s.d.Bridge.Groups(true) {
		t := s.d.Bridge.TransitionOf(g)
		m, ok := s.monitor(t)
		if !ok || m.ResendInterval <= 0 || m.Paused {
			continue
		}
		every := time.Duration(m.ResendInterval*m.Interval) * time.Second
		last := s.d.Store.Reminded(g.ID)
		if last.IsZero() {
			last = g.StartsAt
		}
		if now.Sub(last) < every {
			continue
		}
		s.Notify(t)
		_ = s.d.Store.SetReminded(g.ID, now)
	}
}
