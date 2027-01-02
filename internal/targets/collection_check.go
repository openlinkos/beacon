package targets

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

// What Beacon holds a collection configuration to before it keeps one, and the one a machine has until someone
// sets another.

// CollectionPlugins are the collector plugins, with whether each runs by default.
var CollectionPlugins = map[string]bool{
	"cpu": true, "memory": true, "filesystem": true, "disk": true, "network": true, "pressure": true, "time": true,
	"filefd": true, "vmstat": true, "netstat": true, "sockstat": true, "conntrack": true, "stat": true,
	"processes": true, "systemd": false,
}

// The bounds of a collection interval, and the one a machine has until someone sets another.
const (
	CollectionIntervalMin     = 5
	CollectionIntervalMax     = 300
	CollectionIntervalDefault = 15
)

// DefaultCollection is the collection configuration of a machine nobody configured.
func DefaultCollection() Collection {
	plugins := make(map[string]bool, len(CollectionPlugins))
	for name, on := range CollectionPlugins {
		plugins[name] = on
	}
	return Collection{
		IntervalSeconds: CollectionIntervalDefault,
		Plugins:         plugins,
		Processes:       []Process{},
		Security: &Security{Logins: true, Processes: true, Ports: true, Files: []string{
			"/root/.ssh/authorized_keys", "/etc/passwd", "/etc/shadow", "/etc/sudoers", "/etc/sudoers.d", "/etc/crontab",
			"/etc/cron.d", "/var/spool/cron", "/etc/systemd/system",
		}},
	}
}

// The most a collection configuration names.
const (
	CollectionProcessesMax = 50
	CollectionFilesMax     = MaxWatchedPaths // what the collector watches at most
)

var collectionProcessName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// Check says what is wrong with a collection configuration, or nil: the interval within its bounds, plugins
// the collector has, processes each with a name of its own and a comm or a part of a command line, and
// watched files by their absolute paths.
func (c Collection) Check() error {
	if c.IntervalSeconds < CollectionIntervalMin || c.IntervalSeconds > CollectionIntervalMax {
		return fmt.Errorf("interval_seconds is %d to %d", CollectionIntervalMin, CollectionIntervalMax)
	}
	for name := range c.Plugins {
		if _, ok := CollectionPlugins[name]; !ok {
			known := slices.Sorted(maps.Keys(CollectionPlugins))
			return fmt.Errorf("plugins: %q is not a collector plugin; they are %s", short(name), strings.Join(known, ", "))
		}
	}
	if len(c.Processes) > CollectionProcessesMax {
		return fmt.Errorf("processes: at most %d", CollectionProcessesMax)
	}
	names := map[string]bool{}
	for _, p := range c.Processes {
		switch {
		case !collectionProcessName.MatchString(p.Name):
			return fmt.Errorf("processes: the name %q is 1 to 64 letters, digits, dots, dashes and underscores", short(p.Name))
		case names[p.Name]:
			return fmt.Errorf("processes: two are named %s", p.Name)
		case p.Comm == "" && p.Cmdline == "":
			return fmt.Errorf("processes: %s needs a comm or a part of a command line", p.Name)
		case len(p.Comm) > 64 || len(p.Cmdline) > 256 || strings.ContainsAny(p.Comm+p.Cmdline, "\n\r\x00"):
			return fmt.Errorf("processes: %s has a comm of at most 64 bytes and a cmdline of at most 256, on one line", p.Name)
		}
		names[p.Name] = true
	}
	if c.Security == nil {
		return nil
	}
	if len(c.Security.Files) > CollectionFilesMax {
		return fmt.Errorf("security.files: at most %d", CollectionFilesMax)
	}
	for _, f := range c.Security.Files {
		if !path.IsAbs(f) || path.Clean(f) != f || len(f) > 512 || strings.ContainsAny(f, "\n\r\x00") {
			return fmt.Errorf("security.files: %q is not a clean absolute path of at most 512 bytes", short(f))
		}
	}
	return nil
}

// Filled is c with what it leaves out as the default has it: every plugin named, and lists that are empty
// rather than absent, so that what is stored and answered says all of it.
func (c Collection) Filled() Collection {
	plugins := make(map[string]bool, len(CollectionPlugins))
	for name, on := range CollectionPlugins {
		plugins[name] = on
	}
	for name, on := range c.Plugins {
		plugins[name] = on
	}
	c.Plugins = plugins
	c.Processes = append([]Process{}, c.Processes...)
	security := Security{}
	if c.Security != nil {
		security = *c.Security
	}
	security.Files = append([]string{}, security.Files...)
	c.Security = &security
	return c
}

func short(s string) string {
	if len(s) > 80 {
		return s[:80]
	}
	return s
}
