package channels

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// A channel's secret may come from an item of the vault (vault.LinkPlace). The channel keeps its copy with the
// others and sends with that, whether or not the vault is open. Each secret is a place of its own, CHANNEL/FIELD,
// and is bound to where that secret goes: another server ends its link, as typing the secret does.

// LinkKind is what the vault calls these places.
const LinkKind = "channel"

// linkSeal is the domain of the key that digests what a secret is bound to.
const linkSeal = "beacon/notification-channels/links/v1"

// linkTries is how often a channel that changes meanwhile is read again.
const linkTries = 5

// PlaceID is the place of a channel's secret.
func PlaceID(channel, field string) string { return channel + "/" + field }

// LinkPlace is the channels' secrets as the vault pushes to them.
func (s *Service) LinkPlace() vault.LinkPlace { return linkPlace{s} }

type linkPlace struct{ s *Service }

// userSetting is the setting of a type that is the user name its password goes with, or "".
func userSetting(typ, field string) string {
	if field != "password" {
		return ""
	}
	for _, f := range Providers[typ] {
		if f.Name == "username" || f.Name == "login" {
			return f.Name
		}
	}
	return ""
}

func isSecret(typ, field string) bool {
	return slices.ContainsFunc(Providers[typ], func(f Field) bool { return f.Name == field && f.Secret })
}

// linkable refuses the secrets that no item may give. Whoever changes a bot that is asked at another server than its
// chat's own chooses who presses the buttons, which takes who administers (ErrPresses); an item is changed by others.
func linkable(typ string, settings map[string]string, field string) error {
	if field == "bot_token" && actionsElsewhere(typ, settings) {
		return vault.InvalidLink("bot_token of a channel with actions on and an api_url of its own is not linked: whoever changes the item would change who presses the buttons")
	}
	return nil
}

// goesTo is where the secret field of a channel of type typ goes with settings, as people read it: the server, or the
// kind of service when its address is a secret.
func goesTo(typ string, settings map[string]string, field string) string {
	service := strings.ReplaceAll(typ, "_", " ")
	address, _ := SentTo(typ, settings, nil)
	if typ == "slack" { // a bot's tokens, whether or not its actions are on
		address = apiURLs["slack"]
	}
	if itself, _ := Destination(typ, field); itself {
		return service
	}
	if typ != "email" {
		address = secrets.ServerOf(address)
	}
	return cmp.Or(address, service)
}

// boundTo is goesTo for the secret field of c, and a digest of all that makes it the same place: the server too when
// that is a secret, and those the value of field names itself.
func (s *Service) boundTo(c store.NotificationChannel, sec map[string]string, field string) (destination, registration string) {
	address, clear := SentTo(c.Type, c.Settings, sec)
	if itself, _ := Destination(c.Type, field); itself {
		address, clear = sec[field], false
	} else if c.Type == "slack" {
		address, clear = apiURLs["slack"], false
	}
	server := address
	if c.Type != "email" {
		server = secrets.ServerOf(address)
	}
	parts := []string{c.Created.UTC().Format(time.RFC3339Nano), c.Type, server, strconv.FormatBool(clear)}
	if c.Type == "apprise_api" && field == "urls" {
		parts = append(parts, appriseServers(sec[field])...)
	}
	m := hmac.New(sha256.New, s.linkMAC)
	for _, part := range parts {
		_, _ = m.Write([]byte(part + "\x00"))
	}
	return goesTo(c.Type, c.Settings, field), hex.EncodeToString(m.Sum(nil))
}

// appriseServers are the servers that the URLs given to an Apprise server lead to, which it sends to in its turn. Of
// each it is all but the user and the path: the query may name a server too. What does not read as one plain URL is
// taken whole.
func appriseServers(urls string) []string {
	var out []string
	for _, u := range strings.FieldsFunc(urls, func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) }) {
		scheme, rest, ok := strings.Cut(u, "://")
		if !ok || strings.Contains(rest, "://") || strings.ContainsAny(rest, "\\#") {
			out = append(out, u)
			continue
		}
		rest, query, _ := strings.Cut(rest, "?")
		host, _, _ := strings.Cut(rest, "/")
		out = append(out, strings.ToLower(scheme+"://"+host[strings.LastIndexByte(host, '@')+1:])+"?"+query)
	}
	return out
}

