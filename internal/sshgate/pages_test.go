package sshgate

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

// TestReplayLinks checks that chat echoes direct readers to the session through their own sign-in.
func TestReplayLinks(t *testing.T) {
	t.Parallel()
	e := setup(t)
	zero := 0
	rec := store.SessionRecord{ID: "20261102-100000-abcdef-1", Agent: "claude-code", Via: "ssh", Machine: "box", Kind: "exec", Command: "uptime",
		Started: time.Now().Add(-time.Minute), Ended: time.Now(), Exit: &zero,
		Recording: "2026/11/02/20261102-100000-abcdef-1", RecordingState: store.EvidenceComplete}
	if err := e.st.PutSession(rec); err != nil {
		t.Fatal(err)
	}
	e.g.echo.add(rec)
	e.g.echo.flush(context.Background(), true)
	if got := e.bot.all(); !strings.Contains(got, "ran `uptime` (exit 0)") || strings.Contains(got, "Replay") {
		t.Errorf("without a public URL the echo has no link: %q", got)
	}
	ss, err := e.g.Sessions(SessionFilter{})
	if err != nil || len(ss) != 1 || ss[0].Page != "" {
		t.Errorf("sessions without a public URL: %+v %v", ss, err)
	}

	s, err := link.NewSigner(bytes.Repeat([]byte{5}, link.KeySize), time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.g.d.Pages = &link.Pages{Signer: s, PublicURL: "https://beacon.example.com"}
	want := "https://beacon.example.com/console/sessions/" + rec.ID + "?s="
	e.g.echo.add(rec)
	e.g.echo.flush(context.Background(), true)
	signIn := "https://beacon.example.com" + link.SignInPath(link.SessionPath(rec.ID))
	if got := e.bot.all(); !strings.Contains(got, "Replay: "+signIn) || strings.Contains(got, "?s=") {
		t.Errorf("the echo must open the replay through sign-in: %q", got)
	}
	missing := rec
	missing.ID += "0"
	missing.RecordingState = store.EvidenceUnavailable
	e.g.echo.add(missing)
	e.g.echo.flush(context.Background(), true)
	missingLink := "https://beacon.example.com" + link.SignInPath(link.SessionPath(missing.ID))
	if got := e.bot.all(); !strings.Contains(got, "Session "+missingLink) || strings.Contains(got, "Replay: "+missingLink) {
		t.Errorf("unavailable evidence must link to the record without claiming replay: %q", got)
	}
	ss, err = e.g.Sessions(SessionFilter{Machine: "box"})
	if err != nil || len(ss) != 1 || !strings.HasPrefix(ss[0].Page, want) || ss[0].ID != rec.ID {
		t.Errorf("sessions: %+v %v", ss, err)
	}
	tr, err := e.g.Session(rec.ID)
	if err != nil || !strings.HasPrefix(tr.Page, want) || tr.Command != "uptime" {
		t.Errorf("session: %+v %v", tr, err)
	}
	if _, err := e.g.Session("nope"); err == nil {
		t.Error("an unknown session answers")
	}
}

// TestChatCallsAnAgentByItsDisplayName: what an agent did on a machine is told under its display name, and its commands
// as it entered them; the session stays the agent's by the name it signs in with.
func TestChatCallsAnAgentByItsDisplayName(t *testing.T) {
	t.Parallel()
	e := setup(t)
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateAgent(store.Agent{Name: "ops-bot", DisplayName: "Night watch", Owner: "alice", Preset: "operator"}); err != nil {
		t.Fatal(err)
	}
	zero := 0
	rec := store.SessionRecord{ID: "20261102-100000-abcdef-1", Agent: "alice / ops-bot", Via: "ssh", Machine: "box", Kind: "exec", Command: "echo alice / ops-bot",
		Started: time.Now().Add(-time.Minute), Ended: time.Now(), Exit: &zero}
	if err := e.st.PutSession(rec); err != nil {
		t.Fatal(err)
	}
	e.g.echo.add(rec)
	e.g.echo.flush(context.Background(), true)
	e.g.post(context.Background(), "alice / ops-bot paused all SSH access")
	if got := e.bot.all(); !strings.Contains(got, "alice / Night watch on box:") || !strings.Contains(got, "ran `echo alice / ops-bot`") || !strings.Contains(got, "alice / Night watch paused all SSH access") {
		t.Errorf("the chat: %q", got)
	}
	ss, err := e.g.Sessions(SessionFilter{Agent: "alice / ops-bot"})
	if err != nil || len(ss) != 1 || ss[0].Agent != "alice / ops-bot" {
		t.Errorf("the agent's sessions: %+v %v", ss, err)
	}
}
