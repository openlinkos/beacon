package config

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

const (
	settingsCipherDomain = "beacon/system-settings/v1"
	secretsAAD           = "beacon/system-settings/secrets/v1"
	sshKeysAAD           = "beacon/system-settings/ssh/v1"
)

// ErrSettingsConflict indicates that a concurrent update modified the settings since if_version.
var ErrSettingsConflict = errors.New("settings changed since if_version")

// ErrRecipients refuses a change of who people are in the chat to whoever does not administer.
var ErrRecipients = errors.New("the recipients, and the keys Feishu's callbacks are checked with, say who acts on an alert in the chat: only an owner, or an owner's agent with the owner role, changes them; on the host, beacon config recipients sets who they are")

type storedSecrets struct {
	RulesToken              string                 `json:"rules_token,omitempty"`
	FeishuAppID             string                 `json:"feishu_app_id,omitempty"`
	FeishuAppSecret         string                 `json:"feishu_app_secret,omitempty"`
	FeishuVerificationToken string                 `json:"feishu_verification_token,omitempty"`
	FeishuEncryptKey        string                 `json:"feishu_encrypt_key,omitempty"`
	FeishuWebhookURL        string                 `json:"feishu_webhook_url,omitempty"`
	FeishuWebhookSecret     string                 `json:"feishu_webhook_secret,omitempty"`
	HIBPAPIKey              string                 `json:"hibp_api_key,omitempty"`
	EmailPassword           string                 `json:"email_password,omitempty"`
	PushoverUserKey         string                 `json:"pushover_user_key,omitempty"`
	PushoverToken           string                 `json:"pushover_token,omitempty"`
	BarkURL                 string                 `json:"bark_url,omitempty"`
	HealthchecksBridgeURL   string                 `json:"healthchecks_bridge_url,omitempty"`
	S3AccessKeyID           string                 `json:"s3_access_key_id,omitempty"`
	S3SecretAccessKey       string                 `json:"s3_secret_access_key,omitempty"`
	VictoriaMetricsPassword string                 `json:"victoriametrics_password,omitempty"`
	AgentSecrets            map[string]AgentSecret `json:"agent_secrets,omitempty"`
	// Sources say of the secrets above where each came from, by its place (links.go).
	Sources map[string]store.SecretSource `json:"sources,omitempty"`
	olderSecrets
}

type storedSSHKeys struct {
	HostKey string `json:"host_key"`
	CAKey   string `json:"ca_key"`
}

// AgentSecretStatus reports whether an agent wake hook has credentials configured, without values.
type AgentSecretStatus struct {
	HasSecret   bool     `json:"has_secret"`
	HeaderNames []string `json:"header_names,omitempty"`
}

// ConfiguredSecrets reports which credentials are stored in Beacon, never exposing their values.
type ConfiguredSecrets struct {
	RulesToken               bool                         `json:"rules_token"`
	VictoriaMetricsPassword  bool                         `json:"victoriametrics_password"`
	S3AccessKey              bool                         `json:"s3_access_key"`
	FeishuApp                bool                         `json:"feishu_app"`
	FeishuCallbackEncryption bool                         `json:"feishu_callback_encryption"`
	FeishuGroupBot           bool                         `json:"feishu_group_bot"`
	FeishuGroupBotSecret     bool                         `json:"feishu_group_bot_secret"`
	HIBP                     bool                         `json:"hibp"`
	EmailPassword            bool                         `json:"email_password"`
	Pushover                 bool                         `json:"pushover"`
	Bark                     bool                         `json:"bark"`
	Healthchecks             bool                         `json:"healthchecks"`
	AgentSecrets             map[string]AgentSecretStatus `json:"agent_secrets,omitempty"`
}

// SSHIdentityView exposes the public keys and fingerprints of Beacon's SSH channel and CA.
type SSHIdentityView struct {
	HostPublicKey   string `json:"host_public_key"`
	HostFingerprint string `json:"host_key_fingerprint"`
	CAPublicKey     string `json:"ca_public_key"`
	CAFingerprint   string `json:"ca_key_fingerprint"`
}

// SettingsView is the redacted view of Beacon's runtime settings returned to operators and agents.
type SettingsView struct {
	Version    int64             `json:"version"`
	Settings   Config            `json:"settings"`
	Configured ConfiguredSecrets `json:"configured_secrets"`
	SSH        SSHIdentityView   `json:"ssh_identity"`
}

// AgentSecretUpdate modifies a wake hook's credentials; nil pointers preserve existing values,
// and an empty string clears them.
type AgentSecretUpdate struct {
	Secret  *string           `json:"secret,omitempty"`
	Headers *string           `json:"headers,omitempty"`
	Map     map[string]string `json:"header_map,omitempty"`
}

// SecretUpdates modifies system credentials; nil pointers keep existing values, "" clears them.
type SecretUpdates struct {
	RulesToken              *string                      `json:"rules_token,omitempty"`
	VictoriaMetricsPassword *string                      `json:"victoriametrics_password,omitempty"`
	S3AccessKeyID           *string                      `json:"s3_access_key_id,omitempty"`
	S3SecretAccessKey       *string                      `json:"s3_secret_access_key,omitempty"`
	FeishuAppID             *string                      `json:"feishu_app_id,omitempty"`
	FeishuAppSecret         *string                      `json:"feishu_app_secret,omitempty"`
	FeishuVerificationToken *string                      `json:"feishu_verification_token,omitempty"`
	FeishuEncryptKey        *string                      `json:"feishu_encrypt_key,omitempty"`
	FeishuWebhookURL        *string                      `json:"feishu_webhook_url,omitempty"`
	FeishuWebhookSecret     *string                      `json:"feishu_webhook_secret,omitempty"`
	HIBPAPIKey              *string                      `json:"hibp_api_key,omitempty"`
	EmailPassword           *string                      `json:"email_password,omitempty"`
	PushoverUserKey         *string                      `json:"pushover_user_key,omitempty"`
	PushoverToken           *string                      `json:"pushover_token,omitempty"`
	BarkURL                 *string                      `json:"bark_url,omitempty"`
	HealthchecksBridgeURL   *string                      `json:"healthchecks_bridge_url,omitempty"`
	AgentSecrets            map[string]AgentSecretUpdate `json:"agent_secrets,omitempty"`
}

