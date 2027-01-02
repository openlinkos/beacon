package hostmetrics

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/targets"
)

// The processes plugin: one read of /proc/PID/stat for each process gives the Node Exporter's
// node_processes_* and process-exporter's namedprocess_namegroup_* for two sets of groups. The
// configured ones (targets.Process) are reported whether or not an instance runs, so that a rule can
// fire on none (num_procs == 0). The others are the processes grouped by the kernel's name for them
// (comm), of which the topGroups that used the most CPU in the cycle or hold the most memory are
// reported, for the dashboard. The series are therefore at most
// (targets.MaxProcesses + topGroups) × seriesPerGroup at any time, however many processes run; which
// names the second set holds changes as the machine's load does.
//
// CPU time is counted as process-exporter counts it: each process's increase since the cycle before is
// added to its group's counter, so that the counter does not fall when a process ends.

const (
	topGroups      = 15
	seriesPerGroup = 7   // num_procs, cpu (user, system), memory, open_filedesc, num_threads, oldest_start_time
	maxFDPids      = 512 // processes whose descriptors are counted in a cycle; past it a group's count is left out
	maxComms       = 4096
)

// procState is what the plugin keeps between cycles.
type procState struct {
	seen   map[int]procSeen     // by PID
	byComm map[string]*cpuTotal // CPU ticks counted so far, by comm
	byName map[string]*cpuTotal // and by configured name
	buf    []byte
}

type procSeen struct {
	start, utime, stime uint64
	comm                string
	named               []int // the configured groups it belongs to, by index; nil when not yet matched
	matched             bool
	key                 string // the configuration named was worked out for
}

type cpuTotal struct{ user, system uint64 }

// procStat is what one /proc/PID/stat says.
type procStat struct {
	comm                string
	state               byte
	utime, stime, start uint64
	threads, rss        uint64
}

// parseStat reads a stat line: the name is between the first ( and the last ), since a name may hold both.
func parseStat(b []byte) (procStat, bool) {
	open, end := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
	if open < 0 || end < open {
		return procStat{}, false
	}
	f := strings.Fields(string(b[end+1:]))
	if len(f) < 22 || f[0] == "" {
		return procStat{}, false
	}
	st := procStat{comm: string(b[open+1 : end]), state: f[0][0]}
	for _, x := range []struct {
		i int
		v *uint64
	}{{11, &st.utime}, {12, &st.stime}, {17, &st.threads}, {19, &st.start}, {21, &st.rss}} {
		n, err := strconv.ParseUint(f[x.i], 10, 64)
		if err != nil {
			return procStat{}, false
		}
		*x.v = n
	}
	return st, true
}

// readSmall reads a small file of /proc into the plugin's buffer: one allocation a cycle, not one a process.
func (c *Collector) readSmall(path string) []byte {
	f, err := os.Open(path) //nolint:gosec // under /proc
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	if cap(c.procs.buf) < 8<<10 {
		c.procs.buf = make([]byte, 8<<10)
	}
	buf := c.procs.buf[:cap(c.procs.buf)]
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil
	}
	return buf[:n]
}

// group is one group's sums in a cycle.
type group struct {
	name           string
	procs, threads uint64
	rss            uint64 // pages
	oldest         uint64 // ticks after boot; 0 with no process
	cpu            uint64 // ticks used in the cycle
	pids           []int
}

func (g *group) add(pid int, st procStat, used uint64) {
	g.procs++
	g.threads += st.threads
	g.rss += st.rss
	g.cpu += used
	if g.oldest == 0 || st.start < g.oldest {
		g.oldest = st.start
	}
	g.pids = append(g.pids, pid)
}

// matches reports whether a process belongs to the configured group p.
func matches(p targets.Process, comm string, cmdline func() string) bool {
	want := p.Comm
	if want == "" && p.Cmdline == "" {
		want = p.Name
	}
	if want != "" && comm != want {
		return false
	}
	return p.Cmdline == "" || strings.Contains(cmdline(), p.Cmdline)
}

