package config

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/store"
)

// forgetNames is the settings' store.NameKeeper: whoever is removed is no longer one of the vault's admins
// nor who reports a healing rule's runs, and whoever is made under a name used before starts as neither. The
// rules that run a job with the rights of an agent that is removed are nobody's and off, as a person's saved
// jobs are.
// The settings are saved before the transaction on the account, as they only take away: should that fail,
// nobody has more than they had. Settings that cannot be saved do not keep anyone from being removed, but
// nobody is made under a name they still give rights to.
func (m *Manager) forgetNames(names []store.Name, made bool) (store.NameWork, error) {
	err := m.takeOut(names)
	if err != nil && !made {
		slog.Error("the settings still name someone who is removed", "names", names, "err", err)
		err = nil
	}
	return store.NameWork{}, err
}

func (m *Manager) takeOut(names []store.Name) error {
	var admins, agents, words []string
	for _, n := range names {
		switch n.Kind {
		case store.NamePerson:
			admins = append(admins, n.Name)
		case store.NameGroup:
			admins = append(admins, "group:"+n.Name)
		case store.NameAgent:
			agents = append(agents, "agent:"+n.Name)
		}
		words = append(words, n.Name)
	}
	var err error
	for range 3 {
		m.mu.RLock()
		next, version := m.raw, m.version
		m.mu.RUnlock()
		named := func(list []string) func(string) bool {
			return func(s string) bool { return slices.Contains(list, s) }
		}
		reports := func(a Agent) bool { return slices.Contains(agents, a.Reporter) }
		saved := func(a Agent) bool { return slices.Contains(agents, a.SavedBy) }
		if !slices.ContainsFunc(next.Credentials.Admins, named(admins)) && !slices.ContainsFunc(next.Agents, reports) && !slices.ContainsFunc(next.Agents, saved) {
			return nil
		}
		next.Credentials.Admins = slices.DeleteFunc(slices.Clone(next.Credentials.Admins), named(admins))
		next.Agents = slices.Clone(next.Agents)
		for i := range next.Agents {
			if reports(next.Agents[i]) {
				next.Agents[i].Reporter = ""
			}
		}
		_, _, err = m.Update(context.Background(), "beacon", "system", SettingsInput{IfVersion: version, Settings: &next, gone: agents,
			Note: "no longer names " + strings.Join(words, ", ")})
		if !errors.Is(err, ErrSettingsConflict) {
			return err
		}
	}
	return err
}
