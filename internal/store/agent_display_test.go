package store

import (
	"errors"
	"strings"
	"testing"
)

// shownAs makes an agent with a display name, or fails the test.
func shownAs(t *testing.T, s *Store, name, owner, display string) Agent {
	t.Helper()
	a, err := s.CreateAgent(Agent{Name: name, DisplayName: display, Owner: owner, Preset: "readonly"})
	if err != nil {
		t.Fatalf("%s (%q): %v", name, display, err)
	}
	return a
}

func rename(s *Store, name, display string) (Agent, error) {
	return s.UpdateAgent(name, func(a *Agent) error { a.DisplayName = display; return nil })
}

// TestAgentDisplayName: an agent's display name is any text people can read on one line, and a change of it is a new
// version of the agent, whose name stays.
func TestAgentDisplayName(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	bot := shownAs(t, s, "ops-bot", "alice", "")
	if bot.DisplayName != "" {
		t.Errorf("made without one: %q", bot.DisplayName)
	}
	for given, want := range map[string]string{
		"  Night watch ": "Night watch", "\u591c\u73ed\u5b88\u536b": "\u591c\u73ed\u5b88\u536b", "N\u00e4chtliche Wache": "N\u00e4chtliche Wache",
		strings.Repeat("\u591c", 64): strings.Repeat("\u591c", 64), "a/b": "a/b", "": "", " \t": "", "ops-bot": "",
	} {
		a, err := rename(s, "ops-bot", given)
		if err != nil || a.DisplayName != want || a.Name != "ops-bot" {
			t.Errorf("%q: %+v %v", given, a, err)
		}
	}
	for _, bad := range []string{
		strings.Repeat("x", 65), "two\nlines", "a\x00b", "bell\a", "bob / ops", "bob  /  ops", // of a person, it would say
		"right\u202eleft", "zero\u200bwidth", "line\u2028two", "filler\u3164", "tag\U000e0041", "\xff",
	} {
		if _, err := rename(s, "ops-bot", bad); !errors.Is(err, ErrBadAgentDisplayName) {
			t.Errorf("%q: %v", bad, err)
		}
		if _, err := s.CreateAgent(Agent{Name: "other", DisplayName: bad, Owner: "alice", Preset: "readonly"}); !errors.Is(err, ErrBadAgentDisplayName) {
			t.Errorf("an agent made with %q: %v", bad, err)
		}
	}
	before, err := rename(s, "ops-bot", "") // whichever of the names above came last
	if err != nil {
		t.Fatal(err)
	}
	if a, err := rename(s, "ops-bot", "Night watch"); err != nil || a.Version != before.Version+1 {
		t.Errorf("a new one is a new version: %d after %d, %v", a.Version, before.Version, err)
	}
	if a, err := rename(s, "ops-bot", " Night watch"); err != nil || a.Version != before.Version+1 {
		t.Errorf("the same one again is none: %d after %d, %v", a.Version, before.Version+1, err)
	}
}

// TestAgentDisplayNameIsItsOwn: no two agents of one person read alike, by either name; another person's are apart by
// that person's name.
func TestAgentDisplayNameIsItsOwn(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "operator")
	shownAs(t, s, "ops-bot", "alice", "Night watch")
	shownAs(t, s, "reader", "alice", "")
	shownAs(t, s, "bobs", "bob", "Night watch")
	shownAs(t, s, "bobs-2", "bob", "ops-bot") // which is alice's agent, and stands behind his name

	for _, taken := range []string{"Night watch", "night  WATCH", "ops-bot", "OPS-BOT", " ops-bot "} {
		if _, err := rename(s, "reader", taken); !errors.Is(err, ErrDisplayNameTaken) {
			t.Errorf("reader as %q: %v", taken, err)
		}
		if _, err := s.CreateAgent(Agent{Name: "third", DisplayName: taken, Owner: "alice", Preset: "readonly"}); !errors.Is(err, ErrDisplayNameTaken) {
			t.Errorf("a third agent as %q: %v", taken, err)
		}
	}
	if a, _ := s.Agent("reader"); a.DisplayName != "" || a.Version != 1 {
		t.Errorf("refused, and changed: %+v", a)
	}
	if _, err := rename(s, "ops-bot", "Watch"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAgent(Agent{Name: "watch", Owner: "alice", Preset: "readonly"}); !errors.Is(err, ErrExists) {
		t.Errorf("an agent whose name is another's display name: %v", err)
	}
	if _, err := rename(s, "reader", "Night watch"); err != nil {
		t.Errorf("one that is free again: %v", err)
	}
}

// TestCalled: an actor of a record reads with the agent's display name as it is now, wherever it stands in a text, and
// anybody else as the record has them.
func TestCalled(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "operator")
	shownAs(t, s, "ops-bot", "alice", "Night watch")
	shownAs(t, s, "ops-bot-2", "alice", "Day watch")
	shownAs(t, s, "plain", "bob", "")
	for actor, want := range map[string][2]string{
		"alice / ops-bot":   {"alice / Night watch", "alice / Night watch (ops-bot)"},
		"alice / ops-bot-2": {"alice / Day watch", "alice / Day watch (ops-bot-2)"},
		"bob / plain":       {"bob / plain", "bob / plain"},
		"bob / ops-bot":     {"bob / ops-bot", "bob / ops-bot"}, // another's: the record of one that is gone, or a name somebody made up
		"alice / gone":      {"alice / gone", "alice / gone"},
		"alice":             {"alice", "alice"},
		"ops-bot":           {"ops-bot", "ops-bot"},
		"token:ci":          {"token:ci", "token:ci"},
		"":                  {"", ""},
	} {
		if got := s.Called(actor); got != want[0] {
			t.Errorf("%q reads %q", actor, got)
		}
		if got := s.CalledFully(actor); got != want[1] {
			t.Errorf("%q in full reads %q", actor, got)
		}
	}
	for text, want := range map[string]string{
		"alice / ops-bot acknowledged \"db is down\" via MCP": "alice / Night watch acknowledged \"db is down\" via MCP",
		"bob took it over from alice / ops-bot.":              "bob took it over from alice / Night watch.",
		"alice / ops-bot, alice / ops-bot-2; bob / plain":     "alice / Night watch, alice / Day watch; bob / plain",
		"xalice / ops-bot and alice / ops-bot-20":             "xalice / ops-bot and alice / ops-bot-20",
		"/srv/alice/ops-bot":                                  "/srv/alice/ops-bot",
	} {
		if got := s.CalledIn(text); got != want {
			t.Errorf("%q reads %q", text, got)
		}
	}
	if _, err := rename(s, "ops-bot", ""); err != nil {
		t.Fatal(err)
	}
	if got := s.Called("alice / ops-bot"); got != "alice / ops-bot" {
		t.Errorf("without one: %q", got)
	}
}
