package hostmetrics

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/targets"
)

// machine is a fixture /proc tree of a small machine, with the files every plugin reads.
func machine() map[string]string {
	return map[string]string{
		"stat": "cpu  300 0 200 10000 50 0 10 0 0 0\ncpu0 150 0 100 5000 25 0 5 0 0 0\ncpu1 150 0 100 5000 25 0 5 0 0 0\n" +
			"intr 987654 1 2 3\nctxt 123456\nbtime 1793400000\nprocesses 4321\nprocs_running 3\nprocs_blocked 1\n",
		"meminfo": "MemTotal:        1999972 kB\nMemFree:          100000 kB\nMemAvailable:     512000 kB\nBuffers:           10 kB\n" +
			"Cached:          200000 kB\nSwapCached:            4 kB\nActive:           300000 kB\nActive(anon):     100 kB\nSwapTotal:             0 kB\nSwapFree:              0 kB\n" +
			"Slab:              5000 kB\nHugePages_Total:       0\n",
		"loadavg": "0.17 0.08 0.02 1/123 4567\n",
		"net/dev": "Inter-|   Receive                                                |  Transmit\n" +
			" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n" +
			"    lo: 100 1 0 0 0 0 0 0 100 1 0 0 0 0 0 0\n" +
			"  eth0: 123456 789 1 2 0 0 0 0 654321 987 3 4 0 0 0 0\n" +
			"veth1a2b: 5 5 0 0 0 0 0 0 5 5 0 0 0 0 0 0\n",
		"diskstats":                            "   8       0 sda 100 0 2000 50 200 0 4000 80 7 1500 130 0 0 0 0\n   8       1 sda1 1 0 2 0 0 0 0 0 0 0 0 0 0 0 0\n",
		"pressure/cpu":                         "some avg10=0.00 avg60=0.00 avg300=0.00 total=2500000\n",
		"sys/fs/file-nr":                       "1632\t0\t9223372036854775807\n",
		"vmstat":                               "nr_free_pages 1\npgpgin 10\npgpgout 20\npswpin 1\npswpout 2\npgfault 300\npgmajfault 4\noom_kill 5\npgscan_kswapd 9\n",
		"net/snmp":                             "Ip: Forwarding DefaultTTL\nIp: 1 64\nTcp: RtoAlgorithm ActiveOpens PassiveOpens CurrEstab InSegs OutSegs RetransSegs InErrs OutRsts\nTcp: 1 11 22 7 1000 900 33 0 2\nUdp: InDatagrams NoPorts InErrors OutDatagrams\nUdp: 50 1 0 60\n",
		"net/netstat":                          "TcpExt: SyncookiesSent ListenOverflows ListenDrops TCPSynRetrans\nTcpExt: 0 3 4 6\nIpExt: InOctets\nIpExt: 1\n",
		"net/sockstat":                         "sockets: used 150\nTCP: inuse 12 orphan 0 tw 3 alloc 14 mem 2\nUDP: inuse 4 mem 1\nRAW: inuse 0\n",
		"sys/net/netfilter/nf_conntrack_count": "120\n",
		"sys/net/netfilter/nf_conntrack_max":   "65536\n",
		"sys/kernel/pid_max":                   "4194304\n",
		"sys/kernel/threads-max":               "15000\n",
		// pid (comm) state ppid pgrp session tty tpgid flags minflt cminflt majflt cmajflt utime stime cutime cstime prio nice threads itreal start vsize rss
		"1/stat":      "1 (systemd) S 0 1 1 0 -1 0 0 0 0 0 100 50 0 0 20 0 1 0 10 1000 500 0\n",
		"100/stat":    "100 (nginx) S 1 100 100 0 -1 0 0 0 0 0 200 100 0 0 20 0 1 0 2000 1000 1000 0\n",
		"101/stat":    "101 (nginx) R 100 100 100 0 -1 0 0 0 0 0 400 100 0 0 20 0 4 0 3000 1000 2000 0\n",
		"200/stat":    "200 (java) S 1 200 200 0 -1 0 0 0 0 0 1000 500 0 0 20 0 40 0 5000 1000 50000 0\n",
		"200/cmdline": "java\x00-jar\x00/opt/app/orders.jar\x00",
		"201/stat":    "201 (java) S 1 201 201 0 -1 0 0 0 0 0 10 5 0 0 20 0 20 0 6000 1000 30000 0\n",
		"201/cmdline": "java\x00-jar\x00/opt/app/billing.jar\x00",
		"300/stat":    "300 (a b) c) Z 1 300 300 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 7000 0 0 0\n",
		"self/mounts": "proc /proc proc rw 0 0\n",
		"not-a-pid/x": "",
		"100/fd/0":    "", "100/fd/1": "", "101/fd/0": "",
		"200/fd/0": "", "200/fd/1": "", "200/fd/2": "",
	}
}

