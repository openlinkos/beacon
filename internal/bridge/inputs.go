package bridge

import (
	"context"

	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/store"
)

// What people are told of input requests (package api, inputs.go): the alert chat, and by email the person
// who is asked. The addresses and the wishes of the call are not told, only who asks and where to look; and of what
// is about a person's own vault the chat is not told why.

// InputURL is the console's page of an input request.
func (b *Bridge) InputURL(id string) string { return b.apiURL("/workspace/inputs/" + id) }

// InputAsked tells the chat that who asks for a value, and the person asked by email, when they have a
// confirmed address and a mail server is set.
func (b *Bridge) InputAsked(ctx context.Context, who Actor, r store.InputRequest) {
	if r.Vault != "" {
		b.echo(ctx, b.t("%s asks for a value for a personal vault to be filled in via %s", who.Name, b.viaName(who.Via)))
	} else {
		b.echo(ctx, b.t("%s asks for a value to be filled in via %s: %s", who.Name, b.viaName(who.Via), chatSafe(r.Reason)))
	}
	a, ok := b.d.Store.Account(r.To)
	if !ok || !b.Mailer().Enabled() {
		return
	}
	if err := b.Mailer().InputAsked(a, mail.InputRequest{By: b.d.Store.CalledFully(r.AskerName), Reason: r.Reason, URL: b.InputURL(r.ID), Expires: r.Expires}); err != nil {
		b.d.Log.Warn("a person was not told of an input request by email", "user", r.To, "err", err)
	}
}

// InputAnswered tells the chat that a person filled in or declined what an agent asked for.
func (b *Bridge) InputAnswered(ctx context.Context, who Actor, r store.InputRequest) {
	if r.State == store.InputDeclined {
		b.echo(ctx, b.t("%s declined the input request of %s via %s", who.Name, r.AskerName, b.viaName(who.Via)))
		return
	}
	b.echo(ctx, b.t("%s filled in the input request of %s via %s", who.Name, r.AskerName, b.viaName(who.Via)))
}
