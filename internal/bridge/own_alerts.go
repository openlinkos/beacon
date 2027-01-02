package bridge

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/watch"
)

// Beacon's own alerts in words: those its rules raise (deploy/rules), those about probe locations,
// resources, accounts and records (package watch), and those it raises from the monitors (package monitor). Their annotations
// are English and keep the value of the moment the alert fired, so Beacon says itself what each
// is and what to do, in the language of whoever reads it, from the alert's name, its labels and what it
// knows now. What the rule wrote stays beside it (GroupView's and AlertBrief's annotations), and nothing
// here touches an alert's labels, fingerprint or id.
//
// An alert is one of Beacon's own when no token sent it and its summary is one that its rule writes or
// ever wrote: an installation may keep an old copy of the rule files. A rule whose summary someone changed,
// or another rule of the same name, keeps its own words.

// ownAlert is what Beacon says of one of its rules' alerts.
type ownAlert struct {
	// summaries are what the rule writes, and wrote: {label} is that label's value, * any text.
	summaries []string
	// service is the label service of its alerts, for one known only by the title it had (keptTitle); empty:
	// a monitor's, whichever.
	service string
	// title and todo are what it is and what to do, with {placeholders} for the labels.
	title, todo string
	// words gives them instead, for an alert that needs more than its labels.
	words func(b *Bridge, l i18n.Lang, f ownFacts) (title, todo string)
}

// ownFacts is one alert as its words need it: which of the summaries it has, the values of its labels and of
// that summary's placeholders, its annotations, and whether it is over.
type ownFacts struct {
	summary             string
	values, annotations map[string]string
	over                bool
}

// msg marks an alert's words for the catalogue (TestCatalogue); say renders them.
func msg(text string) string { return text }

// say renders words with {placeholders} in l.
func say(l i18n.Lang, text string, values map[string]string) string {
	return placeholderRe.ReplaceAllStringFunc(i18n.T(l, text), func(p string) string {
		if v, ok := values[p[1:len(p)-1]]; ok {
			return v
		}
		return p
	})
}

var placeholderRe = regexp.MustCompile(`\{[a-z]+\}`)

