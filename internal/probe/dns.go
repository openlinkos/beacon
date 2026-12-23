package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
)

// ---- dns

// dns resolves the target name for the module's record type, with the module's server or the probe's
// resolver, and checks the answers against Expect.
func (p *Prober) dns(ctx context.Context, m DNSModule, name string) Result {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, "/?#@ ") {
		return fail(ReasonConfig, fmt.Errorf("%q is not a name to resolve", name))
	}
	res := p.Resolver
	if res == nil {
		res = net.DefaultResolver
	}
	server := m.Server
	if server != "" {
		if _, _, err := net.SplitHostPort(server); err != nil {
			server = net.JoinHostPort(strings.Trim(server, "[]"), "53")
		}
		res = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, server)
		}}
	}
	var answers []string
	var err error
	if _, raw := rawTypes[m.QueryType]; raw {
		answers, err = rawLookup(ctx, server, m.QueryType, name)
	} else {
		answers, err = lookup(ctx, res, m.QueryType, absolute(m.QueryType, name))
	}
	if err != nil {
		var de *net.DNSError
		if ctx.Err() != nil || errors.As(err, &de) && de.IsTimeout {
			return fail(ReasonTimeout, err)
		}
		return fail(ReasonDNS, err)
	}
	r := Result{Samples: []Sample{{Name: "probe_dns_answer_rrs", Help: "Answers to the DNS query", Value: float64(len(answers))}}}
	if len(answers) == 0 {
		r.Reason, r.Detail = ReasonDNSAnswer, "no "+m.QueryType+" record"
		return r
	}
	if len(m.Expect) > 0 && !slices.ContainsFunc(answers, func(a string) bool {
		return slices.ContainsFunc(m.Expect, func(e string) bool { return sameAnswer(a, e) })
	}) {
		seen := records(m.QueryType, answers)
		slices.Sort(seen) // a name with several addresses gives them in another order each time
		r.Seen = clipSeen(strings.Join(seen, ", "))
		shown := strings.Join(answers, ", ")
		if len(shown) > 200 {
			shown = shown[:200] + "…"
		}
		r.Reason, r.Detail = ReasonDNSAnswer, "answers "+shown+" hold none of "+strings.Join(m.Expect, ", ")
		return r
	}
	r.Success = true
	return r
}

// absolute is the name as the resolver is asked for it: ending in a dot, so that it never appends the
// probe's search domains (resolv.conf's search, or the host's own domain). Otherwise a name that does
// not exist is asked for again as name.<domain>, and passes when that one resolves. A PTR's target is
// an address, and an address is no name; both are asked for as written.
func absolute(qtype, name string) string {
	if qtype == "PTR" || strings.HasSuffix(name, ".") || net.ParseIP(name) != nil {
		return name
	}
	return name + "."
}

// records are the answers each once, in full: some types' come in the shorter forms an expectation may
// name as well (lookup, dnsRecord).
func records(qtype string, answers []string) []string {
	forms, full := 1, 0
	switch qtype {
	case "MX", "SRV":
		forms, full = 2, 1
	case "SOA":
		forms = 2
	case "CAA":
		forms = 3
	}
	var out []string
	for i := full; i < len(answers); i += forms {
		out = append(out, answers[i])
	}
	return out
}

func sameAnswer(a, b string) bool {
	return strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(a), "."), strings.TrimSuffix(strings.TrimSpace(b), "."))
}

// lookup asks the resolver for the records of one type, each as text.
func lookup(ctx context.Context, res *net.Resolver, qtype, name string) ([]string, error) {
	var out []string
	switch qtype {
	case "", "A", "AAAA":
		network := "ip4"
		if qtype == "AAAA" {
			network = "ip6"
		}
		ips, err := res.LookupIP(ctx, network, name)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			out = append(out, ip.String())
		}
	case "CNAME":
		c, err := res.LookupCNAME(ctx, name)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	case "MX":
		mx, err := res.LookupMX(ctx, name)
		if err != nil {
			return nil, err
		}
		for _, r := range mx {
			out = append(out, r.Host, strconv.Itoa(int(r.Pref))+" "+r.Host)
		}
	case "NS":
		ns, err := res.LookupNS(ctx, name)
		if err != nil {
			return nil, err
		}
		for _, r := range ns {
			out = append(out, r.Host)
		}
	case "TXT":
		txt, err := res.LookupTXT(ctx, name)
		if err != nil {
			return nil, err
		}
		out = txt
	case "SRV":
		_, srv, err := res.LookupSRV(ctx, "", "", name)
		if err != nil {
			return nil, err
		}
		for _, r := range srv {
			out = append(out, r.Target, net.JoinHostPort(strings.TrimSuffix(r.Target, "."), strconv.Itoa(int(r.Port))))
		}
	case "PTR":
		names, err := res.LookupAddr(ctx, name)
		if err != nil {
			return nil, err
		}
		out = names
	default:
		return nil, fmt.Errorf("record type %s is not supported", qtype)
	}
	return out, nil
}