// SettingsInput updates settings and/or secrets atomically with optimistic concurrency control.
type SettingsInput struct {
	IfVersion int64          `json:"if_version,omitempty"`
	Settings  *Config        `json:"settings,omitempty"`
	Secrets   *SecretUpdates `json:"secrets,omitempty"`
	Note      string         `json:"note,omitempty"`
	// Cause is the agent run they are changed for and why, for the record.
	Cause store.Cause `json:"-"`
	// By is the person or the agent changing them (store.Principal.Key: user:NAME or agent:NAME), whose the
	// healing rules they save are; none for a token of its own, an import or the command line. ByCred is the
	// credential they came with (store.Principal.Cred), which an agent must say: a rule saved through an OAuth
	// sign-in is held to that sign-in.
	By     string `json:"-"`
	ByCred string `json:"-"`
	// NoJobs says that they may not run jobs, and so save no rule that runs one with their rights.
	NoJobs bool `json:"-"`
	// ByAgent says that an agent changes them: a rule it switches on runs as the agent, not as whoever saved it.
	ByAgent bool `json:"-"`
	// SamePeople holds the change to who people are in the chat now (ErrRecipients): whoever makes it does not
	// administer (store.Principal.Administers). A recipient's press on a card or a message acts as that person,
	// so whoever chose the recipients, or the keys the presses are checked with, would act as anyone.
	SamePeople bool `json:"-"`
	// ChatsLater lets a recipient have an ID for a chat that is not there yet (knownChats). Only beacon config
	// recipients on the host says so, and tells of each (Chatless): whoever then sets the chat up with a token may
	// not choose the recipients, and the Feishu app is refused without one.
	ChatsLater bool `json:"-"`
	// Linked are the secrets that come from items of the vault in place of typed ones, by their place (LinkInputs).
	// pushed says that the vault brings one by itself, which changes nothing else, nor whose the rules are.
	Linked map[string]vault.LinkValue `json:"-"`
	pushed bool
	// gone are the agents that are no more (names.go): the rules they saved are nobody's.
	gone []string
}

// SavedBy says who saves the settings, for the healing rules, which are whoever's saved them: p's key when it is a
// person or an agent, or no one; the credential p came with, since an OAuth sign-in may allow less than the agent has;
// whether p is an agent, and may run jobs, as a rule that runs one does with its rights; whether p may change who the
// recipients are, which only who administers does; and the run and the reason who came with, for the record.
func (in *SettingsInput) SavedBy(p store.Principal, why store.Cause) {
	in.Cause = why
	in.ByAgent, in.NoJobs, in.SamePeople = p.Agent != "", !p.Has("machines:ssh"), !p.Administers()
	if p.ActsForPerson() {
		in.By, in.ByCred = p.Key(), p.Cred()
	}
}

// Manager coordinates reading, encrypting, validating and hot-reloading Beacon's database settings.
type Manager struct {
	store   *store.Store
	aead    cipher.AEAD
	linkMAC []byte // of what the secrets are bound to (links.go)

	mu      sync.RWMutex
	version int64
	raw     Config
	cfg     *Config
	sec     Secrets
	hostKey ssh.Signer
	caKey   ssh.Signer
	sshView SSHIdentityView
	older   *Older // what is still to become notification channels (older.go)
	kept    bool   // version is of settings the store kept in memory: they may be lost with the lead
	hooks   []func(*Config)
	checks  []func(*Config) error

	givenURL string // the public address the environment gives (FollowEnvironment)
}

