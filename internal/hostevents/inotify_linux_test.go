//go:build linux

package hostevents

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/targets"
)

// TestInotifyTellsOfAChangeAtOnce: with a re-check far away, a change is found because inotify said
// so, within the time a burst of writes is given to settle.
func TestInotifyTellsOfAChangeAtOnce(t *testing.T) {
	root := t.TempDir()
	keys := filepath.Join(root, "authorized_keys")
	dir := filepath.Join(root, "cron.d")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s := &sink{}
	c := &Collector{Emit: s.emit, Recheck: time.Hour}
	c.Apply(t.Context(), &targets.Security{Files: []string{keys, dir}})
	defer c.Stop()
	waitStatus(t, c, KindFiles, "inotify")
	time.Sleep(50 * time.Millisecond)
	if err := os.WriteFile(keys, []byte("ssh-ed25519 AAAA\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := s.wait(t, 1); got[0].Path != keys || got[0].Change != "created" {
		t.Fatalf("got %+v", got)
	}
	// a directory made under a watched one is watched too
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := s.wait(t, 1); got[0].Path != sub || got[0].Change != "created" {
		t.Fatalf("got %+v", got)
	}
	time.Sleep(50 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(sub, "job"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := s.wait(t, 1); got[0].Path != filepath.Join(sub, "job") {
		t.Fatalf("got %+v", got)
	}
	if err := os.Remove(keys); err != nil {
		t.Fatal(err)
	}
	if got := s.wait(t, 1); got[0].Path != keys || got[0].Change != "deleted" {
		t.Fatalf("got %+v", got)
	}
}