func text(t *testing.T, c *Collector) string {
	t.Helper()
	var buf bytes.Buffer
	if err := probe.WriteSamples(&buf, c.Collect()); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func names(out string) []string {
	var ns []string
	for l := range strings.Lines(out) {
		if strings.HasPrefix(l, "#") {
			continue
		}
		n := l[:strings.IndexAny(l, "{ ")]
		if !slices.Contains(ns, n) {
			ns = append(ns, n)
		}
	}
	return ns
}

func wants(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w+"\n") {
			t.Errorf("missing %q in\n%s", w, out)
		}
	}
}

// TestWithoutAConfigurationNothingIsAdded: a collector that was sent no collection configuration (an
// older gateway) reports the metrics it always did and none of the plugins' that came with it.
func TestWithoutAConfigurationNothingIsAdded(t *testing.T) {
	c := &Collector{ProcRoot: fake(t, machine()), SysRoot: t.TempDir()}
	got := names(text(t, c))
	for _, n := range got {
		for _, added := range []string{"node_filefd", "node_vmstat", "node_netstat", "node_sockstat", "node_nf_conntrack", "node_procs", "node_processes",
			"namedprocess", "node_systemd", "node_cpu_online", "node_context", "node_forks", "node_intr", "node_memory_Active", "node_memory_Slab",
			"node_disk_io_now", "node_disk_read_time", "node_filesystem_files", "node_filesystem_readonly", "node_filesystem_device_error"} {
			if strings.HasPrefix(n, added) {
				t.Errorf("%s is reported without a configuration", n)
			}
		}
	}
	for _, n := range []string{"node_cpu_seconds_total", "node_memory_MemAvailable_bytes", "node_load1", "node_network_receive_bytes_total",
		"node_disk_io_time_seconds_total", "node_pressure_cpu_waiting_seconds_total", "node_time_seconds", "node_boot_time_seconds"} {
		if !slices.Contains(got, n) {
			t.Errorf("%s is missing: %v", n, got)
		}
	}
	if out := text(t, c); !strings.Contains(out, `device="veth1a2b"`) {
		t.Error("every device but lo was reported before there was a configuration")
	}
}