// OpenManager loads or seeds settings, encrypted secrets and SSH keys from st using masterKey.
func OpenManager(st *store.Store, masterKey []byte, seed Seed) (*Manager, error) {
	aead, err := secrets.DeriveAEAD(masterKey, settingsCipherDomain)
	if err != nil {
		return nil, err
	}
	mac, err := secrets.DeriveKey(masterKey, linkCipherDomain)
	if err != nil {
		return nil, err
	}
	m := &Manager{store: st, aead: aead, linkMAC: mac}
	stored, err := st.LoadSettings()
	if err != nil {
		return nil, err
	}

	var sshPair storedSSHKeys
	var sshBytes []byte
	if len(stored.SSHKeys) > 0 {
		plain, err := secrets.UnsealValue(aead, stored.SSHKeys, sshKeysAAD)
		if err != nil {
			return nil, fmt.Errorf("cannot unseal stored SSH keys: %w", err)
		}
		if err := json.Unmarshal(plain, &sshPair); err != nil {
			clear(plain)
			return nil, fmt.Errorf("invalid stored SSH keys: %w", err)
		}
		clear(plain)
	} else {
		if strings.TrimSpace(seed.SSHHostKeyPEM) != "" && strings.TrimSpace(seed.SSHCAKeyPEM) != "" {
			sshPair = storedSSHKeys{HostKey: seed.SSHHostKeyPEM, CAKey: seed.SSHCAKeyPEM}
		} else {
			sshPair, err = generateSSHPair()
			if err != nil {
				return nil, err
			}
		}
		rawSSH, err := json.Marshal(sshPair)
		if err != nil {
			return nil, err
		}
		sshBytes, err = secrets.SealValue(aead, rawSSH, sshKeysAAD)
		clear(rawSSH)
		if err != nil {
			return nil, err
		}
	}
	hostSigner, caSigner, sshView, err := parseSSHPair(sshPair)
	if err != nil {
		return nil, err
	}

	var ssec storedSecrets
	var secretBytes []byte
	secretsDirty := false
	if len(stored.Secrets) > 0 {
		plain, err := secrets.UnsealValue(aead, stored.Secrets, secretsAAD)
		if err != nil {
			return nil, fmt.Errorf("cannot unseal stored settings secrets: %w", err)
		}
		if err := json.Unmarshal(plain, &ssec); err != nil {
			clear(plain)
			return nil, fmt.Errorf("invalid stored settings secrets: %w", err)
		}
		clear(plain)
	} else {
		if seed.RulesToken != "" {
			ssec.RulesToken = seed.RulesToken
			secretsDirty = true
		}
		if seed.VictoriaMetricsPassword != "" {
			ssec.VictoriaMetricsPassword = seed.VictoriaMetricsPassword
			secretsDirty = true
		}
	}
	if ssec.RulesToken == "" {
		tok, err := randomHex(24) // 48 hex characters
		if err != nil {
			return nil, err
		}
		ssec.RulesToken = tok
		secretsDirty = true
	}
	if secretsDirty {
		secretBytes, err = m.sealSecrets(ssec)
		if err != nil {
			return nil, err
		}
	}

	var rawCfg Config
	var cfgBytes []byte
	var defaulted []string // what the first owner's browser may choose (FirstOwner)
	var upgraded string    // what upgradeStored did to settings of an earlier version
	if stored.Version > 0 && len(stored.Config) > 0 {
		if err := json.Unmarshal(stored.Config, &rawCfg); err != nil {
			return nil, fmt.Errorf("invalid stored settings: %w", err)
		}
		upgraded = upgradeStored(&rawCfg)
	} else {
		rawCfg = Defaults()
		applySeed(&rawCfg, seed)
		if seed.Language != "zh" && seed.Language != "en" {
			defaulted = append(defaulted, "language")
		}
		if seed.Timezone == "" {
			defaulted = append(defaulted, "timezone")
		}
		cfgBytes, err = json.Marshal(rawCfg)
		if err != nil {
			return nil, err
		}
	}

	older := takeOlder(&rawCfg, ssec)
	sec := toSecrets(ssec, sshPair)
	compiled, err := Compile(rawCfg, sec)
	if err != nil {
		return nil, err
	}
	savedCfg := stripRuntime(*compiled)
	if rawCfg.Escalation == nil {
		savedCfg.Escalation = nil
	}
	if len(cfgBytes) > 0 {
		cfgBytes, err = json.Marshal(savedCfg)
		if err != nil {
			return nil, err
		}
	}

	ver := stored.Version
	if ver == 0 || len(secretBytes) > 0 || len(sshBytes) > 0 {
		initVer, err := st.InitSettingsSeeds(cfgBytes, secretBytes, sshBytes, defaulted)
		if err != nil {
			return nil, err
		}
		if ver == 0 {
			ver = initVer
		}
		if len(stored.Secrets) > 0 && len(secretBytes) > 0 {
			// RulesToken was backfilled onto an existing secrets blob.
			body := stored.Config // as it was, what is to become notification channels included
			if len(body) == 0 {
				body = mustJSON(savedCfg)
			}
			if ver2, err := st.CommitSettings("beacon", "start", "initialise rules token", ver, body, secretBytes); err == nil {
				ver = ver2
			}
		}
	}

	if upgraded != "" {
		// Kept whether or not it can be stored now: the next start makes the change again.
		if body, err := upgradedBody(stored.Config, savedCfg); err == nil {
			if ver2, err := st.CommitSettings("beacon", "start", upgraded, ver, body, nil); err == nil {
				ver = ver2
			}
		}
	}

	m.version = ver
	m.raw = savedCfg
	m.cfg = compiled
	m.sec = sec
	m.hostKey = hostSigner
	m.caKey = caSigner
	m.sshView = sshView
	m.older = older
	st.KeepNames(m.forgetNames)
	return m, nil
}

func applySeed(c *Config, s Seed) {
	if s.PublicURL != "" {
		c.PublicURL = s.PublicURL
	}
	if s.VictoriaMetrics != "" {
		c.VictoriaMetrics.URL = s.VictoriaMetrics
	}
	if s.VictoriaMetricsUser != "" {
		c.VictoriaMetrics.Username = s.VictoriaMetricsUser
	}
	if c.SSH.PublicAddress = s.SSHPublicAddress; c.SSH.PublicAddress == "" {
		c.SSH.PublicAddress = sshAddress(c.PublicURL, s.SSHPort)
	}
	if len(s.TrustedProxies) > 0 {
		c.TrustedProxies = slices.Clone(s.TrustedProxies)
	}
	if s.Language == "zh" || s.Language == "en" {
		c.Language = s.Language
	}
	if s.Timezone != "" {
		c.Timezone = s.Timezone
	}
	switch s.BuiltinProbe {
	case "off", "0", "false":
		c.BuiltinProbe.Enabled = false
	case "on", "1", "true":
		c.BuiltinProbe.Enabled = true
	}
}

func stripRuntime(c Config) Config {
	c.Secrets = Secrets{}
	c.Location = nil
	c.Proxies = nil
	c.OnCallByID = nil
	c.Agents = slices.Clone(c.Agents)
	for i := range c.Agents {
		c.Agents[i].Secret = ""
		c.Agents[i].Headers = nil
		c.Agents[i].ServiceRe = nil
	}
	if c.Escalation != nil {
		esc := make(map[string]Policy, len(c.Escalation))
		for k, v := range c.Escalation {
			v.InitialPushover = false
			esc[k] = v
		}
		c.Escalation = esc
	}
	c.TrustedProxies = slices.Clone(c.TrustedProxies)
	c.SSH.SourceAddresses = slices.Clone(c.SSH.SourceAddresses)
	c.Security.TrustedSources = slices.Clone(c.Security.TrustedSources)
	c.Security.IgnoreProcesses = slices.Clone(c.Security.IgnoreProcesses)
	c.Security.AllowedPorts = cloneAllowedPorts(c.Security.AllowedPorts)
	c.Credentials.AllowedHosts = slices.Clone(c.Credentials.AllowedHosts)
	c.Feishu.OnCall = slices.Clone(c.Feishu.OnCall)
	c.Routing.GroupBy = slices.Clone(c.Routing.GroupBy)
	c.Routing.Routes = slices.Clone(c.Routing.Routes)
	c.Routing.Inhibit = slices.Clone(c.Routing.Inhibit)
	c.NotificationRules = slices.Clone(c.NotificationRules)
	c.notificationRules = nil
	return c
}

// OnChange registers a listener called synchronously whenever settings or secrets change.
func (m *Manager) OnChange(fn func(*Config)) {
	m.mu.Lock()
	m.hooks = append(m.hooks, fn)
	m.mu.Unlock()
}

// Check registers a check that a change of the settings must pass besides their own, for what only
// another part of Beacon can judge: whether the built-in probe's location may come or go, for one. Its
// error refuses the change as one of the settings' own would.
func (m *Manager) Check(fn func(*Config) error) {
	m.mu.Lock()
	m.checks = append(m.checks, fn)
	m.mu.Unlock()
}

// Current returns the compiled immutable Config snapshot and its database version.
func (m *Manager) Current() (*Config, int64) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg, m.version
}

