package hostevents

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/targets"
)

// Process starts. The kernel's proc connector tells of every exec as it happens (connector_linux.go);
// it is for an account with CAP_NET_ADMIN in the machine's first network and PID namespaces. Where the
// collector may not use it, it lists /proc once a collection cycle and sends the processes that were
// not there the cycle before. That way misses a process that started and ended between two cycles, and
// a program a running process replaced itself with (exec without fork), which keeps its process ID;
// and what it sends is as late as the collection interval.
//
// Either way a process is described from /proc after the fact: one that ended at once is sent with
// what was still readable, or not at all.

// firstPIDNamespaceLink is what /proc/self/ns/pid links to in the machine's first PID namespace: the kernel
// gives that one a number of its own (PROC_PID_INIT_INO), the same on every machine.
const firstPIDNamespaceLink = "pid:[4026531836]"

// isFirstPIDNamespace reports whether link, read from /proc/self/ns/pid, names the machine's first PID
// namespace. The proc connector tells of processes by their IDs there, whoever listens: a collector in
// a container that shares the machine's network hears them and finds none of them in its own /proc, so
// it reads /proc once a cycle instead. The NSpid line of /proc/self/status does not tell: it lists a
// process's IDs from the reader's namespace downwards, which is one ID for a process that reads its own.
func isFirstPIDNamespace(link string) bool {
	return link == firstPIDNamespaceLink
}

// procScan is the cycle's memory of the processes: each one's start time, by ID.
type procScan struct {
	seen    map[int]uint64
	started bool
}

// runProcesses listens to the proc connector until ctx ends. When it cannot, the cycle's scan takes over.
func (c *Collector) runProcesses(ctx context.Context) {
	for ctx.Err() == nil {
		err := procConnector(ctx, func() {
			c.connector.Store(true)
			c.setStatus(KindProcesses, "connector", true, false, "collecting process starts from the kernel's proc connector")
		}, c.started)
		c.connector.Store(false)
		if ctx.Err() != nil {
			return
		}
		c.setStatus(KindProcesses, "proc", true, true,
			"cannot use the kernel's proc connector: process starts are read from /proc once a cycle, which misses processes that end within one; the unit gives the collector CAP_NET_ADMIN for it",
			"err", errText(err))
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Minute): // it may be given leave later
		}
	}
}

// started sends the start of the process pid, unless process starts come faster than they are sent.
func (c *Collector) started(pid int) {
	if !c.limit.allow(c.now()) {
		c.dropped.Add(1)
		return
	}
	if e, ok := c.describe(pid); ok {
		c.emit(e)
	}
}

// cycleProcesses sends the processes that were not there the cycle before; none on the first cycle.
func (c *Collector) cycleProcesses() {
	ents, err := os.ReadDir(c.ProcRoot)
	if err != nil {
		c.setStatus(KindProcesses, "none", false, false, "cannot collect process starts: /proc cannot be read", "err", err.Error())
		return
	}
	ps := &c.scan
	cur := make(map[int]uint64, len(ps.seen))
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		start, ok := startTime(c.readProc(e.Name() + "/stat"))
		if !ok {
			continue
		}
		cur[pid] = start
		if was, had := ps.seen[pid]; ps.started && (!had || was != start) {
			c.started(pid)
		}
	}
	ps.seen, ps.started = cur, true
}

// startTime is a process's start time from its stat line, in clock ticks since the machine booted.
func startTime(b []byte) (uint64, bool) {
	end := bytes.LastIndexByte(b, ')')
	if end < 0 {
		return 0, false
	}
	f := strings.Fields(string(b[end+1:]))
	if len(f) < 20 {
		return 0, false
	}
	n, err := strconv.ParseUint(f[19], 10, 64)
	return n, err == nil
}

// describe reads what /proc says of a process. It reports false when nothing of it could be read.
func (c *Collector) describe(pid int) (targets.Event, bool) {
	dir := strconv.Itoa(pid)
	e := targets.Event{Kind: targets.EventProcess, PID: pid}
	e.Comm = strings.TrimSpace(string(c.readProc(dir + "/comm")))
	e.Cmdline = cutCmdline(c.readProc(dir + "/cmdline"))
	for l := range strings.Lines(string(c.readProc(dir + "/status"))) {
		key, v, _ := strings.Cut(l, ":")
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		switch key {
		case "PPid":
			e.PPID, _ = strconv.Atoi(f[0])
		case "Uid":
			e.User = c.userName(f[0])
		}
	}
	if exe, err := os.Readlink(filepath.Join(c.ProcRoot, dir, "exe")); err == nil {
		if rest, deleted := strings.CutSuffix(exe, " (deleted)"); deleted {
			exe, e.DeletedExe = rest, true
		}
		e.Exe = exe
	}
	if e.PPID > 0 {
		e.Parent = strings.TrimSpace(string(c.readProc(strconv.Itoa(e.PPID) + "/comm")))
	}
	return e, e.Comm != "" || e.Cmdline != "" || e.Exe != ""
}

// cutCmdline is a command line as a person writes it, the arguments joined by spaces, cut at
// targets.MaxCmdline bytes on a character's boundary.
func cutCmdline(b []byte) string {
	b = bytes.TrimRight(b, "\x00")
	if len(b) > targets.MaxCmdline*2 {
		b = b[:targets.MaxCmdline*2]
	}
	s := strings.ToValidUTF8(string(bytes.ReplaceAll(b, []byte{0}, []byte{' '})), "\uFFFD")
	if len(s) <= targets.MaxCmdline {
		return s
	}
	n := targets.MaxCmdline
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
