package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// The settings by section, as the console's Settings page shows them: each section is a few of the
// settings' top-level keys and the secrets that go with them. GET /api/v1/settings/{section} reads one;
// PATCH applies a JSON merge patch (RFC 7386) to its keys, with if_version, so that a form changes what
// it shows and nothing else. Notification channels are not a section here: they live with monitoring.
// The alerting section is what the notification rules send with, and to whom.

type settingsSection struct {
	keys    []string // top-level keys of the settings
	secrets []string // keys of config.SecretUpdates
	// monitoring says that the section is monitoring's own, not the system's (mayChange).
	monitoring bool
}

// SettingsSections are the sections and the settings in each.
var SettingsSections = map[string]settingsSection{
	// healthchecks, the healthchecks.io ping that says Beacon itself is alive, is the platform's; alerting
	// keeps it as well, for whoever set it there. gateway holds the machines' address, beside Beacon's own.
	"general": {keys: []string{"public_url", "gateway", "trusted_proxies", "language", "timezone", "branding", "pages", "oauth", "healthchecks"},
		secrets: []string{"healthchecks_bridge_url"}},
	"security": {keys: []string{"security"}},
	"ssh":      {keys: []string{"ssh"}, secrets: []string{"s3_access_key_id", "s3_secret_access_key"}},
	// rule_engine says whether vmalert, beside VictoriaMetrics, is in use
	"storage": {keys: []string{"storage", "victoriametrics", "rule_engine", "gateway"}, secrets: []string{"victoriametrics_password"}},
	// probe is Beacon's own probe location (monitoring's): whether Beacon checks from itself, and the
	// location's public name and region.
	"probe": {keys: []string{"builtin_probe"}, monitoring: true},
	// vault is the password vault's: the hosts API credentials may be sent to, and whether the reports
	// may ask Have I Been Pwned.
	"vault": {keys: []string{"credentials"}, secrets: []string{"hibp_api_key"}},
	// email is the system mailer: the mail server Beacon sends its own email through, and its password.
	"email": {keys: []string{"email"}, secrets: []string{"email_password"}},
	// alerting is the way to people (monitoring's): grouping, escalation, the recipients, the Feishu app and
	// its group bot, Pushover, Bark, the healthchecks.io ping, the healing rules (agents) with their secrets,
	// the alerts Beacon judges by itself that are switched off, and change events.
	"alerting": {keys: []string{"routing", "escalation", "ack_ttl", "notification_rules", "notification_default", "feishu", "pushover", "bark", "healthchecks", "agents", "own_alerts_off", "changes"},
		secrets: []string{"feishu_app_id", "feishu_app_secret", "feishu_verification_token", "feishu_encrypt_key", "feishu_webhook_url", "feishu_webhook_secret",
			"pushover_user_key", "pushover_token", "bark_url", "healthchecks_bridge_url", "agent_secrets"}, monitoring: true},
}

// agentSecrets is the secret that is not one value but one per hook: {hook: {secret, headers}}, merged
// hook by hook; a hook removed from agents loses its own.
const agentSecrets = "agent_secrets"

func init() {
	Routes = append(Routes, "GET /api/v1/settings/{section}", "PATCH /api/v1/settings/{section}", "POST /api/v1/settings/alerting/test")
}

func (s *Server) registerSettingsSections(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/settings/{section}", s.withPrincipal("config:write|accounts:write", s.getSettingsSection))
	mux.Handle("PATCH /api/v1/settings/{section}", s.withPrincipal("accounts:write", s.patchSettingsSection))
	mux.Handle("POST /api/v1/settings/alerting/test", s.withPrincipal("accounts:write", s.testAlerting))
}

// SectionView is one section: the settings' version, the section's keys and values, and which of its
// secrets are set (never their values); for alerting, which hooks have a secret or headers.
type SectionView struct {
	Version    int64                               `json:"version"`
	Section    string                              `json:"section"`
	Settings   map[string]any                      `json:"settings"`
	Configured map[string]bool                     `json:"configured_secrets,omitempty"`
	Hooks      map[string]config.AgentSecretStatus `json:"configured_agent_secrets,omitempty"`
	// Links are the secrets that come from items of the vault, as vault_secrets names them.
	Links map[string]vault.LinkView `json:"links,omitempty"`
	// Destinations are where the secrets go that an item may give, named so too, for whoever links one.
	Destinations map[string]string `json:"destinations,omitempty"`
	// Mail, for the email section, is how the mailer stands: how many messages wait, when one last
	// went, and the last failure.
	Mail *mail.Status `json:"mail,omitempty"`
	// Warning, in the answer to a change, says which critical alerts reach nobody now.
	Warning string `json:"warning,omitempty"`
}

