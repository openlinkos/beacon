package bridge

import "github.com/openlinkos/beacon/internal/config"

// TellsRecipients reports whether an alert of a severity reaches the notification rules' recipients with
// some settings: in a chat, or by phone when nobody acknowledges it.
func TellsRecipients(c *config.Config, severity string) bool {
	s := c.Secrets
	return tellsRecipients(c.Policy(severity), providers{app: s.FeishuAppID != "" && s.FeishuAppSecret != "", bot: s.FeishuWebhookURL != "",
		pushover: s.PushoverUserKey != "" && s.PushoverToken != "", bark: s.BarkURL != ""})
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
