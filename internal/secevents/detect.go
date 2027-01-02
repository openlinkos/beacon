package secevents

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/targets"
)

// The detections. Each is one of Beacon's own alerts, switched off by name with own_alerts_off, with the label
// machine, and there is one of each for a machine while it lasts: further events join it, and it ends when
// none has for its quiet time (an event has no end of its own), when what it shows has all been excepted in
// the settings, or when somebody who administers ends it. The thresholds are fixed and stated in the reference
// (docs/reference/security-events.md), as those of package watch are.
//
//   - UnexpectedLogin (critical): a login that sshd accepted from an address that is neither Beacon's own nor
//     among security.trusted_sources. Only remote logins are judged, sshd's with a source. Left out on purpose:
//     su, sudo and a console, which have no source (they are kept and listed, and raise nothing); Beacon's
//     own logins (sources.go). Exception: the address in security.trusted_sources.
//     And a login accepted from an address that LoginBruteForce counted 10 failures of, within an hour of the
//     last of them: the guessing may have worked. No exception holds for that one, a trusted source and
//     Beacon's own address among them, since others may come from the same address; only a certificate of
//     Beacon's own authority (cert_ca) says that it was Beacon. Its text says how many failures came before.
//   - LoginBruteForce (info): 10 logins from one address failed within 5 minutes, by the machine's clock; an
//     IPv6 address counts by its /64. It is info while there are only failures: an sshd open to the internet
//     is tried without end, and what matters is the login that then succeeds, which is UnexpectedLogin. One
//     alert for a machine, joined by each further address. Left out: failures without a source (su, sudo,
//     a console), which are kept and listed; the alert for Beacon's own addresses and the trusted sources,
//     whose failures are counted all the same. Two failures from one address for one user in one second are
//     one attempt (failing). The alert never names the users tried: people type passwords there.
//   - SuspiciousProcess (critical): a process started from /tmp, /var/tmp or /dev/shm; one whose executable is
//     no longer on the disk; a shell whose parent is a web server or a database (servers). Left out: what runc
//     starts from its copy in memory, which every container's start is. Exception: security.ignore_processes.
//   - ListeningPortOpened (warning): a port that began to listen and that was not listening in the machine's
//     first 24 hours with a collector; and one that listens when the collector starts (Event.Initial) and is
//     not among those: it was opened while no collector ran. Left out: ports that listen on the loopback
//     interface alone; a port seen closing that was never seen opening (an older collector says nothing of
//     the ports that listen when it starts). Exception: security.allowed_ports.
//   - WatchedFileChanged (warning; critical for authorized_keys, passwd, shadow and sudoers): a file of the
//     collection configuration's security.files was made, changed or removed. Exception: take the path out
//     of the collection configuration.
const (
	AlertLogin   = "UnexpectedLogin"
	AlertBrute   = "LoginBruteForce"
	AlertProcess = "SuspiciousProcess"
	AlertPort    = "ListeningPortOpened"
	AlertFile    = "WatchedFileChanged"
)

// Alerts are the detections, by name.
var Alerts = []string{AlertLogin, AlertBrute, AlertProcess, AlertPort, AlertFile}

const (
	brute        = 10               // failed logins from one address
	bruteWithin  = 5 * time.Minute  // within this, by the machine's clock
	bruteLingers = 30 * time.Minute // LoginBruteForce stands this long after there were last as many
	bruteMemory  = time.Hour        // a login accepted from such an address this long after its last failure is unexpected
	maxSources   = 128              // addresses of one machine whose failed logins are counted
	quiet        = time.Hour        // the others stand this long after the last event that joined them
	learning     = 24 * time.Hour   // the ports that listen in a machine's first day are its own

	maxSamples = 5    // events one alert shows; it counts the rest
	maxKnown   = 1024 // listening ports remembered of one machine
	maxStrange = 256  // and ports of one machine that an alert is about
	alertLife  = 3 * time.Minute
)

// tempDirs are where nothing that is installed runs from.
var tempDirs = []string{"/tmp/", "/var/tmp/", "/dev/shm/"}

// shells are the programs that take commands.
var shells = map[string]bool{"sh": true, "bash": true, "dash": true, "ash": true, "zsh": true, "ksh": true, "csh": true, "tcsh": true, "fish": true}

