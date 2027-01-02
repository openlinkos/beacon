package secevents

import (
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
//     among security.trusted_sources. Left out on purpose: su, sudo and a console, which have no address (they
//     are kept and listed); Beacon's own logins (sources.go). Exception: the address in security.trusted_sources.
//   - LoginBruteForce (warning): 10 logins failed on the machine within 5 minutes, by the machine's clock. Left
//     out: failures from Beacon's own addresses and the trusted sources. The alert never names the users tried:
//     people type passwords there. An sshd open to the internet with passwords allowed is tried without end, and
//     the alert stands for it: close it to the internet, allow keys only, or switch the alert off.
//   - SuspiciousProcess (critical): a process started from /tmp, /var/tmp or /dev/shm; one whose executable is
//     no longer on the disk; a shell whose parent is a web server or a database (servers). Left out: what runc
//     starts from its copy in memory, which every container's start is. Exception: security.ignore_processes.
//   - ListeningPortOpened (warning): a port that began to listen and that was not listening in the machine's
//     first 24 hours with a collector. Left out: ports that listen on the loopback interface alone; a port seen
//     closing that was never seen opening (it listened before the collector looked). Exception:
//     security.allowed_ports.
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
	brute        = 10               // failed logins on one machine
	bruteWithin  = 5 * time.Minute  // within this, by the machine's clock
	bruteLingers = 30 * time.Minute // LoginBruteForce stands this long after there were last as many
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

// times are the latest failed logins, as many as the threshold is: it is reached while the first of them is
// within the window of the last.
type times [brute]time.Time

func (t *times) add(at time.Time) { copy(t[:], t[1:]); t[brute-1] = at }

func (t *times) reached(since time.Time) bool { return !t[0].IsZero() && !t[0].Before(since) }

// sample is what an alert shows of one event that joined it.
type sample struct {
	At      time.Time `json:"at"`
	User    string    `json:"user,omitempty"`
	Source  string    `json:"source,omitempty"`
	Method  string    `json:"method,omitempty"`
	Process string    `json:"process,omitempty"` // the executable, or the name
	Comm    string    `json:"comm,omitempty"`
	Parent  string    `json:"parent,omitempty"`
	Why     string    `json:"why,omitempty"`  // of a process: tmp, deleted or shell
	Port    string    `json:"port,omitempty"` // tcp/8080
	Address string    `json:"address,omitempty"`
	Path    string    `json:"path,omitempty"`
	Change  string    `json:"change,omitempty"`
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
	switch e.Kind {
	case targets.EventLogin:
		alert = h.judgeLogin(e, r, o)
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
	hint := ""
	if alert == AlertLogin {
		hint = o.hint()
	}
	h.join(alert, severity, now, sampleOf(e, r), hint)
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
		x.Port, x.Address, x.Process = e.Protocol+"/"+strconv.Itoa(e.Port), e.Address, e.Process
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

// judgeLogin is the detection a login joins: UnexpectedLogin for one accepted from an address that is not
// known, LoginBruteForce for a failure that is the tenth within the window or comes while there are as many.
func (h *host) judgeLogin(e cleaned, r *rules, o origin) string {
	known := o.own(e.addr, e.CertCA) || r.trusts(e.addr)
	if e.Result == "accepted" {
		// su, sudo and a console have no address, and are nobody's arrival from outside.
		if e.Source == "" || e.Service != "" && e.Service != "sshd" && !e.addr.IsValid() || known || r.off[AlertLogin] {
			return ""
		}
		return AlertLogin
	}
	if known {
		return ""
	}
	h.Fails.add(e.At)
	h.changed = true
	if r.off[AlertBrute] || !h.Fails.reached(e.At.Add(-bruteWithin)) {
		return ""
	}
	return AlertBrute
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
			learn() // it listened before the collector first looked, which sends no port then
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
	case AlertBrute:
		set("source", x.Source)
		set("sources", strings.Join(sources(st.Samples), ", "))
		p.Annotations["summary"] = "Login brute force on " + machine
		p.Annotations["description"] = fmt.Sprintf("At least 10 logins failed within 5 minutes, the latest from %s. Look in the machine's "+
			"security events for a login that succeeded after them.%s", quoted(x.Source), more)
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
		p.Annotations["description"] = fmt.Sprintf("%s listens on %s (%s), which did not listen in the machine's first 24 hours with a collector. "+
			"If it is expected, add it to security.allowed_ports, and this alert ends.%s", quoted(x.Process), x.Port, quoted(x.Address), more)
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
