package channels

import (
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
)

// unsavedForm begins the record of a test sent with a form before it was saved.
const unsavedForm = "the form, unsaved: "

// toEach is in the record of a test by the Feishu app without an alert chat, which went to each recipient. It proves
// nothing of an alert chat, nor does the chat's of them.
const toEach = "to each recipient: "

// Heard says how far critical alerts are from reaching someone. A channel is known by its id, one of the
// notification rules' own by its name (RuleChannels).
type Heard struct {
	Kept   string // a channel there is, the first; "" for none
	Proven string // one by which a test has arrived: sent by it as it is kept, or with its form just before it was
	Takes  string // one that is proven and that critical alerts go to
	Rule   bool   // the last of these is one of the notification rules' own
	Name   string // and its name, where it is not
}

// Heard reads it from the channels there are now, those of the notification rules included, whatever their kind.
func (s *Service) Heard(cfg *config.Config) (Heard, error) {
	type channel struct {
		id, name, form string
		rule, takes    bool
	}
	var all []channel
	ms := slices.DeleteFunc(slices.Clone(s.monitors()), func(m monitor.Monitor) bool { return m.Paused })
	for _, c := range s.speaking() {
		takes := false
		for _, r := range routesOf([]store.NotificationChannel{c}, ms) {
			takes = takes || !r.silent()
		}
		all = append(all, channel{id: c.ID, name: c.Name, form: unsavedForm + c.Type + ": " + c.Name + ": ok", takes: takes})
	}
	if cfg != nil {
		for _, name := range RuleChannels {
			if bridge.HasRuleChannel(cfg, name) {
				all = append(all, channel{id: name, rule: true, takes: bridge.TellsBy(cfg, "critical", name)})
			}
		}
	}
	if len(all) == 0 {
		return Heard{}, nil
	}
	out := Heard{Kept: all[0].id, Rule: all[0].rule, Name: all[0].name}
	tests, _, err := s.d.Store.AuditQuery(store.AuditFilter{Action: "channel_test", Limit: 1000})
	if err != nil {
		return out, err
	}
	for _, c := range all {
		if c.rule && c.id == feishuApp && s.d.Bridge != nil {
			if _, all := s.d.Bridge.Unreached(); all { // whatever a test said once
				continue
			}
		}
		if !slices.ContainsFunc(tests, func(e store.AuditEntry) bool {
			return !strings.Contains(e.Detail, "failed: ") && strings.HasSuffix(e.Detail, "ok") &&
				(!c.rule || c.id != feishuApp || strings.Contains(e.Detail, toEach) == (cfg.Feishu.ChatID == "")) && (e.Target == c.id || c.form != "" && e.Detail == c.form)
		}) {
			continue
		}
		if out.Proven == "" || c.takes {
			out.Proven, out.Rule, out.Name = c.id, c.rule, c.name
		}
		if c.takes {
			out.Takes = c.id
			break
		}
	}
	return out, nil
}