// servers are the web servers and databases that do not start a shell in their work: one that does was most
// likely made to (a web shell, an injected command). Names are as the kernel has them, and a name here also
// stands for those that begin with it and go on with a version (php-fpm8.2). Java and Node are not among
// them: what runs in them starts shells for its own reasons.
var servers = []string{"nginx", "apache2", "httpd", "lighttpd", "caddy", "php-fpm", "php-cgi", "tomcat", "uwsgi",
	"mysqld", "mariadbd", "postgres", "mongod", "redis-server", "memcached"}

// builtinIgnored are executables that run from memory in the ordinary work of a machine: runc copies itself
// there for every container it starts or enters.
var builtinIgnored = []string{"/memfd:runc_cloned:"}

// criticalFiles are the watched files that say who may sign in and who is root.
func criticalFile(p string) bool {
	p = path.Clean(p)
	switch base := path.Base(p); {
	case base == "authorized_keys" || base == "authorized_keys2":
		return true
	case p == "/etc/passwd" || p == "/etc/shadow" || p == "/etc/sudoers" || strings.HasPrefix(p, "/etc/sudoers.d/"):
		return true
	}
	return false
}

// failing is one address logins to a machine failed from: the times of the latest, as many as the threshold
// is and in seconds, how many there were since the first of them, when the last was, and when there were last
// as many as the threshold within its window (Hot; 0 when never). It is forgotten an hour after the last.
//
// sshd reports a password tried on an account that does not exist as two failures, one of them with the
// method none: two from one address for one user in one second are counted once. Counted is the second of
// the latest failure counted and User a digest of its user, which may be a password and is not kept.
type failing struct {
	T       []int64 `json:"t"`
	Count   int     `json:"count"`
	Last    int64   `json:"last"`
	Hot     int64   `json:"hot,omitempty"`
	Counted int64   `json:"counted,omitempty"`
	User    uint64  `json:"user,omitempty"`
}

// userDigest tells two users apart without keeping either.
func userDigest(user string) uint64 {
	sum := sha256.Sum256([]byte(user))
	return binary.BigEndian.Uint64(sum[:8]) | 1
}

// remote reports whether a login came from outside the machine: sshd's, with where it came from. su and sudo
// have no source and their user is who ran them; they are kept and listed, and no detection judges them.
func remote(e cleaned) bool {
	return e.Source != "" && (e.Service == "sshd" || e.Service == "")
}

// sourceKey is what failed logins are counted by: the address, an IPv6 one by its /64 (whoever has one has
// them all), or the text the machine gave for one that is no address. Empty: the login had none.
func sourceKey(e cleaned) string {
	if !e.addr.IsValid() {
		return e.Source
	}
	if a := e.addr.Unmap(); a.Is6() {
		if p, err := a.Prefix(64); err == nil {
			return p.String()
		}
	}
	return e.addr.Unmap().String()
}

// failed counts a login that failed from the address of key at a time for a user, and reports whether there
// are now as many as the threshold within its window.
func (h *host) failed(key string, at time.Time, user string) bool {
	t, who := at.Unix(), userDigest(user)
	f := h.Sources[key]
	if f == nil {
		if h.Sources == nil {
			h.Sources = map[string]*failing{}
		}
		if len(h.Sources) >= maxSources { // forget the one longest quiet, one that never reached the threshold first
			oldest := ""
			for k, o := range h.Sources {
				if w := h.Sources[oldest]; w == nil || (o.Hot == 0) != (w.Hot == 0) && o.Hot == 0 || (o.Hot == 0) == (w.Hot == 0) && o.Last < w.Last {
					oldest = k
				}
			}
			delete(h.Sources, oldest)
		}
		f = &failing{}
		h.Sources[key] = f
	}
	if f.Last != 0 && t-f.Last > int64(bruteMemory/time.Second) {
		*f = failing{}
	}
	if f.Counted == t && f.User == who { // the other half of one attempt
		return false
	}
	f.Counted, f.User = t, who
	if f.T = append(f.T, t); len(f.T) > brute {
		f.T = f.T[len(f.T)-brute:]
	}
	f.Count++
	f.Last = max(f.Last, t)
	h.changed = true
	if len(f.T) == brute && f.T[0] >= t-int64(bruteWithin/time.Second) {
		f.Hot = t
		return true
	}
	return false
}

