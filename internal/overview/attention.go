package overview

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// How long before it happens something is said to need handling.
const (
	certificateDays = 21 // unless the monitor says when to warn
	domainDays      = 30
	tokenDays       = 14
	maintenanceDays = 7
)

const day = 24 * time.Hour

// attention lists what needs handling, the most urgent first: what is so already (critical alerts that
// reach nobody, a channel that keeps failing, a location that stopped reporting, a machine Beacon could not sign in to, a saved job that failed, a healing rule that cannot run or keeps failing, a value an agent asked the caller for, something that expired), then
// what comes, by when. Certificates, domains, locations and maintenance are read with the monitors
// (watched), machines are the caller's (views), saved jobs and tokens those the caller lists.
func (s *Service) attention(ctx context.Context, p store.Principal, who bridge.Actor, now time.Time, ms []monitor.Monitor, watched bool, views []sshgate.MachineView) ([]Attention, error) {
	out := []Attention{}
	expiring := func(kind, id, name string, at time.Time, within int) {
		if at.IsZero() || at.Sub(now) > time.Duration(within)*day {
			return
		}
		days := int(math.Floor(at.Sub(now).Hours() / 24))
		out = append(out, Attention{Kind: kind, ID: id, Name: name, At: at.UTC(), Days: &days, now: !at.After(now)})
	}
	if watched {
		if s.Monitors.Eval != nil {
			histories := s.Monitors.Eval.Histories(ms)
			for _, m := range ms {
				h, name := histories[m.ID], cmp.Or(m.Name, m.ID)
				expiring(KindCertificate, m.ID, name, h.CertExpiry, cmp.Or(m.WarnDays(), certificateDays))
				if m.Type == monitor.TypeRDAP {
					expiring(KindDomain, m.ID, name, h.DomainExpiry, cmp.Or(m.WarnDays(), domainDays))
				}
			}
			cat := s.Monitors.Config.Catalog()
			for _, l := range cat.Locations {
				if !cat.Expected(l, now) { // the gateway refuses its results
					out = append(out, Attention{Kind: KindLocation, ID: l.ID, Name: cmp.Or(l.Name, l.ID), Status: LocationExpired, At: cat.Ends(l).UTC(), now: true})
				}
			}
			for id, at := range s.Monitors.Eval.Quiet(ms) {
				if l, ok := cat.Location(id); ok && cat.Expected(l, now) {
					out = append(out, Attention{Kind: KindLocation, ID: id, Name: cmp.Or(l.Name, id), At: at.UTC(), now: true})
				}
			}
		}
		for _, w := range s.Bridge.MaintenanceWindows() {
			if start, end, ok := next(w, now); ok {
				out = append(out, Attention{Kind: KindMaintenance, ID: w.ID, Name: w.Title, At: start.UTC(), Until: tp(end)})
			}
		}
	}
	if watched && s.Channels != nil {
		out = append(out, s.unreached(now)...)
	}
	for _, v := range views {
		if c := v.Connectivity; c != nil && c.Status != sshgate.SSHCheckReady {
			out = append(out, Attention{Kind: KindMachine, ID: v.Name, Name: v.Name, Status: string(c.Status), At: c.CheckedAt.UTC(), now: true})
		}
	}
	failed, err := s.failedJobs(ctx, p, who)
	if err != nil {
		return nil, err
	}
	out = append(out, failed...)
	if may(p, ruleScopes) {
		for _, r := range s.Bridge.StuckRules() {
			a := Attention{Kind: KindRule, ID: r.ID, Name: r.Name, Status: RuleFailing, At: now.UTC(), now: true}
			if r.Problem != nil {
				a.Status = r.Problem.Code
			} else {
				a.At = r.Failing.Since.UTC()
			}
			out = append(out, a)
		}
	}
	tokens, err := s.Bridge.Tokens(who)
	if err != nil {
		return nil, err
	}
	for _, t := range tokens {
		if !t.Expired { // one that expired says nothing until someone deletes it
			expiring(KindToken, t.Name, t.Name, t.Expires, tokenDays)
		}
	}
	agents, err := s.Bridge.Agents(who, "")
	if err != nil && !errors.Is(err, bridge.ErrForbidden) { // an agent without accounts:write lists none
		return nil, err
	}
	for _, a := range agents {
		for _, g := range a.Grants { // how an MCP client signed in as the agent
			if g.Expires.After(now) {
				expiring(KindToken, g.ID, a.Name, g.Expires, tokenDays)
			}
		}
	}
	if s.Inputs != nil {
		for _, r := range s.Inputs(p) {
			out = append(out, Attention{Kind: KindInput, ID: r.ID, Name: r.AskerName, Status: r.Reason, At: r.Created, Until: tp(r.Expires), now: true})
		}
	}
	if s.AccessRequests != nil {
		for _, r := range s.AccessRequests(p) {
			out = append(out, Attention{Kind: KindAccess, ID: r.ID, Name: r.AskerName, Status: bridge.WantTitle(p.Lang, r.Want, true), At: r.Created, Until: tp(r.Expires), now: true})
		}
	}
	rank := func(a Attention) int {
		switch {
		case !a.now:
			return 5
		case a.Kind == KindUnheard:
			return 0
		case a.Kind == KindLocation, a.Kind == KindChannel:
			return 1
		case a.Kind == KindMachine:
			return 2
		case a.Kind == KindJob, a.Kind == KindRule, a.Kind == KindInput, a.Kind == KindAccess:
			return 3
		}
		return 4
	}
	slices.SortFunc(out, func(a, b Attention) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), a.At.Compare(b.At), strings.Compare(a.Kind, b.Kind), strings.Compare(a.ID, b.ID))
	})
	return out[:min(len(out), maxAttention)], nil
}

