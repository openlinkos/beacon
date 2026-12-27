// Package channels is where alerts are told besides the recipients: notification channels of
// forty-one kinds (a signed JSON webhook; Slack, Discord, Telegram, Microsoft Teams, Google Chat,
// Mattermost, Rocket.Chat, Zulip, Webex and Flock; email; a Feishu (or Lark), DingTalk or WeCom group
// bot, KOOK, ServerChan, PushPlus and PushDeer; Pushover, Pushbullet, Pushsafer, Bark, ntfy, Gotify,
// gorush and Home Assistant; Matrix, Signal, Threema and LINE; the incident tools PagerDuty, Opsgenie,
// Splunk On-Call, Grafana OnCall, GoAlert, PagerTree, SIGNL4, Squadcast and Alerta; SMS by Twilio).
// Each keeps its provider's settings and, sealed with the master key, its secrets, which are never
// shown again. A monitor names its channels; an alert without a monitor, or whose monitor names none,
// goes to the default channels. A channel may take every monitor's alerts besides.
// Firing, recovery and reminders while a monitor stays down wait in a queue in the database until
// delivered, retried for a day or longer, so that a restart or an outage of a provider loses nothing.
//
// The notification rules' path (the Feishu app's cards, the incident chat, Pushover and Bark escalation) is the
// bridge's and stays as it is: channels tell, people are paged there.
package channels

import (
	"cmp"
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/i18n"
	beaconmail "github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// Errors, wrapped with details.
var (
	ErrNotFound = errors.New("no such notification channel")
	ErrBadInput = errors.New("bad input")
	// ErrNotApplied means that a channel was saved and the monitors did not take it (ApplyToAll).
	ErrNotApplied = errors.New("the channel is saved, but the monitors do not have it; add it to them")
	ErrExists     = errors.New("a notification channel has that id")
	ErrChanged    = errors.New("the channel changed since it was read; read it again")
	// ErrPresses refuses a channel that has Beacon take the word of a server for who presses its buttons.
	ErrPresses = errors.New("a channel with actions on and an API address of its own is set up by an owner, or by an owner's agent with the owner role: that server tells Beacon who presses its buttons. Leave out actions or api_url, or ask an owner")
)

// sealContext binds a channel's sealed secrets to the channel.
const sealDomain = "beacon/notification-channels/v1"

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// Deps are what the channels need. Monitors lists the monitors (for routing and apply-to-all); Apply,
// when set, adds a channel to every monitor (configdb.Service via package monitors).
type Deps struct {
	Store    *store.Store
	Bridge   *bridge.Bridge
	Key      []byte // the master key
	Monitors func() []monitor.Monitor
	Apply    func(ctx context.Context, who Actor, id string) error
	// LocationName names a probe location for people, by its id; nil: the id.
	LocationName func(id string) string
	// Zone is the time zone of the channels' hours; nil: UTC.
	Zone func() *time.Location
	// Lang is the language messages are written in (the chat's); nil: English.
	Lang func() i18n.Lang
	// Feishu makes the Feishu app a test sends with; nil: Feishu's own API.
	Feishu func(appID, appSecret, domain string) feishu.API
	Now    func() time.Time
	Log    *slog.Logger
}

// Actor is who changes channels.
type Actor struct {
	Name, Via   string
	Run, Reason string // the agent run it is for and why, for the record
	// Administers says that they decide what an owner decides (store.Principal.Administers).
	Administers bool
}

// Service holds the channels.
type Service struct {
	d       Deps
	aead    cipher.AEAD
	linkMAC []byte // of what the secrets are bound to (links.go)
	wake    chan struct{}
	// Each channel sends by itself (queue.go): lanes are theirs, slots bound how many send at once.
	mu      sync.Mutex
	lanes   map[string]*lane
	slots   chan struct{}
	sending sync.WaitGroup
	unsaved atomic.Bool // the database took no writes when last asked
	// changing holds back a change of the channels while another is checked and stored (limits.go).
	changing sync.Mutex
	act      listeners // the presses of buttons in chats, received while this instance leads (actions.go)
}

// New opens the channels with the master key.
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
	mac, err := secrets.DeriveKey(d.Key, linkSeal)
	if err != nil {
		return nil, err
	}
	return &Service{d: d, aead: a, linkMAC: mac, wake: make(chan struct{}, 1), lanes: map[string]*lane{}, slots: make(chan struct{}, lanesAtOnce)}, nil
}