// watchAlerts gives what says, after a change of the settings, which critical alerts reach nobody now.
func (s *Server) watchAlerts() func() string {
	if s.Channels == nil {
		return func() string { return "" }
	}
	return s.Channels.Watch()
}

// section reads the section named in the path, answering an unknown one.
func (s *Server) section(w http.ResponseWriter, r *http.Request) (string, settingsSection, bool) {
	if s.Settings == nil {
		writeError(w, http.StatusServiceUnavailable, "settings.unavailable", "system settings are unavailable on this instance")
		return "", settingsSection{}, false
	}
	name := r.PathValue("section")
	sec, ok := SettingsSections[name]
	if !ok {
		names := slices.Collect(maps.Keys(SettingsSections))
		sort.Strings(names)
		writeError(w, http.StatusNotFound, "settings.no_section", "no settings section "+name+"; the sections are "+strings.Join(names, ", "))
		return "", settingsSection{}, false
	}
	return name, sec, true
}

func sectionView(name string, sec settingsSection, view config.SettingsView) (SectionView, error) {
	all, err := toMap(view.Settings)
	if err != nil {
		return SectionView{}, err
	}
	out := SectionView{Version: view.Version, Section: name, Settings: map[string]any{}}
	for _, k := range sec.keys {
		out.Settings[k] = all[k]
	}
	if len(sec.secrets) > 0 {
		c := view.Configured
		out.Configured = map[string]bool{}
		for _, k := range sec.secrets {
			switch k {
			case "s3_access_key_id", "s3_secret_access_key":
				out.Configured["s3_access_key"] = c.S3AccessKey
			case "victoriametrics_password":
				out.Configured[k] = c.VictoriaMetricsPassword
			case "feishu_app_id", "feishu_app_secret":
				out.Configured["feishu_app"] = c.FeishuApp
			case "feishu_verification_token", "feishu_encrypt_key":
				out.Configured["feishu_callback_encryption"] = c.FeishuCallbackEncryption
			case "feishu_webhook_url":
				out.Configured["feishu_group_bot"] = c.FeishuGroupBot
			case "feishu_webhook_secret":
				out.Configured["feishu_group_bot_secret"] = c.FeishuGroupBotSecret
			case "pushover_user_key", "pushover_token":
				out.Configured["pushover"] = c.Pushover
			case "bark_url":
				out.Configured["bark"] = c.Bark
			case "healthchecks_bridge_url":
				out.Configured["healthchecks"] = c.Healthchecks
			case "hibp_api_key":
				out.Configured["hibp"] = c.HIBP
			case "email_password":
				out.Configured[k] = c.EmailPassword
			case agentSecrets:
				out.Hooks = c.AgentSecrets
			}
		}
	}
	return out, nil
}

func toMap(v any) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	return m, json.Unmarshal(b, &m)
}

// mergePatch applies an RFC 7386 merge patch to target.
func mergePatch(target, patch any) any {
	p, ok := patch.(map[string]any)
	if !ok {
		return patch
	}
	t, ok := target.(map[string]any)
	if !ok {
		t = map[string]any{}
	}
	for k, v := range p {
		if v == nil {
			delete(t, k)
			continue
		}
		t[k] = mergePatch(t[k], v)
	}
	return t
}

// secretUpdates reads a section's secrets: each a string ("" or null clears it), and agent_secrets an
// object of hooks, each {secret, headers, header_map} with nothing else.
func secretUpdates(in map[string]json.RawMessage) (config.SecretUpdates, error) {
	plain := make(map[string]json.RawMessage, len(in))
	for k, v := range in {
		if k != agentSecrets && strings.TrimSpace(string(v)) == "null" {
			v = json.RawMessage(`""`)
		}
		plain[k] = v
	}
	b, err := json.Marshal(plain)
	if err != nil {
		return config.SecretUpdates{}, err
	}
	var su config.SecretUpdates
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&su); err != nil {
		return config.SecretUpdates{}, fmt.Errorf("the secrets are strings, and agent_secrets is {hook: {secret, headers}}: %w", err)
	}
	return su, nil
}