// ofAll is the id of the row for critical alerts that reach nobody, when they are not one monitor's.
const ofAll = "critical"

// unreached is what keeps alerts from people: critical ones that reach nobody, in one row whichever they
// are, and the channels that fail again and again.
func (s *Service) unreached(now time.Time) []Attention {
	var out []Attention
	switch u := s.Channels.Unheard(); {
	case len(u) == 1 && u[0].Monitor != "":
		out = append(out, Attention{Kind: KindUnheard, ID: u[0].Monitor, Name: u[0].Name, Status: "monitor", At: now.UTC(), now: true})
	case len(u) > 0:
		out = append(out, Attention{Kind: KindUnheard, ID: ofAll, Name: "Critical alerts", At: now.UTC(), now: true})
	}
	for _, c := range s.Channels.Failing() {
		row := Attention{Kind: KindChannel, ID: c.ID, Name: c.Name, At: c.Since.UTC(), now: true}
		if c.Recipients {
			row.Status = ChannelRecipients
		}
		out = append(out, row)
	}
	return out
}

// failedJobs are the saved jobs the caller lists whose latest finished run, which the caller may open,
// failed on a machine, each by its run; and those with a schedule, switched on, whose latest run was refused,
// each by itself, since there is no run to open.
func (s *Service) failedJobs(ctx context.Context, p store.Principal, who bridge.Actor) ([]Attention, error) {
	if s.Gate == nil || !may(p, recordScopes) {
		return nil, nil
	}
	saved, err := s.Gate.Schedules(sshgate.Actor{Name: who.Name, Via: who.Via, Key: who.Key, Cred: who.Cred})
	if err != nil {
		return nil, err
	}
	var out []Attention
	for _, v := range saved {
		tried := slices.IndexFunc(v.Runs, func(r store.ScheduleRun) bool { return r.State != store.RunSkipped })
		if v.Enabled && v.Scheduled() && tried >= 0 && v.Runs[tried].State == store.RunRefused {
			out = append(out, Attention{Kind: KindJob, ID: v.ID, Name: v.Name, Status: JobRefused, At: v.Runs[tried].At.UTC(), now: true})
			continue
		}
		for _, run := range v.Runs { // the latest first
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if run.Job == "" { // it did not run
				continue
			}
			j, err := s.Gate.Job(p, run.Job)
			if err == nil && j.State == store.JobRunning {
				continue
			}
			if err == nil && sshgate.JobFailed(j) {
				out = append(out, Attention{Kind: KindJob, ID: j.ID, Name: v.Name, At: j.Ended.UTC(), now: true})
			}
			break // the latest that finished; one the caller may not open, or no longer kept, says nothing
		}
	}
	return out, nil
}

// next is the maintenance's next start within maintenanceDays, and its end; one in force now counts by the
// time after it.
func next(w store.Maintenance, now time.Time) (start, end time.Time, ok bool) {
	last := now.Add(maintenanceDays * day)
	if w.Schedule != nil { // look no further ahead than needed: a schedule is walked minute by minute
		if stop := last.Add(time.Duration(w.Schedule.Minutes+1) * time.Minute); w.Schedule.Minutes > 0 && stop.Before(w.EndsAt) {
			w.EndsAt = stop
		}
	}
	start, end, ok = w.Occurrence(now)
	if ok && !start.After(now) {
		start, end, ok = w.Occurrence(end)
	}
	return start, end, ok && start.After(now) && !start.After(last)
}