// View is a channel as people and agents read it: its settings and the names of its secrets that are
// set, never their values.
type View struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Type         string            `json:"type"`
	Settings     map[string]string `json:"settings"`
	SecretFields []string          `json:"secrets_set"`
	Default      bool              `json:"default"`
	Every        bool              `json:"every_monitor"` // it takes every monitor's alerts, whichever channels each names
	Disabled     bool              `json:"disabled"`
	// TitleTemplate and BodyTemplate are its own wording of firing, recovery and reminders (templates.go).
	TitleTemplate string    `json:"title_template,omitempty"`
	BodyTemplate  string    `json:"body_template,omitempty"`
	Monitors      int       `json:"monitors"` // monitors that name it
	Pending       int       `json:"pending"`  // notices waiting
	LastError     string    `json:"last_error,omitempty"`
	Failures      int       `json:"failures,omitempty"` // sends that failed in a row, until one arrives
	Created       time.Time `json:"created"`
	Updated       time.Time `json:"updated"`
	By            string    `json:"by,omitempty"`
	// ActionsState is how receiving the presses of its buttons goes, for a Telegram or Slack channel
	// whose actions are on, on the instance that leads (actions.go): connecting, listening,
	// webhook_set, conflict or failing; ActionsError says why it receives none.
	ActionsState string `json:"actions_state,omitempty"`
	ActionsError string `json:"actions_error,omitempty"`
	// Severities and Hours are what it takes (limits.go); none: every severity, at any hour.
	Severities []string             `json:"severities,omitempty"`
	Hours      []store.ChannelHours `json:"hours,omitempty"`
	// LastFor is what it is the last one for (unheard.go): without it, critical alerts would reach nobody.
	// Warning says, in the answer to a change, which of them reach nobody now.
	LastFor []string `json:"last_for,omitempty"`
	Warning string   `json:"warning,omitempty"`
	Version int64    `json:"version"`
	// Links are the secrets that come from items of the vault, by the field's name (links.go). The API adds them, for
	// whoever reads.
	Links map[string]vault.LinkView `json:"links,omitempty"`
	// Destinations are where its secrets go, by the field's name, for whoever links one to an item.
	Destinations map[string]string `json:"destinations"`
}

// Input is a channel to add or change. Secrets holds the secret fields to set; one left out keeps its
// value, one given as "" clears it.
type Input struct {
	ID       string            `json:"id,omitempty"`
	Name     string            `json:"name"`
	Type     string            `json:"type"`
	Settings map[string]string `json:"settings,omitempty"`
	Secrets  map[string]string `json:"secrets,omitempty"`
	// VaultSecrets are the secret fields that come from items of the vault, in place of Secrets. The API makes the
	// links, and then saves with their values in Linked.
	VaultSecrets map[string]vault.FromItem  `json:"vault_secrets,omitempty"`
	Linked       map[string]vault.LinkValue `json:"-"`
	Default      bool                       `json:"default,omitempty"`
	// Every has it take every monitor's alerts, whichever channels each names; left out, it stays as it is.
	Every    *bool `json:"every_monitor,omitempty"`
	Disabled bool  `json:"disabled,omitempty"`
	// TitleTemplate and BodyTemplate are the channel's own wording (templates.go); empty, Beacon's.
	TitleTemplate string `json:"title_template,omitempty"`
	BodyTemplate  string `json:"body_template,omitempty"`
	// ApplyToAll adds the channel to every monitor.
	ApplyToAll bool `json:"apply_to_all,omitempty"`
	// Severities and Hours limit what the channel takes (limits.go); left out, it takes everything.
	Severities []string             `json:"severities,omitempty"`
	Hours      []store.ChannelHours `json:"hours,omitempty"`
	// IfVersion is the version the channel was read at (store.CheckVersion); a new one has none.
	IfVersion *int64 `json:"if_version,omitempty"`
}

func (s *Service) view(c store.NotificationChannel, n standing) View {
	v := View{ID: c.ID, Name: c.Name, Type: c.Type, Settings: c.Settings, SecretFields: c.SecretFields, Default: c.Default, Every: c.Every,
		Disabled: c.Disabled, TitleTemplate: c.TitleTemplate, BodyTemplate: c.BodyTemplate,
		Created: c.Created, Updated: c.Updated, By: c.By, Severities: c.Severities, Hours: c.Hours, Version: c.Version, Destinations: Destinations(c.Type, c.Settings)}
	if v.Settings == nil {
		v.Settings = map[string]string{}
	}
	if v.SecretFields == nil {
		v.SecretFields = []string{}
	}
	if channelActionsOn(c) {
		v.ActionsState, v.ActionsError = s.actionState(c.ID)
	}
	if s.d.Monitors != nil {
		for _, m := range s.d.Monitors() {
			if slices.Contains(m.Channels, c.ID) {
				v.Monitors++
			}
		}
	}
	for _, x := range n.notices {
		if x.Channel == c.ID {
			v.Pending++
			v.LastError = cmp.Or(v.LastError, x.LastErr)
		}
	}
	if f := n.failures[c.ID]; f.Tries > 0 {
		v.Failures, v.LastError = f.Tries, f.Error
	}
	v.LastFor = n.lastFor[c.ID]
	return v
}

