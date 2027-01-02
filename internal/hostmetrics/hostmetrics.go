// Package hostmetrics reads a machine's metrics from /proc and /sys, with the Prometheus Node Exporter's
// names, so that a machine needs no node_exporter and the standard rules and dashboards apply unchanged.
//
// Without a collection configuration it reads the first, small set: CPU time, memory, load, filesystems,
// network and disk traffic, pressure, time sync, and the heartbeat files of a textfile directory. With
// one (Configure) it runs the collector plugins the configuration switches on (targets.Plugins): those,
// in full, and file descriptors, vmstat, netstat, sockstat, conntrack, the kernel's process counters,
// processes by state and by name (process-exporter's namedprocess_namegroup_*), and systemd's units.
//
// The parsing reads files under a root directory (/proc normally), so it is tested anywhere; the few
// system calls (filesystem sizes, time sync, uname) are in the Linux file. Nothing here needs cgo or
// a library: the systemd plugin speaks D-Bus by hand (systemd.go).
//
// Cardinality is bounded whatever the machine holds: at most maxDevices network devices and as many
// disks and filesystems, targets.MaxProcesses process groups by name and topGroups more for the ones
// that use the most, and maxFailedUnits failed units by name.
package hostmetrics

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/targets"
)

// Collector reads the metrics. ProcRoot is /proc, SysRoot /sys ("" for /sys) and TextfileDir the
// heartbeat directory ("" for none). SystemBus is the system bus's socket for the systemd plugin (""
// for /run/dbus/system_bus_socket).
type Collector struct {
	ProcRoot    string
	SysRoot     string
	TextfileDir string
	SystemBus   string
	Now         func() time.Time

	mu    sync.Mutex
	cfg   *targets.Collection // nil: the first metrics only
	procs procState           // what the processes plugin remembers between cycles (processes.go)
	pids  int                 // processes seen in the last cycle, a hint for the next one's slices
}

// Configure sets the collection configuration; nil goes back to the first metrics.
func (c *Collector) Configure(cfg *targets.Collection) {
	c.mu.Lock()
	c.cfg = cfg
	c.mu.Unlock()
}

// first are the plugins that run without a collection configuration, with the metrics they had then.
var first = map[string]bool{"cpu": true, "memory": true, "filesystem": true, "disk": true, "network": true, "pressure": true, "time": true}

// userHZ is the kernel's clock tick for /proc/stat (100 on every Linux the agent runs on).
const userHZ = 100

// maxDevices bounds the network devices, the disks and the filesystems reported, each.
const maxDevices = 64

func (c *Collector) read(name string) []byte {
	b, err := os.ReadFile(filepath.Join(c.ProcRoot, name)) //nolint:gosec // under /proc
	if err != nil {
		return nil
	}
	return b
}

func (c *Collector) sys(name string) []byte {
	root := c.SysRoot
	if root == "" {
		root = "/sys"
	}
	b, err := os.ReadFile(filepath.Join(root, name)) //nolint:gosec // under /sys
	if err != nil {
		return nil
	}
	return b
}

func lines(b []byte) []string {
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out
}

func num(s string) (float64, bool) {
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func label(kv ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(kv); i += 2 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(kv[i] + `="` + labelEscaper.Replace(strings.ToValidUTF8(kv[i+1], "\uFFFD")) + `"`)
	}
	return b.String()
}

var cpuModes = []string{"user", "nice", "system", "idle", "iowait", "irq", "softirq", "steal"}

// memFirst are the fields of /proc/meminfo reported without a configuration, and memMore the ones the
// memory plugin adds with one: what node-mixin's rules and the Node Exporter Full dashboard read.
var (
	memFirst = map[string]bool{"MemTotal": true, "MemFree": true, "MemAvailable": true, "Buffers": true, "Cached": true, "SwapTotal": true, "SwapFree": true}
	memMore  = map[string]bool{"SwapCached": true, "Active": true, "Inactive": true, "Dirty": true, "Writeback": true, "Shmem": true, "Slab": true,
		"SReclaimable": true, "SUnreclaim": true, "Mapped": true, "PageTables": true, "Committed_AS": true, "CommitLimit": true}
)