func TestPlugins(t *testing.T) {
	c := &Collector{ProcRoot: fake(t, machine()), SysRoot: fake(t, map[string]string{"devices/system/cpu/cpu1/online": "0\n"})}
	c.Configure(&targets.Collection{})
	out := text(t, c)
	wants(t, out,
		`node_cpu_online{cpu="0"} 1`, `node_cpu_online{cpu="1"} 0`,
		"node_context_switches_total 123456", "node_forks_total 4321", "node_procs_running 3", "node_procs_blocked 1", "node_intr_total 987654",
		"node_memory_Active_bytes 3.072e+08", "node_memory_Slab_bytes 5.12e+06", "node_memory_SwapCached_bytes 4096",
		`node_disk_io_now{device="sda"} 7`, `node_disk_read_time_seconds_total{device="sda"} 0.05`, `node_disk_io_time_weighted_seconds_total{device="sda"} 0.13`,
		"node_filefd_allocated 1632", "node_filefd_maximum 9.223372036854776e+18",
		"node_vmstat_oom_kill 5", "node_vmstat_pgmajfault 4", "node_vmstat_pswpin 1", "node_vmstat_pswpout 2",
		"node_netstat_Tcp_CurrEstab 7", "node_netstat_Tcp_RetransSegs 33", "node_netstat_Tcp_ActiveOpens 11", "node_netstat_Tcp_PassiveOpens 22",
		"node_netstat_TcpExt_ListenDrops 4", "node_netstat_TcpExt_ListenOverflows 3", "node_netstat_Udp_NoPorts 1",
		"node_sockstat_sockets_used 150", "node_sockstat_TCP_inuse 12", "node_sockstat_TCP_tw 3", "node_sockstat_TCP_alloc 14", "node_sockstat_UDP_inuse 4",
		"node_nf_conntrack_entries 120", "node_nf_conntrack_entries_limit 65536",
		"node_processes_pids 6", "node_processes_threads 67", `node_processes_state{state="S"} 4`, `node_processes_state{state="R"} 1`, `node_processes_state{state="Z"} 1`,
		"node_processes_max_processes 4.194304e+06", "node_processes_max_threads 15000",
	)
	for _, not := range []string{"Active(anon)", "HugePages", "pgscan_kswapd", "nr_free_pages", "IpExt", "RAW", "Ip_", `device="veth1a2b"`, "UDP_mem", "node_systemd"} {
		if strings.Contains(out, not) {
			t.Errorf("%s should not be reported", not)
		}
	}
}

func TestPluginsAreSwitchedOffByName(t *testing.T) {
	c := &Collector{ProcRoot: fake(t, machine()), SysRoot: t.TempDir()}
	off := map[string]bool{}
	for _, p := range targets.Plugins {
		off[p] = false
	}
	c.Configure(&targets.Collection{Plugins: off})
	for _, n := range names(text(t, c)) {
		if n != "node_uname_info" { // the machine's identity, always there where the system call exists
			t.Errorf("%s is reported with every plugin off", n)
		}
	}
	for plugin, metric := range map[string]string{"cpu": "node_cpu_seconds_total", "memory": "node_memory_MemTotal_bytes", "disk": "node_disk_io_now",
		"network": "node_network_receive_bytes_total", "pressure": "node_pressure_cpu_waiting_seconds_total", "time": "node_boot_time_seconds",
		"filefd": "node_filefd_allocated", "vmstat": "node_vmstat_oom_kill", "netstat": "node_netstat_Tcp_CurrEstab", "sockstat": "node_sockstat_TCP_inuse",
		"conntrack": "node_nf_conntrack_entries", "stat": "node_procs_running", "processes": "node_processes_pids"} {
		only := map[string]bool{}
		for _, p := range targets.Plugins {
			only[p] = p == plugin
		}
		c.Configure(&targets.Collection{Plugins: only})
		if got := names(text(t, c)); !slices.Contains(got, metric) {
			t.Errorf("plugin %s alone: %s is missing in %v", plugin, metric, got)
		}
	}
}

