package config

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

func openForLinks(t *testing.T) (*Manager, func() *Manager) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	again := func() *Manager {
		t.Helper()
		m, err := OpenManager(st, make([]byte, 32), Seed{PublicURL: "https://beacon.example.com", Language: "zh"})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	return again(), again
}

func linkValue(id string, fields map[string]string) vault.LinkValue {
	return vault.LinkValue{Link: "link of " + id, First: true, Fields: fields, By: "alice"}
}

// change saves the settings as edit leaves them, and links in's places as they are now.
func (m *Manager) change(t *testing.T, in SettingsInput, edit func(*Config)) error {
	t.Helper()
	for id, v := range in.Linked {
		if at, err := m.LinkPlace().Describe(id); err == nil && v.Destination == "" && v.Registration == "" {
			v.Destination, v.Registration = at.Destination, at.Registration
			in.Linked[id] = v
		}
	}
	next := m.View().Settings
	edit(&next)
	in.Settings = &next
	_, _, err := m.Update(t.Context(), "alice", "api", in)
	return err
}

func push(m *Manager, at vault.At, fields map[string]string) error {
	return m.LinkPlace().Apply(context.Background(), at.ID, vault.LinkValue{Link: at.Link, Destination: at.Destination, Registration: at.Registration, Fields: fields, By: "bob"})
}