// standing is how the channels stand, as their views say it.
type standing struct {
	notices  []store.ChannelNotice
	failures map[string]store.ChannelFailure
	lastFor  map[string][]string
}

func (s *Service) standing() standing {
	return standing{notices: s.d.Store.Notices(), failures: s.d.Store.ChannelFailures(), lastFor: s.lastFor()}
}

// Zone names the time zone of the channels' hours.
func (s *Service) Zone() string { return s.zone().String() }

// List lists the channels, by name.
func (s *Service) List() []View {
	n := s.standing()
	out := []View{}
	for _, c := range s.d.Store.Channels() {
		out = append(out, s.view(c, n))
	}
	return out
}

// Get reads one channel.
func (s *Service) Get(id string) (View, error) {
	c, ok := s.d.Store.Channel(id)
	if !ok {
		return View{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	return s.view(c, s.standing()), nil
}

// Defaults are the ids of the default channels, for new monitors.
func (s *Service) Defaults() []string {
	var out []string
	for _, c := range s.d.Store.Channels() {
		if c.Default && !c.Disabled {
			out = append(out, c.ID)
		}
	}
	return out
}

// slug makes an id from a name.
func slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 50 {
		out = out[:50]
	}
	if out == "" {
		out = "channel"
	}
	return out
}

var errID = fmt.Errorf("%w: id: lower case letters, digits, dots, underscores and dashes", ErrBadInput)

// freeID is an id made from a name that no channel has.
func (s *Service) freeID(name string) string {
	id := slug(name)
	for n := 2; ; n++ {
		if _, taken := s.d.Store.Channel(id); !taken {
			return id
		}
		id = slug(name) + "-" + strconv.Itoa(n)
	}
}

// unknownField refuses a setting or a secret (what) a type does not have, and says which it has.
func unknownField(typ, what, name string) error {
	var settings, secrets []string
	for _, f := range Providers[typ] {
		if f.Secret {
			secrets = append(secrets, f.Name)
		} else {
			settings = append(settings, f.Name)
		}
	}
	return fmt.Errorf("%w: %s has no %s %q; its settings are %s, its secrets %s", ErrBadInput, typ, what, name,
		cmp.Or(strings.Join(settings, ", "), "none"), cmp.Or(strings.Join(secrets, ", "), "none"))
}

// check checks a channel's fields for its type, its settings and all its secrets (old and new).
func check(typ string, settings, all map[string]string) error {
	fields := Providers[typ]
	known := map[string]Field{}
	for _, f := range fields {
		known[f.Name] = f
	}
	for k := range settings {
		if f, ok := known[k]; !ok || f.Secret {
			return unknownField(typ, "setting", k)
		}
	}
	var missing []string // all of them at once: an agent asks a person for what it lacks
	for _, f := range fields {
		if f.Required && strings.TrimSpace(all[f.Name]) == "" {
			missing = append(missing, f.Name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: %s needs %s", ErrBadInput, typ, strings.Join(missing, ", "))
	}
	for _, f := range fields {
		v := strings.TrimSpace(all[f.Name])
		if v == "" {
			continue
		}
		switch f.Kind {
		case "url":
			u, err := url.Parse(v)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Fragment != "" {
				return fmt.Errorf("%w: %s is an http:// or https:// address without credentials or a fragment", ErrBadInput, f.Name)
			}
		case "number":
			if _, err := strconv.Atoi(v); err != nil {
				return fmt.Errorf("%w: %s is a number", ErrBadInput, f.Name)
			}
		case "choice":
			if !slices.Contains(f.Choices, v) {
				return fmt.Errorf("%w: %s is one of %s", ErrBadInput, f.Name, strings.Join(f.Choices, ", "))
			}
		case "email":
			if _, err := mail.ParseAddress(v); err != nil {
				return fmt.Errorf("%w: %s is an email address", ErrBadInput, f.Name)
			}
		}
		if len(v) > 4096 || strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("%w: %s is one line of at most 4096 characters", ErrBadInput, f.Name)
		}
	}
	switch typ {
	case "slack", "telegram":
		if err := checkActions(typ, all); err != nil {
			return err
		}
	case "email":
		for _, a := range strings.Split(all["to"], ",") {
			if a = strings.TrimSpace(a); a != "" {
				if _, err := mail.ParseAddress(a); err != nil {
					return fmt.Errorf("%w: to is a list of email addresses separated by commas", ErrBadInput)
				}
			}
		}
	case "signal":
		if len(list(all["recipients"])) == 0 {
			return fmt.Errorf("%w: recipients is a list of phone numbers or group ids separated by commas", ErrBadInput)
		}
	case "home_assistant":
		if !notifyServiceRe.MatchString(all["service"]) {
			return fmt.Errorf("%w: service is the name of a notify action, such as mobile_app_my_phone", ErrBadInput)
		}
	case "serverchan":
		if strings.HasPrefix(strings.ToLower(all["send_key"]), "sctp") {
			return fmt.Errorf("%w: send_key is a ServerChan Turbo SendKey (SCT...); ServerChan 3 keys (sctp...) are not supported", ErrBadInput)
		}
	case "zulip":
		to := list(all["recipients"])
		if (strings.TrimSpace(all["channel"]) == "") == (len(to) == 0) {
			return fmt.Errorf("%w: zulip needs a channel, or recipients for a direct message, not both", ErrBadInput)
		}
		for _, a := range to {
			if _, err := mail.ParseAddress(a); err != nil {
				return fmt.Errorf("%w: recipients is a list of Zulip users' email addresses separated by commas", ErrBadInput)
			}
		}
	case "gorush":
		if len(list(all["device_tokens"])) == 0 {
			return fmt.Errorf("%w: device_tokens is a list of device tokens separated by commas", ErrBadInput)
		}
	case "threema":
		if !threemaGatewayRe.MatchString(strings.ToUpper(all["from"])) {
			return fmt.Errorf("%w: from is a Threema Gateway ID: * and seven letters or digits", ErrBadInput)
		}
		if !threemaIDRe.MatchString(strings.ToUpper(all["to"])) {
			return fmt.Errorf("%w: to is a Threema ID of eight letters or digits", ErrBadInput)
		}
	case "mailgun", "sendgrid", "resend", "brevo":
		// the sender may have a name, which an email field in a form would refuse
		if _, err := mail.ParseAddress(all["from"]); err != nil {
			return fmt.Errorf("%w: from is an email address, such as Beacon <alerts@example.com>", ErrBadInput)
		}
		to := list(all["to"])
		if len(to) == 0 || len(to) > maxRecipients || slices.ContainsFunc(to, func(a string) bool { _, err := mail.ParseAddress(a); return err != nil }) {
			return fmt.Errorf("%w: to is a list of at most %d email addresses separated by commas", ErrBadInput, maxRecipients)
		}
		if typ == "mailgun" && !domainRe.MatchString(all["domain"]) {
			return fmt.Errorf("%w: domain is your Mailgun sending domain, such as mg.example.com", ErrBadInput)
		}
	case "sevenio", "octopush", "smsc", "smseagle":
		to := list(all["to"])
		if len(to) == 0 || len(to) > maxRecipients || slices.ContainsFunc(to, func(n string) bool { return !phoneRe.MatchString(n) }) {
			return fmt.Errorf("%w: to is a list of at most %d phone numbers separated by commas, such as +15551234567", ErrBadInput, maxRecipients)
		}
	case "46elks":
		if !e164Re.MatchString(all["to"]) {
			return fmt.Errorf("%w: to is one phone number in international format, such as +46700000000", ErrBadInput)
		}
		if !elksSenderRe.MatchString(all["from"]) {
			return fmt.Errorf("%w: from is a name of 3 to 11 letters and digits beginning with a letter, or a phone number such as +46700000000", ErrBadInput)
		}
	case "techulus_push":
		if c := all["channel"]; c != "" && !techulusChannelRe.MatchString(c) {
			return fmt.Errorf("%w: channel is letters, digits and hyphens", ErrBadInput)
		}
	case "bitrix24":
		if !bitrixDialogRe.MatchString(all["dialog_id"]) {
			return fmt.Errorf("%w: dialog_id is chat and a group chat's number, sg and a project's, or a user's number", ErrBadInput)
		}
	case "apprise_api":
		key := strings.TrimSpace(all["config_key"])
		if (key == "") == (strings.TrimSpace(all["urls"]) == "") {
			return fmt.Errorf("%w: apprise_api needs a configuration key, or urls for a stateless call, not both", ErrBadInput)
		}
		if key != "" && !appriseKeyRe.MatchString(key) {
			return fmt.Errorf("%w: config_key is letters, digits, hyphens and underscores", ErrBadInput)
		}
	case "onebot":
		if !digitsRe.MatchString(all["target_id"]) {
			return fmt.Errorf("%w: target_id is a QQ number or a group number", ErrBadInput)
		}
	case "whapi":
		if !whapiToRe.MatchString(all["to"]) {
			return fmt.Errorf("%w: to is a phone number without +, or a chat id ending in @s.whatsapp.net or @g.us", ErrBadInput)
		}
	case "waha":
		if !wahaChatRe.MatchString(all["chat_id"]) {
			return fmt.Errorf("%w: chat_id is a chat id such as 15551234567@c.us, or ending in @g.us, @lid or @newsletter", ErrBadInput)
		}
	}
	return nil
}

// maxRecipients bounds the recipients of an email service's or an SMS gateway's channel.
const maxRecipients = 50

var (
	// notifyServiceRe is a Home Assistant notify action, with or without its domain.
	notifyServiceRe = regexp.MustCompile(`^(notify\.)?[a-z0-9_]+$`)
	// threemaGatewayRe is a Threema Gateway ID; threemaIDRe any Threema ID.
	threemaGatewayRe = regexp.MustCompile(`^\*[0-9A-Z]{7}$`)
	threemaIDRe      = regexp.MustCompile(`^[0-9A-Z*][0-9A-Z]{7}$`)
	// domainRe is a domain name; phoneRe a phone number, with or without +; e164Re one with it.
	domainRe = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?\.)+[A-Za-z]{2,63}$`)
	phoneRe  = regexp.MustCompile(`^\+?[0-9]{3,15}$`)
	e164Re   = regexp.MustCompile(`^\+[0-9]{6,15}$`)
	// elksSenderRe is a 46elks sender: a name of 3 to 11 letters and digits, or a number.
	elksSenderRe = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]{2,10}|\+[0-9]{6,15})$`)
	// techulusChannelRe is a Techulus Push channel; bitrixDialogRe a Bitrix24 chat (chat…), project
	// chat (sg…) or user.
	techulusChannelRe = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	bitrixDialogRe    = regexp.MustCompile(`^(chat|sg)?[0-9]{1,20}$`)
	appriseKeyRe      = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	digitsRe          = regexp.MustCompile(`^[0-9]{1,18}$`)
	// whapiToRe is Whapi.Cloud's recipient, as its API describes it; wahaChatRe a WAHA chat id.
	whapiToRe  = regexp.MustCompile(`^[0-9-]{9,31}(@[A-Za-z0-9_.]+)?$`)
	wahaChatRe = regexp.MustCompile(`^[0-9A-Za-z._-]{1,64}@(c\.us|g\.us|lid|newsletter)$`)
)

