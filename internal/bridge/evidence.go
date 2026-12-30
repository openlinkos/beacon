package bridge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vm"
	"github.com/openlinkos/beacon/internal/web/link"
)

// The evidence for an alert group, in one answer for an agent: what the probes see at each location and
// why they fail, the alert groups firing in the same failure domain, the changes that may explain it, and
// what people and agents have done about it. The window runs from a while before the group started (30
// minutes unless asked otherwise) to now, or to 30 minutes after the group resolved. An alert may fire for
// weeks, so being in the window makes nothing a part of it: changesAround and relatedSessionRecords say
// which changes and sessions belong to it. All of a period is in the timeline of a window.

// RangeQuerier is what the evidence needs of VictoriaMetrics besides the card's instant queries;
// *vm.Client has it.
type RangeQuerier interface {
	QueryAt(ctx context.Context, query string, at time.Time) ([]vm.Sample, error)
	QueryRange(ctx context.Context, query string, start, end time.Time, step time.Duration) ([]vm.Series, error)
}

const (
	defaultBefore    = 30 * time.Minute
	maxBefore        = 24 * time.Hour
	maxRelated       = 20
	maxListed        = 50 // changes and sessions
	maxListedBefore  = 20 // of those sessions, the ones on the alert's machines before it started, kept first
	maxShells        = 10 // shell sessions whose commands are read from their transcripts
	maxShellCommands = 20 // commands of each, the last ones
	maxResults       = 100
	maxServices      = 5
	staleAfter       = 3 * time.Minute // a probe silent this long is stale
	evidenceTimeout  = 5 * time.Second

	// changeLag is how long after an alert started a change about something else may still be what caused it:
	// a deployment is told of when it ends, minutes after it began to break things.
	changeLag = 10 * time.Minute
	// actSpan is how far from an acknowledgement or a note the sessions of whoever left it are taken for work
	// on the alert: an acknowledgement says that it begins, a note what it found.
	actSpan = 10 * time.Minute
)

// The phases of an alert group's story that a change, a session or a command falls in: before the group
// started (what may have caused it), while it fired, and after it resolved.
const (
	phaseBefore = "before"
	phaseDuring = "during"
	phaseAfter  = "after"
)

// phase says which phase of g's story t falls in.
func phase(g *store.Group, t time.Time) string {
	switch {
	case t.Before(g.StartsAt):
		return phaseBefore
	case !g.Firing() && !g.ResolvedAt.IsZero() && t.After(g.ResolvedAt):
		return phaseAfter
	}
	return phaseDuring
}

// machineLabels are the labels whose values may name the machine an alert is about.
var machineLabels = []string{"machine", "host", "location", "failure_domain"}

// probeMetrics are read at the end of the window, besides probe_success over it.
const probeMetrics = "probe_failure_info|probe_duration_seconds|probe_http_status_code|beacon_probe_attempts|probe_ssl_earliest_cert_expiry"

const (
	probeObservedAt      = "beacon_probe_observed_at"
	probeObservedSuccess = "beacon_probe_observed_success"
)

// Window is the time an answer covers.
type Window struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// AlertBrief is an alert group as the evidence, the timeline and the hooks show it. Its text is made
// from labels, so it is cleaned.
type AlertBrief struct {
	ID          string            `json:"id"`
	Episode     string            `json:"episode,omitempty"`
	Status      string            `json:"status"`
	Severity    string            `json:"severity"`
	Title       string            `json:"title"`
	Description string            `json:"description,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"` // as GroupView's
	RaisedBy    string            `json:"raised_by,omitempty"`   // as GroupView's
	Service     string            `json:"service,omitempty"`
	Services    []string          `json:"services,omitempty"` // a group of several services
	Labels      map[string]string `json:"labels"`             // the labels its alerts share
	Alerts      int               `json:"alerts"`             // alerts firing
	StartsAt    time.Time         `json:"starts_at"`
	ResolvedAt  *time.Time        `json:"resolved_at,omitempty"`
}

// AlertLinks are where to read more: the REST routes (status:read), the MCP endpoint (get_evidence,
// get_timeline and add_note take the group's id), the runbook, the dashboard, and the alert's page for
// people (Page: a signed link that needs no token, to hand to a person).
type AlertLinks struct {
	Alert     string `json:"alert"`
	Evidence  string `json:"evidence"`
	Timeline  string `json:"timeline"`
	MCP       string `json:"mcp"`
	Runbook   string `json:"runbook,omitempty"`
	Dashboard string `json:"dashboard,omitempty"`
	Page      string `json:"page,omitempty"`
}