// failuresBefore is how many logins failed from the address of key before one was accepted from it at a time,
// when there were as many as the threshold and the last of them is within the hour; 0 otherwise.
func (h *host) failuresBefore(key string, at time.Time) int {
	f := h.Sources[key]
	if f == nil || f.Hot == 0 || key == "" {
		return 0
	}
	if t := at.Unix(); t < f.Hot || t-f.Last > int64(bruteMemory/time.Second) {
		return 0
	}
	return f.Count
}

// sample is what an alert shows of one event that joined it.
type sample struct {
	At     time.Time `json:"at"`
	User   string    `json:"user,omitempty"`
	Source string    `json:"source,omitempty"`
	Method string    `json:"method,omitempty"`
	// Failures, of a login that was accepted, is how many failed from its address before it.
	Failures int    `json:"failures,omitempty"`
	Initial  bool   `json:"initial,omitempty"` // of a port: it listened when the collector started
	Process  string `json:"process,omitempty"` // the executable, or the name
	Comm     string `json:"comm,omitempty"`
	Parent   string `json:"parent,omitempty"`
	Why      string `json:"why,omitempty"`  // of a process: tmp, deleted or shell
	Port     string `json:"port,omitempty"` // tcp/8080
	Address  string `json:"address,omitempty"`
	Path     string `json:"path,omitempty"`
	Change   string `json:"change,omitempty"`
}

// standing is one alert of a machine while it lasts.
type standing struct {
	Since   time.Time `json:"since"`
	Last    time.Time `json:"last"` // when Beacon received the last event that joined it
	Count   int       `json:"count"`
	Samples []sample  `json:"samples"` // the latest, at most maxSamples
	Hint    string    `json:"hint,omitempty"`
}

func (s *standing) lingers(alert string) time.Duration {
	if alert == AlertBrute {
		return bruteLingers
	}
	return quiet
}

// standingKey names a machine's alert: the detection and, where one has two, the severity.
func standingKey(alert, severity string) string { return alert + "/" + severity }

func keyAlert(k string) (alert, severity string) {
	alert, severity, _ = strings.Cut(k, "/")
	return alert, severity
}

// severityOf is the severity of a detection; a watched file's depends on the file.
func severityOf(alert string) string {
	switch alert {
	case AlertLogin, AlertProcess:
		return "critical"
	case AlertBrute:
		return "info"
	}
	return "warning"
}

// join adds an event to the machine's alert of a detection, which begins with it if there is none.
func (h *host) join(alert, severity string, now time.Time, x sample, hint string) {
	if h.Standing == nil {
		h.Standing = map[string]*standing{}
	}
	k := standingKey(alert, severity)
	st := h.Standing[k]
	if st == nil {
		st = &standing{Since: now}
		h.Standing[k] = st
		h.began = true
	}
	st.Last, st.Hint = now, hint
	st.Count++
	if alert == AlertBrute { // one line for each address, the latest
		st.Samples = slices.DeleteFunc(st.Samples, func(o sample) bool { return o.Source == x.Source })
	}
	if st.Samples = append(st.Samples, x); len(st.Samples) > maxSamples {
		st.Samples = slices.Delete(st.Samples, 0, len(st.Samples)-maxSamples)
	}
	h.changed = true
}

// judge takes one event of a machine: what it teaches about the machine, and the detection it joins, if any,
// with that alert's severity.
func (h *host) judge(name string, e cleaned, now time.Time, r *rules, o origin) (alert, severity string) {
	failures := 0
	switch e.Kind {
	case targets.EventLogin:
		alert, failures = h.judgeLogin(e, r, o)
	case targets.EventProcess:
		if why := suspicious(e, r); why != "" && !r.off[AlertProcess] {
			alert = AlertProcess
		}
	case targets.EventPort:
		alert = h.judgePort(name, e, r)
	case targets.EventFile:
		if !r.off[AlertFile] {
			alert = AlertFile
		}
	}
	if alert == "" {
		return "", ""
	}
	severity = severityOf(alert)
	if alert == AlertFile && criticalFile(e.Path) {
		severity = "critical"
	}
	hint, x := "", sampleOf(e, r)
	if alert == AlertLogin {
		if hint, x.Failures = o.hint(), failures; failures > 0 {
			hint = hintFailures
		}
	}
	h.join(alert, severity, now, x, hint)
	return alert, severity
}

