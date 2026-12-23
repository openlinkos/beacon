package main

import (
	"context"
	"strings"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/vault"
)

// mailSettings are the system mailer's settings from Beacon's: System settings › Email with its password, and
// what the messages say of this Beacon.
func mailSettings(c *config.Config) mail.Settings {
	e := c.Email
	return mail.Settings{
		Server:    mail.Server{Host: e.Host, Port: e.Port, Security: e.Security, Username: e.Username, Password: c.Secrets.EmailPassword},
		From:      e.From,
		FromName:  e.FromName,
		Lang:      language(c),
		Location:  c.Location,
		Title:     c.Branding.Name(),
		PublicURL: strings.TrimSuffix(c.PublicURL, "/"),
	}
}

// emergencyNotices tells the people of an emergency access of its steps by email: the grantor of a
// request, with where it came from; the contact of an approval; and both when the wait runs out, which no
// request of theirs did.
func emergencyNotices(m *mail.Service) func(context.Context, vault.EmergencyEvent) {
	return func(ctx context.Context, e vault.EmergencyEvent) {
		takeover := e.Level == vault.EmergencyTakeover
		quiet := mail.WithClient(ctx, mail.Client{}) // not where the other person, or whoever woke the vault, was
		switch e.Kind {
		case vault.EmergencyAsked:
			m.Notify(ctx, e.Grantor, mail.Notice{Kind: mail.NoticeEmergencyRequested, At: e.At, Name: e.Grantee, Takeover: takeover,
				WaitDays: e.WaitDays, GrantsAt: e.GrantsAt})
		case vault.EmergencyAllowed:
			m.Notify(quiet, e.Grantee, mail.Notice{Kind: mail.NoticeEmergencyApproved, At: e.At, Name: e.Grantor, Takeover: takeover})
		case vault.EmergencyLapsed:
			m.Notify(quiet, e.Grantee, mail.Notice{Kind: mail.NoticeEmergencyGranted, At: e.At, Name: e.Grantor, Takeover: takeover, WaitDays: e.WaitDays})
			m.Notify(quiet, e.Grantor, mail.Notice{Kind: mail.NoticeEmergencyLapsed, At: e.At, Name: e.Grantee, Takeover: takeover, WaitDays: e.WaitDays})
		}
	}
}
