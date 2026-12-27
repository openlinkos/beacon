package api

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// The secrets of notification channels and of the settings may come from items of the vault (vault.LinkPlace). A
// request that saves them says which in vault_secrets, by the secret's name, beside the typed ones in secrets, and is
// answered with links. A secret a link gave is let go of by the change that types it, sends it elsewhere or removes it,
// of which the vault is told afterwards.

// SettingPlace is the settings' secrets as places of the vault, for vault.Service.RegisterPlace(config.LinkKind, …).
func SettingPlace(m *config.Manager) vault.LinkPlace { return settingPlace{m.LinkPlace()} }

type settingPlace struct{ config.LinkPlace }

// MayChange asks what the routes of the settings ask (maySettings), of a section that has the secret.
func (l settingPlace) MayChange(p store.Principal, id string) error {
	if _, err := l.Describe(id); errors.Is(err, vault.ErrNoPlace) || !p.Has("config:write") && !p.Has("accounts:write") {
		return vault.ErrNoPlace
	}
	for _, sec := range SettingsSections {
		if slices.Contains(sec.secrets, config.SecretSection(id)) && maySettings(p, sec.monitoring) {
			return nil
		}
	}
	return vault.ErrDenied
}

// savesLinked saves with the values of the items that links names, by the names it has for them: each link is made
// around the save, in the order of the places, so that all of it is stored or nothing is. The first error is the save's
// own, for whoever words those of its route, and the second the vault's.
func (s *Server) savesLinked(ctx context.Context, p store.Principal, via string, at vault.LinkPlace, links map[string]vault.LinkInput,
	save func(ctx context.Context, values map[string]vault.LinkValue) error) (refused, unlinked error) {
	names := slices.SortedFunc(maps.Keys(links), func(a, b string) int { return strings.Compare(links[a].Place, links[b].Place) })
	values := map[string]vault.LinkValue{}
	var link func(ctx context.Context, n int) error
	link = func(ctx context.Context, n int) error {
		if n == len(names) {
			refused = save(ctx, values)
			return refused
		}
		in := links[names[n]]
		_, err := s.Vault.Link(ctx, p, via, in, func(ctx context.Context, v vault.LinkValue) (vault.At, error) {
			values[names[n]] = v
			if err := link(ctx, n+1); err != nil {
				return vault.At{}, err
			}
			if store.Rehearsing(ctx) {
				return vault.At{}, nil
			}
			return at.Describe(in.Place)
		})
		return err
	}
	err := link(ctx, 0)
	if refused != nil && errors.Is(err, refused) && !errors.Is(err, vault.ErrPlaceMoved) {
		return err, nil
	}
	return nil, err // the save's too, when it held a value of an item: the vault says no more then
}

// unlinks tells the vault that places of a kind may have let go of their links, once what changed them is stored: those
// that had one, but for those linked anew.
func (s *Server) unlinks(ctx context.Context, p store.Principal, via, kind string, had []string, links map[string]vault.LinkInput) {
	for _, id := range had {
		if !slices.ContainsFunc(slices.Collect(maps.Values(links)), func(l vault.LinkInput) bool { return l.Place == id }) {
			s.Vault.LinkEnded(ctx, p, via, kind, id)
		}
	}
}

// channelLinks adds to channels the links of their secrets, as p sees them.
func (s *Server) channelLinks(p store.Principal, views ...*channels.View) {
	all := s.Vault.PlaceLinks(p, channels.LinkKind)
	for id, l := range all {
		channel, secret, _ := strings.Cut(id, "/")
		for _, v := range views {
			if v.ID != channel {
				continue
			}
			if v.Links == nil {
				v.Links = map[string]vault.LinkView{}
			}
			v.Links[secret] = l
		}
	}
}

// settingLinks are the links of the secrets of a section, as p sees them.
func (s *Server) settingLinks(p store.Principal, sec settingsSection) map[string]vault.LinkView {
	out := s.Vault.PlaceLinks(p, config.LinkKind)
	maps.DeleteFunc(out, func(id string, _ vault.LinkView) bool { return !slices.Contains(sec.secrets, config.SecretSection(id)) })
	return out
}

// destinations are where the secrets of a section go that an item may give.
func (s *Server) destinations(sec settingsSection) map[string]string {
	out := s.Settings.Destinations()
	maps.DeleteFunc(out, func(id, _ string) bool { return !slices.Contains(sec.secrets, config.SecretSection(id)) })
	return out
}

// sectionsOf are the secrets of the settings that places are part of.
func sectionsOf(links map[string]vault.FromItem) (out []string) {
	for id := range links {
		out = append(out, config.SecretSection(id))
	}
	return out
}

// saveChannel saves a channel with what its form says, and answers with it.
func (s *Server) saveChannel(w http.ResponseWriter, r *http.Request, p store.Principal, who channels.Actor, in channels.Input, existing bool) {
	links, err := s.Channels.LinkInputs(&in, existing)
	if err != nil {
		s.channelError(w, err)
		return
	}
	had := s.Channels.Linked(in.ID)
	var v channels.View
	var notApplied error // it is saved all the same, and so linked
	err, unlinked := s.savesLinked(r.Context(), p, who.Via, s.Channels.LinkPlace(), links, func(ctx context.Context, values map[string]vault.LinkValue) (err error) {
		in.Linked = values
		if v, err = s.Channels.Save(ctx, who, in, existing); errors.Is(err, channels.ErrNotApplied) {
			err, notApplied = nil, err
		}
		return err
	})
	if err != nil {
		s.channelError(w, err)
		return
	}
	if unlinked != nil {
		vaultError(w, unlinked)
		return
	}
	s.unlinks(r.Context(), p, who.Via, channels.LinkKind, had, links)
	if notApplied != nil {
		s.channelError(w, notApplied)
		return
	}
	s.channelLinks(p, &v)
	code := http.StatusCreated
	if existing {
		code = http.StatusOK
	}
	writeJSON(w, code, v)
}