// configured are the process groups of the configuration the plugin follows: named, each name once, at
// most targets.MaxProcesses.
func configured(cfg *targets.Collection) ([]targets.Process, string) {
	var out []targets.Process
	var key strings.Builder
	seen := map[string]bool{}
	for _, p := range cfg.Processes {
		if p.Name == "" || seen[p.Name] || len(out) == targets.MaxProcesses {
			continue
		}
		seen[p.Name] = true
		out = append(out, p)
		key.WriteString(p.Name + "\x00" + p.Comm + "\x00" + p.Cmdline + "\x01")
	}
	return out, key.String()
}

func (c *Collector) processes(s *samples, boot float64) {
	ents, err := os.ReadDir(c.ProcRoot)
	if err != nil {
		return
	}
	ps := &c.procs
	if ps.seen == nil {
		ps.seen, ps.byComm, ps.byName = map[int]procSeen{}, map[string]*cpuTotal{}, map[string]*cpuTotal{}
	}
	want, key := configured(c.cfg)
	named := make([]group, len(want))
	for i, p := range want {
		named[i].name = p.Name
		if ps.byName[p.Name] == nil {
			ps.byName[p.Name] = &cpuTotal{}
		}
	}
	needCmdline := slices.ContainsFunc(want, func(p targets.Process) bool { return p.Cmdline != "" })

	comms := map[string]*group{}
	states := map[byte]float64{}
	var pids, threads float64
	alive := make(map[int]bool, c.pids)
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		dir := filepath.Join(c.ProcRoot, e.Name())
		st, ok := parseStat(c.readSmall(filepath.Join(dir, "stat")))
		if !ok {
			continue // gone since the directory was listed
		}
		alive[pid] = true
		pids++
		threads += float64(st.threads)
		states[st.state]++

		prev, had := ps.seen[pid]
		same := had && prev.start == st.start
		du, ds := st.utime, st.stime // a process not seen before: all it has used
		if same {
			du, ds = sub(st.utime, prev.utime), sub(st.stime, prev.stime)
		}
		cur := procSeen{start: st.start, utime: st.utime, stime: st.stime, comm: st.comm}
		if same && prev.matched && prev.comm == st.comm && prev.key == key {
			cur.named, cur.matched, cur.key = prev.named, true, key
		} else if len(want) > 0 {
			cmdline := ""
			read := false
			get := func() string {
				if !read && needCmdline {
					cmdline = commandLine(c.readSmall(filepath.Join(dir, "cmdline")))
				}
				read = true
				return cmdline
			}
			for i, p := range want {
				if matches(p, st.comm, get) {
					cur.named = append(cur.named, i)
				}
			}
			cur.matched, cur.key = true, key
		}
		ps.seen[pid] = cur

		g := comms[st.comm]
		if g == nil {
			g = &group{name: st.comm}
			comms[st.comm] = g
		}
		g.add(pid, st, du+ds)
		t := ps.byComm[st.comm]
		if t == nil {
			t = &cpuTotal{}
			ps.byComm[st.comm] = t
		}
		t.user, t.system = t.user+du, t.system+ds
		for _, i := range cur.named {
			named[i].add(pid, st, du+ds)
			t := ps.byName[want[i].Name]
			t.user, t.system = t.user+du, t.system+ds
		}
	}
	c.pids = len(alive)
	for pid := range ps.seen {
		if !alive[pid] {
			delete(ps.seen, pid)
		}
	}
	if len(ps.byComm) > maxComms { // names that came and went: keep the ones that run
		for name := range ps.byComm {
			if comms[name] == nil {
				delete(ps.byComm, name)
			}
		}
	}
	for name := range ps.byName {
		if !slices.ContainsFunc(want, func(p targets.Process) bool { return p.Name == name }) {
			delete(ps.byName, name)
		}
	}

	s.add("node_processes_pids", "gauge", "Number of PIDs", "", pids)
	s.add("node_processes_threads", "gauge", "Allocated threads in system", "", threads)
	for _, st := range slices.Sorted(maps.Keys(states)) {
		s.add("node_processes_state", "gauge", "Number of processes in each state", label("state", string(st)), states[st])
	}
	c.statLine(s, "node_processes_max_processes", "gauge", "Number of max PIDs limit", strings.TrimSpace(string(c.read("sys/kernel/pid_max"))))
	c.statLine(s, "node_processes_max_threads", "gauge", "Limit of threads in the system", strings.TrimSpace(string(c.read("sys/kernel/threads-max"))))

	fdBudget := maxFDPids
	emit := func(g *group, total *cpuTotal) {
		l := label("groupname", g.name)
		s.add("namedprocess_namegroup_num_procs", "gauge", "Number of processes in this group", l, float64(g.procs))
		s.add("namedprocess_namegroup_cpu_seconds_total", "counter", "CPU time in seconds", l+`,mode="user"`, float64(total.user)/userHZ)
		s.add("namedprocess_namegroup_cpu_seconds_total", "counter", "CPU time in seconds", l+`,mode="system"`, float64(total.system)/userHZ)
		s.add("namedprocess_namegroup_memory_bytes", "gauge", "Number of bytes of memory in use", l+`,memtype="resident"`, float64(g.rss)*float64(os.Getpagesize()))
		s.add("namedprocess_namegroup_num_threads", "gauge", "Number of threads", l, float64(g.threads))
		if g.procs > 0 && boot > 0 {
			s.add("namedprocess_namegroup_oldest_start_time_seconds", "gauge", "Start time in seconds since 1970/01/01 of the oldest process in the group", l, boot+float64(g.oldest)/userHZ)
		}
		if fds, ok := c.openFDs(g.pids, &fdBudget); ok {
			s.add("namedprocess_namegroup_open_filedesc", "gauge", "Number of open file descriptors for this group", l, fds)
		}
	}
	taken := map[string]bool{}
	for i := range named {
		taken[named[i].name] = true
		emit(&named[i], ps.byName[named[i].name])
	}
	for _, g := range top(comms, taken) {
		emit(g, ps.byComm[g.name])
	}
}

