package monitor

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/targets"
)

// Compiled is what the probes read of the monitors: target groups in sets named as target files have
// always been (all-, a region or a location id, then "-monitors"), and a module for each monitor.
type Compiled struct {
	Sets    map[string][]targets.Group
	Modules map[string]*probe.Module
}

// SetSuffix ends the names of the target sets monitors compile to.
const SetSuffix = "-monitors"

// ModuleName is the name of a monitor's module, the module label of its results.
func ModuleName(id string) string { return "monitor-" + id }

// Compile makes the target groups and modules of the monitors the probes check. locations maps each
// probe location's id to its region, to give a monitor scoped to a region and to some locations of
// another one each location once.
func Compile(ms []Monitor, locations map[string]string) (Compiled, error) {
	return Known{Locations: locations}.Compile(ms)
}

// Compile is Compile with k's locations, and its Docker hosts for the docker monitors that name one.
func (k Known) Compile(ms []Monitor) (Compiled, error) {
	locations := k.Locations
	c := Compiled{Sets: map[string][]targets.Group{}, Modules: map[string]*probe.Module{}}
	var errs []error
	for i := range ms {
		m := &ms[i]
		if !m.Probed() {
			continue
		}
		mod, err := m.moduleWith(k.DockerHosts)
		if err != nil {
			errs = append(errs, fmt.Errorf("monitor %s: %w", m.ID, err))
			continue
		}
		c.Modules[ModuleName(m.ID)] = mod
		g := m.Group()
		for _, set := range m.sets(locations) {
			c.Sets[set] = append(c.Sets[set], g)
		}
	}
	return c, errors.Join(errs...)
}

// sets are the target sets that carry the monitor: all-monitors, or one per region and one per
// location outside those regions.
func (m *Monitor) sets(locations map[string]string) []string {
	if len(m.Locations) == 0 && len(m.Regions) == 0 {
		return []string{"all" + SetSuffix}
	}
	var out []string
	for _, r := range m.Regions {
		out = append(out, r+SetSuffix)
	}
	for _, l := range m.Locations {
		if !slices.Contains(m.Regions, locations[l]) {
			out = append(out, l+SetSuffix)
		}
	}
	return out
}

// ResultLabels are the labels on a monitor's results and alerts: its module, service and monitor
// (both its id), severity, failure domain and its own labels.
func (m *Monitor) ResultLabels() map[string]string {
	l := maps.Clone(m.Labels)
	if l == nil {
		l = map[string]string{}
	}
	l["service"], l["monitor"], l["severity"] = m.ID, m.ID, m.Severity
	if m.Probes() {
		l["module"] = ModuleName(m.ID)
	}
	if m.FailureDomain != "" {
		l["failure_domain"] = m.FailureDomain
	}
	return l
}

// Group is the monitor's target group.
func (m *Monitor) Group() targets.Group {
	g := targets.Group{Targets: []string{m.Target}, Labels: m.ResultLabels(), Machine: m.Machine,
		IntervalSeconds: float64(m.Interval)}
	if m.RetryInterval > 0 && m.RetryInterval != m.Interval {
		g.RetryIntervalSeconds = float64(m.RetryInterval)
	}
	return g
}

func (m *Monitor) ipConfig() probe.IPConfig {
	no := false
	switch m.IPVersion {
	case "ip4", "ip6":
		return probe.IPConfig{PreferredIPProtocol: m.IPVersion, IPProtocolFallback: &no}
	}
	return probe.IPConfig{PreferredIPProtocol: "ip4"}
}