// virtualDevice reports a network device that comes and goes with containers: left out with a
// configuration, so that a machine full of containers does not write a series for each.
func virtualDevice(dev string) bool { return strings.HasPrefix(dev, "veth") }

// samples gathers one cycle's samples.
type samples struct{ out []probe.Sample }

func (s *samples) add(name, typ, help, labels string, v float64) {
	s.out = append(s.out, probe.Sample{Name: name, Type: typ, Help: help, Labels: labels, Value: v})
}

// Collect returns every metric it can read; what it cannot read is left out.
func (c *Collector) Collect() []probe.Sample {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	cfg := c.cfg
	on := func(name string) bool {
		if cfg == nil {
			return first[name]
		}
		return cfg.Plugin(name)
	}
	full := cfg != nil
	s := &samples{out: make([]probe.Sample, 0, 256)}
	add := s.add
	if on("time") {
		add("node_time_seconds", "gauge", "System time in seconds since the epoch", "", float64(now().UnixNano())/1e9)
	}

	boot := 0.0
	for _, l := range lines(c.read("stat")) {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		switch {
		case len(f) > 8 && strings.HasPrefix(f[0], "cpu") && f[0] != "cpu":
			if !on("cpu") {
				continue
			}
			for i, mode := range cpuModes {
				if v, ok := num(f[i+1]); ok {
					add("node_cpu_seconds_total", "counter", "Seconds the CPUs spent in each mode", label("cpu", f[0][3:], "mode", mode), v/userHZ)
				}
			}
			if full {
				online := 1.0 // a CPU in /proc/stat is online; cpu0 often has no file to say so
				if b := c.sys("devices/system/cpu/" + f[0] + "/online"); b != nil && strings.TrimSpace(string(b)) == "0" {
					online = 0
				}
				add("node_cpu_online", "gauge", "CPUs that are online and can be scheduled", label("cpu", f[0][3:]), online)
			}
		case f[0] == "btime":
			if v, ok := num(f[1]); ok {
				boot = v
				if on("time") {
					add("node_boot_time_seconds", "gauge", "Node boot time, in unixtime", "", v)
				}
			}
		case !full || !on("stat"):
		case f[0] == "ctxt":
			c.statLine(s, "node_context_switches_total", "counter", "Total number of context switches", f[1])
		case f[0] == "processes":
			c.statLine(s, "node_forks_total", "counter", "Total number of forks", f[1])
		case f[0] == "procs_running":
			c.statLine(s, "node_procs_running", "gauge", "Number of processes in runnable state", f[1])
		case f[0] == "procs_blocked":
			c.statLine(s, "node_procs_blocked", "gauge", "Number of processes blocked waiting for I/O to complete", f[1])
		case f[0] == "intr":
			c.statLine(s, "node_intr_total", "counter", "Total number of interrupts serviced", f[1])
		}
	}

	if on("memory") {
		for _, l := range lines(c.read("meminfo")) {
			key, rest, ok := strings.Cut(l, ":")
			f := strings.Fields(rest)
			if !ok || len(f) == 0 || !memFirst[key] && (!full || !memMore[key]) {
				continue
			}
			if v, ok := num(f[0]); ok {
				add("node_memory_"+key+"_bytes", "gauge", "Memory information field "+key+"_bytes", "", v*1024)
			}
		}
	}

	if on("cpu") {
		if f := strings.Fields(string(c.read("loadavg"))); len(f) >= 3 {
			for i, n := range []string{"node_load1", "node_load5", "node_load15"} {
				if v, ok := num(f[i]); ok {
					add(n, "gauge", strings.Replace(n, "node_load", "Load average over ", 1)+" minutes", "", v)
				}
			}
		}
	}

	if on("network") {
		devices := 0
		for _, l := range lines(c.read("net/dev")) {
			dev, rest, ok := strings.Cut(l, ":")
			dev = strings.TrimSpace(dev)
			f := strings.Fields(rest)
			if !ok || len(f) < 16 || dev == "lo" || full && virtualDevice(dev) {
				continue
			}
			if devices++; devices > maxDevices {
				break
			}
			for _, x := range []struct {
				name string
				i    int
			}{{"receive_bytes", 0}, {"receive_packets", 1}, {"receive_errs", 2}, {"receive_drop", 3}, {"transmit_bytes", 8}, {"transmit_packets", 9}, {"transmit_errs", 10}, {"transmit_drop", 11}} {
				if v, ok := num(f[x.i]); ok {
					add("node_network_"+x.name+"_total", "counter", "Network device statistic "+x.name, label("device", dev), v)
				}
			}
		}
	}

	if on("disk") {
		disks := 0
		for _, l := range lines(c.read("diskstats")) {
			f := strings.Fields(l)
			if len(f) < 14 || !diskRe.MatchString(f[2]) {
				continue
			}
			if disks++; disks > maxDevices {
				break
			}
			for _, x := range diskFields {
				if x.more && !full {
					continue
				}
				if v, ok := num(f[x.i]); ok {
					add("node_disk_"+x.name, x.typ, "Disk statistic "+x.name, label("device", f[2]), v*x.mul)
				}
			}
		}
	}

	if on("pressure") {
		for _, res := range []string{"cpu", "memory", "io"} {
			for _, l := range lines(c.read("pressure/" + res)) {
				f := strings.Fields(l)
				if len(f) < 5 || !strings.HasPrefix(f[4], "total=") {
					continue
				}
				v, ok := num(strings.TrimPrefix(f[4], "total="))
				if !ok {
					continue
				}
				name := map[string]string{"cpu": "node_pressure_cpu_waiting_seconds_total", "memory": "node_pressure_memory_waiting_seconds_total", "io": "node_pressure_io_waiting_seconds_total"}[res]
				if f[0] == "full" {
					name = strings.Replace(name, "waiting", "stalled", 1)
				}
				add(name, "counter", "Pressure stall time ("+res+", "+f[0]+")", "", v/1e6)
			}
		}
	}

	if on("filesystem") {
		s.out = append(s.out, c.filesystems(full)...)
	}
	s.out = append(s.out, c.system(on("time"))...)
	if full {
		c.more(s, on, boot)
	}
	return s.out
}