// Evidence is what an agent needs to judge an alert group. Heartbeats are there when its labels name a
// heartbeat, as those of a rule of one's own may.
type Evidence struct {
	Alert      AlertBrief      `json:"alert"`
	Window     Window          `json:"window"`
	Untrusted  Untrusted       `json:"untrusted"`
	Probes     ProbeEvidence   `json:"probes"`
	Heartbeats []HeartbeatView `json:"heartbeats,omitempty"`
	// Screenshots are what the probes' browsers saw of the alert's pages within the window: the latest
	// of a failed check and of a passed one at each location, each with where to read its image.
	Screenshots        []ScreenshotView    `json:"screenshots,omitempty"`
	DesignatedMachines []DesignatedMachine `json:"designated_machines,omitempty"`
	Related            []RelatedAlert      `json:"related"`
	Changes            []ChangeView        `json:"changes"` // related ones first, then the newest
	Done               Done                `json:"done"`
	Links              AlertLinks          `json:"links"`
	// LinkedMachines are named by an explicit machine label or a catalogue heartbeat. The console
	// uses these for navigation, independently of the broader correlations in Done.
	LinkedMachines  []string               `json:"-"`
	MonitorMachines []store.MonitorMachine `json:"-"`
}

// DesignatedMachine names an enrolled machine that was designated for the service when the alert
// opened and is within the reader's machine access.
type DesignatedMachine struct {
	Name    string `json:"name"`
	Service string `json:"service"`
}

// ProbeEvidence is what the probes of the group's services saw, one result per location, target and
// module. Queries are the PromQL used, for a closer look through the gateway (metrics:read).
type ProbeEvidence struct {
	Services  []string      `json:"services"`
	Locations int           `json:"locations"` // locations with results
	Failing   []string      `json:"failing"`   // locations failing at the end of the window
	Results   []ProbeResult `json:"results"`   // failing first
	Truncated bool          `json:"truncated,omitempty"`
	Queries   []string      `json:"queries,omitempty"`
	Error     string        `json:"error,omitempty"` // why the probes could not be read, or not all of them
}

// ProbeResult is one probe's state at the end of the window and its story in it. FailingSince is when
// the current failure began (FailingBeforeWindow: before the window); RecoveredAt is when a probe that
// failed in the window came back. Reasons counts the failed checks in the window by reason.
type ProbeResult struct {
	Location            string         `json:"location"`
	Service             string         `json:"service,omitempty"` // when the group has several
	Instance            string         `json:"instance"`
	Module              string         `json:"module,omitempty"`
	OK                  bool           `json:"ok"`
	Stale               bool           `json:"stale,omitempty"` // no confirmed result in the last three minutes
	FailingSince        *time.Time     `json:"failing_since,omitempty"`
	FailingBeforeWindow bool           `json:"failing_before_window,omitempty"`
	RecoveredAt         *time.Time     `json:"recovered_at,omitempty"`
	Reason              string         `json:"reason,omitempty"` // probe_failure_info{reason}, while failing
	Reasons             map[string]int `json:"reasons,omitempty"`
	DurationSeconds     *float64       `json:"duration_seconds,omitempty"`
	HTTPStatus          int            `json:"http_status,omitempty"`
	Attempts            int            `json:"attempts,omitempty"` // beacon_probe_attempts
	CertExpires         *time.Time     `json:"cert_expires,omitempty"`
	LastSeen            time.Time      `json:"last_seen,omitzero"` // the stored sample time, when available
	// UpsideDown says that the monitor it checks is upside down: OK is the check as it was made, and a
	// passing check makes that monitor down, a failing one up.
	UpsideDown bool `json:"upside_down,omitempty"`
}

// RelatedAlert is another firing alert group in the same failure domain, or of the same service.
type RelatedAlert struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Severity string    `json:"severity"`
	RaisedBy string    `json:"raised_by,omitempty"` // as GroupView's
	Service  string    `json:"service,omitempty"`
	StartsAt time.Time `json:"starts_at"`
	Acked    bool      `json:"acknowledged"`
	// AckedBy is who has it, and AckedKind what they are: person, or agent or unattributed, whose
	// acknowledgement leaves people notified (acknowledged is false).
	AckedBy   string `json:"acknowledged_by,omitempty"`
	AckedKind string `json:"acknowledged_kind,omitempty"`
	Why       string `json:"why"` // machine=<name>, failure_domain=<value>, or service
}

// ChangeView is a change event that belongs to the group (changesAround); Related says whether it is about
// the group's service or one of its machines (empty: it is there for its time), Phase whether it came before
// the group started, while it fired or after.
type ChangeView struct {
	store.Change
	Related string `json:"related,omitempty"` // service or machine
	Phase   string `json:"phase"`             // before, during or after
}

// SilenceView is a silence covering the group in the window.
type SilenceView struct {
	ID       string    `json:"id"`
	By       string    `json:"by"`
	Comment  string    `json:"comment,omitempty"`
	StartsAt time.Time `json:"starts_at,omitzero"`
	EndsAt   time.Time `json:"ends_at"`
}

// SessionView is a session on one of the group's machines, or elsewhere in the course of work on the group
// (relatedSessionRecords). Page opens its replay in the console. Phase says whether it began before the
// group started (a possible cause), while it fired or after it resolved. A shell's ShellCommands are the last
// commands run at its prompt, with their exit statuses, from its transcript (Commands counts them all;
// get_session has the rest and their output).
type SessionView struct {
	ID            string         `json:"id"`
	Agent         string         `json:"agent"`
	Via           string         `json:"via"`
	Machine       string         `json:"machine"`
	Kind          string         `json:"kind"`
	Command       string         `json:"command,omitempty"`
	Started       time.Time      `json:"started"`
	Ended         *time.Time     `json:"ended,omitempty"`
	Exit          *int           `json:"exit,omitempty"`
	Commands      int            `json:"commands,omitempty"` // commands run at an interactive shell's prompt
	Related       string         `json:"related"`            // machine, or agent for one on another machine
	Phase         string         `json:"phase"`              // before, during or after
	ShellCommands []ShellCommand `json:"shell_commands,omitempty"`
	Page          string         `json:"page,omitempty"`
}