func (s *Service) seal(id string, values map[string]string) ([]byte, []string, error) {
	var names []string
	for k, v := range values {
		if v != "" {
			names = append(names, k)
		} else {
			delete(values, k)
		}
	}
	slices.Sort(names)
	if len(values) == 0 {
		return nil, []string{}, nil
	}
	raw, _ := json.Marshal(values)
	box, err := secrets.SealValue(s.aead, raw, sealDomain+"\x00"+id)
	return box, names, err
}

func (s *Service) unseal(c store.NotificationChannel) (map[string]string, error) {
	out := map[string]string{}
	if len(c.Secrets) == 0 {
		return out, nil
	}
	raw, err := secrets.UnsealValue(s.aead, c.Secrets, sealDomain+"\x00"+c.ID)
	if err != nil {
		return nil, errors.New("the channel's secrets cannot be opened with this master key")
	}
	return out, json.Unmarshal(raw, &out)
}

// fill reads a channel's form into the secrets it keeps (current, changed in place) and returns its
// settings, once both are checked for its type. A secret given replaces the one kept; one given as ""
// clears it, or with keep leaves it.
func fill(in Input, current map[string]string, keep bool) (map[string]string, error) {
	if _, ok := Providers[in.Type]; !ok {
		return nil, fmt.Errorf("%w: type is one of %s", ErrBadInput, strings.Join(Types, ", "))
	}
	for k, v := range in.Secrets {
		if !slices.ContainsFunc(Providers[in.Type], func(f Field) bool { return f.Name == k && f.Secret }) {
			return nil, unknownField(in.Type, "secret", k)
		}
		if v = strings.TrimSpace(v); v != "" || !keep {
			current[k] = v
		}
	}
	settings := map[string]string{}
	for k, v := range in.Settings {
		if v = strings.TrimSpace(v); v != "" {
			settings[k] = v
		}
	}
	all := maps.Clone(settings)
	maps.Copy(all, current)
	return settings, check(in.Type, settings, all)
}

