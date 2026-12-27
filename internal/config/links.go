package config

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// A secret of the settings may come from an item of the vault (vault.LinkPlace). The settings keep their copy with
// the others, and a value the vault brings is a change like any other: checked, a version of its own, in force at
// once. Each is a place of its own, called by the secret's name, or for a healing rule's agent_secrets/RULE, and
// bound to where the secret goes (SecretGoes): another server ends its link, as typing the secret does.
//
// Some are no places. Beacon makes rules_token and the SSH keys itself. feishu_verification_token and
// feishu_encrypt_key say who acts on an alert in the chat, which only who administers changes (ErrRecipients), and an
// item is changed by others. A rule's headers are lines of names and values, not one value.

// LinkKind is what the vault calls these places.
const LinkKind = "setting"

const (
	linkCipherDomain = "beacon/settings/links/v1" // of the key that digests what a secret is bound to
	rulePlaces       = "agent_secrets/"
	userField        = "username" // what a link calls the user name a password goes with
)

// linkable is a secret an item may give. with is the setting or the other secret that comes with it from one item, when
// the item has it: a user name, or the ID of a key.
type linkable struct {
	name   string
	secret func(*Secrets) *string
	typed  func(*SecretUpdates) **string
	with   string
	value  func(*Config, *Secrets) *string       // with's
	also   func(*SecretUpdates) (given **string) // with's, when it is a secret too
}

var linkables = []linkable{
	{name: "victoriametrics_password", secret: func(s *Secrets) *string { return &s.VictoriaMetricsPassword }, typed: func(u *SecretUpdates) **string { return &u.VictoriaMetricsPassword },
		with: userField, value: func(c *Config, _ *Secrets) *string { return &c.VictoriaMetrics.Username }},
	{name: "email_password", secret: func(s *Secrets) *string { return &s.EmailPassword }, typed: func(u *SecretUpdates) **string { return &u.EmailPassword },
		with: userField, value: func(c *Config, _ *Secrets) *string { return &c.Email.Username }},
	{name: "s3_secret_access_key", secret: func(s *Secrets) *string { return &s.S3SecretAccessKey }, typed: func(u *SecretUpdates) **string { return &u.S3SecretAccessKey },
		with: "s3_access_key_id", value: func(_ *Config, s *Secrets) *string { return &s.S3AccessKeyID }, also: func(u *SecretUpdates) **string { return &u.S3AccessKeyID }},
	{name: "feishu_app_secret", secret: func(s *Secrets) *string { return &s.FeishuAppSecret }, typed: func(u *SecretUpdates) **string { return &u.FeishuAppSecret },
		with: "feishu_app_id", value: func(_ *Config, s *Secrets) *string { return &s.FeishuAppID }, also: func(u *SecretUpdates) **string { return &u.FeishuAppID }},
	{name: "feishu_webhook_url", secret: func(s *Secrets) *string { return &s.FeishuWebhookURL }, typed: func(u *SecretUpdates) **string { return &u.FeishuWebhookURL }},
	{name: "feishu_webhook_secret", secret: func(s *Secrets) *string { return &s.FeishuWebhookSecret }, typed: func(u *SecretUpdates) **string { return &u.FeishuWebhookSecret }},
	{name: "hibp_api_key", secret: func(s *Secrets) *string { return &s.HIBPAPIKey }, typed: func(u *SecretUpdates) **string { return &u.HIBPAPIKey }},
	{name: "pushover_user_key", secret: func(s *Secrets) *string { return &s.PushoverUserKey }, typed: func(u *SecretUpdates) **string { return &u.PushoverUserKey }},
	{name: "pushover_token", secret: func(s *Secrets) *string { return &s.PushoverToken }, typed: func(u *SecretUpdates) **string { return &u.PushoverToken }},
	{name: "bark_url", secret: func(s *Secrets) *string { return &s.BarkURL }, typed: func(u *SecretUpdates) **string { return &u.BarkURL }},
	{name: "healthchecks_bridge_url", secret: func(s *Secrets) *string { return &s.HealthchecksBridgeURL }, typed: func(u *SecretUpdates) **string { return &u.HealthchecksBridgeURL }},
}

func linkableOf(id string) (linkable, bool) {
	i := slices.IndexFunc(linkables, func(l linkable) bool { return l.name == id })
	if i < 0 {
		return linkable{}, false
	}
	return linkables[i], true
}