// Destinations are where the secrets of a channel of type typ go with settings, by the field, whether they are set or
// not: what who links one to a vault item says they saw.
func Destinations(typ string, settings map[string]string) map[string]string {
	out := map[string]string{}
	for _, f := range Providers[typ] {
		if f.Secret {
			out[f.Name] = goesTo(typ, settings, f.Name)
		}
	}
	return out
}

// sources says where each secret of c came from, once c is saved in place of was: this change gives those of given.
// Another keeps its source, but not its link when it goes elsewhere now, or when the user name that came with it was
// changed.
func (s *Service) sources(was, c store.NotificationChannel, before, now map[string]string, given map[string]store.SecretSource) map[string]store.SecretSource {
	out := map[string]store.SecretSource{}
	for name, value := range now {
		if value == "" {
			continue
		}
		src, isGiven := given[name]
		if src.Link == "" && !isGiven {
			src = was.Sources[name]
		}
		if src.Link != "" && !isGiven {
			d, r := s.boundTo(was, before, name)
			dNow, rNow := s.boundTo(c, now, name)
			user := userSetting(c.Type, name)
			if d != dNow || r != rNow || src.User && was.Settings[user] != c.Settings[user] || linkable(c.Type, c.Settings, name) != nil {
				src = src.Unlinked()
			}
		}
		if src != (store.SecretSource{}) {
			out[name] = src
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// takeLinked puts the values of the items in, to be saved like typed ones, and says where they came from.
func (in *Input) takeLinked(now time.Time) (map[string]store.SecretSource, error) {
	given := map[string]store.SecretSource{}
	for _, name := range slices.Sorted(maps.Keys(in.VaultSecrets)) {
		if _, typed := in.Secrets[name]; typed {
			return nil, fmt.Errorf("%w: give %s in secrets or in vault_secrets, not in both", ErrBadInput, name)
		}
		if _, ok := in.Linked[name]; !ok {
			return nil, fmt.Errorf("%w: %s comes from the vault only with a link", ErrBadInput, name)
		}
	}
	if len(in.Linked) == 0 {
		return given, nil
	}
	in.Settings, in.Secrets = cloned(in.Settings), cloned(in.Secrets)
	for name, v := range in.Linked {
		if err := linkable(in.Type, in.Settings, name); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrBadInput, err)
		}
		if strings.TrimSpace(v.Fields[name]) == "" {
			return nil, fmt.Errorf("%w: the item has nothing for %s", ErrBadInput, name)
		}
		in.Secrets[name] = v.Fields[name]
		src := store.SecretSource{Link: v.Link, By: v.By, At: now}
		if user, has := v.Fields["username"]; has && userSetting(in.Type, name) != "" {
			in.Settings[userSetting(in.Type, name)], src.User = strings.TrimSpace(user), true
		}
		given[name] = src
	}
	return given, nil
}

func cloned(m map[string]string) map[string]string {
	if m = maps.Clone(m); m == nil {
		m = map[string]string{}
	}
	return m
}

// LinkInputs are the links a save of in makes, by the secret's name: what vault_secrets says, with the user name of a
// password left out where the form gives another than the channel has. The channel's id is known from here on.
func (s *Service) LinkInputs(in *Input, existing bool) (map[string]vault.LinkInput, error) {
	in.Name, in.Type = strings.TrimSpace(in.Name), strings.ToLower(strings.TrimSpace(in.Type))
	var had store.NotificationChannel
	if existing {
		var ok bool
		if had, ok = s.d.Store.Channel(in.ID); !ok {
			return nil, fmt.Errorf("%w: %q", ErrNotFound, in.ID)
		}
		if in.Type == "" {
			in.Type = had.Type
		}
	} else if in.ID == "" {
		in.ID = s.freeID(in.Name)
	}
	if !idRe.MatchString(in.ID) {
		return nil, errID
	}
	out := map[string]vault.LinkInput{}
	for name, from := range in.VaultSecrets {
		if _, typed := in.Secrets[name]; typed {
			return nil, fmt.Errorf("%w: give %s in secrets or in vault_secrets, not in both", ErrBadInput, name)
		}
		if _, ok := Providers[in.Type]; ok && !isSecret(in.Type, name) {
			return nil, unknownField(in.Type, "secret", name)
		}
		if from.Item == "" {
			return nil, fmt.Errorf("%w: vault_secrets.%s needs a vault_item", ErrBadInput, name)
		}
		if err := linkable(in.Type, in.Settings, name); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrBadInput, err)
		}
		asked := cloned(from.Fields)
		if user := userSetting(in.Type, name); user != "" {
			if typed := strings.TrimSpace(in.Settings[user]); typed != "" && typed != had.Settings[user] {
				if asked["username"] != "" {
					return nil, fmt.Errorf("%w: give %s in settings or from the item, not both", ErrBadInput, user)
				}
				asked["username"] = ""
			}
		}
		from.Fields = asked
		out[name] = from.Input(LinkKind, PlaceID(in.ID, name), placeName(in.Name, in.Type, name))
	}
	return out, nil
}

