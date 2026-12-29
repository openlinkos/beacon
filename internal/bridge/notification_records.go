package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

// The record of notifications (store.NotificationRecord): what every notification channel and recipient
// was told of an alert, when and how it went. The channels write their own rows with their queue
// (package channels); the ones for the recipients are written here, one for each thing told, however many
// tries it takes.

// NoticePage is a page of an alert's record of notifications, the newest first; Before continues it.
type NoticePage struct {
	Notifications []store.NotificationRecord `json:"notifications"`
	Before        string                     `json:"before,omitempty"`
}

var (
	noticeURL = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://\S+`)
	noticeID  = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}\.[0-9]{9}-[A-Za-z0-9_-]{1,64}$`)
)

const noticesPage = 50

// NoticeError is an error of a delivery as the record keeps it: one line, without an address, which may
// hold a token, and without any of the secrets given.
func NoticeError(err error, secrets ...string) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	for _, s := range secrets {
		if len(s) < 4 { // nothing that short is a secret, and taking it out would spoil the words
			continue
		}
		for _, form := range []string{s, url.QueryEscape(s), url.PathEscape(s)} {
			text = strings.ReplaceAll(text, form, "…")
		}
	}
	return clean(noticeURL.ReplaceAllString(text, "…"), 200, false)
}

// deliverySecrets are the credentials the recipients' providers are called with.
func (b *Bridge) deliverySecrets() []string {
	s := b.d.Config.Secrets
	return []string{s.FeishuAppSecret, s.FeishuWebhookURL, s.FeishuWebhookSecret, s.PushoverUserKey, s.PushoverToken, s.BarkURL}
}

// recordTry writes a try at telling the recipients something by a provider, or one of them in their own chat: a
// row of its own, or the row of the try before while they are still being told the same.
func (b *Bridge) recordTry(g *store.Group, channel string, t tried, now time.Time) {
	event := g.Telling
	if event == "" {
		event = EventFiring
	}
	tail := channel + tag(t.to)
	r := store.NotificationRecord{ID: store.NoticeID(now, tail), Alert: g.ID, Episode: g.Episode, Event: event, To: store.NoticeToRecipients, Channel: channel, At: now}
	rows, _ := b.d.Store.Notifications(g.ID, g.Episode, "", 0)
	for _, x := range rows {
		if x.To == r.To && x.Channel == channel && x.Episode == g.Episode && x.Event == event && x.Result == store.NoticeRetrying && !x.At.Before(g.NotifiedAt) && isFor(x, tail) {
			r = x
			break
		}
	}
	switch {
	case t.to != "":
		r.Names = []string{t.name}
	case channel == "feishu-buzz":
		r.Names = nil
		for _, p := range b.d.Config.Feishu.OnCall {
			if p.OpenID != "" {
				r.Names = append(r.Names, p.Name)
			}
		}
	}
	b.tryOf(&r, t.err, now, t.next)
	if channel != "app" || t.to == "" || errors.Is(t.err, context.Canceled) {
		b.putNotice(r)
		return
	}
	if err := b.d.Store.PutTried(b.recipientKey(t.to), r); err != nil {
		b.d.Log.Error("cannot record a notification", "group", r.Alert, "channel", r.Channel, "err", err)
	}
}

// isFor reports whether a row is of what its id ends in: a provider's name, with a recipient's tag for their own
// chat's.
func isFor(r store.NotificationRecord, tail string) bool { return strings.HasSuffix(r.ID, "-"+tail) }

// recordQueued writes what waits in a queue of its own (the recovery of a Feishu message), and recordSent
// the next try of it.
func (b *Bridge) recordQueued(g *store.Group, n store.ChatRecovery, event string) {
	r := store.NotificationRecord{ID: chatRecoveryID(n), Alert: g.ID, Episode: g.Episode, Event: event, To: store.NoticeToRecipients, Channel: n.Channel,
		At: n.At, Result: store.NoticeWaiting}
	if n.To != "" {
		r.Names = []string{b.d.Config.OnCallByID[n.To].Name}
	}
	b.putNotice(r)
}

func (b *Bridge) recordSent(alert, id string, err error, now, next time.Time) {
	if r, ok := b.d.Store.Notification(alert, id); ok {
		b.tryOf(&r, err, now, next)
		b.putNotice(r)
	}
}

// tryOf writes another try on a row; next is when a failure is tried again, a minute later when it is zero.
func (b *Bridge) tryOf(r *store.NotificationRecord, err error, now, next time.Time) {
	r.Attempts++
	r.TriedAt, r.NextAt, r.Error, r.Result = now, time.Time{}, "", store.NoticeDelivered
	if err != nil {
		if next.IsZero() {
			next = now.Add(notificationRetry)
		}
		r.Result, r.Error, r.NextAt = store.NoticeRetrying, NoticeError(err, b.deliverySecrets()...), next
	}
}

func (b *Bridge) putNotice(r store.NotificationRecord) {
	if err := b.d.Store.PutNotification(r); err != nil {
		b.d.Log.Error("cannot record a notification", "group", r.Alert, "channel", r.Channel, "err", err)
	}
}

func chatRecoveryID(n store.ChatRecovery) string {
	return store.NoticeID(n.At, n.Channel+"-"+EventResolved+tag(n.To))
}

// triedAgain reports whether a recipients' notification that has not arrived is tried again. What
// decides is the alert as it is now: nobody goes on calling a person once someone holds the alert, it is
// over, or another provider took the message. people are the recipients, by their open_id.
func triedAgain(g *store.Group, r store.NotificationRecord, people map[string]config.OnCaller, now time.Time) bool {
	switch {
	case r.Event == EventResolved:
		return slices.ContainsFunc(g.ChatRecoveries, func(n store.ChatRecovery) bool { return chatRecoveryID(n) == r.ID })
	case !g.Firing() || g.Episode != r.Episode || r.At.Before(g.NotifiedAt) || g.Ack.StopsEscalation() || g.Silence.Pauses(now):
		return false
	}
	if i := slices.IndexFunc(g.Cards, func(c store.Card) bool { return isFor(r, r.Channel+tag(c.To)) }); i >= 0 { // in their own chat
		_, still := people[g.Cards[i].To]
		return still && (r.Channel == "app" && !g.Cards[i].Told.Equal(g.NotifiedAt) || r.Channel == "feishu-buzz" && g.Cards[i].Buzzed.IsZero())
	}
	switch r.Channel {
	case "app", "webhook":
		return g.Channel == "none"
	case "feishu-buzz":
		return g.Buzzed.IsZero()
	case "pushover":
		return !pushoverAccepted(g)
	case "bark":
		return g.Barked.IsZero()
	}
	return false
}

// NotificationRecords reads an alert's record of notifications, the newest first: of one episode, or with
// "" of every one kept. before continues a page (its Before); limit is 1 to 200, 50 when 0.
func (b *Bridge) NotificationRecords(alert, episode, before string, limit int) (NoticePage, error) {
	if limit == 0 {
		limit = noticesPage
	}
	switch {
	case !outcomeGroup.MatchString(alert):
		return NoticePage{}, ErrNotFound
	case limit < 1 || limit > 200:
		return NoticePage{}, fmt.Errorf("%w: limit is 1 to 200", ErrBadInput)
	case episode != "" && !link.ValidEpisode(episode):
		return NoticePage{}, fmt.Errorf("%w: episode must be an alert's episode", ErrBadInput)
	case before != "" && !noticeID.MatchString(before):
		return NoticePage{}, fmt.Errorf("%w: before must be a notification's id", ErrBadInput)
	}
	g, exists := b.d.Store.Group(alert)
	rows, err := b.d.Store.Notifications(alert, episode, before, limit+1)
	if err != nil {
		return NoticePage{}, err
	}
	if !exists && len(rows) == 0 && before == "" {
		return NoticePage{}, ErrNotFound
	}
	out := NoticePage{Notifications: rows}
	if len(rows) > limit {
		out.Notifications, out.Before = rows[:limit], rows[limit-1].ID
	}
	now := b.now()
	for i := range out.Notifications {
		r := &out.Notifications[i]
		if r.To == store.NoticeToRecipients && (r.Result == store.NoticeWaiting || r.Result == store.NoticeRetrying) && !triedAgain(&g, *r, b.rt().Config.OnCallByID, now) {
			r.Result, r.NextAt = store.NoticeGivenUp, time.Time{}
		}
	}
	return out, nil
}