// SSHSigners returns the channel's Ed25519 host key and certificate authority signers.
func (m *Manager) SSHSigners() (host, ca ssh.Signer) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.hostKey, m.caKey
}

// RulesToken returns the current bearer token accepted from the rule engine on /api/v2/alerts.
func (m *Manager) RulesToken() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.sec.RulesToken
}

// Reload re-reads settings and secrets from the database (used by PostgreSQL HA standbys). Those of a change made
// here meanwhile are never put back to what was read before it: they are read again.
func (m *Manager) Reload() error {
	for {
		r, err := m.read()
		if err != nil || r == nil {
			return err
		}
		if hooks, ok := m.apply(r); ok {
			for _, fn := range hooks {
				fn(r.cfg)
			}
			return nil
		}
	}
}

// reloaded is what the database holds, read while seen was the version in force.
type reloaded struct {
	seen, version int64
	raw           Config
	cfg           *Config
	sec           Secrets
	older         *Older
}

// read reads the stored settings; nil when they are those in force. The version in force is noted before: one
// noted after may be of a newer change, beside which what was read looks like another instance's.
func (m *Manager) read() (*reloaded, error) {
	m.mu.RLock()
	seen, kept := m.version, m.kept
	sshPair := storedSSHKeys{HostKey: m.sec.SSHHostKey, CAKey: m.sec.SSHCAKey}
	m.mu.RUnlock()
	stored, err := m.store.LoadSettings()
	if err != nil || stored.Version == 0 {
		return nil, err
	}
	same := stored.Version == seen && (!kept || m.store.Unsaved() != nil)
	if same {
		return nil, nil
	}
	var rawCfg Config
	if err := json.Unmarshal(stored.Config, &rawCfg); err != nil {
		return nil, err
	}
	var ssec storedSecrets
	if len(stored.Secrets) > 0 {
		plain, err := secrets.UnsealValue(m.aead, stored.Secrets, secretsAAD)
		if err != nil {
			return nil, err
		}
		err = json.Unmarshal(plain, &ssec)
		clear(plain)
		if err != nil {
			return nil, err
		}
	}
	older := takeOlder(&rawCfg, ssec)
	sec := toSecrets(ssec, sshPair)
	compiled, err := Compile(rawCfg, sec)
	if err != nil {
		return nil, err
	}
	savedCfg := stripRuntime(*compiled)
	if rawCfg.Escalation == nil {
		savedCfg.Escalation = nil
	}
	return &reloaded{seen: seen, version: stored.Version, raw: savedCfg, cfg: compiled, sec: sec, older: older}, nil
}

// apply puts r in force and answers who is to be told, unless the settings in force changed since r was read. That
// the versions differ decides, not which is higher: settings kept in memory alone may be lost with the lead.
func (m *Manager) apply(r *reloaded) ([]func(*Config), bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.version != r.seen {
		return nil, false
	}
	m.version, m.raw, m.cfg, m.sec = r.version, r.raw, r.cfg, r.sec
	m.older, m.kept = r.older, false
	return slices.Clone(m.hooks), true
}

// View returns a safe, secret-redacted representation of the current settings.
func (m *Manager) View() SettingsView {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.viewLocked()
}

func (m *Manager) viewLocked() SettingsView {
	agentStatus := map[string]AgentSecretStatus{}
	for _, a := range m.raw.Agents {
		as := m.sec.AgentSecrets[a.Key()]
		var names []string
		for k := range as.Headers {
			names = append(names, k)
		}
		sort.Strings(names)
		agentStatus[a.Key()] = AgentSecretStatus{
			HasSecret:   as.Secret != "",
			HeaderNames: names,
		}
	}
	settings := stripRuntime(*m.cfg) // with rules of its own
	for i := range settings.Agents {
		settings.Agents[i].SavedCred = "" // kept, and shown to nobody, as a saved job's (store.JobSchedule.CreatorCred)
	}
	return SettingsView{
		Version:  m.version,
		Settings: settings,
		Configured: ConfiguredSecrets{
			RulesToken:               m.sec.RulesToken != "",
			VictoriaMetricsPassword:  m.sec.VictoriaMetricsPassword != "",
			S3AccessKey:              m.sec.S3AccessKeyID != "" && m.sec.S3SecretAccessKey != "",
			FeishuApp:                m.sec.FeishuAppID != "" && m.sec.FeishuAppSecret != "",
			FeishuCallbackEncryption: m.sec.FeishuVerificationToken != "" && m.sec.FeishuEncryptKey != "",
			FeishuGroupBot:           m.sec.FeishuWebhookURL != "",
			FeishuGroupBotSecret:     m.sec.FeishuWebhookSecret != "",
			HIBP:                     m.sec.HIBPAPIKey != "",
			EmailPassword:            m.sec.EmailPassword != "",
			Pushover:                 m.sec.PushoverUserKey != "" && m.sec.PushoverToken != "",
			Bark:                     m.sec.BarkURL != "",
			Healthchecks:             m.sec.HealthchecksBridgeURL != "",
			AgentSecrets:             agentStatus,
		},
		SSH: m.sshView,
	}
}

func escalationSame(a, b map[string]Policy) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || va.Channel != vb.Channel || va.Buzz != vb.Buzz || va.Pushover != vb.Pushover || va.Bark != vb.Bark {
			return false
		}
	}
	return true
}

