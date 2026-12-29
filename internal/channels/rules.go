package channels

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/notify"
)

// What the notification rules send with, the Feishu app, its group bot, Pushover and Bark, is kept in the
// settings, not here; the bridge sends by it. It is tested here, as the channels are.

// ruleNames are the channels of the notification rules, by the name the settings' configured_secrets give
// them, and what people call them.
var ruleNames = map[string]string{"feishu_app": "Feishu app", "feishu_group_bot": "Feishu group bot", "pushover": "Pushover", "bark": "Bark"}

const feishuApp = "feishu_app"

// RuleChannels lists them.
var RuleChannels = []string{feishuApp, "feishu_group_bot", "pushover", "bark"}

// RuleForm is one of them as its form stands: what is left empty is as the settings have it. Of the Feishu app's
// alert chat and recipients, what is nil is, since the app goes without a chat.
type RuleForm struct {
	Channel                        string
	FeishuDomain                   string
	FeishuChatID                   *string
	FeishuOnCall                   []config.OnCaller
	FeishuAppID, FeishuAppSecret   string
	FeishuWebhookURL, FeishuSecret string
	PushoverUserKey, PushoverToken string
	BarkURL                        string
}

// TestRule sends a test message by a channel of the notification rules, saved or as its form stands, and
// says how it went, as Test does. The message names itself as a test and wakes nobody: Pushover's has
// normal priority, not the emergency's, and Bark's does not ring through silent mode.
func (s *Service) TestRule(ctx context.Context, who Actor, cfg *config.Config, in RuleForm) (TestResult, error) {
	name, ok := ruleNames[in.Channel]
	if !ok {
		return TestResult{}, fmt.Errorf("%w: channel is one of %s", ErrBadInput, strings.Join(RuleChannels, ", "))
	}
	unsaved := false
	or := func(form, saved string) string {
		if form = strings.TrimSpace(form); form != "" && form != saved {
			unsaved = true
			return form
		}
		return saved
	}
	sec := cfg.Secrets
	var (
		note    string // before the test's record
		secrets []string
		send    func(context.Context, Message) error
	)
	need := func(fields ...[2]string) error {
		for _, f := range fields {
			if f[1] == "" {
				return fmt.Errorf("%w: %s needs %s", ErrBadInput, in.Channel, f[0])
			}
		}
		return nil
	}
	address := func(field, v string) error {
		if u, err := url.Parse(v); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil || u.Fragment != "" {
			return fmt.Errorf("%w: %s is an http:// or https:// address without credentials or a fragment", ErrBadInput, field)
		}
		return nil
	}
	var err error
	switch in.Channel {
	case "feishu_app":
		id, secret, domain := or(in.FeishuAppID, sec.FeishuAppID), or(in.FeishuAppSecret, sec.FeishuAppSecret), or(in.FeishuDomain, cfg.Feishu.Domain)
		kept := !unsaved
		to, people := receivers(cfg, in)
		if in.FeishuChatID != nil && strings.TrimSpace(*in.FeishuChatID) != cfg.Feishu.ChatID || in.FeishuOnCall != nil && !slices.Equal(in.FeishuOnCall, cfg.Feishu.OnCall) {
			unsaved = true
		}
		if domain != "" && domain != "feishu" && domain != "lark" {
			return TestResult{}, fmt.Errorf("%w: domain is one of feishu, lark", ErrBadInput)
		}
		err = need([2]string{"app_id", id}, [2]string{"app_secret", secret})
		for _, p := range in.FeishuOnCall {
			if err == nil && p.OpenID != "" && !strings.HasPrefix(p.OpenID, "ou_") {
				err = fmt.Errorf("%w: feishu.on_call: %q is not an open_id (ou_…)", ErrBadInput, p.OpenID)
			}
		}
		if err == nil && len(to) == 0 {
			err = fmt.Errorf("%w: %s needs chat_id, or a recipient with an open_id", ErrBadInput, in.Channel)
		}
		// Feishu and Lark are two services at two addresses: the app saved for one is not sent to the other.
		if saved := cmp.Or(cfg.Feishu.Domain, "feishu"); err == nil && cmp.Or(domain, "feishu") != saved {
			var again []string
			if sec.FeishuAppID != "" && strings.TrimSpace(in.FeishuAppID) == "" {
				again = append(again, "app_id")
			}
			if sec.FeishuAppSecret != "" && strings.TrimSpace(in.FeishuAppSecret) == "" {
				again = append(again, "app_secret")
			}
			if len(again) > 0 {
				err = errCarried(again)
			}
		}
		secrets = []string{id, secret} // both are kept as secrets
		if people != nil {
			note = toEach
		}
		send = func(ctx context.Context, m Message) error {
			api, card := s.feishu(id, secret, domain), feishu.NewCard(feishu.Header(m.Title, "", feishu.Blue), feishu.Markdown(bridge.CardText(m.Text)))
			errs := bridge.Each(ctx, len(to), func(ctx context.Context, i int) error {
				_, err := api.SendCard(ctx, to[i], card, fmt.Sprintf("%s-%d", m.Delivery, i))
				return err
			})
			if people == nil {
				return errs[0]
			}
			var failed []error
			for i, err := range errs {
				switch {
				case err != nil:
					failed = append(failed, fmt.Errorf("%s: %w", people[i], err))
				case kept && s.d.Bridge != nil:
					_ = s.d.Bridge.Reached(to[i])
				}
			}
			return errors.Join(failed...)
		}
	case "feishu_group_bot":
		bot := &notify.GroupBot{URL: or(in.FeishuWebhookURL, sec.FeishuWebhookURL), Secret: or(in.FeishuSecret, sec.FeishuWebhookSecret), Keyword: cfg.Feishu.WebhookKeyword}
		if err = need([2]string{"webhook_url", bot.URL}); err == nil {
			err = address("webhook_url", bot.URL)
		}
		secrets = []string{bot.URL, bot.Secret}
		send = func(ctx context.Context, m Message) error { return bot.Send(ctx, m.Title+"\n"+m.Text) }
	case "pushover":
		p := &notify.Pushover{API: cfg.Pushover.API, User: or(in.PushoverUserKey, sec.PushoverUserKey), Token: or(in.PushoverToken, sec.PushoverToken)}
		err = need([2]string{"user_key", p.User}, [2]string{"app_token", p.Token})
		secrets = []string{p.User, p.Token}
		send = func(ctx context.Context, m Message) error { return p.SendTest(ctx, m.Title, m.Text) }
	case "bark":
		b := &notify.Bark{URL: or(in.BarkURL, sec.BarkURL)}
		if err = need([2]string{"device_url", b.URL}); err == nil {
			err = address("device_url", b.URL)
		}
		secrets = []string{b.URL}
		send = func(ctx context.Context, m Message) error { return b.SendTest(ctx, m.Title, m.Text) }
	}
	if err != nil {
		return TestResult{}, err
	}
	if unsaved {
		note = unsavedForm + note
	}
	return s.try(ctx, who, in.Channel, name, in.Channel, note, secrets, send), nil
}

// receivers are whom the Feishu app's test goes to: the alert chat, or without one each recipient, whose names
// people has then.
func receivers(cfg *config.Config, in RuleForm) (to, people []string) {
	chat, all := cfg.Feishu.ChatID, cfg.Feishu.OnCall
	if in.FeishuChatID != nil {
		chat = strings.TrimSpace(*in.FeishuChatID)
	}
	if in.FeishuOnCall != nil {
		all = in.FeishuOnCall
	}
	if chat != "" {
		return []string{chat}, nil
	}
	for _, p := range all {
		if p.OpenID != "" {
			to, people = append(to, p.OpenID), append(people, p.Name)
		}
	}
	return to, people
}

// feishu is the Feishu app a test sends with; its calls count against the month's budget as the bridge's do.
func (s *Service) feishu(id, secret, domain string) feishu.API {
	if s.d.Feishu != nil {
		return s.d.Feishu(id, secret, domain)
	}
	count := func() {}
	if s.d.Bridge != nil {
		count = s.d.Bridge.CountFeishuCall
	}
	return feishu.New(id, secret, domain, s.d.Log, count)
}