// orZero is what p points to, or the zero value.
func orZero[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// serviceTLS is a service module's TLS: on with tls, the certificate unchecked with ignore.
func serviceTLS(tls, ignore bool) probe.ServiceTLS {
	t := probe.ServiceTLS{TLS: tls}
	if ignore {
		t.TLSConfig = &probe.TLSConfig{InsecureSkipVerify: true}
	}
	return t
}

func sqlModule(ip probe.IPConfig, s *SQL) probe.SQLModule {
	q := orZero(s)
	return probe.SQLModule{IPConfig: ip, ServiceTLS: serviceTLS(q.TLS, q.IgnoreTLS), Username: q.Username, Database: q.Database,
		PasswordFile: q.PasswordFile, Query: q.Query, Expect: q.Expected}
}

// Module is the probe module that checks the monitor, checked as a module file's are. A docker monitor
// that names a Docker host has none without the hosts: Known.Compile gives it.
func (m *Monitor) Module() (*probe.Module, error) { return m.moduleWith(nil) }

// moduleWith is Module, with the Docker hosts a docker monitor may name.
func (m *Monitor) moduleWith(dockerHosts map[string]probe.DockerModule) (*probe.Module, error) {
	mod := &probe.Module{Prober: m.Type, Timeout: probe.Duration(time.Duration(m.Timeout) * time.Second)}
	ip := m.ipConfig()
	switch m.Type {
	case TypeHTTP:
		h := m.HTTP
		if h == nil {
			h = &HTTP{}
		}
		hm := probe.HTTPModule{IPConfig: ip, Method: h.Method, Headers: maps.Clone(h.Headers), Body: h.Body,
			FailIfNotSSL: h.RequireTLS, BearerTokenFile: h.BearerTokenFile}
		for _, s := range h.Accepted {
			lo, hi, _ := statusRange(s)
			for c := lo; c <= hi; c++ {
				if !slices.Contains(hm.ValidStatusCodes, c) {
					hm.ValidStatusCodes = append(hm.ValidStatusCodes, c)
				}
			}
		}
		slices.Sort(hm.ValidStatusCodes)
		if h.Keyword != "" {
			re := h.Keyword
			if !h.KeywordRegex {
				re = regexp.QuoteMeta(re)
			}
			if h.KeywordAbsent {
				hm.FailIfBodyMatchesRegexp = []string{re}
			} else {
				hm.FailIfBodyNotMatchesRegexp = []string{re}
			}
		}
		if q := h.JSONQuery; q != nil {
			hm.JSONQuery = &probe.JSONQuery{Path: q.Path, Operator: q.Operator, Value: q.Value}
		}
		if a := h.BasicAuth; a != nil {
			hm.BasicAuth = &probe.BasicAuth{Username: a.Username, PasswordFile: a.PasswordFile}
		}
		if h.IgnoreTLS {
			hm.TLSConfig = &probe.TLSConfig{InsecureSkipVerify: true}
		}
		h.fifth(&hm)
		if r := h.MaxRedirects; r != nil {
			switch {
			case *r == 0:
				no := false
				hm.FollowRedirects = &no
			case *r != 10:
				hm.MaxRedirects = *r
			}
		}
		mod.HTTP = hm
	case TypeTCP:
		t := m.TCP
		if t == nil {
			t = &TCP{}
		}
		tm := probe.TCPModule{IPConfig: ip, TLS: t.TLS}
		for _, l := range t.QueryResponse {
			tm.QueryResponse = append(tm.QueryResponse, probe.QueryResponse{Expect: l.Expect, Send: l.Send})
		}
		if t.IgnoreTLS {
			tm.TLSConfig = &probe.TLSConfig{InsecureSkipVerify: true}
		}
		mod.TCP = tm
	case TypePing:
		mod.Prober = "icmp"
		mod.ICMP = probe.ICMPModule{IPConfig: ip}
		if m.Ping != nil && m.Ping.Packets > 1 {
			mod.ICMP.Packets = m.Ping.Packets
		}
	case TypeDNS:
		d := m.DNS
		if d == nil {
			d = &DNS{}
		}
		rt := d.RecordType
		if rt == "" {
			rt = "A"
		}
		mod.DNS = probe.DNSModule{Server: d.Resolver, QueryType: rt, Expect: slices.Clone(d.Expected)}
	case TypeRegistry:
		r := m.Registry
		if r == nil {
			r = &Registry{}
		}
		mod.Registry = probe.RegistryModule{IPConfig: ip, Repository: r.Repository, Reference: r.Reference, Username: r.Username, PasswordFile: r.PasswordFile}
	case TypeGit:
		g := m.Git
		if g == nil {
			g = &Git{}
		}
		mod.Git = probe.GitModule{IPConfig: ip, Username: g.Username, PasswordFile: g.PasswordFile}
	case TypeRDAP:
		mod.RDAP = probe.RDAPModule{IPConfig: ip}
		if m.RDAP != nil {
			mod.RDAP.Server = m.RDAP.Server
		}
	case TypePostgres:
		mod.Postgres = sqlModule(ip, m.Postgres)
	case TypeMySQL:
		mod.MySQL = sqlModule(ip, m.MySQL)
	case TypeMongoDB:
		d := orZero(m.MongoDB)
		mod.MongoDB = probe.MongoDBModule{IPConfig: ip, ServiceTLS: serviceTLS(d.TLS, d.IgnoreTLS), RequirePrimary: d.RequirePrimary,
			Username: d.Username, PasswordFile: d.PasswordFile, AuthSource: d.AuthSource, Database: d.Database, Command: d.Command}
		if q := d.JSONQuery; q != nil {
			mod.MongoDB.JSONQuery = &probe.JSONQuery{Path: q.Path, Operator: q.Operator, Value: q.Value}
		}
	case TypeRedis:
		l := orZero(m.Redis)
		mod.Redis = probe.RedisModule{IPConfig: ip, ServiceTLS: serviceTLS(l.TLS, l.IgnoreTLS), Username: l.Username, PasswordFile: l.PasswordFile}
	case TypeMQTT:
		l := orZero(m.MQTT)
		mod.MQTT = probe.MQTTModule{IPConfig: ip, ServiceTLS: serviceTLS(l.TLS, l.IgnoreTLS), Username: l.Username, PasswordFile: l.PasswordFile,
			Topic: l.Topic, Keyword: l.Keyword}
		if q := l.JSONQuery; q != nil {
			mod.MQTT.JSONQuery = &probe.JSONQuery{Path: q.Path, Operator: q.Operator, Value: q.Value}
		}
	case TypeSMTP:
		s := orZero(m.SMTP)
		mod.SMTP = probe.SMTPModule{IPConfig: ip, ServiceTLS: serviceTLS(s.TLS, s.IgnoreTLS), StartTLS: s.StartTLS}
	case TypeGRPC:
		g := orZero(m.GRPC)
		mod.GRPC = probe.GRPCModule{IPConfig: ip, ServiceTLS: serviceTLS(!g.Plaintext, g.IgnoreTLS), Service: g.Service,
			Metadata: maps.Clone(g.Metadata)}
	case TypeDocker:
		if err := m.dockerModule(mod, ip, dockerHosts); err != nil {
			return nil, err
		}
	case TypeBrowser:
		m.browserModule(mod)
	case TypeTailscale:
		// nothing more: the target names the node, and each probe's host its Tailscale
	default:
		if !m.moduleFifth(mod, ip) {
			return nil, fmt.Errorf("a %s monitor is not probed", m.Type)
		}
	}
	if err := mod.Check(); err != nil {
		return nil, err
	}
	if err := probe.CheckSecretFiles(&probe.Modules{Modules: map[string]*probe.Module{ModuleName(m.ID): mod}}); err != nil {
		return nil, err
	}
	return mod, nil
}