// Update validates, persists, audits and hot-reloads a settings and/or secrets change.
func (m *Manager) Update(ctx context.Context, actor, via string, in SettingsInput) (*Config, SettingsView, error) {
	m.mu.Lock()
	if in.IfVersion > 0 && in.IfVersion != m.version {
		cur := m.version
		m.mu.Unlock()
		return nil, SettingsView{}, fmt.Errorf("%w: version %d is in force, not %d", ErrSettingsConflict, cur, in.IfVersion)
	}
	if m.older != nil { // a save would lose them
		m.mu.Unlock()
		return nil, SettingsView{}, errOlderPending
	}
	nextCfg := stripRuntime(m.raw)
	if in.Settings != nil {
		nextCfg = stripRuntime(*in.Settings)
		// Preserve automatic escalation selection when omitted or unchanged from the auto-derived view.
		if in.Settings.Escalation == nil || (m.raw.Escalation == nil && m.cfg != nil && escalationSame(in.Settings.Escalation, m.cfg.Escalation)) {
			nextCfg.Escalation = nil
		}
		if nextCfg.RuleEngine.Expected == nil { // written by a client from before it
			nextCfg.RuleEngine = m.raw.RuleEngine
		}
		nextCfg.Upgrades = m.raw.Upgrades         // Beacon's own count, whatever was sent
		if in.Settings.NotificationRules == nil { // written by a client from before them: [] is none
			nextCfg.NotificationRules, nextCfg.DefaultNotification = slices.Clone(m.raw.NotificationRules), m.raw.DefaultNotification
		}
	}
	giveRuleIDs(nextCfg.Agents, m.raw.Agents)
	given, err := m.takeLinked(&nextCfg, &in, actor)
	if err != nil {
		m.mu.Unlock()
		return nil, SettingsView{}, err
	}
	if err := m.ownRules(nextCfg.Agents, in); err != nil {
		m.mu.Unlock()
		return nil, SettingsView{}, err
	}
	if err := carriedSecrets(nextCfg.Agents, m.raw.Agents, m.sec.AgentSecrets, in.Secrets); err != nil {
		m.mu.Unlock()
		return nil, SettingsView{}, err
	}
	nextSec, changedSecrets, err := applySecretUpdates(m.sec, in.Secrets, nextCfg.Agents)
	if err != nil {
		m.mu.Unlock()
		return nil, SettingsView{}, err
	}
	if in.SamePeople && (!slices.Equal(nextCfg.Feishu.OnCall, m.raw.Feishu.OnCall) ||
		nextSec.FeishuVerificationToken != m.sec.FeishuVerificationToken || nextSec.FeishuEncryptKey != m.sec.FeishuEncryptKey) {
		m.mu.Unlock()
		return nil, SettingsView{}, ErrRecipients
	}
	compiled, err := Compile(nextCfg, nextSec)
	if err == nil {
		err = carriedSettings(m.cfg, compiled, m.sec, in.Secrets)
	}
	if err == nil {
		err = m.staysPut(compiled, &nextSec, in.Linked)
	}
	if err == nil && !in.ChatsLater {
		err = m.knownChats(nextCfg.Feishu.OnCall, nextSec)
	}
	for _, check := range m.checks {
		if err == nil {
			err = check(compiled)
		}
	}
	if err != nil {
		m.mu.Unlock()
		return nil, SettingsView{}, err
	}
	cleanCfg := stripRuntime(*compiled)
	if nextCfg.Escalation == nil {
		cleanCfg.Escalation = nil
	}
	cfgBytes, err := json.Marshal(cleanCfg)
	if err != nil {
		m.mu.Unlock()
		return nil, SettingsView{}, err
	}
	if store.Rehearsing(ctx) {
		view := m.viewLocked()
		m.mu.Unlock()
		return compiled, view, nil
	}
	nextSec.Sources = m.sources(compiled, &nextSec, given)
	ssec := fromSecrets(nextSec)
	secBytes, err := m.sealSecrets(ssec)
	if err != nil {
		m.mu.Unlock()
		return nil, SettingsView{}, err
	}
	detail := buildAuditDetail(in.Settings != nil, changedSecrets, ruleChanges(m.raw.Agents, cleanCfg.Agents), in.Note)
	expect := m.version
	ver, err := m.store.CommitSettings(actor, via, detail, expect, cfgBytes, secBytes, in.Cause)
	if err != nil {
		m.mu.Unlock()
		if errors.Is(err, store.ErrConflict) {
			return nil, SettingsView{}, ErrSettingsConflict
		}
		return nil, SettingsView{}, err
	}
	m.version, m.kept = ver, false
	m.raw = cleanCfg
	m.cfg = compiled
	m.sec = nextSec
	view := m.viewLocked()
	hooks := slices.Clone(m.hooks)
	m.mu.Unlock()

	for _, fn := range hooks {
		fn(compiled)
	}
	return compiled, view, nil
}

// giveRuleIDs gives each rule of next without an ID one: the ID of the rule in old that has its name, so
// that who writes the whole list by names, as before there were IDs, keeps each rule's secrets; else its
// name, when that can be a key and is nobody's; else one made here.
func giveRuleIDs(next, old []Agent) {
	taken := map[string]bool{}
	for i := range next {
		next[i].ID, next[i].Name = strings.TrimSpace(next[i].ID), strings.TrimSpace(next[i].Name)
		taken[next[i].ID] = true
	}
	for i := range next {
		a := &next[i]
		if a.ID != "" || a.Name == "" {
			continue
		}
		id := a.Name
		if j := slices.IndexFunc(old, func(o Agent) bool { return o.Name == a.Name }); j >= 0 {
			id = old[j].Key()
		}
		for !agentIDRe.MatchString(id) || taken[id] {
			b := make([]byte, 4)
			_, _ = rand.Read(b)
			id = "hr-" + hex.EncodeToString(b)
		}
		a.ID, taken[id] = id, true
	}
}

// ruleKey is the ID of the rule in rules that key names, by its ID or by its name; key itself when none is.
func ruleKey(rules []Agent, key string) string {
	if slices.ContainsFunc(rules, func(a Agent) bool { return a.Key() == key }) {
		return key
	}
	if i := slices.IndexFunc(rules, func(a Agent) bool { return a.Name == key }); i >= 0 {
		return rules[i].Key()
	}
	return key
}

// knownChats holds a recipient's new ID to the chats there are: one for a chat with no channel does nothing, and
// whoever gives it takes themselves for told. An ID they had before stays when its channel goes.
func (m *Manager) knownChats(people []OnCaller, sec Secrets) error {
	for _, l := range m.chatless(people, sec) {
		if !slices.ContainsFunc(m.raw.Feishu.OnCall, func(p OnCaller) bool { return l.id(p) == l.id(l.who) }) {
			return fmt.Errorf("feishu.on_call: %s of %q needs %s, and there is none yet", l.field, l.who.Name, l.needs)
		}
	}
	return nil
}

// Chatless says which IDs of the recipients in force are for a chat that is not there yet, and so do nothing.
func (m *Manager) Chatless() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []string
	for _, l := range m.chatless(m.raw.Feishu.OnCall, m.sec) {
		out = append(out, l.String())
	}
	return out
}

