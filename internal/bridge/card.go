package bridge

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

// t renders a message in the bridge's language.
func (b *Bridge) t(format string, args ...any) string { return i18n.T(b.rt().Lang, format, args...) }

func (b *Bridge) severityName(sev string) string {
	switch sev {
	case "critical":
		return b.t("Critical")
	case "info":
		return b.t("Info")
	}
	return b.t("Warning")
}

// title is the group's title in Beacon's own language, as the chat and the notifications have it.
func (b *Bridge) title(g *store.Group) string { return b.titleIn("", g) }

// written is the title of an alert that Beacon has no words of its own for (own_alerts.go): its summary
// annotation; for a group of several services (path warnings are grouped by alert name), the first one's
// summary and how many more; otherwise its name and service.
func (b *Bridge) written(l i18n.Lang, g *store.Group) string {
	if s := g.Annotations["summary"]; s != "" {
		return s
	}
	if svcs := b.services(g); len(svcs) > 1 {
		for _, a := range g.Alerts {
			if s := a.Annotations["summary"]; s != "" && a.Status == "firing" {
				return i18n.T(b.langOr(l), "%s and %d more", s, len(svcs)-1)
			}
		}
	}
	name := g.Common["alertname"]
	if name == "" {
		name = g.Labels["alertname"]
	}
	if svc := b.service(g); svc != "" {
		return name + ": " + svc
	}
	return name
}

// alertTitle names one alert beside the others of its group: its own summary, or its name with the
// labels that the group's alerts do not share.
func (b *Bridge) alertTitle(g *store.Group, a store.Alert) string {
	if title, _, own := b.ownWords(b.rt().Lang, g, a); own {
		return title
	}
	if s := a.Annotations["summary"]; s != "" && (s != g.Annotations["summary"] || len(firingNow(g)) == 1) {
		return s
	}
	var own []string
	for _, k := range slices.Sorted(maps.Keys(a.Labels)) {
		if k != "alertname" && k != "severity" && a.Labels[k] != g.Common[k] {
			own = append(own, a.Labels[k])
		}
	}
	if len(own) == 0 {
		return b.title(g)
	}
	return a.Labels["alertname"] + ": " + strings.Join(own, " ")
}

func (b *Bridge) service(g *store.Group) string {
	if s := g.Labels["service"]; s != "" {
		return s
	}
	return g.Common["service"]
}