func sampleOf(e cleaned, r *rules) sample {
	x := sample{At: e.At}
	switch e.Kind {
	case targets.EventLogin:
		x.Source = e.Source
		if e.Result == "accepted" { // the user of a login that failed may be a password somebody typed there
			x.User, x.Method = e.User, e.Method
		}
	case targets.EventProcess:
		x.User, x.Process, x.Comm, x.Parent, x.Why = e.User, short(executable(e)), e.Comm, e.Parent, suspicious(e, r)
	case targets.EventPort:
		x.Port, x.Address, x.Process, x.Initial = e.Protocol+"/"+strconv.Itoa(e.Port), e.Address, e.Process, e.Initial
	case targets.EventFile:
		x.Path, x.Change = short(e.Path), e.Change
	}
	return x
}

// short cuts a path to what an alert carries of it.
func short(s string) string {
	const limit = 160
	if r := []rune(s); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}

// hintFailures marks an UnexpectedLogin whose latest login came after failed ones from its address.
const hintFailures = "failures"

// judgeLogin is the detection a login joins. One that failed is counted for its address, and joins
// LoginBruteForce when it is the tenth within the window or comes while there are as many. One that was
// accepted joins UnexpectedLogin when its address is not known, or when that many failed from it within the
// hour before, whoever the address is known as: failures says how many.
func (h *host) judgeLogin(e cleaned, r *rules, o origin) (alert string, failures int) {
	known := o.own(e.addr, e.CertCA) || r.trusts(e.addr)
	key := sourceKey(e)
	if e.Result == "accepted" {
		if !remote(e) || r.off[AlertLogin] {
			return "", 0
		}
		if !o.own(netip.Addr{}, e.CertCA) { // a certificate of Beacon's authority is Beacon, whatever the address did
			if n := h.failuresBefore(key, e.At); n > 0 {
				return AlertLogin, n
			}
		}
		if known {
			return "", 0
		}
		return AlertLogin, 0
	}
	if !remote(e) || key == "" {
		return "", 0
	}
	if reached := h.failed(key, e.At, e.User); !reached || known || r.off[AlertBrute] {
		return "", 0
	}
	return AlertBrute, 0
}

// executable is a process's executable as it is judged: without the mark the kernel puts after one that was
// deleted.
func executable(e cleaned) string { return strings.TrimSuffix(e.Exe, " (deleted)") }

// suspicious says why a process that started is: tmp (it runs from a temporary directory), deleted (its
// executable is gone) or shell (a server started a shell); empty when it is not, or is left out.
func suspicious(e cleaned, r *rules) string {
	exe := executable(e)
	base := exe[strings.LastIndexByte(exe, '/')+1:]
	for _, p := range builtinIgnored {
		if strings.HasPrefix(exe, p) {
			return ""
		}
	}
	if r.ignores(e.Comm, exe) {
		return ""
	}
	if at := path.Clean(exe); strings.HasPrefix(exe, "/") {
		for _, dir := range tempDirs {
			if strings.HasPrefix(at, dir) {
				return "tmp"
			}
		}
	}
	if e.DeletedExe || exe != e.Exe {
		return "deleted"
	}
	if (shells[e.Comm] || shells[base]) && server(e.Parent) && !r.ignores(e.Parent, "") {
		return "shell"
	}
	return ""
}

// server reports whether a process's name is one of servers, or one of them with a version after it.
func server(name string) bool {
	for _, s := range servers {
		if rest, ok := strings.CutPrefix(name, s); ok && (rest == "" || strings.Trim(rest, "0123456789.-") == "") {
			return true
		}
	}
	return false
}