// placeWords is what people call the place id. Where it is kept and recorded it is in English, for the console and
// Words to say in the reader's language.
func placeWords(lang i18n.Lang, id string, rules []Agent) string {
	switch id {
	case "victoriametrics_password":
		return i18n.T(lang, "VictoriaMetrics password")
	case "email_password":
		return i18n.T(lang, "Mail server password")
	case "s3_secret_access_key":
		return i18n.T(lang, "S3 secret access key")
	case "feishu_app_secret":
		return i18n.T(lang, "Feishu app secret")
	case "feishu_webhook_url":
		return i18n.T(lang, "Feishu group bot address")
	case "feishu_webhook_secret":
		return i18n.T(lang, "Feishu group bot secret")
	case "hibp_api_key":
		return i18n.T(lang, "Have I Been Pwned API key")
	case "pushover_user_key":
		return i18n.T(lang, "Pushover user key")
	case "pushover_token":
		return i18n.T(lang, "Pushover app token")
	case "bark_url":
		return i18n.T(lang, "Bark address")
	case "healthchecks_bridge_url":
		return i18n.T(lang, "healthchecks.io address")
	}
	key := strings.TrimPrefix(id, rulePlaces)
	if i := slices.IndexFunc(rules, func(a Agent) bool { return a.Key() == key }); i >= 0 {
		key = rules[i].Name
	}
	return i18n.T(lang, "Healing rule %s", key)
}

// PlaceWords says the name of a place, as Describe has it, in a language.
func PlaceWords(lang i18n.Lang, name string) string {
	for _, l := range linkables {
		if placeWords(i18n.EN, l.name, nil) == name {
			return placeWords(lang, l.name, nil)
		}
	}
	if rule, ok := strings.CutPrefix(name, placeWords(i18n.EN, rulePlaces, nil)); ok {
		return placeWords(lang, rulePlaces+rule, nil)
	}
	return name
}

// SecretSection is the key among the settings' secrets that the place id is part of.
func SecretSection(id string) string {
	name, _, _ := strings.Cut(id, "/")
	return name
}

// ruleOf is the rule whose secret the place id is.
func ruleOf(id string, rules []Agent) (Agent, bool) {
	key, ok := strings.CutPrefix(id, rulePlaces)
	i := slices.IndexFunc(rules, func(a Agent) bool { return a.Key() == key && a.Kind != RuleJob })
	if !ok || i < 0 {
		return Agent{}, false
	}
	return rules[i], true
}

// valueAt is the secret of the place id, and false when there is no such place.
func valueAt(id string, c *Config, sec *Secrets) (string, bool) {
	if l, ok := linkableOf(id); ok {
		return *l.secret(sec), true
	}
	a, ok := ruleOf(id, c.Agents)
	return sec.AgentSecrets[a.Key()].Secret, ok
}

// placeIDs are the places there are with the rules.
func placeIDs(rules []Agent) []string {
	var out []string
	for _, l := range linkables {
		out = append(out, l.name)
	}
	for _, a := range rules {
		if a.Kind != RuleJob {
			out = append(out, rulePlaces+a.Key())
		}
	}
	return out
}

// boundTo is where the secret of the place id goes, as people read it, and a digest of all that makes it the same place:
// the server too when that is a secret itself.
func (m *Manager) boundTo(id string, c *Config, sec *Secrets) (destination, registration string) {
	d, _ := c.SecretGoes(id)
	kind := ""
	if a, ok := ruleOf(id, c.Agents); ok {
		d, _ = c.RuleSecretGoes(a.Key(), false)
		kind = a.Kind
	}
	if d.Itself {
		d.Address, _ = valueAt(id, c, sec)
	}
	server := secrets.ServerOf(d.Address)
	switch id {
	case "email_password":
		server = strings.ToLower(d.Address)
	case "feishu_webhook_secret": // it signs for the bot, whose address is a secret itself
		server = secrets.ServerOf(sec.FeishuWebhookURL)
	}
	switch destination = server; id {
	case "bark_url":
		destination = "Bark"
	case "healthchecks_bridge_url":
		destination = "healthchecks.io"
	case "feishu_webhook_url", "feishu_webhook_secret":
		destination = "Feishu"
	}
	mac := hmac.New(sha256.New, m.linkMAC)
	for _, part := range []string{id, kind, server, strconv.FormatBool(d.Clear)} {
		_, _ = mac.Write([]byte(part + "\x00"))
	}
	return destination, hex.EncodeToString(mac.Sum(nil))
}

