package targets

import (
	"slices"
	"time"
)

// Collection is the collection configuration of one machine's collector (Settings.Collection): how
// often it reads the host's metrics, which collector plugins run, which processes it follows by name
// and which security events it sends. It came with probe protocol 8; a gateway older than that sends
// none, and the collector then does what it did before: the first host metrics, once a probing cycle.
type Collection struct {
	// IntervalSeconds is the collection interval, 5 to 300 seconds (Interval clamps it; 0 is 15).
	IntervalSeconds int `json:"interval_seconds,omitempty"`
	// Plugins switches collector plugins on and off by name (Plugins lists them). One the map does not
	// name keeps its default (PluginDefault), so that a gateway older than a plugin does not switch it off.
	Plugins map[string]bool `json:"plugins,omitempty"`
	// Processes are the processes followed by name, each a group of process-exporter's
	// namedprocess_namegroup_* metrics whether or not an instance runs. At most MaxProcesses are followed.
	Processes []Process `json:"processes,omitempty"`
	// Security is which security events the collector sends (EventsPath); nil: none.
	Security *Security `json:"security,omitempty"`
}

// Process selects the processes of one group. Comm is the process's name as the kernel has it (the
// second field of /proc/PID/stat, at most 15 bytes), compared whole; Cmdline is a part of its command
// line, arguments joined by spaces. Both given, both must match; neither, Name stands for Comm.
type Process struct {
	Name    string `json:"name"`
	Comm    string `json:"comm,omitempty"`
	Cmdline string `json:"cmdline,omitempty"`
}

// Security is the security collection: accepted and failed logins, process starts, listening ports that
// open and close, and changes to the files and directories in Files (their content is never sent).
type Security struct {
	Logins    bool     `json:"logins,omitempty"`
	Processes bool     `json:"processes,omitempty"`
	Ports     bool     `json:"ports,omitempty"`
	Files     []string `json:"files,omitempty"`
}

// The bounds of a collection configuration, which the collector holds to whatever it is sent.
const (
	MinCollectionInterval     = 5 * time.Second
	MaxCollectionInterval     = 300 * time.Second
	DefaultCollectionInterval = 15 * time.Second
	MaxProcesses              = 50  // process groups followed by name
	MaxWatchedPaths           = 64  // entries of Security.Files
	MaxCmdline                = 512 // bytes of a process event's command line
)

// Plugins are the collector plugins, in the order the reference lists them.
var Plugins = []string{"cpu", "memory", "filesystem", "disk", "network", "pressure", "time",
	"filefd", "vmstat", "netstat", "sockstat", "conntrack", "stat", "processes", "systemd"}

// PluginDefault is whether a plugin runs when the configuration does not name it: all but systemd,
// which asks the system bus for its units.
func PluginDefault(name string) bool { return name != "systemd" && slices.Contains(Plugins, name) }

// Plugin reports whether the named plugin is on.
func (c *Collection) Plugin(name string) bool {
	if c != nil {
		if on, ok := c.Plugins[name]; ok {
			return on && slices.Contains(Plugins, name)
		}
	}
	return PluginDefault(name)
}

// Interval is the collection interval, within its bounds.
func (c *Collection) Interval() time.Duration {
	if c == nil || c.IntervalSeconds <= 0 {
		return DefaultCollectionInterval
	}
	return min(max(time.Duration(c.IntervalSeconds)*time.Second, MinCollectionInterval), MaxCollectionInterval)
}

// EventsPath is the gateway's route for security events: a POST of JSON lines, one Event each, gzipped
// or plain, from a token with host:write or probe:write. The gateway stamps the machine from the token.
const EventsPath = "/api/v1/events"

// The kinds of security event.
const (
	EventLogin   = "login"
	EventProcess = "process"
	EventPort    = "port"
	EventFile    = "file"
)

// MaxEvents is the most events of one post, and MaxEventsBytes the most bytes once decompressed.
const (
	MaxEvents      = 5000
	MaxEventsBytes = 4 << 20
)

// Event is one security event as a collector sends it. Kind says which of the fields are set.
//
//	login    Result (accepted, failed), User, Source (an address), Method (publickey, password, …), Service (sshd, su, sudo),
//	         CertCA (the fingerprint of the CA that signed the user's certificate, as sshd logs it: SHA256:…)
//	process  PID, PPID, User, Exe, Comm, Cmdline (at most MaxCmdline bytes), Parent (its comm), DeletedExe
//	port     Change (opened, closed), Protocol (tcp, udp), Address, Port, Process (its comm), Initial (it
//	         listened when the collector started: every listening port is sent once then, as opened)
//	file     Path, Change (created, modified, deleted), SHA256, Mode, Owner
//
// ID is unique to the event and the same each time its batch is sent, so that a batch sent twice is kept
// once: the collector's start, a random word, and a count.
//
// Command lines and paths may hold secrets: whoever keeps events masks them first.
type Event struct {
	ID   string    `json:"id,omitempty"`
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`

	Result  string `json:"result,omitempty"`
	User    string `json:"user,omitempty"`
	Source  string `json:"source,omitempty"`
	Method  string `json:"method,omitempty"`
	Service string `json:"service,omitempty"`
	CertCA  string `json:"cert_ca,omitempty"`

	PID        int    `json:"pid,omitempty"`
	PPID       int    `json:"ppid,omitempty"`
	Exe        string `json:"exe,omitempty"`
	Comm       string `json:"comm,omitempty"`
	Cmdline    string `json:"cmdline,omitempty"`
	Parent     string `json:"parent,omitempty"`
	DeletedExe bool   `json:"deleted_exe,omitempty"`

	Change   string `json:"change,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Address  string `json:"address,omitempty"`
	Port     int    `json:"port,omitempty"`
	Process  string `json:"process,omitempty"`
	Initial  bool   `json:"initial,omitempty"`

	Path   string `json:"path,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Owner  string `json:"owner,omitempty"`
}

// ValidEventKind reports whether kind is one a collector sends.
func ValidEventKind(kind string) bool {
	return kind == EventLogin || kind == EventProcess || kind == EventPort || kind == EventFile
}
