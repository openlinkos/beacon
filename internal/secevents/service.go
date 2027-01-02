// Package secevents takes the security events machines' collectors send (logins, processes that started,
// listening ports, watched files), keeps them in a list of their own and judges them: five detections, each
// one of Beacon's own alerts (detect.go). It detects, tells and records; it does nothing to a machine.
//
// An event is what a machine says, and the machine may be compromised. So the machine's name comes from its
// token, every text is cleaned and cut and secrets are taken out before anything is kept (clean.go), and what
// one machine sends is bounded: how many events are kept of it (limit.go, with a count of what was left out,
// which the list shows), what is remembered of it, and what one alert carries. A detection sees every event,
// kept or not.
//
// What is known of each machine (when it was first heard, its listening ports, its failed logins of the last
// minutes, its alerts) is kept in the database, so that a restart, or the standby that takes over, goes on in
// the middle of a burst.
package secevents

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// Store keeps the events and the state; *store.Store has it.
type Store interface {
	RecordSecurityEvents(rows []store.SecurityEvent) error
	SecurityEvents(f store.SecurityEventFilter, scope *store.RecordScope) ([]store.SecurityEvent, int, error)
	SecurityEventsState() ([]byte, error)
	PutSecurityEventsState([]byte) error
	Machine(name string) (store.Machine, bool)
	Groups() []store.Group
}

// Settings are the settings the detections read, as they are now.
type Settings struct {
	Off              []string            // own_alerts_off
	TrustedSources   []string            // security.trusted_sources
	IgnoreProcesses  []string            // security.ignore_processes
	AllowedPorts     map[string][]string // security.allowed_ports
	SourceAddresses  []string            // ssh.source_addresses: Beacon's own addresses towards the machines
	SSHPublicAddress string              // ssh.public_address
	Retention        time.Duration       // storage.security_event_retention
}

// SettingsOf reads them from the configuration.
func SettingsOf(c *config.Config) Settings {
	return Settings{Off: c.OwnAlertsOff, TrustedSources: c.Security.TrustedSources, IgnoreProcesses: c.Security.IgnoreProcesses,
		AllowedPorts: c.Security.AllowedPorts, SourceAddresses: c.SSH.SourceAddresses, SSHPublicAddress: c.SSH.PublicAddress,
		Retention: c.Storage.SecurityEventRetention.D()}
}

// Deps are what the service needs. Post takes the alerts (the router's Ingest, as package watch has it).
// Everything but Store may be nil.
type Deps struct {
	Store    Store
	Post     func(sender string, alerts []router.Postable) error
	Settings func() Settings
	// OwnCAs are the fingerprints (SHA256:…) of the authority that signs Beacon's certificates for machines.
	OwnCAs func() []string
	// Resolve looks a host name up; nil uses the system's resolver.
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	// Dropped is told of each event that was not kept, with why: its kind when the machine sent too many,
	// invalid, or old.
	Dropped func(why string)
	Now     func() time.Time
	Log     *slog.Logger
}

const (
	maxHosts   = 5000             // machines remembered
	maxPerCall = 5000             // events taken of one request; the rest is counted as left out
	saveEvery  = 15 * time.Second // the state is kept this often while it changes, and at once when an alert begins or ends
	postEvery  = 30 * time.Second // and the alerts that stand are said again this often
	forgetHost = 90 * 24 * time.Hour
	lentFor    = time.Hour // how long the secrets given to a command on a machine are looked for in what it reports
	maxLent    = 200       // of one machine
	postAtOnce = 500       // alerts in one post (the router takes router.MaxAlerts)
)

// host is what is known of one machine.
type host struct {
	First    time.Time            `json:"first"` // when it was first heard
	Heard    time.Time            `json:"heard"`
	Known    map[string]bool      `json:"known,omitempty"`   // its listening ports (tcp/80)
	Strange  map[string]time.Time `json:"strange,omitempty"` // those that opened later and are still open
	Fails    times                `json:"fails"`
	Standing map[string]*standing `json:"standing,omitempty"`
	Dropped  map[string]*Dropped  `json:"dropped,omitempty"` // by why

	budget         budget
	began, changed bool
}

// raised is an alert that fires.
type raised struct {
	Labels map[string]string `json:"labels"`
	Starts time.Time         `json:"starts"`
}

type state struct {
	Hosts  map[string]*host   `json:"hosts"`
	Alerts map[string]*raised `json:"alerts"` // by machine and standingKey
}

// Service receives, keeps and judges the security events.
type Service struct {
	d Deps

	posting sync.Mutex // one at a time decides what fires and posts it
	mu      sync.Mutex
	st      state
	loaded  bool
	dirty   bool
	saved   time.Time
	posted  time.Time
	swept   time.Time

	names names

	lentMu sync.Mutex
	lent   map[string][]lentSecret
}

