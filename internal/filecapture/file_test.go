package filecapture

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// TestKeepSealsWhatWasWrittenBeforeAFailure: the caller says how much of it is whole.
func TestKeepSealsWhatWasWrittenBeforeAFailure(t *testing.T) {
	root := t.TempDir()
	active, sealed := filepath.Join(root, "active"), filepath.Join(root, "sealed")
	w, err := Create(root, active, sealed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("whole\nhal")); err != nil {
		t.Fatal(err)
	}
	w.result = fs.ErrInvalid // the disk is full, say
	if err := w.Keep(int64(len("whole\n"))); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(sealed); err != nil || string(b) != "whole\n" {
		t.Fatalf("sealed %q, %v", b, err)
	}
	if _, err := os.Stat(active); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the staging file is still there: %v", err)
	}
	if err := errors.Join(w.Close(), w.Keep(0), w.Abandon()); err != nil {
		t.Fatalf("a sealed capture does not close again quietly: %v", err)
	}
	if b, _ := os.ReadFile(sealed); string(b) != "whole\n" {
		t.Fatalf("sealed changed to %q", b)
	}
}

func TestWriteFailureKeepsTheCaptureUnpublished(t *testing.T) {
	root := t.TempDir()
	active := filepath.Join(root, "active")
	sealed := filepath.Join(root, "sealed")
	w, err := Create(root, active, sealed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("early data")); err != nil {
		t.Fatal(err)
	}
	if err := w.file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("interrupted frame")); !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("write after local failure: %v", err)
	}
	if err := w.Close(); !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("a failed write was sealed: %v", err)
	}
	if _, err := os.Stat(sealed); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("incomplete bytes became visible: %v", err)
	}
}