func (c *Collector) statLine(s *samples, name, typ, help, value string) {
	if v, ok := num(value); ok {
		s.add(name, typ, help, "", v)
	}
}

// diskFields are the columns of /proc/diskstats reported; more marks the ones a configuration adds.
var diskFields = []struct {
	name, typ string
	i         int
	mul       float64
	more      bool
}{
	{"reads_completed_total", "counter", 3, 1, false}, {"read_bytes_total", "counter", 5, 512, false},
	{"writes_completed_total", "counter", 7, 1, false}, {"written_bytes_total", "counter", 9, 512, false},
	{"io_time_seconds_total", "counter", 12, 0.001, false},
	{"read_time_seconds_total", "counter", 6, 0.001, true}, {"write_time_seconds_total", "counter", 10, 0.001, true},
	{"io_now", "gauge", 11, 1, true}, {"io_time_weighted_seconds_total", "counter", 13, 0.001, true},
}

// diskRe matches whole disks, not partitions or virtual devices.
var diskRe = regexp.MustCompile(`^(sd[a-z]+|vd[a-z]+|xvd[a-z]+|nvme\d+n\d+|mmcblk\d+)$`)

// fsTypes are the filesystems worth watching (no tmpfs, overlay, proc …).
var fsTypes = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "f2fs": true, "vfat": true}

// mountPoint is a mount point as the kernel writes it in a mount table, its escapes undone.
func mountPoint(field string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(field)
}

