package sshgate

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// A recording without a terminal is replayed as a terminal shows it: a bare \n becomes \r\n in the
// output, also when its \r ended the event before; what is \r\n already, the header and the input
// stay as they are.
func TestReplayable(t *testing.T) {
	in := strings.Join([]string{
		`{"version":3,"term":{"cols":80,"rows":24},"command":"ls\n"}`,
		`[0.1,"o","a\nb\r\nc\r"]`,
		`[0.2,"i","typed\n"]`,
		`[0.000001,"o","\nd\n"]`,
		`[0.3,"x","0"]`,
	}, "\n") + "\n"
	b, err := io.ReadAll(replayable(io.NopCloser(strings.NewReader(in))))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		`{"version":3,"term":{"cols":80,"rows":24},"command":"ls\n"}`,
		`[0.1,"o","a\r\nb\r\nc\r"]`,
		`[0.2,"i","typed\n"]`,
		`[0.000001,"o","\nd\r\n"]`,
		`[0.3,"x","0"]`,
	}, "\n") + "\n"
	if string(b) != want {
		t.Errorf("got\n%s\nwant\n%s", b, want)
	}
}

func TestTerminal(t *testing.T) {
	yes, no := true, false
	for _, c := range []struct {
		r    store.SessionRecord
		want bool
	}{
		{store.SessionRecord{Kind: "shell", PTY: &no}, false},
		{store.SessionRecord{Kind: "exec", PTY: &yes}, true},
		{store.SessionRecord{Kind: "shell"}, true}, // recorded before Beacon kept it
		{store.SessionRecord{Kind: "exec"}, false},
		{store.SessionRecord{Kind: "file"}, false},
	} {
		if got := terminal(c.r); got != c.want {
			t.Errorf("%+v: %v", c.r, got)
		}
	}
}

// TestNoKeysRecorded: what is typed into a terminal is in neither the recording nor the transcript's
// stdin, whatever opened the terminal; it is counted. A command without one keeps its stdin.
func TestNoKeysRecorded(t *testing.T) {
	e := setup(t)
	m, _ := e.st.Machine("box")
	for i, c := range []struct {
		kind, command string
		pty           bool
	}{{"shell", "", true}, {"exec", "sudo -i", true}, {"exec", "sudo -S id", false}} {
		s := e.g.newSession(Actor{Name: "claude-code", Key: "token:claude-code"}, m, "20261130-120000-abcde"+string(rune('0'+i))+"-1")
		s.pty = c.pty
		if err := s.start(c.kind, c.command); err != nil {
			t.Fatal(err)
		}
		s.feed(t, []string{"oPassword: ", "ihunter2\r", "o\r\n# "})
		tr := s.finish(nil, true)
		if tr.BytesIn != int64(len("hunter2\r")) {
			t.Errorf("%s %q: %d bytes in", c.kind, c.command, tr.BytesIn)
		}
		b, err := os.ReadFile(filepath.Join(e.dir, filepath.FromSlash(tr.Recording)+".cast"))
		if err != nil {
			t.Fatal(err)
		}
		if held := bytes.Contains(b, []byte("hunter2")) || bytes.Contains(b, []byte(`,"i",`)); held == c.pty {
			t.Errorf("%s %q: the recording holds what was typed: %v\n%s", c.kind, c.command, held, b)
		}
		if saved, err := e.g.Session(tr.ID); err != nil || (saved.Stdin == "") != c.pty {
			t.Errorf("%s %q: the transcript's stdin %q %v", c.kind, c.command, saved.Stdin, err)
		}
	}

	s := e.g.newSession(Actor{Name: "claude-code"}, m, "20261130-120000-abcdef-1")
	s.pty = true
	if err := s.start("shell", ""); err != nil {
		t.Fatal(err)
	}
	s.cast.mu.Lock()
	s.cast.full = true
	s.cast.mu.Unlock()
	if s.input([]byte("reboot\r")) || s.record().BytesIn != 0 {
		t.Error("what was typed passed after the recording was full")
	}
	s.finish(nil, true)
}