// services lists the distinct services of the firing alerts, in order.
func (b *Bridge) services(g *store.Group) []string {
	var out []string
	seen := map[string]bool{}
	for _, a := range g.Alerts {
		s := a.Labels["service"]
		if a.Status != "firing" || s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// link fills a URL template's {service} and {alertname}. The rule engine's runbook and dashboard
// annotations replace the configured runbook and dashboard; another sender's do not.
func (b *Bridge) link(tmpl string, g *store.Group) string {
	if tmpl == "" {
		return ""
	}
	cfg := b.rt().Config
	if v := g.Annotations["runbook"]; v != "" && tmpl == cfg.Links.Runbook && fromRuleEngine(g) {
		return v
	}
	if v := g.Annotations["dashboard"]; v != "" && tmpl == cfg.Links.GrafanaService && fromRuleEngine(g) {
		return v
	}
	name := g.Common["alertname"]
	if name == "" {
		name = g.Labels["alertname"]
	}
	return strings.NewReplacer("{service}", b.service(g), "{alertname}", name).Replace(tmpl)
}

// fromRuleEngine reports whether g holds only the rule engine's alerts: none of them, nor the group,
// names a sender (the router labels every other sender's alerts with it).
func fromRuleEngine(g *store.Group) bool {
	return !sent(g, store.Alert{}) && !slices.ContainsFunc(g.Alerts, func(a store.Alert) bool { return sent(g, a) })
}

// sent reports whether alert a of g came from a token with alerts:send rather than the rule engine.
func sent(g *store.Group, a store.Alert) bool {
	return cmp.Or(a.Labels[router.SenderLabel], g.Common[router.SenderLabel], g.Labels[router.SenderLabel]) != ""
}

func (b *Bridge) clock(t time.Time) string {
	loc := b.rt().Config.Location
	if loc == nil {
		loc = time.UTC
	}
	return t.In(loc).Format("01-02 15:04")
}

// hour is a time without its date, which is told only when it is not today's.
func (b *Bridge) hour(t time.Time) string {
	at := b.clock(t)
	if day, hour, _ := strings.Cut(at, " "); strings.HasPrefix(b.clock(b.now()), day+" ") {
		return hour
	}
	return at
}

// dur renders a duration roughly, the way people say it.
func (b *Bridge) dur(d time.Duration) string { return Roughly(b.rt().Lang, d) }

// lasted is dur in few words, for a card: from a week on, the days alone.
func (b *Bridge) lasted(d time.Duration) string {
	if d >= 7*24*time.Hour {
		return b.t("%d d", int(d.Hours())/24)
	}
	return b.dur(d)
}

// Roughly renders a duration the way people say it, in l: the cards' and the pages' way.
func Roughly(l i18n.Lang, d time.Duration) string {
	switch {
	case d < time.Minute:
		return i18n.T(l, "under a minute")
	case d < time.Hour:
		return i18n.T(l, "%d min", int(d.Minutes()))
	case d < 24*time.Hour:
		h, m := int(d.Hours()), int(d.Minutes())%60
		if m == 0 {
			return i18n.T(l, "%d h", h)
		}
		return i18n.T(l, "%d h %d min", h, m)
	}
	return i18n.T(l, "%d d %d h", int(d.Hours())/24, int(d.Hours())%24)
}

// cardHash is what a card shows that changes while its alert fires: the alerts, who has it, until when it is
// silenced and how the jobs run for it went.
func cardHash(g *store.Group) string {
	parts := make([]string, 0, len(g.Alerts)+1)
	for _, a := range g.Alerts {
		parts = append(parts, a.Fingerprint+":"+a.Status)
	}
	sort.Strings(parts)
	ack, sil := "", ""
	if g.Ack != nil {
		ack = g.Ack.By + g.Ack.At.String()
	}
	if g.Silence != nil {
		sil = g.Silence.ID
	}
	parts = append(parts, g.Status, ack, sil)
	if n := len(g.Notes); n > 0 { // the card shows the last note
		parts = append(parts, "note:"+g.Notes[n-1].By+g.Notes[n-1].At.String())
	}
	for _, c := range g.Agents {
		if onCard(c) {
			parts = append(parts, c.Hook+":"+c.Event+":"+c.Status)
		}
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:8])
}

// locations says which of the service's probe locations reached it over the last three minutes and which failed,
// or "". Cards are internal, so they show the location ids, which name the probe's machine; the public names
// (where and on which network) are for the status page.
func (b *Bridge) locations(ctx context.Context, g *store.Group) string {
	if known, ok := ctx.Value(locationsKey{}).(string); ok {
		return known
	}
	svc := b.service(g)
	vm := b.rt().VM
	if vm == nil || svc == "" || strings.ContainsAny(svc, `"\`) {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	rows, err := vm.Query(ctx, fmt.Sprintf(`max by (location) (max_over_time(probe_success{job="probe",service="%s"}[3m]))`, svc))
	if err != nil || len(rows) == 0 {
		return ""
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Labels["location"] < rows[j].Labels["location"] })
	var up, down []string
	for _, r := range rows {
		name := mdEscape(clean(r.Labels["location"], maxShort, false))
		if r.Value < 1 {
			down = append(down, name)
		} else {
			up = append(up, name)
		}
	}
	var parts []string
	if len(down) > 0 {
		parts = append(parts, "<font color='red'>"+b.t("Failed")+"</font> "+strings.Join(down, ", "))
	}
	if len(up) > 0 {
		parts = append(parts, "<font color='green'>"+b.t("Up")+"</font> "+strings.Join(up, ", "))
	}
	return strings.Join(parts, "\n")
}

type locationsKey struct{}

// withLocations asks for the locations a firing group's card shows, before b.mu is taken for the card: the
// answer may take a while.
func (b *Bridge) withLocations(ctx context.Context, id string) context.Context {
	g, ok := b.d.Store.Group(id)
	if !ok || !g.Firing() {
		return ctx
	}
	return context.WithValue(ctx, locationsKey{}, b.locations(ctx, &g))
}

// card renders the group's card in four parts, each of one kind: what is wrong, in a sentence; its fields, a small
// label over each value (since when, who has it, what it is about, how the jobs run for it went); what to do about
// it; and the last thing somebody did, an acknowledgement or a note. How people and agents were told of it, the
// notes before and the sessions of its agent runs are on the alert's page, one press away.
func (b *Bridge) card(ctx context.Context, g *store.Group) feishu.Card {
	// The link is signed whenever a card is drawn, and cardHash leaves it out: a card is never drawn for its link.
	pageURL := b.incidentPage(g)
	if !g.Firing() {
		pageURL = b.resolvedPage(g)
	}
	now, firing := b.now(), g.Firing()
	colour := feishu.Orange
	switch {
	case !firing:
		colour = feishu.Green
	case g.Ack.StopsEscalation(), g.Silence.Pauses(now):
		colour = feishu.Yellow
	case g.Severity == "critical":
		colour = feishu.Red
	case g.Severity == "info":
		colour = feishu.Blue
	}
	tag := feishu.Tag(b.severityName(g.Severity), map[bool]string{true: "red", false: "orange"}[g.Severity == "critical"])
	if !firing {
		tag = feishu.Tag(b.t("Resolved"), "green")
	}

	els := b.cardFacts(ctx, g, now)
	// The list that acts has a row of its own, and under a rule what opens a page: the alert's first, then its
	// subject's, the runbook and the dashboard. They look like links and are buttons all the same: the card's markdown
	// holds no link, so that none can come from an alert's text.
	var links []map[string]any
	if pageURL != "" {
		links = append(links, feishu.LinkButton(b.t("Open alert"), pageURL))
	}
	for _, x := range b.subjectLinks(g) {
		links = append(links, feishu.LinkButton(x.text, x.url))
	}
	if u := b.link(b.d.Config.Links.Runbook, g); u != "" {
		links = append(links, feishu.LinkButton(b.t("Open runbook"), u))
	}
	if u := b.link(b.d.Config.Links.GrafanaService, g); u != "" {
		links = append(links, feishu.LinkButton(b.t("Open dashboard"), u))
	}
	if list := b.handleList(g, now); list != nil {
		els = append(els, feishu.Hr(), feishu.Row(list))
	}
	if len(links) > 0 {
		els = append(els, feishu.Hr(), feishu.Row(links...))
	}
	if last := b.lastDone(g); last != "" {
		els = append(els, feishu.Hr(), feishu.Small(last))
	}
	return feishu.NewCard(feishu.Header(b.d.Store.CalledIn(b.title(g)), colour, tag), els...)
}

// handleList offers in one list what is left to do about a firing group: acknowledge it while nobody has it, and
// silence it while no silence holds. Nil when nothing is. HandleAction takes what is chosen.
func (b *Bridge) handleList(g *store.Group, now time.Time) map[string]any {
	if !g.Firing() {
		return nil
	}
	var options [][2]string
	if !g.Ack.StopsEscalation() {
		options = append(options, [2]string{b.t("Acknowledge"), "ack"})
	}
	if !g.Silence.Pauses(now) {
		options = append(options, [2]string{b.t("Silence 1 hour"), "1h"}, [2]string{b.t("Silence 4 hours"), "4h"}, [2]string{b.t("Silence 24 hours"), "24h"},
			[2]string{b.t("Silence until resolved"), resolvedWord})
	}
	if len(options) == 0 {
		return nil
	}
	value := map[string]any{"a": "handle", "g": g.ID}
	if g.Episode != "" {
		value["e"] = g.Episode
	}
	return feishu.Select(b.t("Handle"), options, value)
}

// cardFacts are the first two parts of a card: the description while it fires, then the fields, two to a row and
// those that need the width alone. Everything they quote is text from outside Beacon or from people: escaped, it
// mentions nobody and links nowhere (mdEscape).
func (b *Bridge) cardFacts(ctx context.Context, g *store.Group, now time.Time) []map[string]any {
	var els []map[string]any
	var narrow, wide [][2]string
	firing := g.Firing()
	titles, _ := b.own(b.rt().Lang, g)
	if firing {
		if d := b.descriptionIn("", g); d != "" { // of the failure, so not once it is over
			els = append(els, feishu.Markdown(mdEscape(clean(b.d.Store.CalledIn(d), maxLong, true))))
		}
	}
	narrow = append(narrow, [2]string{b.t("Started"), b.clock(g.StartsAt)})
	if !firing {
		narrow = append(narrow, [2]string{b.t("Resolved at"), b.t("%s (after %s)", b.hour(g.ResolvedAt), b.lasted(g.ResolvedAt.Sub(g.StartsAt)))})
	}
	if who := b.handler(g, now); who != "" {
		narrow = append(narrow, [2]string{b.t("Handler"), who})
	}
	if object := b.object(g); object != "" && (len(titles) == 0 || b.service(g) != "beacon") { // Beacon's own say whom in the title
		narrow = append(narrow, [2]string{b.t("Object"), object})
	}
	if s := g.Silence; firing && s.Pauses(now) {
		by := mdEscape(cleanLine(b.d.Store.Called(s.By)))
		until := b.t("%s by %s", b.hour(s.Until), by)
		if s.UntilResolved {
			until = b.t("resolved (%s)", by)
		}
		narrow = append(narrow, [2]string{b.t("Silenced until"), until})
	}
	if by := b.d.Store.Called(raisedBy(g)); by != "" {
		narrow = append(narrow, [2]string{b.t("Raised by"), mdEscape(by)})
	}
	if firing {
		n := 0
		for _, a := range g.Alerts {
			if a.Status == "firing" {
				n++
			}
		}
		if n > 1 {
			narrow = append(narrow, [2]string{b.t("Alerts"), b.t("%d firing", n)})
		}
		if loc := b.locations(ctx, g); loc != "" {
			wide = append(wide, [2]string{b.t("Locations"), loc})
		}
	}
	if runs := b.healingLines(g); len(runs) > 0 {
		wide = append(wide, [2]string{b.t("Self-healing"), strings.Join(runs, "\n")})
	}
	for ; len(narrow) > 1; narrow = narrow[2:] {
		els = append(els, feishu.Fields(narrow[0], narrow[1]))
	}
	for _, f := range append(narrow, wide...) {
		els = append(els, feishu.Fields(f))
	}
	return els
}

// handler is who has a group: whoever acknowledged it; while it fires and nobody does, that it waits for one, in
// red while people are still told, with why they were told again and what a token recorded, which pauses nothing
// (store.PausesPeople). Empty once it is over and nobody had it.
func (b *Bridge) handler(g *store.Group, now time.Time) string {
	if g.Ack.StopsEscalation() {
		return mdEscape(cleanLine(b.d.Store.Called(g.Ack.By)))
	}
	if !g.Firing() {
		return ""
	}
	waits := b.handling(g, now, mdEscape)[0]
	if g.Silence.Pauses(now) { // its field says so
		return b.t("Unacknowledged")
	}
	return "<font color='red'>" + waits + "</font>"
}

// lastDone is the last thing somebody did about a group, for the foot of its card: the acknowledgement that holds,
// or a later note. The time is on a ground of its own and the name in bold, so that the eye finds them; what was
// written follows, a note up to maxNoteShown. The alert's page has the rest.
func (b *Bridge) lastDone(g *store.Group) string {
	var at time.Time
	by, did, text := "", "", ""
	if a := g.Ack; a.StopsEscalation() {
		at, by, did, text = a.At, a.By, b.t("acknowledged"), clean(a.Note, maxNoteShown, true)
	}
	if n := len(g.Notes); n > 0 && !g.Notes[n-1].At.Before(at) {
		at, by, did, text = g.Notes[n-1].At, g.Notes[n-1].By, b.t("left a note"), clean(g.Notes[n-1].Text, maxNoteShown, true)
	}
	if by == "" {
		return ""
	}
	head := "<text_tag color='neutral'>" + b.hour(at) + "</text_tag> **" + mdEscape(cleanLine(b.d.Store.Called(by))) + "** <font color='grey'>" + did + "</font>"
	if text == "" {
		return head
	}
	for line := range strings.SplitSeq(mdEscape(text), "\n") { // a font ends with its line
		if head += "\n"; line != "" {
			head += "<font color='grey'>" + line + "</font>"
		}
	}
	return head
}

// startedLine says when a firing group began. Not how long ago: a card is drawn again only when something
// happens to its alert, and would go on saying "a minute ago".
func (b *Bridge) startedLine(g *store.Group) string {
	return b.t("**Started**: %s", b.clock(g.StartsAt))
}

// object is what a group is about, for a card: its service, or the first of its several.
func (b *Bridge) object(g *store.Group) string {
	if svc := b.service(g); svc != "" {
		return mdEscape(cleanLine(svc))
	}
	const show = 10
	svcs := b.services(g)
	shown := make([]string, 0, show)
	for _, s := range svcs[:min(len(svcs), show)] {
		shown = append(shown, mdEscape(cleanLine(s)))
	}
	list := strings.Join(shown, ", ")
	if len(svcs) > show {
		list = b.t("%s and %d more", list, len(svcs)-show)
	}
	return list
}

// joined puts one short statement after another, if there is one before it.
func (b *Bridge) joined(before, s string) string {
	if before == "" {
		return s
	}
	return b.t("%s · %s", before, s)
}

// handling says how a group stands with people now, as cards and the chats' messages show it: who acknowledged it,
// with their note in a few words (maxQuote; the alert's page has the whole of it), and until when it is silenced; or
// that nobody has it, with why people were told again and what a token recorded, which pauses nothing
// (store.PausesPeople). quote makes names and notes safe for where they are shown.
func (b *Bridge) handling(g *store.Group, now time.Time, quote func(string) string) []string {
	var state []string
	a, s := g.Ack, g.Silence
	if s != nil && !now.Before(s.Until) {
		s = nil
	}
	if a != nil && s != nil && a.Silence != "" && a.Silence == s.ID && a.By == s.By {
		a = nil // the silence made it, and says as much
	}
	if a.StopsEscalation() {
		by, at := quote(cleanLine(b.d.Store.Called(a.By))), b.hour(a.At)
		if a.Note == "" {
			state = append(state, b.t("Acknowledged by %s at %s", by, at))
		} else {
			state = append(state, b.t("Acknowledged by %s at %s: %s", by, at, quote(clean(a.Note, maxQuote, false))))
		}
	}
	if s.Pauses(now) {
		if by := quote(cleanLine(b.d.Store.Called(s.By))); s.UntilResolved {
			state = append(state, b.t("Silenced by %s until resolved", by))
		} else {
			state = append(state, b.t("Silenced until %s by %s", b.hour(s.Until), by))
		}
	}
	if len(state) > 0 {
		return state
	}
	why := b.telling(g, quote)
	if a != nil {
		why = b.joined(why, b.t("Token %s recorded an acknowledgement", quote(cleanLine(a.By))))
	}
	switch {
	case s == nil:
	case s.UntilResolved:
		why = b.joined(why, b.t("Token %s recorded a silence until resolved", quote(cleanLine(s.By))))
	default:
		why = b.joined(why, b.t("Token %s recorded a silence until %s", quote(cleanLine(s.By)), b.hour(s.Until)))
	}
	if why == "" {
		return []string{b.t("Unacknowledged")}
	}
	return []string{b.t("Unacknowledged · %s", why)}
}

// currentCardAction binds an action to an episode, or to its message for cards sent before episode
// binding. An SDK message ID, when present, must always name a current card.
func currentCardAction(g *store.Group, a feishu.Action) bool {
	if a.MessageID != "" && !slices.ContainsFunc(cardsOf(g), func(c store.Card) bool { return c.MessageID == a.MessageID }) {
		return false
	}
	if raw, ok := a.Value["e"]; ok {
		episode, _ := raw.(string)
		return episode != "" && episode == g.Episode
	}
	return a.MessageID != ""
}

// plainBody is the alert in a few lines of text (Pushover, Bark, the group bot). What it quotes cannot
// mention anyone in the chat (chatSafe).
func (b *Bridge) plainBody(g *store.Group) string {
	var lines []string
	if s := b.telling(g, chatSafe); s != "" {
		lines = append(lines, s)
	}
	if by := b.d.Store.Called(raisedBy(g)); by != "" { // before what they wrote, which a phone may cut
		lines = append(lines, b.t("Raised by %s", chatSafe(by)))
	}
	if d := b.descriptionIn("", g); d != "" {
		lines = append(lines, chatSafe(clean(d, maxLong, true)))
	}
	lines = append(lines, b.t("Since %s (%s)", b.clock(g.StartsAt), b.dur(b.now().Sub(g.StartsAt))))
	return strings.Join(lines, "\n")
}

func (b *Bridge) plainFiring(g *store.Group) string {
	lines := []string{b.t("Firing (%s): %s", b.severityName(g.Severity), chatSafe(cleanLine(b.title(g))))}
	if u := b.notificationPage(g); u != "" {
		lines = append(lines, u)
	}
	lines = append(lines, b.plainBody(g))
	for _, x := range b.subjectLinks(g) {
		lines = append(lines, chatSafe(x.text)+" "+x.url)
	}
	if u := cleanURL(b.link(b.d.Config.Links.Runbook, g)); u != "" {
		lines = append(lines, u)
	}
	return strings.Join(lines, "\n")
}

func (b *Bridge) plainResolved(g *store.Group) string {
	text := b.t("Resolved: %s, after %s", chatSafe(cleanLine(b.title(g))), b.dur(g.ResolvedAt.Sub(g.StartsAt)))
	if by := b.d.Store.Called(raisedBy(g)); by != "" {
		text += "\n" + b.t("Raised by %s", chatSafe(by))
	}
	if u := b.resolvedPage(g); u != "" {
		text += "\n" + u
	}
	return text
}

// resolvedPage is where the chat's message of g's end leads: the page a signed link opens, as a firing card's does,
// or the console's, after sign-in, where no link can be signed.
func (b *Bridge) resolvedPage(g *store.Group) string {
	return cmp.Or(b.incidentPage(g), b.notificationPage(g))
}

// notificationPage takes the recipient back to the alert after sign-in, without handing out read-only access.
func (b *Bridge) notificationPage(g *store.Group) string {
	return b.consolePage(link.IncidentPath(g.ID, g.Episode))
}

// consolePage is the link to a page of the console, after sign-in; empty without a public address.
func (b *Bridge) consolePage(path string) string {
	base, err := url.Parse(b.rt().Config.PublicURL)
	if err != nil {
		return ""
	}
	base.User, base.RawQuery, base.Fragment, base.ForceQuery = nil, "", "", false
	return cleanURL(strings.TrimSuffix(base.String(), "/") + link.SignInPath(path))
}

type subjectLink struct{ text, url string }

// subjectLinks are the pages of the people and agents g is about, the first few.
func (b *Bridge) subjectLinks(g *store.Group) []subjectLink {
	var out []subjectLink
	for _, x := range b.subjectsOf(g) {
		l := subjectLink{b.t("Open %s", x.Name), b.consolePage(link.Root + "/people/" + url.PathEscape(x.Name))}
		if x.Kind == "agent" {
			l.url = b.consolePage(link.Root + "/agents/" + url.PathEscape(x.Name))
		}
		if l.url != "" && len(out) < 3 {
			out = append(out, l)
		}
	}
	return out
}

func (b *Bridge) phoneLink(g *store.Group) (string, string) {
	if u := b.notificationPage(g); u != "" {
		return u, b.t("Open alert")
	}
	return cleanURL(b.link(b.rt().Config.Links.Runbook, g)), b.t("Open runbook")
}