// machineReadOnly says of each mount point of the machine's own mount table, which is that of its first
// process (/proc/1/mounts), whether it is mounted read-only; nil when the collector may not read the table.
// The collector's own table does not say: systemd's ProtectSystem and ProtectHome remount what the service
// sees read-only, so that from inside every filesystem of a healthy machine looks as one the kernel
// remounted after errors. The Node Exporter reads the first process's table for the same reason.
func (c *Collector) machineReadOnly() map[string]bool {
	b := c.read("1/mounts")
	if b == nil {
		return nil
	}
	out := map[string]bool{}
	for _, l := range lines(b) {
		if f := strings.Fields(l); len(f) >= 4 {
			out[mountPoint(f[1])] = slices.Contains(strings.Split(f[3], ","), "ro") // the last mount on a point is the one seen
		}
	}
	return out
}

// readOnly says whether the filesystem at point is read-only on the machine, and whether that is known:
// by the machine's table where it has the mount point, else by what the collector sees itself (own), which
// is believed when it says writable, and when the table was read and has no such mount (a collector in a
// container). A collector that sees it read-only and may not read the machine's table does not know.
func readOnly(machine map[string]bool, point string, own bool) (ro, known bool) {
	if ro, ok := machine[point]; ok {
		return ro, true
	}
	if machine == nil && own {
		return false, false
	}
	return own, true
}

// Mount is a mounted filesystem from /proc/self/mounts.
type Mount struct{ Device, Point, Type string }

// mounts lists the watched filesystems, each mount point once.
func (c *Collector) mounts() []Mount {
	var out []Mount
	seen := map[string]bool{}
	for _, l := range lines(c.read("self/mounts")) {
		f := strings.Fields(l)
		if len(f) < 3 || !fsTypes[f[2]] {
			continue
		}
		point := mountPoint(f[1])
		if seen[point] {
			continue
		}
		seen[point] = true
		out = append(out, Mount{Device: f[0], Point: point, Type: f[2]})
	}
	return out
}

var promLineRe = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*(\{[^}]*\})? [-+0-9.eEInfNa]+( -?[0-9]+)?$`)

// HeartbeatMetric is the one metric of Beacon's own a textfile may hold.
const HeartbeatMetric = "beacon_heartbeat_last_success_timestamp_seconds"

// ownMetric reports whether a sample line names one of the probe's results (probe_…) or a metric of
// Beacon's own (beacon_…) other than a heartbeat, which come from the agent alone, or a name the rule
// engine keeps for itself (one with a colon, a recording rule's, or ALERTS and ALERTS_FOR_STATE): none of
// them comes from a textfile.
func ownMetric(line string) bool {
	name := line
	if i := strings.IndexAny(line, "{ "); i >= 0 {
		name = line[:i]
	}
	return strings.HasPrefix(name, "probe_") || strings.HasPrefix(name, "beacon_") && name != HeartbeatMetric ||
		strings.Contains(name, ":") || name == "ALERTS" || name == "ALERTS_FOR_STATE"
}

// Textfile returns the sample lines of the *.prom files in the textfile directory (comments and anything
// that does not look like a sample are dropped, so one broken file cannot break the whole scrape). A
// line naming a probe's result, a metric of Beacon's own other than a heartbeat or one of the rule
// engine's is dropped too, so that whatever can write the directory cannot make up what the agent itself
// reports or what the rules work out.
func (c *Collector) Textfile() []string {
	if c.TextfileDir == "" {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(c.TextfileDir, "*.prom"))
	var out []string
	for _, f := range files {
		b, err := os.ReadFile(f) //nolint:gosec // inside the textfile directory
		if err != nil {
			continue
		}
		for _, l := range lines(b) {
			if promLineRe.MatchString(l) && !ownMetric(l) {
				out = append(out, l)
			}
		}
	}
	return out
}

// SelfRSS is the resident memory of this process (VmRSS of /proc/self/status), to keep an eye on how
// little the agent uses.
func (c *Collector) SelfRSS() (float64, bool) {
	for _, l := range lines(c.read("self/status")) {
		if v, ok := strings.CutPrefix(l, "VmRSS:"); ok {
			f := strings.Fields(v)
			if len(f) > 0 {
				if kb, ok := num(f[0]); ok {
					return kb * 1024, true
				}
			}
		}
	}
	return 0, false
}