// ShellCommand is a command run at an interactive shell's prompt, as the session's transcript has it.
type ShellCommand struct {
	Command string    `json:"command"`
	Exit    *int      `json:"exit,omitempty"`
	Started time.Time `json:"started"`
	Offset  float64   `json:"offset,omitempty"` // where it starts in the session's recording, in seconds
}

// Done is what was done about the group. Machines are those its labels name and those the catalogue
// names for its heartbeats, whose sessions in the window (from before the group started) are listed with
// those of the work on it elsewhere (relatedSessionRecords).
type Done struct {
	Ack      *store.Ack        `json:"ack,omitempty"`
	Silences []SilenceView     `json:"silences"`
	Notes    []store.Note      `json:"notes"`
	Agents   []store.AgentCall `json:"agents"`
	Buzzed   *time.Time        `json:"buzzed_at,omitempty"`
	Pushed   *time.Time        `json:"pushover_at,omitempty"`
	Machines []string          `json:"machines"`
	Sessions []SessionView     `json:"sessions"`
}

// parseBefore reads how long before the group's start the window opens.
func parseBefore(s string) (time.Duration, error) {
	if strings.TrimSpace(s) == "" {
		return defaultBefore, nil
	}
	d, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil || d < 0 || d > maxBefore {
		return 0, fmt.Errorf("%w: before is a duration such as 30m or 2h, at most 24h", ErrBadInput)
	}
	return d, nil
}

func (b *Bridge) window(g *store.Group, before time.Duration) Window {
	to := b.now()
	if !g.Firing() && !g.ResolvedAt.IsZero() && g.ResolvedAt.Add(defaultBefore).Before(to) {
		to = g.ResolvedAt.Add(defaultBefore)
	}
	return Window{From: g.StartsAt.Add(-before), To: to}
}

// apiURL is the address of a path of the service, absolute when public_url is set.
func (b *Bridge) apiURL(path string) string {
	return strings.TrimSuffix(b.rt().Config.PublicURL, "/") + path
}

func (b *Bridge) links(g *store.Group) AlertLinks {
	cfg := b.rt().Config
	base := "/api/v1/alerts/" + g.ID
	// Evidence and Timeline name the alert itself, which holds both, for harnesses that still read them.
	return AlertLinks{Alert: b.apiURL(base), Evidence: b.apiURL(base), Timeline: b.apiURL(base),
		MCP: b.apiURL("/mcp"), Runbook: cleanURL(b.link(cfg.Links.Runbook, g)), Dashboard: cleanURL(b.link(cfg.Links.GrafanaService, g)),
		Page: b.incidentPage(g)}
}