// chatlessID is a recipient's ID for a chat that is not there: field names the ID, needs what brings the chat.
type chatlessID struct {
	who          OnCaller
	field, needs string
	id           func(OnCaller) string
}

func (l chatlessID) String() string {
	return fmt.Sprintf("%s of %q waits for %s", l.field, l.who.Name, l.needs)
}

func (m *Manager) chatless(people []OnCaller, sec Secrets) []chatlessID {
	kinds := map[string]bool{}
	for _, c := range m.store.Channels() {
		kinds[c.Type] = true
	}
	var out []chatlessID
	for _, chat := range []struct {
		field, needs string
		there        bool
		id           func(OnCaller) string
	}{
		{"open_id", "the Feishu app", sec.FeishuAppID != "", func(p OnCaller) string { return p.OpenID }},
		{"telegram_id", "a Telegram channel", kinds["telegram"], func(p OnCaller) string { return p.TelegramID }},
		{"slack_id", "a Slack channel", kinds["slack"], func(p OnCaller) string { return p.SlackID }},
	} {
		if chat.there {
			continue
		}
		for _, p := range people {
			if chat.id(p) != "" {
				out = append(out, chatlessID{who: p, field: chat.field, needs: chat.needs, id: chat.id})
			}
		}
	}
	return out
}

// ownRules says of each rule in next who saved it (SavedBy, SavedCred), with whose rights one of the kind job
// runs. A job's that does what it did keeps whom it had, so any person who may change the settings switches it off and on;
// one that is new, or does something else, or that an agent switches on, takes who saves it, a person or an
// agent, an agent held to the OAuth sign-in it came through. The job must be their own, or an agent's
// person's: nobody has another person's command run, and no agent has one run with rights it lacks, its
// person's among them.
// One that is off because its agent is gone is nobody's until someone whose job it is switches it on.
func (m *Manager) ownRules(next []Agent, in SettingsInput) error {
	for i := range next {
		a := &next[i]
		a.SavedBy, a.SavedCred = "", ""
		if in.pushed {
			if j := slices.IndexFunc(m.raw.Agents, func(old Agent) bool { return old.Key() == a.Key() }); j >= 0 {
				a.SavedBy, a.SavedCred = m.raw.Agents[j].SavedBy, m.raw.Agents[j].SavedCred
			}
			continue
		}
		if a.Kind != RuleJob {
			if err := m.ownCall(a, in); err != nil {
				return fmt.Errorf("agents.%s: %w", a.Name, err)
			}
			continue
		}
		a.fill()
		if j := slices.IndexFunc(m.raw.Agents, func(old Agent) bool { return old.sameWork(*a) }); j >= 0 {
			old := m.raw.Agents[j]
			if slices.Contains(in.gone, old.SavedBy) {
				a.Enabled = new(bool)
				continue
			}
			if !a.On() || old.SavedBy != "" && (old.On() || !in.ByAgent) {
				a.SavedBy, a.SavedCred = old.SavedBy, old.SavedCred
				continue
			}
		}
		if a.Job == "" {
			continue // Compile says so
		}
		if in.By == "" || in.NoJobs {
			return fmt.Errorf("agents.%s.job: a rule that runs a job is added and changed by the person or the agent whose job it is, or by that person's agent, with machines:ssh", a.Name)
		}
		if j, ok := m.store.JobSchedule(a.Job); !ok || !m.mayRun(in.By, j) {
			return fmt.Errorf("agents.%s.job: you have no saved job %q; a rule runs only a job of whoever saves it, or of an agent's person", a.Name, a.Job)
		}
		through, err := m.signIn(in.By, in.ByCred)
		if err != nil {
			return fmt.Errorf("agents.%s.job: %w", a.Name, err)
		}
		a.SavedBy, a.SavedCred = in.By, through
	}
	return nil
}

// ownCall says who saved a rule that calls out: who had it, while it does what it did, and else, or when it is
// switched on, whoever saves it now. A call takes nobody's rights, so nobody need be known: a rule from before
// they were kept, or saved with a token of its own, is nobody's, and is called as ever.
func (m *Manager) ownCall(a *Agent, in SettingsInput) error {
	secret := in.Secrets != nil && slices.ContainsFunc(slices.Collect(maps.Keys(in.Secrets.AgentSecrets)), func(key string) bool {
		return ruleKey([]Agent{*a}, key) == a.Key()
	})
	if j := slices.IndexFunc(m.raw.Agents, func(old Agent) bool { return old.Key() == a.Key() }); j >= 0 {
		switch old := m.raw.Agents[j]; {
		case slices.Contains(in.gone, old.SavedBy):
			a.Enabled = new(bool)
			return nil
		case in.gone != nil, old.sameCall(*a) && !secret && (old.On() || !a.On()): // it may lose its reporter
			a.SavedBy, a.SavedCred = old.SavedBy, old.SavedCred
			return nil
		}
	}
	if in.By == "" {
		return nil
	}
	through, err := m.signIn(in.By, in.ByCred)
	if err != nil {
		return err
	}
	a.SavedBy, a.SavedCred = in.By, through
	return nil
}

// signIn is the OAuth sign-in (grant:ID) that by, who came with cred, is held to; none for a person, nor for
// an agent with a token, but one that a sign-in of the agent's gave it (store.Token.Via). An agent whose credential is not said, or is of another kind, could be held to one:
// it is refused rather than guessed.
func (m *Manager) signIn(by, cred string) (string, error) {
	if !strings.HasPrefix(by, "agent:") {
		return "", nil
	}
	switch kind, _, _ := strings.Cut(cred, ":"); kind {
	case "grant":
		return cred, nil
	case "token":
		p, ok := m.store.PrincipalWith(by, cred)
		switch {
		case !ok:
			return "", fmt.Errorf("%s saves a rule with a token that has ended", by)
		case p.Grant != "":
			return "grant:" + p.Grant, nil
		}
		return "", nil
	}
	return "", fmt.Errorf("%s saves a rule without saying which credential it came with", by)
}

// mayRun reports whether a rule by may run the saved job j: their own, or an agent's person's, as an agent
// runs it by hand. A person's rule never runs a job an agent made: the agent could change what it runs, and
// have it run with the person's rights.
func (m *Manager) mayRun(by string, j store.JobSchedule) bool {
	if j.Creator == by {
		return true
	}
	name, isAgent := strings.CutPrefix(by, "agent:")
	if !isAgent {
		return false
	}
	a, ok := m.store.Agent(name)
	return ok && j.Creator == "user:"+a.Owner
}