type lentSecret struct {
	mask.Secret
	at time.Time
}

// New makes a service; its state is read with the first event, or when Run begins.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if d.Settings == nil {
		d.Settings = func() Settings { return Settings{} }
	}
	if d.Resolve == nil {
		d.Resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	return &Service{d: d, st: state{Hosts: map[string]*host{}, Alerts: map[string]*raised{}},
		names: names{resolved: map[string]resolved{}, dialled: map[string]map[netip.Addr]bool{}}, lent: map[string][]lentSecret{}}
}

func (s *Service) now() time.Time { return s.d.Now().Round(0) }

// rulesOf reads the settings as the detections take them. What does not parse was refused when it was saved.
func rulesOf(set Settings) *rules {
	r := &rules{off: map[string]bool{}, ignore: set.IgnoreProcesses, ports: map[string][]config.PortRule{}}
	for _, name := range set.Off {
		r.off[name] = true
	}
	for _, source := range set.TrustedSources {
		if p, err := config.ParseSource(source); err == nil {
			r.trusted = append(r.trusted, p)
		}
	}
	for machine, ports := range set.AllowedPorts {
		for _, port := range ports {
			if p, err := config.ParsePortRule(port); err == nil {
				r.ports[machine] = append(r.ports[machine], p)
			}
		}
	}
	return r
}

// Lent takes the secrets Beacon gave to a command or a file on a machine (vault.Service.OnLend): for an hour
// they are taken out of what the machine reports, as they are out of what the command prints.
func (s *Service) Lent(machine string, secrets []mask.Secret) {
	now := s.now()
	s.lentMu.Lock()
	defer s.lentMu.Unlock()
	had := slices.DeleteFunc(s.lent[machine], func(l lentSecret) bool { return now.Sub(l.at) >= lentFor })
	for _, x := range secrets {
		had = append(had, lentSecret{Secret: x, at: now})
	}
	if len(had) > maxLent {
		had = slices.Delete(had, 0, len(had)-maxLent)
	}
	s.lent[machine] = had
}

func (s *Service) masks(machine string) *mask.Masker {
	now := s.now()
	s.lentMu.Lock()
	defer s.lentMu.Unlock()
	had := slices.DeleteFunc(s.lent[machine], func(l lentSecret) bool { return now.Sub(l.at) >= lentFor })
	if len(had) == 0 {
		delete(s.lent, machine)
		return nil
	}
	s.lent[machine] = had
	secrets := make([]mask.Secret, 0, len(had))
	for _, l := range had {
		secrets = append(secrets, l.Secret)
	}
	return mask.New(secrets...)
}

// hostOf is what is known of a machine, which is new when nothing is; nil when there is no room for one more.
// s.mu is held.
func (s *Service) hostOf(name string, now time.Time) *host {
	h := s.st.Hosts[name]
	if h == nil {
		if len(s.st.Hosts) >= maxHosts {
			return nil
		}
		h = &host{First: now}
		s.st.Hosts[name], s.dirty = h, true
	}
	return h
}

// Seen takes that a machine's collector was heard at a time, by anything it sent: the machine's first day,
// in which its listening ports are learnt, begins with the first of it. Receive says so for the events.
func (s *Service) Seen(machine string, at time.Time) {
	if machine == "" {
		return
	}
	s.load()
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.hostOf(machine, at.Round(0)); h != nil && at.After(h.Heard) {
		h.Heard = at.Round(0)
	}
}

// Receive takes the events a machine's collector sent (gateway.Deps.Events), the machine named by its token:
// it cleans and masks them, judges them, keeps as many as the machine's budget allows, and posts the alerts
// that begin or go on. An error means that nothing was kept, and the collector sends them again.
func (s *Service) Receive(machine string, in []targets.Event) error {
	if machine == "" || len(in) == 0 {
		return nil
	}
	s.load()
	now, set := s.now(), s.d.Settings()
	r, o, masks := rulesOf(set), s.originOf(machine, set), s.masks(machine)

	s.posting.Lock()
	defer s.posting.Unlock()
	s.mu.Lock()
	h := s.hostOf(machine, now)
	if h == nil {
		s.mu.Unlock()
		s.d.Log.Warn("security events refused: too many machines send them", "machine", machine)
		return nil
	}
	if now.After(h.Heard) {
		h.Heard = now
	}
	rows := make([]store.SecurityEvent, 0, min(len(in), maxPerCall))
	for i, e := range in {
		c, why := clean(e, now, set.Retention, masks)
		if why != "" {
			s.drop(h, why, now)
			continue
		}
		alert, severity := h.judge(machine, c, now, r, o)
		if i >= maxPerCall || !h.budget.take(alert != "", now) {
			s.drop(h, c.Kind, now)
			continue
		}
		rows = append(rows, rowOf(machine, c, now, alert, severity))
	}
	began := h.began
	if h.changed {
		s.dirty = true
	}
	h.began, h.changed = false, false
	out := s.fires(machine, h, now)
	due := s.dirty && (began || now.Sub(s.saved) >= saveEvery)
	s.mu.Unlock()

	err := s.d.Store.RecordSecurityEvents(rows)
	if err != nil {
		s.d.Log.Error("security events could not be kept", "machine", machine, "events", len(rows), "err", err)
	}
	s.post(out)
	if due {
		s.save()
	}
	return err
}

