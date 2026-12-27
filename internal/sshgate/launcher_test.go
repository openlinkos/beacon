package sshgate

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// The launcher's bash startup file marks commands only where bash has PS0 (4.4 and later): an older
// bash would mark prompts and never a command, and its commands would go unrecorded.
func TestLauncherMarksOnlyWithPS0(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the machines are Unix")
	}
	start := strings.Index(launcher, "<<'BEACON_RC'\n")
	end := strings.Index(launcher, "\nBEACON_RC\n")
	if start < 0 || end < start {
		t.Fatal("the launcher has no startup file")
	}
	rc := filepath.Join(t.TempDir(), "rc")
	if err := os.WriteFile(rc, []byte(launcher[start+len("<<'BEACON_RC'\n"):end]+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, name := range []string{"/bin/bash", "bash"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		}
		if seen[path] {
			continue
		}
		seen[path] = true
		out, err := exec.Command(path, "-c", `echo "${BASH_VERSINFO[0]} ${BASH_VERSINFO[1]}"`).Output()
		if err != nil {
			t.Fatal(err)
		}
		v := strings.Fields(string(out))
		major, _ := strconv.Atoi(v[0])
		minor, _ := strconv.Atoi(v[1])
		cmd := exec.Command(path, "-c", `. "$1" >/dev/null 2>&1; case "$PROMPT_COMMAND" in *__beacon_prompt*) echo marked;; *) echo plain;; esac`, "sh", rc)
		cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin"}
		got, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		want := "plain"
		if major > 4 || major == 4 && minor >= 4 {
			want = "marked"
		}
		if strings.TrimSpace(string(got)) != want {
			t.Errorf("bash %d.%d (%s): %s, want %s", major, minor, path, got, want)
		}
	}
	if len(seen) == 0 {
		t.Skip("no bash here")
	}
}
