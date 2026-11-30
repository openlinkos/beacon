package monitor

import (
	"fmt"
	"maps"
	"math"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/targets"
)

// Legacy is what Beacon watched before monitors: target sets by name (the name says which locations
// probe them), the module file they name, and the heartbeats of jobs.
type Legacy struct {
	Sets       map[string][]targets.Group
	Modules    *probe.Modules
	Heartbeats []catalog.Heartbeat
	Locations  []string // the probe locations' ids, to read the sets' names
}

// Empty reports whether there is nothing to turn into monitors.
func (l Legacy) Empty() bool { return len(l.Sets) == 0 && len(l.Heartbeats) == 0 }

// FromLegacy turns a legacy configuration into monitors: every target of every group is an HTTP, TCP,
// registry, Git or RDAP monitor as its module says, checked from the locations its set's name gives,
// and every heartbeat a push monitor. A service with one target keeps its name as the monitor's id, so
// that status pages, silences and alert history still find it; one with several targets gets a monitor
// for each, and Renamed lists their ids under the service's name. Notes say what could not be carried
// over exactly. The result is the same for the same input, so that converting again changes nothing.
func FromLegacy(l Legacy, taken map[string]bool) (ms []Monitor, renamed map[string][]string, notes []string) {
	renamed = map[string][]string{}
	used := maps.Clone(taken)
	if used == nil {
		used = map[string]bool{}
	}
	type item struct {
		set    string
		g      targets.Group
		target string
	}
	byService := map[string][]item{}
	var order []string
	for _, set := range slices.Sorted(maps.Keys(l.Sets)) {
		for _, g := range l.Sets[set] {
			for _, t := range g.Targets {
				s := g.Labels["service"]
				if _, ok := byService[s]; !ok {
					order = append(order, s)
				}
				byService[s] = append(byService[s], item{set: strings.TrimSuffix(set, ".yaml"), g: g, target: t})
			}
		}
	}
	for _, svc := range order {
		items := byService[svc]
		base := svc
		if !ValidID(base) {
			base = Slug(svc)
		}
		for i, it := range items {
			id := base
			if len(items) > 1 || used[id] {
				id = unique(base, i+1, used)
			}
			used[id] = true
			name := svc
			if len(items) > 1 {
				name = svc + " (" + it.target + ")"
			}
			m, n := fromGroup(id, name, it.set, it.g, it.target, l)
			ms = append(ms, m)
			notes = append(notes, n...)
			if id != svc {
				renamed[svc] = append(renamed[svc], id)
			}
		}
	}
	for _, h := range l.Heartbeats {
		id := h.Name
		if used[id] {
			id = unique(h.Name, 1, used)
			renamed[h.Name] = append(renamed[h.Name], id)
			notes = append(notes, fmt.Sprintf("heartbeat %s is monitor %s: a probe target had its name", h.Name, id))
		}
		used[id] = true
		m := Monitor{ID: id, Name: h.Name, Type: TypePush, Description: h.Description, Severity: h.Severity,
			Interval: int(math.Ceil(h.MaxAge.D().Seconds())), FailureDomain: h.Name}
		if h.Machine != "" {
			m.Machine = &targets.MachineBinding{Name: h.Machine}
		}
		m.Normalize()
		ms = append(ms, m)
	}
	return ms, renamed, notes
}

func unique(base string, n int, used map[string]bool) string {
	for ; ; n++ {
		suffix := "-" + strconv.Itoa(n)
		id := base
		if len(id)+len(suffix) > 63 {
			id = id[:63-len(suffix)]
		}
		id += suffix
		if !used[id] {
			return id
		}
	}
}

