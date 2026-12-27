package channels

import (
	"context"
	"errors"
	"testing"

	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/vault"
)

func linkedGotify(server string) Input {
	return Input{ID: "phones", Name: "Phones", Type: "gotify", Settings: map[string]string{"server_url": server},
		VaultSecrets: map[string]vault.FromItem{"app_token": {Item: "item"}},
		Linked:       map[string]vault.LinkValue{"app_token": {Link: "link-1", First: true, Fields: map[string]string{"app_token": "the-first-token"}, By: "alice"}}}
}

func pushed(t *testing.T, s *Service, id, value string) error {
	t.Helper()
	at, err := s.LinkPlace().Describe(id)
	if err != nil {
		t.Fatal(err)
	}
	_, field, _, _ := s.find(id)
	return s.LinkPlace().Apply(context.Background(), id, vault.LinkValue{Link: at.Link, Destination: at.Destination, Registration: at.Registration,
		Fields: map[string]string{field: value}, By: "bob"})
}

func secretOf(t *testing.T, s *Service, channel, field string) string {
	t.Helper()
	c, _ := s.d.Store.Channel(channel)
	sec, err := s.unseal(c)
	if err != nil {
		t.Fatal(err)
	}
	return sec[field]
}

// TestSaveKeepsWhatIsPushedMeanwhile: a value the vault brings between a form's reading and its writing is not undone
// by it: the save is made again, or refused when it says which version it was made from.
func TestSaveKeepsWhatIsPushedMeanwhile(t *testing.T) {
	s, _, _ := newService(t, nil)
	who := Actor{Name: "alice", Via: "api"}
	if _, err := s.Save(t.Context(), who, linkedGotify("https://push.example.com"), false); err != nil {
		t.Fatal(err)
	}
	form := Input{ID: "phones", Name: "All phones", Type: "gotify", Settings: map[string]string{"server_url": "https://push.example.com"}}
	meanwhile := func(value string) {
		s.d.Monitors = func() []monitor.Monitor { // read as the save is about to be written
			s.d.Monitors = nil
			if err := pushed(t, s, "phones/app_token", value); err != nil {
				t.Error(err)
			}
			return nil
		}
	}
	meanwhile("the-second-token")
	if v, err := s.Save(t.Context(), who, form, true); err != nil || v.Name != "All phones" {
		t.Fatalf("%+v %v", v, err)
	}
	if got := secretOf(t, s, "phones", "app_token"); got != "the-second-token" || len(s.Linked("phones")) != 1 {
		t.Errorf("the save undid the push: %q", got)
	}
	c, _ := s.d.Store.Channel("phones")
	form.IfVersion = &c.Version
	meanwhile("the-third-token")
	if _, err := s.Save(t.Context(), who, form, true); !errors.Is(err, ErrChanged) {
		t.Errorf("a save from an earlier version: %v", err)
	}
	if got := secretOf(t, s, "phones", "app_token"); got != "the-third-token" {
		t.Errorf("the save undid the push: %q", got)
	}
}

