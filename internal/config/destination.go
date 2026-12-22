package config

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/openlinkos/beacon/internal/secrets"
)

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