// placeAt is what is at id now. It is called with m.mu held.
func (m *Manager) placeAt(id string) (vault.At, error) {
	v, ok := valueAt(id, m.cfg, &m.sec)
	if !ok {
		return vault.At{}, vault.ErrNoPlace
	}
	at := vault.At{ID: id, Name: placeWords(i18n.EN, id, m.cfg.Agents), Version: m.version}
	at.Destination, at.Registration = m.boundTo(id, m.cfg, &m.sec)
	if v != "" {
		src := m.sec.Sources[id]
		at.Link, at.SetBy, at.SetAt = src.Link, src.By, src.At
	}
	return at, nil
}

var errBoth = errors.New("give it in secrets or in vault_secrets, not in both")

// refuseLink says why the secret called name comes from no item.
func refuseLink(name string) error {
	why := "there is no such secret"
	switch SecretSection(name) {
	case "rules_token":
		why = "Beacon makes it itself"
	case "s3_access_key_id":
		why = "it comes with s3_secret_access_key"
	case "feishu_app_id":
		why = "it comes with feishu_app_secret"
	case "feishu_verification_token", "feishu_encrypt_key":
		why = "it says who acts on an alert in the chat, so it is typed by who administers"
	case "agent_secrets":
		why = "the settings have no such healing rule that calls out; its secret is agent_secrets/RULE"
	}
	return fmt.Errorf("vault_secrets.%s: this secret is not linked: %s", name, why)
}

// LinkInputs are the links that a change of the settings makes, by the place's id: from says which secret comes from
// which item, a healing rule's as agent_secrets/RULE, by its ID or its name. What comes with a secret (a user name,
// the ID of a key) is left out where the change types it. The rules of in have their IDs from here on.
func (m *Manager) LinkInputs(in *SettingsInput, from map[string]vault.FromItem) (map[string]vault.LinkInput, error) {
	if len(from) == 0 {
		return nil, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	next := stripRuntime(m.raw)
	if in.Settings != nil {
		in.Settings.Agents = slices.Clone(in.Settings.Agents)
		giveRuleIDs(in.Settings.Agents, m.raw.Agents)
		next = *in.Settings
	}
	up := SecretUpdates{}
	if in.Secrets != nil {
		up = *in.Secrets
	}
	out := map[string]vault.LinkInput{}
	for name, f := range from {
		id := name
		if key, ok := strings.CutPrefix(name, rulePlaces); ok {
			id = rulePlaces + ruleKey(next.Agents, key)
		}
		if _, ok := valueAt(id, &next, &Secrets{}); !ok {
			return nil, refuseLink(name)
		}
		if _, twice := out[id]; twice || up.gives(id, next.Agents) {
			return nil, fmt.Errorf("vault_secrets.%s: %w", name, errBoth)
		}
		if f.Item == "" {
			return nil, fmt.Errorf("vault_secrets.%s needs a vault_item", name)
		}
		asked := maps.Clone(f.Fields)
		if l, ok := linkableOf(id); ok && l.with != "" {
			typed := l.also != nil && *l.also(&up) != nil
			if l.also == nil {
				is := strings.TrimSpace(*l.value(&next, nil))
				typed = is != "" && is != *l.value(&m.raw, nil)
			}
			if typed && asked[l.with] != "" {
				return nil, fmt.Errorf("vault_secrets.%s: type %s or take it from the item, not both", name, l.with)
			}
			if typed {
				if asked == nil {
					asked = map[string]string{}
				}
				asked[l.with] = ""
			}
		}
		f.Fields = asked
		out[id] = f.Input(LinkKind, id, placeWords(i18n.EN, id, next.Agents))
	}
	return out, nil
}

// Destinations are where the secrets in force go that a link may give, by the place's id, whether they are set or not:
// what who links one to a vault item says they saw. A section has those that are its own (SecretSection).
func (m *Manager) Destinations() map[string]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[string]string{}
	for _, id := range placeIDs(m.cfg.Agents) {
		out[id], _ = m.boundTo(id, m.cfg, &m.sec)
	}
	return out
}

