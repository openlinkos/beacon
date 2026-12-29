package bridge

import (
	"time"

	"github.com/openlinkos/beacon/internal/config"
)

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

// Unreached is a recipient whom the Feishu app does not reach in their own chat, since when, and why.
type Unreached struct {
	Name  string
	Since time.Time
	Error string
}

// unreachedAfter is how many cards in a row fail before a recipient is said not to be reached.
const unreachedAfter = 2

// recipientKey is what a recipient's failures are counted under: another app has failed at none.
func (b *Bridge) recipientKey(openID string) string {
	return "feishu_app/" + b.deliveryRoutes["app"][:min(16, len(b.deliveryRoutes["app"]))] + "/" + openID
}

// Unreached lists the recipients whose last cards all failed, where each has a card in their own chat; all
// reports whether that is everyone the app would tell.
func (b *Bridge) Unreached() (out []Unreached, all bool) {
	failures := b.d.Store.ChannelFailures()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.d.Feishu == nil || b.d.Config.Feishu.ChatID != "" {
		return nil, false
	}
	places := b.cardPlaces()
	for _, p := range places {
		if f := failures[b.recipientKey(p.to)]; f.Tries >= unreachedAfter {
			out = append(out, Unreached{Name: p.name, Since: f.Since, Error: f.Error})
		}
	}
	return out, len(out) > 0 && len(out) == len(places)
}

// Reached forgets the failures of a recipient whom a test by the app in force has reached.
func (b *Bridge) Reached(openID string) error {
	b.mu.Lock()
	key := b.recipientKey(openID)
	b.mu.Unlock()
	return b.d.Store.ClearChannelFailure(key)
}

func names(who []Unreached) []string {
	var out []string
	for _, u := range who {
		out = append(out, u.Name)
	}
	return out
}