// drop counts an event of h that is not kept; s.mu is held.
func (s *Service) drop(h *host, why string, now time.Time) {
	if h.Dropped == nil {
		h.Dropped = map[string]*Dropped{}
	}
	d := h.Dropped[why]
	if d == nil {
		d = &Dropped{Since: now}
		h.Dropped[why] = d
	}
	d.Count++
	d.Last = now
	s.dirty = true
	if s.d.Dropped != nil {
		s.d.Dropped(why)
	}
}

// fires are the alerts of a machine that stand, to post; s.mu is held.
func (s *Service) fires(machine string, h *host, now time.Time) []router.Postable {
	var out []router.Postable
	for _, k := range slices.Sorted(maps.Keys(h.Standing)) {
		p := postable(machine, k, h.Standing[k])
		key := machine + "\x00" + k
		was := s.st.Alerts[key]
		if was == nil {
			was = &raised{Starts: now}
			s.st.Alerts[key], s.dirty = was, true
		}
		was.Labels = p.Labels
		p.StartsAt, p.EndsAt, p.Own = was.Starts, now.Add(alertLife), true
		out = append(out, p)
	}
	return out
}

// rowOf is the event as the list keeps it.
func rowOf(machine string, c cleaned, now time.Time, alert, severity string) store.SecurityEvent {
	data, _ := json.Marshal(kept{Received: now.UTC(), Severity: severity, Event: c.Event})
	row := store.SecurityEvent{Time: c.At, Machine: machine, Kind: c.Kind, User: c.User, Alert: alert, Data: string(data)}
	switch c.Kind {
	case targets.EventLogin:
		row.Source = c.Source
		row.Text = strings.Join(fields(c.Result, c.Method, "for", c.User, "from", c.Source, c.Service), " ")
	case targets.EventProcess:
		row.Text = strings.Join(fields(c.Exe, c.Cmdline, c.Comm, c.Parent), " ")
	case targets.EventPort:
		row.User = ""
		row.Text = strings.Join(fields(c.Change, c.Protocol, net.JoinHostPort(c.Address, strconv.Itoa(c.Port)), c.Process), " ")
	case targets.EventFile:
		row.User = c.Owner
		row.Text = strings.Join(fields(c.Change, c.Path), " ")
	}
	return row
}

func fields(of ...string) []string {
	return slices.DeleteFunc(of, func(s string) bool { return s == "" })
}

// kept is what a row keeps beside what is searched: when Beacon received the event, the severity of the
// alert it joined, and the event.
type kept struct {
	Received time.Time     `json:"received"`
	Severity string        `json:"severity,omitempty"`
	Event    targets.Event `json:"event"`
}

