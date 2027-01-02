// Package config manages Beacon's runtime settings and encrypted secrets in the database.
//
// Process bootstrap parameters (data directory and listen addresses) are parsed in bootstrap.go;
// all operational settings and credentials live in the database, encrypted at rest under the
// deployment's master key, and take effect immediately when updated through the console, REST or MCP.
package config

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/exercise"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// OwnAlerts are the alerts Beacon judges from its own accounts and records (package watch), which can be
// switched off.
var OwnAlerts = []string{"OwnerRoleGiven", "SignInFailures", "SecretReadsUnusual", "SecretReflected",
	// what Beacon judges from machines' security events (package secevents)
	"UnexpectedLogin", "LoginBruteForce", "SuspiciousProcess", "ListeningPortOpened", "WatchedFileChanged"}

// Severities are the alert severities the bridge knows, from the most to the least urgent.
var Severities = []string{"critical", "warning", "info"}

// DefaultIncidentRetention is how long compact incident outcomes stay after recovery.
const DefaultIncidentRetention = 180 * 24 * time.Hour

// DefaultSecurityEventRetention is how long machines' security events stay.
const DefaultSecurityEventRetention = 30 * 24 * time.Hour

// Config holds Beacon's runtime operational settings stored in the database.
type Config struct {
	PublicURL      string   `json:"public_url"`
	TrustedProxies []string `json:"trusted_proxies"`
	Language       string   `json:"language"`
	Timezone       string   `json:"timezone"`

	// Upgrades counts the once-only changes these settings have had since they were first stored
	// (upgrades.go). Beacon keeps it: what a caller sends for it is ignored.
	Upgrades int `json:"upgrades,omitempty"`

	Routing         Routing         `json:"routing"`
	VictoriaMetrics VictoriaMetrics `json:"victoriametrics"`
	Gateway         Gateway         `json:"gateway"`
	RuleEngine      RuleEngine      `json:"rule_engine"`
	BuiltinProbe    BuiltinProbe    `json:"builtin_probe"`
	Storage         Storage         `json:"storage"`
	SSH             SSH             `json:"ssh"`
	Pages           Pages           `json:"pages"`
	Branding        Branding        `json:"branding"`
	Credentials     Credentials     `json:"credentials"`
	OAuth           OAuth           `json:"oauth"`
	Security        Security        `json:"security"`
	Email           Email           `json:"email"`

	Feishu       Feishu            `json:"feishu"`
	Pushover     Pushover          `json:"pushover"`
	Bark         Bark              `json:"bark"`
	Healthchecks Healthchecks      `json:"healthchecks"`
	Escalation   map[string]Policy `json:"escalation"`
	AckTTL       Duration          `json:"ack_ttl"`
	// NotificationRules are asked in order, and the first that applies to an alert decides who is told of it
	// and how often; DefaultNotification is the repeats of the default rule, which every other alert has
	// (notification_rules.go).
	NotificationRules   []NotificationRule `json:"notification_rules"`
	DefaultNotification Repeat             `json:"notification_default"`
	Agents              []Agent            `json:"agents"`
	// OwnAlertsOff are the alerts Beacon judges from its accounts and records that are switched off, by name
	// (OwnAlerts).
	OwnAlertsOff []string `json:"own_alerts_off"`
	Changes      Changes  `json:"changes"`

	Secrets    Secrets             `json:"-"`
	Location   *time.Location      `json:"-"`
	Proxies    []netip.Prefix      `json:"-"`
	OnCallByID map[string]OnCaller `json:"-"`

	notificationRules []notificationRule // NotificationRules, ready to be asked
}

// VictoriaMetrics configures queries and remote-write proxying to VictoriaMetrics.
type VictoriaMetrics struct {
	URL      string `json:"url"`
	Username string `json:"username"`
}

// Gateway configures the machine gateway's runtime options. PublicURL is the address machines use (probes,
// jobs that push, whatever sends alerts and changes) where it is another than Beacon's own, which answers
// them too: a second host name in front of the gateway's port, for one.
type Gateway struct {
	PublicURL      string `json:"public_url"`
	ExerciseTarget string `json:"exercise_target"`
}

// RuleEngine says whether a rule engine (vmalert or Prometheus) sends its alerts to Beacon, whose Watchdog
// Beacon then expects: it is not ready without it. A new install has none, until the first Watchdog
// arrives. An install from before Beacon could do without one is taken to have it: nil.
type RuleEngine struct {
	Expected *bool `json:"expected,omitempty"`
}

// InUse reports whether Beacon expects the rule engine's Watchdog.
func (r RuleEngine) InUse() bool { return r.Expected == nil || *r.Expected }

