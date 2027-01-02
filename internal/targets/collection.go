package targets

// The wire types of a collection configuration. The collector's own change has this file too (Collection,
// Process, Security and Settings.Collection): where both are merged, theirs stands, and collection_check.go
// keeps what Beacon checks and fills in.

// Collection is the collection configuration a machine's collector is given with its settings
// (Settings.Collection, answered by GET /api/v1/agent): how often it collects, which collector plugins
// run, the processes it follows by name, and what it reports as security events. Fields are only added.
type Collection struct {
	// IntervalSeconds is the collection interval, 5 to 300.
	IntervalSeconds int `json:"interval_seconds"`
	// Plugins says which collector plugins run, by name (CollectionPlugins); one left out runs as the
	// collector's own default says.
	Plugins map[string]bool `json:"plugins"`
	// Processes are the processes followed by name, each matched by its comm or by a part of its
	// command line.
	Processes []Process `json:"processes"`
	Security  Security  `json:"security"`
}

// Process is a process the collector follows: Name is its group's name in the metrics, Comm
// the name of its executable as the kernel has it, Cmdline a part of its command line.
type Process struct {
	Name    string `json:"name"`
	Comm    string `json:"comm"`
	Cmdline string `json:"cmdline"`
}

// Security is what the collector reports as security events: logins, process starts,
// listening ports that change, and the files and directories it watches.
type Security struct {
	Logins    bool     `json:"logins"`
	Processes bool     `json:"processes"`
	Ports     bool     `json:"ports"`
	Files     []string `json:"files"`
}