// judgePort learns a machine's listening ports and says whether one that opened is new to it.
func (h *host) judgePort(name string, e cleaned, r *rules) string {
	k := e.Protocol + "/" + strconv.Itoa(e.Port)
	if e.addr.IsValid() && e.addr.IsLoopback() {
		return "" // nobody outside the machine reaches it
	}
	if h.Known == nil {
		h.Known = map[string]bool{}
	}
	learn := func() {
		if !h.Known[k] && len(h.Known) < maxKnown {
			h.Known[k], h.changed = true, true
		}
	}
	if e.Change == "closed" {
		if _, strange := h.Strange[k]; strange {
			delete(h.Strange, k)
			h.changed = true
		} else {
			learn() // it listened before a collector first looked that sends no port then
		}
		return ""
	}
	switch {
	case e.At.Before(h.First.Add(learning)):
		learn()
	case h.Known[k] || r.allows(name, e.Protocol, e.Port):
	default:
		if h.Strange == nil {
			h.Strange = map[string]time.Time{}
		}
		if _, had := h.Strange[k]; had || len(h.Strange) < maxStrange {
			h.Strange[k], h.changed = e.At, true
		}
		if !r.off[AlertPort] {
			return AlertPort
		}
	}
	return ""
}

// excepted reports whether what an alert showed of an event is left out as the settings are now: the address
// was made a trusted source, the process ignored, the port allowed.
func excepted(alert, name string, x sample, r *rules, o origin) bool {
	switch alert {
	case AlertLogin, AlertBrute:
		if x.Failures > 0 { // no exception holds for a login that followed failed ones
			return false
		}
		a, ok := address(x.Source)
		return ok && (o.own(a, "") || r.trusts(a))
	case AlertProcess:
		return r.ignores(x.Comm, x.Process) || x.Why == "shell" && r.ignores(x.Parent, "")
	case AlertPort:
		protocol, port, _ := strings.Cut(x.Port, "/")
		n, _ := strconv.Atoi(port)
		return r.allows(name, protocol, n)
	}
	return false
}

// ---- the settings, as the detections read them

// rules are the exceptions and the switches of the settings.
type rules struct {
	off     map[string]bool
	trusted []netip.Prefix
	ignore  []string
	ports   map[string][]config.PortRule
}

func (r *rules) trusts(a netip.Addr) bool {
	return a.IsValid() && slices.ContainsFunc(r.trusted, func(p netip.Prefix) bool { return p.Contains(a) })
}

// ignores reports whether security.ignore_processes names a process: by its name, by the name of its
// executable, or by a pattern for the executable's path.
func (r *rules) ignores(comm, exe string) bool {
	base := exe[strings.LastIndexByte(exe, '/')+1:]
	for _, p := range r.ignore {
		switch {
		case !strings.Contains(p, "/"):
			// the kernel keeps the first 15 characters of a name
			if p == comm && comm != "" || p == base && base != "" || len(p) > 15 && p[:15] == comm {
				return true
			}
		case exe == "":
		case strings.HasSuffix(p, "/"):
			if strings.HasPrefix(path.Clean(exe)+"/", p) {
				return true
			}
		default:
			if ok, _ := path.Match(p, exe); ok {
				return true
			}
		}
	}
	return false
}

func (r *rules) allows(machine, protocol string, port int) bool {
	for _, of := range []string{config.EveryMachine, machine} {
		if slices.ContainsFunc(r.ports[of], func(p config.PortRule) bool { return p.Allows(protocol, port) }) {
			return true
		}
	}
	return false
}

// ---- the alerts in words

// Beacon's own titles for these alerts (internal/bridge/own_alerts_security.go) go by the summaries as they
// are written here, and by the annotations beside them: the latest event's user, source, process, port or
// path, how many events joined, and a hint at what the owner has to set. All of it is what a machine said,
// cleaned and cut, and is told as data.

// notifyAtOnce marks an alert as one people are told of without the group wait. It is the one place these
// alerts say so: router.Postable gets GroupWait for that (a *time.Duration that Beacon's own senders set),
// and until it has it the routing's group_wait holds.
func notifyAtOnce(p *router.Postable) {
	_ = p // p.GroupWait = new(time.Duration)
}