// sameDestination reports whether a channel whose field f was was and is now still sends to the same
// server (secrets.SameDestination): f is an address, a setting or a secret of kind url, or the region
// whose server it goes to.
func sameDestination(f Field, was, now string) bool {
	switch {
	case f.Kind == "url":
		return secrets.SameDestination(was, now)
	case f.Name == "region":
		return was == now
	}
	return true
}

// Destination reports whether the field name of a channel of type typ says to which server its secrets go, and else
// whether it is a secret that goes to none, since it only signs. Of a field or a type there is not, it may.
func Destination(typ, name string) (destination, signs bool) {
	for _, f := range Providers[typ] {
		if f.Name == name {
			return f.Kind == "url" || f.Name == "region" || typ == "email" && (name == "host" || name == "port" || name == "security"), f.Signs
		}
	}
	return true, false
}

// SentTo is the server that a channel of type typ sends its secrets to, as its settings and secrets are filled in: a web
// address, and for email the mail server with its port. It is "" while the field that says it is empty. In the clear,
// whoever is on the way reads them. A secret that only signs goes to no server (Destination).
func SentTo(typ string, settings, secrets map[string]string) (address string, clear bool) {
	if typ == "email" {
		m := mailServer(settings)
		if m.Host == "" {
			return "", false
		}
		return net.JoinHostPort(m.Host, m.Port), m.Security == beaconmail.None
	}
	if typ == "slack" && actionsOn(settings) {
		return apiURLs["slack"], false
	}
	address = regional(typ, get(settings, "region", "us"))
	for _, f := range Providers[typ] {
		if f.Kind == "url" {
			address = cmp.Or(get(secrets, f.Name, ""), get(settings, f.Name, f.Default))
		}
	}
	return address, strings.HasPrefix(strings.ToLower(address), "http://")
}