// MachineURL is the address machines use: the gateway's own, or else Beacon's; without a slash at its end,
// and empty while neither is known.
func (c *Config) MachineURL() string {
	u := c.Gateway.PublicURL
	if u == "" {
		u = c.PublicURL
	}
	return strings.TrimRight(u, "/")
}

// BuiltinProbe is Beacon's own probe location: the probe's cycle run in Beacon's process, checking the
// monitors from the centre's network as location BuiltinLocation, beside the locations whose probes run
// elsewhere. A new install has it on, and checks from its first minute; an install from before it keeps
// it off, as a probe may run on the centre's host as a location of its own already. Name is the
// location's public name, as status pages show it, and Region its region (overseas, or mainland for
// mainland China).
type BuiltinProbe struct {
	Enabled bool   `json:"enabled"`
	Name    string `json:"name,omitempty"`
	Region  string `json:"region,omitempty"`
}

// BuiltinLocation is the id of Beacon's own probe location.
const BuiltinLocation = "beacon"

// AuditStorage configures audit chain checkpointing and retention.
type AuditStorage struct {
	CheckpointInterval Duration `json:"checkpoint_interval"`
	Retention          Duration `json:"retention"`
}

// Storage configures database retention schedules.
type Storage struct {
	Audit             AuditStorage `json:"audit"`
	IncidentRetention Duration     `json:"incident_retention"`
	// SecurityEventRetention is how long machines' security events are kept: 30 days by default, 1 to 365.
	SecurityEventRetention Duration `json:"security_event_retention"`
}

// RecordingsS3 configures S3-compatible object storage for sealed SSH session recordings.
type RecordingsS3 struct {
	Endpoint string `json:"endpoint"`
	Region   string `json:"region"`
	Bucket   string `json:"bucket"`
}

// SSH configures the SSH bastion channel and session retention.
type SSH struct {
	PublicAddress   string   `json:"public_address"`
	SourceAddresses []string `json:"source_addresses"`
	Keep            Duration `json:"keep"`
	// ConnectivityCheck is how often Beacon checks every machine's SSH on its own, as JumpServer's
	// connectivity test: 5m, 15m or 1h, or off (only when someone asks).
	ConnectivityCheck string `json:"connectivity_check,omitempty"`
	// ConnectivityAccounts is which accounts of each machine those checks sign in as: default (its
	// default account) or all (each of its accounts, a sign-in each in its sshd log).
	ConnectivityAccounts string       `json:"connectivity_accounts,omitempty"`
	Recordings           string       `json:"recordings"`
	RecordingsS3         RecordingsS3 `json:"recordings_s3"`
}

// Pages configures signed share links opened from chat notifications.
type Pages struct {
	LinkTTL Duration `json:"link_ttl"`
}

// Credentials configures the vault: the hosts an API credential may be sent to, and the exposed-password check.
type Credentials struct {
	AllowedHosts []string `json:"allowed_hosts"`
	// ExposedPasswordCheck lets the vault's reports ask the Have I Been Pwned range API about passwords
	// (five hexadecimal digits of each SHA-1); off unless an owner switches it on.
	ExposedPasswordCheck bool `json:"exposed_password_check,omitempty"`
	// TwoFactorDirectoryCheck lets the vault's reports read 2fa.directory's list of sites that offer
	// two-step login with an authenticator app, fetched whole (nothing of the vault leaves Beacon); off
	// unless an owner switches it on.
	TwoFactorDirectoryCheck bool `json:"two_factor_directory_check,omitempty"`
	// Admins are the vault's admins besides the owners, as Bitwarden's Admin role: people (alice) and
	// groups of people (group:ops) who manage every collection and export the organisation, without
	// being Beacon's owners. The vault's settings stay the owners'.
	Admins []string `json:"admins,omitempty"`
	// AttachmentMaxMiB is the most one file attached to an item may hold, in MiB (0: 100).
	AttachmentMaxMiB int `json:"attachment_max_mib,omitempty"`
	// AttachmentVaultMaxMiB is the most a vault's attachments may hold together, in MiB: each person's
	// own vault with their file Sends, and the shared collections together (0: no limit).
	AttachmentVaultMaxMiB int `json:"attachment_vault_max_mib,omitempty"`
	// SendFileMaxMiB is the largest file a Send may share, in MiB (0: 100).
	SendFileMaxMiB int `json:"send_file_max_mib,omitempty"`
}

// SendFileLimit is the largest file a Send may share, in bytes (0: the vault's default).
func (c Credentials) SendFileLimit() int64 { return int64(c.SendFileMaxMiB) << 20 }

// MaxAttachmentMiB is the most credentials.attachment_max_mib may be.
const MaxAttachmentMiB = 4096

// AttachmentLimits are the vault's attachment limits in bytes: one file (0: the vault's default) and a
// vault's together (0: none).
func (c Credentials) AttachmentLimits() (file, vault int64) {
	return int64(c.AttachmentMaxMiB) << 20, int64(c.AttachmentVaultMaxMiB) << 20
}

