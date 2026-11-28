package sshgate

import (
	"bytes"
	"context"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestInteractiveShellRecordsSessionAndHonoursPause(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test machine runs commands with sh")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	e := setup(t)
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Join(code, "alice", "Alice", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	who := Actor{Name: "alice", Via: "console", Key: "user:alice"}

	var outMu sync.Mutex
	var outBuf bytes.Buffer
	started := make(chan string, 1)
	events := make(chan ShellEvent, 8)

	done := make(chan struct {
		tr  Transcript
		err error
	}, 1)
	go func() {
		tr, err := e.g.InteractiveShell(context.Background(), who, "box", ShellIO{
			Cols: 100,
			Rows: 30,
			OnStart: func(id string) {
				started <- id
			},
			Output: func(data []byte) error {
				outMu.Lock()
				outBuf.Write(data)
				outMu.Unlock()
				return nil
			},
			Events: events,
		})
		done <- struct {
			tr  Transcript
			err error
		}{tr, err}
	}()

	var sid string
	select {
	case sid = <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("interactive shell did not start")
	}

	events <- ShellEvent{Resize: true, Cols: 120, Rows: 40}
	events <- ShellEvent{Input: []byte("echo beacon-web-tty-ok\nexit 0\n")}
	close(events)

	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("InteractiveShell failed: %v", res.err)
		}
		if res.tr.ID != sid || res.tr.Kind != "shell" || res.tr.Via != "console" {
			t.Fatalf("unexpected transcript metadata: %+v", res.tr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("interactive shell did not finish")
	}

	outMu.Lock()
	output := outBuf.String()
	outMu.Unlock()
	if !strings.Contains(output, "beacon-web-tty-ok") {
		t.Fatalf("expected shell output, got %q", output)
	}

	// Verify durable asciicast v3 recording exists for replay.
	p, ok := e.st.AccountPrincipal("alice")
	if !ok {
		t.Fatal("alice principal missing")
	}
	rc, err := e.g.RecordingFor(p, sid)
	if err != nil {
		t.Fatalf("RecordingFor failed: %v", err)
	}
	_ = rc.Close()

	// Verify pause switch terminates an active interactive shell immediately.
	started2 := make(chan string, 1)
	events2 := make(chan ShellEvent)
	done2 := make(chan error, 1)
	go func() {
		_, err := e.g.InteractiveShell(context.Background(), who, "box", ShellIO{
			Cols:    80,
			Rows:    24,
			OnStart: func(id string) { started2 <- id },
			Output:  func([]byte) error { return nil },
			Events:  events2,
		})
		done2 <- err
	}()
	select {
	case <-started2:
	case <-time.After(5 * time.Second):
		t.Fatal("second interactive shell did not start")
	}
	if err := e.g.SetPaused(context.Background(), who, true); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done2:
		if err == nil {
			t.Fatal("expected paused error on active shell")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pause did not close active interactive shell")
	}
}
