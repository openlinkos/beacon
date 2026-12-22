package bridge

import (
	"errors"

	"github.com/openlinkos/beacon/internal/store"
)

// ErrDrillHookNotFound applies both to missing hooks and hooks assigned to a different reporter.
var ErrDrillHookNotFound = errors.New("no active drill hook assigned to this reporter")

// DrillHookCheck describes the loaded firing configuration. It makes no call to either receiver.
type DrillHookCheck struct {
	SignedWebhook bool   `json:"signed_webhook"`
	MatchesDrill  bool   `json:"matches_drill"`
	DrillOnly     bool   `json:"drill_only"`
	CriticalChat  string `json:"critical_chat"`
}

// CheckDrillHook checks only the named hook and only for its configured reporter.
func (b *Bridge) CheckDrillHook(name string, who Actor) (DrillHookCheck, error) {
	hook, ok := b.ruleCalled(name)
	if !ok || !b.agentReporter(hook.Key(), hook.Reporter, who) {
		return DrillHookCheck{}, ErrDrillHookNotFound
	}
	group := store.Group{Severity: "critical", Labels: map[string]string{"service": "drill"}}
	chat := b.Delivery().CriticalChat
	if chat == "none" || chat == "channels" {
		// The drill's alert reaches people through the channels its monitor names, or the default ones.
		chat = "none"
		if len(b.channelsFor("drill")) > 0 {
			chat = "channels"
		}
	}
	return DrillHookCheck{
		SignedWebhook: hook.Kind == "webhook" && hook.Secret != "",
		MatchesDrill:  hook.On() && b.takes(hook, &group, "firing"),
		DrillOnly:     hook.Service == "drill" || hook.Service == "^drill$",
		CriticalChat:  chat,
	}, nil
}
