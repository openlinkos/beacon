package channels

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/feishu"
)

// What the Feishu app needs is set on Feishu's side, by a person: here is what Beacon can tell of it.

// AppCheck is how far the Feishu app in force is set up.
type AppCheck struct {
	Missing    []string // the permissions the app does not ask for
	Waiting    []string // those it asks for and its organisation has not granted
	Unapproved bool     // no version of the app is published and approved
	Unread     string   // why the permissions cannot be told
	// Listens says that the presses come over the long connection, and Hears that it is up.
	Listens, Hears bool
	// Test is the card sent to the alert chat, or to each recipient; nil when nothing can be sent yet.
	Test *TestResult
}

// scopeCovers are the permissions Beacon needs of the app, each with those that do as well, as Feishu's reference of
// each call has them.
var scopeCovers = map[string][]string{
	"im:message:send_as_bot": {"im:message"},
	"im:message:update":      {"im:message", "im:message:send_as_bot"},
	"im:message.urgent":      {"im:message.urgent:app_send"},
}

// CheckFeishuApp asks Feishu what the app in force may do, looks at its long connection and sends a test card, recorded
// as any test (channel_test). Buzzing nobody, it takes the permission for that as Feishu says it; whether Feishu passes
// the presses on is known only once somebody presses a button.
func (s *Service) CheckFeishuApp(ctx context.Context, who Actor, cfg *config.Config) (AppCheck, error) {
	id, secret := cfg.Secrets.FeishuAppID, cfg.Secrets.FeishuAppSecret
	if id == "" || secret == "" {
		return AppCheck{}, fmt.Errorf("%w: no Feishu app is connected", ErrBadInput)
	}
	var out AppCheck
	if s.d.Bridge != nil {
		out.Listens, out.Hears = s.d.Bridge.FeishuListening()
	}
	if app, ok := s.feishu(id, secret, cfg.Feishu.Domain).(feishu.Granter); ok {
		granted, err := app.Granted(ctx)
		switch {
		case errors.Is(err, feishu.ErrNotInstalled):
			out.Unapproved = true
		case err != nil:
			out.Unread = bridge.NoticeError(err, id, secret)
		default:
			out.Missing, out.Waiting = lacking(granted)
		}
	}
	if out.Unapproved || slices.Contains(slices.Concat(out.Missing, out.Waiting), feishu.SendScope) {
		return out, nil // the card would only fail
	}
	res, err := s.TestRule(ctx, who, cfg, RuleForm{Channel: feishuApp})
	if err != nil {
		return out, err
	}
	out.Test = &res
	return out, nil
}

// lacking are the permissions of feishu.Scopes that the app has not: not asked for, or asked for and not granted.
func lacking(granted map[string]bool) (missing, waiting []string) {
	for _, need := range feishu.Scopes {
		has, asked := granted[need]
		for _, other := range scopeCovers[need] {
			ok, there := granted[other]
			has, asked = has || ok, asked || there
		}
		switch {
		case has:
		case asked:
			waiting = append(waiting, need)
		default:
			missing = append(missing, need)
		}
	}
	return missing, waiting
}
