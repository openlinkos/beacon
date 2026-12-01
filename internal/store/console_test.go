package store

import (
	"strings"
	"testing"
	"time"
)

func TestConsoleSessions(t *testing.T) {
	s, _ := open(t)
	defer func() { _ = s.Close() }()
	now := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	code, _, err := s.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	alice, err := s.Join(code, "alice", "Alice", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}

	id, cs, err := s.CreateAccountSession(alice, 12*time.Hour, SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	if len(id) < 40 || cs.User != "alice" || !cs.Expires.Equal(now.Add(12*time.Hour)) || len(cs.CSRF) < 40 {
		t.Fatalf("session %q %+v", id, cs)
	}
	if strings.Contains(cs.Hash, id) || cs.Hash == id {
		t.Error("the session's id is stored as it is")
	}
	got, err := s.ConsoleSessionByID(id)
	if err != nil || got.CSRF != cs.CSRF {
		t.Fatalf("lookup: %v %+v", err, got)
	}
	if _, err := s.ConsoleSessionByID(id + "x"); err == nil {
		t.Error("a wrong id finds a session")
	}
	if _, err := s.ConsoleSessionByID(""); err == nil {
		t.Error("an empty id finds a session")
	}

	// a session ends after 12 hours
	s.now = func() time.Time { return now.Add(12 * time.Hour) }
	if _, err := s.ConsoleSessionByID(id); err == nil {
		t.Error("the session outlives its 12 hours")
	}
	s.now = func() time.Time { return now }

	// signing out ends one session; ending the account's ends every one
	id2, _, _ := s.CreateAccountSession(alice, 12*time.Hour, SessionInfo{})
	if err := s.DeleteConsoleSession(id2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConsoleSessionByID(id2); err == nil {
		t.Error("a deleted session lives on")
	}
	id3, _, _ := s.CreateAccountSession(alice, 12*time.Hour, SessionInfo{})
	if n := s.DeleteAccountSessions("alice", ""); n != 2 {
		t.Errorf("deleted %d of alice's sessions, want 2", n)
	}
	for _, x := range []string{id, id3} {
		if _, err := s.ConsoleSessionByID(x); err == nil {
			t.Error("a session of an ended account lives on")
		}
	}
}

func TestEachSession(t *testing.T) {
	s, _ := open(t)
	defer func() { _ = s.Close() }()
	for _, id := range []string{"20261101-000000-aaaaaa", "20261102-000000-bbbbbb", "20261103-000000-cccccc"} {
		if err := s.PutSession(SessionRecord{ID: id, Machine: "edge-1"}); err != nil {
			t.Fatal(err)
		}
	}
	var seen []string
	s.EachSession(func(r SessionRecord) bool {
		seen = append(seen, r.ID[:8])
		return len(seen) < 2
	})
	if strings.Join(seen, " ") != "20261103 20261102" {
		t.Errorf("walked %v", seen)
	}
}