// FirstOwnerChooses names those of language and timezone that FirstOwner would take now.
func (m *Manager) FirstOwnerChooses() ([]string, error) {
	keys, err := m.store.Defaulted()
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.DeleteFunc(keys, func(k string) bool { return !stillDefault(&m.raw, k) }), nil
}

// stillDefault says that nobody has changed the setting k, language or timezone, from Beacon's default.
func stillDefault(c *Config, k string) bool {
	defaults := Defaults()
	switch k {
	case "language":
		return c.Language == defaults.Language
	case "timezone":
		return c.Timezone == defaults.Timezone
	}
	return false
}

// FirstOwner gives a new install the language and time zone its first owner chose (lang, en or zh; zone,
// an IANA time zone; either may be empty), for those of the two its first start took Beacon's defaults
// for, as the seed did not give them, and that nobody has changed since. It is the first owner's alone:
// whatever it does, it does once. It answers the version it made, or 0 for none.
func (m *Manager) FirstOwner(ctx context.Context, actor, lang, zone string) (int64, error) {
	keys, err := m.store.TakeDefaulted()
	if err != nil || len(keys) == 0 {
		return 0, err
	}
	m.mu.RLock()
	next, ver := stripRuntime(m.raw), m.version
	m.mu.RUnlock()
	changed := false
	for _, k := range keys {
		if !stillDefault(&next, k) {
			continue
		}
		switch {
		case k == "language" && (lang == "en" || lang == "zh") && lang != next.Language:
			next.Language, changed = lang, true
		case k == "timezone" && zone != "" && zone != "Local" && zone != next.Timezone:
			if _, err := time.LoadLocation(zone); err == nil {
				next.Timezone, changed = zone, true
			}
		}
	}
	if !changed {
		return 0, nil
	}
	_, view, err := m.Update(ctx, actor, "console", SettingsInput{IfVersion: ver, Settings: &next, Note: "language and time zone from the first owner"})
	return view.Version, err
}

// RotateRulesToken generates a fresh 48-character hex rules token, commits it with an audit record,
// hot-reloads the gateway and returns the new token once.
func (m *Manager) RotateRulesToken(ctx context.Context, actor, via string, why store.Cause) (string, error) {
	tok, err := randomHex(24)
	if err != nil {
		return "", err
	}
	_, _, err = m.Update(ctx, actor, via, SettingsInput{
		Secrets: &SecretUpdates{RulesToken: &tok},
		Note:    "rotate rules token",
		Cause:   why,
	})
	if err != nil {
		return "", err
	}
	return tok, nil
}

func applySecretUpdates(cur Secrets, up *SecretUpdates, agents []Agent) (Secrets, []string, error) {
	out := cloneSecrets(cur)
	if out.AgentSecrets == nil {
		out.AgentSecrets = map[string]AgentSecret{}
	}
	var touched []string
	apply := func(dst *string, src *string, name string) {
		if src == nil {
			return
		}
		v := strings.TrimSpace(*src)
		if v != *dst {
			*dst = v
			touched = append(touched, name)
		}
	}
	if up != nil {
		if up.RulesToken != nil && strings.TrimSpace(*up.RulesToken) == "" {
			return Secrets{}, nil, errors.New("rules_token cannot be cleared; rotate it instead")
		}
		apply(&out.RulesToken, up.RulesToken, "rules_token")
		apply(&out.VictoriaMetricsPassword, up.VictoriaMetricsPassword, "victoriametrics_password")
		apply(&out.S3AccessKeyID, up.S3AccessKeyID, "s3_access_key_id")
		apply(&out.S3SecretAccessKey, up.S3SecretAccessKey, "s3_secret_access_key")
		apply(&out.FeishuAppID, up.FeishuAppID, "feishu_app_id")
		apply(&out.FeishuAppSecret, up.FeishuAppSecret, "feishu_app_secret")
		apply(&out.FeishuVerificationToken, up.FeishuVerificationToken, "feishu_verification_token")
		apply(&out.FeishuEncryptKey, up.FeishuEncryptKey, "feishu_encrypt_key")
		apply(&out.FeishuWebhookURL, up.FeishuWebhookURL, "feishu_webhook_url")
		apply(&out.FeishuWebhookSecret, up.FeishuWebhookSecret, "feishu_webhook_secret")
		apply(&out.HIBPAPIKey, up.HIBPAPIKey, "hibp_api_key")
		apply(&out.EmailPassword, up.EmailPassword, "email_password")
		apply(&out.PushoverUserKey, up.PushoverUserKey, "pushover_user_key")
		apply(&out.PushoverToken, up.PushoverToken, "pushover_token")
		apply(&out.BarkURL, up.BarkURL, "bark_url")
		apply(&out.HealthchecksBridgeURL, up.HealthchecksBridgeURL, "healthchecks_bridge_url")

		for name, au := range up.AgentSecrets {
			hookName := ruleKey(agents, name)
			as := out.AgentSecrets[hookName]
			changed := false
			if au.Secret != nil {
				v := strings.TrimSpace(*au.Secret)
				if v != as.Secret {
					as.Secret = v
					changed = true
				}
			}
			if au.Headers != nil {
				hdrs, err := ParseHeaders(*au.Headers)
				if err != nil {
					return Secrets{}, nil, fmt.Errorf("agents.%s.headers: %w", name, err)
				}
				as.Headers = hdrs
				changed = true
			} else if au.Map != nil {
				hdrs, err := ValidateHeadersMap(au.Map)
				if err != nil {
					return Secrets{}, nil, fmt.Errorf("agents.%s.headers: %w", hookName, err)
				}
				as.Headers = hdrs
				changed = true
			}
			out.AgentSecrets[hookName] = as
			if changed {
				touched = append(touched, "agent:"+hookName)
			}
		}
	}
	// Prune secrets belonging to rules removed from Settings.Agents, or that run a job now, which has none.
	keep := map[string]bool{}
	for _, a := range agents {
		keep[a.Key()] = a.Kind != RuleJob
	}
	for name := range out.AgentSecrets {
		if !keep[name] {
			delete(out.AgentSecrets, name)
		}
	}
	sort.Strings(touched)
	return out, touched, nil
}

