package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/openlinkos/beacon/internal/kv"
)

// An agent's display name is for people to read, as a person's is. Its name (Agent.Name) is what it signs in
// with and what every record, filter and check goes by: records keep "person / agent" (Principal.Name), and the
// display name stands in it only where somebody reads it (Called), so that a new one holds for old records too.

var (
	// ErrBadAgentDisplayName is a display name that people could not read as it is.
	ErrBadAgentDisplayName = errors.New("the display name is at most 64 characters, without control or invisible characters, and without a slash between spaces")
	// ErrDisplayNameTaken means another agent of the same person goes by the display name.
	ErrDisplayNameTaken = errors.New("the display name is taken")
)

// cleanAgentDisplayName is cleanDisplayName for the agent called agent: none when it is empty or that name.
// What nobody sees is refused in it, since it would make two names that look the same, and so is what stands
// between a person and an agent.
func cleanAgentDisplayName(name, agent string) (string, error) {
	name, err := cleanDisplayName(name, agent)
	if err != nil || strings.Contains(readAs(name), " / ") || strings.ContainsFunc(name, func(r rune) bool {
		return unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Other_Default_Ignorable_Code_Point)
	}) {
		return "", ErrBadAgentDisplayName
	}
	if name == agent {
		return "", nil
	}
	return name, nil
}

// readAs is a name as people tell it from another: whatever its case, its spaces and how an emoji is drawn.
func readAs(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Variation_Selector, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, name)
	return strings.Join(strings.Fields(name), " ")
}

// checkCalled refuses an agent that people would take for another of the same person: by its display name, which
// is no other's name or display name, or by its name, which is no other's display name.
func checkCalled(tx kv.Tx, a Agent) error {
	name, shown := readAs(a.Name), readAs(a.DisplayName)
	var err error
	tx.Range(bucketAgents, kv.Range{}, func(_, v []byte) bool {
		var x Agent
		if json.Unmarshal(v, &x) != nil || x.Owner != a.Owner || x.Name == a.Name {
			return true
		}
		switch {
		case shown != "" && (shown == readAs(x.Name) || shown == readAs(x.DisplayName)):
			err = fmt.Errorf("%w: %s's agent %s goes by it", ErrDisplayNameTaken, a.Owner, x.Name)
		case x.DisplayName != "" && name == readAs(x.DisplayName):
			err = fmt.Errorf("%w: it is the display name of %s's agent %s", ErrExists, a.Owner, x.Name)
		}
		return err == nil
	})
	return err
}

// Called is an actor of a record (Principal.Name) as people read it: "person / agent" with the agent's display
// name, where it has one. Anybody else, and an agent that is gone, stays as the record has it.
func (s *Store) Called(actor string) string {
	if a, ok := s.displayed(actor); ok {
		return a.Owner + " / " + a.DisplayName
	}
	return actor
}

// CalledFully is Called with the agent's name behind its display name, for where a person decides something on
// who it is.
func (s *Store) CalledFully(actor string) string {
	if a, ok := s.displayed(actor); ok {
		return a.Owner + " / " + a.DisplayName + " (" + a.Name + ")"
	}
	return actor
}

// displayed is the agent an actor of a record names, when it has a display name.
func (s *Store) displayed(actor string) (Agent, bool) {
	person, name, ok := strings.Cut(actor, " / ")
	if !ok {
		return Agent{}, false
	}
	a, ok := s.Agent(name)
	return a, ok && a.Owner == person && a.DisplayName != ""
}

var actorRe = regexp.MustCompile(`[a-z0-9][a-z0-9._-]{1,31} / [a-z0-9][a-z0-9._-]{1,39}`)

// CalledIn is a text for people with each actor in it as Called gives it: what the chat is told is written with
// the names records have, and goes through this on its way out.
func (s *Store) CalledIn(text string) string {
	return actorRe.ReplaceAllStringFunc(text, func(found string) string {
		for actor := found; strings.Contains(actor, " / "); actor = actor[:len(actor)-1] {
			if a, ok := s.displayed(actor); ok {
				return a.Owner + " / " + a.DisplayName + found[len(actor):]
			}
			if !strings.ContainsAny(actor[len(actor)-1:], "._-") { // else the end of a sentence, perhaps
				break
			}
		}
		return found
	})
}