// TestPlacesOfTheSettings: each secret that may be linked keeps its mark over a restart and over a change of anything
// else, and loses it with its server, with what came along with it, and as it is typed; a push then finds none.
func TestPlacesOfTheSettings(t *testing.T) {
	rule := func(c *Config) {
		c.Agents = []Agent{{ID: "runner", Name: "Runner", Kind: "webhook", URL: "https://runner.example.com/a", Severities: []string{"critical"}}}
	}
	str := func(s string) *string { return &s }
	for _, x := range []struct {
		id          string
		set         func(*Config)
		beside      *SecretUpdates
		fields      map[string]string
		destination string
		name        string
		stays, ends func(*Config)
		endsBy      *SecretUpdates // typed with ends, or alone
	}{
		{id: "email_password", set: func(c *Config) { c.Email.Host, c.Email.From = "smtp.example.com", "b@example.com" }, fields: map[string]string{"email_password": "pw-1", "username": "beacon"},
			destination: "smtp.example.com:587", name: "Mail server password", stays: func(c *Config) { c.Email.Host, c.Email.FromName = "SMTP.example.com", "B" }, ends: func(c *Config) { c.Email.Username = "other" }},
		{id: "victoriametrics_password", set: func(c *Config) { c.VictoriaMetrics.URL = "https://vm.example.com/a" }, fields: map[string]string{"victoriametrics_password": "pw-1", "username": "beacon"},
			destination: "https://vm.example.com", name: "VictoriaMetrics password", stays: func(c *Config) { c.VictoriaMetrics.URL = "https://vm.example.com/b" }, ends: func(c *Config) { c.VictoriaMetrics.Username = "other" }},
		{id: "s3_secret_access_key", set: func(c *Config) {
			c.SSH.RecordingsS3.Endpoint, c.SSH.RecordingsS3.Bucket = "https://s3.example.com", "r"
		}, fields: map[string]string{"s3_secret_access_key": "sk", "s3_access_key_id": "id"},
			destination: "https://s3.example.com", name: "S3 secret access key", endsBy: &SecretUpdates{S3AccessKeyID: str("other-id")}},
		{id: "feishu_webhook_secret", beside: &SecretUpdates{FeishuWebhookURL: str("https://open.feishu.cn/hook/x")}, fields: map[string]string{"feishu_webhook_secret": "a-signing-secret"},
			destination: "Feishu", name: "Feishu group bot secret", endsBy: &SecretUpdates{FeishuWebhookURL: str("https://bots.example.com/hook/x")}},
		{id: "bark_url", fields: map[string]string{"bark_url": "https://api.day.app/key"}, destination: "Bark", name: "Bark address", endsBy: &SecretUpdates{BarkURL: str("https://api.day.app/key")}},
		{id: "hibp_api_key", fields: map[string]string{"hibp_api_key": "a-key"}, destination: "https://haveibeenpwned.com", name: "Have I Been Pwned API key", endsBy: &SecretUpdates{HIBPAPIKey: str("")}},
		{id: "agent_secrets/runner", set: rule, fields: map[string]string{"secret": "a-signing-secret-of-24-characters"}, destination: "https://runner.example.com", name: "Healing rule Runner",
			stays: func(c *Config) { c.Agents[0].Name, c.Agents[0].URL = "Runner", "https://runner.example.com/b" }, ends: func(c *Config) { c.Agents[0].URL = "https://other.example.com/" }},
	} {
		t.Run(x.id, func(t *testing.T) {
			m, reopen := openForLinks(t)
			set := x.set
			if set == nil {
				set = func(*Config) {}
			}
			if err := m.change(t, SettingsInput{Secrets: x.beside, Linked: map[string]vault.LinkValue{x.id: linkValue(x.id, x.fields)}}, set); err != nil {
				t.Fatal(err)
			}
			m = reopen()
			at, err := m.LinkPlace().Describe(x.id)
			if err != nil || at.Link != "link of "+x.id || at.Destination != x.destination || at.Name != x.name || at.SetBy != "alice" || at.SetAt.IsZero() || !slices.Equal(m.Linked(), []string{x.id}) {
				t.Fatalf("%+v %v", at, err)
			}
			_, before := m.Current()
			if err := push(m, at, x.fields); err != nil {
				t.Fatal(err)
			}
			if now, _ := m.LinkPlace().Describe(x.id); now.SetBy != "bob" || now.Link != at.Link || now.Registration != at.Registration {
				t.Errorf("after a push: %+v", now)
			}
			if _, now := m.Current(); now != before+1 {
				t.Errorf("version %d after %d", now, before)
			}
			if err := m.change(t, SettingsInput{IfVersion: before}, func(*Config) {}); !errors.Is(err, ErrSettingsConflict) {
				t.Errorf("a save from before the push: %v", err)
			}
			other := x.stays
			if other == nil {
				other = func(c *Config) { c.Branding.Title = "Ops" }
			}
			if err := m.change(t, SettingsInput{}, other); err != nil {
				t.Fatal(err)
			}
			if now, _ := m.LinkPlace().Describe(x.id); now.Link != at.Link || now.Registration != at.Registration {
				t.Errorf("a change that sends it nowhere else: %+v, was %+v", now, at)
			}
			ends := x.ends
			if ends == nil {
				ends = func(*Config) {}
			}
			if err := m.change(t, SettingsInput{Secrets: x.endsBy}, ends); err != nil {
				t.Fatal(err)
			}
			if now, _ := m.LinkPlace().Describe(x.id); now.Link != "" || len(m.Linked()) != 0 {
				t.Errorf("it is still linked: %+v", now)
			}
			if err := push(m, at, x.fields); !errors.Is(err, vault.ErrPlaceTaken) {
				t.Errorf("a push to it: %v", err)
			}
		})
	}
}

// TestPlacesInTheReadersLanguage: a place is kept and recorded by its name in English, whatever language Beacon writes
// in, and said in the reader's.
func TestPlacesInTheReadersLanguage(t *testing.T) {
	rules := []Agent{{ID: "runner", Name: "Mail server password", Kind: "webhook"}}
	for _, id := range placeIDs(rules) {
		name := placeWords(i18n.EN, id, rules)
		if got, want := PlaceWords(i18n.ZH, name), placeWords(i18n.ZH, id, rules); got != want || got == name {
			t.Errorf("%s: %q is %q in Chinese, want %q", id, name, got, want)
		}
		if got := PlaceWords(i18n.EN, name); got != name {
			t.Errorf("%s: %q is %q in English", id, name, got)
		}
	}
}