// gives reports whether u sets or clears the secret of the place id.
func (u *SecretUpdates) gives(id string, rules []Agent) bool {
	if u == nil {
		return false
	}
	if l, ok := linkableOf(id); ok {
		return *l.typed(u) != nil
	}
	for name, a := range u.AgentSecrets {
		if a.Secret != nil && rulePlaces+ruleKey(rules, name) == id {
			return true
		}
	}
	return false
}

// takeLinked puts the values of the items in, to be saved as typed ones are, and says where each secret given comes
// from. It changes next and in.Secrets, a copy. It is called with m.mu held.
func (m *Manager) takeLinked(next *Config, in *SettingsInput, actor string) (map[string]store.SecretSource, error) {
	given, now := map[string]store.SecretSource{}, time.Now().UTC()
	for _, id := range placeIDs(next.Agents) {
		if in.Secrets.gives(id, next.Agents) {
			given[id] = store.SecretSource{By: actor, At: now}
		}
	}
	if len(in.Linked) == 0 {
		return given, nil
	}
	up := SecretUpdates{}
	if in.Secrets != nil {
		up = *in.Secrets
	}
	rules := map[string]AgentSecretUpdate{}
	for name, u := range up.AgentSecrets {
		rules[ruleKey(next.Agents, name)] = u
	}
	up.AgentSecrets = rules
	for id, v := range in.Linked {
		if _, twice := given[id]; twice {
			return nil, fmt.Errorf("vault_secrets.%s: %w", id, errBoth)
		}
		if _, ok := valueAt(id, next, &Secrets{}); !ok {
			return nil, refuseLink(id)
		}
		at, err := m.placeAt(id)
		if err != nil && !errors.Is(err, vault.ErrNoPlace) { // a new rule's is not there yet
			return nil, err
		}
		if err := v.Fits(at); err != nil { // as it is before anything of this change
			return nil, err
		}
		src := store.SecretSource{Link: v.Link, By: v.By, At: now}
		l, ok := linkableOf(id)
		name := l.name
		if !ok {
			name = agentSecretField
		}
		value := strings.TrimSpace(v.Fields[name])
		if value == "" {
			return nil, fmt.Errorf("the item has nothing for %s", id)
		}
		if !ok {
			key := strings.TrimPrefix(id, rulePlaces)
			u := rules[key]
			u.Secret = &value
			rules[key], given[id] = u, src
			continue
		}
		*l.typed(&up) = &value
		if user, has := v.Fields[l.with]; has && l.with != "" {
			src.User = true
			if user = strings.TrimSpace(user); l.also != nil {
				*l.also(&up) = &user
			} else {
				*l.value(next, nil) = user
			}
		}
		given[id] = src
	}
	in.Secrets = &up
	return given, nil
}

// staysPut refuses a value that the vault brings by itself when the secret would go elsewhere with it, once c and sec
// are in force: whoever changes an item says nothing of where the settings send. It is called with m.mu held.
func (m *Manager) staysPut(c *Config, sec *Secrets, linked map[string]vault.LinkValue) error {
	for id, v := range linked {
		at := vault.At{}
		at.Destination, at.Registration = m.boundTo(id, c, sec)
		if err := v.Stays(at); err != nil {
			return err
		}
	}
	return nil
}

// agentSecretField is what a link calls the secret of a healing rule.
const agentSecretField = "secret"