// fromGroup makes the monitor of one target of a legacy group.
func fromGroup(id, name, set string, g targets.Group, target string, l Legacy) (Monitor, []string) {
	var notes []string
	note := func(format string, args ...any) {
		notes = append(notes, fmt.Sprintf("monitor %s: ", id)+fmt.Sprintf(format, args...))
	}
	labels := maps.Clone(g.Labels)
	m := Monitor{ID: id, Name: name, Target: target, Interval: DefaultInterval, Retries: 2,
		Severity: labels["severity"], FailureDomain: labels["failure_domain"], Machine: g.Machine}
	if !slices.Contains(Severities, m.Severity) {
		m.Severity = "critical"
	}
	if m.FailureDomain != "" && !safeValue(m.FailureDomain) {
		note("failure_domain %q left out", m.FailureDomain)
		m.FailureDomain = ""
	}
	module := labels["module"]
	for _, k := range reservedLabels {
		delete(labels, k)
	}
	for k, v := range labels {
		if !labelRe.MatchString(k) || !safeValue(v) {
			note("label %s left out", k)
			delete(labels, k)
		}
	}
	if len(labels) > 0 {
		m.Labels = labels
	}
	switch scope := targets.Scope(set+".yaml", l.Locations); {
	case scope == "all", scope == "":
	case slices.Contains(targets.Regions, scope):
		m.Regions = []string{scope}
	default:
		m.Locations = []string{scope}
	}
	var mod *probe.Module
	if l.Modules != nil {
		mod = l.Modules.Modules[module]
	}
	if mod == nil {
		mod = &probe.Module{Prober: "http", Timeout: probe.Duration(10 * time.Second)}
		switch _, _, err := net.SplitHostPort(target); {
		case strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://"):
			note("module %q is not in the module file; checked with an HTTP GET", module)
		case err == nil:
			mod.Prober = "tcp"
			note("module %q is not in the module file; checked with a TCP connection", module)
		default:
			mod.Prober = "icmp"
			note("module %q is not in the module file; checked with a ping", module)
		}
	}
	m.Timeout = max(int(math.Ceil(time.Duration(mod.Timeout).Seconds())), 1)
	if m.Timeout >= m.Interval {
		m.Timeout = m.Interval - 1
	}
	ipVersion := func(ip probe.IPConfig) {
		if ip.IPProtocolFallback != nil && !*ip.IPProtocolFallback {
			m.IPVersion = ip.PreferredIPProtocol
			if m.IPVersion == "" {
				m.IPVersion = "ip6"
			}
		}
	}
	switch mod.Prober {
	case "http":
		m.Type = TypeHTTP
		h := mod.HTTP
		ipVersion(h.IPConfig)
		s := &HTTP{Method: h.Method, Headers: maps.Clone(h.Headers), Body: h.Body, RequireTLS: h.FailIfNotSSL,
			BearerTokenFile: h.BearerTokenFile, IgnoreTLS: h.TLSConfig != nil && h.TLSConfig.InsecureSkipVerify}
		s.Accepted = ranges(h.ValidStatusCodes)
		switch {
		case len(h.FailIfBodyNotMatchesRegexp) > 0:
			s.Keyword, s.KeywordRegex = h.FailIfBodyNotMatchesRegexp[0], true
			if len(h.FailIfBodyNotMatchesRegexp) > 1 {
				note("only the first of %d body expressions is kept", len(h.FailIfBodyNotMatchesRegexp))
			}
		case len(h.FailIfBodyMatchesRegexp) > 0:
			s.Keyword, s.KeywordRegex, s.KeywordAbsent = h.FailIfBodyMatchesRegexp[0], true, true
		}
		if h.FollowRedirects != nil && !*h.FollowRedirects {
			zero := 0
			s.MaxRedirects = &zero
		} else if h.MaxRedirects > 0 {
			n := h.MaxRedirects
			s.MaxRedirects = &n
		}
		if q := h.JSONQuery; q != nil {
			s.JSONQuery = &JSONQuery{Path: q.Path, Operator: q.Operator, Value: q.Value}
		}
		if a := h.BasicAuth; a != nil {
			s.BasicAuth = &BasicAuth{Username: a.Username, PasswordFile: a.PasswordFile}
		}
		m.HTTP = s
		if strings.HasPrefix(target, "https://") {
			m.CertExpiryDays = 14
		}
	case "tcp":
		m.Type = TypeTCP
		ipVersion(mod.TCP.IPConfig)
		t := &TCP{TLS: mod.TCP.TLS, IgnoreTLS: mod.TCP.TLSConfig != nil && mod.TCP.TLSConfig.InsecureSkipVerify}
		for _, q := range mod.TCP.QueryResponse {
			t.QueryResponse = append(t.QueryResponse, Line{Expect: q.Expect, Send: q.Send})
		}
		m.TCP = t
		if t.TLS {
			m.CertExpiryDays = 14
		}
	case "icmp":
		m.Type = TypePing
		ipVersion(mod.ICMP.IPConfig)
		m.Ping = &Ping{Packets: mod.ICMP.Packets}
	case "dns":
		m.Type = TypeDNS
		m.DNS = &DNS{RecordType: mod.DNS.QueryType, Resolver: mod.DNS.Server, Expected: slices.Clone(mod.DNS.Expect)}
	case "registry":
		m.Type = TypeRegistry
		r := mod.Registry
		ipVersion(r.IPConfig)
		m.Registry = &Registry{Repository: r.Repository, Reference: r.Reference, Username: r.Username, PasswordFile: r.PasswordFile}
		if m.Registry.Reference == "latest" {
			m.Registry.Reference = ""
		}
		m.CertExpiryDays = 14
	case "git":
		m.Type = TypeGit
		ipVersion(mod.Git.IPConfig)
		m.Git = &Git{Username: mod.Git.Username, PasswordFile: mod.Git.PasswordFile}
		m.CertExpiryDays = 14
	case "rdap":
		m.Type = TypeRDAP
		ipVersion(mod.RDAP.IPConfig)
		if mod.RDAP.Server != "" && mod.RDAP.Server != "https://rdap.org" {
			m.RDAP = &RDAP{Server: mod.RDAP.Server}
		}
		m.CertExpiryDays = 30
		m.Interval, m.Timeout, m.Retries = 3600, 30, 2
	}
	m.Normalize()
	return m, notes
}

// ranges writes status codes as codes and ranges: [200 201 202 204] is 200-202 and 204.
func ranges(codes []int) []string {
	cs := slices.Clone(codes)
	slices.Sort(cs)
	cs = slices.Compact(cs)
	var out []string
	for i := 0; i < len(cs); {
		j := i
		for j+1 < len(cs) && cs[j+1] == cs[j]+1 {
			j++
		}
		if j > i {
			out = append(out, strconv.Itoa(cs[i])+"-"+strconv.Itoa(cs[j]))
		} else {
			out = append(out, strconv.Itoa(cs[i]))
		}
		i = j + 1
	}
	return out
}

// legacyRe matches a legacy set's name with the suffix monitors compile to, so that compiled sets are
// never read back as legacy ones.
var legacyRe = regexp.MustCompile(regexp.QuoteMeta(SetSuffix) + `(\.yaml)?$`)

// IsCompiledSet reports whether a set's name is one monitors compile to.
func IsCompiledSet(name string) bool { return legacyRe.MatchString(name) }