// Branding configures public status page titles and attribution.
type Branding struct {
	Title     string `json:"title"`
	PoweredBy *bool  `json:"powered_by,omitempty"`
}

// OAuth configures how MCP clients sign in to Beacon.
type OAuth struct {
	ClientIDDocuments *bool `json:"client_id_documents,omitempty"`
}

// Documents reports whether Beacon fetches HTTPS client metadata documents.
func (o OAuth) Documents() bool { return o.ClientIDDocuments == nil || *o.ClientIDDocuments }

// Powered reports whether public pages include the Beacon footer.
func (b Branding) Powered() bool { return b.PoweredBy == nil || *b.PoweredBy }

// Name returns the deployment's public title, defaulting to Beacon.
func (b Branding) Name() string {
	if t := strings.TrimSpace(b.Title); t != "" {
		return t
	}
	return "Beacon"
}

// Routing groups and inhibits incoming alerts.
type Routing struct {
	GroupBy        []string    `json:"group_by"`
	GroupWait      Duration    `json:"group_wait"`
	GroupInterval  Duration    `json:"group_interval"`
	ResolveTimeout Duration    `json:"resolve_timeout"`
	Routes         []RouteRule `json:"routes"`
	Inhibit        []Inhibit   `json:"inhibit"`
}

// RouteRule overrides grouping and initial wait for matching alerts; the first match wins.
type RouteRule struct {
	Match     map[string]string `json:"match"`
	GroupBy   []string          `json:"group_by,omitempty"`
	GroupWait *Duration         `json:"group_wait,omitempty"`
}

// Inhibit is an inhibit rule, as Alertmanager has it: target alerts are muted while a source alert fires
// with the same Equal label values. Source and Target name a regular expression for each label, as the
// settings of before did; SourceMatchers and TargetMatchers are matchers as Alertmanager writes them
// (severity="critical", env!="test"), and an alert must match all of both. ID and Name are for the rules'
// list; a rule saved before it had them has an id made of what it says (Key).
type Inhibit struct {
	ID             string            `json:"id,omitempty"`
	Name           string            `json:"name,omitempty"`
	Source         map[string]string `json:"source,omitempty"`
	Target         map[string]string `json:"target,omitempty"`
	SourceMatchers []string          `json:"source_matchers,omitempty"`
	TargetMatchers []string          `json:"target_matchers,omitempty"`
	Equal          []string          `json:"equal,omitempty"`
}

// Feishu configures the Feishu app (interactive cards, callbacks, buzz) and group custom bot.
type Feishu struct {
	Domain         string     `json:"domain"`   // feishu (default) or lark
	Callback       string     `json:"callback"` // websocket (default) or http
	ChatID         string     `json:"chat_id"`  // the group the app's cards go to; empty: each recipient gets them in their own chat with it
	OnCall         []OnCaller `json:"on_call"`
	MonthlyBudget  int        `json:"monthly_budget"`
	WebhookKeyword string     `json:"webhook_keyword"`
}

// OnCaller is a recipient: a person who may act on alerts from the chat and receives buzz escalations: on the
// Feishu app's cards by their open_id, and on the buttons of Telegram and Slack notification channels
// that accept actions by their user id there. Each has a name and at least one of the three.
type OnCaller struct {
	OpenID     string `json:"open_id"`
	Name       string `json:"name"`
	TelegramID string `json:"telegram_id,omitempty"` // a Telegram user's numeric id
	SlackID    string `json:"slack_id,omitempty"`    // a Slack member id, such as U0123ABCD
}

// OnCallerIn finds the recipient whose user id in chat (feishu, telegram or slack) is id.
func (c *Config) OnCallerIn(chat, id string) (OnCaller, bool) {
	if c == nil || id == "" {
		return OnCaller{}, false
	}
	for _, p := range c.Feishu.OnCall {
		if chat == "feishu" && p.OpenID == id || chat == "telegram" && p.TelegramID == id || chat == "slack" && p.SlackID == id {
			return p, true
		}
	}
	return OnCaller{}, false
}

var (
	telegramUserRe = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
	slackMemberRe  = regexp.MustCompile(`^[UW][A-Z0-9]{2,20}$`)
)

// Pushover configures emergency iOS push notifications.
type Pushover struct {
	Retry  Duration `json:"retry"`
	Expire Duration `json:"expire"`
	API    string   `json:"api"`
}

// Bark configures Bark push notifications.
type Bark struct{}

// Healthchecks configures external dead-man's-switch heartbeat pings.
type Healthchecks struct{}