// postable is the alert of a machine's standing one.
func postable(machine, k string, st *standing) router.Postable {
	alert, severity := keyAlert(k)
	p := router.Postable{
		Labels:      map[string]string{"alertname": alert, "severity": severity, "machine": machine, "service": machine},
		Annotations: map[string]string{"count": strconv.Itoa(st.Count)},
	}
	var x sample
	if n := len(st.Samples); n > 0 {
		x = st.Samples[n-1]
	}
	set := func(name, value string) {
		if value != "" {
			p.Annotations[name] = value
		}
	}
	more := ""
	if st.Count > 1 {
		more = fmt.Sprintf(" %d events joined this alert; the security events of the machine have each.", st.Count)
	}
	switch alert {
	case AlertLogin:
		set("user", x.User)
		set("source", x.Source)
		set("method", x.Method)
		set("hint", st.Hint)
		p.Annotations["summary"] = "Unexpected login on " + machine
		what := "If the address is one of yours, add it to security.trusted_sources, and this alert ends."
		switch st.Hint {
		case hintGateway:
			what = "The machine is reached through a gateway, whose address as the machine sees it Beacon may not know: if this is it, add it to " +
				"security.trusted_sources, and this alert ends."
		case hintUnknown:
			what = "Beacon does not know the address its own logins to machines come from: if this is it, set ssh.source_addresses; if it is " +
				"another address of yours, add it to security.trusted_sources. This alert then ends."
		}
		p.Annotations["description"] = fmt.Sprintf("%s signed in from %s (%s), which is neither Beacon nor a trusted source. %s%s",
			quoted(x.User), quoted(x.Source), quoted(x.Method), what, more)
		if x.Failures > 0 {
			p.Annotations["failures"] = strconv.Itoa(x.Failures)
			p.Annotations["description"] = fmt.Sprintf("%s signed in from %s (%s) after %d logins from that address failed within the hour "+
				"before: a password may have been guessed. No exception holds for such a login, a trusted source among them. Check with whoever "+
				"uses the account, and end the alert when it was theirs.%s", quoted(x.User), quoted(x.Source), quoted(x.Method), x.Failures, more)
		}
	case AlertBrute:
		set("source", x.Source)
		set("sources", strings.Join(sources(st.Samples), ", "))
		p.Annotations["summary"] = "Login brute force on " + machine
		p.Annotations["description"] = fmt.Sprintf("At least 10 logins from %s failed within 5 minutes. A login accepted from that address "+
			"within an hour of the last raises UnexpectedLogin, trusted or not.%s", quoted(x.Source), more)
	case AlertProcess:
		set("user", x.User)
		set("process", x.Process)
		set("parent", x.Parent)
		set("why", x.Why)
		p.Annotations["summary"] = "Suspicious process on " + machine
		why := "started from a temporary directory"
		switch x.Why {
		case "deleted":
			why = "runs from an executable that is no longer on the disk"
		case "shell":
			why = "is a shell that " + quoted(x.Parent) + " started"
		}
		p.Annotations["description"] = fmt.Sprintf("%s %s, as %s. If that is its work, add it to security.ignore_processes, and this alert ends.%s",
			quoted(x.Process), why, quoted(x.User), more)
	case AlertPort:
		set("port", x.Port)
		set("address", x.Address)
		set("process", x.Process)
		p.Annotations["summary"] = "New listening port on " + machine
		since := "which did not listen in the machine's first 24 hours with a collector"
		if x.Initial {
			p.Annotations["initial"] = "true"
			since = "which listened when the collector started and had not before: it was opened while no collector ran"
		}
		p.Annotations["description"] = fmt.Sprintf("%s listens on %s (%s), %s. If it is expected, add it to security.allowed_ports, and this "+
			"alert ends.%s", quoted(x.Process), x.Port, quoted(x.Address), since, more)
	case AlertFile:
		set("path", x.Path)
		set("change", x.Change)
		p.Annotations["summary"] = "Watched file changed on " + machine
		p.Annotations["description"] = fmt.Sprintf("%s was %s. The machine's command records say who worked there at that time.%s", quoted(x.Path), x.Change, more)
	}
	notifyAtOnce(&p)
	return p
}

// quoted marks text a machine said as that, in a sentence Beacon writes.
func quoted(s string) string {
	if s == "" {
		return "(unknown)"
	}
	return `"` + s + `"`
}

func sources(of []sample) []string {
	var out []string
	for _, x := range of {
		if x.Source != "" && !slices.Contains(out, x.Source) {
			out = append(out, x.Source)
		}
	}
	return out
}
