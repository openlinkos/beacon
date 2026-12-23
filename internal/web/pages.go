package web

import (
	"cmp"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

// What the templates render. Every text people read is made here and in the console's files, through
// t, so that the catalogue test sees it; the templates hold no words of their own besides the Beacon
// name.

// labels are the texts of the alert's and the session's pages that take no arguments.
type labels struct {
	Service, Labels, Probes, Related, Changes, Agents, Notes, Sessions, Commands, Output, Timeline         string
	Recording, Replay, Download, Machine, Via, Started, Duration, Exit, Location, Instance, Result, Reason string
	OK, Failing, Stale, Open, None, Runbook, Dashboard, NoProbes, RecordingError                           string
	Details, Kind, Ended, ID, Time, What                                                                   string
	ProbeResults                                                                                           string
	Response, NoResult, SignIn                                                                             string
	AcknowledgementNote, FullAcknowledgementNote, LatestNote, AllNotes                                     string
	Transcript, NoEnd                                                                                      string
}

func (s *Server) labels() labels {
	return labels{
		Service: s.t("Service"), Labels: s.t("Labels"),
		Probes: s.t("Probes"), Related: s.t("Related alerts"), Changes: s.t("Changes"), Agents: s.t("Agents"), Notes: s.t("Notes"), Timeline: s.t("Timeline"),
		Sessions: s.t("Sessions"), Commands: s.t("Commands"), Output: s.t("Output"), Recording: s.t("Recording"), Replay: s.t("Replay"),
		Download: s.t("Download the recording"), Machine: s.t("Machine"), Via: s.t("Via"), Started: s.t("Started"),
		Duration: s.t("Duration"), Exit: s.t("Exit status"), Location: s.t("Location"), Instance: s.t("Target"), Result: s.t("Result"), Reason: s.t("Reason"), OK: s.t("OK"), Failing: s.t("Failing"), Stale: s.t("Stale"), Open: s.t("Still open"),
		None: s.t("None"), Runbook: s.t("Runbook"), Dashboard: s.t("Dashboard"), NoProbes: s.t("No probe results in the window"),
		RecordingError: s.t("The recording could not be loaded"),
		Details:        s.t("Details"), Kind: s.t("Kind"), Ended: s.t("Ended"),
		ID: s.t("Id"), Time: s.t("Time"), What: s.t("What happened"), Response: s.t("Alert response"), NoResult: s.t("No result"),
		ProbeResults: s.t("On-demand check results"),
		SignIn:       s.t("Sign in"), AcknowledgementNote: s.t("Acknowledgement note"), FullAcknowledgementNote: s.t("Show full note"),
		LatestNote: s.t("Latest note"), AllNotes: s.t("All notes"),
		Transcript: s.t("Command transcript"), NoEnd: s.t("No end recorded"),
	}
}

// ---- helpers

func (s *Server) loc() *time.Location {
	if s.Location != nil {
		return s.Location
	}
	return time.UTC
}

func (s *Server) clock(t time.Time) string { return t.In(s.loc()).Format("2006-01-02 15:04:05") }

func (s *Server) short(t time.Time) string { return t.In(s.loc()).Format("01-02 15:04:05") }

func iso(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// dur renders a duration roughly, the way people say it.
func (s *Server) dur(d time.Duration) string { return bridge.Roughly(s.Lang, d) }

// took renders a command's duration, in milliseconds.
func (s *Server) took(ms int64) string {
	switch {
	case ms < 1000:
		return s.t("%d ms", ms)
	case ms < 60000:
		return s.t("%.1f s", float64(ms)/1000)
	}
	return s.dur(time.Duration(ms) * time.Millisecond)
}

func (s *Server) severity(sev string) string {
	switch sev {
	case "critical":
		return s.t("Critical")
	case "info":
		return s.t("Info")
	}
	return s.t("Warning")
}

// tone is the design system's tone for a severity or a state.
func tone(v string) string {
	switch v {
	case "critical", "firing", "failed", "paused":
		return "danger"
	case "warning", "pending":
		return "warning"
	case "info":
		return "info"
	case "resolved", "ok", "running":
		return "success"
	}
	return ""
}

func (s *Server) via(via string) string {
	switch via {
	case "feishu":
		return s.t("Feishu")
	case "telegram":
		return "Telegram"
	case "slack":
		return "Slack"
	case "pushover":
		return "Pushover"
	case "mcp":
		return "MCP"
	case "ssh":
		return "SSH"
	case "api":
		return "API"
	case "oauth":
		return "OAuth"
	case "cli":
		return s.t("the command line")
	case "console":
		return s.t("the console")
	case "start":
		return s.t("Startup")
	case "system":
		return s.t("Internal system")
	case "hook", bridge.ViaHealing:
		return s.t("Healing rule")
	case "signal":
		return s.t("Process signal")
	case "migration":
		return s.t("Migration")
	}
	if tok, ok := strings.CutPrefix(via, "token:"); ok {
		return s.t("Token %s", tok)
	}
	if gr, ok := strings.CutPrefix(via, "grant:"); ok {
		return s.t("OAuth grant %s", gr)
	}
	return via
}

// channel names how people were told.
func (s *Server) channel(ch string) string {
	switch ch {
	case "app":
		return s.t("the Feishu app")
	case "webhook":
		return s.t("the group bot")
	case config.NotificationWebhookChannel:
		return s.t("Notification webhook")
	case config.SlackChannel:
		return "Slack"
	case "pushover":
		return "Pushover"
	case "bark":
		return "Bark"
	case "feishu-buzz":
		return s.t("Feishu urgent alerts")
	}
	return s.t("no channel")
}

func (s *Server) kind(kind string) string {
	switch kind {
	case "exec":
		return s.t("command")
	case "shell":
		return s.t("interactive shell")
	case "sftp":
		return s.t("file transfer")
	case "subsystem":
		return s.t("SSH subsystem")
	case "forward":
		return s.t("forwarded port")
	case "file":
		return s.t("file tool")
	}
	return kind
}

func (s *Server) exit(code *int) string {
	if code == nil {
		return ""
	}
	return s.t("exit %d", *code)
}

// external keeps only absolute http(s) URLs, for links that leave Beacon.
func external(u string) string {
	p, err := url.Parse(u)
	if err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Host == "" {
		return ""
	}
	return p.String()
}

// ---- the alert page

type kv struct{ K, V string }

// probeRow is a location's check. Of an upside-down monitor, State says what the check found (Reachable
// or Unreachable), in the tone of what that makes of the monitor, and Note says so.
type probeRow struct {
	Location, Service, Instance, Module      string
	OK                                       bool
	State, Since, Reason, Detail, Tone, Note string
	Checked, CheckedISO                      string
}

// upsideDown says a check of an upside-down monitor in words, as the console does: what it found
// (reached: the check passed) and what that makes of the monitor, in the tone of that.
func (s *Server) upsideDown(r *probeRow, reached bool) {
	if reached {
		r.State, r.Tone, r.Note = s.t("Reachable"), "danger", s.t("Upside down: down when it is reachable")
	} else {
		r.State, r.Tone, r.Note = s.t("Unreachable"), "success", s.t("Upside down: up when it is unreachable")
	}
}

type relatedRow struct {
	Title, Severity, SeverityClass, Why, Href string
	Acked                                     bool
}

type eventRow struct {
	At, ISO, Kind, Text, Detail, Href, HrefText string
	Anchor                                      string
	External                                    bool
	Probe                                       *probeEvent
}
type probeEvent struct {
	ID, Summary, RecoveryHint, Requested, Completed, ISO string
	Open                                                 bool
	Rows                                                 []probeRow
}

type noteRow struct{ By, Via, At, ISO, Text string }

type commandRow struct {
	Command, Exit, Took string
	Failed              bool
}

type sessionRow struct {
	ID, Agent, Via, Machine, Kind, Command, Started, Duration, Exit, Href string
	Failed, Open                                                          bool
	Commands                                                              []commandRow
}

type changeRow struct {
	At, Source, Kind, Summary, About, Href string
}

// alertActions are the forms the alert's page offers someone signed in with alerts:write.
type handoverNote struct{ Preview, Full string }

type alertAgentRun struct {
	Title, Status, Tone, Exit, Anchor string
}

type alertPage struct {
	shell                                                                        `json:"-"`
	L                                                                            labels
	ID, Heading, Status, StatusClass, Severity, SeverityClass, When, Description string
	Service                                                                      string
	Ownership, Escalation                                                        string
	HookState, PeopleDelivery                                                    string
	HookFailed, PeopleDeliveryFailed                                             bool
	PhoneCancellation, PhoneAcknowledgement                                      string
	PhoneCancellationPending                                                     bool
	AgentRun                                                                     *alertAgentRun
	Handover                                                                     handoverNote
	LatestNote                                                                   *noteRow
	Services                                                                     []string
	Labels                                                                       []kv
	Runbook, Dashboard, Window                                                   string
	Probes                                                                       []probeRow
	ProbesNote, ProbesError                                                      string
	Related                                                                      []relatedRow
	Events                                                                       []eventRow
	Agents                                                                       []string
	Notes                                                                        []noteRow
	SessionsLine                                                                 string
	SessionsHint                                                                 string
	Sessions                                                                     []sessionRow
	Changes                                                                      []changeRow
	Channel                                                                      string
	Paused                                                                       bool
	SharedViewHint                                                               string
}

func (s *Server) alertPage(r *http.Request, ev bridge.Evidence, tl bridge.Timeline, g bridge.GroupView, a access) alertPage {
	now := s.now()
	al := ev.Alert
	p := alertPage{shell: s.viewOnly(r, s.t("Alert"), al.Title, a),
		L: s.labels(), ID: al.ID, Heading: al.Title, Description: al.Description,
		Service: al.Service, Services: al.Services, Severity: s.severity(al.Severity), SeverityClass: tone(al.Severity),
		Runbook: external(g.Runbook), Dashboard: external(g.Dashboard),
		Window: s.t("Window: %s to %s", s.clock(ev.Window.From), s.clock(ev.Window.To))}
	if a.Grant != nil {
		p.SharedViewHint = s.t("Sign in to act on this alert")
	}
	if al.Status == "firing" {
		p.Status, p.StatusClass = s.t("Firing"), "danger"
		p.When = s.t("Since %s (%s)", s.clock(al.StartsAt), s.dur(now.Sub(al.StartsAt)))
	} else {
		p.Status, p.StatusClass = s.t("Resolved"), "success"
		if al.ResolvedAt != nil {
			p.When = s.t("Resolved at %s after %s", s.clock(*al.ResolvedAt), s.dur(al.ResolvedAt.Sub(al.StartsAt)))
		}
	}
	p.Badges = []badge{{Text: p.Status, Tone: p.StatusClass}, {Text: p.Severity, Tone: p.SeverityClass}}
	keys := make([]string, 0, len(al.Labels))
	for k := range al.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		p.Labels = append(p.Labels, kv{k, al.Labels[k]})
	}
	if ack := g.Ack; ack != nil {
		switch {
		case deviceAcknowledged(ack):
			p.PhoneAcknowledgement = s.t("Pushover reported a device acknowledgement at %s", s.clock(ack.At))
			if al.Status == "firing" {
				p.Ownership = s.t("Awaiting a person to take over")
			}
		case ack.StopsEscalation():
			p.Ownership = s.t("Acknowledged by %s at %s via %s", ack.By, s.clock(ack.At), s.via(ack.Via))
		default:
			p.Ownership = s.t("Agent acknowledgement from %s at %s via %s", ack.By, s.clock(ack.At), s.via(ack.Via))
			if al.Status == "firing" {
				p.Ownership = s.t("Awaiting a person. %s", p.Ownership)
			}
		}
	} else if al.Status == "firing" {
		p.Ownership = s.t("Awaiting human acknowledgement")
	}
	silenced := g.Silence.Pauses(now)
	switch {
	case silenced:
		p.Escalation = s.t("Silenced until %s by %s", s.clock(g.Silence.Until), g.Silence.By)
	case g.Silence != nil && now.Before(g.Silence.Until):
		p.Escalation = s.t("Silenced by agent %s until %s (people still notified)", g.Silence.By, s.clock(g.Silence.Until))
	case g.Status == "firing" && (deviceAcknowledged(g.Ack) || g.Ack.StopsEscalation()):
		p.Escalation = s.t("Escalation paused")
	}
	p.PhoneCancellation, p.PhoneCancellationPending = s.pushoverCancellation(g, tl)
	if !deviceAcknowledged(g.Ack) {
		for _, e := range slices.Backward(tl.Events) {
			if e.Kind == "acknowledged" && e.Via == "pushover" {
				p.PhoneAcknowledgement = s.t("Earlier Pushover device acknowledgement at %s", s.clock(e.At))
				break
			}
		}
	}
	p.HookState, p.HookFailed = s.hookState(tl, g.Status)
	p.AgentRun = s.latestAgentRun(tl, g.Status)
	if g.Status == "firing" {
		p.PeopleDelivery, p.PeopleDeliveryFailed = s.peopleDelivery(tl)
		if claimed(g.Ack) {
			p.Handover = currentHandover(tl, g.Ack)
		}
	}
	p.Probes = s.probes(ev.Probes, ev.Window.From, p.L)
	if len(p.Probes) == 0 {
		p.ProbesNote = p.L.NoProbes
	}
	p.ProbesError = ev.Probes.Error
	for _, r := range ev.Related {
		p.Related = append(p.Related, relatedRow{Title: r.Title, Severity: s.severity(r.Severity), SeverityClass: tone(r.Severity), Why: r.Why,
			Acked: r.Acked, Href: s.relatedLink(link.AlertPath(r.ID))})
	}
	p.Events = s.events(tl, a, p.L, r.URL.Query().Get("probe"), g.Status == "firing")
	for _, c := range ev.Done.Agents {
		if c.Kind == store.KindJob {
			title, detail := bridge.JobRunWords(s.Lang, c.Called(), c.By, c.JobName, c.Status, c.Machines, c.Reason, c.Error)
			p.Agents = append(p.Agents, title+" · "+detail)
			continue
		}
		if c.Event != "firing" {
			continue
		}
		switch c.Status {
		case "ok":
			p.Agents = append(p.Agents, s.t("Alert delivered to callback %s at %s", c.Called(), s.clock(c.Done)))
		case "failed":
			p.Agents = append(p.Agents, s.t("Delivery to callback %s failed", c.Called()))
		default:
			p.Agents = append(p.Agents, s.t("Delivery to callback %s pending", c.Called()))
		}
	}
	for _, n := range ev.Done.Notes {
		p.Notes = append(p.Notes, noteRow{By: n.By, Via: s.via(n.Via), At: s.clock(n.At), ISO: iso(n.At), Text: n.Text})
	}
	slices.Reverse(p.Notes) // the latest first
	if len(p.Notes) > 0 {
		latest := p.Notes[0]
		latest.Text = shorten(strings.Join(strings.Fields(latest.Text), " "), 120)
		p.LatestNote = &latest
	}
	p.Sessions, p.SessionsLine = s.incidentSessions(ev, a)
	if a.Principal.MachinesLimited() {
		p.SessionsHint = s.t("Only sessions on machines you can reach")
	}
	for _, c := range ev.Changes {
		about := c.Service
		if c.Machine != "" {
			about = strings.TrimPrefix(about+" "+c.Machine, " ")
		}
		p.Changes = append(p.Changes, changeRow{At: s.clock(c.Time), Source: c.Source, Kind: s.changeKindText(c.Kind), Summary: s.changeSummaryText(c.Change), About: about, Href: external(c.URL)})
	}
	if s.SSH != nil {
		if t := s.SSH.PausedSince(); !t.IsZero() {
			p.Channel, p.Paused = s.t("Agents paused since %s", s.short(t)), true
		} else {
			p.Channel = s.t("Agents reach machines")
		}
	}
	return p
}

// deviceAcknowledged reports whether a phone's acknowledgement (Pushover's receipt) holds the group:
// a device answered, not yet a person.
func deviceAcknowledged(ack *store.Ack) bool { return ack != nil && ack.Via == "pushover" }

// claimed reports whether a person or agent holds the group, beyond a device's acknowledgement.
func claimed(ack *store.Ack) bool { return ack.StopsEscalation() && !deviceAcknowledged(ack) }

// shorten cuts text to n runes, with an ellipsis.
func shorten(text string, n int) string {
	if r := []rune(text); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return text
}

// changeKindText names a kind of change event.
func (s *Server) changeKindText(kind string) string {
	switch kind {
	case "deploy":
		return s.t("Deploy")
	case "start":
		return s.t("Service start")
	case "drill":
		return s.t("Alert drill")
	case "rollback":
		return s.t("Rollback")
	case "config":
		return s.t("Configuration change")
	case "change":
		return s.t("Other change")
	}
	return kind
}

// startedFrom is the summary of Beacon's own change event when it starts.
var startedFrom = regexp.MustCompile(`^Beacon (\S+) started(?:, after (\S+?))?\.$`)

// changeSummaryText is a change event's summary: the sender's own, or Beacon's in the page's language.
func (s *Server) changeSummaryText(c store.Change) string {
	if c.Source == bridge.OwnSource && c.Kind == "deploy" {
		if m := startedFrom.FindStringSubmatch(c.Summary); m != nil {
			if m[2] != "" {
				return s.t("Beacon %s started, after %s", m[1], m[2])
			}
			return s.t("Beacon %s started", m[1])
		}
	}
	return c.Summary
}

// currentHandover uses the timeline's cleaned copy of the current acknowledgement note.
func currentHandover(tl bridge.Timeline, ack *store.Ack) handoverNote {
	for _, e := range slices.Backward(tl.Events) {
		if e.Kind == "acknowledged" && e.At.Equal(ack.At) && e.By == ack.By && e.Via == ack.Via && e.Type == ack.Kind {
			text := strings.Join(strings.Fields(e.Text), " ")
			note := handoverNote{Preview: shorten(text, 120)}
			if note.Preview != text {
				note.Full = e.Text
			}
			return note
		}
	}
	return handoverNote{}
}

// probes are the rows of what the probes saw over a window that began at from.
func (s *Server) probes(pe bridge.ProbeEvidence, from time.Time, l labels) []probeRow {
	var out []probeRow
	for _, r := range pe.Results {
		row := probeRow{Location: r.Location, Service: r.Service, Instance: r.Instance, Module: r.Module, OK: r.OK, Reason: r.Reason}
		if !r.LastSeen.IsZero() {
			row.Checked, row.CheckedISO = s.short(r.LastSeen), iso(r.LastSeen)
		}
		switch {
		case r.Stale:
			row.State, row.Tone = l.Stale, "warning"
		case r.UpsideDown:
			s.upsideDown(&row, r.OK)
		case r.OK:
			row.State, row.Tone = l.OK, "success"
		default:
			row.State, row.Tone = l.Failing, "danger"
		}
		switch {
		case !r.OK && r.FailingBeforeWindow:
			row.Since = s.t("since before %s", s.clock(from))
		case !r.OK && r.FailingSince != nil:
			row.Since = s.t("since %s", s.clock(*r.FailingSince))
		case r.OK && r.RecoveredAt != nil && r.UpsideDown: // reached again, which is no recovery
			row.Since = s.t("since %s", s.clock(*r.RecoveredAt))
		case r.OK && r.RecoveredAt != nil:
			row.Since = s.t("recovered at %s", s.clock(*r.RecoveredAt))
		}
		var parts []string
		if r.DurationSeconds != nil {
			parts = append(parts, s.t("%.2f s", *r.DurationSeconds))
		}
		if r.HTTPStatus > 0 {
			parts = append(parts, s.t("HTTP %d", r.HTTPStatus))
		}
		if r.Attempts > 1 {
			parts = append(parts, s.t("%d attempts", r.Attempts))
		}
		if r.CertExpires != nil {
			parts = append(parts, s.t("certificate expires %s", s.clock(*r.CertExpires)))
		}
		row.Detail = strings.Join(parts, ", ")
		out = append(out, row)
	}
	return out
}

// events renders the timeline.
func (s *Server) events(tl bridge.Timeline, a access, l labels, selectedProbe string, firing bool) []eventRow {
	out := make([]eventRow, 0, len(tl.Events))
	upside := s.Bridge != nil && s.Bridge.MonitorUpsideDown(tl.Alert.Labels["monitor"])
	reports := make(map[string]bool)
	for _, e := range tl.Events {
		if e.Kind == "agent_run" && e.ID != "" {
			reports[e.ID] = true
		}
	}
	for _, e := range tl.Events {
		row := eventRow{At: s.short(e.At), ISO: iso(e.At), Kind: e.Kind}
		switch e.Kind {
		case "started":
			row.Text = s.t("Alert started")
		case "notified":
			row.Text = s.t("Notification accepted by %s", s.channel(e.Via))
		case "buzzed":
			row.Text = s.t("Feishu accepted the urgent alert")
		case "pushover":
			row.Text = s.t("Pushover accepted the page")
		case "notification":
			if e.Via == "pushover" && e.Event == "cancel" && (e.Result == "ok" || e.Result == "failed") {
				if e.Result == "ok" {
					row.Text = s.t("Pushover confirmed page cancellation")
				} else {
					row.Text = s.t("Pushover cancellation attempt failed")
				}
				break
			}
			if e.Event == "resolved" {
				if e.Result == "ok" {
					row.Text = s.t("Recovery update accepted by %s", s.channel(e.Via))
				} else {
					row.Text = s.t("Recovery update submission to %s failed", s.channel(e.Via))
				}
				break
			}
			switch e.Result {
			case "ok":
				row.Text = s.t("Notification accepted by %s", s.channel(e.Via))
			case "failed":
				row.Text = s.t("Notification submission to %s failed", s.channel(e.Via))
			default:
				row.Text = s.t("Notification attempt via %s recorded", s.channel(e.Via))
			}
		case "acknowledged":
			row.Text, row.Detail = s.t("Acknowledged by %s via %s", e.By, s.via(e.Via)), e.Text
			if e.Via == "pushover" {
				row.Text = s.t("Pushover reported a device acknowledgement")
			} else if !store.PausesPeople(e.Type) { // an agent's or a token's: people are still notified
				row.Text = s.t("Agent acknowledgement from %s via %s", e.By, s.via(e.Via))
			}
		case "note":
			row.Text, row.Detail = s.t("%s left a note via %s", e.By, s.via(e.Via)), e.Text
		case "silenced":
			until := ""
			if e.Until != nil {
				until = s.clock(*e.Until)
			}
			row.Text, row.Detail = s.t("Silenced by %s until %s", e.By, until), e.Text
		case "silence_ended":
			row.Text = s.t("Silence ended")
		case "severity_raised":
			row.Text = s.t("Severity raised from %s to %s", s.severity(e.From), s.severity(e.Result))
		case "alert_added":
			row.Text, row.Detail = s.t("Alert added"), e.Text
		case "agent":
			row.Text, row.Detail = s.agentEvent(e)
			if e.Result == "ok" && !reports[e.ID] {
				row.Detail = s.t("No report from the agent program")
			}
		case "job":
			row.Text, row.Detail = bridge.JobRunWords(s.Lang, e.RuleCalled(), e.By, e.TargetName, e.Result, e.Machines, e.FailureReason, e.Text)
		case "agent_run":
			run := s.agentRun(e)
			row.Text, row.Detail = run.Title, run.Status
			if run.Exit != "" {
				row.Detail += " (" + run.Exit + ")"
			}
			row.Anchor = run.Anchor
		case "probe_now":
			row.Text = s.t("%s ran an on-demand check via %s", e.By, s.via(e.Via))
			row.Anchor = "probe-" + e.ID
			row.Probe = s.probeEvent(e, l, e.ID == selectedProbe, firing, upside)
		case "change":
			row.Text, row.Detail = s.t("Change by %s", e.By), s.changeSummaryText(store.Change{Source: e.By, Kind: e.Type, Summary: e.Text})
			if e.Type != "" {
				row.Text = s.t("Change by %s (%s)", e.By, s.changeKindText(e.Type))
			}
			if u := external(e.URL); u != "" {
				row.Href, row.HrefText, row.External = u, u, true
			}
		case "session":
			row.Text = s.t("%s on %s", e.By, e.Machine)
			row.Detail = s.kind(e.Type)
			if a.SessionDetail && e.Text != "" {
				row.Detail = s.t("%s: %s", row.Detail, e.Text)
			}
			if x := s.exit(e.Exit); x != "" {
				row.Detail += " (" + x + ")"
			}
			if e.ID != "" {
				row.Href, row.HrefText = s.relatedLink(link.SessionPath(e.ID)), l.Replay
			}
		case "command": // one run at a shell's prompt, within its session
			row.Text = s.t("%s ran a command on %s", e.By, e.Machine)
			if a.SessionDetail {
				row.Detail = e.Text
			}
			if x := s.exit(e.Exit); x != "" {
				row.Detail = strings.TrimSpace(row.Detail + " (" + x + ")")
			}
			if e.ID != "" {
				row.Href, row.HrefText = s.relatedLink(link.SessionPath(e.ID)), l.Replay
			}
		case "heartbeat": // its last success, when the story began
			row.Text, row.Detail = s.t("Heartbeat %s last succeeded", e.ID), e.Text
		case "monitor": // a monitor's change of state; in a group's alert, its members' too
			row.Text, row.Detail = s.monitorChange(e)
		case "resolved":
			row.Text = s.t("Alert resolved")
		default:
			row.Text, row.Detail = e.Kind, e.Text
		}
		out = append(out, row)
	}
	return out
}

// monitorChange says a monitor's change of state in words: the monitor, a group's member with the group
// it is in, and the state it took; then why and where it fails (a group's: its monitors failing).
func (s *Server) monitorChange(e bridge.Event) (text, detail string) {
	name, state := cmp.Or(e.TargetName, e.Target), s.monitorStateText(s.Lang, e.Result)
	text = s.t("Monitor %s: %s", name, state)
	if e.MemberOf != "" {
		text = s.t("%s, member of %s: %s", name, e.MemberOf, state)
	}
	var why []string
	if e.FailureReason != "" {
		why = append(why, monitor.Why(s.Lang, e.FailureReason, e.Facts))
	}
	where := make([]string, len(e.Locations))
	for i, l := range e.Locations {
		where[i] = l
		if i < len(e.LocationNames) && e.LocationNames[i] != "" {
			where[i] = e.LocationNames[i]
		}
	}
	if len(where) > 0 {
		why = append(why, s.t("from %s", strings.Join(where, ", ")))
	}
	return text, strings.Join(why, " · ")
}

func (s *Server) hookState(tl bridge.Timeline, phase string) (string, bool) {
	var pending, failed bool
	for _, e := range tl.Events {
		if e.Kind != "agent" || e.Event != phase {
			continue
		}
		switch e.Result {
		case "ok":
			if phase == "resolved" {
				return s.t("A callback accepted the recovery notice."), false
			}
			return s.t("A callback accepted the alert."), false
		case "failed":
			failed = true
		default:
			pending = true
		}
	}
	switch {
	case pending:
		return s.t("Callback delivery pending."), false
	case failed:
		return s.t("Callback delivery failed."), true
	case phase == "firing":
		return s.t("No callback was made."), false
	default:
		return "", false
	}
}

// latestAgentRun prefers the alert's current phase. A prior report stays visible when recovery has
// no execution report or accepted wake of its own.
func (s *Server) latestAgentRun(tl bridge.Timeline, phase string) *alertAgentRun {
	var prior *alertAgentRun
	accepted := false
	for _, e := range slices.Backward(tl.Events) {
		switch {
		case e.Kind == "agent_run" && e.Event == phase:
			run := s.agentRun(e)
			return &run
		case e.Kind == "agent" && e.Event == phase && e.Result == "ok":
			accepted = true
		case e.Kind == "agent_run" && e.Event == "firing" && phase == "resolved" && prior == nil:
			run := s.agentRun(e)
			prior = &run
		}
	}
	if accepted {
		return &alertAgentRun{Title: s.t("No report from the agent program")}
	}
	return prior
}

func (s *Server) agentRun(e bridge.Event) alertAgentRun {
	run := alertAgentRun{Exit: s.exit(e.Exit)}
	switch e.Event {
	case "firing":
		run.Title = s.t("Agent program for the alert trigger (%s)", e.By)
	case "resolved":
		run.Title = s.t("Agent program for the recovery notice (%s)", e.By)
	default:
		run.Title = s.t("Agent program (%s)", e.By)
	}
	switch e.Result {
	case "running":
		run.Status, run.Tone = s.t("Running"), "info"
	case "succeeded":
		run.Status = s.t("Completed")
	case "failed":
		run.Status, run.Tone = s.t("Failed"), "danger"
	case "timed_out":
		run.Status, run.Tone = s.t("Timed out"), "danger"
	case "not_started":
		run.Status, run.Tone = s.t("Did not start"), "danger"
	default:
		run.Status = s.t("Status reported")
	}
	if e.ID != "" {
		run.Anchor = "agent-run-" + e.ID + "-" + e.Result
	}
	return run
}

func (s *Server) peopleDelivery(tl bridge.Timeline) (string, bool) {
	seen := map[string]bool{}
	var accepted string
	for _, e := range slices.Backward(tl.Events) {
		if e.Event == "cancel" || e.Event == "resolved" {
			continue
		}
		var route string
		switch e.Kind {
		case "notified", "notification", "pushover":
			route = e.Via
		case "buzzed":
			route = "feishu-buzz"
		default:
			continue
		}
		if seen[route] {
			continue
		}
		seen[route] = true
		if e.Result == "failed" {
			return s.t("Notification submission to %s failed", s.channel(route)), true
		}
		if accepted == "" && e.Result == "ok" {
			accepted = s.t("Notification accepted by %s", s.channel(route))
		}
	}
	if accepted == "" {
		return s.t("No channel has accepted a notification"), false
	}
	return accepted, false
}

func (s *Server) pushoverCancellation(g bridge.GroupView, tl bridge.Timeline) (string, bool) {
	switch g.PushoverCancellation {
	case "pending":
		return s.t("Pushover cancellation pending. The earlier page may still repeat."), true
	case "confirmed":
		return s.t("Pushover confirmed cancellation of the page."), false
	case "expired":
		return s.t("The retry window for the Pushover page has ended."), false
	case "unconfirmed":
		return s.t("Pushover cancellation could not be verified."), false
	}
	if g.Pushed == nil || (g.Status != "resolved" && !g.Ack.StopsEscalation()) || (g.Ack != nil && g.Ack.Via == "pushover") {
		return "", false
	}
	// A device response for this page can remain in the timeline after a person takes over.
	for _, e := range tl.Events {
		if e.Kind == "acknowledged" && e.Via == "pushover" && !e.At.Before(*g.Pushed) {
			return "", false
		}
	}
	return s.t("No cancellation result is recorded for the Pushover page."), false
}

func (s *Server) agentEvent(e bridge.Event) (text, detail string) {
	switch e.Result {
	case "ok":
		if e.Event == "resolved" {
			return s.t("Recovery notice delivered to callback %s", e.By), ""
		}
		return s.t("Alert delivered to callback %s", e.By), ""
	case "failed":
		return s.t("Delivery to callback %s failed", e.By), e.Text
	}
	return s.t("Delivery to callback %s pending", e.By), ""
}

// probeEvent renders an on-demand check; of an upside-down monitor (upside), each location's check says
// what it found, and none reached is what would end the alert.
func (s *Server) probeEvent(e bridge.Event, l labels, open, firing, upside bool) *probeEvent {
	p := &probeEvent{ID: e.ID, Open: open, ISO: iso(e.At), Completed: s.t("Completed at %s", s.clock(e.At))}
	if e.By != "" {
		p.Requested = s.t("Requested by %s", e.By)
	}
	var passed, failed, missing int
	for _, o := range e.Probes {
		r := probeRow{Location: o.Location, Instance: o.Instance, Module: o.Module, Reason: o.Reason}
		switch o.Status {
		case "ok":
			r.State, r.Tone = l.OK, "success"
			passed++
		case "failed":
			r.State, r.Tone = l.Failing, "danger"
			failed++
		default:
			r.State, r.Tone = l.NoResult, "warning"
			missing++
		}
		if upside && (o.Status == "ok" || o.Status == "failed") {
			s.upsideDown(&r, o.Status == "ok")
		}
		if o.HTTPCode > 0 {
			r.Detail = s.t("HTTP %d", o.HTTPCode)
		}
		p.Rows = append(p.Rows, r)
	}
	up := passed // the checks that make the monitor up
	switch {
	case len(e.Probes) == 0:
		p.Summary = s.t("No observations recorded")
	case upside:
		p.Summary, up = s.t("%d reachable, %d unreachable, %d missing", passed, failed, missing), failed
	default:
		p.Summary = s.t("%d passed, %d failed, %d missing", passed, failed, missing)
	}
	if open && firing && up > 0 && up == len(e.Probes) {
		p.RecoveryHint = s.t("The alert is still firing")
	}
	return p
}

// sessions renders the sessions on the alert's machines, each with the commands of its transcript.
func (s *Server) sessions(views []bridge.SessionView, a access) []sessionRow {
	out := make([]sessionRow, 0, len(views))
	for _, v := range views {
		row := sessionRow{ID: v.ID, Agent: v.Agent, Via: s.via(v.Via), Machine: v.Machine, Kind: s.kind(v.Kind),
			Started: s.clock(v.Started), Exit: s.exit(v.Exit), Failed: v.Exit != nil && *v.Exit != 0, Open: v.Ended == nil,
			Href: s.relatedLink(link.SessionPath(v.ID))}
		if v.Ended != nil {
			row.Duration = s.dur(v.Ended.Sub(v.Started))
		}
		if a.SessionDetail {
			row.Command = v.Command
			if v.Kind == "shell" && s.SSH != nil {
				if tr, err := s.SSH.SessionFor(a.Principal, v.ID); err == nil {
					row.Commands = s.commands(tr.Commands)
				}
			}
		}
		out = append(out, row)
	}
	slices.Reverse(out) // the newest first, as people look for the latest
	return out
}

func (s *Server) commands(cs []sshgate.Command) []commandRow {
	out := make([]commandRow, 0, len(cs))
	for _, c := range cs {
		out = append(out, commandRow{Command: c.Command, Exit: s.exit(c.Exit), Took: s.took(c.Ms), Failed: c.Exit != nil && *c.Exit != 0})
	}
	return out
}

// ---- the session page

type sessionPage struct {
	shell                                                                  `json:"-"`
	L                                                                      labels
	ActorLabel                                                             string
	ID, Agent, Via, Machine, Kind, Command, Started, Ended, Duration, Exit string
	Failed, Open                                                           bool
	Commands                                                               []commandRow
	Outputs                                                                []kv // stdout and stderr of a command
	Recording, RecordingNote, RecordingReadNote, TranscriptNote            string
	RecordingState, TranscriptState                                        badge
	SharedViewHint                                                         string
}

func (s *Server) sessionActorKind(principal string) string {
	kind, _, ok := strings.Cut(principal, ":")
	if !ok {
		return ""
	}
	switch kind {
	case "agent":
		return s.t("Agent")
	case "user":
		return s.t("Person")
	case "token":
		return s.t("Token")
	default:
		return ""
	}
}

func (s *Server) sessionPage(r *http.Request, tr sshgate.Transcript, a access) sessionPage {
	rec := tr.SessionRecord
	heading := s.t("%s on %s", rec.Agent, rec.Machine)
	p := sessionPage{shell: s.viewOnly(r, s.t("Session"), heading, a),
		L: s.labels(), ID: rec.ID, Agent: rec.Agent, Via: s.via(rec.Via), Machine: rec.Machine,
		Kind: s.kind(rec.Kind), Command: rec.Command, Started: s.clock(rec.Started), Exit: s.exit(rec.Exit),
		Failed: rec.Exit != nil && *rec.Exit != 0, Open: rec.Ended.IsZero(), Commands: s.commands(tr.Commands)}
	if a.Grant != nil {
		p.SharedViewHint = s.t("Sign in to see other sessions")
	}
	p.ActorLabel = s.sessionActorKind(rec.Principal)
	if p.ActorLabel == "" {
		p.ActorLabel = s.t("Actor")
	}
	p.Badges = []badge{{Text: p.Kind}}
	switch {
	case p.Open:
		p.Badges = append(p.Badges, badge{Text: p.L.NoEnd, Tone: "info"})
	case p.Exit != "" && p.Failed:
		p.Badges = append(p.Badges, badge{Text: p.Exit, Tone: "danger"})
	case p.Exit != "":
		p.Badges = append(p.Badges, badge{Text: p.Exit, Tone: "success"})
	}
	if rec.Stopped == store.StoppedInterrupted {
		p.Badges = append(p.Badges, badge{Text: s.t("Interrupted"), Tone: "neutral"})
	}
	if !rec.Ended.IsZero() {
		p.Ended, p.Duration = s.clock(rec.Ended), s.dur(rec.Ended.Sub(rec.Started))
	}
	if tr.Stdin != "" {
		p.Outputs = append(p.Outputs, kv{"stdin", tr.Stdin})
	}
	if tr.Stdout != "" {
		p.Outputs = append(p.Outputs, kv{"stdout", tr.Stdout})
	}
	if tr.Stderr != "" {
		p.Outputs = append(p.Outputs, kv{"stderr", tr.Stderr})
	}
	recording, transcript := sessionEvidence(rec)
	p.RecordingState, p.TranscriptState = s.sessionEvidenceBadge(recording), s.sessionEvidenceBadge(transcript)
	switch rec.Stopped {
	case store.StoppedRecordingLimit:
		p.RecordingNote = s.t("Session closed: the recording reached its size limit.")
	case store.StoppedRecordingFailed:
		p.RecordingNote = s.t("Session closed: the recording could not be written.")
	}
	p.TranscriptNote = s.transcriptHint(rec, transcript, len(p.Commands) == 0 && len(p.Outputs) == 0)
	if tr.CommandsAdvisory || len(tr.Commands) > 0 {
		p.TranscriptNote = strings.TrimSpace(p.TranscriptNote + " " + s.t("Commands are parsed from the shell's output, which a program can fake."))
	}
	if tr.RecordingAvailable != nil && *tr.RecordingAvailable {
		p.Recording = s.recordingLink(link.RecordingPath(rec.ID), a)
	} else if !p.Open && (recording == store.EvidenceComplete || recording == store.EvidenceTruncated || recording == "") {
		p.RecordingReadNote = s.t("The recording cannot be opened from storage.")
	}
	return p
}
