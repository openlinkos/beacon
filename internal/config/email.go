package config

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/store"
)

// Email is the system mailer (package mail), Settings › Email: the mail server Beacon sends its own
// email through (invitations, password reset links, the links that confirm addresses, security notices)
// and who that email comes from. The server's password is the secret email_password. Without a host
// Beacon sends no email.
type Email struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"` // starttls, tls or none
	Username string `json:"username"`
	From     string `json:"from"`      // the sender's address
	FromName string `json:"from_name"` // the sender's name; none: branding.title
}

// Email security choices.
var emailSecurities = []string{"starttls", "tls", "none"}

// On reports whether a mail server and a sender are set.
func (e Email) On() bool { return e.Host != "" && e.From != "" }

func (e *Email) defaults() {
	if e.Port == 0 {
		e.Port = 587
	}
	if e.Security == "" {
		e.Security = "starttls"
	}
}

func oneLine(s string, most int) bool {
	return utf8.RuneCountInString(s) <= most && !strings.ContainsFunc(s, unicode.IsControl)
}

func (c *Config) validateEmail() []error {
	var errs []error
	bad := func(msg string) { errs = append(errs, errors.New(msg)) }
	e := c.Email
	if h := e.Host; h != "" {
		if _, err := netip.ParseAddr(h); err != nil && (len(h) > 253 || strings.ContainsAny(h, " /:@[]") || !oneLine(h, 253)) {
			bad("email.host is the mail server's host name or address, such as smtp.example.com, without a port")
		}
		if e.From == "" {
			bad("email.from is required with email.host: the address Beacon's email comes from")
		}
		if c.PublicURL == "" {
			bad("email.host needs public_url: the links Beacon sends by email point there")
		}
	}
	if e.Port < 1 || e.Port > 65535 {
		bad("email.port is 1 to 65535: 587 for STARTTLS, 465 for TLS")
	}
	if !slices.Contains(emailSecurities, e.Security) {
		bad("email.security is starttls, tls or none")
	}
	if !oneLine(e.Username, 256) {
		bad("email.username is one line of at most 256 characters")
	}
	if e.From != "" {
		if a, err := store.CleanEmail(e.From); err != nil || a != e.From {
			bad("email.from is one address such as beacon@example.com, without a name: the name is email.from_name")
		}
	}
	if !oneLine(e.FromName, 80) {
		bad("email.from_name is one line of at most 80 characters")
	}
	if c.Secrets.EmailPassword != "" && e.Username == "" {
		bad("email_password needs email.username: the mail server is signed in to with both")
	}
	return errs
}