// ruleChanges names the healing rules a change of the settings adds, changes, switches or removes: what
// runs by itself is in the audit log by its name.
func ruleChanges(old, next []Agent) []string {
	var out []string
	for _, a := range next {
		i := slices.IndexFunc(old, func(o Agent) bool { return o.Key() == a.Key() })
		if i < 0 {
			out = append(out, fmt.Sprintf("healing rule %q added", a.Name))
			continue
		}
		was, is := old[i], a
		if was.Name != is.Name {
			out = append(out, fmt.Sprintf("healing rule %q renamed %q", was.Name, is.Name))
		}
		was.Enabled, is.Enabled, was.Name, is.Name, was.ID, is.ID = nil, nil, "", "", "", ""
		if !bytes.Equal(mustJSON(was), mustJSON(is)) {
			out = append(out, fmt.Sprintf("healing rule %q changed", a.Name))
		}
		switch {
		case a.On() && !old[i].On():
			out = append(out, fmt.Sprintf("healing rule %q switched on", a.Name))
		case !a.On() && old[i].On():
			out = append(out, fmt.Sprintf("healing rule %q switched off", a.Name))
		}
	}
	for _, o := range old {
		if !slices.ContainsFunc(next, func(a Agent) bool { return a.Key() == o.Key() }) {
			out = append(out, fmt.Sprintf("healing rule %q removed", o.Name))
		}
	}
	return out
}

func buildAuditDetail(changedSettings bool, changedSecrets, rules []string, note string) string {
	var parts []string
	if changedSettings {
		parts = append(parts, "settings")
	}
	if len(changedSecrets) > 0 {
		parts = append(parts, "secrets("+strings.Join(changedSecrets, ",")+")")
	}
	if len(parts) == 0 {
		parts = append(parts, "settings")
	}
	parts = append(parts, rules...)
	out := strings.Join(parts, "; ")
	if n := strings.TrimSpace(note); n != "" {
		out += ": " + n
	}
	return out
}

func (m *Manager) sealSecrets(s storedSecrets) ([]byte, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	return secrets.SealValue(m.aead, raw, secretsAAD)
}

func toSecrets(s storedSecrets, sshPair storedSSHKeys) Secrets {
	return Secrets{
		RulesToken:              s.RulesToken,
		FeishuAppID:             s.FeishuAppID,
		FeishuAppSecret:         s.FeishuAppSecret,
		FeishuVerificationToken: s.FeishuVerificationToken,
		FeishuEncryptKey:        s.FeishuEncryptKey,
		FeishuWebhookURL:        s.FeishuWebhookURL,
		FeishuWebhookSecret:     s.FeishuWebhookSecret,
		HIBPAPIKey:              s.HIBPAPIKey,
		EmailPassword:           s.EmailPassword,
		PushoverUserKey:         s.PushoverUserKey,
		PushoverToken:           s.PushoverToken,
		BarkURL:                 s.BarkURL,
		HealthchecksBridgeURL:   s.HealthchecksBridgeURL,
		SSHHostKey:              sshPair.HostKey,
		SSHCAKey:                sshPair.CAKey,
		S3AccessKeyID:           s.S3AccessKeyID,
		S3SecretAccessKey:       s.S3SecretAccessKey,
		VictoriaMetricsPassword: s.VictoriaMetricsPassword,
		AgentSecrets:            s.AgentSecrets,
		Sources:                 s.Sources,
	}
}

func fromSecrets(s Secrets) storedSecrets {
	return storedSecrets{
		RulesToken:              s.RulesToken,
		FeishuAppID:             s.FeishuAppID,
		FeishuAppSecret:         s.FeishuAppSecret,
		FeishuVerificationToken: s.FeishuVerificationToken,
		FeishuEncryptKey:        s.FeishuEncryptKey,
		FeishuWebhookURL:        s.FeishuWebhookURL,
		FeishuWebhookSecret:     s.FeishuWebhookSecret,
		HIBPAPIKey:              s.HIBPAPIKey,
		EmailPassword:           s.EmailPassword,
		PushoverUserKey:         s.PushoverUserKey,
		PushoverToken:           s.PushoverToken,
		BarkURL:                 s.BarkURL,
		HealthchecksBridgeURL:   s.HealthchecksBridgeURL,
		S3AccessKeyID:           s.S3AccessKeyID,
		S3SecretAccessKey:       s.S3SecretAccessKey,
		VictoriaMetricsPassword: s.VictoriaMetricsPassword,
		AgentSecrets:            s.AgentSecrets,
		Sources:                 s.Sources,
	}
}

func generateSSHPair() (storedSSHKeys, error) {
	hostPEM, err := generateEd25519PEM("beacon-ssh-host")
	if err != nil {
		return storedSSHKeys{}, err
	}
	caPEM, err := generateEd25519PEM("beacon-ssh-ca")
	if err != nil {
		return storedSSHKeys{}, err
	}
	return storedSSHKeys{HostKey: hostPEM, CAKey: caPEM}, nil
}

func generateEd25519PEM(comment string) (string, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(block)), nil
}

func parseSSHPair(p storedSSHKeys) (host, ca ssh.Signer, view SSHIdentityView, err error) {
	host, err = ssh.ParsePrivateKey([]byte(p.HostKey))
	if err != nil {
		return nil, nil, SSHIdentityView{}, fmt.Errorf("invalid SSH host key: %w", err)
	}
	ca, err = ssh.ParsePrivateKey([]byte(p.CAKey))
	if err != nil {
		return nil, nil, SSHIdentityView{}, fmt.Errorf("invalid SSH CA key: %w", err)
	}
	if string(host.PublicKey().Marshal()) == string(ca.PublicKey().Marshal()) {
		return nil, nil, SSHIdentityView{}, errors.New("SSH host key and certificate authority must be distinct keys")
	}
	view = SSHIdentityView{
		HostPublicKey:   strings.TrimSpace(string(ssh.MarshalAuthorizedKey(host.PublicKey()))),
		HostFingerprint: ssh.FingerprintSHA256(host.PublicKey()),
		CAPublicKey:     strings.TrimSpace(string(ssh.MarshalAuthorizedKey(ca.PublicKey()))) + " beacon-ca",
		CAFingerprint:   ssh.FingerprintSHA256(ca.PublicKey()),
	}
	return host, ca, view, nil
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