var ownAlerts = map[string]ownAlert{
	"ResourceExpiring": {
		summaries: []string{"{kind} {resource} expires in *", "{kind} {resource} expires within *"},
		service:   "{resource}", words: resourceWords,
	},
	"ProbeLocationDown": {
		summaries: []string{"Probe location {location} has sent no results for *", "Probe location {location} stopped reporting"},
		service:   "probe-{location}",
		title:     msg("Probe location {location} stopped reporting"),
		todo:      msg("Check the machine, beacon-probe and its network to Beacon."),
	},
	"MachineDown": {
		summaries: []string{"Machine {machine} stopped reporting"},
		service:   "{machine}",
		title:     msg("Machine {machine} stopped reporting"),
		todo:      msg("Check the machine, its collector and its network to Beacon."),
	},
	"OwnerRoleGiven": {
		summaries: []string{"{name} was given the owner role"},
		service:   "beacon",
		title:     msg("{name} was given the owner role"),
		todo:      msg("Given by {by}. If it was not meant, take it back and check the audit log."),
	},
	"SignInFailures": {
		summaries: []string{oneAddress, oneAccount, manyAddresses, manyAccounts, bothFail}, // the last three: of a group
		service:   "beacon",
		words: func(_ *Bridge, l i18n.Lang, f ownFacts) (string, string) {
			return say(l, f.summary, f.values), i18n.T(l, "At least 10 failed within 10 minutes. Look in the sign-in log for one that succeeded.")
		},
	},
	watch.AlertReflected: {
		summaries: []string{"{name} used a secret and the service gave it back"},
		service:   "beacon",
		title:     msg("{name} used a secret and the service gave it back"),
		todo:      msg("The answer was withheld. Disable the agent if the request was not meant."),
	},
	"SecretReadsUnusual": {
		summaries: []string{"{agent} reads many secrets"},
		service:   "beacon",
		title:     msg("{agent} reads many secrets"),
		todo:      msg("At least 10 within 10 minutes, or an export. Disable the agent if that is not its work."),
	},
	"Watchdog": {
		summaries: []string{"Watchdog - always firing while the alerting pipeline works"},
		title:     msg("Watchdog, always firing while alerting works"),
	},
	"VMAlertRuleErrors": {
		summaries: []string{"vmalert fails to evaluate rule group {group}"},
		service:   "vmalert",
		title:     msg("vmalert fails to evaluate rule group {group}"),
		todo:      msg("Its alerts may not fire. Look at the log of beacon-vmalert."),
	},
	"VictoriaMetricsDiskLow": {
		summaries: []string{"VictoriaMetrics has * of disk left", "VictoriaMetrics is running out of disk"},
		service:   "victoriametrics",
		title:     msg("VictoriaMetrics is running out of disk"),
		todo:      msg("Less than 5 GB is free. Make room or enlarge the disk, or it stops taking data."),
	},
	"GatewayErrors": {
		summaries: []string{"The gateway fails {route} requests"},
		service:   "beacon",
		title:     msg("The gateway fails {route} requests"),
		todo:      msg("VictoriaMetrics may be refusing writes. Check its disk and its log."),
	},
	"ProbeQueueBacklog": {
		summaries: []string{"* on {host} has * waiting to be pushed", "beacon-probe on {host} falls behind with its results"},
		service:   "probe-{host}",
		title:     msg("beacon-probe on {host} falls behind with its results"),
		todo:      msg("Check its network to Beacon. At 64 MB waiting it drops the oldest results."),
	},
	"CDNNodeOutOfRotation": {
		summaries: []string{"{location} is not in the DNS rotation {rotation}"},
		service:   "{rotation}",
		title:     msg("{location} is not in the DNS answers of {rotation}"),
		todo:      msg("It works but gets no visitors. Check whether a person or the CDN's health check took it out."),
	},
	"CDNStandbyInRotation": {
		summaries: []string{"Standby node {location} is serving in {rotation}"},
		service:   "{rotation}",
		title:     msg("Standby node {location} is serving {rotation}"),
		todo:      msg("A primary node failed or was taken out. Take the standby out once it is back."),
	},
	"CDNRotationUnknownAddress": {
		summaries: []string{"{rotation} answers with {address}, which no probe location claims"},
		service:   "{rotation}",
		title:     msg("{rotation} answers with {address}, which is no probe location's"),
		todo:      msg("Nobody watches that node. Add it as a probe location, or take it out of the DNS answers."),
	},
	"CDNRotationResolveFailing": {
		summaries: []string{"{rotation} does not resolve from the monitoring host"},
		service:   "{rotation}",
		title:     msg("{rotation} does not resolve on Beacon's machine"),
		todo:      msg("Check the name's DNS records, and the DNS server that Beacon's machine uses."),
	},
	monitor.AlertDown: {
		summaries: []string{"{name} is down"},
		words: func(_ *Bridge, l i18n.Lang, f ownFacts) (string, string) {
			return say(l, msg("{name} is down"), f.values), monitorWhy(l, f)
		},
	},
	monitor.AlertDegraded: {
		summaries: []string{"{name} fails from some probe locations"},
		words: func(_ *Bridge, l i18n.Lang, f ownFacts) (string, string) {
			return say(l, msg("{name} fails from some probe locations"), f.values), monitorWhy(l, f)
		},
	},
	monitor.AlertMainland: {
		summaries: []string{"{name} is unreachable from mainland China"},
		words: func(_ *Bridge, l i18n.Lang, f ownFacts) (string, string) {
			title := say(l, msg("{name} is unreachable from mainland China"), f.values)
			if l == i18n.EN {
				return title, f.annotations["description"]
			}
			return title, i18n.T(l, "Every mainland location fails while the overseas ones succeed: most likely the network, not the service.")
		},
	},
	monitor.AlertCert: {
		summaries: []string{"The certificate of {name} expires in *"},
		words: func(b *Bridge, l i18n.Lang, f ownFacts) (string, string) {
			at := dateIn(f.annotations["description"])
			title := say(l, msg("Certificate expiry of {name}"), f.values)
			if !f.over {
				title = say(l, msg("The certificate of {name} {when}"), with(f.values, "when", b.whenExpires(l, at)))
			}
			return title, onDate(l, at, msg("It ends on {date}. Renew it, or repair what renews it."))
		},
	},
	monitor.AlertDomain: {
		summaries: []string{"The domain of {name} expires in *"},
		words: func(b *Bridge, l i18n.Lang, f ownFacts) (string, string) {
			at := dateIn(f.annotations["description"])
			title := say(l, msg("Domain expiry of {name}"), f.values)
			if !f.over {
				title = say(l, msg("The domain of {name} {when}"), with(f.values, "when", b.whenExpires(l, at)))
			}
			return title, onDate(l, at, msg("It ends on {date}. Renew it at the registrar."))
		},
	},
}

