package targets

import "time"

// The kinds of security event a machine's collector sends (Event.Kind).
const (
	EventLogin   = "login"
	EventProcess = "process"
	EventPort    = "port"
	EventFile    = "file"
)

// Event is one security event as a machine's collector sends it to POST /api/v1/events, a JSON object a line:
// a login, a process that started, a listening port that opened or closed, or a watched file that changed. It
// is one type with the fields of all four kinds, each of which fills its own and leaves the others out.
//
// Everything in it is what a machine says, and the machine may be compromised: Beacon takes the machine's name
// from the token and never from here, cleans and bounds every text, and shows it as data.
type Event struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	// ID names the event, unique among its machine's and the same each time the collector sends the batch
	// again: Beacon keeps an event once for a machine and an id. One without an id is kept each time.
	ID string `json:"id,omitempty"`

	// A login: Result is accepted or failed; Source the address it came from, empty for su, sudo and a
	// console; Method publickey, password and the like; Service sshd, su or sudo.
	Result  string `json:"result,omitempty"`
	User    string `json:"user,omitempty"` // also who a process runs as
	Source  string `json:"source,omitempty"`
	Method  string `json:"method,omitempty"`
	Service string `json:"service,omitempty"`
	// CertCA, of a login by certificate, is the fingerprint of the authority that signed it, as sshd logs it
	// (SHA256:…): with it Beacon knows its own logins whatever address they come from. See secevents'
	// sources.go.
	CertCA string `json:"cert_ca,omitempty"`

	// A process that started: Exe is its executable's path, Comm its name and Parent its parent's, Cmdline
	// its command line of at most 512 bytes, DeletedExe whether the executable is no longer on the disk.
	PID        int    `json:"pid,omitempty"`
	PPID       int    `json:"ppid,omitempty"`
	Exe        string `json:"exe,omitempty"`
	Comm       string `json:"comm,omitempty"`
	Cmdline    string `json:"cmdline,omitempty"`
	Parent     string `json:"parent,omitempty"`
	DeletedExe bool   `json:"deleted_exe,omitempty"`

	// A listening port: Change is opened or closed (also created, modified or deleted, of a file), Protocol
	// tcp or udp, Address what it listens on, Process the name of what listens.
	// Initial marks a port that was listening when the collector started: it sends them all then, once, as
	// opened.
	Change   string `json:"change,omitempty"`
	Initial  bool   `json:"initial,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Address  string `json:"address,omitempty"`
	Port     int    `json:"port,omitempty"`
	Process  string `json:"process,omitempty"`

	// A watched file: its path, the SHA-256 of its content now (never the content), its mode and its owner.
	Path   string `json:"path,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Owner  string `json:"owner,omitempty"`
}
