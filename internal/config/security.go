package config

import (
	"errors"
	"fmt"
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/openlinkos/beacon/internal/store"
)

// Security is how people sign in: whether every person must use two-factor sign-in, how long a sign-in
// to the console lasts, and how long entering the password again unlocks sensitive actions. A new
// sign-in password has at least ten characters, is not the username and is not one of the commonest
// (store.CheckPassword); there are no settings for it.
type Security struct {
	// RequireTwoFactor asks every person without two-factor sign-in to set it up at their next sign-in,
	// and keeps anyone from turning it off.
	RequireTwoFactor bool `json:"require_two_factor"`
	// SessionLifetime is how long a console sign-in lasts: 1h to 30 days, 12h by default.
	SessionLifetime Duration `json:"session_lifetime"`
	// RecentSignIn is how long a sign-in, or entering the password again, counts as recent for
	// sensitive actions (changing two-factor sign-in, passkeys or an email
	// address, issuing a kubeconfig or a connection token): 1m to 12h, 10m
	// by default.
	RecentSignIn Duration `json:"recent_sign_in"`

	// What the detections over machines' security events leave out (package secevents). They stand here, which
	// only an owner changes: whoever can add an exception can hide a login.

	// TrustedSources are the addresses and CIDR ranges a login to a machine may come from besides Beacon's
	// own (ssh.source_addresses): UnexpectedLogin leaves them out, and LoginBruteForce does not count their
	// failures. At most 200.
	TrustedSources []string `json:"trusted_sources"`
	// IgnoreProcesses are processes SuspiciousProcess leaves out: a name (the process's, or of a shell's
	// parent), or, with a slash, a pattern for the executable's path as path.Match takes it, where one that
	// ends in a slash is everything under that directory. At most 200.
	IgnoreProcesses []string `json:"ignore_processes"`
	// AllowedPorts are the listening ports ListeningPortOpened leaves out, by machine, where * is every
	// machine: tcp/8080, udp/53, a range as tcp/8000-8100, or a port alone for both protocols. At most 200
	// machines, and 200 ports each.
	AllowedPorts map[string][]string `json:"allowed_ports"`
}

// EveryMachine, among security.allowed_ports, names the ports allowed on every machine.
const EveryMachine = "*"

const maxExceptions = 200

// PortRule is one of security.allowed_ports: the ports From to To of a protocol, or of both when it is empty.
type PortRule struct {
	Protocol string
	From, To int
}

// Allows reports whether the rule allows a port of a protocol.
func (r PortRule) Allows(protocol string, port int) bool {
	return (r.Protocol == "" || r.Protocol == protocol) && port >= r.From && port <= r.To
}

// ParsePortRule reads one of security.allowed_ports.
func ParsePortRule(s string) (PortRule, error) {
	var r PortRule
	ports := s
	if protocol, rest, ok := strings.Cut(s, "/"); ok {
		if protocol != "tcp" && protocol != "udp" {
			return r, fmt.Errorf("%q: the protocol is tcp or udp", s)
		}
		r.Protocol, ports = protocol, rest
	}
	from, to, ranged := strings.Cut(ports, "-")
	var err error
	if r.From, err = strconv.Atoi(from); err != nil || r.From < 1 || r.From > 65535 {
		return r, fmt.Errorf("%q is not a port such as tcp/8080, udp/53, tcp/8000-8100 or 8080", s)
	}
	r.To = r.From
	if ranged {
		if r.To, err = strconv.Atoi(to); err != nil || r.To < r.From || r.To > 65535 {
			return r, fmt.Errorf("%q is not a range of ports such as tcp/8000-8100", s)
		}
	}
	return r, nil
}

// ParseSource reads one of security.trusted_sources, or of ssh.source_addresses: an address or a CIDR range.
func ParseSource(s string) (netip.Prefix, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return netip.Prefix{}, fmt.Errorf("%q is not an address or a CIDR range such as 203.0.113.7 or 198.51.100.0/24", s)
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

func cloneAllowedPorts(m map[string][]string) map[string][]string {
	if m == nil {
		return nil
	}
	out := make(map[string][]string, len(m))
	for k, v := range m {
		out[k] = slices.Clone(v)
	}
	return out
}

func (s *Security) defaults() {
	if s.TrustedSources == nil {
		s.TrustedSources = []string{}
	}
	if s.IgnoreProcesses == nil {
		s.IgnoreProcesses = []string{}
	}
	if s.AllowedPorts == nil {
		s.AllowedPorts = map[string][]string{}
	}
	if s.SessionLifetime == 0 {
		s.SessionLifetime = Duration(12 * time.Hour)
	}
	if s.RecentSignIn == 0 {
		s.RecentSignIn = Duration(10 * time.Minute)
	}
}

func (s Security) validate() []error {
	var errs []error
	if d := s.SessionLifetime.D(); d < time.Hour || d > 30*24*time.Hour {
		errs = append(errs, errors.New("security.session_lifetime must be between 1h and 30 days (720h)"))
	}
	if d := s.RecentSignIn.D(); d < time.Minute || d > 12*time.Hour {
		errs = append(errs, errors.New("security.recent_sign_in must be between 1m and 12h"))
	}
	if len(s.TrustedSources) > maxExceptions || len(s.IgnoreProcesses) > maxExceptions || len(s.AllowedPorts) > maxExceptions {
		errs = append(errs, fmt.Errorf("security: trusted_sources, ignore_processes and allowed_ports take at most %d entries each", maxExceptions))
	}
	for _, source := range s.TrustedSources {
		if p, err := ParseSource(source); err != nil {
			errs = append(errs, fmt.Errorf("security.trusted_sources: %w", err))
		} else if p.Bits() == 0 {
			errs = append(errs, fmt.Errorf("security.trusted_sources: %q is every address; switch UnexpectedLogin off with own_alerts_off instead", source))
		}
	}
	for _, name := range s.IgnoreProcesses {
		_, err := path.Match(name, "")
		if name == "" || len(name) > 200 || name != strings.TrimSpace(name) || err != nil ||
			strings.ContainsFunc(name, unicode.IsControl) {
			errs = append(errs, fmt.Errorf("security.ignore_processes: %q is not a process name or a pattern for an executable's path", name))
		}
	}
	for machine, ports := range s.AllowedPorts {
		if machine != EveryMachine && !store.MachineName.MatchString(machine) {
			errs = append(errs, fmt.Errorf("security.allowed_ports: %q is not a machine's name, nor * for every machine", machine))
		}
		if len(ports) > maxExceptions {
			errs = append(errs, fmt.Errorf("security.allowed_ports.%s takes at most %d ports; use a range", machine, maxExceptions))
		}
		for _, port := range ports {
			if _, err := ParsePortRule(port); err != nil {
				errs = append(errs, fmt.Errorf("security.allowed_ports.%s: %w", machine, err))
			}
		}
	}
	return errs
}