// mailServer is where an email channel sends.
func mailServer(settings map[string]string) secrets.MailServer {
	return secrets.MailServer{Host: get(settings, "host", ""), Port: get(settings, "port", "587"), Security: get(settings, "security", "starttls")}
}

// carried names the secrets of the saved channel c (saved) that a form for it would send to another
// destination than the one they were saved for: the form changes where the channel sends and leaves those
// secrets to be the saved ones (left out, or with keep given empty). A secret that only signs (Signs) is
// never sent, and stays.
func carried(in Input, c store.NotificationChannel, saved map[string]string, keep bool) []string {
	kept := func(name string) bool {
		v, given := in.Secrets[name]
		return !given || keep && strings.TrimSpace(v) == ""
	}
	moved := c.Type == "email" && !mailServer(c.Settings).Same(mailServer(in.Settings))
	for _, f := range Providers[c.Type] {
		if f.Secret {
			moved = moved || !kept(f.Name) && !sameDestination(f, saved[f.Name], strings.TrimSpace(in.Secrets[f.Name]))
		} else {
			moved = moved || !sameDestination(f, get(c.Settings, f.Name, f.Default), get(in.Settings, f.Name, f.Default))
		}
	}
	if !moved {
		return nil
	}
	var names []string
	for _, f := range Providers[c.Type] {
		if f.Secret && !f.Signs && saved[f.Name] != "" && kept(f.Name) {
			names = append(names, f.Name)
		}
	}
	return names
}

// errCarried refuses a form that would send a saved channel's secrets to another destination.
func errCarried(names []string) error {
	return fmt.Errorf("%w: "+secrets.GiveAgain, ErrBadInput, strings.Join(names, ", "))
}

// Save adds a channel (no id: one made from its name) or changes one (id given and existing, when
// existing is true). Secrets left out keep their values, while the channel sends where it did: a change
// of its destination gives the secrets again (carried). Who pressed a button is what the chat's server
// says, and a recipient's press acts as that person, so only who administers has Beacon ask another server
// than the chat's own (actionsElsewhere), or changes the bot it asks there (ErrPresses). Without if_version
// it is made again when the channel changed meanwhile, so that a value the vault gave it is not undone.
func (s *Service) Save(ctx context.Context, who Actor, in Input, existing bool) (View, error) {
	for n := 1; ; n++ {
		v, err := s.save(ctx, who, in, existing)
		if !errors.Is(err, store.ErrConflict) {
			return v, err
		}
		if !existing || in.IfVersion != nil || n == linkTries {
			return View{}, ErrChanged
		}
	}
}