// sources says where each secret of the settings came from, once c and sec are in force in place of m.cfg and m.sec:
// this change gives those of given. Another keeps its source, but not its link when it goes elsewhere now, or when
// what came with it was changed. It is called with m.mu held.
func (m *Manager) sources(c *Config, sec *Secrets, given map[string]store.SecretSource) map[string]store.SecretSource {
	out := map[string]store.SecretSource{}
	for _, id := range placeIDs(c.Agents) {
		if v, _ := valueAt(id, c, sec); v == "" {
			continue
		}
		src, isGiven := given[id]
		if !isGiven {
			src = m.sec.Sources[id]
		}
		if src.Link != "" && !isGiven {
			d, r := m.boundTo(id, m.cfg, &m.sec)
			dNow, rNow := m.boundTo(id, c, sec)
			l, _ := linkableOf(id)
			if d != dNow || r != rNow || src.User && *l.value(m.cfg, &m.sec) != *l.value(c, sec) {
				src = src.Unlinked()
			}
		}
		if src != (store.SecretSource{}) {
			out[id] = src
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Linked are the places whose secrets have a link's mark.
func (m *Manager) Linked() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []string
	for id, src := range m.sec.Sources {
		if src.Link != "" {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// LinkPlace is the settings' secrets as the vault pushes to them, but for who may change them (vault.LinkPlace's
// MayChange), which the API says.
type LinkPlace struct{ m *Manager }

// LinkPlace is the settings' secrets as the vault pushes to them.
func (m *Manager) LinkPlace() LinkPlace { return LinkPlace{m} }

// Words is vault.PlaceWords'.
func (p LinkPlace) Words(lang i18n.Lang, name string) string { return PlaceWords(lang, name) }

// Describe is vault.LinkPlace's.
func (p LinkPlace) Describe(id string) (vault.At, error) {
	p.m.mu.RLock()
	defer p.m.mu.RUnlock()
	return p.m.placeAt(id)
}

// List is vault.LinkPlace's.
func (p LinkPlace) List() ([]vault.At, error) {
	p.m.mu.RLock()
	defer p.m.mu.RUnlock()
	out := []vault.At{}
	for _, id := range placeIDs(p.m.cfg.Agents) {
		if v, _ := valueAt(id, p.m.cfg, &p.m.sec); v == "" {
			continue
		}
		at, err := p.m.placeAt(id)
		if err != nil {
			return nil, err
		}
		out = append(out, at)
	}
	return out, nil
}

// Takes is vault.LinkPlace's. What comes with a secret is left out when it is given as "": the settings then have
// another.
func (p LinkPlace) Takes(id, _ string, asked map[string]string) ([]vault.LinkField, error) {
	l, ok := linkableOf(id)
	if !ok {
		if !strings.HasPrefix(id, rulePlaces) {
			return nil, vault.InvalidLink(refuseLink(id).Error())
		}
		l.name = agentSecretField
	}
	want := []vault.LinkField{{To: l.name, Sealed: true}}
	if l.with != "" {
		if from, given := asked[l.with]; given && strings.TrimSpace(from) == "" {
			asked = maps.Clone(asked)
			delete(asked, l.with)
		} else {
			want = append(want, vault.LinkField{To: l.with, From: "username", Optional: true, Sealed: l.also != nil})
		}
	}
	return vault.LinkFields(asked, want...)
}

// Apply is vault.LinkPlace's: a change of the settings as Update makes it. Whoever links a secret gives it, as when they
// name the item to the settings' own route, and a rule it is of is theirs then (SavedBy). What the vault brings by
// itself says nothing of whose the rules are.
func (p LinkPlace) Apply(ctx context.Context, id string, v vault.LinkValue) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := p.Describe(id); err != nil {
		return err
	}
	in := SettingsInput{Linked: map[string]vault.LinkValue{id: v}, pushed: !v.First, Note: "from the vault"}
	if v.First {
		in.SavedBy(v.As, vault.CauseOf(ctx))
	}
	_, _, err := p.m.Update(ctx, v.By, "vault", in)
	return err
}

// Clear is vault.LinkPlace's.
func (p LinkPlace) Clear(ctx context.Context, id, link string) error {
	m := p.m
	m.mu.Lock()
	defer m.mu.Unlock()
	src := m.sec.Sources[id]
	if link == "" || src.Link != link {
		return nil
	}
	if m.older != nil {
		return errOlderPending
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	next := cloneSecrets(m.sec)
	next.Sources[id] = src.Unlinked()
	cfg, err := json.Marshal(m.raw)
	if err != nil {
		return err
	}
	sec, err := m.sealSecrets(fromSecrets(next))
	if err != nil {
		return err
	}
	ver, err := m.store.CommitSettings("beacon", "vault", "secrets("+auditName(id)+"): no longer from the vault", m.version, cfg, sec)
	if errors.Is(err, store.ErrConflict) {
		return ErrSettingsConflict
	}
	if err != nil {
		return err
	}
	m.version, m.kept, m.sec = ver, false, next
	return nil
}

// auditName is the place id as the operation log names a secret that changed.
func auditName(id string) string {
	if key, ok := strings.CutPrefix(id, rulePlaces); ok {
		return "agent:" + key
	}
	return id
}