func TestProcessGroups(t *testing.T) {
	root := fake(t, machine())
	c := &Collector{ProcRoot: root, SysRoot: t.TempDir()}
	c.Configure(&targets.Collection{Processes: []targets.Process{
		{Name: "nginx", Comm: "nginx"},
		{Name: "orders", Comm: "java", Cmdline: "orders.jar"},
		{Name: "redis-server"},         // by its name, and not running
		{Name: "nginx", Comm: "other"}, // a name twice: the first counts
	}})
	out := text(t, c)
	page := float64(os.Getpagesize())
	wants(t, out,
		`namedprocess_namegroup_num_procs{groupname="nginx"} 2`,
		`namedprocess_namegroup_cpu_seconds_total{groupname="nginx",mode="user"} 6`,
		`namedprocess_namegroup_cpu_seconds_total{groupname="nginx",mode="system"} 2`,
		fmt.Sprintf(`namedprocess_namegroup_memory_bytes{groupname="nginx",memtype="resident"} %g`, 3000*page),
		`namedprocess_namegroup_num_threads{groupname="nginx"} 5`,
		`namedprocess_namegroup_open_filedesc{groupname="nginx"} 3`,
		`namedprocess_namegroup_oldest_start_time_seconds{groupname="nginx"} 1.79340002e+09`,
		`namedprocess_namegroup_num_procs{groupname="orders"} 1`,
		`namedprocess_namegroup_cpu_seconds_total{groupname="orders",mode="user"} 10`,
		`namedprocess_namegroup_num_procs{groupname="redis-server"} 0`,
		`namedprocess_namegroup_cpu_seconds_total{groupname="redis-server",mode="user"} 0`,
		// the groups by comm: java holds both instances; nginx is taken by the configured group
		`namedprocess_namegroup_num_procs{groupname="java"} 2`,
		`namedprocess_namegroup_num_procs{groupname="systemd"} 1`,
		`namedprocess_namegroup_num_procs{groupname="a b) c"} 1`,
	)
	if strings.Contains(out, `namedprocess_namegroup_oldest_start_time_seconds{groupname="redis-server"}`) {
		t.Error("a group without a process has no oldest start time")
	}
	if n := strings.Count(out, `namedprocess_namegroup_num_procs{groupname="nginx"}`); n != 1 {
		t.Errorf("nginx is reported %d times", n)
	}

	// A process ends and another uses more: the counters go on from where they were, and never fall.
	if err := os.RemoveAll(filepath.Join(root, "100")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "101", "stat"),
		[]byte("101 (nginx) R 100 100 100 0 -1 0 0 0 0 0 450 110 0 0 20 0 4 0 3000 1000 2000 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// a new process with the ID of one that ended is another process: its time counts from nothing
	if err := os.WriteFile(filepath.Join(root, "201", "stat"),
		[]byte("201 (java) S 1 201 201 0 -1 0 0 0 0 0 3 0 0 0 20 0 20 0 9999 1000 30000 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wants(t, text(t, c),
		`namedprocess_namegroup_num_procs{groupname="nginx"} 1`,
		`namedprocess_namegroup_cpu_seconds_total{groupname="nginx",mode="user"} 6.5`,
		`namedprocess_namegroup_cpu_seconds_total{groupname="nginx",mode="system"} 2.1`,
		`namedprocess_namegroup_cpu_seconds_total{groupname="java",mode="user"} 10.13`,
	)
}

// TestProcessGroupsAreBounded: however many different programs run, the groups by comm are topGroups.
func TestProcessGroupsAreBounded(t *testing.T) {
	files := map[string]string{"stat": "btime 1793400000\n"}
	for i := 1; i <= 200; i++ {
		files[fmt.Sprintf("%d/stat", i)] = fmt.Sprintf("%d (prog%d) S 1 1 1 0 -1 0 0 0 0 0 %d 0 0 0 20 0 1 0 10 1000 %d 0\n", i, i, i, 1000-i)
	}
	c := &Collector{ProcRoot: fake(t, files), SysRoot: t.TempDir()}
	c.Configure(&targets.Collection{})
	out := text(t, c)
	if n := strings.Count(out, "namedprocess_namegroup_num_procs{"); n != topGroups {
		t.Fatalf("%d groups, want %d", n, topGroups)
	}
	// the most CPU (prog200) and the most memory (prog1) are both among them
	wants(t, out, `namedprocess_namegroup_num_procs{groupname="prog200"} 1`, `namedprocess_namegroup_num_procs{groupname="prog1"} 1`)
	if n := strings.Count(out, "namedprocess_"); n > topGroups*(seriesPerGroup+6) { // with the HELP and TYPE lines
		t.Errorf("%d lines for the groups", n)
	}
}

// fakeBus answers a connection as the system bus and systemd do: the sign-in, Hello, then ListUnits.
func fakeBus(t *testing.T, units [][2]string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "bus") // a short path: a socket's is limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "bus")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	reply := func(serial uint32, body []byte, sig string) []byte {
		b := []byte{'l', 2, 0, 1}
		b = binary.LittleEndian.AppendUint32(b, uint32(len(body)))
		b = binary.LittleEndian.AppendUint32(b, 77)
		fields := []byte{5, 1, 'u', 0}
		fields = binary.LittleEndian.AppendUint32(fields, serial)
		if sig != "" {
			fields = append(fields, 8, 1, 'g', 0, byte(len(sig)))
			fields = append(append(fields, sig...), 0)
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(len(fields)))
		b = append(b, fields...)
		for len(b)%8 != 0 {
			b = append(b, 0)
		}
		return append(b, body...)
	}
	str := func(b []byte, s string) []byte {
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(len(s)))
		return append(append(b, s...), 0)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				buf := make([]byte, 4096)
				n, _ := conn.Read(buf)
				if !strings.HasPrefix(string(buf[:n]), "\x00AUTH EXTERNAL ") {
					return
				}
				_, _ = conn.Write([]byte("OK 1234deadbeef\r\n"))
				for got := ""; !strings.Contains(got, "ListUnits"); {
					n, err := conn.Read(buf)
					if err != nil {
						return
					}
					got += string(buf[:n])
				}
				// a signal first, as a new connection gets, then Hello's answer, then the units
				signal := []byte{'l', 4, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0}
				_, _ = conn.Write(signal)
				_, _ = conn.Write(reply(1, str(nil, ":1.42"), "s"))
				var arr []byte // relative to its start, which is 8-aligned in the body
				for _, u := range units {
					for len(arr)%8 != 0 {
						arr = append(arr, 0)
					}
					for _, s := range []string{u[0], "a description", "loaded", u[1], "running", "", "/org/freedesktop/systemd1/unit/x"} {
						arr = str(arr, s)
					}
					for len(arr)%4 != 0 {
						arr = append(arr, 0)
					}
					arr = binary.LittleEndian.AppendUint32(arr, 0)
					arr = str(str(arr, ""), "/")
				}
				body := binary.LittleEndian.AppendUint32(nil, uint32(len(arr)))
				body = append(append(body, 0, 0, 0, 0), arr...)
				_, _ = conn.Write(reply(2, body, "a(ssssssouso)"))
			}()
		}
	}()
	return path
}