// groupServices are the group's service, or the services of its alerts (at most five).
func (b *Bridge) groupServices(g *store.Group) []string {
	if s := b.service(g); s != "" {
		return []string{s}
	}
	var out []string
	for _, a := range g.Alerts {
		if s := a.Labels["service"]; s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out[:min(len(out), maxServices)]
}

// labelValues are the values of a label on the group and its alerts.
func labelValues(g *store.Group, name string) []string {
	var out []string
	add := func(v string) {
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	add(g.Labels[name])
	add(g.Common[name])
	for _, a := range g.Alerts {
		add(a.Labels[name])
	}
	return out
}

func (b *Bridge) brief(l i18n.Lang, g *store.Group) AlertBrief {
	v := b.view(l, g)
	labels := maps.Clone(g.Common)
	if labels == nil {
		labels = map[string]string{}
	}
	maps.Copy(labels, g.Labels)
	a := AlertBrief{ID: g.ID, Episode: g.Episode, Status: g.Status, Severity: g.Severity, Title: cleanLine(v.Title), Description: clean(v.Description, maxLong, true),
		RaisedBy: v.RaisedBy, Service: cleanLine(v.Service), Labels: cleanLabels(labels), Alerts: v.Alerts, StartsAt: g.StartsAt, ResolvedAt: v.ResolvedAt}
	for name, text := range v.Annotations {
		v.Annotations[name] = clean(text, maxLong, true)
	}
	a.Annotations = v.Annotations
	if a.Service == "" {
		for _, s := range b.groupServices(g) {
			a.Services = append(a.Services, cleanLine(s))
		}
	}
	return a
}

// Evidence gathers what an agent needs to judge the alert group id, over a window that opens before
// (30m by default, at most 24h) ahead of the group's start.
func (b *Bridge) Evidence(ctx context.Context, id, before string) (Evidence, error) {
	return b.readEvidence(ctx, "", id, before, nil, func(string) bool { return true })
}

// EvidenceFor applies the authenticated principal's machine and session scopes to the evidence.
func (b *Bridge) EvidenceFor(ctx context.Context, p store.Principal, id, before string) (Evidence, error) {
	access := b.d.Store.SessionAccess(p)
	ev, err := b.readEvidence(ctx, p.Lang, id, before, &access, func(m string) bool { return !p.NoMachines() && p.Reaches(m) })
	if err != nil || p.NoMachines() {
		return ev, err
	}
	for _, binding := range ev.MonitorMachines {
		if !p.Reaches(binding.Name) {
			continue
		}
		if m, ok := b.d.Store.Machine(binding.Name); ok && m.Registration() == binding.Registration {
			ev.DesignatedMachines = append(ev.DesignatedMachines, DesignatedMachine{Name: m.Name, Service: cleanLine(binding.Service)})
		}
	}
	return ev, nil
}

func (b *Bridge) readEvidence(ctx context.Context, l i18n.Lang, id, before string, access *store.SessionAccess, reaches func(machine string) bool) (Evidence, error) {
	d, err := parseBefore(before)
	if err != nil {
		return Evidence{}, err
	}
	g, ok := b.d.Store.Group(id)
	if !ok {
		return Evidence{}, ErrNotFound
	}
	return b.evidence(ctx, l, &g, b.window(&g, d), access, reaches), nil
}

// evidence reads the group's evidence. reaches are the machines whose alerts the reader may know to be related.
func (b *Bridge) evidence(ctx context.Context, l i18n.Lang, g *store.Group, w Window, access *store.SessionAccess, reaches func(machine string) bool) Evidence {
	machines := b.machines(g)
	done := b.done(g, w, machines, access)
	named := b.namedMachines(g)
	done.Machines = slices.DeleteFunc(slices.Clone(machines), func(m string) bool { // a monitor's machine is told to whoever reaches it
		return !slices.Contains(named, m) && (reaches == nil || !reaches(m))
	})
	if access == nil || access.Details() {
		b.withCommands(done.Sessions)
	}
	explicit := b.linkedMachines(g)
	designated := g.MonitorMachines
	if len(explicit) > 0 || len(labelValues(g, "machine")) > 0 {
		designated = nil
	}
	return Evidence{
		Alert: b.brief(l, g), Window: w,
		Untrusted: untrusted("alert.title", "alert.description", "alert.annotations", "alert.service", "alert.services", "alert.labels",
			"probes.services", "probes.failing", "probes.results[].location", "probes.results[].service", "probes.results[].instance",
			"probes.results[].module", "probes.results[].reason", "probes.results[].reasons", "probes.error",
			"heartbeats[].description", "heartbeats[].error",
			"designated_machines[].service",
			"related[].title", "related[].service", "related[].why", "related[].acknowledged_by", "changes[].source", "changes[].kind", "changes[].summary", "changes[].service", "changes[].object", "changes[].url",
			"changes[].revision", "changes[].severity", "changes[].machine", "done.ack.note", "done.silences[].comment", "done.notes[].text",
			"done.agents[].error", "done.sessions[].command", "done.sessions[].shell_commands[].command", "screenshots[].reason",
			"links.runbook", "links.dashboard"),
		Probes: b.probeEvidence(ctx, g, w), Heartbeats: b.heartbeats(ctx, g, w), Related: b.related(l, g, reaches),
		Screenshots: b.screenshotsIn(b.groupServices(g), w),
		Changes:     b.changesAround(g, w, machines), Done: done, Links: b.links(g),
		LinkedMachines: explicit, MonitorMachines: designated,
	}
}

// ---- probes

// serviceSelector matches the services' series, or reports that a service cannot be queried safely.
func serviceSelector(svcs []string) (string, bool) { return labelSelector("service", svcs) }

// labelSelector matches the series whose label name has one of values, or reports that a value cannot
// be queried safely.
func labelSelector(name string, values []string) (string, bool) {
	for _, s := range values {
		if !catalog.LabelValueOK(s) {
			return "", false
		}
	}
	if len(values) == 1 {
		return name + `="` + values[0] + `"`, true
	}
	quoted := make([]string, len(values))
	for i, s := range values {
		quoted[i] = strings.ReplaceAll(regexp.QuoteMeta(s), `\`, `\\`)
	}
	return name + `=~"` + strings.Join(quoted, "|") + `"`, true
}

// vmError is a query's error without the server's address, which is the deployment's business.
func vmError(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return cleanLine(err.Error())
}

type probeKey struct{ service, location, instance, module string }

func keyOf(l map[string]string) probeKey {
	return probeKey{l["service"], l["location"], l["instance"], l["module"]}
}

func (b *Bridge) probeEvidence(ctx context.Context, g *store.Group, w Window) ProbeEvidence {
	svcs := b.groupServices(g)
	if len(svcs) == 0 {
		return ProbeEvidence{Services: []string{}, Failing: []string{}, Results: []ProbeResult{},
			Error: "the alert has no service label, so no probes belong to it"}
	}
	return b.Probes(ctx, svcs, w, maxResults)
}

// Probes is what the probes of the services svcs saw over w, as the evidence has it: one result per
// location, target and module (naming the service when there are several), failing first, at most
// limit of them (Truncated says when there were more).
func (b *Bridge) Probes(ctx context.Context, svcs []string, w Window, limit int) ProbeEvidence {
	pe := ProbeEvidence{Services: []string{}, Failing: []string{}, Results: []ProbeResult{}}
	for _, s := range svcs {
		pe.Services = append(pe.Services, cleanLine(s))
	}
	vmClient := b.rt().VM
	rq, ok := vmClient.(RangeQuerier)
	sel, safe := serviceSelector(svcs)
	switch {
	case len(svcs) == 0:
		pe.Error = "no service was asked for"
		return pe
	case !safe:
		pe.Error = "the service name cannot be put into a query safely"
		return pe
	case vmClient == nil:
		pe.Error = "VictoriaMetrics is not configured"
		return pe
	case !ok:
		pe.Error = "the metrics backend answers no range queries"
		return pe
	}
	ctx, cancel := context.WithTimeout(ctx, evidenceTimeout)
	defer cancel()
	sel = `job="probe",` + sel // what probe locations wrote, as the gateway labels it, and nothing else
	span := w.To.Sub(w.From)
	step := max(30*time.Second, (span / 240).Round(time.Second))
	qSuccess := "probe_success{" + sel + "}"
	// The range query returns evaluation times, which can repeat a silent probe's old sample.
	// Get the stored observation and its time together with the instant detail metrics. The
	// rollup's lower bound is exclusive, so include the query window's first millisecond.
	window := fmt.Sprintf("%s[%dms]", qSuccess, max(int64(1), w.To.UnixMilli()-w.From.UnixMilli()+1))
	qNow := fmt.Sprintf(`union({__name__=~"%s",%s},label_set(last_over_time(%s),"__name__","%s"),label_set(tlast_over_time(%s),"__name__","%s"))`,
		probeMetrics, sel, window, probeObservedSuccess, window, probeObservedAt)
	qReasons := fmt.Sprintf("count_over_time(probe_failure_info{%s}[%ds])", sel, max(1, int(span.Seconds())))
	pe.Queries = []string{qSuccess, qNow, qReasons}
	series, err := rq.QueryRange(ctx, qSuccess, w.From, w.To, step)
	if err != nil {
		pe.Error = "VictoriaMetrics: " + vmError(err)
		return pe
	}
	results := map[probeKey]*ProbeResult{}
	for _, s := range series {
		if len(s.Points) == 0 {
			continue
		}
		r := newProbeResult(s.Labels, len(svcs) > 1)
		story(r, s.Points)
		results[keyOf(s.Labels)] = r
	}
	var errs []string
	now, err := rq.QueryAt(ctx, qNow, w.To)
	if err != nil {
		errs = append(errs, vmError(err))
	}
	for key, observation := range probeObservationsAt(now, w) {
		r := results[key]
		if r == nil {
			r = newProbeResult(observation.labels, len(svcs) > 1)
			results[key] = r
		} else if r.OK != observation.ok {
			// The latest sample may be newer than the last range evaluation.
			r.FailingSince, r.RecoveredAt, r.FailingBeforeWindow = nil, nil, false
			if observation.ok {
				r.RecoveredAt = &observation.at
			} else {
				r.FailingSince = &observation.at
			}
		}
		r.OK, r.LastSeen = observation.ok, observation.at
		r.Stale = w.To.Sub(observation.at) > staleAfter
	}
	for _, s := range now {
		r := results[keyOf(s.Labels)]
		if r == nil || r.LastSeen.IsZero() || math.IsNaN(s.Value) {
			continue
		}
		switch s.Labels["__name__"] {
		case "probe_failure_info":
			if !r.OK && s.Value > 0 {
				r.Reason = clean(s.Labels["reason"], maxShort, false)
			}
		case "probe_duration_seconds":
			d := math.Round(s.Value*1000) / 1000
			r.DurationSeconds = &d
		case "probe_http_status_code":
			if s.Value > 0 {
				r.HTTPStatus = int(s.Value)
			}
		case "beacon_probe_attempts":
			r.Attempts = int(s.Value)
		case "probe_ssl_earliest_cert_expiry":
			if s.Value > 0 {
				t := time.Unix(int64(s.Value), 0).UTC()
				r.CertExpires = &t
			}
		}
	}
	counts, err := rq.QueryAt(ctx, qReasons, w.To)
	if err != nil {
		errs = append(errs, vmError(err))
	}
	for _, s := range counts {
		r := results[keyOf(s.Labels)]
		if r == nil || s.Value < 1 {
			continue
		}
		if r.Reasons == nil {
			r.Reasons = map[string]int{}
		}
		r.Reasons[clean(s.Labels["reason"], maxShort, false)] += int(s.Value)
	}
	if len(errs) > 0 {
		pe.Error = "VictoriaMetrics: " + strings.Join(errs, "; ")
	}

	locations, failing := map[string]bool{}, map[string]bool{}
	for key, r := range results {
		r.UpsideDown = b.MonitorUpsideDown(key.service) // a monitor's results carry its id as their service
		pe.Results = append(pe.Results, *r)
		locations[r.Location] = true
		if !r.OK && !r.LastSeen.IsZero() {
			failing[r.Location] = true
		}
	}
	sort.Slice(pe.Results, func(i, j int) bool {
		a, c := pe.Results[i], pe.Results[j]
		if a.OK != c.OK {
			return !a.OK
		}
		return a.Service+"\x00"+a.Location+"\x00"+a.Instance+"\x00"+a.Module < c.Service+"\x00"+c.Location+"\x00"+c.Instance+"\x00"+c.Module
	})
	if len(pe.Results) > limit {
		pe.Results, pe.Truncated = pe.Results[:limit], true
	}
	pe.Locations = len(locations)
	pe.Failing = slices.Sorted(maps.Keys(failing))
	return pe
}

// MonitorUpsideDown reports whether the monitor of this id is upside down: a passing check makes it
// down, a failing one up. False for anything that is not a monitor.
func (b *Bridge) MonitorUpsideDown(id string) bool {
	return id != "" && b.d.UpsideDown != nil && b.d.UpsideDown(id)
}

func newProbeResult(labels map[string]string, multipleServices bool) *ProbeResult {
	r := &ProbeResult{Location: cleanLine(labels["location"]), Instance: cleanLine(labels["instance"]), Module: cleanLine(labels["module"]), Stale: true}
	if multipleServices {
		r.Service = cleanLine(labels["service"])
	}
	return r
}

type probeObservation struct {
	labels                  map[string]string
	at                      time.Time
	ok, hasValue, ambiguous bool
}

// probeObservationsAt pairs value and timestamp from the same stored series. Different series can
// share the short probe key used in the UI. Leave those keys unconfirmed instead of mixing samples.
func probeObservationsAt(samples []vm.Sample, w Window) map[probeKey]probeObservation {
	observations := make(map[probeKey]probeObservation)
	from, to := float64(w.From.UnixMilli())/1000, float64(w.To.UnixMilli())/1000
	for _, s := range samples {
		name := s.Labels["__name__"]
		if (name != probeObservedAt && name != probeObservedSuccess) || math.IsNaN(s.Value) || math.IsInf(s.Value, 0) {
			continue
		}
		key := keyOf(s.Labels)
		o := observations[key]
		if o.labels == nil {
			o.labels = maps.Clone(s.Labels)
			delete(o.labels, "__name__")
		}
		if len(s.Labels) != len(o.labels)+1 {
			o.ambiguous = true
		}
		for k, v := range o.labels {
			if value, ok := s.Labels[k]; !ok || value != v {
				o.ambiguous = true
			}
		}
		if name == probeObservedSuccess {
			o.ok, o.hasValue = s.Value >= 1, true
		} else if s.Value >= from && s.Value <= to {
			o.at = time.UnixMilli(int64(math.Round(s.Value * 1000))).UTC()
		}
		observations[key] = o
	}
	maps.DeleteFunc(observations, func(_ probeKey, o probeObservation) bool {
		return o.ambiguous || !o.hasValue || o.at.IsZero()
	})
	return observations
}

// story estimates when a probe failed or recovered using evaluations of the historical range.
// Its timestamps never determine the freshness of the latest stored observation.
func story(r *ProbeResult, pts []vm.Point) {
	r.OK = pts[len(pts)-1].V >= 1
	if !r.OK {
		i := len(pts) - 1
		for i > 0 && pts[i-1].V < 1 {
			i--
		}
		t := pts[i].T
		r.FailingSince, r.FailingBeforeWindow = &t, i == 0
		return
	}
	for j := len(pts) - 2; j >= 0; j-- {
		if pts[j].V < 1 {
			t := pts[j+1].T
			r.RecoveredAt = &t
			return
		}
	}
}

// ---- related alerts, changes and what was done

// related lists the other firing groups that share a failure domain or a service with g.
func (b *Bridge) related(l i18n.Lang, g *store.Group, reaches func(machine string) bool) []RelatedAlert {
	out := []RelatedAlert{}
	domains, svcs := labelValues(g, "failure_domain"), b.groupServices(g)
	machines := slices.DeleteFunc(b.alertMachines(g), func(m string) bool { return !reaches(m) })
	for _, o := range b.d.Store.Groups() {
		if o.ID == g.ID || !o.Firing() {
			continue
		}
		why := ""
		for _, m := range b.alertMachines(&o) {
			if slices.Contains(machines, m) {
				why = "machine=" + m
				break
			}
		}
		for _, d := range labelValues(&o, "failure_domain") {
			if why == "" && slices.Contains(domains, d) {
				why = "failure_domain=" + cleanLine(d)
				break
			}
		}
		if why == "" && slices.ContainsFunc(b.groupServices(&o), func(s string) bool { return slices.Contains(svcs, s) }) {
			why = "service"
		}
		if why == "" {
			continue
		}
		r := RelatedAlert{ID: o.ID, Title: cleanLine(b.titleIn(l, &o)), Severity: o.Severity, RaisedBy: raisedBy(&o), Service: cleanLine(b.service(&o)),
			StartsAt: o.StartsAt, Acked: o.Ack.StopsEscalation(), Why: why}
		if o.Ack != nil {
			r.AckedBy, r.AckedKind = cleanLine(o.Ack.By), cmp.Or(o.Ack.Kind, "person") // older ones name no kind
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.HasPrefix(out[i].Why, "machine=") && !strings.HasPrefix(out[j].Why, "machine=")
	})
	return out[:min(len(out), maxRelated)]
}

// machines are where the work on g was done: the machines its alerts name, and those its monitors are on.
func (b *Bridge) machines(g *store.Group) []string {
	out := b.namedMachines(g)
	for _, a := range g.Alerts { // those that ended too: what was done about them stays theirs
		if m := b.machineOf(g, a); m.reason == "" {
			out = append(out, m.name)
		}
	}
	for _, l := range g.MonitorMachines { // where its monitor was when it opened, wherever the monitor is now
		if m, ok := b.d.Store.Machine(l.Name); ok && m.Registration() == l.Registration {
			out = append(out, l.Name)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// namedMachines are the machines g's labels name, and those the catalogue names for its heartbeats.
func (b *Bridge) namedMachines(g *store.Group) []string {
	out := []string{}
	for _, l := range machineLabels {
		for _, v := range labelValues(g, l) {
			if store.MachineName.MatchString(v) && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	for _, m := range b.heartbeatMachines(g) {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	slices.Sort(out)
	return out
}

// linkedMachines excludes probe hosts, locations, failure domains and session correlations. None
// of those on its own identifies where the affected service or job runs.
func (b *Bridge) linkedMachines(g *store.Group) []string {
	names := append(labelValues(g, "machine"), b.heartbeatMachines(g)...)
	names = slices.DeleteFunc(names, func(name string) bool { return !store.MachineName.MatchString(name) })
	slices.Sort(names)
	return slices.Compact(names)
}

// changesAround lists the change events that concern g or may explain it, those about its services or machines
// first, then the newest. One about its services or machines belongs to it whenever it was made in the window;
// any other only from before g started, which is what the window opens early for, until changeLag after.
func (b *Bridge) changesAround(g *store.Group, w Window, machines []string) []ChangeView {
	svcs, until := b.groupServices(g), g.StartsAt.Add(changeLag)
	related := func(c store.Change) string {
		switch {
		case c.Service != "" && slices.Contains(svcs, c.Service):
			return "service"
		case c.Machine != "" && slices.Contains(machines, c.Machine):
			return "machine"
		}
		return ""
	}
	out := []ChangeView{}
	for _, c := range b.d.Store.Changes(store.ChangeFilter{From: w.From, To: w.To, Limit: 500, Keep: func(c store.Change) bool {
		return !c.Time.After(until) || related(c) != ""
	}}) {
		out = append(out, ChangeView{Change: c, Related: related(c), Phase: phase(g, c.Time)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Related != "" && out[j].Related == "" })
	return out[:min(len(out), maxListed)]
}

// act is an acknowledgement of an alert group or a note on it: who left it, and when.
type act struct {
	by string
	at time.Time
}

// acts are the acknowledgement of g with a token, and the notes on it.
func acts(g *store.Group) []act {
	var out []act
	if g.Ack != nil && (g.Ack.Via == "api" || g.Ack.Via == "mcp") {
		out = append(out, act{g.Ack.By, g.Ack.At})
	}
	for _, n := range g.Notes {
		out = append(out, act{n.By, n.At})
	}
	return out
}

// sessions lists the latest sessions that belong to g in the window, which opens before g started: those on
// its machines, and those of the work on it elsewhere (relatedSessionRecords); the oldest first.
func (b *Bridge) sessions(g *store.Group, w Window, machines []string, access *store.SessionAccess) []SessionView {
	rs := b.relatedSessionRecords(g, w, machines, access)
	out := make([]SessionView, 0, len(rs))
	for _, r := range rs {
		v := SessionView{ID: r.ID, Agent: r.Agent, Via: r.Via, Machine: r.Machine, Kind: r.Kind,
			Started: r.Started, Ended: tp(r.Ended), Exit: r.Exit, Commands: r.Commands, Related: "agent", Phase: phase(g, r.Started)}
		switch {
		case access == nil:
			v.Command, v.Page = cleanLine(r.Command), b.SessionPage(r.ID)
		case access.Details():
			v.Command, v.Page = cleanLine(r.Command), b.apiURL(link.SignInPath(link.SessionPath(r.ID)))
		}
		if slices.Contains(machines, r.Machine) {
			v.Related = "machine"
		}
		out = append(out, v)
	}
	return out
}

// relatedSessionRecords are the sessions in the window that belong to g, as access lets its reader see them:
// those on g's machines, whoever opened them; those of an agent run that g started (ALERT/DELIVERY), wherever
// they went; and those opened within actSpan of an acknowledgement or a note by whoever left it. The last are
// for an agent that acknowledges over the API and then works over plain SSH, which names no run. What the same
// agent does hours later, or in a run that another alert started, is other work.
func (b *Bridge) relatedSessionRecords(g *store.Group, w Window, machines []string, access *store.SessionAccess) []store.SessionRecord {
	by := acts(g)
	if len(machines) == 0 && len(by) == 0 && len(g.Agents) == 0 { // no agent was called, so no run is g's
		return nil
	}
	belongs := func(r store.SessionRecord) bool {
		if slices.Contains(machines, r.Machine) {
			return true
		}
		if alert, _, ok := strings.Cut(r.Run, "/"); ok {
			return alert == g.ID
		}
		return slices.ContainsFunc(by, func(a act) bool { return a.by == r.Agent && r.Started.Sub(a.at).Abs() <= actSpan })
	}
	rs := b.d.Store.SessionsBetween(w.From, w.To, 1000, func(r store.SessionRecord) bool {
		return belongs(r) && (access == nil || access.Visible(r))
	})
	return keepSessions(rs, g.StartsAt, machines)
}

// keepSessions keeps at most maxListed of rs (the oldest first), the latest ones; but the sessions on the
// alert's machines that began before it started, which may be what caused it, are kept first, up to
// maxListedBefore of them, so that the work done during the alert does not push them out.
func keepSessions(rs []store.SessionRecord, start time.Time, machines []string) []store.SessionRecord {
	if len(rs) <= maxListed {
		return rs
	}
	var before, rest []store.SessionRecord
	for _, r := range rs {
		if r.Started.Before(start) && slices.Contains(machines, r.Machine) {
			before = append(before, r)
		} else {
			rest = append(rest, r)
		}
	}
	before = before[max(0, len(before)-maxListedBefore):]
	rest = rest[max(0, len(rest)-(maxListed-len(before))):]
	out := slices.Concat(before, rest)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Started.Before(out[j].Started) })
	return out
}

// withCommands adds to the shell sessions listed the commands run at the prompt, with their exit statuses,
// from their transcripts, or as recorded so far in one still open: the last maxShellCommands of each, for
// at most maxShells sessions, those before the alert first, then the latest.
func (b *Bridge) withCommands(ss []SessionView) {
	if b.d.ShellCommands == nil {
		return
	}
	order := make([]int, 0, len(ss))
	for i := range ss {
		if ss[i].Phase == phaseBefore {
			order = append(order, i)
		}
	}
	for i := len(ss) - 1; i >= 0; i-- {
		if ss[i].Phase != phaseBefore {
			order = append(order, i)
		}
	}
	n := 0
	for _, i := range order {
		s := &ss[i]
		if s.Kind != "shell" || s.Commands == 0 && s.Ended != nil {
			continue
		}
		if n++; n > maxShells {
			return
		}
		var cs []ShellCommand
		if s.Ended == nil {
			cs = b.commandsSoFar(s.ID)
		} else {
			cs = b.d.ShellCommands(s.ID)
		}
		for _, c := range cs[max(0, len(cs)-maxShellCommands):] {
			s.ShellCommands = append(s.ShellCommands, ShellCommand{Command: cleanLine(c.Command), Exit: c.Exit, Started: c.Started, Offset: c.Offset})
		}
	}
}

// commandsSoFar are the last commands recorded of a shell still open, whose transcript is not written yet.
func (b *Bridge) commandsSoFar(session string) []ShellCommand {
	recs, _, err := b.d.Store.CommandRecordsOn(store.RecordFilter{Session: session, Limit: maxShellCommands}, nil)
	if err != nil {
		b.d.Log.Warn("an open session's commands were not read", "session", session, "err", err)
	}
	out := make([]ShellCommand, 0, len(recs))
	for _, r := range slices.Backward(recs) { // the newest first
		if r.Kind == "shell" {
			out = append(out, ShellCommand{Command: r.Command, Exit: r.Exit, Started: r.Time, Offset: r.Offset})
		}
	}
	return out
}

// silences lists the silences that covered g in the window, the oldest first.
func (b *Bridge) silences(g *store.Group, w Window) []SilenceView {
	labels := maps.Clone(g.Common)
	if labels == nil {
		labels = map[string]string{}
	}
	maps.Copy(labels, g.Labels)
	out := []SilenceView{}
	for _, s := range b.d.Store.SilenceRecords() {
		if s.StartsAt.After(w.To) || s.EndsAt.Before(w.From) || !s.Covers(labels) {
			continue
		}
		out = append(out, SilenceView{ID: s.ID, By: s.CreatedBy, Comment: clean(s.Comment, maxLong, true), StartsAt: s.StartsAt, EndsAt: s.EndsAt})
	}
	if g.Silence != nil && !slices.ContainsFunc(out, func(v SilenceView) bool { return v.ID == g.Silence.ID }) {
		out = append(out, SilenceView{ID: g.Silence.ID, By: g.Silence.By, EndsAt: g.Silence.Until})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartsAt.Before(out[j].StartsAt) })
	return out
}

func (b *Bridge) done(g *store.Group, w Window, machines []string, access *store.SessionAccess) Done {
	d := Done{Silences: b.silences(g, w), Notes: []store.Note{}, Agents: []store.AgentCall{}, Buzzed: tp(g.Buzzed), Pushed: acceptedPushoverAt(g),
		Machines: machines, Sessions: b.sessions(g, w, machines, access)}
	if g.Ack != nil {
		a := *g.Ack
		a.Note = clean(a.Note, maxLong, true)
		d.Ack = &a
	}
	for _, n := range g.Notes {
		n.Text = clean(n.Text, maxLong, true)
		d.Notes = append(d.Notes, n)
	}
	for _, c := range g.Agents {
		c.Error = cleanLine(c.Error)
		d.Agents = append(d.Agents, c)
	}
	return d
}
