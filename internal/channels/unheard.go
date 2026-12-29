package channels

import (
	"fmt"
	"math/bits"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
)

// Critical alerts that reach nobody, and channels that nothing arrives by. An install may have no channel
// and no recipient, so whoever takes the last one away is not refused but told: before, by LastFor of the
// channel, and after, by a warning in the answer; and it is said on the overview and on the channels' page
// for as long as it is so. Hours nobody takes critical alerts in are refused instead (limits.go).

// Unheard is critical alerts that reach nobody: a monitor's, whose own channels they go to, or with no
// Monitor all that go to the default channels.
type Unheard struct {
	Monitor string `json:"monitor,omitempty"`
	Name    string `json:"name,omitempty"`
}

// What a channel is the last one for (View.LastFor): the alerts that go to the default channels, or those
// of a monitor that names it.
const (
	lastForDefault  = "default"
	lastForMonitors = "monitors"
)

// silent reports whether nobody takes a critical alert that goes this way, at any hour.
func (r route) silent() bool {
	n := 0
	for _, w := range r.deaf {
		n += bits.OnesCount64(w)
	}
	return n == store.WeekMinutes
}

// silent are the ways, of those routes, on which critical alerts reach nobody by a channel, the default
// one first; monitors that go the default way are not named beside it.
func silent(routes map[string]route) []Unheard {
	var out []Unheard
	for id, r := range routes {
		if (id == "" || r.own) && r.silent() {
			out = append(out, Unheard{Monitor: id, Name: r.monitor})
		}
	}
	slices.SortFunc(out, func(a, b Unheard) int { return strings.Compare(a.Monitor, b.Monitor) })
	return out
}

func (s *Service) tellsRecipients() bool {
	return s.d.Bridge != nil && s.d.Bridge.TellsRecipients("critical")
}

// lost are the critical alerts that would reach nobody now, whether or not there are any.
func (s *Service) lost() []Unheard {
	if s.tellsRecipients() {
		return nil
	}
	return silent(routesOf(s.speaking(), s.monitors()))
}

// Unheard are the critical alerts that reach nobody now, no channel and no recipient, where there is
// something to make them: a monitor that is checked, or for the default channels any alert Beacon keeps.
func (s *Service) Unheard() []Unheard {
	if s.tellsRecipients() {
		return nil
	}
	ms := slices.DeleteFunc(slices.Clone(s.monitors()), func(m monitor.Monitor) bool { return m.Paused })
	routes := routesOf(s.speaking(), ms)
	out := silent(routes)
	if len(out) == 0 || out[0].Monitor != "" {
		return out
	}
	for id, r := range routes {
		if id != "" && !r.own {
			return out
		}
	}
	if len(s.d.Store.Groups()) > 0 {
		return out
	}
	return out[1:]
}

// NeedsRecipients reports whether some critical alerts go to no channel, so that only the notification
// rules reach anybody for them.
func (s *Service) NeedsRecipients() bool {
	return len(silent(routesOf(s.speaking(), s.monitors()))) > 0
}

// Watch notes which critical alerts reach nobody, and gives what says, once a change is made, which others
// do now ("" when none).
func (s *Service) Watch() func() string {
	before := s.lost()
	return func() string {
		fresh := slices.DeleteFunc(s.lost(), func(u Unheard) bool {
			return slices.ContainsFunc(before, func(b Unheard) bool { return b.Monitor == u.Monitor })
		})
		if len(fresh) == 0 {
			return ""
		}
		whose := "critical alerts"
		if fresh[0].Monitor != "" { // the default ones are the most, and say enough
			names := make([]string, len(fresh))
			for i, u := range fresh {
				names[i] = u.Name
			}
			if len(names) > 3 {
				names = append(names[:3], fmt.Sprintf("%d more", len(names)-3))
			}
			whose += " of " + strings.Join(names, ", ")
		}
		return whose + " reach nobody now; let a channel take them, or add a recipient"
	}
}

// lastFor says what each channel is the last one for: without it, critical alerts would reach nobody.
func (s *Service) lastFor() map[string][]string {
	out := map[string][]string{}
	if s.tellsRecipients() {
		return out
	}
	for id, r := range routesOf(s.speaking(), s.monitors()) {
		if id != "" && !r.own || r.channels != 1 || r.silent() {
			continue
		}
		what := lastForMonitors
		if id == "" {
			what = lastForDefault
		}
		if !slices.Contains(out[r.only], what) {
			out[r.only] = append(out[r.only], what)
			slices.Sort(out[r.only])
		}
	}
	return out
}

// Failing is a channel that fails again and again, since when nothing arrived. When it is the notification rules'
// Feishu app, Name is the recipients whom it does not reach in their own chats.
type Failing struct {
	ID, Name   string
	Since      time.Time
	Recipients bool
}

// failsAgain is how many sends in a row fail before a channel is said to fail again and again.
const failsAgain = 2

// Failing lists the channels that fail again and again, by name, and the recipients the Feishu app does not reach.
func (s *Service) Failing() []Failing {
	failures := s.d.Store.ChannelFailures()
	var out []Failing
	for _, c := range s.speaking() {
		if f := failures[c.ID]; f.Tries >= failsAgain {
			out = append(out, Failing{ID: c.ID, Name: c.Name, Since: f.Since})
		}
	}
	if s.d.Bridge == nil {
		return out
	}
	if who, _ := s.d.Bridge.Unreached(); len(who) > 0 {
		f := Failing{ID: feishuApp, Since: who[0].Since, Recipients: true}
		for i, u := range who {
			if i > 0 {
				f.Name += ", "
			}
			f.Name += u.Name
			if u.Since.Before(f.Since) {
				f.Since = u.Since
			}
		}
		out = append(out, f)
	}
	return out
}