func TestSystemdUnits(t *testing.T) {
	bus := fakeBus(t, [][2]string{{"nginx.service", "active"}, {"backup.service", "failed"}, {"old.mount", "inactive"}, {"a.service", "failed"}, {"b.timer", "active"}})
	c := &Collector{ProcRoot: t.TempDir(), SysRoot: t.TempDir(), SystemBus: bus}
	c.Configure(&targets.Collection{Plugins: map[string]bool{"systemd": true}})
	out := text(t, c)
	wants(t, out,
		`node_systemd_units{state="active"} 2`, `node_systemd_units{state="failed"} 2`, `node_systemd_units{state="inactive"} 1`, `node_systemd_units{state="activating"} 0`,
		`node_systemd_unit_state{name="a.service",state="failed"} 1`, `node_systemd_unit_state{name="backup.service",state="failed"} 1`,
		`node_scrape_collector_success{collector="systemd"} 1`)
	if strings.Contains(out, `name="nginx.service"`) {
		t.Error("only failed units are reported by name")
	}

	// The plugin is off unless the configuration names it, and a machine without the bus says so.
	c.Configure(&targets.Collection{})
	if strings.Contains(text(t, c), "node_systemd") {
		t.Error("systemd is off by default")
	}
	c = &Collector{ProcRoot: t.TempDir(), SysRoot: t.TempDir(), SystemBus: filepath.Join(t.TempDir(), "none")}
	c.Configure(&targets.Collection{Plugins: map[string]bool{"systemd": true}})
	out = text(t, c)
	wants(t, out, `node_scrape_collector_success{collector="systemd"} 0`)
	if strings.Contains(out, "node_systemd") {
		t.Error("no units without the bus")
	}
}
