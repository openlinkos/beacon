package mail

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/mail"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// Delivery: a message is sealed with the master key and queued in the database; the leading instance
// sends what is due every few seconds, and a message the server does not take is tried again after a
// minute, then after growing pauses up to an hour, until a day has passed. The queue holds at most
// maxQueued messages, so that a mail server that is down for long fills nothing.
const (
	firstRetry  = time.Minute
	maxRetry    = time.Hour
	giveUpAfter = 24 * time.Hour
	atOnce      = 8
	maxQueued   = 500
	sendTimeout = 30 * time.Second
)

const sealDomain = "beacon/mail-queue/v1"

// Errors of the mailer.
var (
	// ErrOff means no mail server is set in System settings › Email.
	ErrOff = errors.New("no mail server is set: an owner sets one in System settings › Email")
	// ErrQueueFull means too many messages are waiting for the mail server already.
	ErrQueueFull = errors.New("too many messages are waiting for the mail server; try again later")
	// ErrNoAddress means the person has no email address, or none they confirmed, to send to.
	ErrNoAddress = errors.New("the person has no confirmed email address")
)

// Settings are the mailer's settings (config.Email, with its password) and what its messages say of
// the Beacon they come from.
type Settings struct {
	Server   Server
	From     string // the sender's address
	FromName string // the sender's name; none: Title

	Lang      i18n.Lang      // Beacon's language, for whoever has none of their own
	Location  *time.Location // Beacon's time zone, for the times messages give
	Title     string         // the deployment's name (branding.title)
	PublicURL string         // where Beacon is
}

// Ready reports whether a mail server and a sender are set.
func (s Settings) Ready() bool { return s.Server.Host != "" && s.From != "" }

// Deps are what the mailer needs.
type Deps struct {
	Store *store.Store
	Key   []byte // the master key: queued messages are sealed with it
	Log   *slog.Logger
	Now   func() time.Time
}

// Service is the system mailer. A nil *Service sends nothing.
type Service struct {
	d    Deps
	aead cipher.AEAD
	wake chan struct{}

	mu  sync.RWMutex
	set Settings

	deliver sync.Mutex // one delivery round at a time
}

// New opens the mailer with the master key. It sends nothing until Configure gives it a server.
func New(d Deps) (*Service, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	a, err := secrets.DeriveAEAD(d.Key, sealDomain)
	if err != nil {
		return nil, err
	}
	return &Service{d: d, aead: a, wake: make(chan struct{}, 1), set: Settings{Lang: i18n.EN, Location: time.UTC, Title: "Beacon"}}, nil
}

// Configure takes the settings as they are now; the settings hot-reload calls it.
func (s *Service) Configure(set Settings) {
	if s == nil {
		return
	}
	if set.Location == nil {
		set.Location = time.UTC
	}
	if set.Title == "" {
		set.Title = "Beacon"
	}
	if set.Lang == "" {
		set.Lang = i18n.EN
	}
	s.mu.Lock()
	s.set = set
	s.mu.Unlock()
	s.poke()
}

func (s *Service) settings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.set
}

// Enabled reports whether Beacon may send email: a mail server and a sender are set.
func (s *Service) Enabled() bool { return s != nil && s.settings().Ready() }

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Status is how the mailer stands, for System settings › Email: whether it is set, how many messages wait,
// when one last went, and the last failure (without anything the server said).
type Status struct {
	Configured  bool      `json:"configured"`
	Queued      int       `json:"queued"`
	LastSent    time.Time `json:"last_sent,omitzero"`
	LastError   string    `json:"last_error,omitempty"`
	LastErrorAt time.Time `json:"last_error_at,omitzero"`
}

// Status says how the mailer stands.
func (s *Service) Status() Status {
	if s == nil {
		return Status{}
	}
	st := s.d.Store.MailState()
	return Status{Configured: s.Enabled(), Queued: len(s.d.Store.QueuedMail()), LastSent: st.LastSent, LastError: st.LastError, LastErrorAt: st.LastErrorAt}
}

// envelope is a queued message, sealed: to whom and what it says. The sender is the one set when it is
// delivered.
type envelope struct {
	To      string    `json:"to"`
	Subject string    `json:"subject"`
	Text    string    `json:"text"`
	HTML    string    `json:"html,omitempty"`
	Date    time.Time `json:"date"`
	ID      string    `json:"id"`
}

func newID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// queue seals and queues one message of kind to one address.
func (s *Service) queue(kind, to string, l letter) error {
	return s.queueUntil(kind, to, l, time.Time{})
}

// queueUntil is queue for a message of no use after until (none: tried for a day), which is then dropped
// undelivered.
func (s *Service) queueUntil(kind, to string, l letter, until time.Time) error {
	if !s.Enabled() {
		return ErrOff
	}
	set := s.settings()
	text, html, err := l.render()
	if err != nil {
		return err
	}
	now := s.d.Now().UTC()
	id := now.Format("20060102T150405.000000000") + "-" + newID()
	env := envelope{To: to, Subject: l.Subject, Text: text, HTML: html, Date: now, ID: newMessageID(set.From)}
	plain, err := json.Marshal(env)
	if err != nil {
		return err
	}
	box, err := secrets.SealValue(s.aead, plain, sealDomain+"/"+id)
	clear(plain)
	if err != nil {
		return err
	}
	err = s.d.Store.QueueMail(store.QueuedMail{ID: id, Kind: kind, Sealed: box, Created: now, NextAt: now, Until: until.UTC()}, maxQueued)
	if errors.Is(err, store.ErrMailQueueFull) {
		s.d.Log.Warn("a message was not queued: too many are waiting for the mail server", "kind", kind)
		return ErrQueueFull
	}
	if err != nil {
		return err
	}
	s.poke()
	return nil
}

