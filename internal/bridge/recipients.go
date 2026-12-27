package bridge

import "github.com/openlinkos/beacon/internal/config"

// TellsRecipients reports whether an alert of a severity reaches the notification rules' recipients with
// some settings: in a chat, or by phone when nobody acknowledges it.
func TellsRecipients(c *config.Config, severity string) bool {
	return tellsRecipients(c.Policy(severity), providersOf(c))
}

func providersOf(c *config.Config) providers {
	s := c.Secrets
	return providers{app: s.FeishuAppID != "" && s.FeishuAppSecret != "", bot: s.FeishuWebhookURL != "",
		pushover: s.PushoverUserKey != "" && s.PushoverToken != "", bark: s.BarkURL != ""}
}

// ruleProviders are the notification rules' own channels by name, as the settings' test has them.
var ruleProviders = map[string]func(providers) bool{
	"feishu_app": func(p providers) bool { return p.app }, "feishu_group_bot": func(p providers) bool { return p.bot },
	"pushover": func(p providers) bool { return p.pushover }, "bark": func(p providers) bool { return p.bark },
}

// HasRuleChannel reports whether one of the notification rules' own channels is set up.
func HasRuleChannel(c *config.Config, channel string) bool {
	has, ok := ruleProviders[channel]
	return ok && has(providersOf(c))
}

// TellsBy reports whether an alert of a severity goes out by one of the notification rules' own channels, on
// its own: were the others gone, the recipients would still hear of it.
func TellsBy(c *config.Config, severity, channel string) bool {
	if !HasRuleChannel(c, channel) {
		return false
	}
	return tellsRecipients(c.Policy(severity), providers{app: channel == "feishu_app", bot: channel == "feishu_group_bot", pushover: channel == "pushover", bark: channel == "bark"})
}

// TellsRecipients is TellsRecipients for the settings in force.
func (b *Bridge) TellsRecipients(severity string) bool {
	rt := b.rt()
	return tellsRecipients(rt.Config.Policy(severity), providers{app: rt.Feishu != nil, bot: rt.Bot != nil, pushover: rt.Pushover != nil, bark: rt.Bark != nil})
}

// providers are what there is to tell the recipients by.
type providers struct{ app, bot, pushover, bark bool }

func tellsRecipients(p config.Policy, has providers) bool {
	chat := p.Channel == "app" || p.Channel == "webhook"
	return p.Channel == "app" && has.app || chat && has.bot ||
		has.pushover && (p.Pushover > 0 || p.InitialPushover || chat) || has.bark && p.Bark > 0
}
