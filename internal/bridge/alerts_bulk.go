package bridge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// Acknowledging or silencing several alerts at once, for REST, MCP and the console: each as it is done alone,
// with its own entry in the audit log and its own card, and one message in the chat for all. What cannot be
// done, or would change what another person decided, is left out, and the answer says which and why.

const (
	maxAlertsAtOnce = 100
	maxTitlesSaid   = 20 // in the chat's message, before the number of the others
)

// AlertResult is what came of one of several alerts: done, or left out for a reason (Code is its stable
// code). By is who has it already, or who silenced it.
type AlertResult struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
	OK    bool   `json:"ok"`
	Code  string `json:"code,omitempty"`
	By    string `json:"by,omitempty"`
	Error string `json:"error,omitempty"`
}

// AckAlerts acknowledges the firing alert groups of ids. One that somebody has is left as it is: taking over is
// for one alert at a time. A token's acknowledgement holds none, except to another token.
func (b *Bridge) AckAlerts(ctx context.Context, ids []string, who Actor, note string) ([]AlertResult, error) {
	return b.each(ctx, ids, who, func(ctx context.Context, g *store.Group) (string, string, error) {
		if a := g.Ack; a.StopsEscalation() || a != nil && !pausesPeople(who) {
			return "alert.acknowledged", a.By, fmt.Errorf("%s has it already", a.By)
		}
		_, err := b.AckWith(ctx, g.ID, who, note, AckOptions{Expected: ackVersion(g)})
		return "", "", err
	}, func(n int) string {
		if !pausesPeople(who) {
			return b.t("%s acknowledged %d alerts via %s (people still notified)", who.Name, n, b.viaName(who.Via))
		}
		return b.t("%s acknowledged %d alerts via %s", who.Name, n, b.viaName(who.Via))
	}, noteSuffix(b, strings.TrimSpace(note)))
}

// SilenceAlerts silences the firing alert groups of ids for d, or until each resolves (UntilResolved). One that
// is silenced for longer keeps that silence, and one that is silenced at all when who is a token.
func (b *Bridge) SilenceAlerts(ctx context.Context, ids []string, d time.Duration, who Actor, comment string) ([]AlertResult, error) {
	return b.each(ctx, ids, who, func(ctx context.Context, g *store.Group) (string, string, error) {
		if s := g.Silence; s.Pauses(b.now()) && (!pausesPeople(who) || s.Until.After(b.now().Add(d))) {
			until := s.Until.UTC().Format(time.RFC3339)
			if s.UntilResolved {
				until = "it resolves"
			}
			return "alert.silenced", s.By, fmt.Errorf("%s silenced it until %s", s.By, until)
		}
		_, err := b.Silence(ctx, g.ID, d, who, comment)
		return "", "", err
	}, func(n int) string {
		if d == UntilResolved {
			return b.t("%s silenced %d alerts until resolved via %s: %s", who.Name, n, b.viaName(who.Via), strings.TrimSpace(comment))
		}
		return b.t("%s silenced %d alerts for %s via %s: %s", who.Name, n, b.dur(d), b.viaName(who.Via), strings.TrimSpace(comment))
	}, "")
}

// each does one thing to every firing alert group of ids, in their order, and tells the chat once: what one
// alert's message would be when only one was done, else said with the titles, and after.
func (b *Bridge) each(ctx context.Context, ids []string, who Actor, do func(context.Context, *store.Group) (code, by string, err error), said func(n int) string, after string) ([]AlertResult, error) {
	if len(ids) == 0 || len(ids) > maxAlertsAtOnce {
		return nil, fmt.Errorf("%w: name 1 to %d alerts", ErrBadInput, maxAlertsAtOnce)
	}
	var echoes []string
	quiet := context.WithValue(ctx, echoesKey{}, &echoes)
	out := make([]AlertResult, 0, len(ids))
	var titles []string
	for i, id := range ids {
		if slices.Contains(ids[:i], id) {
			continue
		}
		r := AlertResult{ID: id}
		g, ok := b.d.Store.Group(id)
		err := error(nil)
		switch {
		case !ok:
			err = ErrNotFound
		case !g.Firing():
			err = ErrNotFiring
		default:
			r.Code, r.By, err = do(quiet, &g)
		}
		if ok {
			r.Title = cleanLine(b.titleIn(who.Lang, &g))
		}
		switch {
		case err == nil:
			r.OK, titles = true, append(titles, cleanLine(b.title(&g)))
		case errors.Is(err, ErrBadInput): // the same for each of them, before anything was done
			return nil, err
		default:
			r.By, r.Error = cleanLine(r.By), cleanLine(err.Error())
			if r.Code == "" {
				r.Code = alertCode(err)
			}
		}
		out = append(out, r)
	}
	switch n := len(titles); {
	case n == 1 && len(echoes) == 1:
		b.echo(ctx, echoes[0])
	case n > 0:
		text := said(n)
		for _, title := range titles[:min(n, maxTitlesSaid)] {
			text += "\n· " + title
		}
		if n > maxTitlesSaid {
			text += "\n" + b.t("and %d more", n-maxTitlesSaid)
		}
		b.echo(ctx, text+after)
	}
	return out, nil
}

// echoesKey is where the messages for the chat are kept while several alerts are handled at once (echo).
type echoesKey struct{}

// alertCode is the stable code of what an operation on an alert refuses.
func alertCode(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return "alert.not_found"
	case errors.Is(err, ErrNotFiring):
		return "alert.not_firing"
	case errors.Is(err, ErrAckChanged):
		return "alert.ack_changed"
	}
	return "upstream"
}