// Run delivers what is due until ctx ends. The leading instance runs it.
func (s *Service) Run(ctx context.Context) {
	if s == nil {
		return
	}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		s.Deliver(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

// Deliver sends the messages that are due, a few at a time, the oldest first. A message the server does
// not take waits a minute, then longer, and is given up after a day, or dropped once it is of no more use
// (a code that expired); each failure is logged and kept for System settings › Email, never with the address or
// anything the server answered.
func (s *Service) Deliver(ctx context.Context) {
	if s == nil {
		return
	}
	s.deliver.Lock()
	defer s.deliver.Unlock()
	set := s.settings()
	now := s.d.Now().UTC()
	sent := 0
	for _, m := range s.d.Store.QueuedMail() {
		if sent >= atOnce || ctx.Err() != nil {
			return
		}
		if !m.Until.IsZero() && !now.Before(m.Until) {
			s.d.Log.Info("a message of no more use was dropped undelivered", "id", m.ID, "kind", m.Kind, "attempts", m.Attempts)
			_ = s.d.Store.FinishMail(m, true)
			continue
		}
		if now.Sub(m.Created) > giveUpAfter {
			s.d.Log.Warn("a message was given up after a day", "id", m.ID, "kind", m.Kind, "attempts", m.Attempts, "last_error", m.LastErr)
			_ = s.d.Store.Audit(store.AuditEntry{Time: now, Actor: "beacon", Via: "mail", Action: "mail_give_up", Target: m.Kind, Detail: m.LastErr})
			_ = s.d.Store.FinishMail(m, true)
			continue
		}
		if m.NextAt.After(now) || !set.Ready() {
			continue
		}
		var env envelope
		plain, err := secrets.UnsealValue(s.aead, m.Sealed, sealDomain+"/"+m.ID)
		if err == nil {
			err = json.Unmarshal(plain, &env)
			clear(plain)
		}
		if err != nil {
			s.d.Log.Error("a queued message cannot be read; it is dropped", "id", m.ID, "kind", m.Kind)
			_ = s.d.Store.FinishMail(m, true)
			continue
		}
		sctx, cancel := context.WithTimeout(ctx, sendTimeout)
		err = s.send(sctx, set, env)
		cancel()
		sent++
		if err == nil {
			_ = s.d.Store.FinishMail(m, true)
			_ = s.d.Store.UpdateMailState(func(st *store.MailState) { st.LastSent = now })
			continue
		}
		m.Attempts++
		m.LastErr = reason(err)
		m.NextAt = now.Add(min(firstRetry<<min(m.Attempts-1, 6), maxRetry))
		_ = s.d.Store.FinishMail(m, false)
		_ = s.d.Store.UpdateMailState(func(st *store.MailState) { st.LastError, st.LastErrorAt = m.LastErr, now })
		s.d.Log.Warn("the mail server did not take a message; trying again", "id", m.ID, "kind", m.Kind, "attempts", m.Attempts, "err", m.LastErr)
	}
}

// reason is what may be said of a failure: an *Error's reason, or that the message could not be written.
func reason(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Reason
	}
	if errors.Is(err, ErrBadAddress) {
		return "an address cannot be written in a message"
	}
	return "the message could not be sent"
}

// send writes env as a message from the sender set now, and hands it to the mail server.
func (s *Service) send(ctx context.Context, set Settings, env envelope) error {
	name := set.FromName
	if name == "" {
		name = set.Title
	}
	msg := Message{From: mail.Address{Name: name, Address: set.From}, To: []mail.Address{{Address: env.To}}, Subject: env.Subject, Date: env.Date,
		ID: env.ID, Text: env.Text, HTML: env.HTML}
	b, err := msg.Bytes()
	if err != nil {
		return err
	}
	return Send(ctx, set.Server, set.From, []string{env.To}, b)
}

// SendTest sends a test message to one address at once, not through the queue, and says what came of
// it: by is who asked, as the message names them. The outcome is kept for System settings › Email.
func (s *Service) SendTest(ctx context.Context, to, by string, lang i18n.Lang) error {
	if !s.Enabled() {
		return ErrOff
	}
	set := s.settings()
	if lang == "" {
		lang = set.Lang
	}
	l := s.testLetter(set, lang, by)
	text, html, err := l.render()
	if err != nil {
		return err
	}
	now := s.d.Now().UTC()
	sctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	err = s.send(sctx, set, envelope{To: to, Subject: l.Subject, Text: text, HTML: html, Date: now, ID: newMessageID(set.From)})
	if err != nil {
		r := reason(err)
		_ = s.d.Store.UpdateMailState(func(st *store.MailState) { st.LastError, st.LastErrorAt = r, now })
		s.d.Log.Warn("a test message was not sent", "err", r)
		return &Error{Reason: r}
	}
	_ = s.d.Store.UpdateMailState(func(st *store.MailState) { st.LastSent = now })
	return nil
}
