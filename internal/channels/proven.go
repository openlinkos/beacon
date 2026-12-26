package channels

import (
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
)

// unsavedForm begins the record of a test sent with a form before it was saved.
const unsavedForm = "the form, unsaved: "

// Proven reports whether there is a channel, one of the notification rules' own included, and whether a test
// has arrived by one that is there now: sent by the channel as it is kept, or with its form just before it was.
func (s *Service) Proven(cfg *config.Config) (kept, proven bool, err error) {
	saved := map[string]bool{}
	for _, c := range s.speaking() {
		saved[c.ID], saved[unsavedForm+c.Type+": "+c.Name+": ok"] = true, true
	}
	if cfg != nil {
		sec := cfg.Secrets
		for name, set := range map[string]bool{"feishu_app": sec.FeishuAppID != "" && sec.FeishuAppSecret != "", "feishu_group_bot": sec.FeishuWebhookURL != "",
			"pushover": sec.PushoverUserKey != "" && sec.PushoverToken != "", "bark": sec.BarkURL != ""} {
			if set {
				saved[name] = true
			}
		}
	}
	if len(saved) == 0 {
		return false, false, nil
	}
	tests, _, err := s.d.Store.AuditQuery(store.AuditFilter{Action: "channel_test", Limit: 1000})
	return true, slices.ContainsFunc(tests, func(e store.AuditEntry) bool {
		if strings.Contains(e.Detail, "failed: ") || !strings.HasSuffix(e.Detail, "ok") {
			return false
		}
		return e.Target != "" && saved[e.Target] || saved[e.Detail]
	}), err
}