// TestOlderRecordings: a session recorded when keys still were keeps its files as they were sealed, and
// no reader is handed the keys in them; what is left plays at its own times.
func TestOlderRecordings(t *testing.T) {
	e := setup(t)
	yes := true
	r := store.SessionRecord{ID: "20260101-120000-abcdef-1", Agent: "alice", Principal: "user:alice", Machine: "box", Kind: "shell", PTY: &yes, Started: time.Now().Add(-time.Hour).UTC(),
		Ended: time.Now().Add(-time.Minute).UTC(), Recording: "2026/01/01/20260101-120000-abcdef-1", RecordingState: store.EvidenceComplete, TranscriptState: store.EvidenceComplete}
	if err := e.st.PutSession(r); err != nil {
		t.Fatal(err)
	}
	cast := strings.Join([]string{`{"version":3,"term":{"cols":80,"rows":24},"command":""}`, `[0.5,"o","$ "]`, `[0.25,"i","sudo -i\r"]`, `[0.000001,"o","sudo -i\r\n"]`, `[0.1,"m","if x\r\nfi"]`,
		`[0.1,"o","[sudo] password for alice: "]`, `[1,"i","hun"]`, `[0.5,"i","ter2\r"]`, `[0.125,"o","\r\n# <a&b>"]`, `[2,"x","0"]`, `[1,"i","hunter2`}, "\n")
	transcript, _ := json.Marshal(Transcript{SessionRecord: r, Stdin: "hunter2\n", Commands: []Command{{Command: "sudo -i", Inputs: []string{"hunter2"}, Output: "root", Offset: 0.75}}})
	name := filepath.Join(e.dir, filepath.FromSlash(r.Recording))
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	for ext, data := range map[string][]byte{".cast": []byte(cast), ".json": transcript} {
		if err := os.WriteFile(name+ext, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	code, _, _ := e.st.CreateSetupLink()
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	admin, _ := e.st.AccountPrincipal("alice")
	handed := map[string][]byte{}
	read := func(what string, rc io.ReadCloser, err error) {
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		handed[what], _ = io.ReadAll(rc)
		_ = rc.Close()
	}
	rc, err := e.g.Recording(r.ID)
	read("the recording", rc, err)
	ev, err := e.g.SessionEvidenceFor(context.Background(), admin, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	read("the export's recording", ev.Recording, nil)
	handed["the export's transcript"] = ev.Transcript
	tr, err := e.g.Session(r.ID)
	if err != nil || len(tr.Commands) != 1 || tr.Commands[0].Output != "root" {
		t.Fatalf("the transcript: %+v %v", tr, err)
	}
	handed["the transcript"], _ = json.Marshal(tr)
	out, _, err := e.g.recordingSlice(context.Background(), r, 0, math.Inf(1))
	if err != nil {
		t.Fatal(err)
	}
	handed["a command's output"] = []byte(out)
	for what, b := range handed {
		if len(b) == 0 || bytes.Contains(b, []byte("hun")) || bytes.Contains(b, []byte("ter2")) || bytes.Contains(b, []byte(`,"i",`)) {
			t.Errorf("%s: %s", what, b)
		}
	}
	want := strings.Join([]string{`{"version":3,"term":{"cols":80,"rows":24},"command":""}`, `[0.5,"o","$ "]`, `[0.250001,"o","sudo -i\r\n"]`, `[0.1,"m","if x\nfi"]`,
		`[0.1,"o","[sudo] password for alice: "]`, `[1.625,"o","\r\n# <a&b>"]`, `[2,"x","0"]`}, "\n") + "\n"
	if got := string(handed["the recording"]); got != want {
		t.Errorf("the recording\n%s\nwant\n%s", got, want)
	}
	for ext, data := range map[string][]byte{".cast": []byte(cast), ".json": transcript} {
		if b, err := os.ReadFile(name + ext); err != nil || !bytes.Equal(b, data) {
			t.Errorf("the sealed %s changed: %v", ext, err)
		}
	}
}