// save is Save once. store.ErrConflict: the channel changed since it was read.
func (s *Service) save(ctx context.Context, who Actor, in Input, existing bool) (View, error) {
	in.Name, in.Type = strings.TrimSpace(in.Name), strings.ToLower(strings.TrimSpace(in.Type))
	if in.Name == "" || len(in.Name) > 100 || strings.ContainsAny(in.Name, "\r\n") {
		return View{}, fmt.Errorf("%w: give the channel a name of at most 100 characters", ErrBadInput)
	}
	now := s.d.Now()
	c := store.NotificationChannel{Created: now}
	if existing {
		old, ok := s.d.Store.Channel(in.ID)
		if !ok {
			return View{}, fmt.Errorf("%w: %q", ErrNotFound, in.ID)
		}
		if store.CheckVersion(in.IfVersion, old.Version) != nil {
			return View{}, ErrChanged
		}
		c = old
		if in.Type == "" {
			in.Type = c.Type
		}
		if in.Type != c.Type {
			return View{}, fmt.Errorf("%w: a channel's type cannot change; add another channel", ErrBadInput)
		}
	} else {
		in.IfVersion = nil
		if in.ID == "" {
			in.ID = s.freeID(in.Name)
		}
		if !idRe.MatchString(in.ID) {
			return View{}, errID
		}
		if _, taken := s.d.Store.Channel(in.ID); taken {
			return View{}, fmt.Errorf("%w: %q", ErrExists, in.ID)
		}
		c.ID = in.ID
	}
	current, err := s.unseal(c)
	if err != nil {
		return View{}, err
	}
	was, read := c, c.Version
	given, err := in.takeLinked(now)
	if err != nil {
		return View{}, err
	}
	if existing { // what is stored is the channel as it was read, or not at all
		for name, v := range in.Linked {
			if err := v.Fits(s.placeAt(c, name, current)); err != nil {
				return View{}, err
			}
		}
	}
	for name, v := range in.Secrets {
		if _, linked := given[name]; !linked && strings.TrimSpace(v) != "" {
			given[name] = store.SecretSource{By: who.Name, At: now}
		}
	}
	if names := carried(in, c, current, false); existing && len(names) > 0 {
		return View{}, errCarried(names)
	}
	saved := maps.Clone(current)
	settings, err := fill(in, current, false)
	if err != nil {
		return View{}, err
	}
	if !who.Administers && actionsElsewhere(in.Type, settings) &&
		(!actionsElsewhere(in.Type, c.Settings) || telegramAPI(settings) != telegramAPI(c.Settings) || saved["bot_token"] != current["bot_token"]) {
		return View{}, ErrPresses
	}
	moved := !maps.Equal(saved, current) || !maps.Equal(c.Settings, settings)
	in.TitleTemplate, in.BodyTemplate = strings.TrimSpace(in.TitleTemplate), strings.TrimRightFunc(in.BodyTemplate, unicode.IsSpace)
	if err := CheckTemplates(in.TitleTemplate, in.BodyTemplate); err != nil {
		return View{}, err
	}
	box, names, err := s.seal(c.ID, current)
	if err != nil {
		return View{}, err
	}
	c.Name, c.Type, c.Settings, c.Secrets, c.SecretFields = in.Name, in.Type, settings, box, names
	c.Sources = s.sources(was, c, saved, current, given)
	c.Default, c.Disabled, c.Updated, c.By = in.Default, in.Disabled, now, who.Name
	if in.Every != nil {
		c.Every = *in.Every
	}
	c.TitleTemplate, c.BodyTemplate = in.TitleTemplate, in.BodyTemplate
	if c.Severities, c.Hours, err = checkLimits(in.Severities, in.Hours); err != nil {
		return View{}, err
	}
	applied := ""
	if in.ApplyToAll && s.d.Apply != nil {
		// first, as a refusal of what is saved already would have whoever reads it save the channel again
		if err := s.d.Apply(store.Rehearsal(ctx), who, c.ID); err != nil {
			return View{}, err
		}
		applied = c.ID
	}
	if store.Rehearsing(ctx) {
		return View{ID: c.ID, Name: c.Name, Type: c.Type}, nil
	}
	action := "channel_add"
	if existing {
		action = "channel_change"
	}
	warning := s.Watch()
	err = s.change(c.ID, &c, applied, func() error {
		// by the version it was read at, whether or not the form names one: a value the vault gave it since stays
		return s.d.Store.PutChannel(c, &read, store.AuditEntry{Time: now, Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: action, Target: c.ID, Detail: c.Type + ": " + c.Name})
	})
	if err != nil {
		return View{}, err
	}
	s.echo(ctx, i18n.T(s.lang(), "%s saved notification channel %s (%s) via %s", who.Name, c.Name, c.Type, who.Via))
	if applied != "" {
		if err := s.d.Apply(ctx, who, c.ID); err != nil { // the monitors changed since
			return View{}, fmt.Errorf("%w: %w", ErrNotApplied, err)
		}
	}
	if existing && moved {
		_ = s.d.Store.ClearChannelFailure(c.ID) // where it sends now has failed nothing yet
	}
	v, err := s.Get(c.ID)
	v.Warning = warning()
	return v, err
}

// Delete removes a channel and what waits for it, and says which critical alerts reach nobody without it
// (Watch). Monitors that named it keep the name, which then tells nothing; the configuration's checks do
// not refuse it.
func (s *Service) Delete(ctx context.Context, who Actor, id string) (string, error) {
	c, ok := s.d.Store.Channel(id)
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	warning := s.Watch()
	if err := s.change(id, nil, "", func() error {
		return s.d.Store.DeleteChannel(id, store.AuditEntry{Time: s.d.Now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "channel_remove", Target: id, Detail: c.Type + ": " + c.Name})
	}); errors.Is(err, store.ErrConflict) {
		return "", ErrChanged
	} else if err != nil {
		return "", err
	}
	s.echo(ctx, i18n.T(s.lang(), "%s removed notification channel %s via %s", who.Name, c.Name, who.Via))
	return warning(), nil
}

// testTimeout is how long a test may take.
const testTimeout = 20 * time.Second