// TestPlacesOfAChannel: what a link of each kind of secret is bound to, and what ends it. A path is not told, a
// server that is a secret is not named, and Slack's tokens go to Slack wherever its webhook leads.
func TestPlacesOfAChannel(t *testing.T) {
	s, _, _ := newService(t, nil)
	who := Actor{Name: "alice", Via: "api"}
	mark := func(id string, fields map[string]string) vault.LinkValue {
		return vault.LinkValue{Link: "link of " + id, First: true, Fields: fields, By: "alice"}
	}
	for _, x := range []struct {
		typ                 string
		settings, typed     map[string]string
		field, value        string
		destination         string
		stays               Input // a change with which the link stays
		ends                Input // and one that ends it, though the secret is kept
		user, itsUser, name string
	}{
		{typ: "gotify", settings: map[string]string{"server_url": "https://push.example.com/a"}, field: "app_token", value: "a-token", destination: "https://push.example.com", name: "Ops",
			stays: Input{Settings: map[string]string{"server_url": "https://PUSH.example.com:443/b"}}},
		{typ: "webhook", typed: map[string]string{"url": "https://hook.example.com/secret-path"}, field: "signing_secret", value: "0123456789abcdef0123456789abcdef", destination: "webhook", name: "Ops / signing secret",
			stays: Input{Secrets: map[string]string{"url": "https://hook.example.com/another-path"}}, ends: Input{Secrets: map[string]string{"url": "https://other.example.com/"}}},
		{typ: "webhook", typed: map[string]string{"signing_secret": "0123456789abcdef0123456789abcdef"}, field: "url", value: "https://hook.example.com/secret-path", destination: "webhook", name: "Ops / url",
			stays: Input{Secrets: map[string]string{"signing_secret": "fedcba9876543210fedcba9876543210"}}},
		{typ: "slack", settings: map[string]string{"channel_id": "C012345"}, typed: map[string]string{"webhook_url": "https://hooks.slack.com/services/x"}, field: "bot_token", value: "xoxb-1", destination: "https://slack.com", name: "Ops / bot token",
			stays: Input{Settings: map[string]string{"channel_id": "C012345"}, Secrets: map[string]string{"webhook_url": "https://hooks.slack.com/services/y"}}},
		{typ: "email", settings: map[string]string{"host": "smtp.example.com", "from": "beacon@example.com", "to": "ops@example.com"}, field: "password", value: "a-password", destination: "smtp.example.com:587", name: "Ops",
			user: "username", itsUser: "beacon",
			stays: Input{Settings: map[string]string{"host": "smtp.example.com", "from": "alerts@example.com", "to": "ops@example.com", "username": "beacon", "security": "starttls"}},
			ends:  Input{Settings: map[string]string{"host": "smtp.example.com", "from": "beacon@example.com", "to": "ops@example.com", "username": "somebody"}}},
		{typ: "smsc", settings: map[string]string{"to": "+15551234567"}, field: "password", value: "a-password", destination: "https://smsc.ru", name: "Ops", user: "login", itsUser: "beacon",
			stays: Input{Settings: map[string]string{"to": "+15557654321", "login": "beacon"}}, ends: Input{Settings: map[string]string{"to": "+15557654321", "login": "somebody"}}},
	} {
		t.Run(x.typ+" "+x.field, func(t *testing.T) {
			id := slug("ops-" + x.typ + "-" + x.field)
			fields := map[string]string{x.field: x.value}
			if x.user != "" {
				fields["username"] = x.itsUser
			}
			linked := func(more Input) Input {
				more.ID, more.Name, more.Type = id, "Ops", x.typ
				more.VaultSecrets = map[string]vault.FromItem{x.field: {Item: "item"}}
				more.Linked = map[string]vault.LinkValue{x.field: mark(id, fields)}
				return more
			}
			if _, err := s.Save(t.Context(), who, linked(Input{Settings: x.settings, Secrets: x.typed}), false); err != nil {
				t.Fatal(err)
			}
			at, err := s.LinkPlace().Describe(PlaceID(id, x.field))
			if err != nil || at.Destination != x.destination || at.Name != x.name || at.Link != "link of "+id || at.SetBy != "alice" || at.SetAt.IsZero() {
				t.Fatalf("%+v %v", at, err)
			}
			if c, _ := s.d.Store.Channel(id); x.user != "" && c.Settings[x.user] != x.itsUser {
				t.Errorf("the user name: %v", c.Settings)
			}
			change := func(in Input) vault.At {
				t.Helper()
				in.ID, in.Name, in.Type = id, "Ops", x.typ
				if _, err := s.Save(t.Context(), who, in, true); err != nil {
					t.Fatal(err)
				}
				at, _ := s.LinkPlace().Describe(PlaceID(id, x.field))
				return at
			}
			if now := change(x.stays); now.Link != at.Link || now.Registration != at.Registration {
				t.Errorf("a change that sends it nowhere else: %+v, was %+v", now, at)
			}
			if x.ends.Settings == nil && x.ends.Secrets == nil {
				return
			}
			if now := change(x.ends); now.Link != "" {
				t.Errorf("it is sent elsewhere, or with another user name, and still linked: %+v", now)
			}
			if got := secretOf(t, s, id, x.field); got != x.value {
				t.Errorf("the secret is %q", got)
			}
			if err := s.LinkPlace().Apply(t.Context(), at.ID, vault.LinkValue{Link: at.Link, Destination: at.Destination, Registration: at.Registration, Fields: fields}); !errors.Is(err, vault.ErrPlaceTaken) {
				t.Errorf("a push to it: %v", err)
			}
		})
	}
	list, err := s.LinkPlace().List()
	if err != nil || len(list) != 9 { // each secret, typed or linked
		t.Errorf("%d places: %+v %v", len(list), list, err)
	}
	for _, id := range []string{"none/app_token", "ops-gotify-app-token/server_url", "ops-gotify-app-token"} {
		if _, err := s.LinkPlace().Describe(id); !errors.Is(err, vault.ErrNoPlace) {
			t.Errorf("%s: %v", id, err)
		}
	}
}

// TestPushIsCheckedAsASave: a value the channel's type refuses, or that would send another of its secrets elsewhere, is
// not stored, and a channel added again under the id of one that is gone is another place.
func TestPushIsCheckedAsASave(t *testing.T) {
	s, _, now := newService(t, nil)
	who := Actor{Name: "alice", Via: "api"}
	add := func() vault.At {
		t.Helper()
		if _, err := s.Save(t.Context(), who, linkedGotify("https://push.example.com"), false); err != nil {
			t.Fatal(err)
		}
		at, err := s.LinkPlace().Describe("phones/app_token")
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	first := add()
	if err := pushed(t, s, "phones/app_token", " "); !errors.Is(err, ErrBadInput) || secretOf(t, s, "phones", "app_token") != "the-first-token" {
		t.Errorf("an empty value: %v", err)
	}
	if _, err := s.Delete(t.Context(), who, "phones"); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(1)
	if again := add(); again.Registration == first.Registration {
		t.Error("another channel of the id is the same place")
	}

	slack := Input{ID: "chat", Name: "Chat", Type: "slack", Settings: map[string]string{"channel_id": "C012345"}, Secrets: map[string]string{"bot_token": "xoxb-1"},
		VaultSecrets: map[string]vault.FromItem{"webhook_url": {Item: "item"}}, Linked: map[string]vault.LinkValue{"webhook_url": {Link: "l", First: true, Fields: map[string]string{"webhook_url": "https://hooks.slack.com/services/x"}}}}
	if _, err := s.Save(t.Context(), who, slack, false); err != nil {
		t.Fatal(err)
	}
	if err := pushed(t, s, "chat/webhook_url", "https://hooks.other.example.com/x"); !errors.Is(err, ErrBadInput) {
		t.Errorf("an address elsewhere, with a token that was saved for this one: %v", err)
	}
	if err := pushed(t, s, "chat/webhook_url", "https://hooks.slack.com/services/y"); err != nil {
		t.Error(err)
	}
}