func sub(a, b uint64) uint64 {
	if a < b {
		return 0
	}
	return a - b
}

// commandLine is a process's command line as a person writes it: the arguments joined by spaces.
func commandLine(b []byte) string {
	return strings.TrimSpace(string(bytes.ReplaceAll(b, []byte{0}, []byte{' '})))
}

// top picks topGroups of the groups by comm, in turn the one that used the most CPU in the cycle and
// the one that holds the most memory, leaving out the names the configured groups took.
func top(comms map[string]*group, taken map[string]bool) []*group {
	byCPU := make([]*group, 0, len(comms))
	for _, g := range comms {
		if !taken[g.name] {
			byCPU = append(byCPU, g)
		}
	}
	byMem := slices.Clone(byCPU)
	slices.SortFunc(byCPU, func(a, b *group) int { return cmp.Or(cmp.Compare(b.cpu, a.cpu), cmp.Compare(a.name, b.name)) })
	slices.SortFunc(byMem, func(a, b *group) int { return cmp.Or(cmp.Compare(b.rss, a.rss), cmp.Compare(a.name, b.name)) })
	var out []*group
	picked := map[*group]bool{}
	for i := 0; i < len(byCPU) && len(out) < topGroups; i++ {
		for _, g := range []*group{byCPU[i], byMem[i]} {
			if !picked[g] && len(out) < topGroups {
				picked[g] = true
				out = append(out, g)
			}
		}
	}
	slices.SortFunc(out, func(a, b *group) int { return cmp.Compare(a.name, b.name) })
	return out
}

// openFDs counts the open file descriptors of pids. It needs leave to read other accounts' processes
// (root, or CAP_SYS_PTRACE with CAP_DAC_READ_SEARCH); without it, or past the cycle's budget, it
// reports false and the group has no count.
func (c *Collector) openFDs(pids []int, budget *int) (float64, bool) {
	if len(pids) == 0 {
		return 0, true
	}
	if len(pids) > *budget {
		return 0, false
	}
	*budget -= len(pids)
	n := 0
	for _, pid := range pids {
		d, err := os.Open(filepath.Join(c.ProcRoot, strconv.Itoa(pid), "fd"))
		if err != nil {
			if os.IsNotExist(err) {
				continue // ended since it was counted
			}
			return 0, false
		}
		names, err := d.Readdirnames(-1)
		_ = d.Close()
		if err != nil {
			return 0, false
		}
		n += len(names)
	}
	return float64(n), true
}