// Linked are the places of a channel whose secrets have a link's mark.
func (s *Service) Linked(id string) []string {
	c, _ := s.d.Store.Channel(id)
	var out []string
	for name, src := range c.Sources {
		if src.Link != "" {
			out = append(out, PlaceID(id, name))
		}
	}
	slices.Sort(out)
	return out
}

// placeName is what people call a channel's secret: the channel, with which of its secrets when it may have several.
func placeName(channel, typ, field string) string {
	n := 0
	for _, f := range Providers[typ] {
		if f.Secret {
			n++
		}
	}
	if n < 2 {
		return channel
	}
	return channel + " / " + strings.ReplaceAll(field, "_", " ")
}

// find is the channel and the field that a place is about, with the channel's secrets.
func (s *Service) find(id string) (c store.NotificationChannel, field string, sec map[string]string, err error) {
	channel, field, _ := strings.Cut(id, "/")
	c, err = s.d.Store.FindChannel(channel)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return c, "", nil, vault.Unread(err)
	}
	if err != nil || !isSecret(c.Type, field) {
		return c, "", nil, vault.ErrNoPlace
	}
	sec, err = s.unseal(c)
	return c, field, sec, err
}

func (s *Service) placeAt(c store.NotificationChannel, field string, sec map[string]string) vault.At {
	src := c.Sources[field]
	at := vault.At{ID: PlaceID(c.ID, field), Name: placeName(c.Name, c.Type, field), Link: src.Link, SetBy: src.By, SetAt: src.At, Version: c.Version}
	at.Destination, at.Registration = s.boundTo(c, sec, field)
	return at
}

func (p linkPlace) Describe(id string) (vault.At, error) {
	c, field, sec, err := p.s.find(id)
	if err != nil {
		return vault.At{}, err
	}
	return p.s.placeAt(c, field, sec), nil
}

func (p linkPlace) List() ([]vault.At, error) {
	all, err := p.s.d.Store.FindChannels()
	if err != nil {
		return nil, err
	}
	out := []vault.At{}
	for _, c := range all {
		sec, err := p.s.unseal(c)
		if err != nil {
			continue // it sends with none of them
		}
		for _, field := range c.SecretFields {
			out = append(out, p.s.placeAt(c, field, sec))
		}
	}
	return out, nil
}

// Takes has a password come with its user name, unless username is given as "": the form then has another.
func (p linkPlace) Takes(id, _ string, asked map[string]string) ([]vault.LinkField, error) {
	channel, field, ok := strings.Cut(id, "/")
	if !ok {
		return nil, vault.InvalidLink("a channel's secret is CHANNEL/FIELD")
	}
	if c, ok := p.s.d.Store.Channel(channel); ok {
		if err := linkable(c.Type, c.Settings, field); err != nil {
			return nil, err
		}
	}
	want := []vault.LinkField{{To: field, Sealed: true}}
	if field == "password" {
		if user, given := asked["username"]; given && strings.TrimSpace(user) == "" {
			asked = maps.Clone(asked)
			delete(asked, "username")
		} else {
			want = append(want, vault.LinkField{To: "username", From: "username", Optional: true})
		}
	}
	return vault.LinkFields(asked, want...)
}