// Run ends the alerts whose time is over and says those that stand again, every tick, until ctx ends. The
// leading instance runs it.
func (s *Service) Run(ctx context.Context, tick time.Duration) {
	s.load()
	t := time.NewTicker(tick)
	defer t.Stop()
	defer func() { // whoever leads next, this instance among them, begins with what the database has
		s.save()
		s.mu.Lock()
		s.loaded = false
		s.mu.Unlock()
	}()
	for {
		s.Tick()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick ends the alerts that had no event for their quiet time, that are switched off or whose events are all
// excepted now, posts those ends, and says the alerts that stand again before they would resolve.
func (s *Service) Tick() {
	s.load()
	now, set := s.now(), s.d.Settings()
	r := rulesOf(set)
	s.mu.Lock()
	standing := make([]string, 0, len(s.st.Hosts))
	for name, h := range s.st.Hosts {
		if len(h.Standing) > 0 {
			standing = append(standing, name)
		}
	}
	s.mu.Unlock()
	origins := map[string]origin{}
	for _, name := range standing { // may look names up
		origins[name] = s.originOf(name, set)
	}

	s.posting.Lock()
	defer s.posting.Unlock()
	s.mu.Lock()
	want := map[string]bool{}
	var out []router.Postable
	ended := false
	for name, h := range s.st.Hosts {
		for k, st := range h.Standing {
			alert, _ := keyAlert(k)
			o, known := origins[name]
			over := r.off[alert] || !now.Before(st.Last.Add(st.lingers(alert)))
			if !over && known && alert != AlertFile {
				over = !slices.ContainsFunc(st.Samples, func(x sample) bool { return !excepted(alert, name, x, r, o) })
			}
			if over {
				delete(h.Standing, k)
				s.dirty = true
				continue
			}
			want[name+"\x00"+k] = true
		}
	}
	for key, was := range s.st.Alerts {
		if !want[key] {
			out = append(out, router.Postable{Labels: was.Labels, StartsAt: was.Starts, EndsAt: now, Own: true})
			delete(s.st.Alerts, key)
			s.dirty, ended = true, true
		}
	}
	if ended || now.Sub(s.posted) >= postEvery {
		s.posted = now
		for name, h := range s.st.Hosts {
			out = append(out, s.fires(name, h, now)...)
		}
	}
	if now.Sub(s.swept) >= time.Hour {
		s.swept = now
		s.sweep(now, set.Retention)
	}
	due := s.dirty && (ended || now.Sub(s.saved) >= saveEvery)
	s.mu.Unlock()
	s.post(out)
	if due {
		s.save()
	}
}

// post gives the alerts to the router, as many at once as it takes.
func (s *Service) post(out []router.Postable) {
	if s.d.Post == nil {
		return
	}
	for chunk := range slices.Chunk(out, postAtOnce) {
		if err := s.d.Post("", chunk); err != nil {
			s.d.Log.Error("the alerts of security events could not be posted", "err", err)
		}
	}
}

// sweep forgets the machines that sent nothing for a long time, and the counts of what was left out from
// before what is kept; s.mu is held.
func (s *Service) sweep(now time.Time, keep time.Duration) {
	if keep <= 0 {
		keep = config.DefaultSecurityEventRetention
	}
	for name, h := range s.st.Hosts {
		if len(h.Standing) == 0 && now.Sub(h.Heard) >= forgetHost {
			delete(s.st.Hosts, name)
			s.dirty = true
			continue
		}
		for why, d := range h.Dropped {
			if now.Sub(d.Last) >= keep {
				delete(h.Dropped, why)
				s.dirty = true
			}
		}
	}
}

// End ends the alert with these labels before its time: the bridge has it so when somebody who administers
// says that it is dealt with. The next event of its kind begins a new one. It reports whether there is one.
func (s *Service) End(labels map[string]string) (bool, error) {
	s.load()
	now := s.now()
	s.posting.Lock()
	defer s.posting.Unlock()
	var out []router.Postable
	s.mu.Lock()
	for key, was := range s.st.Alerts {
		if !maps.Equal(was.Labels, labels) {
			continue
		}
		machine, k, _ := strings.Cut(key, "\x00")
		if h := s.st.Hosts[machine]; h != nil {
			delete(h.Standing, k)
		}
		delete(s.st.Alerts, key)
		s.dirty = true
		out = append(out, router.Postable{Labels: was.Labels, StartsAt: was.Starts, EndsAt: now, Own: true})
	}
	s.mu.Unlock()
	if len(out) == 0 {
		return false, nil
	}
	s.save()
	s.post(out)
	return true, nil
}

// load reads the state, once until Run ends: the instance that takes the lead reads what the one before it
// kept.
func (s *Service) load() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded {
		return
	}
	s.loaded = true
	raw, err := s.d.Store.SecurityEventsState()
	if err != nil || len(raw) == 0 {
		if err != nil {
			s.d.Log.Error("what is known of machines' security events could not be read; their alerts begin again", "err", err)
		}
		return
	}
	var st state
	if err := json.Unmarshal(raw, &st); err != nil {
		s.d.Log.Error("what is known of machines' security events could not be read; their alerts begin again", "err", err)
		return
	}
	if st.Hosts == nil {
		st.Hosts = map[string]*host{}
	}
	if st.Alerts == nil {
		st.Alerts = map[string]*raised{}
	}
	for name, h := range st.Hosts {
		if h == nil {
			delete(st.Hosts, name)
		} else if had := s.st.Hosts[name]; had != nil {
			h.budget = had.budget
		}
	}
	s.st, s.dirty, s.saved, s.posted = st, false, s.now(), time.Time{} // and says its alerts at the next tick
}

func (s *Service) save() {
	s.mu.Lock()
	raw, err := json.Marshal(s.st)
	s.dirty, s.saved = false, s.now()
	s.mu.Unlock()
	if err == nil {
		err = s.d.Store.PutSecurityEventsState(raw)
	}
	if err != nil {
		s.d.Log.Warn("what is known of machines' security events could not be stored", "err", err)
	}
}