// Policy defines how alerts of one severity are delivered and escalated.
type Policy struct {
	Channel         string   `json:"channel"` // app, webhook or none
	Buzz            Duration `json:"buzz"`
	Pushover        Duration `json:"pushover"`
	Bark            Duration `json:"bark"`
	InitialPushover bool     `json:"-"`
}

// AgentSecret holds encrypted credentials for a single wake hook.
type AgentSecret struct {
	Secret  string            `json:"secret,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

// Secrets holds all system credentials decrypted in memory from the encrypted settings bucket.
type Secrets struct {
	RulesToken              string
	FeishuAppID             string
	FeishuAppSecret         string
	FeishuVerificationToken string
	FeishuEncryptKey        string
	FeishuWebhookURL        string
	FeishuWebhookSecret     string
	HIBPAPIKey              string // Have I Been Pwned's API key, for the vault's breach report
	EmailPassword           string // the mail server's password, for Beacon's own email (email.go)
	PushoverUserKey         string
	PushoverToken           string
	BarkURL                 string
	HealthchecksBridgeURL   string
	SSHHostKey              string
	SSHCAKey                string
	S3AccessKeyID           string
	S3SecretAccessKey       string
	VictoriaMetricsPassword string
	AgentSecrets            map[string]AgentSecret
	Sources                 map[string]store.SecretSource // where they came from (links.go)
}

// Duration is a time.Duration marshalled as compact strings such as "10m" or "24h".
type Duration time.Duration

// D returns the underlying time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %q is not a duration such as 10m or 4h", n.Line, n.Value)
	}
	*d = Duration(v)
	return nil
}

func (d Duration) MarshalYAML() (any, error) { return d.String(), nil }

// String formats durations compactly: 26h rather than 26h0m0s.
func (d Duration) String() string {
	s := time.Duration(d).String()
	if strings.HasSuffix(s, "m0s") {
		s = s[:len(s)-2]
	}
	if strings.HasSuffix(s, "h0m") {
		s = s[:len(s)-2]
	}
	return s
}

// MarshalJSON encodes the duration as a JSON string.
func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// UnmarshalJSON parses a compact duration string.
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("%s is not a duration such as \"10m\" or \"4h\" (a string)", b)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("%q is not a duration such as 10m or 4h", s)
	}
	*d = Duration(v)
	return nil
}

// sameThing are the labels that a critical alert and the warning it mutes have in common on a new install.
var sameThing = []string{"alertname", "service", "machine", "host", "instance"}

// Defaults returns a fresh Config populated with production defaults.
func Defaults() Config {
	var c Config
	c.Upgrades = settingsUpgrades
	c.VictoriaMetrics.URL = "http://127.0.0.1:8428"
	w := Duration(5 * time.Second)
	c.Routing.Routes = []RouteRule{
		{Match: map[string]string{"alertname": "MainlandPathDegraded|ServiceDegraded"}, GroupBy: []string{"alertname", "severity"}},
		{Match: map[string]string{"alertname": "ServiceDown", "severity": "critical"}, GroupWait: &w},
	}
	c.Routing.Inhibit = []Inhibit{
		{Source: map[string]string{"alertname": "ServiceDown"}, Target: map[string]string{"alertname": "ServiceDegraded|MainlandPathDegraded"}, Equal: []string{"service"}},
		{Source: map[string]string{"severity": "critical"}, Target: map[string]string{"severity": "warning"}, Equal: slices.Clone(sameThing)},
	}
	c.BuiltinProbe.Enabled = true     // a new install checks from itself at once
	c.RuleEngine.Expected = new(bool) // and has no rule engine
	c.defaults(Secrets{})
	c.Escalation = nil
	return c
}

// Compile applies defaults, binds secrets, validates all invariants and prepares derived lookup structures.
func Compile(c Config, sec Secrets) (*Config, error) {
	out := c
	out.Proxies = nil
	out.OnCallByID = nil
	out.Location = nil
	out.Secrets = cloneSecrets(sec)
	out.bindAgentSecrets()
	out.Feishu.ChatID = strings.TrimSpace(out.Feishu.ChatID) // blank is none
	out.defaults(out.Secrets)
	if err := out.validate(); err != nil {
		return nil, err
	}
	return &out, nil
}

func cloneSecrets(s Secrets) Secrets {
	out := s
	out.Sources = maps.Clone(s.Sources)
	if s.AgentSecrets != nil {
		out.AgentSecrets = make(map[string]AgentSecret, len(s.AgentSecrets))
		for k, v := range s.AgentSecrets {
			var hdrs map[string]string
			if len(v.Headers) > 0 {
				hdrs = make(map[string]string, len(v.Headers))
				for hk, hv := range v.Headers {
					hdrs[hk] = hv
				}
			}
			out.AgentSecrets[k] = AgentSecret{Secret: v.Secret, Headers: hdrs}
		}
	}
	return out
}

// WithDefaults is c with what it leaves out as Beacon then has it, for settings that are not saved yet.
func (c Config) WithDefaults() *Config {
	c.defaults(Secrets{})
	return &c
}

func (c *Config) defaults(sec Secrets) {
	set := func(s *string, v string) {
		if *s == "" {
			*s = v
		}
	}
	if c.SSH.Keep == 0 {
		c.SSH.Keep = Duration(180 * 24 * time.Hour)
	}
	set(&c.SSH.Recordings, "dir")
	if c.Branding.PoweredBy == nil { // unset is on: say so, as Settings shows it
		on := true
		c.Branding.PoweredBy = &on
	}
	if c.RuleEngine.Expected == nil {
		in := true
		c.RuleEngine.Expected = &in
	}
	set(&c.SSH.ConnectivityCheck, "5m")
	set(&c.SSH.ConnectivityAccounts, "default")
	if c.Routing.GroupBy == nil {
		c.Routing.GroupBy = slices.Clone(groupByDefault)
	}
	if c.Routing.GroupWait == 0 {
		c.Routing.GroupWait = Duration(30 * time.Second)
	}
	if c.Routing.GroupInterval == 0 {
		c.Routing.GroupInterval = Duration(2 * time.Minute)
	}
	if c.Routing.ResolveTimeout == 0 {
		c.Routing.ResolveTimeout = Duration(5 * time.Minute)
	}
	if c.Routing.Routes == nil {
		c.Routing.Routes = []RouteRule{}
	}
	if c.Routing.Inhibit == nil {
		c.Routing.Inhibit = []Inhibit{}
	}
	if c.TrustedProxies == nil {
		c.TrustedProxies = []string{}
	}
	if c.SSH.SourceAddresses == nil {
		c.SSH.SourceAddresses = []string{}
	}
	if c.Credentials.AllowedHosts == nil {
		c.Credentials.AllowedHosts = []string{}
	}
	if c.Feishu.OnCall == nil {
		c.Feishu.OnCall = []OnCaller{}
	}
	if c.Agents == nil {
		c.Agents = []Agent{}
	}
	if c.OwnAlertsOff == nil {
		c.OwnAlertsOff = []string{}
	}
	c.notificationDefaults()
	if c.Storage.Audit.CheckpointInterval == 0 {
		c.Storage.Audit.CheckpointInterval = Duration(24 * time.Hour)
	}
	if c.Storage.Audit.Retention == 0 {
		c.Storage.Audit.Retention = Duration(365 * 24 * time.Hour)
	}
	if c.Storage.IncidentRetention == 0 {
		c.Storage.IncidentRetention = Duration(DefaultIncidentRetention)
	}
	if c.Storage.SecurityEventRetention == 0 {
		c.Storage.SecurityEventRetention = Duration(DefaultSecurityEventRetention)
	}
	set(&c.Language, "zh")
	set(&c.Timezone, "Asia/Shanghai")
	set(&c.BuiltinProbe.Name, "Beacon")
	set(&c.BuiltinProbe.Region, "overseas")
	set(&c.Feishu.Domain, "feishu")
	set(&c.Feishu.Callback, "websocket")
	set(&c.Feishu.WebhookKeyword, "Beacon")
	set(&c.Pushover.API, pushoverAPI)
	if c.Feishu.MonthlyBudget == 0 {
		c.Feishu.MonthlyBudget = 10000
	}
	if c.Pushover.Retry == 0 {
		c.Pushover.Retry = Duration(time.Minute)
	}
	if c.Pushover.Expire == 0 {
		c.Pushover.Expire = Duration(3 * time.Hour)
	}
	if c.AckTTL == 0 {
		c.AckTTL = Duration(4 * time.Hour)
	}
	if c.Pages.LinkTTL == 0 {
		c.Pages.LinkTTL = Duration(30 * 24 * time.Hour)
	}
	c.Security.defaults()
	c.Email.defaults()
	c.agentDefaults()
	if c.Escalation == nil {
		ch := "none"
		switch {
		case sec.FeishuAppID != "" && sec.FeishuAppSecret != "":
			ch = "app"
		case sec.FeishuWebhookURL != "":
			ch = "webhook"
		}
		crit, info := Policy{Channel: ch}, Policy{Channel: ch}
		if ch == "app" {
			crit.Buzz = Duration(10 * time.Minute)
			if sec.FeishuWebhookURL != "" {
				info.Channel = "webhook"
			}
		}
		if sec.PushoverToken != "" && sec.PushoverUserKey != "" {
			crit.Pushover = Duration(15 * time.Minute)
			crit.InitialPushover = ch == "none"
		}
		c.Escalation = map[string]Policy{"critical": crit, "warning": {Channel: ch}, "info": info}
	}
}

func (c *Config) validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	sec := c.Secrets

	if c.PublicURL != "" {
		if u, err := url.Parse(c.PublicURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			bad("public_url %q is not an http(s) URL", c.PublicURL)
		}
	}
	if c.Gateway.PublicURL != "" {
		if u, err := url.Parse(c.Gateway.PublicURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			bad("gateway.public_url %q is not an http(s) URL", c.Gateway.PublicURL)
		}
	}
	if target := c.Gateway.ExerciseTarget; target != "" && (target != exercise.Endpoint(c.PublicURL) || len(target) > 512) {
		bad("gateway.exercise_target must be the built-in HTTPS drill URL at public_url")
	}
	for _, p := range c.TrustedProxies {
		if p == ContainerNetworks {
			c.Proxies = append(c.Proxies, containerNetworks()...)
			continue
		}
		pfx, err := netip.ParsePrefix(p)
		if err != nil {
			if a, err2 := netip.ParseAddr(p); err2 == nil {
				pfx = netip.PrefixFrom(a, a.BitLen())
			} else {
				bad("trusted_proxies: %q is not an address or a CIDR range", p)
				continue
			}
		}
		c.Proxies = append(c.Proxies, pfx.Masked())
	}
	if c.Language != "zh" && c.Language != "en" {
		bad("language must be zh or en, not %q", c.Language)
	}
	if t := c.Branding.Title; utf8.RuneCountInString(t) > 80 || strings.ContainsFunc(t, unicode.IsControl) {
		bad("branding.title must be one line of at most 80 characters")
	}
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		bad("timezone %q is not a time zone such as Asia/Shanghai", c.Timezone)
	}
	c.Location = loc
	if n := c.BuiltinProbe.Name; strings.TrimSpace(n) == "" || utf8.RuneCountInString(n) > 80 || strings.ContainsFunc(n, unicode.IsControl) {
		bad("builtin_probe.name is the location's public name: one line of at most 80 characters")
	}
	if r := c.BuiltinProbe.Region; r != "overseas" && r != "mainland" {
		bad("builtin_probe.region is overseas or mainland, not %q", r)
	}

	if c.SSH.PublicAddress != "" {
		if _, _, err := net.SplitHostPort(c.SSH.PublicAddress); err != nil {
			bad("ssh.public_address %q is not host:port", c.SSH.PublicAddress)
		}
	}
	for _, a := range c.SSH.SourceAddresses {
		if _, err := netip.ParsePrefix(a); err != nil {
			bad("ssh.source_addresses: %q is not a CIDR range such as 203.0.113.7/32", a)
		}
	}
	if c.SSH.Keep.D() < 24*time.Hour {
		bad("ssh.keep is at least 24h")
	}
	if _, ok := connectivityChecks[c.SSH.ConnectivityCheck]; !ok && c.SSH.ConnectivityCheck != "" {
		bad("ssh.connectivity_check %q: 5m, 15m, 1h or off", c.SSH.ConnectivityCheck)
	}
	if a := c.SSH.ConnectivityAccounts; a != "" && a != "default" && a != "all" {
		bad("ssh.connectivity_accounts %q: default or all", a)
	}
	if n := c.Credentials.AttachmentMaxMiB; n < 0 || n > MaxAttachmentMiB {
		bad("credentials.attachment_max_mib is 1 to 4096 (0: 100)")
	}
	if n := c.Credentials.AttachmentVaultMaxMiB; n < 0 || n > 1<<20 {
		bad("credentials.attachment_vault_max_mib is 0 (no limit) to 1048576")
	}
	if err := vault.CheckAdmins(c.Credentials.Admins); err != nil {
		bad("credentials.admins: %v", err)
	}
	if n := c.Credentials.SendFileMaxMiB; n < 0 || n > MaxAttachmentMiB {
		bad("credentials.send_file_max_mib is 1 to 4096 (0: 100)")
	}

	if t := c.Storage.Audit.CheckpointInterval.D(); t < time.Minute {
		bad("storage.audit.checkpoint_interval is at least 1m")
	}
	if t := c.Storage.Audit.Retention.D(); t < 24*time.Hour {
		bad("storage.audit.retention is at least 24h")
	}
	if d := c.Storage.SecurityEventRetention.D(); d < 24*time.Hour || d > 365*24*time.Hour {
		bad("storage.security_event_retention must be between 24h and 365 days (8760h)")
	}
	if c.Storage.IncidentRetention.D() < 0 {
		bad("storage.incident_retention cannot be negative")
	}

	sshRecording := c.SSH.Recordings
	if sshRecording == "" {
		sshRecording = "dir"
	}
	if sshRecording != "dir" && sshRecording != "s3" {
		bad("ssh.recordings %q: dir or s3", c.SSH.Recordings)
	}
	if sshRecording == "s3" {
		s3 := c.SSH.RecordingsS3
		if s3.Endpoint == "" || s3.Bucket == "" || sec.S3AccessKeyID == "" || sec.S3SecretAccessKey == "" {
			bad("ssh.recordings s3 requires endpoint, bucket, access_key_id and secret_access_key")
		}
		if u, err := url.Parse(s3.Endpoint); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			bad("ssh.recordings_s3.endpoint %q is not an http(s) URL such as https://s3.example.com", s3.Endpoint)
		}
	}

	if (c.VictoriaMetrics.Username == "") != (sec.VictoriaMetricsPassword == "") {
		bad("victoriametrics.username and victoriametrics_password go together: basic auth requires both")
	}
	if strings.ContainsAny(c.VictoriaMetrics.Username, ":\r\n") {
		bad("victoriametrics.username may not contain a colon or a line break")
	}
	if c.VictoriaMetrics.URL != "" {
		u, err := url.Parse(c.VictoriaMetrics.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			bad("victoriametrics.url must be an http(s) address without embedded credentials")
		}
	}
	if len(sec.RulesToken) > 0 && len(sec.RulesToken) < 24 {
		bad("rules_token is too short; use at least 24 random characters")
	}

	checkLabels := func(what string, m map[string]string) {
		for k, v := range m {
			if _, err := regexp.Compile("^(?:" + v + ")$"); err != nil {
				bad("%s: %s: %v", what, k, err)
			}
		}
	}
	for i, r := range c.Routing.Routes {
		if len(r.Match) == 0 {
			bad("routing.routes[%d] needs match", i)
		}
		if r.GroupWait != nil && r.GroupWait.D() < 0 {
			bad("routing.routes[%d].group_wait must be non-negative", i)
		}
		checkLabels(fmt.Sprintf("routing.routes[%d].match", i), r.Match)
	}
	errs = append(errs, c.validateInhibit()...)

	f := c.Feishu
	if sec.FeishuAppID != "" || sec.FeishuAppSecret != "" {
		if sec.FeishuAppID == "" || sec.FeishuAppSecret == "" {
			bad("feishu app_id and app_secret go together")
		}
		if !slices.ContainsFunc(f.OnCall, func(p OnCaller) bool { return p.OpenID != "" }) {
			bad("feishu.on_call needs at least one person: only they may act on cards and receive buzz escalations")
		}
	}
	if f.Domain != "feishu" && f.Domain != "lark" {
		bad("feishu.domain must be feishu or lark, not %q", f.Domain)
	}
	switch f.Callback {
	case "websocket":
	case "http":
		if sec.FeishuVerificationToken == "" {
			bad("feishu.callback http requires feishu_verification_token")
		}
		if sec.FeishuEncryptKey == "" {
			bad("feishu.callback http requires feishu_encrypt_key")
		}
	default:
		bad("feishu.callback must be websocket or http, not %q", f.Callback)
	}
	c.OnCallByID = map[string]OnCaller{}
	telegram, slack := map[string]bool{}, map[string]bool{}
	for _, p := range f.OnCall {
		who := cmp.Or(p.OpenID, p.TelegramID, p.SlackID)
		switch {
		case who == "":
			bad("feishu.on_call: %q needs a Feishu open_id, a Telegram user id or a Slack member id", p.Name)
		case p.Name == "":
			bad("feishu.on_call: %s needs a name", who)
		}
		if p.OpenID != "" {
			if !strings.HasPrefix(p.OpenID, "ou_") {
				bad("feishu.on_call: %q is not an open_id (ou_…)", p.OpenID)
			}
			if _, dup := c.OnCallByID[p.OpenID]; dup {
				bad("feishu.on_call: %s is listed twice", p.OpenID)
			}
			c.OnCallByID[p.OpenID] = p
		}
		if p.TelegramID != "" {
			if !telegramUserRe.MatchString(p.TelegramID) {
				bad("feishu.on_call: telegram_id %q is not a Telegram user id (digits)", p.TelegramID)
			}
			if telegram[p.TelegramID] {
				bad("feishu.on_call: telegram_id %s is listed twice", p.TelegramID)
			}
			telegram[p.TelegramID] = true
		}
		if p.SlackID != "" {
			if !slackMemberRe.MatchString(p.SlackID) {
				bad("feishu.on_call: slack_id %q is not a Slack member id (U… or W…)", p.SlackID)
			}
			if slack[p.SlackID] {
				bad("feishu.on_call: slack_id %s is listed twice", p.SlackID)
			}
			slack[p.SlackID] = true
		}
	}
	if f.MonthlyBudget < 100 {
		bad("feishu.monthly_budget %d is too small; minimum is 100 API calls per month", f.MonthlyBudget)
	}
	if sec.FeishuWebhookURL != "" {
		if u, err := url.Parse(sec.FeishuWebhookURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			bad("feishu_webhook_url must be an http(s) URL")
		}
	}
	if (sec.PushoverUserKey == "") != (sec.PushoverToken == "") {
		bad("pushover user_key and token go together")
	}
	if c.Pushover.Retry.D() < 30*time.Second {
		bad("pushover.retry must be at least 30s (a Pushover limit)")
	}
	if c.Pushover.Expire.D() > 3*time.Hour {
		bad("pushover.expire must be at most 3h (a Pushover limit)")
	}
	if sec.BarkURL != "" {
		if u, err := url.Parse(sec.BarkURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			bad("bark_url must be an http(s) URL")
		}
	}
	if sec.HealthchecksBridgeURL != "" {
		if u, err := url.Parse(sec.HealthchecksBridgeURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			bad("healthchecks_bridge_url must be an http(s) URL")
		}
	}
	for sev, p := range c.Escalation {
		if !slices.Contains(Severities, sev) {
			bad("escalation: %q is not a severity (%s)", sev, strings.Join(Severities, ", "))
		}
		switch p.Channel {
		case "app":
			if sec.FeishuAppID == "" || sec.FeishuAppSecret == "" {
				bad("escalation.%s uses the Feishu app, but Feishu app credentials are not configured", sev)
			}
		case "webhook":
			if sec.FeishuWebhookURL == "" {
				bad("escalation.%s uses the group bot, but feishu_webhook_url is not configured", sev)
			}
		case "none":
		case olderWebhook, olderSlack:
			bad("escalation.%s.channel: %s; such a channel takes alerts by itself, so none is right here", sev, OlderSetting(p.Channel))
		default:
			bad("escalation.%s.channel must be app, webhook or none, not %q", sev, p.Channel)
		}
		if p.Buzz < 0 || p.Pushover < 0 || p.Bark < 0 {
			bad("escalation.%s: durations cannot be negative", sev)
		}
		if p.Pushover > 0 && sec.PushoverToken == "" {
			bad("escalation.%s escalates to Pushover, but Pushover is not configured", sev)
		}
		if p.Bark > 0 && sec.BarkURL == "" {
			bad("escalation.%s escalates to Bark, but Bark is not configured", sev)
		}
		if p.Buzz > 0 && p.Channel != "app" {
			bad("escalation.%s: buzz requires the Feishu app channel", sev)
		}
	}
	for _, name := range c.OwnAlertsOff {
		if !slices.Contains(OwnAlerts, name) {
			bad("own_alerts_off: %q is not one of %s", name, strings.Join(OwnAlerts, ", "))
		}
	}
	if c.AckTTL.D() < 10*time.Minute {
		bad("ack_ttl must be at least 10m")
	}
	if ttl := c.Pages.LinkTTL.D(); ttl < time.Hour || ttl > 366*24*time.Hour {
		bad("pages.link_ttl must be between 1h and 366 days (8784h)")
	}
	errs = append(errs, c.validateNotifications()...)
	errs = append(errs, c.Security.validate()...)
	errs = append(errs, c.validateEmail()...)
	errs = append(errs, c.validateAgents()...)
	return errors.Join(errs...)
}

// Policy returns the delivery policy for a severity; unknown severities fall back to warning.
func (c *Config) Policy(severity string) Policy {
	if p, ok := c.Escalation[severity]; ok {
		return p
	}
	return c.Escalation["warning"]
}

// connectivityChecks are the values of ssh.connectivity_check, and how often each checks; off is -1.
var connectivityChecks = map[string]time.Duration{"5m": 5 * time.Minute, "15m": 15 * time.Minute, "1h": time.Hour, "off": -1}

// ConnectivityEvery is how often Beacon checks every machine's SSH on its own: -1 when it does not.
func (s SSH) ConnectivityEvery() time.Duration {
	if d, ok := connectivityChecks[s.ConnectivityCheck]; ok {
		return d
	}
	return 5 * time.Minute
}

// ConnectivityAll reports whether Beacon's own checks sign in as each of a machine's accounts, not only
// its default.
func (s SSH) ConnectivityAll() bool { return s.ConnectivityAccounts == "all" }

// PrivateURL reports whether address, Beacon's public_url, is one that only clients on the same computer or
// network reach: none, a loopback, private or link-local address, one of a carrier's or an overlay's shared
// range (100.64.0.0/10), a name without a domain, or one under a domain kept for local use.
func PrivateURL(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return true
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return !ip.IsGlobalUnicast() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
	}
	_, domain, named := strings.Cut(host, ".")
	if !named {
		return true
	}
	last := domain[strings.LastIndex(domain, ".")+1:]
	return slices.Contains([]string{"localhost", "local", "internal", "lan", "home", "test"}, last) || strings.HasSuffix(host, ".home.arpa")
}
