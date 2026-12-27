package sshgate

import (
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"testing"
)

// newBash is a bash that prints Beacon's marks, 4.4 or later: the first on PATH, or one a package manager
// installed, as macOS itself has 3.2. It is "" when there is none.
var newBash = sync.OnceValue(func() string {
	if runtime.GOOS == "windows" { // where bash may be the door to another system
		return ""
	}
	first, _ := exec.LookPath("bash")
	for _, path := range []string{first, "/opt/homebrew/bin/bash", "/usr/local/bin/bash", "/opt/local/bin/bash"} {
		if path != "" && exec.Command(path, "-c", `[ "${BASH_VERSINFO[0]}" -gt 4 ] || { [ "${BASH_VERSINFO[0]}" -eq 4 ] && [ "${BASH_VERSINFO[1]}" -ge 4 ]; }`).Run() == nil {
			return path
		}
	}
	return ""
})

// writeProgram writes a script the test runs. No other test starts a program meanwhile: its child would hold
// the file open for writing until it is that program, and Linux runs no file that is (text file busy).
func writeProgram(path, text string) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(path, []byte(text), 0o755) //nolint:gosec // a program is for running
}

// needBash skips a test that reads Beacon's marks where the test machine has no bash that prints them.
func needBash(t *testing.T) {
	t.Helper()
	needShell(t)
	if newBash() == "" {
		t.Skip("no bash 4.4 or later, which prints Beacon's marks")
	}
}
