// Package version holds the build information, set by the release pipeline with -ldflags -X.
package version

import (
	"fmt"
	"runtime"
)

var (
	Version = "dev"
	Commit  = ""
	Date    = ""
)

// Repo is the project URL, which appears in the User-Agent and on the status pages.
const Repo = "https://github.com/openlinkos/beacon"

// String is the output of the version subcommand.
func String() string {
	s := "beacon " + Version
	if Commit != "" {
		s += " (" + Commit
		if Date != "" {
			s += ", " + Date
		}
		s += ")"
	}
	return fmt.Sprintf("%s %s %s/%s", s, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}

// Image is the container image of this version, which holds beacon and beacon-probe; of a build that is no
// release, the latest one's.
func Image() string {
	tag := "latest"
	if Version != "" && Version[0] >= '0' && Version[0] <= '9' {
		tag = "v" + Version
	}
	return "ghcr.io/openlinkos/beacon:" + tag
}

// UserAgent is the User-Agent of the requests the service makes (Feishu, Pushover, probes).
func UserAgent() string { return "beacon/" + Version + " (+" + Repo + ")" }