// What a group of SignInFailures is called. Whom its alerts are about is not in it: the title goes to chats and
// phones, whose readers may not read the sign-in log (aboutOf).
var (
	oneAddress    = msg("Sign-ins from one address keep failing")
	oneAccount    = msg("Sign-ins to one account keep failing")
	manyAddresses = msg("Sign-ins from {count} addresses keep failing")
	manyAccounts  = msg("Sign-ins to {count} accounts keep failing")
	bothFail      = msg("Sign-ins keep failing (accounts: {accounts}, addresses: {addresses})")
)

// signInsTitle is what alerts of so many addresses and accounts are called together.
func signInsTitle(l i18n.Lang, addresses, accounts int) string {
	text, n := oneAddress, max(addresses, accounts)
	switch {
	case addresses > 0 && accounts > 0:
		text = bothFail
	case addresses > 1:
		text = manyAddresses
	case accounts > 1:
		text = manyAccounts
	case accounts == 1:
		text = oneAccount
	}
	return say(l, text, map[string]string{"count": strconv.Itoa(n), "addresses": strconv.Itoa(addresses), "accounts": strconv.Itoa(accounts)})
}

// ownSummary is one of an own alert's summaries, as a pattern that captures its labels.
type ownSummary struct {
	alert, text string
	re          *regexp.Regexp
}

var ownSummaries = sync.OnceValue(func() []ownSummary {
	var out []ownSummary
	for _, name := range slices.Sorted(maps.Keys(ownAlerts)) {
		for _, s := range ownAlerts[name].summaries {
			p := strings.ReplaceAll(regexp.QuoteMeta(s), `\*`, `.+`)
			p = regexp.MustCompile(`\\\{([a-z]+)\\\}`).ReplaceAllString(p, `(?P<$1>.+?)`)
			out = append(out, ownSummary{alert: name, text: s, re: regexp.MustCompile(`^` + p + `$`)})
		}
	}
	return out
})

// values are what the summary captures from text; false when it is another text.
func (s ownSummary) values(text string) (map[string]string, bool) {
	m := s.re.FindStringSubmatch(text)
	if m == nil {
		return nil, false
	}
	out := map[string]string{}
	for i, name := range s.re.SubexpNames() {
		if name != "" {
			out[name] = m[i]
		}
	}
	return out, true
}

