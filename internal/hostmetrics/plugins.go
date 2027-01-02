package hostmetrics

import (
	"strings"
)

// The plugins a collection configuration adds to the first metrics, each a few lines of /proc with the
// Node Exporter's names. Every list of fields is closed: a kernel that has more of them adds no series.

// vmstatFields are the counters of /proc/vmstat reported: the Node Exporter's default selection.
var vmstatFields = map[string]bool{"oom_kill": true, "pgmajfault": true, "pgfault": true, "pswpin": true, "pswpout": true, "pgpgin": true, "pgpgout": true}

// netstatFields are the fields of /proc/net/snmp and /proc/net/netstat reported, by protocol.
var netstatFields = map[string]map[string]bool{
	"Tcp":    {"CurrEstab": true, "RetransSegs": true, "ActiveOpens": true, "PassiveOpens": true, "InSegs": true, "OutSegs": true, "InErrs": true, "OutRsts": true},
	"Udp":    {"InDatagrams": true, "OutDatagrams": true, "InErrors": true, "NoPorts": true},
	"TcpExt": {"ListenDrops": true, "ListenOverflows": true, "TCPSynRetrans": true},
}

// netstatGauges are the ones of them that are gauges; the rest count.
var netstatGauges = map[string]bool{"Tcp_CurrEstab": true}

// sockstatFields are the fields of /proc/net/sockstat reported, by the line's protocol.
var sockstatFields = map[string]map[string]bool{
	"sockets": {"used": true},
	"TCP":     {"inuse": true, "orphan": true, "tw": true, "alloc": true, "mem": true},
	"UDP":     {"inuse": true},
}

// more runs the plugins a configuration adds. boot is the boot time, for the processes' start times.
func (c *Collector) more(s *samples, on func(string) bool, boot float64) {
	if on("filefd") {
		if f := strings.Fields(string(c.read("sys/fs/file-nr"))); len(f) >= 3 {
			c.statLine(s, "node_filefd_allocated", "gauge", "File descriptor statistics: allocated", f[0])
			c.statLine(s, "node_filefd_maximum", "gauge", "File descriptor statistics: maximum", f[2])
		}
	}
	if on("vmstat") {
		for _, l := range lines(c.read("vmstat")) {
			if f := strings.Fields(l); len(f) == 2 && vmstatFields[f[0]] {
				c.statLine(s, "node_vmstat_"+f[0], "untyped", "/proc/vmstat information field "+f[0], f[1])
			}
		}
	}
	if on("netstat") {
		c.netstat(s, "net/snmp")
		c.netstat(s, "net/netstat")
	}
	if on("sockstat") {
		for _, l := range lines(c.read("net/sockstat")) {
			proto, rest, ok := strings.Cut(l, ":")
			want := sockstatFields[proto]
			if !ok || want == nil {
				continue
			}
			f := strings.Fields(rest)
			for i := 0; i+1 < len(f); i += 2 {
				if want[f[i]] {
					c.statLine(s, "node_sockstat_"+proto+"_"+f[i], "gauge", "Number of "+proto+" sockets in state "+f[i], f[i+1])
				}
			}
		}
	}
	if on("conntrack") {
		c.statLine(s, "node_nf_conntrack_entries", "gauge", "Number of currently allocated flow entries for connection tracking",
			strings.TrimSpace(string(c.read("sys/net/netfilter/nf_conntrack_count"))))
		c.statLine(s, "node_nf_conntrack_entries_limit", "gauge", "Maximum size of connection tracking table",
			strings.TrimSpace(string(c.read("sys/net/netfilter/nf_conntrack_max"))))
	}
	if on("processes") {
		c.processes(s, boot)
	}
	if on("systemd") {
		c.systemd(s)
	}
}

// netstat reads a file of pairs of lines, a header naming a protocol's fields and the values under it.
func (c *Collector) netstat(s *samples, file string) {
	ls := lines(c.read(file))
	for i := 0; i+1 < len(ls); i += 2 {
		proto, names, ok := strings.Cut(ls[i], ":")
		_, values, ok2 := strings.Cut(ls[i+1], ":")
		want := netstatFields[proto]
		if !ok || !ok2 || want == nil {
			continue
		}
		n, v := strings.Fields(names), strings.Fields(values)
		for j := range min(len(n), len(v)) {
			if !want[n[j]] {
				continue
			}
			name, typ := proto+"_"+n[j], "untyped"
			if netstatGauges[name] {
				typ = "gauge"
			}
			c.statLine(s, "node_netstat_"+name, typ, "Statistic "+proto+n[j], v[j])
		}
	}
}