// TestResult is what a test of a channel found.
type TestResult struct {
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"duration_ms"`
}

// Test sends a test message through a channel at once, and says how it went. The error names the
// provider's answer, never an address or a secret.
func (s *Service) Test(ctx context.Context, who Actor, id string) (TestResult, error) {
	c, ok := s.d.Store.Channel(id)
	if !ok {
		return TestResult{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	sec, err := s.unseal(c)
	if err != nil {
		return TestResult{OK: false, Error: err.Error()}, nil //nolint:nilerr // secrets that cannot be opened fail the test, which says why
	}
	res := s.test(ctx, who, c.ID, c.Name, c.Type, c.Settings, sec, "")
	if res.OK {
		_ = s.d.Store.ClearChannelFailure(c.ID)
	}
	return res, nil
}

// TestForm sends a test message with a channel's form as it stands, before it is saved, as Test does:
// its type, settings and secrets, checked as a save checks them. With the id of a saved channel, a
// secret left empty is the channel's own and the type is the channel's, while the form sends where the
// channel does: one that changes an address gives the secrets again (carried). Nothing is saved.
func (s *Service) TestForm(ctx context.Context, who Actor, in Input) (TestResult, error) {
	in.Name, in.Type = strings.TrimSpace(in.Name), strings.ToLower(strings.TrimSpace(in.Type))
	if len(in.Name) > 100 || strings.ContainsAny(in.Name, "\r\n") {
		return TestResult{}, fmt.Errorf("%w: give the channel a name of at most 100 characters", ErrBadInput)
	}
	if len(in.VaultSecrets) > 0 { // the vault records where a value goes, and this is no place of its
		return TestResult{}, fmt.Errorf("%w: a secret from the vault is tested once the channel is saved", ErrBadInput)
	}
	sec := map[string]string{}
	if in.ID != "" {
		c, ok := s.d.Store.Channel(in.ID)
		if !ok {
			return TestResult{}, fmt.Errorf("%w: %q", ErrNotFound, in.ID)
		}
		if in.Type == "" {
			in.Type = c.Type
		}
		if in.Type != c.Type {
			return TestResult{}, fmt.Errorf("%w: a channel's type cannot change; add another channel", ErrBadInput)
		}
		if in.Name == "" {
			in.Name = c.Name
		}
		var err error
		if sec, err = s.unseal(c); err != nil {
			return TestResult{OK: false, Error: err.Error()}, nil //nolint:nilerr // as in Test
		}
		if names := carried(in, c, sec, true); len(names) > 0 {
			return TestResult{}, errCarried(names)
		}
	}
	settings, err := fill(in, sec, true)
	if err != nil {
		return TestResult{}, err
	}
	if in.Name == "" {
		in.Name = in.Type
	}
	return s.test(ctx, who, in.ID, in.Name, in.Type, settings, sec, unsavedForm), nil
}

// test sends the test message and records it in the audit log (on target, with how it went after
// note), never with a secret.
func (s *Service) test(ctx context.Context, who Actor, target, name, typ string, settings, sec map[string]string, note string) TestResult {
	return s.try(ctx, who, target, name, typ, note, slices.Collect(maps.Values(sec)), func(ctx context.Context, m Message) error {
		if err := Send(ctx, typ, settings, sec, m); err != nil {
			return err
		}
		all := map[string]string{}
		maps.Copy(all, settings)
		maps.Copy(all, sec)
		return testActions(ctx, typ, all) // the presses of its buttons can come back
	})
}

// try is test for any way of sending the message; secrets are what no error may show.
func (s *Service) try(ctx context.Context, who Actor, target, name, typ, note string, secrets []string, send func(context.Context, Message) error) TestResult {
	now := s.d.Now()
	m := Message{Event: "test", Title: i18n.T(s.lang(), "Test from Beacon"), Text: i18n.T(s.lang(), "%s sent this test to notification channel %s.", who.Name, i18n.T(s.lang(), name)),
		At: now, Delivery: newID()}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	err := send(ctx, m)
	res := TestResult{OK: err == nil, DurationMS: time.Since(start).Milliseconds()}
	result := "ok"
	if err != nil {
		res.Error = bridge.NoticeError(err, secrets...)
		result = "failed: " + res.Error
		if who.Via == store.ViaInput { // a provider may repeat what a person filled in, in words of its own
			result = "failed"
		}
	}
	if note != "" {
		result = note + typ + ": " + name + ": " + result
	} else if _, rule := ruleNames[typ]; rule {
		result = typ + ": " + name + ": " + result
	}
	_ = s.d.Store.Audit(store.AuditEntry{Time: now, Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "channel_test", Target: target, Detail: result})
	return res
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// lang is the language the channels speak: the chat's.
func (s *Service) lang() i18n.Lang {
	if s.d.Lang == nil {
		return i18n.EN
	}
	return s.d.Lang()
}

func (s *Service) echo(ctx context.Context, text string) {
	if s.d.Bridge != nil {
		s.d.Bridge.Echo(ctx, text)
	}
}
