package secrets

import (
	"net"
	"net/url"
	"strings"
)

// A kept secret that is sent somewhere (a password, a token, a header) goes only where it was saved to go: who
// may change an address must not have Beacon hand the secret beside it to a server of their own. A change of
// the destination, its host, its port or TLS turned off, gives the secret again; a path, a name or a stricter
// connection asks for nothing. A secret that only signs is never sent, and stays. The settings, the healing
// rules, the notification channels and the clusters go by this one rule.

// GiveAgain is what a change that would take a kept secret elsewhere is refused with: %s is what to give.
const GiveAgain = "the destination changed: give %s again, as a kept secret goes only where it was saved to go"

// SameDestination reports whether what goes to the web address was goes to the same server at now, by a
// connection no weaker. An empty now is a destination nothing goes to.
func SameDestination(was, now string) bool {
	if now == "" || was == now {
		return true
	}
	a, okA := serverOf(was)
	b, okB := serverOf(now)
	return okA && okB && a.host == b.host && a.port == b.port && (b.tls || !a.tls)
}

// ServerOf names the server a web address leads to, without the path, in which there may be a secret: "" for what is
// no web address. Two addresses with one name are one destination.
func ServerOf(address string) string {
	s, ok := serverOf(address)
	if !ok {
		return ""
	}
	scheme, usual := "http", "80"
	if s.tls {
		scheme, usual = "https", "443"
	}
	host := s.host
	if s.port != usual {
		host = net.JoinHostPort(host, s.port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + "://" + host
}

type server struct {
	host, port string
	tls        bool
}

// serverOf is the server a web address leads to.
func serverOf(address string) (server, bool) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" {
		return server{}, false
	}
	s := server{host: strings.ToLower(u.Hostname()), port: u.Port(), tls: u.Scheme == "https"}
	switch {
	case s.port != "":
	case s.tls:
		s.port = "443"
	default:
		s.port = "80"
	}
	return s, true
}

// MailServer is where a mail password goes: Security is starttls, tls or none.
type MailServer struct{ Host, Port, Security string }

// Same is SameDestination for a mail server.
func (m MailServer) Same(now MailServer) bool {
	return now.Host == "" || strings.EqualFold(m.Host, now.Host) && m.Port == now.Port && (now.Security != "none" || m.Security == "none")
}