func (p linkPlace) MayChange(who store.Principal, id string) error {
	_, _, _, err := p.s.find(id)
	switch {
	case errors.Is(err, vault.ErrNoPlace), !who.Has("config:write") && !who.Has("status:read"):
		return vault.ErrNoPlace
	case !who.Has("config:write"):
		return vault.ErrDenied
	case errors.Is(err, vault.ErrPlaceUnread):
		return err
	}
	return nil // secrets that cannot be opened now are Apply's to say
}

// Apply saves the value as a change of the channel does: checked for its type, its version moved, and the other
// secrets kept where they went.
func (p linkPlace) Apply(ctx context.Context, id string, v vault.LinkValue) error {
	return p.change(ctx, id, func(c *store.NotificationChannel, field string, sec map[string]string) (store.AuditEntry, error) {
		s := p.s
		if err := v.Fits(s.placeAt(*c, field, sec)); err != nil {
			return store.AuditEntry{}, err
		}
		in := Input{Type: c.Type, Settings: c.Settings, Linked: map[string]vault.LinkValue{field: v}}
		given, err := in.takeLinked(s.d.Now())
		if err != nil {
			return store.AuditEntry{}, err
		}
		next, filled := *c, maps.Clone(sec)
		next.Settings, filled[field] = in.Settings, strings.TrimSpace(in.Secrets[field])
		if err := v.Stays(s.placeAt(next, field, filled)); err != nil {
			return store.AuditEntry{}, err
		}
		if names := carried(in, *c, sec, true); len(names) > 0 {
			return store.AuditEntry{}, errCarried(names)
		}
		was, before := *c, maps.Clone(sec)
		if c.Settings, err = fill(in, sec, false); err != nil {
			return store.AuditEntry{}, err
		}
		if c.Secrets, c.SecretFields, err = s.seal(c.ID, sec); err != nil {
			return store.AuditEntry{}, err
		}
		c.Sources, c.By = s.sources(was, *c, before, sec, given), v.By
		return store.AuditEntry{Actor: v.By, Detail: field + " from the vault"}, nil
	})
}

func (p linkPlace) Clear(ctx context.Context, id, link string) error {
	return p.change(ctx, id, func(c *store.NotificationChannel, field string, _ map[string]string) (store.AuditEntry, error) {
		src := c.Sources[field]
		if link == "" || src.Link != link {
			return store.AuditEntry{}, errSame
		}
		c.Sources = maps.Clone(c.Sources)
		c.Sources[field] = src.Unlinked()
		return store.AuditEntry{Actor: "beacon", Detail: field + " no longer from the vault"}, nil
	})
}

// errSame is a change that changes nothing.
var errSame = errors.New("nothing to change")

// change stores what edit makes of the channel of a place, read again when somebody changed it meanwhile.
func (p linkPlace) change(ctx context.Context, id string, edit func(c *store.NotificationChannel, field string, sec map[string]string) (store.AuditEntry, error)) error {
	s := p.s
	for n := 1; ; n++ {
		c, field, sec, err := s.find(id)
		if err != nil {
			return err
		}
		version := c.Version
		entry, err := edit(&c, field, sec)
		if errors.Is(err, errSame) {
			return nil
		}
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			return err
		}
		c.Updated = s.d.Now()
		entry.Time, entry.Via, entry.Action, entry.Target, entry.Detail = c.Updated, "vault", "channel_change", c.ID, c.Type+": "+c.Name+": "+entry.Detail
		if err = s.d.Store.PutChannel(c, &version, entry); err == nil {
			_ = s.d.Store.ClearChannelFailure(c.ID) // what it sends with now has failed nothing yet
			return nil
		}
		if !errors.Is(err, store.ErrConflict) || n == linkTries {
			return err
		}
	}
}