// ownWords says one alert of g in l; false when it is not one of Beacon's own.
func (b *Bridge) ownWords(l i18n.Lang, g *store.Group, a store.Alert) (title, todo string, own bool) {
	if sent(g, a) {
		return "", "", false
	}
	labels := maps.Clone(g.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	maps.Copy(labels, g.Common)
	maps.Copy(labels, a.Labels)
	annotations := maps.Clone(g.Annotations)
	if annotations == nil {
		annotations = map[string]string{}
	}
	maps.Copy(annotations, a.Annotations)
	for _, s := range ownSummaries() {
		if s.alert != labels["alertname"] {
			continue
		}
		values, ok := s.values(annotations["summary"])
		for k, v := range values {
			if of, has := labels[k]; has && of != v { // it says something else than its labels
				ok = false
			}
		}
		if !ok {
			continue
		}
		title, todo = b.wordsOf(l, s.alert, ownFacts{summary: s.text, values: with(labels, "", "", values), annotations: annotations, over: !g.Firing()})
		return title, todo, true
	}
	if title, todo, ok := noDataWords(l, labels, annotations); ok { // a rule without data
		return title, cmp.Or(todo, annotations["description"]), true
	}
	if title, todo, ok := builtinWords(l, labels, annotations); ok { // a built-in alert rule's, in its own words
		return title, cmp.Or(todo, annotations["description"]), true
	}
	return "", "", false
}

func (b *Bridge) wordsOf(l i18n.Lang, alert string, f ownFacts) (title, todo string) {
	own := ownAlerts[alert]
	if own.words != nil {
		return own.words(b, l, f)
	}
	if by := f.values["by"]; strings.HasPrefix(by, "cli:") { // as records name whoever used beacon on the host
		f.values = with(f.values, "by", i18n.T(l, "the command line on the server"))
	}
	return say(l, own.title, f.values), say(l, own.todo, f.values)
}

// with is a copy of values with one more, and what others has.
func with(values map[string]string, name, value string, others ...map[string]string) map[string]string {
	out := make(map[string]string, len(values)+1)
	maps.Copy(out, values)
	if name != "" {
		out[name] = value
	}
	for _, o := range others {
		maps.Copy(out, o)
	}
	return out
}

// own says a group in l: the title of each of its alerts, those firing or, once it is over, all, and what
// to do when it is the same for each. No titles: not every one is Beacon's own.
func (b *Bridge) own(l i18n.Lang, g *store.Group) (titles []string, todo string) {
	of := slices.DeleteFunc(slices.Clone(g.Alerts), func(a store.Alert) bool { return g.Firing() && a.Status != "firing" })
	if len(of) == 0 {
		of = []store.Alert{{}} // known by what its alerts share
	}
	times := map[string]int{}
	for i, a := range of {
		title, do, own := b.ownWords(l, g, a)
		switch {
		case !own:
			return nil, ""
		case i == 0:
			todo = do
		case do != todo:
			todo = ""
		}
		if times[title]++; times[title] == 1 {
			titles = append(titles, title)
		}
	}
	if a, b := times[say(l, oneAddress, nil)], times[say(l, oneAccount, nil)]; a+b > 1 && a+b == len(of) {
		titles = []string{signInsTitle(l, a, b)}
	}
	return titles, todo
}

// About is whom an alert is about, each with a page of their own: a person, or an agent and whose it is; or, where
// its words do not say, the address or the account whose sign-ins fail.
type About struct {
	Kind  string `json:"kind"` // person, agent, address or account
	Name  string `json:"name"`
	Owner string `json:"owner,omitempty"` // whose agent it is
}

// subjectsOf are the people and the agents that Beacon's own alerts in g name, and the agent that an alert
// somebody raised names in its label agent, by its name or as records do (OWNER / AGENT), where there is such an agent.
func (b *Bridge) subjectsOf(g *store.Group) []About {
	var out []About
	for _, a := range g.Alerts {
		if g.Firing() && a.Status != "firing" {
			continue
		}
		name, raised := "", sent(g, a)
		switch alert := a.Labels["alertname"]; {
		case raised, alert == watch.AlertSecrets:
			name = a.Labels["agent"]
		case alert == watch.AlertOwner, alert == watch.AlertReflected:
			name = a.Labels["name"]
		}
		x := About{Kind: "person", Name: cleanLine(name)}
		owner, agent, ok := strings.Cut(name, " / ")
		if raised && !ok {
			owner, agent = "", name
		}
		if ok || raised {
			x = About{Kind: "agent", Name: cleanLine(agent), Owner: cleanLine(owner)}
		}
		if had, there := b.d.Store.Agent(agent); raised && (!there || owner != "" && had.Owner != owner) {
			continue
		}
		if x.Name != "" && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// aboutOf are whom g is about: its subjects, an agent named alone with its owner for that owner and whoever
// reads everyone's records, and for the latter the addresses and the accounts of its sign-in failures.
func (b *Bridge) aboutOf(p store.Principal, g *store.Group) []About {
	out := b.subjectsOf(g)
	for i, x := range out {
		if x.Kind != "agent" || x.Owner != "" {
			continue
		}
		if a, ok := b.d.Store.Agent(x.Name); ok && (a.Owner == p.User || b.readsSignIns(ActorOf(p, ""))) {
			out[i].Owner = cleanLine(a.Owner)
		}
	}
	if cmp.Or(g.Common["alertname"], g.Labels["alertname"]) != watch.AlertSignIns || !b.readsSignIns(ActorOf(p, "")) {
		return out
	}
	for _, a := range g.Alerts {
		name := a.Annotations[watch.AboutAnnotation]
		if name == "" || sent(g, a) || g.Firing() && a.Status != "firing" {
			continue
		}
		out = append(out, About{Kind: cleanLine(a.Labels["kind"]), Name: cleanLine(name)})
	}
	return out
}

// titleIn is the group's title in l, Beacon's own language when l is empty: Beacon's own words for its own
// alerts, else what the alert's sender or rule wrote.
func (b *Bridge) titleIn(l i18n.Lang, g *store.Group) string {
	l = b.langOr(l)
	switch titles, _ := b.own(l, g); len(titles) {
	case 0:
		return b.written(l, g)
	case 1:
		return titles[0]
	default:
		return i18n.T(l, "%s and %d more", titles[0], len(titles)-1)
	}
}

// descriptionIn is the text under the title, in l: what to do about Beacon's own alert, else the rule's or
// the sender's description.
func (b *Bridge) descriptionIn(l i18n.Lang, g *store.Group) string {
	if titles, todo := b.own(b.langOr(l), g); len(titles) > 0 {
		return todo
	}
	return g.Annotations["description"]
}

func (b *Bridge) langOr(l i18n.Lang) i18n.Lang {
	if l == "" {
		return b.rt().Lang
	}
	return l
}

// rulesWords are the summary and the description as the rule wrote them, where the title and the
// description shown say something else; nil when they are the same.
func rulesWords(g *store.Group, title, description string) map[string]string {
	out := map[string]string{}
	for name, shown := range map[string]string{"summary": title, "description": description} {
		if s := g.Annotations[name]; s != "" && s != shown {
			out[name] = s
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

var moreRe = regexp.MustCompile(`^(.+) and ([0-9]+) more$`)

// recorded is the title in what is kept (an incident, the audit log, Beacon's own log): what the rule wrote, in
// English for Beacon's own alerts, which keptTitle reads in any
// language.
func (b *Bridge) recorded(g *store.Group) string {
	texts, _ := b.own(i18n.EN, g)
	if len(texts) == 0 || cmp.Or(g.Common["alertname"], g.Labels["alertname"]) != watch.AlertSignIns {
		if len(texts) == 0 || g.Annotations["summary"] != "" {
			return b.written("", g)
		}
		texts = nil
		for _, a := range g.Alerts {
			if s := a.Annotations["summary"]; s != "" && !slices.Contains(texts, s) {
				texts = append(texts, s)
			}
		}
	}
	switch len(texts) {
	case 0:
		return b.written("", g)
	case 1:
		return texts[0]
	}
	return texts[0] + " and " + strconv.Itoa(len(texts)-1) + " more"
}

// keptTitle is, in l, the title an incident that is over was kept with (recorded), known by it and by its
// services alone.
func (b *Bridge) keptTitle(l i18n.Lang, title string, services []string) string {
	l = b.langOr(l)
	text, more := title, 0
	if m := moreRe.FindStringSubmatch(title); m != nil {
		text = m[1]
		more, _ = strconv.Atoi(m[2])
	}
	for _, s := range ownSummaries() {
		values, ok := s.values(text)
		if !ok {
			continue
		}
		service := ownAlerts[s.alert].service
		if service == "" && len(services) == 0 || service != "" && !slices.Contains(services, say(i18n.EN, service, values)) {
			continue
		}
		said, _ := b.wordsOf(l, s.alert, ownFacts{summary: s.text, values: values, over: true})
		if more > 0 {
			return i18n.T(l, "%s and %d more", said, more)
		}
		return said
	}
	return title
}

// ---- what needs more than the labels

// resourceWords says when a resource of the catalogue expires, or expired, by the date it has there now. One that
// was removed from there has no date, and its alert is said as one that is over: the watch ends it at its next look.
func resourceWords(b *Bridge, l i18n.Lang, f ownFacts) (title, todo string) {
	name := f.values["resource"]
	cat := b.d.Catalog()
	i := slices.IndexFunc(cat.Resources, func(r catalog.Resource) bool { return r.Name == name })
	if f.over || i < 0 {
		return say(l, msg("Expiry of {name}"), map[string]string{"name": name}), ""
	}
	at, vps := cat.Resources[i].ExpiresAt(), cat.Resources[i].Kind == "vps"
	title = name + " " + b.whenExpires(l, at)
	if loc, ok := cat.Location(name); ok && vps && !cat.Expected(loc, b.now()) {
		return title, onDate(l, at, msg("It ended on {date} and its probe results are refused. Renew it and enter the new date."))
	}
	return title, onDate(l, at, msg("Its date is {date}. Renew it and enter the new date, or remove it."))
}

// whenExpires says when something that expires on the day of at does, as the end of a sentence about it.
// Days are counted by the date, as the catalogue counts them (UTC); no date: soon.
func (b *Bridge) whenExpires(l i18n.Lang, at time.Time) string {
	if at.IsZero() {
		return i18n.T(l, "expires soon")
	}
	const day = 24 * time.Hour
	switch n := int(at.UTC().Truncate(day).Sub(b.now().UTC().Truncate(day)) / day); {
	case n < -1:
		return i18n.T(l, "expired %d days ago", -n)
	case n == -1:
		return i18n.T(l, "expired yesterday")
	case n == 0:
		return i18n.T(l, "expires today")
	case n == 1:
		return i18n.T(l, "expires tomorrow")
	default:
		return i18n.T(l, "expires in %d days", n)
	}
}

func onDate(l i18n.Lang, at time.Time, text string) string {
	if at.IsZero() {
		return ""
	}
	return say(l, text, map[string]string{"date": at.UTC().Format(time.DateOnly)})
}

var expiresOnRe = regexp.MustCompile(`expires on ([0-9]{4}-[0-9]{2}-[0-9]{2})\b`)

// dateIn is the date that the description of a certificate's or a domain's alert gives.
func dateIn(description string) time.Time {
	m := expiresOnRe.FindStringSubmatch(description)
	if m == nil {
		return time.Time{}
	}
	at, _ := time.Parse(time.DateOnly, m[1])
	return at
}

// saidReasonRe is the reason at the end of a monitor's description, for an alert that has it nowhere else.
var saidReasonRe = regexp.MustCompile(`: ([a-z0-9_]+)\.$`)

// monitorWhy says why a monitor is down and from where, as its alert's annotations have it. A group's names
// the monitors in it, and stays as it was written.
func monitorWhy(l i18n.Lang, f ownFacts) string {
	reason, from := f.annotations["reason"], f.annotations["locations"]
	if m := saidReasonRe.FindStringSubmatch(f.annotations["description"]); m != nil && reason == "" {
		reason = m[1]
	}
	if l == i18n.EN || reason == "" && from == "" || f.annotations["members"] != "" {
		return f.annotations["description"]
	}
	var parts []string
	if reason != "" {
		parts = append(parts, monitor.Why(l, reason, monitor.Facts{Seen: f.annotations["seen"], Expected: f.annotations["expected"]}))
	}
	if from != "" {
		parts = append(parts, i18n.T(l, "from %s", from))
	}
	return strings.Join(parts, " · ")
}
