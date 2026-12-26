package config

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/secrets"
)

// Destination is where a secret of the settings goes, for whoever is asked for one: the server it is sent to, or what
// it is instead. With none of them it is sent nowhere: it checks what comes in, or no server is set.
type Destination struct {
	Address  string   // the server: a web address, or a mail server and its port
	Clear    bool     // the connection is not encrypted
	Itself   bool     // it is an address
	Signs    bool     // it signs what is sent, and never is
	Settings []string // the settings that say which server, by their paths; none: it is always the same one
}

// The addresses of the services that have one of their own.
const (
	pushoverAPI = "https://api.pushover.net"
	feishuAPI   = "https://open.feishu.cn"
	larkAPI     = "https://open.larksuite.com"
	hibpAPI     = "https://haveibeenpwned.com"
)

// SecretGoes is where the secret called name goes with the settings c, and false for a name the settings have none of.
// A rule's are RuleSecretGoes. Where there are Settings, a secret stays when they change only while the server does
// (carriedSettings).
func (c Config) SecretGoes(name string) (Destination, bool) {
	switch name {
	case "victoriametrics_password":
		return toWeb(c.VictoriaMetrics.URL, "victoriametrics.url"), true
	case "email_password":
		c.Email.defaults()
		d := Destination{Clear: c.Email.Security == "none", Settings: []string{"email.host", "email.port", "email.security"}}
		if c.Email.Host != "" {
			d.Address = net.JoinHostPort(c.Email.Host, strconv.Itoa(c.Email.Port))
		}
		return d, true
	case "s3_access_key_id", "s3_secret_access_key":
		return toWeb(c.SSH.RecordingsS3.Endpoint, "ssh.recordings_s3.endpoint"), true
	case "pushover_user_key", "pushover_token":
		return toWeb(cmp.Or(c.Pushover.API, pushoverAPI), "pushover.api"), true
	case "feishu_app_id", "feishu_app_secret":
		if c.Feishu.Domain == "lark" {
			return toWeb(larkAPI, "feishu.domain"), true
		}
		return toWeb(feishuAPI, "feishu.domain"), true
	case "hibp_api_key":
		return toWeb(hibpAPI), true
	case "bark_url", "feishu_webhook_url", "healthchecks_bridge_url":
		return Destination{Itself: true}, true
	case "feishu_webhook_secret":
		return Destination{Signs: true}, true
	case "feishu_verification_token", "feishu_encrypt_key", "rules_token":
		return Destination{}, true
	}
	return Destination{}, false
}

// RuleSecretGoes is SecretGoes for the secret or the headers of the rule called name, by its ID or its name.
func (c Config) RuleSecretGoes(name string, headers bool) (Destination, bool) {
	i := slices.IndexFunc(c.Agents, func(a Agent) bool { return a.Key() == name || a.Name == name })
	if i < 0 {
		return Destination{}, false
	}
	a := c.Agents[i]
	d := toWeb(a.sendsTo(), "agents")
	if a.Kind != RuleGitHub && !headers {
		return Destination{Signs: true, Address: d.Address, Settings: d.Settings}, true
	}
	return d, true
}

func toWeb(address string, settings ...string) Destination {
	return Destination{Address: address, Clear: strings.HasPrefix(strings.ToLower(address), "http://"), Settings: settings}
}

func (e Email) server() secrets.MailServer {
	return secrets.MailServer{Host: e.Host, Port: strconv.Itoa(e.Port), Security: e.Security}
}

// carriedSettings refuses settings that would send the secrets kept beside them to another destination than the
// one they were saved for (secrets.SameDestination): VictoriaMetrics' password, the mail server's, the keys of
// the recordings' S3 storage, Pushover's and the Feishu app's (feishu and lark are two services at two
// addresses). was and next have their defaults. What is given with the change, or cleared by it, is not kept.
func carriedSettings(was, next *Config, kept Secrets, up *SecretUpdates) error {
	if up == nil {
		up = &SecretUpdates{}
	}
	type secret struct {
		key, kept string
		given     *string
	}
	var errs []error
	for _, d := range []struct {
		same    bool
		secrets []secret
	}{
		{secrets.SameDestination(was.VictoriaMetrics.URL, next.VictoriaMetrics.URL), []secret{
			{"victoriametrics_password", kept.VictoriaMetricsPassword, up.VictoriaMetricsPassword}}},
		{was.Email.server().Same(next.Email.server()), []secret{
			{"email_password", kept.EmailPassword, up.EmailPassword}}},
		{secrets.SameDestination(was.SSH.RecordingsS3.Endpoint, next.SSH.RecordingsS3.Endpoint), []secret{
			{"s3_access_key_id", kept.S3AccessKeyID, up.S3AccessKeyID}, {"s3_secret_access_key", kept.S3SecretAccessKey, up.S3SecretAccessKey}}},
		{secrets.SameDestination(was.Pushover.API, next.Pushover.API), []secret{
			{"pushover_user_key", kept.PushoverUserKey, up.PushoverUserKey}, {"pushover_token", kept.PushoverToken, up.PushoverToken}}},
		{was.Feishu.Domain == next.Feishu.Domain, []secret{
			{"feishu_app_id", kept.FeishuAppID, up.FeishuAppID}, {"feishu_app_secret", kept.FeishuAppSecret, up.FeishuAppSecret}}},
	} {
		for _, s := range d.secrets {
			if !d.same && s.kept != "" && s.given == nil {
				errs = append(errs, fmt.Errorf("%s: "+secrets.GiveAgain, s.key, "it"))
			}
		}
	}
	return errors.Join(errs...)
}