// testAlerting sends a test message by what the notification rules send with: the Feishu app, its group bot,
// Pushover or Bark, as the settings have it or as its form stands, whose fields are named as PATCH names
// them. It asks for what saving them asks, saves nothing, and answers as a notification channel's test.
func (s *Server) testAlerting(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !mayChange(w, p, true) {
		return
	}
	if s.Settings == nil || s.Channels == nil {
		writeError(w, http.StatusServiceUnavailable, "settings.unavailable", "system settings are unavailable on this instance")
		return
	}
	var in struct {
		Channel   string `json:"channel"`
		IfVersion *int64 `json:"if_version"`
		Settings  struct {
			Feishu struct {
				Domain string            `json:"domain"`
				ChatID *string           `json:"chat_id"`
				OnCall []config.OnCaller `json:"on_call"`
			} `json:"feishu"`
			Pushover struct {
				Retry  string `json:"retry"` // of the emergency's priority only, which a test has not
				Expire string `json:"expire"`
			} `json:"pushover"`
		} `json:"settings"`
		Secrets struct {
			FeishuAppID         string `json:"feishu_app_id"`
			FeishuAppSecret     string `json:"feishu_app_secret"`
			FeishuWebhookURL    string `json:"feishu_webhook_url"`
			FeishuWebhookSecret string `json:"feishu_webhook_secret"`
			PushoverUserKey     string `json:"pushover_user_key"`
			PushoverToken       string `json:"pushover_token"`
			BarkURL             string `json:"bark_url"`
		} `json:"secrets"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	form := channels.RuleForm{Channel: in.Channel, FeishuDomain: in.Settings.Feishu.Domain, FeishuChatID: in.Settings.Feishu.ChatID, FeishuOnCall: in.Settings.Feishu.OnCall,
		FeishuAppID: in.Secrets.FeishuAppID, FeishuAppSecret: in.Secrets.FeishuAppSecret,
		FeishuWebhookURL: in.Secrets.FeishuWebhookURL, FeishuSecret: in.Secrets.FeishuWebhookSecret,
		PushoverUserKey: in.Secrets.PushoverUserKey, PushoverToken: in.Secrets.PushoverToken, BarkURL: in.Secrets.BarkURL}
	cfg, version := s.Settings.Current()
	if in.IfVersion != nil && *in.IfVersion != version {
		writeError(w, http.StatusConflict, "settings.conflict", config.ErrSettingsConflict.Error())
		return
	}
	if form.FeishuOnCall != nil && !p.Administers() && !slices.Equal(form.FeishuOnCall, cfg.Feishu.OnCall) { // as saving them does
		writeError(w, http.StatusForbidden, "auth.scope", config.ErrRecipients.Error())
		return
	}
	who := bridge.ActorOf(p, viaOf(r))
	res, err := s.Channels.TestRule(r.Context(), channels.Actor{Name: who.Name, Via: who.Via}, cfg, form)
	if err != nil {
		s.channelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) getSettingsSection(w http.ResponseWriter, r *http.Request, p store.Principal) {
	name, sec, ok := s.section(w, r)
	if !ok {
		return
	}
	out, err := sectionView(name, sec, s.Settings.View())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "settings.unavailable", "the settings cannot be read")
		return
	}
	s.mailStatus(&out)
	out.Links, out.Destinations = s.settingLinks(p, sec), s.destinations(sec)
	writeJSON(w, http.StatusOK, out)
}

// patchSettingsSection changes one section: {if_version, settings: {key: merge patch}, secrets: {key:
// value, "" clears; agent_secrets: {hook: {secret, headers}}}, vault_secrets: {key: {vault_item, vault_fields,
// destination}},
// note}. Keys outside the section are
// refused, and so is a hook's secret for a hook the patched agents do not list.
func (s *Server) patchSettingsSection(w http.ResponseWriter, r *http.Request, p store.Principal) {
	name, sec, ok := s.section(w, r)
	if !ok || !mayChange(w, p, sec.monitoring) {
		return
	}
	var in struct {
		IfVersion int64                      `json:"if_version"`
		Settings  map[string]any             `json:"settings"`
		Secrets   map[string]json.RawMessage `json:"secrets"`
		// VaultSecrets are the secrets that come from items of the vault, a healing rule's as agent_secrets/RULE.
		VaultSecrets map[string]vault.FromItem `json:"vault_secrets"`
		Note         string                    `json:"note"`
	}
	if !readBody(w, r, &in, 256<<10) {
		return
	}
	for k, v := range in.Settings {
		if raw, _ := json.Marshal(v); config.EmptyOlderSection(k, raw) {
			delete(in.Settings, k)
			continue
		}
		if !slices.Contains(sec.keys, k) {
			writeError(w, http.StatusBadRequest, "settings.not_in_section", cmp.Or(config.OlderSetting(k), k+" is not in the "+name+" section"))
			return
		}
	}
	for _, k := range slices.Concat(slices.Collect(maps.Keys(in.Secrets)), sectionsOf(in.VaultSecrets)) {
		if !slices.Contains(sec.secrets, k) {
			writeError(w, http.StatusBadRequest, "settings.not_in_section", cmp.Or(config.OlderSetting(k), "the secret "+k+" is not in the "+name+" section"))
			return
		}
	}
	view := s.Settings.View()
	all, err := toMap(view.Settings)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "settings.unavailable", "the settings cannot be read")
		return
	}
	for k, v := range in.Settings {
		all[k] = mergePatch(all[k], v)
	}
	b, _ := json.Marshal(all)
	var cfg config.Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "settings.invalid", err.Error())
		return
	}
	// the patch is of the settings as read above: a change of another section since is a conflict, never undone
	upd := config.SettingsInput{IfVersion: cmp.Or(in.IfVersion, view.Version), Settings: &cfg, Note: in.Note}
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return
	}
	upd.SavedBy(p, store.Cause{Run: who.Run, Reason: who.Reason})
	if len(in.Secrets) > 0 {
		su, err := secretUpdates(in.Secrets)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", err.Error())
			return
		}
		for hook := range su.AgentSecrets {
			if !slices.ContainsFunc(cfg.Agents, func(a config.Agent) bool { return a.ID == hook || a.Name == hook }) {
				writeError(w, http.StatusUnprocessableEntity, "settings.invalid", "secrets.agent_secrets."+hook+": agents has no hook "+hook+"; add the hook in the same change")
				return
			}
		}
		upd.Secrets = &su
	}
	links, err := s.Settings.LinkInputs(&upd, in.VaultSecrets)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	warning, had := s.watchAlerts(), s.Settings.Linked()
	var after config.SettingsView
	err, unlinked := s.savesLinked(r.Context(), p, who.Via, SettingPlace(s.Settings), links, func(ctx context.Context, values map[string]vault.LinkValue) (err error) {
		upd.Linked = values
		_, after, err = s.Settings.Update(ctx, who.Name, who.Via, upd)
		return err
	})
	if err == nil && unlinked == nil {
		s.unlinks(r.Context(), p, who.Via, config.LinkKind, had, links)
	}
	switch {
	case unlinked != nil:
		vaultError(w, unlinked)
	case err == nil:
		if store.Rehearsing(r.Context()) {
			writeJSON(w, http.StatusOK, map[string]any{})
			return
		}
		if s.Bridge != nil {
			s.Bridge.AnnounceSettingsChange(r.Context(), who, after.Version)
		}
		out, _ := sectionView(name, sec, after)
		s.mailStatus(&out)
		out.Warning, out.Links, out.Destinations = warning(), s.settingLinks(p, sec), s.destinations(sec)
		writeJSON(w, http.StatusOK, out)
	case errors.Is(err, config.ErrSettingsConflict):
		writeError(w, http.StatusConflict, "settings.conflict", err.Error())
	case errors.Is(err, config.ErrRecipients):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
	case errors.Is(err, store.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		writeError(w, http.StatusUnprocessableEntity, "settings.invalid", err.Error())
	}
}