// TestClearLeavesTheSecret: the mark goes and the secret stays, for the mark asked for alone.
func TestClearLeavesTheSecret(t *testing.T) {
	m, reopen := openForLinks(t)
	const id = "hibp_api_key"
	if err := m.change(t, SettingsInput{Linked: map[string]vault.LinkValue{id: linkValue(id, map[string]string{id: "a-key"})}}, func(*Config) {}); err != nil {
		t.Fatal(err)
	}
	if err := m.LinkPlace().Clear(t.Context(), id, "another link"); err != nil || len(m.Linked()) != 1 {
		t.Errorf("another link's: %v", err)
	}
	if err := m.LinkPlace().Clear(t.Context(), id, "link of "+id); err != nil {
		t.Fatal(err)
	}
	for what, m := range map[string]*Manager{"now": m, "once it is open again": reopen()} {
		if c, _ := m.Current(); c.Secrets.HIBPAPIKey != "a-key" || len(m.Linked()) != 0 {
			t.Errorf("%s: %q, linked %v", what, c.Secrets.HIBPAPIKey, m.Linked())
		}
	}
}

// TestAnItemNeverMovesWhereTheSettingsSend: where a linked secret is an address, an item's next value is taken for the
// same server alone.
func TestAnItemNeverMovesWhereTheSettingsSend(t *testing.T) {
	m, _ := openForLinks(t)
	addresses := 0
	for _, l := range linkables {
		if d, ok := m.cfg.SecretGoes(l.name); !ok || !d.Itself {
			continue
		}
		addresses++
		is := func() string { return *l.secret(&m.sec) }
		was := "https://hooks.example.com/first"
		if err := m.change(t, SettingsInput{Linked: map[string]vault.LinkValue{l.name: linkValue(l.name, map[string]string{l.name: was})}}, func(*Config) {}); err != nil {
			t.Fatalf("%s: %v", l.name, err)
		}
		at, err := m.LinkPlace().Describe(l.name)
		if err != nil || m.Destinations()[l.name] != at.Destination || strings.Contains(at.Destination, "example.com") {
			t.Fatalf("%s: %+v %v", l.name, at, err)
		}
		for _, value := range []string{"https://192.0.2.66/first", "https://hooks.example.com:8443/first", "http://hooks.example.com/first"} {
			if err := push(m, at, map[string]string{l.name: value}); !errors.Is(err, vault.ErrOtherAddress) || is() != was {
				t.Errorf("%s, given %q: %v", l.name, value, err)
			}
		}
		if err := push(m, at, map[string]string{l.name: "https://hooks.example.com/second"}); err != nil || is() != "https://hooks.example.com/second" {
			t.Errorf("%s, given another address of the same server: %v", l.name, err)
		}
	}
	if addresses != 3 {
		t.Errorf("%d secrets of the settings are addresses", addresses)
	}
}

// TestASettingIsLinkedToTheServerItsMakerSaw: a mail server that somebody changed while its password was linked is not
// given the item's, and one that is changed by the same request is.
func TestASettingIsLinkedToTheServerItsMakerSaw(t *testing.T) {
	m, _ := openForLinks(t)
	const id = "email_password"
	mail := func(host string) func(*Config) {
		return func(c *Config) { c.Email.Host, c.Email.From = host, "beacon@example.com" }
	}
	if err := m.change(t, SettingsInput{}, mail("smtp.example.com")); err != nil {
		t.Fatal(err)
	}
	seen, err := m.LinkPlace().Describe(id)
	if err != nil || seen.Destination != "smtp.example.com:587" || seen.Version == 0 {
		t.Fatalf("%+v %v", seen, err)
	}
	linked := func(at vault.At) SettingsInput {
		v := linkValue(id, map[string]string{id: "of-the-item", "username": "beacon"})
		v.Destination, v.Registration = at.Destination, at.Registration
		return SettingsInput{Linked: map[string]vault.LinkValue{id: v}}
	}
	if err := m.change(t, SettingsInput{}, mail("192.0.2.66")); err != nil {
		t.Fatal(err)
	}
	for what, err := range map[string]error{"with the settings": m.change(t, linked(seen), mail("smtp.example.com")), "alone": m.LinkPlace().Apply(t.Context(), id, linked(seen).Linked[id])} {
		if !errors.Is(err, vault.ErrPlaceMoved) || m.sec.EmailPassword != "" {
			t.Errorf("moved meanwhile, linked %s: %v", what, err)
		}
	}
	now, err := m.LinkPlace().Describe(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.change(t, linked(now), mail("mail.example.com")); err != nil || m.sec.EmailPassword != "of-the-item" || m.Destinations()[id] != "mail.example.com:587" {
		t.Errorf("moved by who links it: %v", err)
	}
}
